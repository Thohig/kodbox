package ui

import (
	"errors"
	"path"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/core"
	"kodbox/internal/edit"
	"kodbox/internal/hub"
	"kodbox/internal/repo"
	"kodbox/internal/sanitize"
)

type editorMode int

const (
	editorTyping    editorMode = iota
	editorMessage              // skriver commit-meddelandet
	editorOverwrite            // filen har ändrats i arkivet: spara ändå?
	editorDiscard              // slänga ändringarna?
)

// tabWidth är hur brett en tabb ritas. Varje tabb är lika bred, oavsett
// var på raden den står, så att markörens plats är lätt att räkna ut.
const tabWidth = 4

// editor är den gemensamma editorn. Alla som har samma fil öppen ser
// samma text och varandras markörer, och skriver samtidigt.
type editor struct {
	env  *env
	p    core.Project
	room *edit.Room
	id   int64 // sessionens id, som pekar ut den egna markören

	top, left int
	mode      editorMode
	input     textinput.Model
	message   string
	good      bool
	closed    bool // skärmen har lämnat dokumentet
}

// editable säger om texten går att redigera här: bara vanlig text. En
// fil med styrkoder eller osynliga formattecken skulle inte se ut som
// den är, och då vet man inte vad man ändrar.
func editable(text string) bool {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return sanitize.Code(text) == strings.ReplaceAll(text, "\t", strings.Repeat(" ", tabWidth))
}

// openEditor öppnar filen för redigering. Går det inte, till exempel
// för att användaren bara har läsrätt, visas filbläddraren med en
// förklaring.
func openEditor(e *env, projectID int64, branch, name string) screen {
	back := func(message string) screen {
		f := resumeFiles(e, Position{Project: projectID, Rev: branch, Path: path.Dir(name)})
		if f.message == "" {
			f.notice = message
		}
		return f
	}
	_, p, err := e.deps.Core.ProjectWriter(e.account.ID, projectID)
	if errors.Is(err, core.ErrReadOnly) {
		return back("Du har bara läsrätt i projektet.")
	}
	if err != nil {
		return back("Projektet finns inte, eller så är du inte längre med i det.")
	}
	name, err = repo.CleanFilePath(name)
	if err != nil {
		return back("Det går inte att ha en fil som heter så.")
	}
	if branch == "" {
		branch = repo.DefaultBranch
	}
	room, restored, err := e.deps.Docs.Open(edit.Key{Project: p.ID, Branch: branch, Path: name}, func() (string, string, error) {
		file, err := e.deps.Repos.File(p.ID, branch, name)
		switch {
		case errors.Is(err, repo.ErrNotFound):
			return "", "", nil // en ny fil
		case err != nil:
			return "", "", err
		case file.Binary:
			return "", "", errors.New("Binära filer går inte att redigera här.")
		case !editable(file.Text):
			return "", "", errors.New("Filen innehåller styrtecken eller osynliga tecken och går inte att redigera här.")
		}
		return file.Text, file.Hash, nil
	})
	if errors.Is(err, repo.ErrTooLarge) {
		return back("Filen är för stor för att redigeras här.")
	}
	if err != nil {
		return back(err.Error())
	}
	ed := &editor{env: e, p: p, room: room, id: e.client.ID}
	client, h := e.client, e.deps.Hub
	room.Join(ed.id, e.account.ID, e.account.Name, func() { h.Nudge(client, hub.DocChanged{}) })
	if restored {
		ed.message, ed.good = "Här finns osparade ändringar från förra gången.", true
	}
	return ed
}

func resumeEditor(e *env, pos Position) screen {
	s := openEditor(e, pos.Project, pos.Rev, pos.Path)
	if ed, ok := s.(*editor); ok {
		ed.room.SetCursor(ed.id, edit.Pos{Line: pos.Offset, Col: pos.Col})
	}
	return s
}

func (ed *editor) position() Position {
	pos := Position{Screen: "edit", Project: ed.p.ID, Rev: ed.room.Key.Branch, Path: ed.room.Key.Path}
	if v := ed.room.View(ed.id, 0, 0); len(v.Cursors) > 0 && v.Cursors[0].Session == ed.id {
		pos.Offset, pos.Col = v.Cursors[0].Pos.Line, v.Cursors[0].Pos.Col
	}
	return pos
}

