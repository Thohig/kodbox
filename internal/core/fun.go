package core

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"kodbox/internal/calc"
	"kodbox/internal/sanitize"
)

// Kind är vad en chattrad är. Bara servern sätter den.
type Kind string

const (
	KindText   Kind = ""
	KindEmote  Kind = "emote" // * Bo dansar
	KindDice   Kind = "dice"
	KindCoin   Kind = "coin"
	KindPoll   Kind = "poll"
	KindPython Kind = "python"
	KindCalc   Kind = "calc"
	KindFilm   Kind = "film"
	KindTower  Kind = "tower"
	KindGitHub Kind = "github" // nya commits på GitHub, från servern
)

const (
	diceMax      = 20
	diceSidesMax = 1000

	pollOptionsMax = 8
	pollOptionLen  = 30
	pollBar        = 10             // tecken i den längsta stapeln
	pollAge        = 24 * time.Hour // sedan går det inte att rösta längre
)

var (
	ErrDice       = errors.New("skriv till exempel /tärning, /tärning 2t6 eller /tärning t20+3 (högst " + strconv.Itoa(diceMax) + " tärningar)")
	ErrEmote      = errors.New("skriv vad du gör, till exempel /jag dansar")
	ErrPoll       = errors.New("skriv till exempel /fråga Vad äter vi? pizza, sushi")
	ErrPollRange  = errors.New("en omröstning har 2–" + strconv.Itoa(pollOptionsMax) + " olika svar på högst " + strconv.Itoa(pollOptionLen) + " tecken")
	ErrPollOpen   = errors.New("det pågår redan en omröstning här. Den som frågade avslutar den med /klar")
	ErrPollClosed = errors.New("det pågår ingen omröstning i kanalen")
	ErrPython     = errors.New("skriv till exempel /python 2**64")
	ErrPollVote   = errors.New("det svaret finns inte. Skriv till exempel /rösta 1")
)

// Emote skickar en rad om vad aktören gör: "* Bo dansar".
func (c *Core) Emote(actorID, channelID int64, text string) (Message, error) {
	if sanitize.Line(text) == "" {
		return Message{}, ErrEmote
	}
	return c.post(actorID, channelID, KindEmote, text, "", nil)
}

var diceForm = regexp.MustCompile(`^(\d{0,3})[tTdD](\d{1,5})(?:\s*([+-])\s*(\d{1,4}))?$`)

// RollDice slår tärning på servern, så att alla kan lita på resultatet.
// Formen är 2t6 eller 2t6+3. Tomt är en vanlig sexsidig tärning.
func (c *Core) RollDice(actorID, channelID int64, form string) (Message, error) {
	form = sanitize.Line(form)
	if form == "" {
		form = "t6"
	}
	parts := diceForm.FindStringSubmatch(form)
	if parts == nil {
		return Message{}, ErrDice
	}
	count := 1
	if parts[1] != "" {
		count, _ = strconv.Atoi(parts[1])
	}
	sides, _ := strconv.Atoi(parts[2])
	add, _ := strconv.Atoi(parts[4])
	if count < 1 || count > diceMax || sides < 2 || sides > diceSidesMax {
		return Message{}, ErrDice
	}
	sum, rolls := 0, make([]string, count)
	for i := range rolls {
		roll := c.random(sides) + 1
		sum += roll
		rolls[i] = strconv.Itoa(roll)
	}
	name := "t" + strconv.Itoa(sides)
	if count > 1 {
		name = strconv.Itoa(count) + name
	}
	calc := strings.Join(rolls, " + ")
	if parts[3] != "" {
		name += parts[3] + strconv.Itoa(add)
		calc += " " + parts[3] + " " + strconv.Itoa(add)
		if parts[3] == "-" {
			add = -add
		}
		sum += add
	}
	text := "slår " + name + ": " + calc
	if count > 1 || parts[3] != "" {
		text += " = " + strconv.Itoa(sum)
	}
	return c.post(actorID, channelID, KindDice, text, "", nil)
}

// FlipCoin singlar slant på servern.
func (c *Core) FlipCoin(actorID, channelID int64) (Message, error) {
	side := "krona"
	if c.random(2) == 1 {
		side = "klave"
	}
	return c.post(actorID, channelID, KindCoin, "singlar slant: "+side, "", nil)
}

