package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"kodbox/internal/core"
	"kodbox/internal/repo"
	"kodbox/internal/sanitize"
)

const historyPage = 100

// history visar projektets commits, och ändringarna i en vald commit.
type history struct {
	env      *env
	p        core.Project
	branches []string
	rev      string
	commits  []repo.Commit
	more     bool
	selected int
	message  string

	// När en commit är öppen:
	open  string // hashen, tom när listan visas
	pager pager
}

func newHistory(e *env, projectID int64) *history {
	h := &history{env: e}
	h.p.ID = projectID
	h.load()
	return h
}

func resumeHistory(e *env, pos Position) *history {
	h := &history{env: e, rev: pos.Rev}
	h.p.ID = pos.Project
	h.load()
	if pos.Path != "" && h.message == "" {
		h.show(pos.Path)
		h.pager.top = pos.Offset
	}
	return h
}

func (h *history) position() Position {
	return Position{Screen: "history", Project: h.p.ID, Rev: h.rev, Path: h.open, Offset: h.pager.top}
}

// load kontrollerar att användaren får se projektet och hämtar den
// första sidan av historiken.
func (h *history) load() {
	p, err := h.env.deps.Core.Project(h.env.account.ID, h.p.ID)
	if err != nil {
		h.message, h.commits, h.open = "Projektet finns inte, eller så är du inte längre med i det.", nil, ""
		return
	}
	h.p = p
	repos := h.env.deps.Repos
	h.branches, _ = repos.Branches(p.ID)
	if len(h.branches) == 0 {
		h.message = "Arkivet är tomt. Skicka dit kod med git push."
		return
	}
	found := false
	for _, b := range h.branches {
		found = found || b == h.rev
	}
	if !found {
		h.rev = h.branches[0]
	}
	h.commits, err = repos.Log(p.ID, h.rev, 0, historyPage)
	if err != nil {
		h.message = "Det gick inte att läsa historiken."
		return
	}
	h.more, h.selected, h.message = len(h.commits) == historyPage, 0, ""
}

func (h *history) loadMore() {
	if !h.more {
		return
	}
	older, err := h.env.deps.Repos.Log(h.p.ID, h.rev, len(h.commits), historyPage)
	if err != nil {
		h.more = false
		return
	}
	h.commits = append(h.commits, older...)
	h.more = len(older) == historyPage
}

// show öppnar en commit. Medlemskapet kontrolleras igen först.
func (h *history) show(hash string) {
	if _, err := h.env.deps.Core.Project(h.env.account.ID, h.p.ID); err != nil {
		h.load()
		return
	}
	c, diff, truncated, err := h.env.deps.Repos.Show(h.p.ID, hash)
	if err != nil {
		h.message = "Hittar inte den commiten."
		return
	}
	lines := []string{
		styleKey.Render("commit " + c.Hash),
		styleDim.Render("Av:  ") + sanitize.Line(c.Author),
		styleDim.Render("När: ") + clock(c.When),
		"",
	}
	for _, line := range strings.Split(sanitize.Code(c.Message), "\n") {
		lines = append(lines, "    "+line)
	}
	lines = append(lines, "")
	lines = append(lines, colorDiff(diff)...)
	if truncated {
		lines = append(lines, "", styleDim.Render("… ändringen är större än så här. Resten visas inte."))
	}
	h.open, h.pager = hash, pager{lines: lines}
}

func (h *history) title() string {
	if h.open != "" {
		return h.p.Name + " · " + h.open[:min(len(h.open), 7)]
	}
	return h.p.Name + " · Historik"
}

func (h *history) hints() string {
	if h.open != "" {
		if h.env.narrow() {
			return hintLine(hint("↑↓←→", "bläddra"), hint("Esc", "tillbaka"))
		}
		return hintLine(hint("↑↓ PgUp/PgDn", "bläddra"), hint("←→", "sidled"), hint("Esc", "tillbaka"))
	}
	hints := []string{hint("↑↓", "välj"), hint("Enter", "visa ändringen")}
	if len(h.branches) > 1 {
		hints = append(hints, hint("G", "gren"))
	}
	return hintLine(append(hints, hint("Esc", "tillbaka"))...)
}

func (h *history) rows() int { return max(h.env.bodyHeight()-2, 1) }

func (h *history) update(msg tea.Msg) (screen, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return h, nil
	}
	if h.open != "" {
		if key.String() == "esc" || key.String() == "q" || key.String() == "backspace" {
			h.open = ""
			return h, nil
		}
		h.pager.update(key, h.env.bodyHeight())
		return h, nil
	}
	id := h.p.ID
	switch strings.ToLower(key.String()) {
	case "esc", "backspace":
		return h, goTo(func(e *env) *project { return newProject(e, id) })
	case "up", "k":
		h.selected = max(h.selected-1, 0)
	case "down", "j":
		h.selected++
	case "pgup":
		h.selected = max(h.selected-h.rows(), 0)
	case "pgdown":
		h.selected += h.rows()
	case "g":
		for i, b := range h.branches {
			if b == h.rev && len(h.branches) > 1 {
				h.rev = h.branches[(i+1)%len(h.branches)]
				h.load()
				break
			}
		}
	case "enter":
		if h.selected < len(h.commits) {
			h.show(h.commits[h.selected].Hash)
		}
	}
	if h.selected >= len(h.commits)-1 {
		h.loadMore()
	}
	h.selected = min(h.selected, max(len(h.commits)-1, 0))
	return h, nil
}

func (h *history) view() string {
	e := h.env
	if h.open != "" {
		return h.pager.view(e.width, e.bodyHeight())
	}
	if h.message != "" {
		return styleError.Render(wrap(h.message, e.width)) + "\n\n" + styleDim.Render("Esc tar dig tillbaka.")
	}
	var b strings.Builder
	b.WriteString(styleDim.Render("gren ") + styleAccent.Render(h.rev) + "\n\n")
	start, end := window(len(h.commits), h.selected, h.rows())
	for i := start; i < end; i++ {
		c := h.commits[i]
		subject := sanitize.Line(c.Subject)
		meta := styleDim.Render(c.Short()+" "+clock(c.When)+" ") + nameColor(c.Author).Render(sanitize.Line(c.Author)) + " "
		if e.narrow() {
			meta = styleDim.Render(c.Short() + " ")
		}
		if i == h.selected {
			b.WriteString(styleKey.Render("› ") + meta + styleBold.Render(subject) + "\n")
		} else {
			b.WriteString("  " + meta + subject + "\n")
		}
	}
	return b.String()
}
