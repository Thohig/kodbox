package ui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/core"
	"kodbox/internal/hub"
	"kodbox/internal/sanitize"
)

type archiveMode int

const (
	archiveAreas    archiveMode = iota // listan över areor
	archiveFiles                       // filerna i en area, ett sökresultat eller det som är nytt
	archiveDetail                      // en fil
	archiveRead                        // en textfil, i bläddraren
	archiveDescribe                    // skriva filens beskrivning
	archiveConfirm                     // ta bort filen?
	archiveAreaName                    // ny area: namnet
	archiveAreaText                    // ny area: beskrivningen
	archiveSearch                      // skriva sökordet
	archiveMount                       // hur man monterar arkivet som en disk
)

// Vad listan med filer visar.
const (
	listArea = iota
	listSearch
	listNew
)

// readMax är den största textfil som går att läsa direkt i terminalen.
const readMax = 256 << 10

// archive är filarkivet: areor med filer som medlemmarna delar. Filerna
// hämtas och skickas med sftp; här bläddrar man, läser beskrivningar
// och sköter sina filer. Behörigheten kontrolleras i core, varje gång.
type archive struct {
	env  *env
	mode archiveMode

	areas   []core.FileArea
	areaSel int
	fresh   map[int64]bool // filer som kommit sedan sist
	freshIn map[int64]int  // hur många av dem per area
	seen    int64          // den senaste filen som har visats som ny

	kind    int // listArea, listSearch eller listNew
	area    core.FileArea
	query   string
	files   []core.File
	fileSel int
	file    core.File

	pager pager
	box   *textbox
	input textinput.Model
	name  string

	project int64 // öppnat från ett projekt: Esc går tillbaka dit
	boxUp   bool  // kontot har en container igång för projektet
	message string
	good    bool
}

type archiveCopied struct{ err error }

func newArchive(e *env) *archive {
	a := &archive{env: e}
	a.reload()
	return a
}

// newProjectArchive öppnar ett projekts area direkt.
func newProjectArchive(e *env, projectID int64) *archive {
	a := &archive{env: e, project: projectID}
	a.reload()
	area, err := e.deps.Core.ProjectFileArea(e.account.ID, projectID)
	if err != nil {
		a.project = 0
		a.fail(err)
		return a
	}
	a.openArea(area)
	return a
}

func resumeArchive(e *env, pos Position) screen {
	if e.deps.Files == nil {
		return newMenu(e)
	}
	if pos.Project != 0 {
		return newProjectArchive(e, pos.Project)
	}
	a := newArchive(e)
	for i, area := range a.areas {
		if area.ID == pos.Area {
			a.areaSel = i
			a.openArea(area)
		}
	}
	return a
}

func (a *archive) position() Position {
	pos := Position{Screen: "archive", Project: a.project}
	if a.mode != archiveAreas && a.kind == listArea {
		pos.Area = a.area.ID
	}
	return pos
}

// init tar reda på om kontot har en container igång, när arkivet är
// öppnat från ett projekt.
func (a *archive) init() tea.Cmd {
	e, id := a.env, a.project
	if id == 0 || e.deps.Boxes == nil {
		return nil
	}
	if _, _, err := e.deps.Core.RunAccess(e.account.ID, id); err != nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return boxState{up: e.deps.Boxes.Running(ctx, id, e.account.ID)}
	}
}

// close antecknar att det som var nytt nu är sett.
func (a *archive) close() {
	if a.seen > 0 {
		a.env.deps.Core.MarkFilesSeen(a.env.account.ID, a.seen)
	}
}

func (a *archive) fail(err error) tea.Cmd {
	text, cmd := fail(err)
	a.message, a.good = capitalizeFirst(text)+".", false
	return cmd
}

func (a *archive) say(text string) { a.message, a.good = text, true }

// reload läser om areorna, vad som är nytt och listan som visas.
func (a *archive) reload() tea.Cmd {
	c, me := a.env.deps.Core, a.env.account.ID
	areas, err := c.FileAreas(me)
	if err != nil {
		return a.fail(err)
	}
	a.areas = areas
	a.areaSel = min(a.areaSel, max(len(areas)-1, 0))
	a.fresh, a.freshIn = map[int64]bool{}, map[int64]int{}
	if news, err := c.NewFiles(me, 500); err == nil {
		for _, f := range news {
			a.fresh[f.ID] = true
			a.freshIn[f.AreaID]++
			a.seen = max(a.seen, f.ID)
		}
	}
	if a.mode == archiveAreas {
		return nil
	}
	return a.loadFiles()
}

