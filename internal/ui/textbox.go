package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"kodbox/internal/edit"
	"kodbox/internal/sanitize"
)

// textbox är en skrivruta för flera rader, till exempel ett brev. Den
// bygger på samma dokument som den gemensamma editorn, med en enda
// deltagare.
type textbox struct {
	doc  *edit.Doc
	top  int
	wrap int // bryt raden vid mellanslag efter så här många tecken, 0 = aldrig
}

func newTextbox(text string) *textbox {
	t := &textbox{doc: edit.NewDoc(text), wrap: 72}
	t.doc.Join(1, 0, "", func() {})
	return t
}

func (t *textbox) text() string { return t.doc.Text() }

func (t *textbox) cursor() edit.Pos {
	if v := t.doc.View(1, 0, 0); len(v.Cursors) > 0 {
		return v.Cursors[0].Pos
	}
	return edit.Pos{}
}

func (t *textbox) insert(text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	t.doc.Insert(1, sanitize.Code(text))
}

// update tar hand om en tangent. Svaret säger om den hörde hit.
func (t *textbox) update(msg tea.KeyPressMsg, rows int) bool {
	switch msg.String() {
	case "enter":
		t.insert("\n")
	case "tab":
		t.insert("    ")
	case "backspace":
		t.doc.Backspace(1)
	case "delete":
		t.doc.Delete(1)
	case "ctrl+k":
		t.doc.DeleteLine(1)
	case "left":
		t.doc.MoveCursor(1, edit.Left, 0)
	case "right":
		t.doc.MoveCursor(1, edit.Right, 0)
	case "up":
		t.doc.MoveCursor(1, edit.Up, 1)
	case "down":
		t.doc.MoveCursor(1, edit.Down, 1)
	case "pgup":
		t.doc.MoveCursor(1, edit.Up, max(rows-1, 1))
	case "pgdown":
		t.doc.MoveCursor(1, edit.Down, max(rows-1, 1))
	case "home", "ctrl+a":
		t.doc.MoveCursor(1, edit.Home, 0)
	case "end", "ctrl+e":
		t.doc.MoveCursor(1, edit.End, 0)
	default:
		text := msg.Key().Text
		if text == "" || msg.Key().Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
			return false
		}
		// Löpande text bryts av sig själv vid ett mellanslag.
		if text == " " && t.wrap > 0 && t.cursor().Col >= t.wrap {
			text = "\n"
		}
		t.insert(text)
	}
	return true
}

func (t *textbox) view(width, rows int) string {
	at := t.cursor()
	if at.Line < t.top {
		t.top = at.Line
	}
	if at.Line >= t.top+rows {
		t.top = at.Line - rows + 1
	}
	v := t.doc.View(1, t.top, rows)
	left := max(at.Col-width+1, 0)
	out := make([]string, 0, rows)
	for i, line := range v.Lines {
		if v.From+i == at.Line {
			line = overlay(line, []cursorCell{{col: ansi.StringWidth(string([]rune(line)[:min(at.Col, len([]rune(line)))])), style: ownCursor}})
		}
		out = append(out, ansi.Cut(line, left, left+width))
	}
	for len(out) < rows {
		out = append(out, styleDim.Render("~"))
	}
	return strings.Join(out, "\n")
}
