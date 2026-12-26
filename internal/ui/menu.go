package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// menu är välkomstskärmen och huvudmenyn.
type menu struct {
	env *env
}

func newMenu(e *env) *menu { return &menu{env: e} }

func (m *menu) title() string { return "Huvudmeny" }

func (m *menu) hints() string { return hintLine(hint("L", "lägg på")) }

func (m *menu) update(msg tea.Msg) (screen, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch strings.ToLower(key.String()) {
		case "l", "q":
			return m, hangUp(goodbye(m.env))
		}
	}
	return m, nil
}

func (m *menu) view() string {
	e := m.env
	return banner(e.width, e.bodyHeight() >= 20) + "\n\n" +
		"Välkommen, " + styleAccent.Render(e.account.Name) + "!"
}