// loadFiles läser om listan med filer och filen som visas.
func (a *archive) loadFiles() tea.Cmd {
	c, me := a.env.deps.Core, a.env.account.ID
	var err error
	switch a.kind {
	case listArea:
		if a.area, err = c.FileArea(me, a.area.ID); err == nil {
			a.files, err = c.Files(me, a.area.ID)
		}
	case listSearch:
		a.files, err = c.SearchFiles(me, a.query, 200)
	case listNew:
		// Listan ska stå kvar medan man tittar i den, även om märket
		// för vad som är sett flyttas.
		var keep []core.File
		for _, f := range a.files {
			if got, err := c.File(me, f.ID); err == nil {
				keep = append(keep, got)
			}
		}
		a.files = keep
	}
	if err != nil {
		a.mode, a.files = archiveAreas, nil
		return a.fail(err)
	}
	a.fileSel = min(a.fileSel, max(len(a.files)-1, 0))
	if a.mode >= archiveDetail && a.mode <= archiveConfirm {
		if a.file, err = c.File(me, a.file.ID); err != nil {
			a.mode = archiveFiles
			return a.fail(err)
		}
	}
	return nil
}

func (a *archive) openArea(area core.FileArea) tea.Cmd {
	a.mode, a.kind, a.area, a.fileSel = archiveFiles, listArea, area, 0
	return a.loadFiles()
}

// manages säger om den inloggade får beskriva och ta bort filen: sin
// egen, eller en i en area den sköter. Core kontrollerar det på riktigt.
func (a *archive) manages(f core.File) bool {
	if f.AccountID == a.env.account.ID {
		return true
	}
	for _, area := range a.areas {
		if area.ID == f.AreaID {
			return area.CanManage
		}
	}
	return false
}

func (a *archive) canCopy() bool {
	return a.boxUp && a.project != 0 && a.file.ProjectID == a.project
}

func (a *archive) title() string {
	switch a.mode {
	case archiveAreas:
		return "Filarkiv"
	case archiveAreaName, archiveAreaText:
		return "Filarkiv · Ny area"
	case archiveSearch:
		return "Filarkiv · Sök"
	case archiveMount:
		return "Filarkiv · Som en disk"
	case archiveFiles:
		switch a.kind {
		case listSearch:
			return "Filarkiv · Sökning: " + a.query
		case listNew:
			return "Filarkiv · Nytt sedan sist"
		}
		return "Filarkiv · " + strings.TrimPrefix(a.area.Path(), "/")
	}
	return "Filarkiv · " + a.file.Name
}

func (a *archive) hints() string {
	e := a.env
	switch a.mode {
	case archiveAreas:
		hints := []string{hint("Enter", "öppna"), hint("S", "nytt"), hint("/", "sök"), hint("M", "som disk")}
		if e.account.IsSysop() {
			hints = append(hints, hint("N", "ny area"), hint("T", "ta bort"))
		}
		return hintLine(append(hints, hint("Esc", "meny"))...)
	case archiveFiles:
		return hintLine(hint("↑↓", "välj"), hint("Enter", "visa"), hint("Esc", "tillbaka"))
	case archiveDetail:
		hints := []string{hint("L", "läs")}
		if a.manages(a.file) {
			hints = append(hints, hint("B", "beskriv"), hint("T", "ta bort"))
		}
		if e.account.IsSysop() && !a.file.Approved {
			hints = append(hints, hint("G", "godkänn"))
		}
		if a.canCopy() {
			hints = append(hints, hint("C", "till containern"))
		}
		return hintLine(append(hints, hint("Esc", "tillbaka"))...)
	case archiveRead, archiveMount:
		return hintLine(hint("↑↓", "bläddra"), hint("Esc", "tillbaka"))
	case archiveDescribe:
		return hintLine(hint("Ctrl+S", "spara"), hint("Esc", "avbryt"))
	case archiveConfirm:
		return hintLine(hint("J", "ja, ta bort"), hint("N", "nej"))
	}
	return hintLine(hint("Enter", "fortsätt"), hint("Esc", "avbryt"))
}

