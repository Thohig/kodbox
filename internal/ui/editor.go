package ui

import (
	"context"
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
	editorFind                 // skriver det som ska sökas
	editorReplace              // skriver det som ska stå i stället
	editorGoto                 // skriver ett radnummer
	editorComplete             // väljer bland ord att fylla i
	editorPick                 // väljer en plats i en lista
	editorDiff                 // läser ändringarna innan de sparas
	editorOutput               // läser hela utskriften från en provkörning
	editorHelp                 // läser om tangenterna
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
	find      finder
	message   string
	good      bool
	closed    bool // skärmen har lämnat dokumentet
	check     checker
	comp      completion
	pick      *picker
	pager     pager
	python    context.CancelFunc // avbryter frågan till Python, nil = ingen är på väg
	run       *draftRun          // provkörningen som visas under koden
	trail     []place            // platser att gå tillbaka till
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
	ed.checkNow()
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
	at := ed.cursor()
	pos.Offset, pos.Col = at.Line, at.Col
	return pos
}

// close lämnar dokumentet. Osparade ändringar blir kvar som utkast.
func (ed *editor) close() {
	if !ed.closed {
		ed.closed = true
		ed.run.stop()
		if ed.python != nil {
			ed.python()
		}
		ed.env.deps.Docs.Leave(ed.room, ed.id)
	}
}

func (ed *editor) title() string {
	return ed.p.Name + " · " + sanitize.Line(ed.room.Key.Path)
}

func (ed *editor) hints() string {
	switch ed.mode {
	case editorMessage:
		if ed.env.narrow() {
			return hintLine(hint("Enter", "spara"), hint("^D", "visa"), hint("Esc", "avbryt"))
		}
		return hintLine(hint("Enter", "spara"), hint("Ctrl+D", "visa ändringarna"), hint("Esc", "avbryt"))
	case editorPick:
		return ed.pick.hints()
	case editorDiff, editorOutput, editorHelp:
		return hintLine(hint("↑↓", "bläddra"), hint("Esc", "tillbaka"))
	case editorComplete:
		return hintLine(hint("Tab/↑↓", "välj"), hint("Enter", "fyll i"), hint("Esc", "avbryt"))
	case editorOverwrite:
		return hintLine(hint("S", "spara ändå"), hint("Esc", "avbryt"))
	case editorFind:
		if ed.env.narrow() {
			return hintLine(hint("↑↓", "bläddra"), hint("Tab", "ersätt"), hint("Esc", "klar"))
		}
		return hintLine(hint("Enter/↓", "nästa"), hint("↑", "förra"), hint("Tab", "ersätt"), hint("Ctrl+A", "i alla filer"), hint("Esc", "klar"))
	case editorReplace:
		if ed.env.narrow() {
			return hintLine(hint("Enter", "byt"), hint("^A", "alla"), hint("↓", "nästa"), hint("Esc", "ut"))
		}
		return hintLine(hint("Enter", "byt den här"), hint("↓", "hoppa över"), hint("Ctrl+A", "byt alla"), hint("Esc", "klar"))
	case editorGoto:
		return hintLine(hint("Enter", "gå dit"), hint("Esc", "avbryt"))
	case editorDiscard:
		return hintLine(hint("J", "ja, släng"), hint("N", "nej"))
	}
	leave := "lämna"
	if ed.run != nil {
		leave = "stäng"
	}
	if ed.env.narrow() {
		if ed.run != nil {
			return hintLine(hint("^O", "utskrift"), hint("^N", "fel"), hint("Esc", leave))
		}
		return hintLine(hint("^S", "spara"), hint("^F", "sök"), hint("^Q", "hjälp"), hint("Esc", "ut"))
	}
	hints := []string{hint("^S", "spara"), hint("^Z", "ångra"), hint("^F", "sök")}
	if ed.run != nil {
		hints = append(hints, hint("^O", "utskrift"), hint("^N", "nästa fel"))
	} else {
		if ed.env.deps.Boxes != nil {
			hints = append(hints, hint("^P", "provkör"))
		} else {
			hints = append(hints, hint("^T", "hitta"))
		}
		if edit.IsGo(ed.room.Key.Path) {
			hints = append(hints, hint("^L", "formatera"))
		} else {
			hints = append(hints, hint("^G", "rad"))
		}
	}
	return hintLine(append(hints, hint("^Q", "hjälp"), hint("Esc", leave))...)
}

func (ed *editor) back() tea.Cmd {
	id, branch, dir, base := ed.p.ID, ed.room.Key.Branch, path.Dir(ed.room.Key.Path), path.Base(ed.room.Key.Path)
	return goTo(func(e *env) *files {
		f := resumeFiles(e, Position{Project: id, Rev: branch, Path: dir})
		f.selectName(base)
		return f
	})
}

func (ed *editor) rows() int { return max(ed.env.bodyHeight()-2-ed.panelRows(), 1) }

