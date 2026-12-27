package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/core"
	"kodbox/internal/hub"
	"kodbox/internal/sanitize"
)

type boardMode int

const (
	boardList    boardMode = iota
	boardRead              // en lapp med svaren
	boardConfirm           // ta bort lappen eller svaret?
	boardSearch            // skriva sökordet
	boardTitle             // skriva rubriken
	boardBody              // skriva texten eller svaret
	boardDiscard           // slänga det man har skrivit?
)

// Vilka lappar listan visar.
const (
	notesCurrent = iota
	notesOld
	notesFound
)

// Vad det man skriver ska bli. Orden följer med över en omstart.
const (
	writeNote      = "ny"
	writeEdit      = "ändra"
	writeReply     = "svar"
	writeEditReply = "ändra svar"
)

// board är anslagstavlan: lappar som alla ser och kan svara på.
// Behörigheten kontrolleras i core, varje gång.
type board struct {
	env  *env
	mode boardMode

	kind     int
	query    string
	notes    []core.Note
	selected int

	note    core.Note
	replies []core.Reply
	item    int // 0 = lappen, annars svar nummer item
	pager   pager

	input   textinput.Model
	box     *textbox
	write   string // vad som skrivs
	heading string // rubriken till lappen som skrivs
	reply   int64  // svaret som ändras

	message string
	good    bool
}

func newBoard(e *env) *board {
	b := &board{env: e}
	b.reload()
	return b
}

// position tar med det halvskrivna, så att det inte går förlorat om
// Kodbox startas om.
func (b *board) position() Position {
	pos := Position{Screen: "board"}
	if b.mode != boardList && b.mode != boardSearch {
		pos.Note = b.note.ID
	}
	switch b.mode {
	case boardTitle:
		pos.Write, pos.Title = b.write, b.input.Value()
		if b.box != nil {
			pos.Input = b.box.text()
		}
	case boardBody, boardDiscard:
		pos.Write, pos.Title, pos.Input, pos.Reply = b.write, b.heading, b.box.text(), b.reply
	}
	return pos
}

func resumeBoard(e *env, pos Position) screen {
	b := newBoard(e)
	if pos.Note != 0 {
		b.open(pos.Note)
		if b.mode != boardRead {
			return b
		}
	}
	switch pos.Write {
	case writeNote, writeEdit, writeReply, writeEditReply:
		b.write, b.heading, b.reply = pos.Write, sanitize.Line(pos.Title), pos.Reply
		b.box, b.mode = newTextbox(sanitize.Code(pos.Input)), boardBody
		if (b.write == writeNote || b.write == writeEdit) && b.heading == "" {
			b.askTitle("")
		}
	}
	return b
}

func (b *board) fail(err error) tea.Cmd {
	text, cmd := fail(err)
	b.message, b.good = capitalizeFirst(text)+".", false
	return cmd
}

func (b *board) say(text string) { b.message, b.good = text, true }

func (b *board) me() int64 { return b.env.account.ID }

func (b *board) canWrite() bool { return b.env.deps.Core.Can(b.me(), core.FeatureBoard) }

// reload läser om listan, och lappen om den visas.
func (b *board) reload() tea.Cmd {
	c := b.env.deps.Core
	var selected int64
	if b.selected < len(b.notes) {
		selected = b.notes[b.selected].ID
	}
	var err error
	switch b.kind {
	case notesOld:
		b.notes, err = c.OldNotes(b.me(), 200)
	case notesFound:
		b.notes, err = c.SearchNotes(b.me(), b.query, 200)
	default:
		b.notes, err = c.Notes(b.me())
	}
	if err != nil {
		return b.fail(err)
	}
	// Markeringen följer lappen när ordningen ändras.
	if i := slices.IndexFunc(b.notes, func(n core.Note) bool { return n.ID == selected }); i >= 0 {
		b.selected = i
	}
	b.selected = min(b.selected, max(len(b.notes)-1, 0))
	if b.mode == boardRead || b.mode == boardConfirm {
		return b.loadNote()
	}
	return nil
}