// close lämnar dokumentet. Osparade ändringar blir kvar som utkast.
func (ed *editor) close() {
	if !ed.closed {
		ed.closed = true
		ed.env.deps.Docs.Leave(ed.room, ed.id)
	}
}

func (ed *editor) title() string {
	return ed.p.Name + " · " + sanitize.Line(ed.room.Key.Path)
}

func (ed *editor) hints() string {
	switch ed.mode {
	case editorMessage:
		return hintLine(hint("Enter", "spara"), hint("Esc", "avbryt"))
	case editorOverwrite:
		return hintLine(hint("S", "spara ändå"), hint("Esc", "avbryt"))
	case editorDiscard:
		return hintLine(hint("J", "ja, släng"), hint("N", "nej"))
	}
	if ed.env.narrow() {
		return hintLine(hint("^S", "spara"), hint("^R", "släng"), hint("Esc", "lämna"))
	}
	return hintLine(hint("Ctrl+S", "spara"), hint("Ctrl+K", "ta bort rad"), hint("Ctrl+R", "släng ändringar"), hint("Esc", "lämna"))
}

func (ed *editor) back() tea.Cmd {
	id, branch, dir, base := ed.p.ID, ed.room.Key.Branch, path.Dir(ed.room.Key.Path), path.Base(ed.room.Key.Path)
	return goTo(func(e *env) *files {
		f := resumeFiles(e, Position{Project: id, Rev: branch, Path: dir})
		f.selectName(base)
		return f
	})
}

func (ed *editor) rows() int { return max(ed.env.bodyHeight()-2, 1) }

func (ed *editor) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case hub.DocChanged:
		ed.room.Seen(ed.id)
		if ed.room.Gone() {
			return ed, goTo(newProjects)
		}
		return ed, nil
	case hub.ChannelsChanged, hub.AccountChanged:
		// Medlemskapet eller rollen kan ha ändrats.
		if _, _, err := ed.env.deps.Core.ProjectWriter(ed.env.account.ID, ed.p.ID); err != nil {
			return ed, ed.back()
		}
		return ed, nil
	case tea.PasteMsg:
		if ed.mode == editorTyping {
			ed.insert(msg.Content)
		}
		return ed, nil
	case tea.KeyPressMsg:
		switch ed.mode {
		case editorMessage:
			return ed, ed.updateMessage(msg)
		case editorOverwrite:
			ed.mode = editorTyping
			if strings.ToLower(msg.String()) == "s" {
				ed.save(true)
			}
			return ed, nil
		case editorDiscard:
			ed.mode = editorTyping
			if strings.ToLower(msg.String()) == "j" {
				ed.discard()
			}
			return ed, nil
		}
		return ed, ed.key(msg)
	}
	return ed, nil
}

// insert skriver text vid markören. Det som inte är vanlig text rensas
// bort, som för allt annat användare skriver.
func (ed *editor) insert(text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var b strings.Builder
	for _, piece := range strings.SplitAfter(text, "\t") {
		tab := strings.HasSuffix(piece, "\t")
		b.WriteString(strings.ReplaceAll(sanitize.Code(strings.TrimSuffix(piece, "\t")), "\u00a0", " "))
		if tab {
			b.WriteByte('\t')
		}
	}
	if err := ed.room.Insert(ed.id, b.String()); err != nil {
		ed.message, ed.good = "Filen får inte bli större än så här.", false
	}
}