func (ed *editor) handle(msg tea.Msg) (screen, tea.Cmd) {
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
		switch ed.mode {
		case editorTyping:
			ed.message = ""
			ed.insert(msg.Content)
		case editorComplete:
			ed.mode = editorTyping
			ed.insert(msg.Content)
		case editorPick:
			return ed, ed.updatePick(msg)
		case editorMessage, editorFind, editorReplace, editorGoto:
			return ed, ed.typeInput(msg)
		}
		return ed, nil
	case pythonDone:
		ed.finishPython(msg)
		return ed, nil
	case draftDone:
		ed.finishRun(msg)
		return ed, nil
	case tea.KeyPressMsg:
		switch ed.mode {
		case editorComplete:
			return ed, ed.updateComplete(msg)
		case editorPick:
			return ed, ed.updatePick(msg)
		case editorDiff, editorOutput, editorHelp:
			if key := msg.String(); key != "esc" && key != "q" {
				ed.pager.update(msg, ed.env.bodyHeight()-1)
			} else if ed.mode == editorDiff {
				ed.mode = editorMessage // tillbaka till att spara
			} else {
				ed.mode = editorTyping
			}
			return ed, nil
		case editorMessage:
			return ed, ed.updateMessage(msg)
		case editorFind:
			return ed, ed.updateFind(msg)
		case editorReplace:
			return ed, ed.updateReplace(msg)
		case editorGoto:
			return ed, ed.updateGoto(msg)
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

// plainText rensar bort det som inte är vanlig text, som för allt annat
// användare skriver. Tabbar och radbrytningar får vara kvar.
func plainText(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	pieces := strings.Split(text, "\t")
	for i, piece := range pieces {
		pieces[i] = strings.ReplaceAll(sanitize.Code(piece), "\u00a0", " ")
	}
	return strings.Join(pieces, "\t")
}

// insert skriver text vid markören.
func (ed *editor) insert(text string) {
	if err := ed.room.Insert(ed.id, plainText(text)); err != nil {
		ed.tooLarge()
	}
}

func (ed *editor) tooLarge() {
	ed.message, ed.good = "Filen får inte bli större än så här.", false
}

// write byter ut det som står före markören, se edit.Doc.Type.
func (ed *editor) write(change func(before string) (int, string)) {
	if err := ed.room.Type(ed.id, change); err != nil {
		ed.tooLarge()
	}
}

// unit är ett stegs indrag i filen. Början av filen räcker för att se
// vilken stil den har.
func (ed *editor) unit() string {
	return edit.IndentUnit(ed.room.Key.Path, ed.room.View(ed.id, 0, 1000).Lines)
}

// toggleComment kommenterar raden och går till nästa, så att man kan
// ta flera rader i följd.
func (ed *editor) toggleComment() {
	comment, ok := edit.CommentFor(ed.room.Key.Path)
	if !ok {
		ed.message, ed.good = "Jag vet inte hur man kommenterar i den här filtypen.", false
		return
	}
	if err := ed.room.EditLine(ed.id, func(line string) string { return edit.ToggleComment(line, comment) }); err != nil {
		ed.tooLarge()
		return
	}
	ed.room.MoveCursor(ed.id, edit.Down, 1)
}

func (ed *editor) key(msg tea.KeyPressMsg) tea.Cmd {
	ed.message = ""
	doc := ed.room
	switch msg.String() {
	case "esc":
		if ed.run != nil {
			ed.closeRun()
			return nil
		}
		return ed.back()
	case "ctrl+p":
		return ed.startRun()
	case "ctrl+o":
		ed.showOutput()
	case "ctrl+t":
		ed.listSymbols()
	case "ctrl+d":
		return ed.findDefinition()
	case "ctrl+b":
		return ed.goBack()
	case "ctrl+q", "f1":
		ed.showHelp()
	case "ctrl+space", "ctrl+@":
		if !ed.complete(1) {
			ed.message, ed.good = "Det finns inget ord att föreslå.", true
		}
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
	case "ctrl+z":
		if !doc.Undo(ed.id) {
			ed.message, ed.good = "Du har inget mer att ångra.", true
		}
	case "ctrl+y":
		if !doc.Redo(ed.id) {
			ed.message, ed.good = "Det finns inget att göra om.", true
		}
	case "ctrl+f":
		ed.startFind()
	case "f3", "shift+f3":
		direction := 1
		if msg.String() != "f3" {
			direction = -1
		}
		if ed.find.query == "" {
			ed.startFind()
		} else if !ed.seek(ed.cursor(), direction, false) {
			ed.message, ed.good = "Det du sökte finns inte längre.", false
		}
	case "ctrl+g":
		ed.mode = editorGoto
		ed.input = newInput("Gå till rad: ", 20)
	case "ctrl+u", "ctrl+_", "ctrl+/":
		ed.toggleComment()
	case "ctrl+l":
		ed.format()
	case "ctrl+n", "f8":
		return ed.nextProblem()
	case "alt+up":
		doc.MoveLine(ed.id, -1)
	case "alt+down":
		doc.MoveLine(ed.id, 1)
	case "enter":
		unit := ed.unit()
		ed.write(func(before string) (int, string) { return 0, edit.NewLine(before, unit, doc.Key.Path) })
	case "tab":
		if ed.complete(2) {
			return nil
		}
		unit := ed.unit()
		ed.write(func(before string) (int, string) { return 0, edit.TabText(before, unit) })
	case "shift+tab":
		unit := ed.unit()
		doc.EditLine(ed.id, func(line string) string { return edit.Outdent(line, unit) })
	case "}", ")", "]":
		unit := ed.unit()
		ed.write(func(before string) (int, string) { return edit.CloseBlock(before, unit), msg.String() })
	case "backspace":
		if at := ed.cursor(); at.Col > 1 {
			unit := ed.unit()
			erase := 1
			if line := doc.View(ed.id, at.Line, 1).Lines; len(line) == 1 {
				runes := []rune(line[0])
				erase = edit.EraseBack(string(runes[:min(at.Col, len(runes))]), unit)
			}
			if erase > 1 {
				ed.write(func(before string) (int, string) { return edit.EraseBack(before, unit), "" })
				return nil
			}
		}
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

func (ed *editor) updateMessage(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		ed.mode = editorTyping
		return nil
	case "enter":
		ed.mode = editorTyping
		ed.save(false)
		return nil
	case "ctrl+d":
		ed.showDiff()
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
	if line := ed.brokenLine(text); line > 0 {
		ed.message = "Sparat, med syntaxfel på rad " + itoa(line) + "."
	}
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
	width int // noll är ett tecken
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
		ch := ansi.Strip(ansi.Cut(line, cell.col, cell.col+max(cell.width, 1)))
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
	switch ed.mode {
	case editorPick:
		return ed.pick.view(ed.env)
	case editorDiff, editorOutput, editorHelp:
		rows := ed.env.bodyHeight() - 1
		head := styleBold.Render("Tangenter i editorn")
		if ed.mode == editorDiff {
			head = styleBold.Render("Ändringar mot arkivet")
		} else if ed.mode == editorOutput && ed.run != nil {
			head = ed.runHeader()
		}
		return head + "\n" + clip(ed.pager.view(ed.env.width, rows), ed.env.width, rows)
	}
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

	// Parentesen som hör ihop med den vid markören, om den syns.
	pair, paired := edit.MatchBracket(v.Lines, edit.Pos{Line: own.Line - v.From, Col: own.Col})

	problems := ed.problems()

	for i, raw := range v.Lines {
		n := v.From + i
		line := strings.ReplaceAll(raw, "\t", strings.Repeat(" ", tabWidth))
		if n < len(colored) && ansi.Strip(colored[n]) == line {
			line = colored[n]
		}
		line = ed.showMatches(line, raw)
		var cells []cursorCell
		bad := false
		for _, problem := range problems {
			if problem.Pos.Line == n {
				bad = true
				cells = append(cells, cursorCell{col: visualCol(raw, problem.Pos.Col), style: problemStyle})
			}
		}
		marks := len(cells)
		for _, c := range v.Cursors {
			if c.Pos.Line != n {
				continue
			}
			style := ownCursor
			if c.Session != ed.id {
				style = cursorColors[c.Color%len(cursorColors)]
			}
			cells = append(cells, cursorCell{col: visualCol(raw, c.Pos.Col), style: style})
		}
		// Markörerna ska synas även där det är fel.
		cells = append(cells[marks:len(cells):len(cells)], cells[:marks]...)
		if paired && pair.Line == i {
			cells = append(cells, cursorCell{col: visualCol(raw, pair.Col), style: bracketStyle})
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
		numberStyle := styleDim
		if bad {
			numberStyle = styleError
		}
		b.WriteString(numberStyle.Render(strings.Repeat(" ", gutter-1-len(number))+number+" ") + ansi.Cut(line, ed.left, ed.left+width) + "\n")
	}
	for i := len(v.Lines); i < rows; i++ {
		b.WriteString(styleDim.Render("~") + "\n")
	}
	b.WriteString(ed.panel())

	switch ed.mode {
	case editorMessage:
		ed.input.SetWidth(max(e.width-lipgloss.Width(ed.input.Prompt)-2, 5))
		b.WriteString(ed.input.View())
	case editorComplete:
		b.WriteString(ed.completeLine())
	case editorFind, editorReplace:
		b.WriteString(ed.prompt(ed.findStatus()))
	case editorGoto:
		b.WriteString(ed.prompt(styleDim.Render("av " + itoa(v.Total))))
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
		} else if len(problems) > 0 {
			b.WriteString(ed.problemLine(problems, own.Line))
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
