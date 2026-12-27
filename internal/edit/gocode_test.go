package edit

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCheckGo(t *testing.T) {
	for _, text := range []string{"", "\n\n", "package a\n\nfunc f() { odefinierat() }\n"} {
		if got := CheckGo(text); len(got) != 0 {
			t.Errorf("%q: %v", text, got)
		}
	}
	// Kolumnen räknas i tecken, och //line flyttar inte felet.
	got := CheckGo("package a\n//line b.go:100\nvar å, ä = \"ö\" 1\n")
	if len(got) == 0 || got[0].Pos != (Pos{2, 15}) || got[0].Text == "" {
		t.Errorf("fel plats: %v", got)
	}
	if got := CheckGo("package a\n\nfunc f() {\n"); len(got) == 0 || got[0].Pos.Line < 2 || got[0].Pos.Line > 3 {
		t.Errorf("oavslutat block: %v", got)
	}
	// Illasinnad nästling får inte fälla programmet eller ta lång tid.
	started := time.Now()
	for _, piece := range []string{"(", "[", "{", "func(){", "*", "-"} {
		CheckGo("package a\nvar x = " + strings.Repeat(piece, 250_000/len(piece)))
	}
	if took := time.Since(started); took > 20*time.Second {
		t.Errorf("djup nästling tog %v", took)
	}
}

func TestFormatDoc(t *testing.T) {
	const messy = "package a\nfunc  f( ) {\n    x:=1\n  if x==1{\nx  =  2 }\n\n\n\n}"
	const clean = "package a\n\nfunc f() {\n\tx := 1\n\tif x == 1 {\n\t\tx = 2\n\t}\n\n}\n"
	d := NewDoc(messy)
	d.Join(1, 1, "Åsa", nil)
	d.Join(2, 2, "Bo", nil)
	d.SetCursor(1, Pos{3, 5}) // före x i "x==1"
	d.SetCursor(2, Pos{4, 6}) // före 2
	if changed, err := d.Format(1); !changed || err != nil || d.Text() != clean {
		t.Fatalf("%v %v %q", changed, err, d.Text())
	}
	if a, b := cursor(d, 1), cursor(d, 2); a != (Pos{4, 4}) || b.Line != 5 {
		t.Fatalf("markörerna: %v %v", a, b)
	}
	if changed, err := d.Format(1); changed || err != nil {
		t.Fatalf("redan formaterad: %v %v", changed, err)
	}
	d.Undo(1)
	if got := d.Text(); got != messy {
		t.Fatalf("ångra: %q", got)
	}
	d.Redo(1)
	if got := d.Text(); got != clean {
		t.Fatalf("gör om: %q", got)
	}

	// Importer byter plats: markörerna stannar på sin rad.
	d.Replace("package a\n\nimport (\n\t\"os\"\n\t\"fmt\"\n)\n\nvar x  = 1\n")
	d.SetCursor(2, Pos{7, 4})
	if _, err := d.Format(1); err != nil || !strings.Contains(d.Text(), "\"fmt\"\n\t\"os\"") {
		t.Fatalf("importer: %v %q", err, d.Text())
	}
	if got := cursor(d, 2); got != (Pos{7, 4}) {
		t.Fatalf("Bos markör: %v", got)
	}

	// Trasig kod och lösryckta bitar rörs inte.
	for _, text := range []string{"package a\nfunc f( {", "x  :=  1"} {
		d.Replace(text)
		if _, err := d.Format(1); !errors.Is(err, ErrSyntax) || d.Text() != text {
			t.Fatalf("%q: %v %q", text, err, d.Text())
		}
	}

	// En stor fil med fel indrag överallt.
	d.Replace("package a\n\nfunc f() {\n" + strings.Repeat("  f()\n", 9000) + "}\n")
	started := time.Now()
	if _, err := d.Format(1); err != nil || strings.Contains(d.Text(), "  f") {
		t.Fatalf("stor fil: %v", err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("stor fil tog %v", took)
	}
}