// loadNote läser om lappen som visas och antecknar att den är läst.
func (b *board) loadNote() tea.Cmd {
	c := b.env.deps.Core
	var chosen int64
	if b.item > 0 && b.item <= len(b.replies) {
		chosen = b.replies[b.item-1].ID
	}
	n, replies, err := c.Note(b.me(), b.note.ID)
	if err != nil {
		b.mode = boardList
		if errors.Is(err, core.ErrNotFound) {
			b.message, b.good = "Lappen är borttagen.", false
			return nil
		}
		return b.fail(err)
	}
	b.note, b.replies = n, replies
	if b.item > 0 {
		b.item = slices.IndexFunc(replies, func(r core.Reply) bool { return r.ID == chosen }) + 1
		if b.item == 0 && b.mode == boardConfirm {
			b.mode = boardRead // svaret som skulle tas bort är redan borta
		}
	}
	if n.Unread() {
		var last int64
		if len(replies) > 0 {
			last = replies[len(replies)-1].ID
		}
		c.MarkNoteRead(b.me(), n.ID, last)
	}
	return nil
}

func (b *board) open(id int64) tea.Cmd {
	b.mode, b.note, b.replies, b.item, b.pager = boardRead, core.Note{ID: id}, nil, 0, pager{}
	return b.loadNote()
}

// mine säger om den inloggade skrev det markerade.
func (b *board) mine() bool {
	if b.item > 0 {
		return b.replies[b.item-1].AccountID == b.me()
	}
	return b.note.AccountID == b.me()
}

func (b *board) screenTitle() string {
	switch b.mode {
	case boardTitle, boardBody, boardDiscard:
		switch b.write {
		case writeNote:
			return "Ny lapp"
		case writeEdit:
			return "Ändra lappen"
		case writeReply:
			return "Svara"
		}
		return "Ändra svaret"
	case boardRead, boardConfirm:
		return "Lapp"
	case boardSearch:
		return "Sök"
	}
	switch b.kind {
	case notesOld:
		return "Gamla lappar"
	case notesFound:
		return "Sökning: " + b.query
	}
	return ""
}

func (b *board) title() string {
	if t := b.screenTitle(); t != "" {
		return "Anslagstavla · " + t
	}
	return "Anslagstavla"
}

func (b *board) hints() string {
	switch b.mode {
	case boardList:
		hints := []string{hint("Enter", "läs")}
		if b.kind == notesCurrent {
			if b.canWrite() {
				hints = append(hints, hint("N", "ny lapp"))
			}
			return hintLine(append(hints, hint("/", "sök"), hint("G", "gamla"), hint("Esc", "meny"))...)
		}
		return hintLine(append(hints, hint("Esc", "tavlan"))...)
	case boardRead:
		var hints []string
		if b.canWrite() {
			hints = append(hints, hint("R", "svara"))
			if b.mine() {
				hints = append(hints, hint("E", "ändra"))
			}
		}
		if b.mine() || b.env.account.IsSysop() {
			hints = append(hints, hint("T", "ta bort"))
		}
		if b.env.account.IsSysop() {
			what := "fäst"
			if b.note.Pinned {
				what = "lossa"
			}
			hints = append(hints, hint("F", what))
		}
		if len(b.replies) > 0 {
			hints = append(hints, hint("↑↓", "välj"))
		}
		return hintLine(append(hints, hint("Esc", "tillbaka"))...)
	case boardConfirm:
		return hintLine(hint("J", "ja, ta bort"), hint("N", "nej"))
	case boardDiscard:
		return hintLine(hint("J", "ja, släng"), hint("N", "fortsätt skriva"))
	case boardBody:
		what := "sätt upp"
		switch b.write {
		case writeEdit, writeEditReply:
			what = "spara"
		case writeReply:
			what = "svara"
		}
		return hintLine(hint("Ctrl+S", what), hint("Esc", "avbryt"))
	}
	return hintLine(hint("Enter", "fortsätt"), hint("Esc", "avbryt"))
}

func (b *board) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg.(type) {
	case hub.BoardChanged, hub.AccountChanged:
		// Den som skriver får läsa om när texten är klar.
		if b.mode <= boardConfirm {
			return b, b.reload()
		}
		return b, nil
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return b, nil
	}
	switch b.mode {
	case boardList:
		return b, b.updateList(key)
	case boardRead:
		return b, b.updateRead(key)
	case boardConfirm:
		return b, b.updateConfirm(key)
	case boardBody:
		return b, b.updateBody(key)
	case boardDiscard:
		switch strings.ToLower(key.String()) {
		case "j":
			return b, b.stopWriting()
		case "n", "esc":
			b.mode = boardBody
		}
		return b, nil
	}
	return b, b.updateInput(key, msg)
}

