package core

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"kodbox/internal/sanitize"
)

// En körning är projektets kör-kommando kört en gång i en
// engångscontainer. Resultatet läggs som en rad i projektets kanal.

const (
	runCommandMax = 200       // tecken i kör-kommandot
	runOutputMax  = 64 * 1024 // byte av utskriften som sparas
	runDetailRows = 12        // rader av utskriften som visas i kanalen
	runDetailCols = 200       // tecken per sådan rad
)

var (
	ErrNoRunCommand = errors.New("projektet har inget kör-kommando. Ägaren sätter det")
	ErrRunBusy      = errors.New("projektet kör redan. Vänta tills den körningen är klar")
	ErrEmptyProject = errors.New("arkivet är tomt, det finns inget att köra")
)

type Run struct {
	ID        int64
	ProjectID int64
	AccountID int64
	Author    string
	Ref       string
	Commit    string
	Command   string
	StartedAt time.Time
	Done      bool
	ExitCode  int
	TimedOut  bool
	Duration  time.Duration
	Output    string
}

// OK säger om körningen blev klar utan fel.
func (r Run) OK() bool { return r.Done && !r.TimedOut && r.ExitCode == 0 }

// Result beskriver hur det gick, utan namn och kommando.
func (r Run) Result() string {
	seconds := strings.Replace(fmt.Sprintf("%.1f s", r.Duration.Seconds()), ".", ",", 1)
	switch {
	case !r.Done:
		return "kör ..."
	case r.TimedOut:
		return "✗ avbruten efter " + seconds
	case r.ExitCode != 0:
		return fmt.Sprintf("✗ slutkod %d efter %s", r.ExitCode, seconds)
	}
	return "✓ klart på " + seconds
}

// Short är början av commitens namn.
func (r Run) Short() string { return r.Commit[:min(len(r.Commit), 7)] }

// SetRunCommand sätter det projektets kör-knapp kör. Bara för ägaren,
// eftersom kommandot sedan körs åt alla som trycker på knappen. Ett
// tomt kommando stänger av knappen.
func (c *Core) SetRunCommand(actorID, projectID int64, command string) error {
	command = sanitize.Line(command)
	if utf8.RuneCountInString(command) > runCommandMax {
		return ErrTooLong
	}
	err := c.inTx(func(tx *sql.Tx) error {
		if _, _, err := c.owner(tx, actorID, projectID); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE projects SET run_command = ? WHERE id = ?`, command, projectID)
		return err
	})
	if err == nil {
		c.opts.Notifier.ChannelsChanged()
	}
	return err
}

// runner kontrollerar att aktören får trycka på kör-knappen: samma som
// för en container, och dessutom skrivrätt, eftersom resultatet hamnar
// i projektets kanal.
func (c *Core) runner(q querier, actorID, projectID int64) (Account, Project, error) {
	a, err := c.allowed(q, actorID, FeatureRun)
	if err != nil {
		return a, Project{}, err
	}
	if !c.opts.Containers {
		return a, Project{}, ErrRunOff
	}
	_, p, err := c.member(q, actorID, projectID)
	if err == nil && !p.Role.CanWrite() {
		err = ErrReadOnly
	}
	return a, p, err
}

// CanStartRun säger om aktören får trycka på kör-knappen i projektet.
func (c *Core) CanStartRun(actorID, projectID int64) error {
	_, _, err := c.runner(c.db, actorID, projectID)
	return err
}

// DraftRun kontrollerar att aktören får provköra det som inte är sparat
// i editorn, och ger projektet med kommandot. Samma regler som för
// kör-knappen, men inget antecknas och inget hamnar i kanalen.
func (c *Core) DraftRun(actorID, projectID int64) (Project, error) {
	_, p, err := c.runner(c.db, actorID, projectID)
	if err == nil && p.RunCommand == "" {
		err = ErrNoRunCommand
	}
	return p, err
}

// StartRun antecknar att aktören startar en körning av projektets
// kör-kommando på en commit. Bara en körning i taget per projekt; en
// som inte blivit klar inom patience räknas som förlorad.
func (c *Core) StartRun(actorID, projectID int64, ref, commit string, patience time.Duration) (Run, error) {
	var r Run
	err := c.inTx(func(tx *sql.Tx) error {
		actor, p, err := c.runner(tx, actorID, projectID)
		if err != nil {
			return err
		}
		if p.RunCommand == "" {
			return ErrNoRunCommand
		}
		if commit == "" {
			return ErrEmptyProject
		}
		now := c.unix()
		var busy bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM project_runs WHERE project_id = ? AND finished_at IS NULL AND started_at > ?)`,
			projectID, now-int64(patience.Seconds())).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrRunBusy
		}
		r = Run{ProjectID: projectID, AccountID: actorID, Author: actor.Name, Ref: sanitize.Line(ref),
			Commit: sanitize.Line(commit), Command: p.RunCommand, StartedAt: time.Unix(now, 0)}
		res, err := tx.Exec(`INSERT INTO project_runs (project_id, account_id, ref, commit_hash, command, started_at) VALUES (?, ?, ?, ?, ?, ?)`,
			r.ProjectID, r.AccountID, r.Ref, r.Commit, r.Command, now)
		if err != nil {
			return err
		}
		r.ID, _ = res.LastInsertId()
		return nil
	})
	return r, err
}

