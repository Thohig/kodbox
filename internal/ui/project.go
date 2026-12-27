package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/core"
	"kodbox/internal/door"
	"kodbox/internal/hub"
	"kodbox/internal/sanitize"
	"kodbox/internal/sysinfo"
)

type projectMode int

const (
	projectOverview projectMode = iota
	projectMembers
	projectAddName
	projectAddRole
	projectConfirmRemove // ta bort en medlem, eller lämna
	projectConfirmDelete // ta bort hela projektet
)

// project är ett projekts översikt, med medlemmar och vägen vidare till
// filer, historik och kanalen. Skärmen visar bara det core släpper
// igenom: den som inte är medlem kommer aldrig hit.
type project struct {
	env     *env
	id      int64
	p       core.Project
	mode    projectMode
	message string
	good    bool
	gone    bool // projektet finns inte (längre) för den här användaren
	boxUp   bool // användarens container för projektet finns

	events   []core.ProjectEvent
	branches []string
	size     int64

	members  []core.ProjectMember
	selected int
	input    textinput.Model
	addName  string
}

func newProject(e *env, id int64) *project {
	p := &project{env: e, id: id}
	p.reload()
	return p
}

func (p *project) init() tea.Cmd { return p.checkBox() }

func (p *project) fail(err error) tea.Cmd {
	var cmd tea.Cmd
	p.message, cmd = fail(err)
	p.good = false
	return cmd
}

// reload hämtar projektet på nytt. Det gör också att en ändrad roll
// eller ett borttaget medlemskap syns direkt.
func (p *project) reload() tea.Cmd {
	c, me := p.env.deps.Core, p.env.account.ID
	found, err := c.Project(me, p.id)
	if err != nil {
		p.gone = true
		return p.fail(err)
	}
	p.p = found
	if p.events, err = c.ProjectEvents(me, p.id, 5); err != nil {
		return p.fail(err)
	}
	if len(p.events) > 0 {
		c.MarkProjectSeen(me, p.id, p.events[0].ID)
	}
	if p.members, err = c.ProjectMembers(me, p.id); err != nil {
		return p.fail(err)
	}
	p.selected = min(p.selected, max(len(p.members)-1, 0))
	if repos := p.env.deps.Repos; repos != nil {
		p.branches, _ = repos.Branches(p.id)
		p.size, _ = repos.Size(p.id)
	}
	return nil
}

func (p *project) title() string {
	switch p.mode {
	case projectMembers, projectAddName, projectAddRole, projectConfirmRemove:
		return p.p.Name + " · Medlemmar"
	}
	return "Projekt " + p.p.Name
}

func (p *project) owner() bool { return p.p.Role == core.ProjectOwner }

func (p *project) hints() string {
	switch p.mode {
	case projectMembers:
		if p.owner() && p.env.narrow() {
			return hintLine(hint("A", "ny"), hint("Enter", "roll"), hint("T", "bort"), hint("Esc", "åter"))
		}
		if p.owner() {
			return hintLine(hint("↑↓", "välj"), hint("A", "lägg till"), hint("Enter", "byt roll"), hint("T", "ta bort"), hint("Esc", "tillbaka"))
		}
		return hintLine(hint("L", "lämna projektet"), hint("Esc", "tillbaka"))
	case projectAddName:
		return hintLine(hint("Enter", "fortsätt"), hint("Esc", "avbryt"))
	case projectAddRole:
		return hintLine(hint("L", "läsa"), hint("S", "skriva"), hint("Esc", "avbryt"))
	case projectConfirmRemove:
		return hintLine(hint("J", "ja"), hint("N", "nej"))
	case projectConfirmDelete:
		return hintLine(hint("Enter", "ta bort för alltid"), hint("Esc", "avbryt"))
	}
	return hintLine(hint("Esc", "alla projekt"))
}

func (p *project) position() Position { return Position{Screen: "project", Project: p.id} }