func (b *board) updateList(key tea.KeyPressMsg) tea.Cmd {
	b.message = ""
	switch strings.ToLower(key.String()) {
	case "esc":
		if b.kind == notesCurrent {
			return goTo(newMenu)
		}
		b.kind, b.selected = notesCurrent, 0
		return b.reload()
	case "up":
		b.selected = max(b.selected-1, 0)
	case "down":
		b.selected = min(b.selected+1, max(len(b.notes)-1, 0))
	case "enter":
		if len(b.notes) > 0 {
			return b.open(b.notes[b.selected].ID)
		}
	case "n":
		if b.kind == notesCurrent && b.canWrite() {
			b.write, b.heading, b.box, b.note = writeNote, "", nil, core.Note{}
			b.askTitle("")
		}
	case "/":
		b.mode, b.input = boardSearch, newInput("Sök: ", 40)
	case "g":
		if b.kind == notesCurrent {
			b.kind, b.selected = notesOld, 0
			return b.reload()
		}
	}
	return nil
}

func (b *board) updateRead(key tea.KeyPressMsg) tea.Cmd {
	b.message = ""
	switch strings.ToLower(key.String()) {
	case "esc":
		b.mode = boardList
		return b.reload()
	case "up", "down":
		// Pilarna väljer bland svaren. Ryms inte det valda bläddrar de
		// först genom det.
		b.step(key.String() == "down")
	case "r":
		if b.canWrite() {
			b.write, b.box, b.mode = writeReply, newTextbox(""), boardBody
		}
	case "e":
		if !b.canWrite() || !b.mine() {
			return nil
		}
		if b.item > 0 {
			r := b.replies[b.item-1]
			b.write, b.reply, b.box, b.mode = writeEditReply, r.ID, newTextbox(r.Body), boardBody
			return nil
		}
		b.write, b.box = writeEdit, newTextbox(b.note.Body)
		b.askTitle(b.note.Title)
	case "t":
		if b.mine() || b.env.account.IsSysop() {
			b.mode = boardConfirm
		}
	case "f":
		if !b.env.account.IsSysop() {
			return nil
		}
		on := !b.note.Pinned
		if err := b.env.deps.Core.PinNote(b.me(), b.note.ID, on); err != nil {
			return b.fail(err)
		}
		cmd := b.loadNote()
		if on {
			b.say("Lappen är fäst överst på tavlan.")
		} else {
			b.say("Lappen är inte fäst längre.")
		}
		return cmd
	default:
		b.pager.update(key, b.readRows())
	}
	return nil
}

func (b *board) updateConfirm(key tea.KeyPressMsg) tea.Cmd {
	b.mode = boardRead
	if strings.ToLower(key.String()) != "j" {
		return nil
	}
	c := b.env.deps.Core
	if b.item > 0 {
		if err := c.DeleteReply(b.me(), b.replies[b.item-1].ID); err != nil {
			return b.fail(err)
		}
		b.item = 0
		cmd := b.loadNote()
		b.say("Svaret är borttaget.")
		return cmd
	}
	if err := c.DeleteNote(b.me(), b.note.ID); err != nil {
		return b.fail(err)
	}
	b.mode = boardList
	cmd := b.reload()
	b.say("Lappen är borttagen.")
	return cmd
}

func (b *board) askTitle(title string) {
	b.mode, b.input = boardTitle, newInput("Rubrik: ", core.NoteTitleMax)
	b.input.SetValue(title)
}

// updateInput tar hand om de lägen där man skriver en rad.
func (b *board) updateInput(key tea.KeyPressMsg, msg tea.Msg) tea.Cmd {
	switch key.String() {
	case "esc":
		b.message = ""
		if b.mode == boardTitle {
			return b.stopWriting()
		}
		b.mode = boardList
		return nil
	case "enter":
		value := sanitize.Line(b.input.Value())
		if b.mode == boardSearch {
			b.mode = boardList
			if value == "" {
				return nil
			}
			b.kind, b.query, b.selected = notesFound, value, 0
			return b.reload()
		}
		if value == "" {
			b.message, b.good = "Lappen behöver en rubrik.", false
			return nil
		}
		b.heading, b.message, b.mode = value, "", boardBody
		if b.box == nil {
			b.box = newTextbox("")
		}
		return nil
	}
	var cmd tea.Cmd
	b.input, cmd = b.input.Update(msg)
	return cmd
}

func (b *board) updateBody(key tea.KeyPressMsg) tea.Cmd {
	b.message = ""
	switch key.String() {
	case "esc":
		if strings.TrimSpace(b.box.text()) == "" && b.write != writeNote {
			return b.stopWriting()
		}
		b.mode = boardDiscard
	case "ctrl+s":
		return b.save()
	default:
		b.box.update(key, b.bodyRows())
	}
	return nil
}

