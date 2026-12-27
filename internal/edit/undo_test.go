package edit

import (
	"math/rand"
	"strings"
	"testing"
)

func typeText(d *Doc, session int64, text string) {
	for _, r := range text {
		d.Insert(session, string(r))
	}
}

func TestUndoRedoSteps(t *testing.T) {
	d := NewDoc("")
	d.Join(1, 1, "Åsa", nil)
	if d.Undo(1) || d.Redo(1) {
		t.Fatal("det fanns något att ångra i ett orört dokument")
	}
	typeText(d, 1, "hej på dig")
	d.Insert(1, "\n")
	typeText(d, 1, "xyz")
	d.Backspace(1)
	d.Backspace(1)
	for _, want := range []string{"hej på dig\nxyz", "hej på dig\n", "hej på dig", "hej på ", "hej ", ""} {
		if !d.Undo(1) || d.Text() != want {
			t.Fatalf("ångra: %q, väntade %q", d.Text(), want)
		}
	}
	if d.Undo(1) {
		t.Fatal("ångrade förbi början")
	}
	for d.Redo(1) {
	}
	if got := d.Text(); got != "hej på dig\nx" {
		t.Fatalf("gör om: %q", got)
	}
	if got := cursor(d, 1); got != (Pos{1, 1}) {
		t.Fatalf("markören: %v", got)
	}
	// Den som skriver något nytt kan inte längre göra om.
	d.Undo(1)
	typeText(d, 1, "!")
	if d.Redo(1) {
		t.Fatal("gjorde om efter en ny ändring")
	}
	// En borttagen rad kommer tillbaka.
	d.Replace("a\nb\nc")
	if d.Undo(1) {
		t.Fatal("ångrade förbi ett byte av hela texten")
	}
	d.SetCursor(1, Pos{2, 0})
	d.DeleteLine(1)
	d.DeleteLine(1)
	d.Undo(1)
	d.Undo(1)
	if got := d.Text(); got != "a\nb\nc" {
		t.Fatalf("borttagna rader: %q", got)
	}
}

func TestUndoOnlyOwn(t *testing.T) {
	d := NewDoc("början\nslut")
	d.Join(1, 1, "Åsa", nil)
	d.Join(2, 2, "Bo", nil)
	d.SetCursor(1, Pos{1, 0})
	typeText(d, 1, "abcdef")
	// Bo skriver före, mitt i och efter det Åsa skrev.
	d.SetCursor(2, Pos{0, 0})
	typeText(d, 2, "1\n")
	d.SetCursor(2, Pos{2, 3})
	typeText(d, 2, "22")
	d.SetCursor(2, Pos{2, 12})
	typeText(d, 2, "3")
	if got := d.Text(); got != "1\nbörjan\nabc22defslut3" {
		t.Fatalf("före: %q", got)
	}
	d.Undo(1)
	if got := d.Text(); got != "1\nbörjan\n22slut3" {
		t.Fatalf("Åsa ångrar: %q", got)
	}
	d.Redo(1)
	if got := d.Text(); strings.Count(got, "22") != 1 || !strings.Contains(got, "abc") || !strings.Contains(got, "def") {
		t.Fatalf("Åsa gör om: %q", got)
	}
	for d.Undo(2) {
	}
	if got := d.Text(); got != "början\nabcdefslut" {
		t.Fatalf("Bo ångrar: %q", got)
	}
	// Det Bo har tagit bort av Åsas text är borta även när hon ångrar.
	d.SetCursor(2, Pos{1, 6})
	d.Backspace(2)
	d.Undo(1)
	if got := d.Text(); got != "början\nslut" {
		t.Fatalf("Åsa ångrar det Bo delvis suddat: %q", got)
	}
}