func (p *project) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case boxState:
		p.boxUp = msg.up
		if msg.note != "" {
			p.message, p.good = msg.note, true
		}
		if msg.err != nil {
			p.message, p.good = capitalizeFirst(sanitize.Line(msg.err.Error()))+".", false
		}
		return p, nil
	case hub.ChannelsChanged, hub.AccountChanged, hub.ProjectActivity:
		if p.mode == projectOverview || p.mode == projectMembers {
			return p, p.reload()
		}
		return p, nil
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return p, nil
	}
	if p.gone {
		return p, goTo(newProjects)
	}
	switch p.mode {
	case projectMembers:
		return p, p.updateMembers(key)
	case projectAddName, projectAddRole:
		return p, p.updateAdd(key, msg)
	case projectConfirmRemove:
		return p, p.updateRemove(key)
	case projectConfirmDelete:
		return p.updateDelete(key, msg)
	}
	p.message = ""
	id, channel := p.id, p.p.ChannelID
	switch strings.ToLower(key.String()) {
	case "esc":
		return p, goTo(newProjects)
	case "f":
		return p, goTo(func(e *env) *files { return newFiles(e, id) })
	case "h":
		return p, goTo(func(e *env) *history { return newHistory(e, id) })
	case "k":
		return p, goTo(func(e *env) *chat { return openChat(e, channel) })
	case "m":
		p.mode = projectMembers
	case "a":
		if p.env.deps.Files != nil {
			return p, goTo(func(e *env) *archive { return newProjectArchive(e, id) })
		}
	case "r":
		return p, p.run()
	case "p":
		if p.canRun() {
			return p, goTo(func(e *env) *runs { return newRuns(e, id) })
		}
	case "x":
		if p.boxUp && p.canRun() {
			e, id := p.env, p.id
			return p, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if err := e.deps.Boxes.Stop(ctx, id, e.account.ID); err != nil {
					return boxState{up: true, err: errors.New("containern gick inte att stoppa")}
				}
				return boxState{note: "Containern är stoppad och borttagen."}
			}
		}
	case "g":
		if p.env.deps.Core.GitHubEnabled(p.env.account.ID) == nil && p.env.deps.GitHub != nil {
			return p, goTo(func(e *env) *gitHub { return newGitHub(e, id) })
		}
	case "t":
		if p.owner() {
			p.mode = projectConfirmDelete
			p.input = newInput("Skriv projektets namn för att ta bort det: ", 32)
		}
	}
	return p, nil
}

func (p *project) updateMembers(key tea.KeyPressMsg) tea.Cmd {
	p.message = ""
	c, me := p.env.deps.Core, p.env.account.ID
	switch strings.ToLower(key.String()) {
	case "esc":
		p.mode = projectOverview
	case "up":
		p.selected = max(p.selected-1, 0)
	case "down":
		p.selected = min(p.selected+1, max(len(p.members)-1, 0))
	case "a":
		if p.owner() {
			p.mode = projectAddName
			p.input = newInput("Kontots namn: ", 16)
		}
	case "l":
		if !p.owner() {
			for i, m := range p.members {
				if m.AccountID == me {
					p.selected, p.mode = i, projectConfirmRemove
				}
			}
		}
	case "t":
		if p.owner() && len(p.members) > 0 && p.members[p.selected].AccountID != me {
			p.mode = projectConfirmRemove
		}
	case "enter":
		if !p.owner() || len(p.members) == 0 {
			return nil
		}
		m := p.members[p.selected]
		role := core.ProjectWrite
		if m.Role == core.ProjectWrite {
			role = core.ProjectRead
		}
		if err := c.SetProjectRole(me, p.id, m.AccountID, role); err != nil {
			return p.fail(err)
		}
		p.message, p.good = m.Name+" får nu "+role.Label()+".", true
		return p.reload()
	}
	return nil
}