func (ed *editor) key(msg tea.KeyPressMsg) tea.Cmd {
	ed.message = ""
	doc := ed.room
	switch msg.String() {
	case "esc":
		return ed.back()
	case "ctrl+s":
		if !doc.Dirty() {
			ed.message, ed.good = "Allt är redan sparat.", true
			return nil
		}
		ed.mode = editorMessage
		ed.input = newInput("Vad har ändrats? ", 100)
		verb := "Ändrade "
		if doc.Base() == "" {
			verb = "Lade till "
		}
		ed.input.SetValue(verb + path.Base(doc.Key.Path))
		ed.input.CursorEnd()
	case "ctrl+r":
		if doc.Dirty() {
			ed.mode = editorDiscard
		}
	case "ctrl+k":
		doc.DeleteLine(ed.id)
	case "enter":
		ed.insert("\n" + ed.indent())
	case "tab":
		ed.insert("\t")
	case "backspace":
		doc.Backspace(ed.id)
	case "delete":
		doc.Delete(ed.id)
	case "left":
		doc.MoveCursor(ed.id, edit.Left, 0)
	case "right":
		doc.MoveCursor(ed.id, edit.Right, 0)
	case "up":
		doc.MoveCursor(ed.id, edit.Up, 1)
	case "down":
		doc.MoveCursor(ed.id, edit.Down, 1)
	case "pgup":
		doc.MoveCursor(ed.id, edit.Up, ed.rows()-1)
	case "pgdown":
		doc.MoveCursor(ed.id, edit.Down, ed.rows()-1)
	case "home", "ctrl+a":
		doc.MoveCursor(ed.id, edit.Home, 0)
	case "end", "ctrl+e":
		doc.MoveCursor(ed.id, edit.End, 0)
	case "ctrl+home":
		doc.MoveCursor(ed.id, edit.Top, 0)
	case "ctrl+end":
		doc.MoveCursor(ed.id, edit.Bottom, 0)
	default:
		if text := msg.Key().Text; text != "" && msg.Key().Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
			ed.insert(text)
		}
	}
	return nil
}

// indent är indraget på raden markören står på, fram till markören. En
// ny rad börjar med samma indrag.
func (ed *editor) indent() string {
	v := ed.room.View(ed.id, 0, 0)
	if len(v.Cursors) == 0 {
		return ""
	}
	at := v.Cursors[0].Pos
	line := ed.room.View(ed.id, at.Line, 1).Lines
	if len(line) == 0 {
		return ""
	}
	runes := []rune(line[0])
	n := 0
	for n < len(runes) && n < at.Col && (runes[n] == ' ' || runes[n] == '\t') {
		n++
	}
	return string(runes[:n])
}

func (ed *editor) updateMessage(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		ed.mode = editorTyping
		return nil
	case "enter":
		ed.mode = editorTyping
		ed.save(false)
		return nil
	}
	var cmd tea.Cmd
	ed.input, cmd = ed.input.Update(msg)
	return cmd
}

// save gör en commit av texten som den ser ut just nu. Den som sparar
// står som författare, och övriga som har ändrat något sedan förra
// gången står som medförfattare.
func (ed *editor) save(force bool) {
	e := ed.env
	account, _, err := e.deps.Core.ProjectWriter(e.account.ID, ed.p.ID)
	if err != nil {
		ed.message, ed.good = "Du får inte längre ändra i projektet.", false
		return
	}
	subject := sanitize.Line(ed.input.Value())
	if subject == "" {
		subject = "Ändrade " + path.Base(ed.room.Key.Path)
	}
	message := subject + "\n"
	var others []string
	for _, name := range ed.room.Editors() {
		if name != account.Name {
			others = append(others, "Co-authored-by: "+name+" <"+commitEmail(e, name)+">")
		}
	}
	if len(others) > 0 {
		message += "\n" + strings.Join(others, "\n") + "\n"
	}
	text, version := ed.room.Content()
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n" // en textfil slutar med radbrytning
	}
	key := ed.room.Key
	commit, blob, err := e.deps.Repos.WriteFile(ed.p.ID, repo.Change{
		Branch: key.Branch, Path: key.Path, Content: text, Base: ed.room.Base(), Force: force,
		Author: account.Name, Email: commitEmail(e, account.Name), Message: message, When: time.Now(),
	})
	switch {
	case errors.Is(err, repo.ErrChanged):
		ed.mode = editorOverwrite
		return
	case errors.Is(err, repo.ErrNoChange):
		e.deps.Docs.MarkSaved(ed.room, version, ed.room.Base())
		ed.message, ed.good = "Texten är samma som i arkivet. Inget att spara.", true
		return
	case err != nil:
		ed.message, ed.good = capitalizeFirst(err.Error())+".", false
		return
	}
	e.deps.Docs.MarkSaved(ed.room, version, blob)
	e.deps.Core.RecordEdit(account.ID, ed.p.ID, key.Branch, subject)
	ed.message, ed.good = "Sparat som commit "+commit[:7]+".", true
}