// Calculate räknar ut ett uttryck och visar det med svaret i kanalen.
// Servern räknar själv, så det kräver ingen särskild rätt.
func (c *Core) Calculate(actorID, channelID int64, text string) (Message, error) {
	text = sanitize.Line(text)
	if utf8.RuneCountInString(text) > c.opts.ChatMaxLength {
		return Message{}, ErrTooLong
	}
	answer, err := calc.Eval(text)
	if err != nil {
		return Message{}, err
	}
	return c.post(actorID, channelID, KindCalc, text+" "+answer, "", nil)
}

// StartPython kontrollerar att aktören får köra en rad Python och visa
// svaret i kanalen, och ger koden så som den ska köras och visas.
func (c *Core) StartPython(actorID, channelID int64, code string) (string, error) {
	code = sanitize.Line(code)
	if err := c.pythonAccess(actorID, channelID); err != nil {
		return "", err
	}
	if code == "" {
		return "", ErrPython
	}
	if utf8.RuneCountInString(code) > c.opts.ChatMaxLength {
		return "", ErrTooLong
	}
	if c.opts.ChatRate != nil && !c.opts.ChatRate.Allow(strconv.FormatInt(actorID, 10)) {
		return "", ErrTooFast
	}
	return code, nil
}

func (c *Core) pythonAccess(actorID, channelID int64) error {
	if _, err := c.allowed(c.db, actorID, FeatureRun); err != nil {
		return err
	}
	if !c.opts.Containers {
		return ErrRunOff
	}
	_, _, err := c.channel(c.db, actorID, channelID)
	return err
}

// FinishPython visar koden och svaret i kanalen. Rätten kontrolleras
// igen, eftersom den kan ha ändrats medan koden kördes.
func (c *Core) FinishPython(actorID, channelID int64, code, output string, timedOut bool, limit time.Duration) (Message, error) {
	if err := c.pythonAccess(actorID, channelID); err != nil {
		return Message{}, err
	}
	detail := runDetail(sanitize.Code(output))
	switch {
	case timedOut:
		detail = strings.TrimPrefix(detail+fmt.Sprintf("\nAvbruten efter %d sekunder", int(limit.Seconds())), "\n")
	case strings.TrimSpace(detail) == "":
		detail = "(inget svar, använd print)"
	}
	return c.post(actorID, channelID, KindPython, code, detail, nil)
}

// Gränserna för en film. Bilderna är lika höga, så att chatten inte
// hoppar medan den spelas.
const (
	filmFrames = 60
	filmRows   = 12
	filmCols   = 100
)

// FinishFilm visar koden och filmen i kanalen. Bilderna skickas bara till
// dem som är inne; det som sparas är den sista. note är ett fel i koden
// och blir en egen bild sist.
func (c *Core) FinishFilm(actorID, channelID int64, code string, frames []string, note string) (Message, error) {
	if err := c.pythonAccess(actorID, channelID); err != nil {
		return Message{}, err
	}
	frames = slices.Clone(frames[:min(len(frames), filmFrames)])
	if len(frames) == 0 && note == "" {
		note = "(inga bilder, skriv ut något och använd bild())"
	}
	if note != "" {
		frames = append(frames, note)
	}
	rows := 1
	for i, frame := range frames {
		lines := strings.Split(strings.TrimRight(sanitize.Code(frame), "\n"), "\n")
		lines = lines[:min(len(lines), filmRows)]
		for j, line := range lines {
			if r := []rune(line); len(r) > filmCols {
				lines[j] = string(r[:filmCols])
			}
		}
		rows = max(rows, len(lines))
		frames[i] = strings.Join(lines, "\n")
	}
	for i, frame := range frames {
		frames[i] = frame + strings.Repeat("\n", rows-1-strings.Count(frame, "\n"))
	}
	return c.postMessage(Message{ChannelID: channelID, AccountID: actorID, Kind: KindFilm, Body: code,
		Detail: frames[len(frames)-1], Frames: frames}, nil)
}

// TowerChannel kontrollerar att aktören får vara med i den gemensamma
// vandringen i kanalen: Ormtornet är påslaget, och kanalen går att se.
func (c *Core) TowerChannel(actorID, channelID int64) error {
	if err := c.TowerAccess(actorID); err != nil {
		return err
	}
	_, _, err := c.channel(c.db, actorID, channelID)
	return err
}