func (p *project) updateAdd(key tea.KeyPressMsg, msg tea.Msg) tea.Cmd {
	if key.String() == "esc" {
		p.mode, p.message = projectMembers, ""
		return nil
	}
	if p.mode == projectAddName {
		if key.String() == "enter" {
			if p.addName = strings.TrimSpace(p.input.Value()); p.addName != "" {
				p.mode = projectAddRole
			}
			return nil
		}
		var cmd tea.Cmd
		p.input, cmd = p.input.Update(msg)
		return cmd
	}
	var role core.ProjectRole
	switch strings.ToLower(key.String()) {
	case "l":
		role = core.ProjectRead
	case "s":
		role = core.ProjectWrite
	default:
		return nil
	}
	p.mode = projectMembers
	if err := p.env.deps.Core.AddProjectMember(p.env.account.ID, p.id, p.addName, role); err != nil {
		if err == core.ErrNotFound {
			p.message, p.good = "Hittar inget konto med det namnet som kan vara med i projekt.", false
			return nil
		}
		return p.fail(err)
	}
	cmd := p.reload()
	name := p.addName
	for _, m := range p.members {
		if strings.EqualFold(m.Name, name) {
			name = m.Name // så som kontot själv skriver det
		}
	}
	p.message, p.good = name+" är nu med och får "+role.Label()+".", true
	return cmd
}

func (p *project) updateRemove(key tea.KeyPressMsg) tea.Cmd {
	p.mode = projectMembers
	if strings.ToLower(key.String()) != "j" || len(p.members) == 0 {
		return nil
	}
	m, me := p.members[p.selected], p.env.account.ID
	if err := p.env.deps.Core.RemoveProjectMember(me, p.id, m.AccountID); err != nil {
		return p.fail(err)
	}
	if m.AccountID == me {
		return goTo(newProjects)
	}
	p.message, p.good = m.Name+" är inte längre med i projektet.", true
	return p.reload()
}