// Båda vägarna genom transform ska ge samma text.
func TestTransformConverges(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	apply := func(text []rune, ops []op) []rune {
		for _, o := range ops {
			text = append(append(append([]rune(nil), text[:o.pos]...), o.ins...), text[o.pos+o.del:]...)
		}
		return text
	}
	random := func(text []rune, letter string) (ops []op) {
		for range 1 + rnd.Intn(4) {
			o := op{pos: rnd.Intn(len(text) + 1)}
			if rnd.Intn(2) == 0 && o.pos < len(text) {
				o.del = 1 + rnd.Intn(len(text)-o.pos)
			} else {
				o.ins = []rune(strings.Repeat(letter, 1+rnd.Intn(3)))
			}
			ops, text = append(ops, o), apply(text, []op{o})
		}
		return ops
	}
	for range 20000 {
		text := []rune("0123456789")
		as, bs := random(text, "a"), random(text, "b")
		as2, bs2 := transform(as, bs)
		x, y := string(apply(apply(text, as), bs2)), string(apply(apply(text, bs), as2))
		if x != y {
			t.Fatalf("%v och %v: %q och %q", as, bs, x, y)
		}
	}
}

// Tre skriver, suddar, ångrar och gör om huller om buller. När alla har
// ångrat allt ska det ursprungliga finnas kvar, eftersom de bara suddar
// i sitt eget.
func TestUndoRandom(t *testing.T) {
	for seed := range 300 {
		rnd := rand.New(rand.NewSource(int64(seed)))
		d := NewDoc("ett\ntvå\n\ntre")
		for s := range 3 {
			d.Join(int64(s), int64(s), string(rune('A'+s)), nil)
		}
		for range 200 {
			s := int64(rnd.Intn(3))
			switch rnd.Intn(6) {
			case 0:
				d.SetCursor(s, Pos{rnd.Intn(8), rnd.Intn(12)})
			case 1:
				d.Insert(s, "x\ny")
				d.Backspace(s)
			case 2:
				d.Undo(s)
			case 3:
				d.Redo(s)
			default:
				typeText(d, s, "ab c")
			}
			if d.size != len([]rune(d.Text())) {
				t.Fatalf("frö %d: storleken stämmer inte", seed)
			}
		}
		for s := range 3 {
			for d.Undo(int64(s)) {
			}
		}
		if got := d.Text(); got != "ett\ntvå\n\ntre" {
			t.Fatalf("frö %d: %q", seed, got)
		}
	}
}

// En ensam skribent får alltid exakt samma text tillbaka.
func TestUndoAlone(t *testing.T) {
	for seed := range 200 {
		rnd := rand.New(rand.NewSource(int64(seed)))
		const start = "func f() {\n\ta := 1\n\tb := 2\n}\n"
		d := NewDoc(start)
		d.Join(1, 1, "Åsa", nil)
		for range 100 {
			d.SetCursor(1, Pos{rnd.Intn(6), rnd.Intn(8)})
			switch rnd.Intn(8) {
			case 0:
				d.Backspace(1)
				d.Backspace(1)
			case 1:
				d.Delete(1)
				d.Delete(1)
			case 2:
				d.DeleteLine(1)
			case 3:
				d.MoveLine(1, 1-2*rnd.Intn(2))
			case 4:
				d.EditLine(1, func(line string) string { return ToggleComment(line, Comment{"// ", ""}) })
			case 5:
				d.ReplaceAll(1, "a", "bb")
			case 6:
				d.Type(1, func(string) (int, string) { return 1, "\n}" })
			default:
				typeText(d, 1, "a bc")
			}
		}
		end := d.Text()
		for d.Undo(1) {
		}
		if got := d.Text(); got != start {
			t.Fatalf("frö %d, ångra: %q", seed, got)
		}
		for d.Redo(1) {
		}
		if got := d.Text(); got != end {
			t.Fatalf("frö %d, gör om: %q, väntade %q", seed, got, end)
		}
	}
}

func TestUndoIsBounded(t *testing.T) {
	d := NewDoc("")
	d.Join(1, 1, "Åsa", nil)
	big := strings.Repeat("x", MaxSize/2)
	for range 20 {
		d.Insert(1, big)
		d.DeleteLine(1)
	}
	size := 0
	for _, s := range d.parts[1].undo {
		for _, o := range s.ops {
			size += o.cost()
		}
	}
	if size > undoSize {
		t.Fatalf("%d tecken sparade för ångra", size)
	}
}