func (a *archive) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case boxState:
		a.boxUp = msg.up
		return a, nil
	case archiveCopied:
		if msg.err != nil {
			a.message, a.good = capitalizeFirst(sanitize.Line(msg.err.Error()))+".", false
		} else {
			a.say("Filen ligger i /work i din container.")
		}
		return a, nil
	case hub.Posted, hub.ChannelsChanged, hub.AccountChanged:
		// En ny fil lägger en rad i kanalen. Läs inte om mitt i något
		// man skriver.
		if a.mode <= archiveDetail {
			return a, a.reload()
		}
		return a, nil
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return a, nil
	}
	switch a.mode {
	case archiveAreas:
		return a, a.updateAreas(key)
	case archiveFiles:
		return a, a.updateFiles(key)
	case archiveDetail:
		return a, a.updateDetail(key)
	case archiveRead:
		if key.String() == "esc" || key.String() == "q" {
			a.mode = archiveDetail
		} else {
			a.pager.update(key, a.env.bodyHeight()-1)
		}
		return a, nil
	case archiveMount:
		if key.String() == "esc" || key.String() == "q" {
			a.mode = archiveAreas
			return a, a.reload()
		}
		a.pager.update(key, a.env.bodyHeight()-1)
		return a, nil
	case archiveDescribe:
		return a, a.updateDescribe(key)
	case archiveConfirm:
		a.mode = archiveDetail
		if strings.ToLower(key.String()) != "j" {
			return a, nil
		}
		if err := a.env.deps.Core.DeleteFile(a.env.account.ID, a.file.ID); err != nil {
			return a, a.fail(err)
		}
		a.mode = archiveFiles
		cmd := a.reload()
		a.say("Filen " + a.file.Name + " är borttagen.")
		return a, cmd
	}
	return a, a.updateInput(key, msg)
}

func (a *archive) updateAreas(key tea.KeyPressMsg) tea.Cmd {
	a.message = ""
	c, me := a.env.deps.Core, a.env.account.ID
	switch strings.ToLower(key.String()) {
	case "esc":
		return goTo(newMenu)
	case "up":
		a.areaSel = max(a.areaSel-1, 0)
	case "down":
		a.areaSel = min(a.areaSel+1, max(len(a.areas)-1, 0))
	case "enter":
		if len(a.areas) > 0 {
			return a.openArea(a.areas[a.areaSel])
		}
	case "s":
		news, err := c.NewFiles(me, 200)
		if err != nil {
			return a.fail(err)
		}
		a.mode, a.kind, a.files, a.fileSel = archiveFiles, listNew, news, 0
	case "m":
		a.mode, a.pager = archiveMount, pager{}
	case "/":
		a.mode = archiveSearch
		a.input = newInput("Sök: ", 40)
	case "n":
		if a.env.account.IsSysop() {
			a.mode = archiveAreaName
			a.input = newInput("Areans namn: ", 32)
		}
	case "t":
		if a.env.account.IsSysop() && len(a.areas) > 0 {
			area := a.areas[a.areaSel]
			if err := c.DeleteFileArea(me, area.ID); err != nil {
				if err == core.ErrNotFound {
					a.message, a.good = "Ett projekts area försvinner med projektet.", false
					return nil
				}
				return a.fail(err)
			}
			cmd := a.reload()
			a.say("Arean " + area.Name + " är borttagen.")
			return cmd
		}
	}
	return nil
}

func (a *archive) updateFiles(key tea.KeyPressMsg) tea.Cmd {
	a.message = ""
	switch strings.ToLower(key.String()) {
	case "esc":
		if a.project != 0 {
			id := a.project
			return goTo(func(e *env) *project { return newProject(e, id) })
		}
		a.mode = archiveAreas
		return a.reload()
	case "up":
		a.fileSel = max(a.fileSel-1, 0)
	case "down":
		a.fileSel = min(a.fileSel+1, max(len(a.files)-1, 0))
	case "enter":
		if len(a.files) > 0 {
			a.mode, a.file = archiveDetail, a.files[a.fileSel]
		}
	}
	return nil
}

func (a *archive) updateDetail(key tea.KeyPressMsg) tea.Cmd {
	a.message = ""
	c, me := a.env.deps.Core, a.env.account.ID
	switch strings.ToLower(key.String()) {
	case "esc":
		a.mode = archiveFiles
	case "l":
		return a.read()
	case "b":
		if a.manages(a.file) {
			a.mode, a.box = archiveDescribe, newTextbox(a.file.Description)
		}
	case "t":
		if a.manages(a.file) {
			a.mode = archiveConfirm
		}
	case "g":
		if a.env.account.IsSysop() && !a.file.Approved {
			if err := c.ApproveFile(me, a.file.ID); err != nil {
				return a.fail(err)
			}
			cmd := a.reload()
			a.say("Filen är godkänd och syns nu för alla.")
			return cmd
		}
	case "c":
		if a.canCopy() {
			return a.copyToBox()
		}
	}
	return nil
}