func (p *project) updateDelete(key tea.KeyPressMsg, msg tea.Msg) (screen, tea.Cmd) {
	switch key.String() {
	case "esc":
		p.mode, p.message = projectOverview, ""
		return p, nil
	case "enter":
		if strings.TrimSpace(p.input.Value()) != p.p.Name {
			p.mode = projectOverview
			p.message, p.good = "Namnet stämde inte. Projektet är kvar.", false
			return p, nil
		}
		if err := p.env.deps.Core.DeleteProject(p.env.account.ID, p.id); err != nil {
			p.mode = projectOverview
			return p, p.fail(err)
		}
		return p, goTo(newProjects)
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return p, cmd
}

func (p *project) status() string {
	switch {
	case p.message == "":
		return ""
	case p.good:
		return "\n" + styleGood.Render(wrap(p.message, p.env.width))
	}
	return "\n" + styleError.Render(wrap(p.message, p.env.width))
}

// cloneURL är adressen man klonar projektet från.
func (p *project) cloneURL() string {
	host := p.env.deps.Host
	if host == "" {
		host = "kodbox"
	}
	return "ssh://" + host + "/" + p.p.Name
}

func (p *project) view() string {
	e := p.env
	if p.gone {
		return styleError.Render(wrap("Projektet finns inte, eller så är du inte längre med i det.", e.width)) +
			"\n\n" + styleDim.Render("Tryck en tangent.")
	}
	switch p.mode {
	case projectMembers, projectAddName, projectAddRole, projectConfirmRemove:
		return p.viewMembers()
	case projectConfirmDelete:
		p.input.SetWidth(max(e.width-4, 5))
		p.input.Prompt = "> "
		return styleError.Render(wrap("Ta bort "+p.p.Name+"? Koden, historiken och kanalen försvinner för alla medlemmar. Det går inte att ångra.", e.width)) +
			"\n\n" + wrap("Skriv projektets namn för att bekräfta:", e.width) + "\n" + p.input.View()
	}

	var b strings.Builder
	if p.p.Description != "" {
		b.WriteString(wrap(p.p.Description, e.width) + "\n")
	}
	members := "medlemmar"
	if len(p.members) == 1 {
		members = "medlem"
	}
	b.WriteString(styleDim.Render(fmt.Sprintf("Du får %s · %d %s · %s", roleDoes(p.p.Role), len(p.members), members, sysinfo.Size(uint64(p.size)))) + "\n\n")

	if len(p.branches) == 0 {
		b.WriteString(wrap("Arkivet är tomt. Skicka dit kod från din dator:", e.width) + "\n")
		b.WriteString(styleKey.Render(wrap("git remote add kodbox "+p.cloneURL(), e.width)) + "\n")
		b.WriteString(styleKey.Render("git push kodbox main") + "\n\n")
	} else {
		b.WriteString(styleDim.Render("Hämta: ") + styleKey.Render(wrap("git clone "+p.cloneURL(), max(e.width-7, 10))) + "\n\n")
	}

	item := func(key, label string) string {
		return styleDim.Render("[") + styleKey.Render(key) + styleDim.Render("] ") + label
	}
	items := []string{item("F", "Filer"), item("H", "Historik"), item("K", "Kanalen #"+p.p.Name), item("M", "Medlemmar")}
	if e.deps.GitHub != nil && e.deps.Core.GitHubEnabled(e.account.ID) == nil {
		label := "GitHub"
		if p.p.GitHubRepo != "" {
			label += styleDim.Render("  " + sanitize.Line(p.p.GitHubRepo))
		}
		items = append(items, item("G", label))
	}
	if e.deps.Files != nil {
		items = append(items, item("A", "Filarkiv"))
	}
	if p.canRun() {
		items = append(items, item("R", "Kör koden i en container"))
		label := "Provkör"
		if p.p.RunCommand != "" {
			label += styleDim.Render("  " + ansi.Truncate(p.p.RunCommand, max(e.width-16, 8), "…"))
		}
		items = append(items, item("P", label))
		if p.boxUp {
			items = append(items, item("X", "Stoppa containern"))
		}
	}
	if p.owner() {
		items = append(items, item("T", "Ta bort projektet"))
	}
	menu := strings.Join(items, "\n") + "\n"

	// Det senaste som hänt får den plats som blir över.
	used := strings.Count(b.String(), "\n") + len(items) + strings.Count(p.status(), "\n") + 2
	room := e.bodyHeight() - used
	if len(p.events) > 0 && room >= 2 {
		b.WriteString(styleTitle.Render("Senast") + "\n")
		for i, ev := range p.events {
			if i >= room-1 {
				break
			}
			b.WriteString("  " + eventLine(ev) + "\n")
		}
		b.WriteString("\n")
	}
	return b.String() + menu + p.status()
}

func roleDoes(r core.ProjectRole) string {
	switch r {
	case core.ProjectOwner:
		return "allt (ägare)"
	case core.ProjectWrite:
		return "läsa och skicka kod"
	}
	return "läsa"
}

// eventLine beskriver en händelse på en rad.
func eventLine(ev core.ProjectEvent) string {
	commits := fmt.Sprintf("%d commits", ev.Commits)
	if ev.Commits == 1 {
		commits = "1 commit"
	}
	text := fmt.Sprintf("%s skickade %s till %s", styleBold.Render(ev.Author), commits, ev.Ref)
	switch ev.Kind {
	case "github.fetch":
		text = fmt.Sprintf("%s hämtade %s från GitHub till %s", styleBold.Render(ev.Author), commits, ev.Ref)
	case "github.push":
		text = fmt.Sprintf("%s skickade %s till GitHub", styleBold.Render(ev.Author), ev.Ref)
	}
	if ev.Kind == "edit" {
		text = fmt.Sprintf("%s sparade i %s", styleBold.Render(ev.Author), ev.Ref)
	}
	if ev.Summary != "" {
		text += styleDim.Render(": ") + ev.Summary
	}
	return styleDim.Render(clock(ev.At)) + " " + text
}

func (p *project) viewMembers() string {
	e := p.env
	var b strings.Builder
	start, end := window(len(p.members), p.selected, max(e.bodyHeight()-5, 1))
	for i := start; i < end; i++ {
		m := p.members[i]
		marker, name := "  ", fmt.Sprintf("%-16s", m.Name)
		if i == p.selected && p.owner() {
			marker, name = styleKey.Render("› "), styleBold.Render(name)
		}
		you := ""
		if m.AccountID == e.account.ID {
			you = styleDim.Render("  (du)")
		}
		b.WriteString(marker + name + " " + styleDim.Render(m.Role.Label()) + you + "\n")
	}
	switch p.mode {
	case projectAddName:
		p.input.SetWidth(max(e.width-len([]rune(p.input.Prompt))-2, 5))
		b.WriteString("\n" + p.input.View() + "\n")
	case projectAddRole:
		b.WriteString("\n" + styleKey.Render(wrap("Vad ska "+p.addName+" få göra? [L] läsa  [S] läsa och skicka kod", e.width)) + "\n")
	case projectConfirmRemove:
		m := p.members[p.selected]
		question := "Ta bort " + m.Name + " ur projektet? [J/N]"
		if m.AccountID == e.account.ID {
			question = "Lämna projektet? Du kommer inte åt det igen utan att ägaren lägger till dig. [J/N]"
		}
		b.WriteString("\n" + styleKey.Render(wrap(question, e.width)) + "\n")
	}
	return b.String() + p.status()
}

// boxState är läget för användarens container i projektet.
type boxState struct {
	up   bool
	note string
	err  error
}

// canRun säger om valet att köra kod ska visas. Den riktiga kontrollen
// görs i run.
func (p *project) canRun() bool {
	e := p.env
	if e.deps.Boxes == nil {
		return false
	}
	_, _, err := e.deps.Core.RunAccess(e.account.ID, p.id)
	return err == nil
}

// checkBox tar reda på om containern finns, utan att hålla upp skärmen.
func (p *project) checkBox() tea.Cmd {
	if !p.canRun() {
		return nil
	}
	e, id := p.env, p.id
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return boxState{up: e.deps.Boxes.Running(ctx, id, e.account.ID)}
	}
}

