package ui

import (
	"errors"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"kodbox/internal/core"
)

// guest är kodskärmen: det enda en okänd nyckel kommer åt. Med en giltig
// inbjudningskod får man välja namn och får ett konto. Med en nyckelkod
// läggs nyckeln till på kontot som skapade koden.
type guest struct {
	env      *env
	input    textinput.Model
	code     string // satt när en inbjudningskod har godkänts och namnet ska väljas
	message  string
	attempts int
}

func newGuest(e *env) *guest {
	return &guest{env: e, input: newInput("Kod: ", 40)}
}

func (g *guest) title() string {
	if g.code != "" {
		return "Välj namn"
	}
	return "Inbjudan"
}

func (g *guest) hints() string {
	return hintLine(hint("Enter", "fortsätt"), hint("Ctrl+C", "lägg på"))
}

func (g *guest) update(msg tea.Msg) (screen, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "enter" {
		value := strings.TrimSpace(g.input.Value())
		g.input.Reset()
		if value == "" {
			return g, nil
		}
		if g.code == "" {
			return g.submitCode(value)
		}
		return g.submitName(value)
	}
	var cmd tea.Cmd
	g.input, cmd = g.input.Update(msg)
	return g, cmd
}

func (g *guest) submitCode(code string) (screen, tea.Cmd) {
	limits := g.env.deps.Limits
	g.attempts++
	if g.attempts > limits.CodeAttemptsPerConnection || !g.env.deps.CodeRate.Allow(g.env.conn.IP) {
		return g, hangUp("För många kodförsök. Försök igen senare.")
	}
	kind, err := g.env.deps.Core.CheckCode(code)
	if err != nil {
		g.message = err.Error()
		return g, nil
	}
	if kind == core.CodeKey {
		account, err := g.env.deps.Core.AddKeyWithCode(code, g.env.conn.Key)
		if err != nil {
			g.message = err.Error()
			return g, nil
		}
		return g.enter(account)
	}
	g.code, g.message, g.attempts = code, "", 0
	g.input = newInput("Namn: ", 16)
	return g, nil
}

func (g *guest) submitName(name string) (screen, tea.Cmd) {
	g.attempts++
	if g.attempts > 10 {
		return g, hangUp("För många försök. Ring upp igen.")
	}
	account, err := g.env.deps.Core.Register(g.code, name, g.env.conn.Key)
	if errors.Is(err, core.ErrBadCode) {
		// Koden hann gå ut eller användas av någon annan.
		g.code, g.message, g.attempts = "", err.Error(), 0
		g.input = newInput("Kod: ", 40)
		return g, nil
	}
	if err != nil {
		g.message = err.Error()
		return g, nil
	}
	return g.enter(account)
}

// enter gör gästen till en inloggad session och går till menyn.
func (g *guest) enter(account core.Account) (screen, tea.Cmd) {
	client, err := g.env.conn.Join(account)
	if err != nil {
		return g, hangUp("Kontot är klart, men " + err.Error() + ". Ring upp igen.")
	}
	g.env.account, g.env.client = account, client
	return g, goTo(newMenu(g.env))
}

func (g *guest) view() string {
	e := g.env
	var b strings.Builder
	b.WriteString(banner(e.width, e.bodyHeight() >= 20))
	b.WriteString("\n\n")
	if g.code == "" {
		b.WriteString(wrap("Välkommen! Din nyckel är inte känd här:", e.width) + "\n")
		b.WriteString(styleDim.Render(wrap(core.Fingerprint(e.conn.Key), e.width)) + "\n\n")
		b.WriteString(wrap("Skriv din inbjudningskod. Har du redan ett konto skriver du en nyckelkod därifrån, eller ansluter med rätt nyckel.", e.width))
	} else {
		b.WriteString(styleGood.Render("Koden gäller!") + "\n\n")
		b.WriteString(wrap("Välj ett namn: 2–16 tecken, bokstäver, siffror, - och _.", e.width))
	}
	b.WriteString("\n\n")
	g.input.SetWidth(max(e.width-len(g.input.Prompt)-2, 5))
	b.WriteString(g.input.View())
	if g.message != "" {
		b.WriteString("\n\n" + styleError.Render(wrap(g.message, e.width)))
	}
	return b.String()
}