// commitEmail är adressen som står i commits från editorn. Den går inte
// till någon brevlåda; den skiljer bara författarna åt.
func commitEmail(e *env, name string) string {
	// Den som har kopplat sitt GitHub-konto står med adressen GitHub
	// känner igen, så att ändringen räknas som dens där.
	if e.deps.GitHub != nil {
		if account, err := e.deps.Core.AccountFromServer(name); err == nil {
			if who, ok := e.deps.Core.GitHubIdentityOf(account.ID); ok {
				return who.Email()
			}
		}
	}
	host := e.deps.Host
	if host == "" {
		host = "kodbox"
	}
	return strings.ToLower(name) + "@" + host
}

func capitalizeFirst(s string) string {
	r := []rune(s)
	if len(r) > 0 {
		r[0] = []rune(strings.ToUpper(string(r[0])))[0]
	}
	return string(r)
}

// discard slänger allas osparade ändringar och läser filen från arkivet.
func (ed *editor) discard() {
	e, key := ed.env, ed.room.Key
	file, err := e.deps.Repos.File(ed.p.ID, key.Branch, key.Path)
	switch {
	case errors.Is(err, repo.ErrNotFound):
		e.deps.Docs.Reset(ed.room, "", "")
	case err != nil || file.Binary || !editable(file.Text):
		ed.message, ed.good = "Det gick inte att läsa filen ur arkivet. Ändringarna är kvar.", false
		return
	default:
		e.deps.Docs.Reset(ed.room, file.Text, file.Hash)
	}
	ed.message, ed.good = "Ändringarna är slängda.", true
}

// Färgerna som de andras markörer ritas med.
var cursorColors = []lipgloss.Style{
	lipgloss.NewStyle().Background(lipgloss.Color("6")).Foreground(lipgloss.Color("0")),
	lipgloss.NewStyle().Background(lipgloss.Color("5")).Foreground(lipgloss.Color("15")),
	lipgloss.NewStyle().Background(lipgloss.Color("3")).Foreground(lipgloss.Color("0")),
	lipgloss.NewStyle().Background(lipgloss.Color("2")).Foreground(lipgloss.Color("0")),
	lipgloss.NewStyle().Background(lipgloss.Color("4")).Foreground(lipgloss.Color("15")),
}

var ownCursor = lipgloss.NewStyle().Reverse(true)

// visualCol är kolumnen på skärmen för tecken nummer col på raden.
func visualCol(line string, col int) int {
	width := 0
	for i, r := range []rune(line) {
		if i >= col {
			break
		}
		if r == '\t' {
			width += tabWidth
		} else {
			width += max(ansi.StringWidth(string(r)), 0)
		}
	}
	return width
}

type cursorCell struct {
	col   int
	style lipgloss.Style
}

// overlay ritar markörer ovanpå en färdig rad.
func overlay(line string, cells []cursorCell) string {
	var b strings.Builder
	at := 0
	for _, cell := range cells {
		if cell.col < at {
			continue // två markörer på samma ställe: den första syns
		}
		b.WriteString(ansi.Cut(line, at, cell.col))
		ch := ansi.Strip(ansi.Cut(line, cell.col, cell.col+1))
		if ch == "" {
			ch = " "
		}
		b.WriteString(cell.style.Render(ch))
		at = cell.col + max(ansi.StringWidth(ch), 1)
	}
	b.WriteString(ansi.Cut(line, at, max(ansi.StringWidth(line), at)))
	return b.String()
}

