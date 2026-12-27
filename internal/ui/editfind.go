package ui

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/edit"
)

// Söka, ersätta och gå till en rad i editorn.

// finder är det senaste man sökte efter, och träffarna.
type finder struct {
	query   string
	from    edit.Pos // där markören stod när sökningen började
	found   []edit.Pos
	version int64  // texten som found gäller för
	of      string // sökordet som found gäller för
}

// matches är alla träffar i texten som den ser ut nu.
func (ed *editor) matches() []edit.Pos {
	f := &ed.find
	if f.query == "" {
		return nil
	}
	if f.of != f.query || f.version != ed.room.Version() {
		f.found, f.version = ed.room.Find(f.query)
		f.of = f.query
	}
	return f.found
}

func (ed *editor) cursor() edit.Pos {
	if v := ed.room.View(ed.id, 0, 0); len(v.Cursors) > 0 && v.Cursors[0].Session == ed.id {
		return v.Cursors[0].Pos
	}
	return edit.Pos{}
}

// jump ställer markören på en plats. Ligger den utanför fönstret hamnar
// den mitt i, så att man ser vad som står runt omkring.
func (ed *editor) jump(to edit.Pos) {
	ed.room.SetCursor(ed.id, to)
	if to.Line < ed.top || to.Line >= ed.top+ed.rows() {
		ed.top = max(to.Line-ed.rows()/2, 0)
	}
}

func less(a, b edit.Pos) bool { return a.Line < b.Line || a.Line == b.Line && a.Col < b.Col }

// seek går till närmaste träff från en plats, framåt eller bakåt, och
// börjar om från andra hållet när det är slut. here säger om en träff
// precis på platsen räknas.
func (ed *editor) seek(from edit.Pos, direction int, here bool) bool {
	found := ed.matches()
	if len(found) == 0 {
		return false
	}
	if direction > 0 {
		for _, p := range found {
			if less(from, p) || here && p == from {
				ed.jump(p)
				return true
			}
		}
		ed.jump(found[0])
		return true
	}
	for i := len(found) - 1; i >= 0; i-- {
		if less(found[i], from) {
			ed.jump(found[i])
			return true
		}
	}
	ed.jump(found[len(found)-1])
	return true
}

func (ed *editor) startFind() {
	ed.mode = editorFind
	ed.find.from = ed.cursor()
	ed.input = newInput("Sök: ", 100)
}

func (ed *editor) updateFind(msg tea.KeyPressMsg) tea.Cmd {
	typed := ed.input.Value()
	switch msg.String() {
	case "esc":
		ed.mode = editorTyping
		return nil
	case "enter", "down", "f3", "ctrl+f":
		// Med tomt fält söker man på samma ord som förra gången.
		if typed == "" && ed.find.query != "" {
			ed.input.SetValue(ed.find.query)
			ed.input.CursorEnd()
			ed.seek(ed.cursor(), 1, true)
			return nil
		}
		ed.seek(ed.cursor(), 1, false)
		return nil
	case "up", "shift+f3":
		ed.seek(ed.cursor(), -1, false)
		return nil
	case "ctrl+a":
		if typed == "" {
			typed = ed.find.query
		}
		ed.searchProject(typed)
		return nil
	case "tab":
		if typed != "" && len(ed.matches()) > 0 {
			ed.mode = editorReplace
			ed.input = newInput("Ersätt med: ", 100)
		}
		return nil
	}
	return ed.typeInput(msg)
}