func (a *archive) updateDescribe(key tea.KeyPressMsg) tea.Cmd {
	switch key.String() {
	case "esc":
		a.mode = archiveDetail
	case "ctrl+s":
		a.mode = archiveDetail
		if err := a.env.deps.Core.SetFileDescription(a.env.account.ID, a.file.ID, a.box.text()); err != nil {
			return a.fail(err)
		}
		cmd := a.reload()
		a.say("Beskrivningen är sparad.")
		return cmd
	default:
		a.box.update(key, a.describeRows())
	}
	return nil
}

func (a *archive) describeRows() int { return max(a.env.bodyHeight()-3, 1) }

// updateInput tar hand om de lägen där man skriver en rad.
func (a *archive) updateInput(key tea.KeyPressMsg, msg tea.Msg) tea.Cmd {
	c, me := a.env.deps.Core, a.env.account.ID
	switch key.String() {
	case "esc":
		a.mode, a.message = archiveAreas, ""
		return nil
	case "enter":
		value := strings.TrimSpace(a.input.Value())
		switch a.mode {
		case archiveSearch:
			if value == "" {
				a.mode = archiveAreas
				return nil
			}
			a.mode, a.kind, a.query, a.fileSel, a.message = archiveFiles, listSearch, sanitize.Line(value), 0, ""
			return a.loadFiles()
		case archiveAreaName:
			name, err := core.CleanAreaName(value)
			if err != nil {
				a.input.Reset()
				a.message, a.good = capitalizeFirst(err.Error())+".", false
				return nil
			}
			a.name, a.mode, a.message = name, archiveAreaText, ""
			a.input = newInput("Beskrivning (får vara tom): ", 80)
		case archiveAreaText:
			a.mode = archiveAreas
			if _, err := c.CreateFileArea(me, a.name, value); err != nil {
				return a.fail(err)
			}
			cmd := a.reload()
			a.say("Arean " + a.name + " är skapad.")
			return cmd
		}
		return nil
	}
	var cmd tea.Cmd
	a.input, cmd = a.input.Update(msg)
	return cmd
}

// read visar en textfil i bläddraren. Det räknas inte som en hämtning.
func (a *archive) read() tea.Cmd {
	e := a.env
	f, err := e.deps.Core.File(e.account.ID, a.file.ID)
	if err != nil {
		return a.fail(err)
	}
	if f.Size > readMax {
		a.message, a.good = "Filen är för stor för att läsa här. Hämta den med sftp.", false
		return nil
	}
	file, err := e.deps.Files.Open(f.Blob)
	if err != nil {
		a.message, a.good = "Filens innehåll går inte att läsa just nu.", false
		return nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, readMax))
	if err != nil || !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		a.message, a.good = "Det är ingen textfil. Hämta den med sftp.", false
		return nil
	}
	text := strings.TrimRight(sanitize.Code(strings.ReplaceAll(string(data), "\r\n", "\n")), "\n")
	a.mode, a.pager = archiveRead, pager{lines: strings.Split(text, "\n")}
	return nil
}

// copyToBox lägger filen i /work i den inloggades container för
// projektet. Behörigheten kontrolleras här, varje gång.
func (a *archive) copyToBox() tea.Cmd {
	e, id := a.env, a.project
	account, _, err := e.deps.Core.RunAccess(e.account.ID, id)
	if err != nil {
		return a.fail(err)
	}
	f, err := e.deps.Core.File(e.account.ID, a.file.ID)
	if err != nil {
		return a.fail(err)
	}
	if f.ProjectID != id {
		return nil
	}
	boxes, store := e.deps.Boxes, e.deps.Files
	a.say("Kopierar " + f.Name + " till containern ...")
	return func() tea.Msg {
		file, err := store.Open(f.Blob)
		if err != nil {
			return archiveCopied{fmt.Errorf("filens innehåll går inte att läsa just nu")}
		}
		defer file.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := boxes.Put(ctx, id, account.ID, f.Name, f.Size, file); err != nil {
			if err == context.DeadlineExceeded {
				err = fmt.Errorf("det tog för lång tid")
			}
			return archiveCopied{fmt.Errorf("filen gick inte att kopiera in: %v", err)}
		}
		return archiveCopied{}
	}
}

