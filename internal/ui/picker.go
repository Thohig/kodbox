package ui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/edit"
	"kodbox/internal/repo"
	"kodbox/internal/sanitize"
)

// place är en plats i en av projektets filer.
type place struct {
	path string
	pos  edit.Pos
	text string // raden, eller en rad som beskriver platsen
}

// picker är en lista med platser att välja i. Antingen filtreras en
// färdig lista medan man skriver, eller så söker den när man trycker
// Enter.
type picker struct {
	input    textinput.Model
	all      []place
	shown    []place
	selected int
	paths    bool // visa filnamnen
	note     string

	search func(query string) (found []place, note string) // nil = filtrera
	ran    string                                          // det som listan är sökt på
}

func newFilter(prompt string, places []place, paths bool) *picker {
	return &picker{input: newInput(prompt, 100), all: places, shown: places, paths: paths}
}

func newSearch(query string, search func(string) ([]place, string)) *picker {
	p := &picker{input: newInput("Sök i alla filer: ", 100), paths: true, search: search}
	p.input.SetValue(query)
	p.input.CursorEnd()
	if query != "" {
		p.run()
	}
	return p
}

func (p *picker) run() {
	p.ran, p.selected = p.input.Value(), 0
	p.shown, p.note = p.search(p.ran)
}

func (p *picker) hints() string {
	enter := "gå dit"
	if p.search != nil && p.input.Value() != p.ran {
		enter = "sök"
	}
	return hintLine(hint("↑↓", "välj"), hint("Enter", enter), hint("Esc", "tillbaka"))
}

// update tar hand om en tangent eller en inklistring. chosen är platsen
// man valde, och closed att listan ska stängas.
func (p *picker) update(msg tea.Msg, rows int) (chosen *place, closed bool, cmd tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		last := max(len(p.shown)-1, 0)
		switch key.String() {
		case "esc":
			return nil, true, nil
		case "up":
			p.selected = max(p.selected-1, 0)
			return nil, false, nil
		case "down":
			p.selected = min(p.selected+1, last)
			return nil, false, nil
		case "pgup":
			p.selected = max(p.selected-rows, 0)
			return nil, false, nil
		case "pgdown":
			p.selected = min(p.selected+rows, last)
			return nil, false, nil
		case "enter":
			if p.search != nil && p.input.Value() != p.ran {
				p.run()
				return nil, false, nil
			}
			if len(p.shown) > 0 {
				return &p.shown[p.selected], false, nil
			}
			return nil, false, nil
		}
	}
	before := p.input.Value()
	p.input, cmd = p.input.Update(msg)
	if value := p.input.Value(); p.search == nil && value != before {
		p.shown, p.selected = nil, 0
		for _, item := range p.all {
			if value == "" || len(edit.Matches(item.text+" "+item.path, value)) > 0 {
				p.shown = append(p.shown, item)
			}
		}
	}
	return nil, false, cmd
}

func (p *picker) view(e *env) string {
	p.input.SetWidth(max(e.width-lipgloss.Width(p.input.Prompt)-2, 5))
	status := ""
	switch {
	case p.search != nil && p.input.Value() != p.ran:
		status = "Enter söker."
	case p.note != "":
		status = p.note
	case len(p.shown) == 0:
		status = "Inget hittades."
	}
	rows := max(e.bodyHeight()-3, 1)
	var b strings.Builder
	b.WriteString(ansi.Truncate(p.input.View(), e.width, "") + "\n" + styleDim.Render(ansi.Truncate(status, e.width, "…")) + "\n")
	start, end := window(len(p.shown), p.selected, rows)
	for i := start; i < end; i++ {
		item := p.shown[i]
		marker := "  "
		if i == p.selected {
			marker = styleKey.Render("› ")
		}
		where := itoa(item.pos.Line + 1)
		if p.paths {
			name := sanitize.Line(item.path)
			if room := max(e.width/2-len(where)-3, 8); len([]rune(name)) > room {
				r := []rune(name)
				name = "…" + string(r[len(r)-room+1:])
			}
			where = name + ":" + where
		}
		text := strings.TrimSpace(sanitize.Code(item.text))
		if i == p.selected {
			text = styleBold.Render(text)
		}
		b.WriteString(ansi.Truncate(marker+styleAccent.Render(where)+"  "+text, e.width, "…") + "\n")
	}
	return b.String()
}

// searchMax är hur många träffar en sökning i alla filer visar.
const searchMax = 500

// projectTexts är alla textfiler på en gren. Med drafts gäller det
// osparade i editorn före det som finns i arkivet; det är bara för den
// som har skrivrätt. Anroparen har kontrollerat behörigheten.
func projectTexts(e *env, project int64, branch string, drafts bool) (files []repo.Source, partial bool) {
	saved, partial, _ := e.deps.Repos.Texts(project, branch)
	if !drafts || e.deps.Docs == nil {
		return saved, partial
	}
	unsaved := e.deps.Docs.Unsaved(project, branch)
	files = make([]repo.Source, 0, len(saved)+len(unsaved))
	for _, f := range saved {
		if text, ok := unsaved[f.Path]; ok {
			f.Text = text
			delete(unsaved, f.Path)
		}
		files = append(files, f)
	}
	for _, name := range sortedKeys(unsaved) {
		files = append(files, repo.Source{Path: name, Text: unsaved[name]})
	}
	return files, partial
}

// searchTexts ger raderna där query står. first är filen som visas först.
func searchTexts(files []repo.Source, partial bool, first, query string) (found []place, note string) {
	if strings.TrimSpace(query) == "" {
		return nil, "Skriv något att söka efter."
	}
	lower := strings.ToLower(query)
	fold := lower == query
	look := func(f repo.Source) bool {
		if fold && !strings.Contains(strings.ToLower(f.Text), lower) || !fold && !strings.Contains(f.Text, query) {
			return true
		}
		for i, line := range strings.Split(f.Text, "\n") {
			cols := edit.Matches(line, query)
			if len(cols) == 0 {
				continue
			}
			if len(found) == searchMax {
				return false
			}
			if r := []rune(line); len(r) > 300 {
				line = string(r[:300])
			}
			found = append(found, place{f.Path, edit.Pos{Line: i, Col: cols[0]}, line})
		}
		return true
	}
	all := true
	for _, f := range files {
		if f.Path == first {
			all = look(f)
		}
	}
	for _, f := range files {
		if f.Path != first && all {
			all = look(f)
		}
	}
	switch {
	case !all:
		note = "Visar de första " + itoa(searchMax) + " raderna."
	case len(found) == 0:
		note = "Finns inte i någon fil."
	case len(found) == 1:
		note = "1 rad"
	default:
		note = itoa(len(found)) + " rader"
	}
	if partial {
		note += " Projektet är stort, så alla filer kom inte med."
	}
	return found, note
}