// TowerLine skriver en rad om den gemensamma vandringen i kanalen. Den
// kommer från servern och räknas inte mot hur fort man får skriva.
func (c *Core) TowerLine(starterID, channelID int64, body, detail string) (Message, error) {
	if err := c.TowerChannel(starterID, channelID); err != nil {
		return Message{}, err
	}
	return c.post(starterID, channelID, KindTower, body, runDetail(sanitize.Code(detail)), nil)
}

// parsePoll delar upp "Vad äter vi? pizza, sushi" i frågan och svaren.
// Utan svar efter frågan blir det ja och nej, utom när frågan själv är
// ett val: "Pizza eller sushi?".
func parsePoll(text string) (question string, options []string, err error) {
	text = sanitize.Line(text)
	head, rest, found := strings.Cut(text, "?")
	head, rest = strings.TrimSpace(head), strings.TrimSpace(rest)
	if !found || head == "" {
		return "", nil, ErrPoll
	}
	question = head + "?"
	if rest == "" {
		choice := strings.Split(strings.ReplaceAll(head, " eller ", ","), ",")
		if len(choice) == 1 {
			return question, []string{"ja", "nej"}, nil
		}
		for _, o := range choice {
			// "Ska vi äta pizza eller sushi?" går inte att dela rätt.
			if len(strings.Fields(o)) > 2 {
				return "", nil, ErrPoll
			}
		}
		rest = strings.Join(choice, ",")
	}
	seen := map[string]bool{}
	for _, o := range strings.Split(rest, ",") {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if key := strings.ToLower(o); seen[key] || utf8.RuneCountInString(o) > pollOptionLen {
			return "", nil, ErrPollRange
		} else {
			seen[key] = true
		}
		options = append(options, o)
	}
	if len(options) < 2 || len(options) > pollOptionsMax {
		return "", nil, ErrPollRange
	}
	return question, options, nil
}

