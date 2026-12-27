package ui

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"

	runbox "kodbox/internal/box"
	"kodbox/internal/edit"
)

// Den snabba kontrollen av Python ser bara det vanligaste. När den inte
// hittar något frågar Ctrl+N riktiga Python, i en engångscontainer. Det
// kräver samma funktion som att köra kod, fast koden bara tolkas.

type pythonDone struct {
	owner   *editor
	version int64
	found   *runbox.PythonError
	err     error
}

func (ed *editor) askPython() tea.Cmd {
	e := ed.env
	if ed.python != nil {
		ed.message, ed.good = "Python kontrollerar redan filen ...", true
		return nil
	}
	if _, _, err := e.deps.Core.RunAccess(e.account.ID, ed.p.ID); err != nil || e.deps.Boxes == nil {
		ed.message, ed.good = "Den snabba kontrollen hittar inga syntaxfel.", true
		return nil
	}
	text, version := ed.room.Content()
	ctx, cancel := context.WithCancel(context.Background())
	ed.python = cancel
	ed.message, ed.good = "Python kontrollerar filen ...", true
	boxes, project, me := e.deps.Boxes, ed.p.ID, e.account.ID
	return func() tea.Msg {
		defer cancel()
		found, err := boxes.CheckPython(ctx, project, me, text)
		return pythonDone{ed, version, found, err}
	}
}

func (ed *editor) finishPython(msg pythonDone) {
	if msg.owner != ed || ed.closed {
		return
	}
	ed.python = nil
	switch {
	case errors.Is(msg.err, runbox.ErrBusy), errors.Is(msg.err, runbox.ErrFull), errors.Is(msg.err, runbox.ErrNoPython):
		ed.message, ed.good = capitalizeFirst(msg.err.Error())+".", false
		return
	case msg.err != nil:
		ed.message, ed.good = "Det gick inte att fråga Python.", false
		return
	case msg.version != ed.room.Version():
		ed.message, ed.good = "Texten har ändrats. Ctrl+N kontrollerar igen.", true
		return
	}
	ed.check = checker{version: msg.version, done: true, asked: true}
	ed.message, ed.good = "Python hittar inga syntaxfel.", true
	if msg.found != nil {
		at := edit.Pos{Line: msg.found.Line - 1, Col: msg.found.Col - 1}
		ed.check.found = []edit.Problem{{Pos: at, Text: msg.found.Text}}
		ed.message = "" // felet står längst ner
		if ed.mode == editorTyping {
			ed.jump(at)
		}
	}
}
