package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/door"
	"kodbox/internal/sanitize"
)

// doorDone kommer när en door har lämnat tillbaka terminalen.
type doorDone struct{ err error }

// doors listar programmen som går att starta inifrån Kodbox.
type doors struct {
	env      *env
	list     []door.Door
	selected int
	message  string
	good     bool
}

func newDoors(e *env) *doors {
	return &doors{env: e, list: e.deps.Doors.List()}
}

func (d *doors) title() string      { return "Doors" }
func (d *doors) position() Position { return Position{Screen: "doors"} }
func (d *doors) hints() string {
	return hintLine(hint("↑↓", "välj"), hint("Enter", "gå in"), hint("Esc", "meny"))
}

func (d *doors) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case doorDone:
		d.message, d.good = "Välkommen tillbaka.", true
		if msg.err != nil {
			d.message, d.good = "Dörren stängdes med ett fel: "+sanitize.Line(msg.err.Error()), false
		}
		return d, nil
	case tea.KeyPressMsg:
		d.message = ""
		switch msg.String() {
		case "esc", "q":
			return d, goTo(newMenu)
		case "up", "k":
			d.selected = max(d.selected-1, 0)
		case "down", "j":
			d.selected = min(d.selected+1, max(len(d.list)-1, 0))
		case "enter":
			return d, d.open()
		}
	}
	return d, nil
}

// open startar den valda dörren. Att kontot får det kontrolleras här
// och inte i menyn, så att en avstängd funktion gäller direkt.
func (d *doors) open() tea.Cmd {
	e := d.env
	if d.selected >= len(d.list) {
		return nil
	}
	account, err := e.deps.Core.DoorAccess(e.account.ID)
	if err != nil {
		var cmd tea.Cmd
		d.message, cmd = fail(err)
		d.message, d.good = capitalizeFirst(d.message)+".", false
		return cmd
	}
	if e.conn.Door == nil {
		d.message, d.good = "Doors går inte att starta härifrån.", false
		return nil
	}
	who := door.Caller{AccountID: account.ID, Name: account.Name, Sysop: account.IsSysop()}
	return e.conn.Door(d.list[d.selected].Program, who, door.Window{Width: e.width, Height: e.height},
		func(err error) tea.Msg { return doorDone{err} })
}

func (d *doors) view() string {
	e := d.env
	var b strings.Builder
	if len(d.list) == 0 {
		return styleDim.Render("Det finns inga doors på den här servern än.")
	}
	start, end := window(len(d.list), d.selected, max(e.bodyHeight()-3, 1))
	for i := start; i < end; i++ {
		item := d.list[i]
		line := sanitize.Line(item.Title)
		if item.Description != "" && !e.narrow() {
			line += styleDim.Render("  " + sanitize.Line(item.Description))
		}
		if i == d.selected {
			b.WriteString(styleKey.Render("› ") + styleBold.Render(ansi.Truncate(line, e.width-2, "…")) + "\n")
		} else {
			b.WriteString("  " + ansi.Truncate(line, e.width-2, "…") + "\n")
		}
	}
	if e.narrow() && d.selected < len(d.list) {
		b.WriteString("\n" + styleDim.Render(wrap(sanitize.Line(d.list[d.selected].Description), e.width)) + "\n")
	}
	if d.message != "" {
		style := styleError
		if d.good {
			style = styleGood
		}
		b.WriteString("\n" + style.Render(wrap(d.message, e.width)))
	}
	return b.String()
}
