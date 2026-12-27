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

// Anslagstavlan: en gemensam tavla med lappar som går att svara på. Alla
// medlemmar läser den. Att skriva är en funktion som sysop kan stänga av
// för ett konto. Var och en sköter sina egna lappar och svar, och sysop
// kan ta bort allas och fästa lappar överst.

const (
	NoteTitleMax = 60
	NoteBodyMax  = 4000
	notePinsMax  = 3

	// noteAge är hur länge en lapp hänger kvar utan aktivitet. Sedan
	// ligger den bland de gamla, där den går att söka fram.
	noteAge = 90 * 24 * time.Hour
)

var (
	ErrNoteTitle   = errors.New("lappen behöver en rubrik på högst " + strconv.Itoa(NoteTitleMax) + " tecken")
	ErrNoteLong    = errors.New("texten är för lång, högst " + strconv.Itoa(NoteBodyMax) + " tecken")
	ErrNoteEmpty   = errors.New("svaret är tomt")
	ErrNotYours    = errors.New("det där har någon annan skrivit")
	ErrTooManyPins = errors.New("högst " + strconv.Itoa(notePinsMax) + " lappar kan vara fästa. Lossa en först")
)

// Note är en lapp på tavlan.
type Note struct {
	ID        int64
	AccountID int64
	Author    string
	Title     string
	Body      string
	Pinned    bool
	At        time.Time
	Edited    bool
	Active    time.Time // när lappen eller det senaste svaret skrevs
	Replies   int

	// Det här gäller den som frågar.
	New        bool // någon annans lapp som inte är läst
	NewReplies int  // andras svar som inte är lästa
}

func (n Note) Unread() bool { return n.New || n.NewReplies > 0 }

// Reply är ett svar på en lapp.
type Reply struct {
	ID        int64
	NoteID    int64
	AccountID int64
	Author    string
	Body      string
	At        time.Time
	Edited    bool
}

// noteQuery ger lappar som kontot ?1 ser dem. Det som skrevs innan
// kontot fanns räknas inte som nytt.
const noteQuery = `
	SELECT * FROM (
		SELECT n.id, n.account_id, a.name, n.title, n.body, n.pinned_at IS NOT NULL AS pinned, n.created_at,
		       n.edited_at IS NOT NULL, n.active_at AS active,
		       (SELECT COUNT(*) FROM note_replies r WHERE r.note_id = n.id),
		       d.note_id IS NULL AND n.account_id <> ?1 AND n.created_at >= me.created_at AS fresh,
		       (SELECT COUNT(*) FROM note_replies r WHERE r.note_id = n.id AND r.account_id <> ?1
		          AND r.id > COALESCE(d.last_reply_id, 0) AND r.created_at >= me.created_at) AS replies_new
		FROM notes n
		JOIN accounts a ON a.id = n.account_id
		JOIN accounts me ON me.id = ?1
		LEFT JOIN note_reads d ON d.note_id = n.id AND d.account_id = ?1
	) `