// FinishRun sparar resultatet av en körning som aktören startade, och
// lägger det som en rad i projektets kanal. Utskriften rensas från
// styrkoder. En körning kan bara avslutas en gång.
func (c *Core) FinishRun(actorID, runID int64, exitCode int, timedOut bool, duration time.Duration, output string) (Run, error) {
	var r Run
	var m Message
	var audience []int64
	output = sanitize.Code(output)
	if len(output) > runOutputMax {
		output = strings.ToValidUTF8(output[len(output)-runOutputMax:], "")
	}
	err := c.inTx(func(tx *sql.Tx) error {
		var err error
		if r, err = scanRun(tx.QueryRow(runQuery+`WHERE r.id = ? AND r.account_id = ?`, runID, actorID)); err != nil {
			return err
		}
		if r.Done {
			return ErrNotFound
		}
		now := c.unix()
		r.Done, r.ExitCode, r.TimedOut, r.Duration, r.Output = true, exitCode, timedOut, duration, output
		if _, err := tx.Exec(`UPDATE project_runs SET finished_at = ?, exit_code = ?, timed_out = ?, duration_ms = ?, output = ? WHERE id = ?`,
			now, exitCode, timedOut, duration.Milliseconds(), output, runID); err != nil {
			return err
		}
		var channelID int64
		err = tx.QueryRow(`SELECT id FROM channels WHERE project_id = ?`, r.ProjectID).Scan(&channelID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // projektet är borta, det finns ingen att berätta för
		}
		if err != nil {
			return err
		}
		body := fmt.Sprintf(runPrefix+"%s på %s@%s · %s", r.Command, r.Ref, r.Short(), r.Result())
		detail := runDetail(output)
		res, err := tx.Exec(`INSERT INTO messages (channel_id, account_id, body, detail, created_at) VALUES (?, ?, ?, ?, ?)`,
			channelID, actorID, body, detail, now)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		m = Message{ID: id, ChannelID: channelID, AccountID: actorID, Author: r.Author, Body: body, Detail: detail, At: time.Unix(now, 0)}
		audience, err = c.projectAudience(tx, r.ProjectID)
		return err
	})
	if err == nil && m.ID != 0 {
		c.opts.Notifier.MessagePosted(m, audience)
	}
	return r, err
}

// runPrefix börjar raden om en körning i projektets kanal.
const runPrefix = "▶ körde "

// runDetail är slutet av utskriften, så som det visas i kanalen.
func runDetail(output string) string {
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return ""
	}
	cut := len(lines) > runDetailRows
	if cut {
		lines = lines[len(lines)-runDetailRows:]
	}
	for i, line := range lines {
		if r := []rune(line); len(r) > runDetailCols {
			lines[i] = string(r[:runDetailCols]) + "…"
		}
	}
	if cut {
		lines = append([]string{"…"}, lines...)
	}
	return strings.Join(lines, "\n")
}

const runQuery = `
	SELECT r.id, r.project_id, r.account_id, a.name, r.ref, r.commit_hash, r.command, r.started_at,
	       r.finished_at IS NOT NULL, COALESCE(r.exit_code, 0), r.timed_out, r.duration_ms, r.output
	FROM project_runs r JOIN accounts a ON a.id = r.account_id `

func scanRun(row interface{ Scan(...any) error }) (Run, error) {
	var r Run
	var started, ms int64
	err := row.Scan(&r.ID, &r.ProjectID, &r.AccountID, &r.Author, &r.Ref, &r.Commit, &r.Command, &started,
		&r.Done, &r.ExitCode, &r.TimedOut, &ms, &r.Output)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.StartedAt, r.Duration = time.Unix(started, 0), time.Duration(ms)*time.Millisecond
	return r, err
}

// Runs ger projektets senaste körningar, nyast först. Alla medlemmar
// får se dem.
func (c *Core) Runs(actorID, projectID int64, limit int) ([]Run, error) {
	if _, _, err := c.member(c.db, actorID, projectID); err != nil {
		return nil, err
	}
	rows, err := c.db.Query(runQuery+`WHERE r.project_id = ? ORDER BY r.id DESC LIMIT ?`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}