// run öppnar en terminal i användarens container för projektet.
// Behörigheten kontrolleras här, varje gång.
func (p *project) run() tea.Cmd {
	e, id := p.env, p.id
	if e.deps.Boxes == nil {
		return nil
	}
	account, _, err := e.deps.Core.RunAccess(e.account.ID, id)
	if err != nil {
		var cmd tea.Cmd
		p.message, cmd = fail(err)
		p.message, p.good = capitalizeFirst(p.message)+".", false
		return cmd
	}
	if e.conn.Door == nil {
		p.message, p.good = "Det går inte att öppna en terminal härifrån.", false
		return nil
	}
	boxes, limit := e.deps.Boxes, e.deps.MaxProjectBytes
	source := func(w io.Writer) error {
		rev := "" // ett tomt arkiv ger en tom container
		if branches, _ := e.deps.Repos.Branches(id); len(branches) > 0 {
			rev = branches[0] // huvudgrenen står först
		}
		return e.deps.Repos.Tar(id, rev, w, limit)
	}
	who := door.Caller{AccountID: account.ID, Name: account.Name, Sysop: account.IsSysop()}
	return e.conn.Door(boxes.Program(id, source), who, door.Window{Width: e.width, Height: e.height}, func(err error) tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		state := boxState{up: boxes.Running(ctx, id, account.ID), err: err}
		if state.up && err == nil {
			state.note = fmt.Sprintf("Containern finns kvar i högst %d timmar. R går in igen, X stoppar den.", int(boxes.Lifetime().Hours()))
		}
		return state
	})
}
