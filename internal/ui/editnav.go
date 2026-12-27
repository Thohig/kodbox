package ui

import (
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/edit"
	"kodbox/internal/repo"
)

func sortedKeys(m map[string]string) []string { return slices.Sorted(maps.Keys(m)) }

// Hitta i projektet från editorn: funktioner, definitioner, sökning i
// alla filer, och tillbaka igen.

const trailMax = 50

func (ed *editor) here() place { return place{path: ed.room.Key.Path, pos: ed.cursor()} }

// visit går till en plats i projektet och kommer ihåg var man var.
func (ed *editor) visit(to place) tea.Cmd {
	ed.trail = append(ed.trail, ed.here())
	if len(ed.trail) > trailMax {
		ed.trail = ed.trail[1:]
	}
	return ed.open(to)
}

// open går till en plats utan att lägga den gamla på minnet. En annan
// fil öppnas i en ny editor, som tar över provkörningen.
func (ed *editor) open(to place) tea.Cmd {
	if to.path == ed.room.Key.Path {
		ed.jump(to.pos)
		return nil
	}
	project, branch, trail, run, find := ed.p.ID, ed.room.Key.Branch, ed.trail, ed.run, ed.find.query
	ed.run = nil // annars avbryts den när den här editorn stängs
	return goTo(func(e *env) screen {
		s := openEditor(e, project, branch, to.path)
		next, ok := s.(*editor)
		if !ok {
			run.stop()
			return s
		}
		next.trail, next.run, next.find.query = trail, run, find
		next.jump(to.pos)
		return next
	})
}

func (ed *editor) goBack() tea.Cmd {
	if len(ed.trail) == 0 {
		ed.message, ed.good = "Det finns inget att gå tillbaka till.", true
		return nil
	}
	to := ed.trail[len(ed.trail)-1]
	ed.trail = ed.trail[:len(ed.trail)-1]
	return ed.open(to)
}

func (ed *editor) texts() ([]repo.Source, bool) {
	return projectTexts(ed.env, ed.p.ID, ed.room.Key.Branch, true)
}

// searchProject söker i alla filer på grenen, även i det osparade.
func (ed *editor) searchProject(query string) {
	ed.mode = editorPick
	ed.pick = newSearch(query, func(query string) ([]place, string) {
		files, partial := ed.texts()
		return searchTexts(files, partial, ed.room.Key.Path, query)
	})
}

// listSymbols visar funktionerna och typerna i filen.
func (ed *editor) listSymbols() {
	symbols, ok := edit.Symbols(ed.room.Key.Path, ed.room.Text())
	if !ok || len(symbols) == 0 {
		ed.message, ed.good = "Jag hittar inga funktioner i filen.", false
		return
	}
	places := make([]place, 0, len(symbols))
	selected, own := 0, ed.cursor().Line
	for i, s := range symbols {
		places = append(places, place{ed.room.Key.Path, s.Pos, s.Text})
		if s.Pos.Line <= own {
			selected = i // den man står i
		}
	}
	ed.mode = editorPick
	ed.pick = newFilter("Gå till: ", places, false)
	ed.pick.selected = selected
}

// findDefinition går till där ordet vid markören definieras, i filen
// eller i en annan fil av samma slag. Finns det flera får man välja.
func (ed *editor) findDefinition() tea.Cmd {
	at, word := ed.cursor(), ""
	if line := ed.room.View(ed.id, at.Line, 1).Lines; len(line) == 1 {
		word = edit.WordAt(line[0], at.Col)
	}
	if word == "" {
		ed.message, ed.good = "Ställ markören på ett namn först.", false
		return nil
	}
	own := ed.room.Key.Path
	var places []place
	look := func(name, text string) {
		symbols, _ := edit.Symbols(name, text)
		for _, s := range symbols {
			if s.Name == word {
				places = append(places, place{name, s.Pos, s.Text})
			}
		}
	}
	look(own, ed.room.Text())
	files, _ := ed.texts()
	for _, f := range files {
		// Texten kollas först: då behöver bara några få filer tolkas.
		if f.Path != own && edit.SameType(f.Path, own) && strings.Contains(f.Text, word) {
			look(f.Path, f.Text)
		}
	}
	switch len(places) {
	case 0:
		ed.message, ed.good = "Hittar ingen definition av "+word+" i projektet.", false
	case 1:
		return ed.visit(places[0])
	default:
		ed.mode = editorPick
		ed.pick = newFilter(word+": ", places, true)
	}
	return nil
}

func (ed *editor) updatePick(msg tea.Msg) tea.Cmd {
	chosen, closed, cmd := ed.pick.update(msg, ed.rows())
	if chosen != nil {
		ed.mode = editorTyping
		return ed.visit(*chosen)
	}
	if closed {
		ed.mode = editorTyping
	}
	return cmd
}

// Komplettering: orden visas på raden längst ner, och Enter väljer.

type completion struct {
	first    string   // det som var skrivet när förslagen togs fram
	prefix   string   // det som är skrivet nu
	words    []string // alla förslag från början
	shown    []string // de som passar det som är skrivet nu
	selected int
}

// prefix är början av ordet vid markören.
func (ed *editor) prefix() (string, edit.Pos) {
	at := ed.cursor()
	line := ed.room.View(ed.id, at.Line, 1).Lines
	if len(line) == 0 {
		return "", at
	}
	return edit.Prefix(line[0], at.Col), at
}

