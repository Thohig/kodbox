package edit

import (
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"
)

func cursor(d *Doc, session int64) Pos {
	for _, c := range d.View(session, 0, 0).Cursors {
		if c.Session == session {
			return c.Pos
		}
	}
	return Pos{-1, -1}
}

func TestInsertAndCursors(t *testing.T) {
	d := NewDoc("hej\nvärlden")
	d.Join(1, 1, "Åsa", nil)
	d.Join(2, 2, "Bo", nil)
	d.SetCursor(1, Pos{0, 3})
	d.SetCursor(2, Pos{1, 4})

	d.Insert(1, " alla\noch")
	if got := d.Text(); got != "hej alla\noch\nvärlden" {
		t.Fatalf("texten: %q", got)
	}
	if got := cursor(d, 1); got != (Pos{1, 3}) {
		t.Fatalf("egen markör: %v", got)
	}
	if got := cursor(d, 2); got != (Pos{2, 4}) {
		t.Fatalf("den andras markör, på en senare rad: %v", got)
	}

	// Bo står senare på samma rad som Åsa skriver på.
	d.SetCursor(1, Pos{2, 1})
	d.Insert(1, "ÅÄÖ")
	if got := cursor(d, 2); got != (Pos{2, 7}) {
		t.Fatalf("den andras markör, senare på samma rad: %v", got)
	}
	// Skriver någon exakt där en annan står, står den andra kvar före texten.
	d.SetCursor(1, Pos{2, 7})
	d.Insert(1, "x")
	d.Backspace(1)
	if got := cursor(d, 2); got != (Pos{2, 7}) {
		t.Fatalf("den andras markör, på samma plats: %v", got)
	}
	// Det som skrivs efter någons markör flyttar den inte.
	d.SetCursor(1, Pos{2, 9})
	d.Insert(1, "!")
	if got := cursor(d, 2); got != (Pos{2, 7}) {
		t.Fatalf("den andras markör, före ändringen: %v", got)
	}
	if got := d.Editors(); len(got) != 1 || got[0] != "Åsa" {
		t.Fatalf("de som ändrat: %v", got)
	}
}

func TestDeleteAndCursors(t *testing.T) {
	d := NewDoc("ett\ntvå\ntre")
	d.Join(1, 1, "Åsa", nil)
	d.Join(2, 2, "Bo", nil)

	// Backspace i början av en rad slår ihop den med raden före.
	d.SetCursor(1, Pos{1, 0})
	d.SetCursor(2, Pos{1, 2})
	d.Backspace(1)
	if got := d.Text(); got != "etttvå\ntre" {
		t.Fatalf("texten: %q", got)
	}
	if a, b := cursor(d, 1), cursor(d, 2); a != (Pos{0, 3}) || b != (Pos{0, 5}) {
		t.Fatalf("markörerna: %v %v", a, b)
	}
	// Delete i slutet av en rad drar upp nästa.
	d.SetCursor(1, Pos{0, 6})
	d.SetCursor(2, Pos{1, 1})
	d.Delete(1)
	if got := d.Text(); got != "etttvåtre" {
		t.Fatalf("texten: %q", got)
	}
	if got := cursor(d, 2); got != (Pos{0, 7}) {
		t.Fatalf("den andras markör: %v", got)
	}
	// Vid dokumentets kanter händer ingenting.
	v := d.Version()
	d.SetCursor(1, Pos{0, 0})
	d.Backspace(1)
	d.SetCursor(1, Pos{0, 9})
	d.Delete(1)
	if d.Version() != v {
		t.Fatal("texten ändrades vid kanten")
	}

	d.Replace("a\nb\nc")
	d.SetCursor(1, Pos{1, 1})
	d.SetCursor(2, Pos{1, 0})
	d.DeleteLine(1)
	if got := d.Text(); got != "a\nc" {
		t.Fatalf("efter borttagen rad: %q", got)
	}
	if got := cursor(d, 2); got != (Pos{1, 0}) {
		t.Fatalf("den andras markör efter borttagen rad: %v", got)
	}
	d.SetCursor(1, Pos{1, 1})
	d.DeleteLine(1)
	d.DeleteLine(1)
	if got := d.Text(); got != "" {
		t.Fatalf("efter att alla rader tagits bort: %q", got)
	}
}

