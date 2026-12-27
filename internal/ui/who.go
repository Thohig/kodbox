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

	message string
}

func newWho(e *env) *who {
	return &who{env: e, online: e.deps.Hub.Online()}
}

func (w *who) title() string { return "Vilka är inne" }

func (w *who) hints() string {
	what := "slå på pling"
	if w.env.account.Chime {
		what = "stäng av pling"
	}
	return hintLine(hint("P", what), hint("Esc", "tillbaka"))
}

// toggleChime slår av eller på signalen när någon ringer upp. När den
// slås på hörs den en gång, så att man vet om terminalen ger ljud.
func (w *who) toggleChime() tea.Cmd {
	account, err := w.env.deps.Core.SetChime(w.env.account.ID, !w.env.account.Chime)
	if err != nil {
		var cmd tea.Cmd
		w.message, cmd = fail(err)
		return cmd
	}
	w.env.account = account
	if !account.Chime {
		w.message = "Plinget är avstängt."
		return nil
	}
	w.message = "Det plingar när någon ringer upp. Hördes inget nu är ljudet avstängt i din terminal."
	return tea.Raw("\a")
}

func (w *who) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case hub.PresenceChanged:
		w.online = w.env.deps.Hub.Online()
	case tea.KeyPressMsg:
		w.message = ""
		switch strings.ToLower(msg.String()) {
		case "p":
			return w, w.toggleChime()
		case "esc", "q", "enter":
			return w, goTo(newMenu)
		}
	}
	return w, nil
}

func (w *who) view() string {
	var b strings.Builder
	message := ""
	if w.message != "" {
		message = styleDim.Render(wrap(w.message, w.env.width)) + "\n\n"
	}
	b.WriteString(message)
	fmt.Fprintf(&b, "%s\n\n", styleTitle.Render(fmt.Sprintf("%d inne just nu", len(w.online))))
	room := max(w.env.bodyHeight()-3-strings.Count(message, "\n"), 1)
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