// stopWriting går tillbaka till lappen, eller tavlan för en ny lapp.
func (b *board) stopWriting() tea.Cmd {
	b.box, b.mode = nil, boardRead
	if b.write == writeNote {
		b.mode = boardList
	}
	return b.reload()
}

// save sparar det som är skrivet. Går det inte står texten kvar.
func (b *board) save() tea.Cmd {
	c, text := b.env.deps.Core, b.box.text()
	var err error
	done := ""
	switch b.write {
	case writeNote:
		var n core.Note
		if n, err = c.CreateNote(b.me(), b.heading, text); err == nil {
			b.kind, b.notes = notesCurrent, []core.Note{n} // markera den nya
			b.selected, done = 0, "Lappen sitter på tavlan."
		}
	case writeEdit:
		err, done = c.EditNote(b.me(), b.note.ID, b.heading, text), "Lappen är ändrad."
	case writeReply:
		_, err = c.AddReply(b.me(), b.note.ID, text)
		done = "Svaret är skickat."
	case writeEditReply:
		err, done = c.EditReply(b.me(), b.reply, text), "Svaret är ändrat."
	}
	if err != nil {
		return b.fail(err)
	}
	answered := b.write == writeReply
	cmd := b.stopWriting()
	if answered && b.mode == boardRead {
		b.choose(len(b.replies))
	}
	b.say(done)
	return cmd
}

func (b *board) status() string {
	if b.message == "" {
		return ""
	}
	style := styleError
	if b.good {
		style = styleGood
	}
	return style.Render(wrap(b.message, b.env.width))
}

func (b *board) view() string {
	e := b.env
	switch b.mode {
	case boardList:
		return b.viewList()
	case boardRead, boardConfirm:
		b.pager.lines, _ = b.noteLines()
		foot := b.status()
		if b.mode == boardConfirm {
			what := "Ta bort lappen? Svaren försvinner också. Det går inte att ångra."
			if b.item > 0 {
				what = "Ta bort svaret från " + b.replies[b.item-1].Author + "? Det går inte att ångra."
			}
			foot = styleError.Render(wrap(what, e.width))
		} else if foot == "" {
			foot = b.pager.position(b.readRows())
		}
		return b.pager.view(e.width, b.readRows()) + "\n" + foot
	case boardBody, boardDiscard:
		head := b.heading
		if b.write == writeReply || b.write == writeEditReply {
			head = "Svar på: " + b.note.Title
		}
		foot := b.status()
		if b.mode == boardDiscard {
			foot = styleError.Render(wrap("Slänga det du har skrivit?", e.width))
		}
		return styleTitle.Render(ansi.Truncate(head, e.width, "…")) + "\n\n" + b.box.view(e.width, b.bodyRows()) + "\n" + foot
	}
	b.input.SetWidth(max(e.width-len([]rune(b.input.Prompt))-2, 5))
	help := "Sök i rubriker, texter och svar, även bland de gamla lapparna."
	if b.mode == boardTitle {
		help = "Alla medlemmar ser lappen. Texten skriver du i nästa steg."
	}
	return b.input.View() + "\n\n" + strings.TrimLeft(b.status()+"\n", "\n") + styleDim.Render(wrap(help, e.width))
}

func (b *board) bodyRows() int { return max(b.env.bodyHeight()-4, 1) }
func (b *board) readRows() int { return max(b.env.bodyHeight()-2, 1) }

func replyCount(n int) string {
	if n == 1 {
		return "1 svar"
	}
	return fmt.Sprintf("%d svar", n)
}

// noteMark är märket framför en lapp: oläst, fäst eller inget.
func noteMark(n core.Note) string {
	switch {
	case n.Unread():
		return styleGood.Render("● ")
	case n.Pinned:
		return styleKey.Render("▲ ")
	}
	return "  "
}