func TestMoveCursor(t *testing.T) {
	d := NewDoc("en lång rad\nkort\nen lång rad till")
	d.Join(1, 1, "Åsa", nil)
	d.MoveCursor(1, End, 0)
	d.MoveCursor(1, Down, 1)
	if got := cursor(d, 1); got != (Pos{1, 4}) {
		t.Fatalf("ner till en kortare rad: %v", got)
	}
	d.MoveCursor(1, Down, 1)
	if got := cursor(d, 1); got != (Pos{2, 11}) {
		t.Fatalf("kolumnen ska kommas ihåg: %v", got)
	}
	d.MoveCursor(1, Right, 0)
	d.MoveCursor(1, Up, 5)
	if got := cursor(d, 1); got != (Pos{0, 11}) {
		t.Fatalf("upp förbi början: %v", got)
	}
	d.MoveCursor(1, Right, 0)
	if got := cursor(d, 1); got != (Pos{1, 0}) {
		t.Fatalf("höger över radslut: %v", got)
	}
	d.MoveCursor(1, Left, 0)
	if got := cursor(d, 1); got != (Pos{0, 11}) {
		t.Fatalf("vänster över radbörjan: %v", got)
	}
	d.MoveCursor(1, Bottom, 0)
	if got := cursor(d, 1); got != (Pos{2, 16}) {
		t.Fatalf("till slutet: %v", got)
	}
}

func TestTooLarge(t *testing.T) {
	d := NewDoc(strings.Repeat("x", MaxSize-2))
	d.Join(1, 1, "Åsa", nil)
	if err := d.Insert(1, "ab"); err != nil {
		t.Fatal(err)
	}
	if err := d.Insert(1, "c"); err != ErrTooLarge {
		t.Fatalf("över gränsen: %v", err)
	}
}

func TestWakeIsCoalesced(t *testing.T) {
	d := NewDoc("")
	woken := 0
	d.Join(1, 1, "Åsa", nil)
	d.Join(2, 2, "Bo", func() { woken++ })
	woken = 0
	d.Seen(2)
	for range 10 {
		d.Insert(1, "x")
	}
	if woken != 1 {
		t.Fatalf("Bo väcktes %d gånger före han hunnit rita om", woken)
	}
	d.Seen(2)
	d.Insert(1, "y")
	if woken != 2 {
		t.Fatalf("Bo väcktes inte igen: %d", woken)
	}
}

// Många skriver och suddar samtidigt. Det som ska hålla: inget tecken
// försvinner eller dubbleras, och ingen markör hamnar utanför texten.
func TestConcurrentEditing(t *testing.T) {
	d := NewDoc("start\n")
	const writers, each = 8, 300
	var wg sync.WaitGroup
	for w := range writers {
		d.Join(int64(w), int64(w), fmt.Sprintf("w%d", w), func() {})
		wg.Add(1)
		go func() {
			defer wg.Done()
			rnd := rand.New(rand.NewSource(int64(w)))
			for i := range each {
				switch rnd.Intn(6) {
				case 0:
					d.MoveCursor(int64(w), Move(rnd.Intn(8)), 1+rnd.Intn(3))
				case 1:
					d.Insert(int64(w), "\n")
					d.Backspace(int64(w))
				}
				d.Insert(int64(w), string(rune('a'+w)))
				_ = i
			}
		}()
	}
	wg.Wait()
	text := d.Text()
	for w := range writers {
		if got := strings.Count(text, string(rune('a'+w))); got < each {
			t.Fatalf("skribent %d: %d tecken av %d finns kvar", w, got, each)
		}
	}
	// "start" innehåller a, r och t en gång var.
	if want := len("start\n") + writers*each; len([]rune(text)) != want {
		t.Fatalf("texten är %d tecken, väntade %d", len([]rune(text)), want)
	}
	v := d.View(0, 0, 1<<30)
	for _, c := range v.Cursors {
		if c.Pos.Line < 0 || c.Pos.Line >= v.Total || c.Pos.Col > len([]rune(v.Lines[c.Pos.Line])) {
			t.Fatalf("markören för %s står utanför texten: %v", c.Name, c.Pos)
		}
	}
}