func (ed *editor) updateReplace(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		ed.mode = editorTyping
		return nil
	case "down", "f3":
		ed.seek(ed.cursor(), 1, false)
		return nil
	case "up", "shift+f3":
		ed.seek(ed.cursor(), -1, false)
		return nil
	case "enter":
		// Står markören inte vid en träff, till exempel för att någon
		// annan just ändrade där, går den bara vidare till nästa.
		_, err := ed.room.ReplaceHere(ed.id, ed.find.query, plainText(ed.input.Value()))
		if err != nil {
			ed.tooLarge()
			return nil
		}
		if !ed.seek(ed.cursor(), 1, true) {
			ed.mode = editorTyping
			ed.message, ed.good = "Klart, det finns inga fler.", true
		}
		return nil
	case "ctrl+a":
		ed.mode = editorTyping
		n, more, err := ed.room.ReplaceAll(ed.id, ed.find.query, plainText(ed.input.Value()))
		if err != nil {
			ed.tooLarge()
			return nil
		}
		places := " ställen"
		if n == 1 {
			places = " ställe"
		}
		ed.message, ed.good = "Bytte på "+itoa(n)+places+". Ctrl+Z ångrar.", true
		if more {
			ed.message = "Bytte på " + itoa(n) + places + ", men det finns fler. Gör om för resten."
		}
		return nil
	}
	return ed.typeInput(msg)
}

func (ed *editor) updateGoto(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		ed.mode = editorTyping
		return nil
	case "enter":
		ed.mode = editorTyping
		typed := strings.TrimSpace(ed.input.Value())
		if typed == "" {
			return nil
		}
		// 12 är en rad, 12:5 en rad och en kolumn, som i felutskrifter.
		row, col, _ := strings.Cut(typed, ":")
		line, err := strconv.Atoi(row)
		if err != nil || line < 1 {
			ed.message, ed.good = "Skriv ett radnummer, till exempel 12 eller 12:5.", false
			return nil
		}
		column, _ := strconv.Atoi(strings.TrimSuffix(col, ":"))
		total := ed.room.View(ed.id, 0, 0).Total
		if line > total {
			ed.message, ed.good = "Filen har bara "+itoa(total)+" rader.", false
		}
		ed.jump(edit.Pos{Line: min(line, total) - 1, Col: max(column-1, 0)})
		return nil
	}
	return ed.typeInput(msg)
}

// typeInput skickar det som skrivs eller klistras in till fältet längst
// ner. Under en sökning följer markören med till första träffen.
func (ed *editor) typeInput(msg tea.Msg) tea.Cmd {
	before := ed.input.Value()
	var cmd tea.Cmd
	ed.input, cmd = ed.input.Update(msg)
	if value := ed.input.Value(); ed.mode == editorFind && value != before {
		ed.find.query = value
		if !ed.seek(ed.find.from, 1, true) {
			ed.jump(ed.find.from)
		}
	}
	return cmd
}

// findStatus är hur många träffar det finns och vilken man står på.
func (ed *editor) findStatus() string {
	if ed.mode == editorFind && ed.input.Value() == "" {
		return ""
	}
	found, own := ed.matches(), ed.cursor()
	if len(found) == 0 {
		return styleError.Render("finns inte")
	}
	for i, p := range found {
		if p == own {
			return styleDim.Render(itoa(i+1) + " av " + itoa(len(found)))
		}
	}
	return styleDim.Render(itoa(len(found)) + " träffar")
}

// prompt ritar fältet längst ner, med status till höger.
func (ed *editor) prompt(status string) string {
	width := ed.env.width - ansi.StringWidth(status)
	ed.input.SetWidth(max(width-lipgloss.Width(ed.input.Prompt)-3, 5))
	line := ansi.Truncate(ed.input.View(), max(width-1, 1), "")
	return line + strings.Repeat(" ", max(width-ansi.StringWidth(line), 1)) + status
}

var (
	findStyle    = lipgloss.NewStyle().Background(lipgloss.Color("3")).Foreground(lipgloss.Color("0"))
	bracketStyle = lipgloss.NewStyle().Foreground(yellow).Bold(true).Underline(true)
)

// showMatches markerar träffarna på en rad som ska visas.
func (ed *editor) showMatches(line, raw string) string {
	if ed.find.query == "" || ed.mode != editorFind && ed.mode != editorReplace {
		return line
	}
	if ed.mode == editorFind && ed.input.Value() == "" {
		return line
	}
	var cells []cursorCell
	size := len([]rune(ed.find.query))
	for _, col := range edit.Matches(raw, ed.find.query) {
		from := visualCol(raw, col)
		cells = append(cells, cursorCell{col: from, width: visualCol(raw, col+size) - from, style: findStyle})
	}
	return overlay(line, cells)
}
