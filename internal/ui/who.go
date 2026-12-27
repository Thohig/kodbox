package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"kodbox/internal/hub"
)

// who visar vilka som är inne just nu. Listan uppdateras direkt när
// någon ringer upp eller lägger på.
type who struct {
	env    *env
	online []hub.Presence
}

func newWho(e *env) *who {
	return &who{env: e, online: e.deps.Hub.Online()}
}

func (w *who) title() string { return "Vilka är inne" }

func (w *who) hints() string { return hintLine(hint("Esc", "tillbaka")) }

func (w *who) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case hub.PresenceChanged:
		w.online = w.env.deps.Hub.Online()
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "q", "enter":
			return w, goTo(newMenu)
		}
	}
	return w, nil
}

func (w *who) view() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", styleTitle.Render(fmt.Sprintf("%d inne just nu", len(w.online))))
	room := max(w.env.bodyHeight()-3, 1)
	for i, p := range w.online {
		if i == room {
			b.WriteString(styleDim.Render(fmt.Sprintf("  … och %d till", len(w.online)-room)))
			break
		}
		name := styleBold.Render(p.Name)
		if p.AccountID == w.env.account.ID {
			name = styleAccent.Render(p.Name) + styleDim.Render(" (du)")
		}
		line := "  " + name
		if p.Doing != "" && p.AccountID != w.env.account.ID {
			line += "  " + p.Doing
		}
		line += styleDim.Render("  sedan " + clock(p.Since))
		if p.Sessions > 1 {
			line += styleDim.Render(fmt.Sprintf(", %d enheter", p.Sessions))
		}
		if p.Away {
			away := "  borta sedan " + clock(p.AwaySince)
			if p.Reason != "" {
				away += ": " + p.Reason
			}
			line = "  " + styleDim.Render(p.Name) + styleDim.Render("  sedan "+clock(p.Since)+away)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (*who) position() Position { return Position{Screen: "who"} }
