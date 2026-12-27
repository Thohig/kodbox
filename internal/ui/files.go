package ui

import (
	"errors"
	"path"
	"strings"

	tea "charm.land/bubbletea/v2"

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

	// När en fil är öppen:
	file  string // sökvägen, tom när en mapp visas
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
	f.p = p
	f.branches, _ = f.env.deps.Repos.Branches(p.ID)
	if len(f.branches) == 0 {
		f.message, f.entries, f.file = "Arkivet är tomt. Skicka dit kod med git push.", nil, ""
		return false
	}
	found := false
	for _, b := range f.branches {
		found = found || b == f.rev
	}
	if !found {
		f.rev = f.branches[0]
	}
	return true
}

// open visar en mapp eller en fil. selectName är raden som ska vara
// vald i en mapp, till exempel den man just kom ifrån.
func (f *files) open(name, selectName string) {
	f.message = ""
	if !f.access() {
		return
	}
	name = strings.Trim(path.Clean("/"+name), "/")
	repos := f.env.deps.Repos
	entries, err := repos.Tree(f.p.ID, f.rev, name)
	if err == nil {
		f.dir, f.entries, f.file, f.selected = name, entries, "", 0
		for i, e := range entries {
			if e.Name == selectName {
				f.selected = i
			}
		}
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
	if f.file != "" {
		if f.env.narrow() {
			return hintLine(hint("↑↓←→", "bläddra"), hint("Esc", "tillbaka"))
		}
		return hintLine(hint("↑↓ PgUp/PgDn", "bläddra"), hint("←→", "sidled"), hint("Esc", "tillbaka"))
	}
	hints := []string{hint("↑↓", "välj"), hint("Enter", "öppna")}
	if len(f.branches) > 1 {
		hints = append(hints, hint("G", "gren"))
	}
	return hintLine(append(hints, hint("Esc", "upp"))...)
}

func (f *files) rows() int { return max(f.env.bodyHeight()-2, 1) }

func (f *files) update(msg tea.Msg) (screen, tea.Cmd) {
	if _, ok := msg.(hub.ChannelsChanged); ok {
		f.access() // medlemskapet kan ha ändrats
		return f, nil
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return f, nil
	}
	id := f.p.ID
	back := goTo(func(e *env) *project { return newProject(e, id) })
	if f.file != "" {
		if key.String() == "esc" || key.String() == "q" || key.String() == "backspace" {
			f.open(f.dir, path.Base(f.file))
			return f, nil
		}
		f.pager.update(key, f.rows())
		return f, nil
	}
	switch strings.ToLower(key.String()) {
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
			f.open(path.Join(f.dir, f.entries[f.selected].Name), "")
		}
	}
	return f, nil
}

func (f *files) view() string {
	e := f.env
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
	if len(f.entries) == 0 {
		b.WriteString(styleDim.Render("Mappen är tom."))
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
		switch {
		case i == f.selected:
			b.WriteString(styleKey.Render("› ") + styleBold.Render(name) + styleDim.Render(size) + "\n")
		case entry.Dir:
			b.WriteString("  " + styleTitle.Render(name) + "\n")
		default:
			b.WriteString("  " + name + styleDim.Render(size) + "\n")
		}
	}
	return b.String()
}
