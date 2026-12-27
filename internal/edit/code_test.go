package edit

import (
	"slices"
	"strings"
	"testing"
)

func TestIndentUnit(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"a.go", "", "\t"},
		{"a.py", "", "    "},
		{"a.py", "def f():\n  return 1\n", "  "},
		{"a.py", "def f():\n\treturn 1\n", "\t"},
		{"a.yaml", "", "  "},
		{"a.js", "f(\n    1,\n    2)\nif (x) {\n    y\n}", "    "},
		{"cmd/Makefile", "all:\n    fel\n", "\t"},
	} {
		if got := IndentUnit(c.name, strings.Split(c.text, "\n")); got != c.want {
			t.Errorf("%s %q: %q, väntade %q", c.name, c.text, got, c.want)
		}
	}
}

func TestIndentKeys(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{NewLine("\tif x {", "\t", "a.go"), "\n\t\t"},
		{NewLine("\tx := 1", "\t", "a.go"), "\n\t"},
		{NewLine("def f():", "    ", "a.py"), "\n    "},
		{NewLine("case 1:", "\t", "a.go"), "\n"},
		{NewLine("", "\t", "a.go"), "\n"},
		{TabText("ab", "    "), "  "},
		{TabText("    ", "    "), "    "},
		{Outdent("      x", "    "), "  x"},
		{Outdent("\t\tx", "\t"), "\tx"},
		{Outdent("x", "\t"), "x"},
	} {
		if c.got != c.want {
			t.Errorf("%q, väntade %q", c.got, c.want)
		}
	}
	for _, c := range []struct {
		before, unit string
		want         int
	}{{"        ", "    ", 4}, {"      ", "    ", 2}, {"\t\t", "\t", 1}, {"ab  ", "    ", 1}, {"", "    ", 1}, {"\t ", "    ", 1}} {
		if got := EraseBack(c.before, c.unit); got != c.want {
			t.Errorf("backsteg efter %q: %d, väntade %d", c.before, got, c.want)
		}
	}
}

func TestToggleComment(t *testing.T) {
	for _, name := range []string{"main.go", "a.py", "a.sql", "index.html", "a.css", "Makefile", ".gitignore"} {
		c, ok := CommentFor(name)
		if !ok {
			t.Fatalf("%s saknar kommentar", name)
		}
		line := "\t  x = 1"
		commented := ToggleComment(line, c)
		if !strings.HasPrefix(commented, "\t  "+c.Open+"x") || ToggleComment(commented, c) != line {
			t.Errorf("%s: %q", name, commented)
		}
	}
	if _, ok := CommentFor("a.json"); ok {
		t.Error("json har inga kommentarer")
	}
	if got := ToggleComment("//utan mellanslag", Comment{"// ", ""}); got != "utan mellanslag" {
		t.Errorf("%q", got)
	}
}

func TestLinesAndReplace(t *testing.T) {
	d := NewDoc("ett\ntvå\ntre")
	d.Join(1, 1, "Åsa", nil)
	d.Join(2, 2, "Bo", nil)
	d.SetCursor(1, Pos{1, 2})
	d.SetCursor(2, Pos{1, 1})
	d.MoveLine(1, 1)
	if got := d.Text(); got != "ett\ntre\ntvå" || cursor(d, 1) != (Pos{2, 2}) || cursor(d, 2) != (Pos{2, 1}) {
		t.Fatalf("ner: %q %v %v", got, cursor(d, 1), cursor(d, 2))
	}
	d.MoveLine(1, 1) // sista raden
	d.MoveLine(1, -1)
	d.MoveLine(1, -1)
	d.MoveLine(1, -1) // första raden
	if got := d.Text(); got != "två\nett\ntre" || cursor(d, 1) != (Pos{0, 2}) || cursor(d, 2) != (Pos{0, 1}) {
		t.Fatalf("upp: %q %v %v", got, cursor(d, 1), cursor(d, 2))
	}

	d.Replace("Foo foo\nbar\nxfoo")
	if found, _ := d.Find("foo"); !slices.Equal(found, []Pos{{0, 0}, {0, 4}, {2, 1}}) {
		t.Fatalf("små bokstäver: %v", found)
	}
	if found, _ := d.Find("Foo"); !slices.Equal(found, []Pos{{0, 0}}) {
		t.Fatalf("stor bokstav: %v", found)
	}
	if found, _ := d.Find(""); len(found) != 0 {
		t.Fatalf("tom sökning: %v", found)
	}
	d.SetCursor(1, Pos{0, 4})
	if ok, _ := d.ReplaceHere(1, "foo", "hej"); !ok || d.Text() != "Foo hej\nbar\nxfoo" || cursor(d, 1) != (Pos{0, 7}) {
		t.Fatalf("byt en: %q", d.Text())
	}
	if ok, _ := d.ReplaceHere(1, "foo", "hej"); ok {
		t.Fatal("bytte något som inte står vid markören")
	}
	// Den nya texten innehåller den gamla: det blir ändå bara ett byte.
	if n, more, err := d.ReplaceAll(1, "foo", "foofoo"); n != 2 || more || err != nil || d.Text() != "foofoo hej\nbar\nxfoofoo" {
		t.Fatalf("byt alla: %d %v %v %q", n, more, err, d.Text())
	}
	d.Undo(1)
	if got := d.Text(); got != "Foo hej\nbar\nxfoo" {
		t.Fatalf("ångra byt alla: %q", got)
	}
	d.Replace(strings.Repeat("a\n", replaceLines+5))
	if n, more, _ := d.ReplaceAll(1, "a", "b"); n != replaceLines || !more {
		t.Fatalf("många rader: %d %v", n, more)
	}
	if n, more, _ := d.ReplaceAll(1, "a", ""); n != 5 || more {
		t.Fatalf("resten: %d %v", n, more)
	}
}

func TestMatchBracket(t *testing.T) {
	lines := []string{"f(a, [b]) {", "\tg()", "}"}
	for _, c := range []struct {
		at, want Pos
		ok       bool
	}{
		{Pos{0, 1}, Pos{0, 8}, true},
		{Pos{0, 9}, Pos{0, 1}, true}, // strax efter
		{Pos{0, 10}, Pos{2, 0}, true},
		{Pos{2, 0}, Pos{0, 10}, true},
		{Pos{0, 3}, Pos{}, false},
		{Pos{9, 0}, Pos{}, false},
	} {
		if got, ok := MatchBracket(lines, c.at); got != c.want || ok != c.ok {
			t.Errorf("%v: %v %v", c.at, got, ok)
		}
	}
	if _, ok := MatchBracket(lines[:1], Pos{0, 10}); ok {
		t.Error("hittade en parentes som inte finns")
	}
}
