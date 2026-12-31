package core

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"kodbox/internal/sanitize"
)

type Channel struct {
	ID        int64
	Name      string
	Topic     string
	ProjectID int64 // 0 = en vanlig kanal som alla ser
	Quiet     bool  // ett projekts kanal där inget har hänt på ett dygn; sätts bara av Channels
}

// visibleChannels är villkoret för kanalerna ett konto ser: de vanliga,
// och projektens kanaler för projekt kontot är medlem i, om kontot har
// projekt påslaget. Parametrar: ?1 konto, ?2 om projekt är påslaget.
const visibleChannels = `(c.project_id IS NULL OR (?2 AND c.project_id IN
	(SELECT project_id FROM project_members WHERE account_id = ?1)))`

// channel hämtar en kanal som aktören får se, och vilka som ska få veta
// vad som händer i den (nil = alla). En kanal man inte får se finns inte.
func (c *Core) channel(q querier, actorID, channelID int64) (Channel, []int64, error) {
	projects, err := c.enabled(q, actorID, FeatureProjects)
	if err != nil {
		return Channel{}, nil, err
	}
	var ch Channel
	err = q.QueryRow(`SELECT c.id, c.name, c.topic, COALESCE(c.project_id, 0) FROM channels c
		WHERE c.id = ?3 AND `+visibleChannels, actorID, projects, channelID).Scan(&ch.ID, &ch.Name, &ch.Topic, &ch.ProjectID)
	if errors.Is(err, sql.ErrNoRows) {
		return ch, nil, ErrNotFound
	}
	if err != nil || ch.ProjectID == 0 {
		return ch, nil, err
	}
	audience, err := c.projectAudience(q, ch.ProjectID)
	return ch, audience, err
}

// ChannelAudience säger vilka konton som får se kanalen: nil för en
// vanlig kanal, annars projektets medlemmar.
func (c *Core) ChannelAudience(actorID, channelID int64) ([]int64, error) {
	if _, err := c.active(c.db, actorID); err != nil {
		return nil, err
	}
	_, audience, err := c.channel(c.db, actorID, channelID)
	return audience, err
}

type Message struct {
	ID        int64
	ChannelID int64
	AccountID int64
	Author    string
	Kind      Kind
	Body      string // tomt när raden är borttagen
	Detail    string // rader som visas under raden, till exempel en körnings utskrift
	At        time.Time
	Deleted   bool

	// Frames är en films bilder. De följer bara med när filmen är ny och
	// sparas aldrig; Detail är den sista bilden.
	Frames []string
}

// By säger om kontot har skrivit raden själv. Rader om GitHub kommer från
// servern: de är nya även för den vars token användes.
func (m Message) By(accountID int64) bool {
	return m.AccountID == accountID && m.Kind != KindGitHub
}

// quietAfter är hur länge ett projekts kanal kan stå utan nya rader eller
// körningar innan den räknas som tyst.
const quietAfter = 24 * time.Hour

// Channels listar kanalerna aktören ser: de vanliga först, sedan
// kanalerna för aktörens projekt. Quiet är satt för dem som gränssnittet
// kan dölja.
func (c *Core) Channels(actorID int64) ([]Channel, error) {
	if _, err := c.active(c.db, actorID); err != nil {
		return nil, err
	}
	projects, err := c.enabled(c.db, actorID, FeatureProjects)
	if err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`SELECT c.id, c.name, c.topic, COALESCE(c.project_id, 0),
		       c.project_id IS NOT NULL AND c.created_at <= ?3 AND NOT EXISTS (
		           SELECT 1 FROM messages m WHERE m.channel_id = c.id AND m.created_at > ?3)
		FROM channels c
		WHERE `+visibleChannels+` ORDER BY c.project_id IS NOT NULL, c.id`, actorID, projects, c.now().Add(-quietAfter).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Channel
	for rows.Next() {
		var ch Channel
		if err := rows.Scan(&ch.ID, &ch.Name, &ch.Topic, &ch.ProjectID, &ch.Quiet); err != nil {
			return nil, err
		}
		list = append(list, ch)
	}
	return list, rows.Err()
}