// StartPoll börjar en omröstning. Det kan bara pågå en i varje kanal.
func (c *Core) StartPoll(actorID, channelID int64, text string) (Message, error) {
	question, options, err := parsePoll(text)
	if err != nil {
		return Message{}, err
	}
	return c.post(actorID, channelID, KindPoll, "frågar: "+question, pollDetail(options, make([]int, len(options)), false),
		func(tx *sql.Tx, messageID int64) error {
			// Raden är redan skriven, men inte omröstningen, så det här
			// hittar bara en tidigare. Går det inte rullas allt tillbaka.
			if _, err := c.openPoll(tx, channelID); err == nil {
				return ErrPollOpen
			} else if !errors.Is(err, ErrPollClosed) {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO polls (message_id) VALUES (?)`, messageID); err != nil {
				return err
			}
			for i, o := range options {
				if _, err := tx.Exec(`INSERT INTO poll_options (message_id, number, text) VALUES (?, ?, ?)`, messageID, i+1, o); err != nil {
					return err
				}
			}
			return nil
		})
}

// openPoll är raden med omröstningen som pågår i kanalen.
func (c *Core) openPoll(q querier, channelID int64) (int64, error) {
	var id int64
	err := q.QueryRow(`SELECT m.id FROM polls p JOIN messages m ON m.id = p.message_id
		WHERE m.channel_id = ? AND m.deleted_at IS NULL AND p.closed_at IS NULL AND m.created_at > ?
		ORDER BY m.id DESC LIMIT 1`, channelID, c.now().Add(-pollAge).Unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrPollClosed
	}
	return id, err
}

// Vote röstar i omröstningen som pågår i kanalen, med svarets nummer
// eller text. Den som röstar igen ändrar sin röst. Vem som har röstat på
// vad visas inte.
func (c *Core) Vote(actorID, channelID int64, answer string) error {
	answer = sanitize.Line(answer)
	return c.changePoll(actorID, channelID, func(tx *sql.Tx, pollID int64) error {
		var number int
		err := sql.ErrNoRows
		rows, qerr := tx.Query(`SELECT number, text FROM poll_options WHERE message_id = ? ORDER BY number`, pollID)
		if qerr != nil {
			return qerr
		}
		for rows.Next() {
			var n int
			var text string
			if serr := rows.Scan(&n, &text); serr != nil {
				rows.Close()
				return serr
			}
			// Texten går före siffran, om svaren själva är siffror.
			if strings.EqualFold(text, answer) {
				number, err = n, nil
				break
			}
			if strconv.Itoa(n) == answer && err != nil {
				number, err = n, nil
			}
		}
		rows.Close()
		if err != nil {
			return ErrPollVote
		}
		_, err = tx.Exec(`INSERT INTO poll_votes (message_id, account_id, number) VALUES (?, ?, ?)
			ON CONFLICT (message_id, account_id) DO UPDATE SET number = excluded.number`, pollID, actorID, number)
		return err
	})
}

// ClosePoll avslutar omröstningen i kanalen. Det får den som frågade och
// den som får ta bort rader i kanalen.
func (c *Core) ClosePoll(actorID, channelID int64) error {
	return c.changePoll(actorID, channelID, func(tx *sql.Tx, pollID int64) error {
		var owner int64
		if err := tx.QueryRow(`SELECT account_id FROM messages WHERE id = ?`, pollID).Scan(&owner); err != nil {
			return err
		}
		if owner != actorID && c.moderator(tx, actorID, channelID) != nil {
			return errors.New("bara den som frågade kan avsluta omröstningen")
		}
		_, err := tx.Exec(`UPDATE polls SET closed_at = ? WHERE message_id = ?`, c.unix(), pollID)
		return err
	})
}

// changePoll ändrar omröstningen som pågår och räknar om raden i chatten.
func (c *Core) changePoll(actorID, channelID int64, change func(tx *sql.Tx, pollID int64) error) error {
	var m Message
	var audience []int64
	err := c.inTx(func(tx *sql.Tx) error {
		_, err := c.active(tx, actorID)
		if err != nil {
			return err
		}
		if _, audience, err = c.channel(tx, actorID, channelID); err != nil {
			return err
		}
		id, err := c.openPoll(tx, channelID)
		if err != nil {
			return err
		}
		if err := change(tx, id); err != nil {
			return err
		}
		var closed bool
		if err := tx.QueryRow(`SELECT closed_at IS NOT NULL FROM polls WHERE message_id = ?`, id).Scan(&closed); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT o.text, (SELECT COUNT(*) FROM poll_votes v WHERE v.message_id = o.message_id AND v.number = o.number)
			FROM poll_options o WHERE o.message_id = ? ORDER BY o.number`, id)
		if err != nil {
			return err
		}
		var options []string
		var votes []int
		for rows.Next() {
			var text string
			var n int
			if err := rows.Scan(&text, &n); err != nil {
				rows.Close()
				return err
			}
			options, votes = append(options, text), append(votes, n)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE messages SET detail = ? WHERE id = ?`, pollDetail(options, votes, closed), id); err != nil {
			return err
		}
		if rows, err = tx.Query(messageQuery+`WHERE m.id = ?`, id); err != nil {
			return err
		}
		list, err := scanMessages(rows)
		if err == nil && len(list) == 1 {
			m = list[0]
		}
		return err
	})
	if err == nil {
		c.opts.Notifier.MessageChanged(m, audience)
	}
	return err
}

// pollDetail är svaren med staplar, så som de visas under frågan.
func pollDetail(options []string, votes []int, closed bool) string {
	width, most, total := 0, 0, 0
	for i, o := range options {
		width, most, total = max(width, utf8.RuneCountInString(o)), max(most, votes[i]), total+votes[i]
	}
	var lines []string
	for i, o := range options {
		bar := 0
		if votes[i] > 0 {
			bar = max(votes[i]*pollBar/most, 1)
		}
		lines = append(lines, fmt.Sprintf("%d. %s  %s%s %d", i+1, o+strings.Repeat(" ", width-utf8.RuneCountInString(o)),
			strings.Repeat("█", bar), strings.Repeat("·", pollBar-bar), votes[i]))
	}
	count := fmt.Sprintf("%d röster", total)
	if total == 1 {
		count = "1 röst"
	}
	if closed {
		return strings.Join(append(lines, "Avslutad · "+count), "\n")
	}
	return strings.Join(append(lines, count+" · rösta med /rösta 1"), "\n")
}
