package ui

import (
	"errors"
	"path"
	"sort"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"kodbox/internal/core"
	"kodbox/internal/hub"
	"kodbox/internal/repo"
	"kodbox/internal/sanitize"
	"kodbox/internal/sysinfo"
)

// files bläddrar i projektets filer: mappar, och filer med radnummer
// och färgad syntax. Varje gång något hämtas kontrollerar core först att
// användaren fortfarande är med i projektet.
type files struct {
	env      *env
	p        core.Project
	branches []string
	rev      string
	dir      string
	entries  []repo.Entry
	selected int
	message  string
	notice   string          // ett besked som inte hindrar att filerna visas
	drafts   map[string]bool // filer på grenen med osparade ändringar i editorn
	writer   bool            // användaren får ändra i projektet
	naming   bool            // skriver namnet på en ny fil
	empty    bool            // arkivet har ingen kod än
	input    textinput.Model

	// När en fil är öppen:
	pick  *picker // söker i alla filer
	file  string  // sökvägen, tom när en mapp visas
	pager pager
	note  string // i stället för innehållet: binär fil, för stor fil
}

func newFiles(e *env, projectID int64) *files {
	f := &files{env: e}
	f.p.ID = projectID
	f.open("", "")
	return f
}

// resumeFiles öppnar filbläddraren där man stod före en omstart.
func resumeFiles(e *env, pos Position) *files {
	f := &files{env: e, rev: pos.Rev}
	f.p.ID = pos.Project
	if f.open(path.Dir(pos.Path), ""); f.message == "" && pos.Path != "" {
		f.open(pos.Path, "")
		if f.file == "" && f.message != "" {
			f.message = ""
			f.open(path.Dir(pos.Path), path.Base(pos.Path))
		}
		f.pager.top = pos.Offset
	}
	return f
}

func (f *files) position() Position {
	where := f.dir
	if f.file != "" {
		where = f.file
	}
	return Position{Screen: "files", Project: f.p.ID, Rev: f.rev, Path: where, Offset: f.pager.top}
}

// access kontrollerar att användaren får se projektet, och hämtar
// grenarna. Svaret är falskt om det inte finns något att visa.
func (f *files) access() bool {
	p, err := f.env.deps.Core.Project(f.env.account.ID, f.p.ID)
	if err != nil {
		f.message, f.entries, f.file = "Projektet finns inte, eller så är du inte längre med i det.", nil, ""
		return false
	}
	f.p, f.writer = p, p.Role.CanWrite()
	f.branches, _ = f.env.deps.Repos.Branches(p.ID)
	if len(f.branches) == 0 {
		// I ett tomt arkiv finns bara det som håller på att skrivas.
		f.rev, f.file = repo.DefaultBranch, ""
		f.loadDrafts()
		f.empty = true
		return false
	}
	f.empty = false
	found := false
	for _, b := range f.branches {
		found = found || b == f.rev
	}
	if !found {
		f.rev = f.branches[0]
	}
	f.loadDrafts()
	return true
}

// open visar en mapp eller en fil. selectName är raden som ska vara
// vald i en mapp, till exempel den man just kom ifrån.
func (f *files) open(name, selectName string) {
	f.message = ""
	hasCode := f.access()
	if f.message != "" {
		return
	}
	name = strings.Trim(path.Clean("/"+name), "/")
	repos := f.env.deps.Repos
	var entries []repo.Entry
	err := repo.ErrNotFound
	if hasCode {
		entries, err = repos.Tree(f.p.ID, f.rev, name)
	}
	if err != nil && !hasCode && !f.draftDir(name) {
		name = "" // i ett tomt arkiv finns bara mapparna med utkast
	}
	// En mapp i arkivet, eller en som bara finns för att ett utkast
	// ligger i den.
	if err == nil || f.draftDir(name) {
		f.dir, f.file, f.selected = name, "", 0
		f.entries = f.withDrafts(entries)
		f.selectName(selectName)
		return
	}
	file, err := repos.File(f.p.ID, f.rev, name)
	f.pager, f.note = pager{}, ""
	switch {
	case errors.Is(err, repo.ErrTooLarge):
		f.note = "Filen är " + sysinfo.Size(uint64(file.Size)) + " och för stor för att visas här. Hämta den med git."
	case err != nil:
		f.message = "Hittar inte " + sanitize.Line(name) + " i " + f.rev + "."
		return
	case file.Binary:
		f.note = "Binär fil, " + sysinfo.Size(uint64(file.Size)) + "."
	case file.Text == "":
		f.note = "Filen är tom."
	default:
		f.pager.lines = numbered(highlight(path.Base(name), file.Text))
	}
	f.file = name
}

// loadDrafts hämtar vilka filer på grenen som har osparade ändringar.
func (f *files) loadDrafts() {
	f.drafts = map[string]bool{}
	if f.env.deps.Docs == nil {
		return
	}
	rev := f.rev
	if rev == "" {
		rev = repo.DefaultBranch
	}
	for _, key := range f.env.deps.Docs.Drafts(f.p.ID) {
		if key.Branch == rev {
			f.drafts[key.Path] = true
		}
	}
}