func (a *archive) status() string {
	switch {
	case a.message == "":
		return ""
	case a.good:
		return "\n" + styleGood.Render(wrap(a.message, a.env.width))
	}
	return "\n" + styleError.Render(wrap(a.message, a.env.width))
}

// host är adressen man ger sftp.
func (a *archive) host() string {
	if host := a.env.deps.Host; host != "" {
		return host
	}
	return "kodbox"
}

func (a *archive) view() string {
	e := a.env
	switch a.mode {
	case archiveAreas:
		return a.viewAreas()
	case archiveFiles:
		return a.viewFiles()
	case archiveRead:
		rows := e.bodyHeight() - 1
		return a.pager.view(e.width, rows) + "\n" + a.pager.position(rows)
	case archiveMount:
		rows := e.bodyHeight() - 1
		a.pager.lines = mountGuide(a.host(), e.width)
		return a.pager.view(e.width, rows) + "\n" + a.pager.position(rows)
	case archiveDescribe:
		head := styleDim.Render(wrap("Beskriv "+a.file.Name+": vad det är och hur man använder det.", e.width)) + "\n\n"
		return head + a.box.view(e.width, a.describeRows())
	case archiveDetail, archiveConfirm:
		return a.viewDetail()
	}
	a.input.SetWidth(max(e.width-len([]rune(a.input.Prompt))-2, 5))
	help := "Sök på filnamn och beskrivning i alla areor du ser."
	switch a.mode {
	case archiveAreaName:
		help = "Namnet används i sökvägen för sftp: a–z, siffror, - och _."
	case archiveAreaText:
		help = "Arean " + a.name + " syns för alla. Sysop väljer vilka som får ladda upp."
	}
	return a.input.View() + "\n" + a.status() + "\n" + styleDim.Render(wrap(help, e.width))
}

func (a *archive) viewAreas() string {
	e := a.env
	how := a.howTo()
	if len(a.areas) == 0 {
		empty := "Det finns inga areor än."
		if e.account.IsSysop() {
			empty += " Tryck N för att skapa den första."
		}
		return styleDim.Render(wrap(empty, e.width)) + "\n" + a.status()
	}
	rows := max(e.bodyHeight()-lipgloss.Height(how)-strings.Count(a.status(), "\n")-2, 1)
	start, end := window(len(a.areas), a.areaSel, rows)
	width := 8
	for _, area := range a.areas {
		width = max(width, lipgloss.Width(strings.TrimPrefix(area.Path(), "/")))
	}
	width = min(width, max(e.width/2, 8))
	var b strings.Builder
	for i := start; i < end; i++ {
		area := a.areas[i]
		marker, name := "  ", pad(strings.TrimPrefix(area.Path(), "/"), width)
		if i == a.areaSel {
			marker, name = styleKey.Render("› "), styleBold.Render(name)
		}
		count := fmt.Sprintf("%d filer", area.Files)
		if area.Files == 1 {
			count = "1 fil"
		}
		line := marker + name + styleDim.Render("  "+pad(count, 9))
		if n := a.freshIn[area.ID]; n > 0 {
			word := "nya"
			if n == 1 {
				word = "ny"
			}
			line += styleGood.Render(fmt.Sprintf("  %d %s", n, word))
		}
		if area.Description != "" && !e.narrow() {
			line += styleDim.Render("  " + area.Description)
		}
		b.WriteString(line + "\n")
	}
	return b.String() + a.status() + "\n" + how
}

// howTo förklarar hur man hämtar och skickar filer.
func (a *archive) howTo() string {
	e := a.env
	lines := []string{styleTitle.Render("Hämta och skicka") + styleDim.Render("  med samma nyckel som du ringer upp med")}
	lines = append(lines, "  "+styleBold.Render("sftp "+a.host()))
	example := "verktyg"
	if len(a.areas) > 0 {
		example = strings.TrimPrefix(a.areas[min(a.areaSel, len(a.areas)-1)].Path(), "/")
	}
	lines = append(lines, styleDim.Render("  get /"+example+"/fil.zip      hämtar"))
	if e.deps.Core.Can(e.account.ID, core.FeatureUpload) {
		lines = append(lines, styleDim.Render("  put fil.zip /"+example+"/     skickar"))
		l := e.deps.FileLimits
		if used, allowed, err := e.deps.Core.FileUsage(e.account.ID); err == nil {
			lines = append(lines, styleDim.Render(fmt.Sprintf("  Du använder %s av %s. Största fil: %d MB.", core.FormatSize(used), core.FormatSize(allowed), l.MaxFileMB)))
		}
	} else {
		lines = append(lines, styleDim.Render("  Att ladda upp är inte påslaget för ditt konto. Be sysop om det."))
	}
	return strings.Join(lines, "\n")
}

