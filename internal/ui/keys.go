package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"kodbox/internal/core"
)

// keys är "Mina nycklar": kontots SSH-nycklar, en kod för att lägga till
// en nyckel från en ny enhet, och borttagning av en nyckel.
type keys struct {
	env      *env
	list     []core.Key
	selected int
	confirm  bool
	code     string
	message  string
}

func newKeys(e *env) *keys {
	k := &keys{env: e}
	k.load()
	return k
}

func (k *keys) load() tea.Cmd {
	list, err := k.env.deps.Core.Keys(k.env.account.ID)
	if err != nil {
		var cmd tea.Cmd
		k.message, cmd = fail(err)
		return cmd
	}
	k.list = list
	k.selected = min(k.selected, max(len(list)-1, 0))
	return nil
}

func (k *keys) title() string { return "Mina nycklar" }

func (k *keys) hints() string {
	if k.confirm {
		return hintLine(hint("J", "ja, ta bort"), hint("N", "nej"))
	}
	if k.env.narrow() {
		return hintLine(hint("N", "ny enhet"), hint("T", "ta bort"), hint("Esc", "bakåt"))
	}
	return hintLine(hint("N", "ny enhet"), hint("↑↓", "välj"), hint("T", "ta bort"), hint("Esc", "tillbaka"))
}

func (k *keys) current(key core.Key) bool {
	return key.Fingerprint == core.Fingerprint(k.env.conn.Key)
}

func (k *keys) update(msg tea.Msg) (screen, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return k, nil
	}
	if k.confirm {
		k.confirm = false
		if strings.ToLower(key.String()) != "j" {
			return k, nil
		}
		// Tar man bort nyckeln man är inne med bryter hubben den här
		// sessionen, precis som alla andra sessioner med den nyckeln.
		if err := k.env.deps.Core.RemoveKey(k.env.account.ID, k.list[k.selected].ID); err != nil {
			var cmd tea.Cmd
			k.message, cmd = fail(err)
			return k, cmd
		}
		return k, k.load()
	}
	k.message = ""
	switch strings.ToLower(key.String()) {
	case "esc":
		return k, goTo(newMenu)
	case "up":
		k.selected = max(k.selected-1, 0)
	case "down":
		k.selected = min(k.selected+1, len(k.list)-1)
	case "n":
		code, err := k.env.deps.Core.CreateKeyCode(k.env.account.ID)
		if err != nil {
			var cmd tea.Cmd
			k.message, cmd = fail(err)
			return k, cmd
		}
		k.code = code
	case "t":
		if len(k.list) <= 1 {
			k.message = core.ErrLastKey.Error()
			return k, nil
		}
		k.confirm = true
	}
	return k, nil
}

func (k *keys) view() string {
	e := k.env
	var b strings.Builder
	for i, key := range k.list {
		marker := "  "
		if i == k.selected {
			marker = styleKey.Render("› ")
		}
		fp := key.Fingerprint
		if e.narrow() && len(fp) > 23 {
			fp = fp[:23] + "…"
		}
		line := marker + styleBold.Render(fp)
		if k.current(key) {
			line += styleAccent.Render(" (den här)")
		}
		used := "aldrig använd"
		if !key.LastUsedAt.IsZero() {
			used = "senast använd " + clock(key.LastUsedAt)
		}
		b.WriteString(line + "\n    " + styleDim.Render(key.Label) + "\n    " + styleDim.Render(used) + "\n")
	}
	if k.confirm {
		warning := "Ta bort nyckeln? Sessioner som är inne med den bryts."
		if k.current(k.list[k.selected]) {
			warning = "Ta bort nyckeln du är inne med? Den här sessionen bryts."
		}
		b.WriteString("\n" + styleKey.Render(wrap(warning+" [J/N]", e.width)) + "\n")
	}
	if k.code != "" {
		b.WriteString("\n" + "Nyckelkod:\n" + styleKey.Render(k.code) + "\n")
		b.WriteString(styleDim.Render(wrap(fmt.Sprintf("Anslut från den nya enheten och skriv koden på kodskärmen. Då läggs enhetens nyckel till på kontot %s. Gäller en gång, i sju dagar.", e.account.Name), e.width)) + "\n")
	}
	if k.message != "" {
		b.WriteString("\n" + styleError.Render(wrap(k.message, e.width)))
	}
	return b.String()
}

func (*keys) position() Position { return Position{Screen: "keys"} }