// draftDir säger om det ligger ett utkast i mappen eller under den.
func (f *files) draftDir(dir string) bool {
	if dir == "" {
		return true
	}
	for name := range f.drafts {
		if strings.HasPrefix(name, dir+"/") {
			return true
		}
	}
	return false
}

// withDrafts lägger till nya filer som bara finns som utkast, och
// mapparna de ligger i, så att de går att hitta igen.
func (f *files) withDrafts(entries []repo.Entry) []repo.Entry {
	have := map[string]bool{}
	for _, e := range entries {
		have[e.Name] = true
	}
	for name := range f.drafts {
		rest, ok := strings.CutPrefix(name, f.dirPrefix())
		if !ok {
			continue
		}
		first, _, deeper := strings.Cut(rest, "/")
		if !have[first] {
			entries = append(entries, repo.Entry{Name: first, Dir: deeper})
			have[first] = true
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries
}

func (f *files) dirPrefix() string {
	if f.dir == "" {
		return ""
	}
	return f.dir + "/"
}

// inArchive säger om filen eller mappen finns i arkivet på grenen.
func (f *files) inArchive(name string) bool {
	if _, err := f.env.deps.Repos.Tree(f.p.ID, f.rev, name); err == nil {
		return true
	}
	_, err := f.env.deps.Repos.File(f.p.ID, f.rev, name)
	return err == nil || errors.Is(err, repo.ErrTooLarge)
}

// selectName ställer markeringen på filen med det namnet.
func (f *files) selectName(name string) {
	for i, e := range f.entries {
		if e.Name == name {
			f.selected = i
		}
	}
}

func (f *files) title() string {
	where := f.dir
	if f.file != "" {
		where = f.file
	}
	if where == "" {
		return f.p.Name + " · Filer"
	}
	return f.p.Name + " · " + sanitize.Line(where)
}

func (f *files) hints() string {
	if f.pick != nil {
		return f.pick.hints()
	}
	if f.file != "" {
		if f.env.narrow() {
			return hintLine(hint("↑↓←→", "bläddra"), hint("Esc", "tillbaka"))
		}
		return hintLine(hint("↑↓ PgUp/PgDn", "bläddra"), hint("←→", "sidled"), hint("Esc", "tillbaka"))
	}
	if f.naming {
		return hintLine(hint("Enter", "skapa"), hint("Esc", "avbryt"))
	}
	hints := []string{hint("↑↓", "välj"), hint("Enter", "öppna")}
	if f.writer {
		hints = append(hints, hint("E", "redigera"), hint("N", "ny fil"))
	}
	if !f.empty && !f.env.narrow() {
		hints = append(hints, hint("S", "sök"))
	}
	if len(f.branches) > 1 {
		hints = append(hints, hint("G", "gren"))
	}
	return hintLine(append(hints, hint("Esc", "upp"))...)
}

func (f *files) rows() int {
	if f.naming || f.notice != "" {
		return max(f.env.bodyHeight()-6, 1)
	}
	return max(f.env.bodyHeight()-2, 1)
}

func (f *files) update(msg tea.Msg) (screen, tea.Cmd) {
	if _, ok := msg.(hub.ChannelsChanged); ok {
		f.access() // medlemskapet kan ha ändrats
		return f, nil
	}
	if f.pick != nil {
		return f, f.updatePick(msg)
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return f, nil
	}
	id, rev := f.p.ID, f.rev
	back := goTo(func(e *env) *project { return newProject(e, id) })
	edit := func(name string) tea.Cmd {
		return goTo(func(e *env) screen { return openEditor(e, id, rev, name) })
	}
	f.notice = ""
	if f.naming {
		switch key.String() {
		case "esc":
			f.naming = false
		case "enter":
			f.naming = false
			name, err := repo.CleanFilePath(path.Join(f.dir, strings.TrimSpace(f.input.Value())))
			if err != nil {
				f.notice = "Det går inte att ha en fil som heter så."
				return f, nil
			}
			return f, edit(name)
		default:
			var cmd tea.Cmd
			f.input, cmd = f.input.Update(msg)
			return f, cmd
		}
		return f, nil
	}
	if f.file != "" {
		switch key.String() {
		case "esc", "q", "backspace":
			f.open(f.dir, path.Base(f.file))
			return f, nil
		case "e", "E":
			if f.writer {
				return f, edit(f.file)
			}
		}
		f.pager.update(key, f.rows())
		return f, nil
	}
	switch strings.ToLower(key.String()) {
	case "n":
		if f.writer && f.message == "" {
			f.naming = true
			f.input = newInput("Ny fil: "+f.dirPrefix(), 100)
		}
	case "s":
		if f.message == "" && !f.empty {
			f.pick = newSearch("", func(query string) ([]place, string) {
				// Behörigheten kan ha ändrats sedan sökrutan öppnades.
				if !f.access() {
					return nil, "Projektet finns inte, eller så är du inte längre med i det."
				}
				texts, partial := projectTexts(f.env, f.p.ID, f.rev, f.writer)
				return searchTexts(texts, partial, "", query)
			})
		}
	case "e":
		if f.writer && len(f.entries) > 0 && !f.entries[f.selected].Dir {
			return f, edit(path.Join(f.dir, f.entries[f.selected].Name))
		}
	case "esc", "backspace", "left":
		if f.dir == "" || len(f.entries) == 0 && f.message != "" {
			return f, back
		}
		f.open(path.Dir(f.dir), path.Base(f.dir))
	case "up", "k":
		f.selected = max(f.selected-1, 0)
	case "down", "j":
		f.selected = min(f.selected+1, max(len(f.entries)-1, 0))
	case "pgup":
		f.selected = max(f.selected-f.rows(), 0)
	case "pgdown":
		f.selected = min(f.selected+f.rows(), max(len(f.entries)-1, 0))
	case "g":
		for i, b := range f.branches {
			if b == f.rev && len(f.branches) > 1 {
				f.rev = f.branches[(i+1)%len(f.branches)]
				f.open("", "")
				break
			}
		}
	case "enter", "right":
		if len(f.entries) > 0 {
			name := path.Join(f.dir, f.entries[f.selected].Name)
			if !f.entries[f.selected].Dir && !f.inArchive(name) {
				// Filen finns bara som utkast, så den öppnas i editorn.
				if f.writer {
					return f, edit(name)
				}
				return f, nil
			}
			f.open(name, "")
		}
	}
	return f, nil
}

// updatePick sköter sökningen i alla filer. Den som får skriva hamnar i
// editorn, övriga i filen som den visas här.
func (f *files) updatePick(msg tea.Msg) tea.Cmd {
	chosen, closed, cmd := f.pick.update(msg, f.rows())
	if closed {
		f.pick = nil
	}
	if chosen == nil {
		return cmd
	}
	to := *chosen
	f.pick = nil
	if f.writer {
		id, rev := f.p.ID, f.rev
		return goTo(func(e *env) screen {
			s := openEditor(e, id, rev, to.path)
			if ed, ok := s.(*editor); ok {
				ed.jump(to.pos)
			}
			return s
		})
	}
	f.dir = strings.TrimPrefix(path.Dir(to.path), ".")
	f.open(to.path, "")
	f.pager.top = max(to.pos.Line-f.rows()/2, 0)
	return nil
}

func (f *files) view() string {
	e := f.env
	if f.pick != nil {
		return f.pick.view(e)
	}
	if f.message != "" {
		return styleError.Render(wrap(f.message, e.width)) + "\n\n" + styleDim.Render("Esc tar dig tillbaka.")
	}
	header := styleDim.Render("gren ") + styleAccent.Render(f.rev)
	if f.file != "" {
		if f.note != "" {
			return header + "\n\n" + styleDim.Render(wrap(f.note, e.width))
		}
		if pos := f.pager.position(f.rows()); pos != "" {
			header += styleDim.Render(" · ") + pos
		}
		return header + "\n\n" + f.pager.view(e.width, f.rows())
	}
	var b strings.Builder
	b.WriteString(header + "\n\n")
	switch {
	case len(f.entries) > 0:
	case f.empty && f.writer:
		b.WriteString(styleDim.Render(wrap("Arkivet är tomt. Tryck N för att skriva den första filen här, eller skicka dit kod med git push.", e.width)) + "\n")
	case f.empty:
		b.WriteString(styleDim.Render(wrap("Arkivet är tomt.", e.width)) + "\n")
	default:
		b.WriteString(styleDim.Render("Mappen är tom.") + "\n")
	}

	start, end := window(len(f.entries), f.selected, f.rows())
	for i := start; i < end; i++ {
		entry := f.entries[i]
		name := sanitize.Line(entry.Name)
		size := ""
		if entry.Dir {
			name += "/"
		} else {
			size = "  " + sysinfo.Size(uint64(entry.Size))
		}
		if !entry.Dir && f.drafts[path.Join(f.dir, entry.Name)] {
			size = "  " + styleKey.Render("osparat i editorn")
		}
		switch {
		case i == f.selected:
			b.WriteString(styleKey.Render("› ") + styleBold.Render(name) + sizeStyle(size) + "\n")
		case entry.Dir:
			b.WriteString("  " + styleTitle.Render(name) + "\n")
		default:
			b.WriteString("  " + name + sizeStyle(size) + "\n")
		}
	}
	if f.naming {
		f.input.SetWidth(max(e.width-lipgloss.Width(f.input.Prompt)-2, 5))
		b.WriteString("\n" + f.input.View() + "\n" + styleDim.Render(wrap("Skriv mappar med snedstreck, till exempel cmd/hej/main.go.", e.width)))
	} else if f.notice != "" {
		b.WriteString("\n" + styleError.Render(wrap(f.notice, e.width)))
	}
	return b.String()
}

// sizeStyle gör storleken grå, men låter en redan färgad text vara.
func sizeStyle(size string) string {
	if strings.Contains(size, "\x1b") {
		return size
	}
	return styleDim.Render(size)
}
