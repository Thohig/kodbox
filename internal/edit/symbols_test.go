package edit

import (
	"slices"
	"testing"
)

func TestSymbols(t *testing.T) {
	for _, c := range []struct {
		file, text string
		want       []string
	}{
		{"a.go", "package a\n\ntype (\n\tA int\n\tB struct{}\n)\n\nconst x, _ = 1, 2\n\nfunc (a A) Hej() {}\nfunc main() {}\n", []string{"A", "B", "x", "Hej", "main"}},
		{"a.go", "package a\ntype T struct{\nfunc (t *T) Hej() {\nfunc trasig( {", []string{"T", "Hej", "trasig"}},
		{"a.py", "class A:\n    def f(self):\n        pass\nMAX = 1\nasync def g(): pass", []string{"A", "f", "MAX", "g"}},
		{"a.ts", "export default class A {}\nexport const b = 1\nfunction c() {}\n  const lokal = 1", []string{"A", "b", "c"}},
		{"a.c", "static int foo(int a) {\n  return bar(a);\n}\n#define X 1", []string{"foo", "X"}},
		{"README.md", "# Ett\ntext\n## Två", []string{"Ett", "Två"}},
	} {
		got, ok := Symbols(c.file, c.text)
		names := []string{}
		for _, s := range got {
			names = append(names, s.Name)
		}
		if !ok || !slices.Equal(names, c.want) {
			t.Errorf("%s: %v, väntade %v", c.file, names, c.want)
		}
	}
	if got, _ := Symbols("a.go", "package a\n\nfunc åäö() {}\n"); got[0].Pos != (Pos{2, 5}) {
		t.Errorf("platsen: %v", got)
	}
	if _, ok := Symbols("a.okänd", "x"); ok {
		t.Error("okänd filtyp")
	}
}

func TestComplete(t *testing.T) {
	text := "printAll\nx\npri\nprintNear\nPrisma"
	got := Complete("a.go", "pri", text, 2, []string{"private printAll", "pris"}, 50)
	if want := []string{"printNear", "Prisma", "printAll", "print", "println", "pris", "private"}; !slices.Equal(got, want) {
		t.Errorf("%v, väntade %v", got, want)
	}
	if got := Complete("a.txt", "Pri", text, 2, nil, 50); !slices.Equal(got, []string{"Prisma"}) {
		t.Errorf("stor bokstav: %v", got)
	}
	for _, c := range []struct {
		line   string
		col    int
		prefix string
		word   string
	}{{"a.foo", 5, "foo", "foo"}, {"a.foo", 3, "", "foo"}, {"x 12", 4, "", "12"}, {"åäö)", 3, "åäö", "åäö"}, {"", 0, "", ""}} {
		if p, w := Prefix(c.line, c.col), WordAt(c.line, c.col); p != c.prefix || w != c.word {
			t.Errorf("%q %d: %q %q", c.line, c.col, p, w)
		}
	}
}

func TestLocations(t *testing.T) {
	paths := []string{"main.go", "cmd/hej/main.go", "pkg/a_test.go", "x/b.go", "y/b.go", "s.py"}
	out := "# hej\n./main.go:4:2: undefined: x\n/work/main.go:4:2: igen\n    a_test.go:12: fel\n" +
		"b.go:1: oklart\n/usr/lib/go/x/b.go:9: inte vårt\nkl 12:30:05\n  File \"/work/s.py\", line 7, in f\ncmd/hej/main.go:0: x"
	got := Locations(out, "cmd/annat.go", paths)
	want := []Location{{"main.go", Pos{3, 1}, 1}, {"pkg/a_test.go", Pos{11, 0}, 3}, {"s.py", Pos{6, 0}, 7}}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
	if got := Locations("b.go:3", "y/b.go", paths); len(got) != 1 || got[0].Path != "y/b.go" {
		t.Errorf("den öppna filen: %v", got)
	}
}