func (a *archive) viewFiles() string {
	e := a.env
	if len(a.files) == 0 {
		empty := "Här finns inga filer än."
		switch a.kind {
		case listSearch:
			empty = "Inga filer matchar " + a.query + "."
		case listNew:
			empty = "Inget nytt sedan sist."
		default:
			if a.area.CanUpload {
				empty += " Skicka den första med sftp: put fil.zip " + a.area.Path() + "/"
			}
		}
		return styleDim.Render(wrap(empty, e.width)) + "\n" + a.status()
	}
	head := ""
	if a.kind == listArea && a.area.Description != "" {
		head = styleDim.Render(ansi.Truncate(a.area.Description, e.width, "…")) + "\n\n"
	}
	rows := max(e.bodyHeight()-lipgloss.Height(head)-strings.Count(a.status(), "\n")-1, 1)
	start, end := window(len(a.files), a.fileSel, rows)
	width := 12
	for _, f := range a.files {
		width = max(width, lipgloss.Width(f.Name))
	}
	width = min(width, max(e.width/3, 12))
	var b strings.Builder
	for i := start; i < end; i++ {
		f := a.files[i]
		marker, name := "  ", pad(ansi.Truncate(f.Name, width, "…"), width)
		if i == a.fileSel {
			marker, name = styleKey.Render("› "), styleBold.Render(name)
		}
		line := marker + name + "  " + styleDim.Render(fmt.Sprintf("%7s", core.FormatSize(f.Size)))
		if !e.narrow() {
			line += styleDim.Render("  "+pad(clock(f.At), 12)+"  ") + pad(f.Uploader, 10)
		}
		switch {
		case !f.Approved:
			line += styleKey.Render("  väntar")
		case a.fresh[f.ID]:
			line += styleGood.Render("  ny")
		}
		if a.kind != listArea && !e.narrow() {
			line += styleDim.Render("  " + strings.TrimPrefix(f.Path(), "/"))
		} else if first, _, _ := strings.Cut(f.Description, "\n"); first != "" && !e.narrow() {
			line += styleDim.Render("  " + first)
		}
		b.WriteString(line + "\n")
	}
	return head + b.String() + a.status()
}

func (a *archive) viewDetail() string {
	e, f := a.env, a.file
	downloads := fmt.Sprintf("%d hämtningar", f.Downloads)
	if f.Downloads == 1 {
		downloads = "1 hämtning"
	}
	var b strings.Builder
	b.WriteString(styleTitle.Render(f.Name) + styleDim.Render("  "+core.FormatSize(f.Size)) + "\n")
	b.WriteString(styleDim.Render(wrap(fmt.Sprintf("Uppladdad %s av %s · %s", clock(f.At), f.Uploader, downloads), e.width)) + "\n")
	if !f.Approved {
		b.WriteString(styleKey.Render(wrap("Väntar på att sysop godkänner den. Tills dess ser bara du och sysop filen.", e.width)) + "\n")
	}
	b.WriteString("\n")
	if f.Description == "" {
		none := "Ingen beskrivning än."
		if a.manages(f) {
			none += " Tryck B för att skriva en."
		}
		b.WriteString(styleDim.Render(none) + "\n")
	} else {
		b.WriteString(wrap(f.Description, e.width) + "\n")
	}
	b.WriteString("\n" + styleTitle.Render("Hämta") + "\n")
	b.WriteString("  " + styleBold.Render("sftp "+a.host()+":"+f.Path()) + "\n\n")
	b.WriteString(styleDim.Render("SHA-256") + "\n  " + styleDim.Render(wrap(f.SHA256, max(e.width-2, 16))) + "\n")
	if a.mode == archiveConfirm {
		b.WriteString("\n" + styleKey.Render(wrap("Ta bort "+f.Name+"? Det går inte att ångra. [J/N]", e.width)) + "\n")
	}
	return b.String() + a.status()
}

// pad fyller ut texten med mellanslag till bredden.
func pad(text string, width int) string {
	return text + strings.Repeat(" ", max(width-lipgloss.Width(text), 0))
}
