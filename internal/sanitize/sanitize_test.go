package sanitize

import "testing"

func TestLine(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"vanlig text", "Hej på dig, Åsa!", "Hej på dig, Åsa!"},
		{"färgkod", "röd \x1b[31mtext", "röd [31mtext"},
		{"rensa skärmen", "\x1b[2J\x1b[Hborta", "[2J[Hborta"},
		{"terminaltitel", "\x1b]0;hackad\x07hej", "]0;hackadhej"},
		{"C1-styrtecken", "a\u009bb\u0085c", "abc"},
		{"radbrytning och tabb", "en\r\ntvå\ttre", "en  två tre"},
		{"riktningsbyte", "abc\u202edef\u2066", "abcdef"},
		{"backsteg och DEL", "ab\x08\x7fc", "abc"},
		{"ogiltig UTF-8", "a\xff\xfeb", "ab"},
		{"sammansatt å blir ett tecken", "a\u030a", "å"},
		{"trimmas", "   hej   ", "hej"},
		{"emoji", "kul 🎉", "kul 🎉"},
	}
	for _, c := range cases {
		if got := Line(c.in); got != c.want {
			t.Errorf("%s: Line(%q) = %q, vill ha %q", c.name, c.in, got, c.want)
		}
	}
}

func TestCode(t *testing.T) {
	got := Code("func main() {\r\n\tprintln(\"hej\x1b[2J\")\u202e\n}\n")
	want := "func main() {\n    println(\"hej[2J\")\n}\n"
	if got != want {
		t.Fatalf("fick %q, väntade %q", got, want)
	}
}