func (ed *editor) view() string {
	e, rows := ed.env, ed.rows()
	head := ed.room.View(ed.id, 0, 0)
	own := edit.Pos{}
	if len(head.Cursors) > 0 && head.Cursors[0].Session == ed.id {
		own = head.Cursors[0].Pos
	}
	// Håll den egna markören inom fönstret.
	if own.Line < ed.top {
		ed.top = own.Line
	}
	if own.Line >= ed.top+rows {
		ed.top = own.Line - rows + 1
	}
	ed.top = min(ed.top, max(head.Total-1, 0))

	v := ed.room.View(ed.id, ed.top, rows)
	name := path.Base(ed.room.Key.Path)
	colored := ed.room.Rendered(func(text string) []string { return highlight(name, text) })

	gutter := len(itoa(v.Total)) + 1
	width := max(e.width-gutter, 1)
	ownLine := ""
	if i := own.Line - v.From; i >= 0 && i < len(v.Lines) {
		ownLine = v.Lines[i]
	}
	col := visualCol(ownLine, own.Col)
	if col < ed.left {
		ed.left = col
	}
	if col >= ed.left+width {
		ed.left = col - width + 1
	}

	var b strings.Builder
	state := styleGood.Render("sparat")
	if ed.room.Dirty() {
		state = styleKey.Render("osparat")
	}
	who := []string{}
	for _, c := range v.Cursors {
		if c.Session == ed.id {
			continue
		}
		who = append(who, cursorColors[c.Color%len(cursorColors)].Render(" "+c.Name+" ")+styleDim.Render(" r"+itoa(c.Pos.Line+1)))
	}
	header := styleDim.Render("gren ") + styleAccent.Render(ed.room.Key.Branch) + styleDim.Render(" · ") + state +
		styleDim.Render(" · rad "+itoa(own.Line+1)+", kol "+itoa(own.Col+1))
	if e.narrow() {
		// I en smal terminal är det viktigaste vilka andra som är här.
		header = state + styleDim.Render(" · "+itoa(own.Line+1)+":"+itoa(own.Col+1))
	}
	if len(who) > 0 {
		header += styleDim.Render(" · ") + strings.Join(who, " ")
	}
	b.WriteString(ansi.Truncate(header, e.width, "…") + "\n")

	for i, raw := range v.Lines {
		n := v.From + i
		line := strings.ReplaceAll(raw, "\t", strings.Repeat(" ", tabWidth))
		if n < len(colored) && ansi.Strip(colored[n]) == line {
			line = colored[n]
		}
		var cells []cursorCell
		for _, c := range v.Cursors {
			if c.Pos.Line != n {
				continue
			}
			style := ownCursor
			if c.Session != ed.id {
				style = cursorColors[c.Color%len(cursorColors)]
			}
			cells = append(cells, cursorCell{visualCol(raw, c.Pos.Col), style})
		}
		if len(cells) > 0 {
			// Den egna markören står först i listan och vinner om två
			// står på samma ställe. Resten ritas från vänster till höger.
			for i := 1; i < len(cells); i++ {
				for j := i; j > 0 && cells[j].col < cells[j-1].col; j-- {
					cells[j], cells[j-1] = cells[j-1], cells[j]
				}
			}
			line = overlay(line, dedupe(cells))
		}
		number := itoa(n + 1)
		b.WriteString(styleDim.Render(strings.Repeat(" ", gutter-1-len(number))+number+" ") + ansi.Cut(line, ed.left, ed.left+width) + "\n")
	}
	for i := len(v.Lines); i < rows; i++ {
		b.WriteString(styleDim.Render("~") + "\n")
	}

	switch ed.mode {
	case editorMessage:
		ed.input.SetWidth(max(e.width-lipgloss.Width(ed.input.Prompt)-2, 5))
		b.WriteString(ed.input.View())
	case editorOverwrite:
		b.WriteString(styleKey.Render(ansi.Truncate("Filen har ändrats i arkivet sedan ni började. Den versionen finns kvar i historiken. [S] spara ändå", e.width, "…")))
	case editorDiscard:
		b.WriteString(styleKey.Render(ansi.Truncate("Slänga allas osparade ändringar i filen? Det går inte att ångra. [J/N]", e.width, "…")))
	default:
		if ed.message != "" {
			style := styleError
			if ed.good {
				style = styleGood
			}
			b.WriteString(style.Render(ansi.Truncate(ed.message, e.width, "…")))
		}
	}
	return b.String()
}

// dedupe tar bort markörer som står på samma kolumn som en tidigare.
func dedupe(cells []cursorCell) []cursorCell {
	out := cells[:0:0]
	for _, c := range cells {
		if len(out) == 0 || out[len(out)-1].col != c.col {
			out = append(out, c)
		}
	}
	return out
}
