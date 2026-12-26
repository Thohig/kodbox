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
	ID    int64
	Name  string
	Topic string
}

type Message struct {
	ID        int64
	ChannelID int64
	AccountID int64
	Author    string
	Body      string // tomt när raden är borttagen
	At        time.Time
	Deleted   bool
}

// Channels listar alla kanaler i namnordning.
func (c *Core) Channels(actorID int64) ([]Channel, error) {
	if _, err := c.active(c.db, actorID); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`SELECT id, name, topic FROM channels ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Channel
	for rows.Next() {
		var ch Channel
		if err := rows.Scan(&ch.ID, &ch.Name, &ch.Topic); err != nil {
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
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM channels WHERE name = ?)`, key).Scan(&taken); err != nil {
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
	actor, err := c.active(c.db, actorID)
	if err != nil {
		return Message{}, err
	}
	body := sanitize.Line(text)
	if body == "" {
		return Message{}, ErrEmptyMessage
	}
	if utf8.RuneCountInString(body) > c.opts.ChatMaxLength {
		return Message{}, ErrTooLong
	}
	if c.opts.ChatRate != nil && !c.opts.ChatRate.Allow(strconv.FormatInt(actorID, 10)) {
		return Message{}, ErrTooFast
	}
	var exists bool
	if err := c.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM channels WHERE id = ?)`, channelID).Scan(&exists); err != nil {
		return Message{}, err
	}
	if !exists {
		return Message{}, ErrNotFound
	}
	now := c.now()
	res, err := c.db.Exec(`INSERT INTO messages (channel_id, account_id, body, created_at) VALUES (?, ?, ?, ?)`,
		channelID, actorID, body, now.Unix())
	if err != nil {
		return Message{}, err
	}
	id, _ := res.LastInsertId()
	m := Message{ID: id, ChannelID: channelID, AccountID: actorID, Author: actor.Name, Body: body, At: time.Unix(now.Unix(), 0)}
	c.opts.Notifier.MessagePosted(m)
	return m, nil
}

const messageQuery = `
	SELECT m.id, m.channel_id, m.account_id, a.name,
	       CASE WHEN m.deleted_at IS NULL THEN m.body ELSE '' END,
	       m.created_at, m.deleted_at IS NOT NULL
	FROM messages m JOIN accounts a ON a.id = m.account_id `

func scanMessages(rows *sql.Rows) ([]Message, error) {
	defer rows.Close()
	var list []Message
	for rows.Next() {
		var m Message
		var at int64
		if err := rows.Scan(&m.ID, &m.ChannelID, &m.AccountID, &m.Author, &m.Body, &at, &m.Deleted); err != nil {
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

// DeleteMessage tar bort en chattrad. Bara för sysop. Raden ligger kvar
// i databasen men texten visas inte längre för någon.
func (c *Core) DeleteMessage(actorID, messageID int64) error {
	var m Message
	err := c.inTx(func(tx *sql.Tx) error {
		if _, err := c.sysop(tx, actorID); err != nil {
			return err
		}
		var at int64
		err := tx.QueryRow(messageQuery+`WHERE m.id = ?`, messageID).
			Scan(&m.ID, &m.ChannelID, &m.AccountID, &m.Author, &m.Body, &at, &m.Deleted)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && m.Deleted) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		m.At = time.Unix(at, 0)
		if _, err := tx.Exec(`UPDATE messages SET deleted_at = ?, deleted_by = ? WHERE id = ?`, c.unix(), actorID, messageID); err != nil {
			return err
		}
		return c.audit(tx, &actorID, "message.delete", "#"+strconv.FormatInt(messageID, 10), "skriven av "+m.Author)
	})
	if err == nil {
		m.Body, m.Deleted = "", true
		c.opts.Notifier.MessageDeleted(m)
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
	Latest  []Message // de senaste olästa, äldst först
}

// SinceLast ger, för varje kanal med något nytt, antalet rader som
// andra har skrivit sedan aktören senast läste kanalen, och de senaste
// av dem. Egna och borttagna rader räknas inte.
func (c *Core) SinceLast(actorID int64, latest int) ([]News, error) {
	if _, err := c.active(c.db, actorID); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(`
		SELECT c.id, c.name, c.topic, COALESCE(r.last_read_id, 0), COUNT(m.id)
		FROM channels c
		LEFT JOIN read_markers r ON r.channel_id = c.id AND r.account_id = ?
		LEFT JOIN messages m ON m.channel_id = c.id
		     AND m.id > COALESCE(r.last_read_id, 0)
		     AND m.deleted_at IS NULL AND m.account_id <> ?
		GROUP BY c.id HAVING COUNT(m.id) > 0 ORDER BY c.id`, actorID, actorID)
	if err != nil {
		return nil, err
	}
	var news []News
	var markers []int64
	for rows.Next() {
		var n News
		var marker int64
		if err := rows.Scan(&n.Channel.ID, &n.Channel.Name, &n.Channel.Topic, &marker, &n.Unread); err != nil {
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
			WHERE m.channel_id = ? AND m.id > ? AND m.deleted_at IS NULL AND m.account_id <> ?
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
