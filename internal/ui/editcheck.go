package ui

import (
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/edit"
)

// Kodkontrollen i editorn. Den väntar tills ingen har skrivit på en
// stund: kod är nästan alltid fel mitt i en rad, och ett fel som blinkar
// fram vid varje tangent stör mer än det hjälper.

const checkDelay = 700 * time.Millisecond

type checker struct {
	version int64 // texten som väntar på kontroll, eller är kontrollerad
	done    bool
	found   []edit.Problem
	asked   bool // felen kommer från riktiga Python
}

// checkTick kommer när texten kan ha varit orörd tillräckligt länge.
type checkTick struct {
	owner   *editor
	version int64
}

func (ed *editor) checkNow() {
	if edit.CanCheck(ed.room.Key.Path) {
		if ed.check.asked && ed.check.version == ed.room.Version() {
			return // Python har redan svarat om just den här texten
		}
		ed.check.found, ed.check.version = ed.room.Problems(ed.room.Key.Path)
		ed.check.done = true
	}
}

// update tar hand om en händelse, och beställer en ny kontroll om texten
// har ändrats.
func (ed *editor) update(msg tea.Msg) (screen, tea.Cmd) {
	if tick, ok := msg.(checkTick); ok {
		if tick.owner == ed && !ed.closed && tick.version == ed.room.Version() {
			ed.checkNow()
		}
		return ed, nil
	}
	next, cmd := ed.handle(msg)
	if version := ed.room.Version(); version != ed.check.version && edit.CanCheck(ed.room.Key.Path) {
		ed.check = checker{version: version}
		wait := tea.Tick(checkDelay, func(time.Time) tea.Msg { return checkTick{ed, version} })
		cmd = tea.Batch(cmd, wait)
	}
	return next, cmd
}

// problems är felen som ska visas, om texten är kontrollerad som den
// ser ut nu.
func (ed *editor) problems() []edit.Problem {
	if !ed.check.done || ed.check.version != ed.room.Version() {
		return nil
	}
	return ed.check.found
}

var problemStyle = lipgloss.NewStyle().Foreground(red).Bold(true).Underline(true)

// problemLine är raden längst ner: felet på raden man står på, annars
// det första.
func (ed *editor) problemLine(problems []edit.Problem, line int) string {
	show := problems[0]
	for _, p := range problems {
		if p.Pos.Line == line {
			show = p
			break
		}
	}
	tail := ""
	if len(problems) > 1 {
		tail = " · " + itoa(len(problems)) + " fel, ^N nästa"
	} else if show.Pos.Line != line {
		tail = " · ^N gå dit"
	}
	text := ansi.Truncate("Rad "+itoa(show.Pos.Line+1)+": "+plainText(show.Text), max(ed.env.width-ansi.StringWidth(tail), 1), "…")
	return styleError.Render(text) + styleDim.Render(tail)
}

// nextProblem går till nästa syntaxfel, eller om det inte finns något
// till nästa plats i utskriften från en provkörning.
func (ed *editor) nextProblem() tea.Cmd {
	ed.checkNow()
	if len(ed.problems()) == 0 {
		if cmd, ok := ed.nextPlace(); ok {
			return cmd
		}
	}
	if !edit.CanCheck(ed.room.Key.Path) {
		ed.message, ed.good = "Inga fel att gå till. Ctrl+P provkör.", true
		return nil
	}
	problems := ed.problems()
	if len(problems) == 0 {
		if edit.IsPython(ed.room.Key.Path) && !ed.check.asked {
			return ed.askPython()
		}
		ed.message, ed.good = "Inga syntaxfel.", true
		return nil
	}
	at := ed.cursor()
	for _, p := range problems {
		if less(at, p.Pos) {
			ed.jump(p.Pos)
			return nil
		}
	}
	ed.jump(problems[0].Pos)
	return nil
}

func (ed *editor) format() {
	if !edit.IsGo(ed.room.Key.Path) {
		ed.message, ed.good = "Det går bara att formatera Go här.", false
		return
	}
	changed, err := ed.room.Format(ed.id)
	switch {
	case errors.Is(err, edit.ErrSyntax):
		ed.nextProblem() // felet står längst ner
	case errors.Is(err, edit.ErrTooLarge):
		ed.tooLarge()
	case err != nil:
		ed.message, ed.good = "Filen är för stor för att formateras här.", false
	case changed:
		ed.message, ed.good = "Formaterat. Ctrl+Z ångrar.", true
	default:
		ed.message, ed.good = "Koden är redan formaterad.", true
	}
}

// brokenLine är raden med det första syntaxfelet i texten, från ett.
// Noll är att det inte finns något.
func (ed *editor) brokenLine(text string) int {
	if problems := edit.Check(ed.room.Key.Path, text); len(problems) > 0 {
		return problems[0].Pos.Line + 1
	}
	return 0
}
