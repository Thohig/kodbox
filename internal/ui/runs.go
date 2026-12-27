package ui

import (
	"context"
	"io"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	runbox "kodbox/internal/box"
	"kodbox/internal/core"
	"kodbox/internal/hub"
)

type runsMode int

const (
	runsList runsMode = iota
	runsOutput
	runsCommand
)

// runs är projektets kör-knapp: den kör projektets kommando en gång i
// en engångscontainer och visar de senaste körningarna. Resultatet
// läggs också som en rad i projektets kanal. Behörigheten kontrolleras
// i core, varje gång.
type runs struct {
	env      *env
	id       int64
	p        core.Project
	list     []core.Run
	selected int
	mode     runsMode
	pager    pager
	input    textinput.Model
	message  string
	good     bool
	gone     bool
}

func newRuns(e *env, id int64) *runs {
	r := &runs{env: e, id: id}
	r.reload()
	return r
}

func (r *runs) position() Position { return Position{Screen: "runs", Project: r.id} }

func (r *runs) reload() tea.Cmd {
	c, me := r.env.deps.Core, r.env.account.ID
	var err error
	if _, r.p, err = c.RunAccess(me, r.id); err != nil {
		r.gone = true
		return r.fail(err)
	}
	if r.list, err = c.Runs(me, r.id, 30); err != nil {
		return r.fail(err)
	}
	r.selected = min(r.selected, max(len(r.list)-1, 0))
	return nil
}

func (r *runs) fail(err error) tea.Cmd {
	text, cmd := fail(err)
	r.message, r.good = capitalizeFirst(text)+".", false
	return cmd
}

func (r *runs) owner() bool { return r.p.Role == core.ProjectOwner }

func (r *runs) title() string {
	if r.mode == runsOutput {
		return r.p.Name + " · Körning"
	}
	return r.p.Name + " · Provkör"
}

func (r *runs) hints() string {
	switch r.mode {
	case runsOutput:
		return hintLine(hint("↑↓", "bläddra"), hint("Esc", "tillbaka"))
	case runsCommand:
		return hintLine(hint("Enter", "spara"), hint("Esc", "avbryt"))
	}
	hints := []string{}
	if r.p.Role.CanWrite() {
		hints = append(hints, hint("K", "kör"))
	}
	hints = append(hints, hint("Enter", "utskrift"))
	if r.owner() {
		hints = append(hints, hint("C", "kommando"))
	}
	return hintLine(append(hints, hint("Esc", "tillbaka"))...)
}

func (r *runs) update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg.(type) {
	case hub.Posted, hub.ChannelsChanged, hub.AccountChanged:
		// En körning som blir klar lägger en rad i projektets kanal.
		if r.mode != runsCommand {
			if _, done := msg.(hub.Posted); done {
				r.message = "" // "Kör ..." har gjort sitt
			}
			cmd := r.reload()
			if r.mode == runsOutput {
				r.show()
			}
			return r, cmd
		}
		return r, nil
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return r, nil
	}
	id := r.id
	back := goTo(func(e *env) *project { return newProject(e, id) })
	if r.gone {
		return r, back
	}
	switch r.mode {
	case runsOutput:
		if key.String() == "esc" || key.String() == "q" {
			r.mode = runsList
		} else {
			r.pager.update(key, r.outputRows())
		}
		return r, nil
	case runsCommand:
		switch key.String() {
		case "esc":
			r.mode = runsList
			return r, nil
		case "enter":
			r.mode = runsList
			if err := r.env.deps.Core.SetRunCommand(r.env.account.ID, r.id, r.input.Value()); err != nil {
				return r, r.fail(err)
			}
			cmd := r.reload()
			r.message, r.good = "Kommandot är sparat.", true
			if r.p.RunCommand == "" {
				r.message = "Kommandot är borttaget."
			}
			return r, cmd
		}
		var cmd tea.Cmd
		r.input, cmd = r.input.Update(msg)
		return r, cmd
	}
	r.message = ""
	switch strings.ToLower(key.String()) {
	case "esc":
		return r, back
	case "up":
		r.selected = max(r.selected-1, 0)
	case "down":
		r.selected = min(r.selected+1, max(len(r.list)-1, 0))
	case "enter":
		if len(r.list) > 0 {
			r.mode, r.pager = runsOutput, pager{}
			r.show()
		}
	case "c":
		if r.owner() {
			r.mode = runsCommand
			r.input = newInput("> ", 200)
			r.input.SetValue(r.p.RunCommand)
			r.input.CursorEnd()
		}
	case "k":
		return r, r.start()
	}
	return r, nil
}