// CreateChannel skapar en kanal. Bara för sysop. Namnet följer samma
// regler som kontonamn och sparas med gemener.
func (c *Core) CreateChannel(actorID int64, name, topic string) (Channel, error) {
	var ch Channel
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.sysop(tx, actorID); err != nil {
			return err
		}
		_, key, err := CleanName(strings.TrimPrefix(strings.TrimSpace(name), "#"))
		if err != nil {
			return err
		}
		var taken bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM channels WHERE name = ?1) OR EXISTS(SELECT 1 FROM projects WHERE name = ?1)`, key).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return ErrNameTaken
		}
		ch = Channel{Name: key, Topic: sanitize.Line(topic)}
		res, err := tx.Exec(`INSERT INTO channels (name, topic, created_at) VALUES (?, ?, ?)`, ch.Name, ch.Topic, c.unix())
		if err != nil {
			return err
		}
		ch.ID, _ = res.LastInsertId()
		return c.audit(tx, &actorID, "channel.create", ch.Name, "")
	})
	if err == nil {
		c.opts.Notifier.ChannelsChanged()
	}
	return ch, err
}

// Post sparar en chattrad och skickar ut den till dem som är inne.
// Texten rensas från styrkoder innan den sparas.
func (c *Core) Post(actorID, channelID int64, text string) (Message, error) {
	return c.post(actorID, channelID, KindText, text, "", nil)
}

// post skriver en rad av det givna slaget. extra körs i samma
// transaktion när raden har fått sitt nummer; ger den fel skrivs inget.
func (c *Core) post(actorID, channelID int64, kind Kind, text, detail string, extra func(tx *sql.Tx, messageID int64) error) (Message, error) {
	return c.postMessage(Message{ChannelID: channelID, AccountID: actorID, Kind: kind, Body: text, Detail: detail}, extra)
}

func (c *Core) postMessage(m Message, extra func(tx *sql.Tx, messageID int64) error) (Message, error) {
	actorID, channelID, kind := m.AccountID, m.ChannelID, m.Kind
	actor, err := c.active(c.db, actorID)
	if err != nil {
		return Message{}, err
	}
	body := sanitize.Line(m.Body)
	if body == "" {
		return Message{}, ErrEmptyMessage
	}
	if utf8.RuneCountInString(body) > c.opts.ChatMaxLength {
		return Message{}, ErrTooLong
	}
	// Python har redan räknats, när koden startade.
	if kind != KindPython && kind != KindFilm && kind != KindTower && kind != KindGitHub && c.opts.ChatRate != nil && !c.opts.ChatRate.Allow(strconv.FormatInt(actorID, 10)) {
		return Message{}, ErrTooFast
	}
	_, audience, err := c.channel(c.db, actorID, channelID)
	if err != nil {
		return Message{}, err
	}
	m.Author, m.Body, m.At = actor.Name, body, time.Unix(c.unix(), 0)
	err = c.inTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO messages (channel_id, account_id, kind, body, detail, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			channelID, actorID, kind, body, m.Detail, m.At.Unix())
		if err != nil {
			return err
		}
		m.ID, _ = res.LastInsertId()
		if extra != nil {
			return extra(tx, m.ID)
		}
		return nil
	})
	if err != nil {
		return Message{}, err
	}
	c.opts.Notifier.MessagePosted(m, audience)
	return m, nil
}

const messageQuery = `
	SELECT m.id, m.channel_id, m.account_id, a.name,
	       CASE WHEN m.deleted_at IS NULL THEN m.body ELSE '' END,
	       m.created_at, m.deleted_at IS NOT NULL,
	       CASE WHEN m.deleted_at IS NULL THEN m.detail ELSE '' END,
	       CASE WHEN m.deleted_at IS NULL THEN m.kind ELSE '' END
	FROM messages m JOIN accounts a ON a.id = m.account_id `

func scanMessages(rows *sql.Rows) ([]Message, error) {
	defer rows.Close()
	var list []Message
	for rows.Next() {
		var m Message
		var at int64
		if err := rows.Scan(&m.ID, &m.ChannelID, &m.AccountID, &m.Author, &m.Body, &at, &m.Deleted, &m.Detail, &m.Kind); err != nil {
			return nil, err
		}
		m.At = time.Unix(at, 0)
		list = append(list, m)
	}
	return list, rows.Err()
}

// History ger de senaste raderna i en kanal, äldst först. Med beforeID
// större än 0 ges raderna närmast före den, för att bläddra bakåt.
// Texten i borttagna rader lämnas aldrig ut.
func (c *Core) History(actorID, channelID, beforeID int64, limit int) ([]Message, error) {
	if _, err := c.active(c.db, actorID); err != nil {
		return nil, err
	}
	if _, _, err := c.channel(c.db, actorID, channelID); err != nil {
		return nil, err
	}
	if beforeID <= 0 {
		beforeID = 1<<63 - 1
	}
	rows, err := c.db.Query(messageQuery+`
		WHERE m.channel_id = ? AND m.id < ? ORDER BY m.id DESC LIMIT ?`, channelID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	list, err := scanMessages(rows)
	reverse(list)
	return list, err
}

func reverse(list []Message) {
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
}

// CanModerate säger om aktören får ta bort rader i kanalen: sysop i de
// vanliga kanalerna, projektets ägare i projektets kanal.
func (c *Core) CanModerate(actorID, channelID int64) bool {
	return c.moderator(c.db, actorID, channelID) == nil
}

func (c *Core) moderator(q querier, actorID, channelID int64) error {
	actor, err := c.active(q, actorID)
	if err != nil {
		return err
	}
	ch, _, err := c.channel(q, actorID, channelID)
	if err != nil {
		return err
	}
	if ch.ProjectID == 0 {
		if !actor.IsSysop() {
			return ErrForbidden
		}
		return nil
	}
	_, _, err = c.owner(q, actorID, ch.ProjectID)
	return err
}

// DeleteMessage tar bort en chattrad. I de vanliga kanalerna får bara
// sysop göra det, i ett projekts kanal bara projektets ägare. Raden
// ligger kvar i databasen men texten visas inte längre för någon.
func (c *Core) DeleteMessage(actorID, messageID int64) error {
	var m Message
	var audience []int64
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.active(tx, actorID); err != nil {
			return err
		}
		var at int64
		err := tx.QueryRow(messageQuery+`WHERE m.id = ?`, messageID).
			Scan(&m.ID, &m.ChannelID, &m.AccountID, &m.Author, &m.Body, &at, &m.Deleted, &m.Detail, &m.Kind)
		if errors.Is(err, sql.ErrNoRows) {
			// Utan en rad att peka på avgör rollen vad svaret blir, så
			// att en medlem inte kan ta reda på vilka rader som finns.
			if _, err := c.sysop(tx, actorID); err != nil {
				return err
			}
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := c.moderator(tx, actorID, m.ChannelID); err != nil {
			return err
		}
		if m.Deleted {
			return ErrNotFound
		}
		var ch Channel
		if ch, audience, err = c.channel(tx, actorID, m.ChannelID); err != nil {
			return err
		}
		m.At = time.Unix(at, 0)
		if _, err := tx.Exec(`UPDATE messages SET deleted_at = ?, deleted_by = ? WHERE id = ?`, c.unix(), actorID, messageID); err != nil {
			return err
		}
		if ch.ProjectID != 0 {
			return nil // sysops logg ska inte berätta vad som händer i ett projekt
		}
		return c.audit(tx, &actorID, "message.delete", "#"+strconv.FormatInt(messageID, 10), "skriven av "+m.Author)
	})
	if err == nil {
		m.Kind, m.Body, m.Detail, m.Deleted = "", "", "", true
		c.opts.Notifier.MessageDeleted(m, audience)
	}
	return err
}

// MarkRead antecknar att aktören har sett kanalen fram till och med
// messageID. Märket flyttas aldrig bakåt, så det stämmer även när man
// är inne från flera enheter.
func (c *Core) MarkRead(actorID, channelID, messageID int64) error {
	if _, err := c.active(c.db, actorID); err != nil {
		return err
	}
	if _, _, err := c.channel(c.db, actorID, channelID); err != nil {
		return err
	}
	_, err := c.db.Exec(`
		INSERT INTO read_markers (account_id, channel_id, last_read_id) VALUES (?, ?, ?)
		ON CONFLICT (account_id, channel_id)
		DO UPDATE SET last_read_id = MAX(last_read_id, excluded.last_read_id)`,
		actorID, channelID, messageID)
	return err
}

// News är "Sedan sist" för en kanal.
type News struct {
	Channel Channel
	Unread  int
	Runs    int       // hur många av de olästa som är programkörningar
	Latest  []Message // de senaste olästa, äldst först, utan programkörningar
}

// isRun gäller raderna som FinishRun skriver i ett projekts kanal.
// Huvudmenyn visar dem inte; de finns i kanalen och under Provkör.
// byOther väljer rader som någon annan än ?1 har skrivit, så som
// Message.By räknar det.
const byOther = `(m.account_id <> ?1 OR m.kind = 'github')`

const isRun = `(c.project_id IS NOT NULL AND m.body LIKE '` + runPrefix + `%')`

// SinceLast ger, för varje kanal med något nytt, antalet rader som
// andra har skrivit sedan aktören senast läste kanalen, och de senaste
// av dem. Egna och borttagna rader räknas inte.
func (c *Core) SinceLast(actorID int64, latest int) ([]News, error) {
	if _, err := c.active(c.db, actorID); err != nil {
		return nil, err
	}
	projects, err := c.enabled(c.db, actorID, FeatureProjects)
	if err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`
		SELECT c.id, c.name, c.topic, COALESCE(c.project_id, 0), COALESCE(r.last_read_id, 0), COUNT(m.id),
		       SUM(CASE WHEN `+isRun+` THEN 1 ELSE 0 END)
		FROM channels c
		LEFT JOIN read_markers r ON r.channel_id = c.id AND r.account_id = ?1
		LEFT JOIN messages m ON m.channel_id = c.id
		     AND m.id > COALESCE(r.last_read_id, 0)
		     AND m.deleted_at IS NULL AND `+byOther+`
		WHERE `+visibleChannels+`
		GROUP BY c.id HAVING COUNT(m.id) > 0 ORDER BY c.project_id IS NOT NULL, c.id`, actorID, projects)
	if err != nil {
		return nil, err
	}
	var news []News
	var markers []int64
	for rows.Next() {
		var n News
		var marker int64
		if err := rows.Scan(&n.Channel.ID, &n.Channel.Name, &n.Channel.Topic, &n.Channel.ProjectID, &marker, &n.Unread, &n.Runs); err != nil {
			rows.Close()
			return nil, err
		}
		news = append(news, n)
		markers = append(markers, marker)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range news {
		rows, err := c.db.Query(messageQuery+`
			JOIN channels c ON c.id = m.channel_id
			WHERE m.channel_id = ? AND m.id > ? AND m.deleted_at IS NULL AND (m.account_id <> ? OR m.kind = 'github') AND NOT `+isRun+`
			ORDER BY m.id DESC LIMIT ?`, news[i].Channel.ID, markers[i], actorID, latest)
		if err != nil {
			return nil, err
		}
		if news[i].Latest, err = scanMessages(rows); err != nil {
			return nil, err
		}
		reverse(news[i].Latest)
	}
	return news, nil
}

// RecentMessage är en chattrad med kanalens namn, för rutan på
// huvudmenyn.
type RecentMessage struct {
	Message
	Channel string
	Unread  bool // skriven av någon annan efter att aktören senast läste kanalen
}

// RecentMessages ger de senaste raderna i alla kanaler aktören ser,
// äldst först. Borttagna rader och programkörningar är inte med.
func (c *Core) RecentMessages(actorID int64, limit int) ([]RecentMessage, error) {
	if _, err := c.active(c.db, actorID); err != nil {
		return nil, err
	}
	projects, err := c.enabled(c.db, actorID, FeatureProjects)
	if err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`
		SELECT m.id, m.channel_id, m.account_id, a.name, m.kind, m.body, m.created_at, c.name,
		       m.id > COALESCE(r.last_read_id, 0) AND `+byOther+`
		FROM messages m
		JOIN accounts a ON a.id = m.account_id
		JOIN channels c ON c.id = m.channel_id
		LEFT JOIN read_markers r ON r.channel_id = c.id AND r.account_id = ?1
		WHERE m.deleted_at IS NULL AND NOT `+isRun+` AND `+visibleChannels+`
		ORDER BY m.id DESC LIMIT ?3`, actorID, projects, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []RecentMessage
	for rows.Next() {
		var m RecentMessage
		var at int64
		if err := rows.Scan(&m.ID, &m.ChannelID, &m.AccountID, &m.Author, &m.Kind, &m.Body, &at, &m.Channel, &m.Unread); err != nil {
			return nil, err
		}
		m.At = time.Unix(at, 0)
		list = append(list, m)
	}
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list, rows.Err()
}
