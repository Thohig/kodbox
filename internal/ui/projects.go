package ui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"kodbox/internal/core"
	"kodbox/internal/hub"
)

func itoa(n int) string { return strconv.Itoa(n) }

type projectsMode int

const (
	projectsList projectsMode = iota
	projectsName
	projectsDescription
)

// projects listar projekten man är med i och låter en skapa nya.
type projects struct {
	env      *env
	mode     projectsMode
	list     []core.Project
	unseen   map[int64]int // nya händelser per projekt
	selected int
	input    textinput.Model
	name     string
	message  string
}

func newProjects(e *env) *projects {
	p := &projects{env: e}
	p.reload()
	return p
}

func (p *projects) reload() tea.Cmd {
	c, id := p.env.deps.Core, p.env.account.ID
	list, err := c.Projects(id)
	if err != nil {
		var cmd tea.Cmd
		p.message, cmd = fail(err)
		return cmd
	}
	p.list, p.unseen = list, map[int64]int{}
	p.selected = min(p.selected, max(len(list)-1, 0))
	news, _ := c.ProjectsSinceLast(id, 0)
	for _, n := range news {
		p.unseen[n.Project.ID] = n.Unseen
	}
	return nil
}

func (p *projects) title() string {
	if p.mode != projectsList {
		return "Nytt projekt"
	}
	return "Projekt"
}

func (p *projects) hints() string {
	if p.mode != projectsList {
		return hintLine(hint("Enter", "fortsätt"), hint("Esc", "avbryt"))
	}
	return hintLine(hint("↑↓", "välj"), hint("Enter", "öppna"), hint("N", "nytt"), hint("Esc", "meny"))
}

func (p *projects) position() Position { return Position{Screen: "projects"} }

func (p *projects) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg.(type) {
	case hub.ChannelsChanged, hub.AccountChanged, hub.ProjectActivity:
		return p, p.reload()
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return p, nil
	}
	if p.mode != projectsList {
		return p, p.updateNew(key, msg)
	}
	p.message = ""
	switch strings.ToLower(key.String()) {
	case "esc":
		return p, goTo(newMenu)
	case "up":
		p.selected = max(p.selected-1, 0)
	case "down":
		p.selected = min(p.selected+1, max(len(p.list)-1, 0))
	case "n":
		p.mode = projectsName
		p.input = newInput("Projektets namn: ", 32)
	case "enter":
		if len(p.list) > 0 {
			id := p.list[p.selected].ID
			return p, goTo(func(e *env) *project { return newProject(e, id) })
		}
	}
	return p, nil
}

func (p *projects) updateNew(key tea.KeyPressMsg, msg tea.Msg) tea.Cmd {
	switch key.String() {
	case "esc":
		p.mode, p.message = projectsList, ""
		return nil
	case "enter":
		value := strings.TrimSpace(p.input.Value())
		if p.mode == projectsName {
			name, err := core.CleanProjectName(value)
			if err != nil {
				p.input.Reset()
				p.message = err.Error()
				return nil
			}
			p.name, p.mode, p.message = name, projectsDescription, ""
			p.input = newInput("Beskrivning (får vara tom): ", 60)
			return nil
		}
		created, err := p.env.deps.Core.CreateProject(p.env.account.ID, p.name, value)
		if err != nil {
			p.mode = projectsName
			p.input = newInput("Projektets namn: ", 32)
			var cmd tea.Cmd
			p.message, cmd = fail(err)
			return cmd
		}
		return goTo(func(e *env) *project { return newProject(e, created.ID) })
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return cmd
}

func (p *projects) view() string {
	e := p.env
	status := ""
	if p.message != "" {
		status = "\n" + styleError.Render(wrap(p.message, e.width))
	}
	if p.mode != projectsList {
		p.input.SetWidth(max(e.width-len([]rune(p.input.Prompt))-2, 5))
		help := "Namnet används i adressen för git clone: a–z, siffror, - och _."
		if p.mode == projectsDescription {
			help = "Projektet " + p.name + " får ett tomt Git-arkiv och en egen kanal."
		}
		return p.input.View() + "\n" + status + "\n" + styleDim.Render(wrap(help, e.width))
	}
	if len(p.list) == 0 {
		return styleDim.Render(wrap("Du är inte med i något projekt än. Tryck N för att skapa ett, eller be någon lägga till dig i sitt.", e.width)) + "\n" + status
	}
	var b strings.Builder
	start, end := window(len(p.list), p.selected, max(e.bodyHeight()-3, 1))
	for i := start; i < end; i++ {
		item := p.list[i]
		marker, name := "  ", item.Name
		if i == p.selected {
			marker, name = styleKey.Render("› "), styleBold.Render(name)
		}
		line := marker + name + styleDim.Render("  "+item.Role.Label())
		if n := p.unseen[item.ID]; n > 0 {
			line += "  " + styleGood.Render(fmt.Sprintf("%d nytt", n))
		}
		if item.Description != "" && !e.narrow() {
			line += styleDim.Render("  " + item.Description)
		}
		b.WriteString(line + "\n")
	}
	return b.String() + status
}
