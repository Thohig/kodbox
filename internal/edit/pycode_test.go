package edit

import (
	"os"
	"strings"
	"testing"
)

func TestCheckPython(t *testing.T) {
	for _, c := range []struct {
		text string
		pos  Pos
		want string // tomt = inget fel
	}{
		{"", Pos{}, ""},
		{"x = [1,\n  2]\nif x: pass\nelse:\n\tpass\n", Pos{}, ""},
		{"f = lambda a, b=1: a\nif (lambda: 1)(): pass\nif lambda: 1: pass\n", Pos{}, ""},
		{"def f(a: int = 1) -> dict[str, int]:\n    return {}\n", Pos{}, ""},
		{"match x:\n    case {'a': 1}:\n        pass\nmatch = 1\nprint\nprint (1)\n", Pos{}, ""},
		{"x = f\"{a[\"b\"]:>{w}} {{ {d!r}\"\ny = rb'\\''\nz = f'{x:%H:%M}'\n", Pos{}, ""},
		{"x = f'{a(\n  1)}'\n", Pos{}, ""},
		{"x = f'''{# it's\n1}'''\n", Pos{}, ""},
		{"x = f'{a\ny = 1\n", Pos{0, 5}, "unterminated string literal"},
		{"if (n := 1) > 0 and \\\n   n:\n    '''a\n  b'''\n", Pos{}, ""},
		{"if x := f():\n    pass # :\n\n\n", Pos{}, ""},
		{"def f():\nreturn 1\n", Pos{1, 0}, "expected an indented block after function definition on line 1"},
		{"for i in x:\n    # bara en kommentar\n", Pos{2, 0}, "expected an indented block after 'for' statement on line 1"},
		{"x = 1\n  y = 2\n", Pos{1, 2}, "unexpected indent"},
		{"if x:\n    a\n  b\n", Pos{2, 2}, "unindent does not match any outer indentation level"},
		{"if x:\n        a\n\tb\n", Pos{2, 0}, "inconsistent use of tabs and spaces in indentation"},
		{"if x\n    y\n", Pos{0, 4}, "expected ':'"},
		{"while f(å)  # hej\n    y\n", Pos{0, 9}, ""},
		{"if x = 1:\n    y\n", Pos{0, 5}, "invalid syntax. Maybe you meant '==' or ':=' instead of '='?"},
		{"print 'hej'\n", Pos{0, 0}, "Missing parentheses in call to 'print'. Did you mean print(...)?"},
		{"å = 'hej\nb\n", Pos{0, 4}, "unterminated string literal"},
		{"a\n'''hej\n", Pos{1, 0}, "unterminated triple-quoted string literal"},
		{"print((1)\nx = 1\n", Pos{0, 5}, "'(' was never closed"},
		{"x = (1]\n", Pos{0, 6}, "closing parenthesis ']' does not match opening parenthesis '('"},
		{"x = 1)\n", Pos{0, 5}, "unmatched ')'"},
		{"whil x:\n    y\n", Pos{0, 0}, "invalid syntax"},
		{"x = “hej”\n", Pos{0, 4}, "invalid character '“'"},
	} {
		got := CheckPython(c.text)
		if strings.HasPrefix(c.text, "while f(å)") {
			if len(got) != 1 || got[0].Text != "expected ':'" || got[0].Pos.Line != 0 {
				t.Errorf("%q: %v", c.text, got)
			}
			continue
		}
		if c.want == "" && len(got) != 0 || c.want != "" && (len(got) != 1 || got[0] != (Problem{c.pos, c.want})) {
			t.Errorf("%q: %v, väntade %v %q", c.text, got, c.pos, c.want)
		}
	}
	for _, piece := range []string{"(", "f'{", "f\"{f'{", "'", "\\", "if x:\n ", "{"} {
		CheckPython(strings.Repeat(piece, 250_000/len(piece)))
	}
}

func FuzzCheckPython(f *testing.F) {
	f.Add("if x:\n  f'{a:{b}}'\\\n")
	f.Fuzz(func(t *testing.T, text string) {
		lines := strings.Split(text, "\n")
		for _, p := range CheckPython(text) {
			if p.Pos.Line < 0 || p.Pos.Line >= len(lines) || p.Pos.Col > len([]rune(lines[p.Pos.Line])) {
				t.Fatalf("utanför texten: %v", p)
			}
		}
	})
}

// Jämför med en lista med filer: PYTHON_FILES pekar på en fil med en
// sökväg per rad. Varje fil som kontrollen klagar på skrivs ut.
func TestPythonFiles(t *testing.T) {
	list, err := os.ReadFile(os.Getenv("PYTHON_FILES"))
	if err != nil {
		t.Skip("PYTHON_FILES är inte satt")
	}
	for _, name := range strings.Fields(string(list)) {
		data, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		for _, p := range CheckPython(string(data)) {
			t.Logf("FEL\t%s\t%d\t%s", name, p.Pos.Line+1, p.Text)
		}
	}
}