func (c *Core) queryNotes(q querier, actorID int64, where string, args ...any) ([]Note, error) {
	if _, err := c.active(q, actorID); err != nil {
		return nil, err
	}
	rows, err := q.Query(noteQuery+where, append([]any{actorID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Note
	for rows.Next() {
		var n Note
		var at, active int64
		if err := rows.Scan(&n.ID, &n.AccountID, &n.Author, &n.Title, &n.Body, &n.Pinned, &at, &n.Edited, &active, &n.Replies, &n.New, &n.NewReplies); err != nil {
			return nil, err
		}
		n.At, n.Active = time.Unix(at, 0), time.Unix(active, 0)
		list = append(list, n)
	}
	return list, rows.Err()
}

func (c *Core) noteCutoff() int64 { return c.now().Add(-noteAge).Unix() }

// Notes listar lapparna som hänger uppe: de fästa först, sedan den med
// senast aktivitet.
func (c *Core) Notes(actorID int64) ([]Note, error) {
	return c.queryNotes(c.db, actorID, `WHERE pinned OR active >= ?2 ORDER BY pinned DESC, active DESC, id DESC`, c.noteCutoff())
}

// OldNotes listar lapparna som inte har haft någon aktivitet på länge.
func (c *Core) OldNotes(actorID int64, limit int) ([]Note, error) {
	return c.queryNotes(c.db, actorID, `WHERE NOT pinned AND active < ?2 ORDER BY active DESC, id DESC LIMIT ?3`, c.noteCutoff(), limit)
}

// NewNotes ger lapparna med något oläst, den senaste först.
func (c *Core) NewNotes(actorID int64, limit int) ([]Note, error) {
	return c.queryNotes(c.db, actorID, `WHERE (fresh OR replies_new > 0) AND (pinned OR active >= ?2) ORDER BY active DESC, id DESC LIMIT ?3`, c.noteCutoff(), limit)
}

// SearchNotes söker i rubriker, texter och svar, även bland de gamla.
func (c *Core) SearchNotes(actorID int64, query string, limit int) ([]Note, error) {
	query = sanitize.Line(query)
	if query == "" {
		return nil, nil
	}
	pattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query) + "%"
	return c.queryNotes(c.db, actorID, `WHERE title LIKE ?2 ESCAPE '\' OR body LIKE ?2 ESCAPE '\'
		OR id IN (SELECT note_id FROM note_replies WHERE body LIKE ?2 ESCAPE '\')
		ORDER BY active DESC, id DESC LIMIT ?3`, pattern, limit)
}

func (c *Core) note(q querier, actorID, noteID int64) (Note, error) {
	list, err := c.queryNotes(q, actorID, `WHERE id = ?2`, noteID)
	if err != nil {
		return Note{}, err
	}
	if len(list) == 0 {
		return Note{}, ErrNotFound
	}
	return list[0], nil
}

// Note hämtar en lapp med svaren, äldst först.
func (c *Core) Note(actorID, noteID int64) (Note, []Reply, error) {
	n, err := c.note(c.db, actorID, noteID)
	if err != nil {
		return n, nil, err
	}
	rows, err := c.db.Query(replyQuery+`WHERE r.note_id = ? ORDER BY r.id`, noteID)
	if err != nil {
		return n, nil, err
	}
	defer rows.Close()
	var list []Reply
	for rows.Next() {
		r, err := scanReply(rows)
		if err != nil {
			return n, nil, err
		}
		list = append(list, r)
	}
	return n, list, rows.Err()
}

const replyQuery = `SELECT r.id, r.note_id, r.account_id, a.name, r.body, r.created_at, r.edited_at IS NOT NULL
	FROM note_replies r JOIN accounts a ON a.id = r.account_id `

func scanReply(row interface{ Scan(...any) error }) (Reply, error) {
	var r Reply
	var at int64
	err := row.Scan(&r.ID, &r.NoteID, &r.AccountID, &r.Author, &r.Body, &at, &r.Edited)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.At = time.Unix(at, 0)
	return r, err
}

// MarkNoteRead antecknar att aktören har läst lappen och svaren till och
// med lastReplyID. Märket flyttas aldrig bakåt.
func (c *Core) MarkNoteRead(actorID, noteID, lastReplyID int64) error {
	return c.inTx(func(tx *sql.Tx) error {
		if _, err := c.note(tx, actorID, noteID); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO note_reads (account_id, note_id, last_reply_id) VALUES (?, ?, ?)
			ON CONFLICT (account_id, note_id) DO UPDATE SET last_reply_id = MAX(last_reply_id, excluded.last_reply_id)`, actorID, noteID, lastReplyID)
		return err
	})
}

func cleanNote(title, body string) (string, string, error) {
	title = sanitize.Line(title)
	if title == "" || utf8.RuneCountInString(title) > NoteTitleMax {
		return "", "", ErrNoteTitle
	}
	body, err := cleanNoteBody(body)
	return title, body, err
}

func cleanNoteBody(body string) (string, error) {
	body = strings.TrimSpace(sanitize.Code(body))
	if utf8.RuneCountInString(body) > NoteBodyMax {
		return "", ErrNoteLong
	}
	return body, nil
}

// noteWriter kräver att aktören får skriva på tavlan. Nya lappar och
// svar delar gräns med chatten för hur fort man får skriva.
func (c *Core) noteWriter(actorID int64, fresh bool) (Account, error) {
	a, err := c.allowed(c.db, actorID, FeatureBoard)
	if err == nil && fresh && c.opts.ChatRate != nil && !c.opts.ChatRate.Allow(strconv.FormatInt(actorID, 10)) {
		err = ErrTooFast
	}
	return a, err
}

// boardTx kör fn i en transaktion och berättar sedan att tavlan ändrats.
func (c *Core) boardTx(fn func(tx *sql.Tx) error) error {
	err := c.inTx(fn)
	if err == nil {
		c.opts.Notifier.BoardChanged()
	}
	return err
}

// CreateNote sätter upp en lapp och berättar det i den första vanliga
// kanalen. Texten får vara tom: ibland räcker rubriken.
func (c *Core) CreateNote(actorID int64, title, body string) (Note, error) {
	title, body, err := cleanNote(title, body)
	if err != nil {
		return Note{}, err
	}
	actor, err := c.noteWriter(actorID, true)
	if err != nil {
		return Note{}, err
	}
	var n Note
	var m Message
	err = c.boardTx(func(tx *sql.Tx) error {
		now := c.unix()
		res, err := tx.Exec(`INSERT INTO notes (account_id, title, body, created_at, active_at) VALUES (?, ?, ?, ?, ?)`, actorID, title, body, now, now)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if n, err = c.note(tx, actorID, id); err != nil {
			return err
		}
		var channelID int64
		err = tx.QueryRow(`SELECT id FROM channels WHERE project_id IS NULL ORDER BY id LIMIT 1`).Scan(&channelID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // det finns ingen kanal att berätta i
		}
		if err != nil {
			return err
		}
		text := "✎ satte upp en lapp på anslagstavlan: " + title
		if res, err = tx.Exec(`INSERT INTO messages (channel_id, account_id, body, created_at) VALUES (?, ?, ?, ?)`, channelID, actorID, text, now); err != nil {
			return err
		}
		m = Message{ChannelID: channelID, AccountID: actorID, Author: actor.Name, Body: text, At: time.Unix(now, 0)}
		m.ID, _ = res.LastInsertId()
		return nil
	})
	if err == nil && m.ID != 0 {
		c.opts.Notifier.MessagePosted(m, nil)
	}
	return n, err
}

// EditNote ändrar en egen lapp. Den flyttas inte upp på tavlan och blir
// inte oläst igen, men det syns att den är ändrad.
func (c *Core) EditNote(actorID, noteID int64, title, body string) error {
	title, body, err := cleanNote(title, body)
	if err != nil {
		return err
	}
	if _, err := c.noteWriter(actorID, false); err != nil {
		return err
	}
	return c.boardTx(func(tx *sql.Tx) error {
		n, err := c.note(tx, actorID, noteID)
		if err != nil {
			return err
		}
		if n.AccountID != actorID {
			return ErrNotYours
		}
		if n.Title == title && n.Body == body {
			return nil
		}
		_, err = tx.Exec(`UPDATE notes SET title = ?, body = ?, edited_at = ? WHERE id = ?`, title, body, c.unix(), noteID)
		return err
	})
}

// DeleteNote tar bort en lapp med svaren. För den som skrev den och för
// sysop. När sysop tar bort någon annans loggas det.
func (c *Core) DeleteNote(actorID, noteID int64) error {
	return c.boardTx(func(tx *sql.Tx) error {
		n, err := c.note(tx, actorID, noteID)
		if err != nil {
			return err
		}
		if n.AccountID != actorID {
			if _, err := c.sysop(tx, actorID); err != nil {
				return err
			}
			if err := c.audit(tx, &actorID, "note.delete", n.Author, n.Title); err != nil {
				return err
			}
		}
		for _, query := range []string{
			`DELETE FROM note_reads WHERE note_id = ?`,
			`DELETE FROM note_replies WHERE note_id = ?`,
			`DELETE FROM notes WHERE id = ?`,
		} {
			if _, err := tx.Exec(query, noteID); err != nil {
				return err
			}
		}
		return nil
	})
}

// PinNote fäster en lapp överst på tavlan, eller lossar den. Bara för
// sysop.
func (c *Core) PinNote(actorID, noteID int64, on bool) error {
	return c.boardTx(func(tx *sql.Tx) error {
		if _, err := c.sysop(tx, actorID); err != nil {
			return err
		}
		n, err := c.note(tx, actorID, noteID)
		if err != nil || n.Pinned == on {
			return err
		}
		if !on {
			_, err := tx.Exec(`UPDATE notes SET pinned_at = NULL WHERE id = ?`, noteID)
			return err
		}
		var pinned int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM notes WHERE pinned_at IS NOT NULL`).Scan(&pinned); err != nil {
			return err
		}
		if pinned >= notePinsMax {
			return ErrTooManyPins
		}
		_, err = tx.Exec(`UPDATE notes SET pinned_at = ? WHERE id = ?`, c.unix(), noteID)
		return err
	})
}

// AddReply svarar på en lapp. Den hamnar då överst på tavlan igen, även
// om den låg bland de gamla.
func (c *Core) AddReply(actorID, noteID int64, body string) (Reply, error) {
	body, err := cleanNoteBody(body)
	if err != nil {
		return Reply{}, err
	}
	if body == "" {
		return Reply{}, ErrNoteEmpty
	}
	actor, err := c.noteWriter(actorID, true)
	if err != nil {
		return Reply{}, err
	}
	var r Reply
	err = c.boardTx(func(tx *sql.Tx) error {
		if _, err := c.note(tx, actorID, noteID); err != nil {
			return err
		}
		now := c.unix()
		res, err := tx.Exec(`INSERT INTO note_replies (note_id, account_id, body, created_at) VALUES (?, ?, ?, ?)`, noteID, actorID, body, now)
		if err != nil {
			return err
		}
		r = Reply{NoteID: noteID, AccountID: actorID, Author: actor.Name, Body: body, At: time.Unix(now, 0)}
		r.ID, _ = res.LastInsertId()
		_, err = tx.Exec(`UPDATE notes SET active_at = ? WHERE id = ?`, now, noteID)
		return err
	})
	return r, err
}

// EditReply ändrar ett eget svar.
func (c *Core) EditReply(actorID, replyID int64, body string) error {
	body, err := cleanNoteBody(body)
	if err != nil {
		return err
	}
	if body == "" {
		return ErrNoteEmpty
	}
	if _, err := c.noteWriter(actorID, false); err != nil {
		return err
	}
	return c.boardTx(func(tx *sql.Tx) error {
		r, err := scanReply(tx.QueryRow(replyQuery+`WHERE r.id = ?`, replyID))
		if err != nil {
			return err
		}
		if r.AccountID != actorID {
			return ErrNotYours
		}
		if r.Body == body {
			return nil
		}
		_, err = tx.Exec(`UPDATE note_replies SET body = ?, edited_at = ? WHERE id = ?`, body, c.unix(), replyID)
		return err
	})
}

// DeleteReply tar bort ett svar. För den som skrev det och för sysop.
func (c *Core) DeleteReply(actorID, replyID int64) error {
	return c.boardTx(func(tx *sql.Tx) error {
		if _, err := c.active(tx, actorID); err != nil {
			return err
		}
		r, err := scanReply(tx.QueryRow(replyQuery+`WHERE r.id = ?`, replyID))
		if err != nil {
			return err
		}
		if r.AccountID != actorID {
			if _, err := c.sysop(tx, actorID); err != nil {
				return err
			}
			n, err := c.note(tx, actorID, r.NoteID)
			if err != nil {
				return err
			}
			if err := c.audit(tx, &actorID, "reply.delete", r.Author, n.Title); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM note_replies WHERE id = ?`, replyID); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE notes SET active_at = COALESCE((SELECT MAX(created_at) FROM note_replies WHERE note_id = notes.id), created_at) WHERE id = ?`, r.NoteID)
		return err
	})
}