// start kör projektets kommando på huvudgrenens senaste commit.
// Körningen fortsätter även om användaren går härifrån eller lägger på.
func (r *runs) start() tea.Cmd {
	e, id := r.env, r.id
	c, me, boxes, repos := e.deps.Core, e.account.ID, e.deps.Boxes, e.deps.Repos
	if boxes == nil || repos == nil {
		return nil
	}
	if err := c.CanStartRun(me, id); err != nil {
		return r.fail(err)
	}
	var ref, commit string
	if branches, _ := repos.Branches(id); len(branches) > 0 {
		refs, _ := repos.Refs(id)
		ref, commit = branches[0], refs[branches[0]] // huvudgrenen står först
	}
	run, err := c.StartRun(me, id, ref, commit, runbox.OnceTimeout+30*time.Second)
	if err != nil {
		return r.fail(err)
	}
	limit := e.deps.MaxProjectBytes
	go func() {
		source := func(w io.Writer) error { return repos.Tar(id, run.Commit, w, limit) }
		res, err := boxes.Once(context.Background(), id, run.Command, source)
		if err != nil {
			res.ExitCode, res.Output = -1, "Körningen gick inte att starta: "+err.Error()
		}
		c.FinishRun(me, run.ID, res.ExitCode, res.TimedOut, res.Duration, res.Output)
	}()
	cmd := r.reload()
	r.selected = 0
	r.message, r.good = "Kör "+run.Command+" ... Resultatet kommer här och i kanalen #"+r.p.Name+".", true
	return cmd
}

func (r *runs) outputRows() int { return max(r.env.bodyHeight()-3, 1) }

// show fyller bläddraren med den valda körningens utskrift.
func (r *runs) show() {
	if len(r.list) == 0 {
		r.mode = runsList
		return
	}
	run := r.list[r.selected]
	text := strings.TrimRight(run.Output, "\n")
	switch {
	case !run.Done:
		text = "Körningen är inte klar än."
	case text == "":
		text = "Kommandot skrev ingenting."
	}
	r.pager.lines = strings.Split(strings.ReplaceAll(text, "\t", "    "), "\n")
}

func runMark(run core.Run) string {
	switch {
	case !run.Done:
		return styleDim.Render(run.Result())
	case run.OK():
		return styleGood.Render(run.Result())
	}
	return styleError.Render(run.Result())
}

func (r *runs) view() string {
	e := r.env
	if r.gone {
		return styleError.Render(wrap(r.message, e.width)) + "\n\n" + styleDim.Render("Tryck en tangent.")
	}
	if r.mode == runsOutput {
		run := r.list[r.selected]
		head := ansi.Truncate(styleBold.Render(run.Author)+" körde "+styleKey.Render(run.Command), e.width, "…") + "\n" +
			ansi.Truncate(styleDim.Render(clock(run.StartedAt)+" · "+run.Ref+"@"+run.Short()+" · ")+runMark(run), e.width, "…") + "\n\n"
		return head + clip(r.pager.view(e.width, r.outputRows()), e.width, r.outputRows())
	}

	var b strings.Builder
	switch {
	case r.mode == runsCommand:
		b.WriteString(wrap("Kommandot körs med sh i /work, där projektets kod ligger. Lämna tomt för att stänga av knappen.", e.width) + "\n")
		r.input.SetWidth(max(e.width-4, 5))
		b.WriteString(r.input.View() + "\n")
	case r.p.RunCommand == "" && r.owner():
		b.WriteString(wrap("Projektet har inget kör-kommando än. Tryck C och skriv till exempel go test ./...", e.width) + "\n")
	case r.p.RunCommand == "":
		b.WriteString(wrap("Projektet har inget kör-kommando än. Ägaren sätter det.", e.width) + "\n")
	default:
		b.WriteString(styleDim.Render("Kommando: ") + styleKey.Render(ansi.Truncate(r.p.RunCommand, max(e.width-10, 10), "…")) + "\n")
	}
	if r.mode != runsCommand {
		b.WriteString(styleDim.Render(wrap("Körs i en ny container utan nät, i högst en minut. Alla i projektet ser resultatet i kanalen.", e.width)) + "\n")
	}
	b.WriteString("\n")

	status := ""
	if r.message != "" {
		style := styleError
		if r.good {
			style = styleGood
		}
		status = "\n" + style.Render(wrap(r.message, e.width))
	}
	if len(r.list) == 0 {
		return b.String() + styleDim.Render("Inga körningar än.") + status
	}
	rows := max(e.bodyHeight()-strings.Count(b.String(), "\n")-strings.Count(status, "\n")-1, 1)
	start, end := window(len(r.list), r.selected, rows)
	for i := start; i < end; i++ {
		run := r.list[i]
		marker, name := "  ", run.Author
		if i == r.selected {
			marker, name = styleKey.Render("› "), styleBold.Render(name)
		}
		line := marker + styleDim.Render(clock(run.StartedAt)) + " " + runMark(run) + "  " + name
		if !e.narrow() {
			line += styleDim.Render("  " + run.Ref + "@" + run.Short())
		}
		b.WriteString(ansi.Truncate(line, e.width, "…") + "\n")
	}
	return b.String() + status
}