func (b *board) viewList() string {
	e := b.env
	if len(b.notes) == 0 {
		empty := "Tavlan är tom."
		switch b.kind {
		case notesOld:
			empty = "Här hamnar lappar som ingen har skrivit på under 90 dagar. Det finns inga än."
		case notesFound:
			empty = "Inga lappar matchar " + b.query + "."
		default:
			if b.canWrite() {
				empty += " Tryck N och sätt upp den första lappen."
			}
		}
		return styleDim.Render(wrap(empty, e.width)) + "\n\n" + b.status()
	}
	status := b.status()
	rows := max(e.bodyHeight()-lipgloss.Height(status)-1, 1)
	start, end := window(len(b.notes), b.selected, rows)
	// Till höger om rubriken: vem, när och hur många svar.
	right := 38
	if e.narrow() {
		right = 0
	}
	var out strings.Builder
	for i := start; i < end; i++ {
		n := b.notes[i]
		marker := "  "
		width := max(e.width-4-right, 8)
		title := pad(ansi.Truncate(n.Title, width, "…"), width)
		if i == b.selected {
			marker, title = styleKey.Render("› "), styleBold.Render(title)
		}
		line := marker + noteMark(n) + title
		if !e.narrow() {
			line += "  " + pad(ansi.Truncate(n.Author, 12, "…"), 12) + styleDim.Render("  "+pad(clock(n.Active), 13))
			if n.Replies > 0 {
				line += styleDim.Render(" " + replyCount(n.Replies))
			}
		}
		out.WriteString(line + "\n")
	}
	return out.String() + status
}

// noteLines är lappen och svaren som rader, och raden där varje del
// börjar.
func (b *board) noteLines() (lines []string, starts []int) {
	width := b.env.width
	text := func(body string) {
		for _, row := range strings.Split(lipgloss.Wrap(body, max(width-2, 10), ""), "\n") {
			lines = append(lines, "  "+strings.TrimRight(row, " "))
		}
	}
	byline := func(item int, name string, mine bool, rest string) {
		marker := "  "
		if item == b.item && len(b.replies) > 0 {
			marker = styleKey.Render("› ")
		}
		style := styleBold
		if mine {
			style = styleAccent
		}
		lines = append(lines, ansi.Truncate(marker+style.Render(name)+styleDim.Render("  "+rest), width, "…"))
	}
	edited := func(on bool) string {
		if on {
			return " · ändrad"
		}
		return ""
	}
	n := b.note
	starts = append(starts, 0)
	for _, row := range strings.Split(lipgloss.Wrap(n.Title, max(width-2, 10), ""), "\n") {
		lines = append(lines, "  "+styleTitle.Render(row))
	}
	rest := clock(n.At) + edited(n.Edited)
	if n.Pinned {
		rest += " · fäst"
	}
	byline(0, n.Author, n.AccountID == b.me(), rest)
	if n.Body != "" {
		lines = append(lines, "")
		text(n.Body)
	}
	if len(b.replies) > 0 {
		lines = append(lines, "", styleDim.Render("  ── "+replyCount(len(b.replies))+" ──"))
	}
	for i, r := range b.replies {
		lines = append(lines, "")
		starts = append(starts, len(lines))
		byline(i+1, r.Author, r.AccountID == b.me(), clock(r.At)+edited(r.Edited))
		text(r.Body)
	}
	return lines, starts
}

// step flyttar markeringen ett steg, eller bläddrar en rad när nästa del
// inte syns än.
func (b *board) step(down bool) {
	lines, starts := b.noteLines()
	b.pager.lines = lines
	rows := b.readRows()
	b.pager.clamp(rows)
	if down {
		if b.item+1 < len(starts) && starts[b.item+1] < b.pager.top+rows {
			b.choose(b.item + 1)
			return
		}
		b.pager.top++
	} else {
		if starts[b.item] >= b.pager.top && b.item > 0 {
			b.choose(b.item - 1)
			return
		}
		b.pager.top--
	}
	b.pager.clamp(rows)
}

// choose markerar en del och bläddrar så att den syns.
func (b *board) choose(item int) {
	b.item = item
	lines, starts := b.noteLines()
	b.pager.lines = lines
	rows, from, to := b.readRows(), starts[item], len(lines)
	if item+1 < len(starts) {
		to = starts[item+1]
	}
	if to > b.pager.top+rows {
		b.pager.top = to - rows
	}
	if from < b.pager.top {
		b.pager.top = from
	}
	b.pager.clamp(rows)
}

// boardLines är lapparna så som de visas i rutan på huvudmenyn.
func boardLines(notes []core.Note, rows int) []string {
	if len(notes) == 0 {
		return []string{styleDim.Render("Tavlan är tom. Tryck A.")}
	}
	var lines []string
	for i, n := range notes {
		if i == rows {
			break
		}
		rest := "  " + n.Author
		if n.Replies > 0 {
			rest += " · " + replyCount(n.Replies)
		}
		lines = append(lines, noteMark(n)+n.Title+styleDim.Render(rest))
	}
	return lines
}