// complete föreslår ord. Svaret är falskt om det inte finns något att
// föreslå. Finns det bara ett ord skrivs det direkt.
func (ed *editor) complete(shortest int) bool {
	prefix, at := ed.prefix()
	if len([]rune(prefix)) < shortest {
		return false
	}
	var others []string
	files, _ := ed.texts()
	for _, f := range files {
		if f.Path != ed.room.Key.Path && edit.SameType(f.Path, ed.room.Key.Path) {
			others = append(others, f.Text)
		}
	}
	words := edit.Complete(ed.room.Key.Path, prefix, ed.room.Text(), at.Line, others, 50)
	switch len(words) {
	case 0:
		return false
	case 1:
		ed.finishWord(prefix, words[0])
	default:
		ed.mode = editorComplete
		ed.comp = completion{first: prefix, prefix: prefix, words: words, shown: words}
	}
	return true
}

func (ed *editor) finishWord(prefix, word string) {
	ed.write(func(before string) (int, string) {
		if !strings.HasSuffix(before, prefix) {
			return 0, "" // någon annan har ändrat just här
		}
		return len([]rune(prefix)), word
	})
}

func (ed *editor) updateComplete(msg tea.KeyPressMsg) tea.Cmd {
	c := &ed.comp
	switch msg.String() {
	case "tab", "down", "right":
		c.selected = (c.selected + 1) % len(c.shown)
		return nil
	case "shift+tab", "up", "left":
		c.selected = (c.selected + len(c.shown) - 1) % len(c.shown)
		return nil
	case "enter":
		ed.mode = editorTyping
		ed.finishWord(c.prefix, c.shown[c.selected])
		return nil
	case "esc":
		ed.mode = editorTyping
		return nil
	}
	// Allt annat gör det brukar. Skriver man vidare på ordet blir
	// förslagen färre, annars försvinner de.
	ed.mode = editorTyping
	cmd := ed.key(msg)
	prefix, _ := ed.prefix()
	if ed.mode != editorTyping || !strings.HasPrefix(prefix, c.first) {
		return cmd
	}
	var shown []string
	for _, word := range c.words {
		if len(word) > len(prefix) && strings.HasPrefix(strings.ToLower(word), strings.ToLower(prefix)) {
			shown = append(shown, word)
		}
	}
	if len(shown) > 0 {
		ed.mode = editorComplete
		c.prefix, c.shown, c.selected = prefix, shown, 0
	}
	return cmd
}

func (ed *editor) completeLine() string {
	c := ed.comp
	width := ed.env.width
	size := func(from, to int) (n int) {
		for _, word := range c.shown[from : to+1] {
			n += ansi.StringWidth(word) + 2
		}
		return n
	}
	from := 0
	for from < c.selected && size(from, c.selected) > width {
		from++
	}
	var b strings.Builder
	for i := from; i < len(c.shown); i++ {
		style := lipgloss.NewStyle()
		if i == c.selected {
			style = ownCursor
		}
		b.WriteString(style.Render(" " + c.shown[i] + " "))
	}
	return ansi.Truncate(b.String(), width, "…")
}

// showDiff visar vad som skiljer mot arkivet, innan man sparar.
func (ed *editor) showDiff() {
	key := ed.room.Key
	file, err := ed.env.deps.Repos.File(ed.p.ID, key.Branch, key.Path)
	text, _ := ed.room.Content()
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	diff := ""
	if err != nil && file.Size > 0 || file.Binary {
		diff = "Filen i arkivet går inte att visa här."
	} else if diff = repo.Diff(file.Text, text); diff == "" {
		diff = "Texten är samma som i arkivet."
	}
	if len(diff) > 256<<10 {
		diff = strings.ToValidUTF8(diff[:256<<10], "") + "\n… resten visas inte."
	}
	ed.mode, ed.pager = editorDiff, pager{lines: colorDiff(diff)}
}

// editorKeys är alla tangenter i editorn, för hjälpen.
var editorKeys = [][2]string{
	{"Ctrl+S", "Spara. Ctrl+D i den rutan visar ändringarna"},
	{"Ctrl+Z  Ctrl+Y", "Ångra och gör om det egna"},
	{"Tab", "Fyll i ordet, annars indrag"},
	{"Ctrl+mellanslag", "Fyll i ordet"},
	{"Shift+Tab", "Dra ut raden"},
	{"Ctrl+U", "Kommentera raden"},
	{"Alt+↑  Alt+↓", "Flytta raden"},
	{"Ctrl+K", "Ta bort raden"},
	{"Ctrl+R", "Släng allas osparade ändringar"},
	{"", ""},
	{"Ctrl+F", "Sök, och därifrån Tab ersätt och Ctrl+A alla filer"},
	{"F3  Shift+F3", "Nästa och förra träffen"},
	{"Ctrl+G", "Gå till rad"},
	{"Ctrl+T", "Funktionerna i filen"},
	{"Ctrl+D", "Definitionen av namnet vid markören"},
	{"Ctrl+B", "Tillbaka dit du var"},
	{"", ""},
	{"Ctrl+P", "Provkör projektet med det osparade"},
	{"Ctrl+O", "Hela utskriften från provkörningen"},
	{"Ctrl+N", "Nästa fel. I Python kontrolleras först hela filen"},
	{"Ctrl+L", "Formatera Go"},
}

func (ed *editor) showHelp() {
	wide := 17
	var lines []string
	for _, k := range editorKeys {
		if ed.env.narrow() {
			if k[0] != "" {
				lines = append(lines, styleKey.Render(k[0]))
				for _, row := range strings.Split(lipgloss.Wrap(k[1], max(ed.env.width-2, 10), ""), "\n") {
					lines = append(lines, "  "+strings.TrimRight(row, " "))
				}
			}
			continue
		}
		lines = append(lines, styleKey.Render(k[0])+strings.Repeat(" ", max(wide-ansi.StringWidth(k[0]), 0))+k[1])
	}
	ed.mode, ed.pager = editorHelp, pager{lines: lines}
}
