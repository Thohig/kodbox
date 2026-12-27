package ui

import (
	"context"
	"errors"
	"io"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	runbox "kodbox/internal/box"
	"kodbox/internal/core"
	"kodbox/internal/edit"
	"kodbox/internal/sanitize"
)

// Provköra utkastet: projektets kommando körs i en engångscontainer med
// det som står i editorn, utan att något sparas. Resultatet visas under
// koden, bara för den som körde.

type draftRun struct {
	command string
	unsaved int // antal filer med osparade ändringar som kom med
	cancel  context.CancelFunc

	done   bool
	result core.Run // hur det gick
	failed string   // körningen gick inte att starta
	lines  []string // utskriften
	places []edit.Location
	next   int // platsen Ctrl+N går till
}

// draftDone kommer när körningen är klar.
type draftDone struct {
	run *draftRun
	res runbox.Result
	err error
}

// stop avbryter körningen, om det finns någon.
func (r *draftRun) stop() {
	if r != nil {
		r.cancel()
	}
}

func (ed *editor) startRun() tea.Cmd {
	e := ed.env
	if ed.run != nil && !ed.run.done {
		ed.message, ed.good = "Det körs redan. Esc avbryter.", false
		return nil
	}
	if e.deps.Boxes == nil {
		ed.message, ed.good = capitalizeFirst(core.ErrRunOff.Error())+".", false
		return nil
	}
	p, err := e.deps.Core.DraftRun(e.account.ID, ed.p.ID)
	if err != nil {
		text, cmd := fail(err)
		ed.message, ed.good = capitalizeFirst(text)+".", false
		return cmd
	}
	branch, repos := ed.room.Key.Branch, e.deps.Repos
	rev := branch
	if refs, err := repos.Refs(p.ID); err == nil && refs[branch] != "" {
		rev = refs[branch] // en push under tiden ändrar inget
	}
	unsaved := e.deps.Docs.Unsaved(p.ID, branch)
	ctx, cancel := context.WithCancel(context.Background())
	run := &draftRun{command: p.RunCommand, unsaved: len(unsaved), cancel: cancel}
	ed.run = run
	boxes, me, limit := e.deps.Boxes, e.account.ID, e.deps.MaxProjectBytes
	return func() tea.Msg {
		defer cancel()
		res, err := boxes.Draft(ctx, p.ID, me, run.command, func(w io.Writer) error {
			return repos.TarWith(p.ID, rev, unsaved, w, limit)
		})
		return draftDone{run, res, err}
	}
}

// finishRun tar emot resultatet.
func (ed *editor) finishRun(msg draftDone) {
	run := msg.run
	if run != ed.run {
		return // stängd eller ersatt
	}
	run.done = true
	if msg.err != nil {
		run.failed = "Körningen gick inte att starta."
		for _, known := range []error{runbox.ErrBusy, runbox.ErrFull} {
			if errors.Is(msg.err, known) {
				run.failed = capitalizeFirst(known.Error()) + "."
			}
		}
	}
	run.result = core.Run{Done: true, ExitCode: msg.res.ExitCode, TimedOut: msg.res.TimedOut, Duration: msg.res.Duration}
	output := strings.TrimRight(sanitize.Code(msg.res.Output), "\n")
	if output != "" {
		run.lines = strings.Split(output, "\n")
	}
	files, _ := ed.texts()
	paths := []string{ed.room.Key.Path}
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	run.places = edit.Locations(output, ed.room.Key.Path, paths)
}

// closeRun stänger rutan med resultatet, och avbryter det som körs.
func (ed *editor) closeRun() {
	ed.run.stop()
	ed.run = nil
}

// nextPlace går till nästa plats som nämns i utskriften.
func (ed *editor) nextPlace() (tea.Cmd, bool) {
	run := ed.run
	if run == nil || !run.done || len(run.places) == 0 {
		return nil, false
	}
	at := run.places[run.next%len(run.places)]
	run.next = (run.next + 1) % len(run.places)
	return ed.visit(place{path: at.Path, pos: at.Pos}), true
}

// panelRows är höjden på rutan under koden, rubriken inräknad.
func (ed *editor) panelRows() int {
	body := ed.env.bodyHeight()
	if ed.run == nil || body < 10 {
		return 0
	}
	return min(max(body/3, 4), 10)
}

func (ed *editor) runHeader() string {
	run, state := ed.run, ""
	switch {
	case !run.done:
		state = styleKey.Render("kör ...")
	case run.failed != "":
		state = styleError.Render(run.failed)
	default:
		state = runMark(run.result)
	}
	note := ""
	if run.unsaved == 1 {
		note = " · 1 osparad fil"
	} else if run.unsaved > 1 {
		note = " · " + itoa(run.unsaved) + " osparade filer"
	}
	width := ed.env.width
	command := ansi.Truncate(run.command, max(width-ansi.StringWidth(state)-ansi.StringWidth(note)-4, 8), "…")
	head := styleTitle.Render("▶ ") + styleBold.Render(command) + "  " + state + styleDim.Render(note)
	return ansi.Truncate(head, width, "…")
}

// panel ritar rutan: rubriken och de viktigaste raderna. Finns det
// platser i utskriften börjar den vid den man senast gick till, annars
// visas slutet.
func (ed *editor) panel() string {
	rows := ed.panelRows()
	if rows == 0 {
		return ""
	}
	run := ed.run
	out := []string{ed.runHeader()}
	from := max(len(run.lines)-(rows-1), 0)
	marked := -1
	if len(run.places) > 0 {
		current := 0
		if run.next > 0 {
			current = run.next - 1
			marked = run.places[current].Row
		}
		from = min(run.places[current].Row, from)
	}
	for i := from; i < len(run.lines) && len(out) < rows; i++ {
		line := ansi.Truncate(run.lines[i], ed.env.width, "…")
		if i == marked {
			line = styleKey.Render(line)
		}
		out = append(out, line)
	}
	if run.done && run.failed == "" && len(run.lines) == 0 {
		out = append(out, styleDim.Render("Kommandot skrev ingenting."))
	}
	for len(out) < rows {
		out = append(out, "")
	}
	return strings.Join(out, "\n") + "\n"
}

func (ed *editor) showOutput() {
	if ed.run == nil || !ed.run.done {
		ed.message, ed.good = "Det finns ingen utskrift än. Ctrl+P provkör.", false
		return
	}
	ed.mode, ed.pager = editorOutput, pager{lines: ed.run.lines}
}
