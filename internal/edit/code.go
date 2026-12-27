package edit

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Hjälp för den som skriver kod: indrag, kommentarer, flytta rader, och
// söka och ersätta.

// Type byter ut det som står närmast före markören. change får raden
// fram till markören och svarar med hur många tecken som ska suddas och
// vad som ska skrivas i stället.
func (d *Doc) Type(session int64, change func(before string) (erase int, text string)) error {
	return d.edit(session, func(p *participant) error {
		at := p.Pos
		erase, text := change(string(d.lines[at.Line][:at.Col]))
		erase = min(max(erase, 0), at.Col)
		if erase == 0 {
			return d.write(p, []rune(text))
		}
		added := []rune(text)
		if d.size-erase+len(added) > MaxSize {
			return ErrTooLarge
		}
		p.begin(kindNone)
		d.cut(p, Pos{at.Line, at.Col - erase}, at)
		if len(added) > 0 {
			d.put(p, p.Pos, added)
		}
		return nil
	})
}

// EditLine byter raden markören står på mot det change svarar. Bara det
// som skiljer ändras, så att markörerna på raden står kvar.
func (d *Doc) EditLine(session int64, change func(line string) string) error {
	return d.edit(session, func(p *participant) error {
		n := p.Pos.Line
		old := d.lines[n]
		fresh := []rune(change(string(old)))
		if d.size-len(old)+len(fresh) > MaxSize {
			return ErrTooLarge
		}
		head := 0
		for head < min(len(old), len(fresh)) && old[head] == fresh[head] {
			head++
		}
		tail := 0
		for tail < min(len(old), len(fresh))-head && old[len(old)-1-tail] == fresh[len(fresh)-1-tail] {
			tail++
		}
		if len(old) == len(fresh) && head == len(old) {
			return nil
		}
		p.begin(kindNone)
		start := d.offset(Pos{n, head})
		if end := len(old) - tail; end > head {
			p.record(d.removeRange(p, Pos{n, head}, Pos{n, end}, start))
		}
		if end := len(fresh) - tail; end > head {
			inverse, _ := d.insertAt(p, Pos{n, head}, start, fresh[head:end])
			p.record(inverse)
		}
		p.wantCol = -1
		return nil
	})
}

// MoveLine flyttar raden markören står på ett steg upp (-1) eller ner
// (1). Markören följer med.
func (d *Doc) MoveLine(session int64, direction int) {
	d.edit(session, func(p *participant) error {
		at := p.Pos
		upper := at.Line // den övre av de två rader som byter plats
		if direction < 0 {
			upper--
		}
		if upper < 0 || upper+1 >= len(d.lines) {
			return nil
		}
		// Grannraden tas bort och skrivs dit på andra sidan, så att det
		// är den egna raden som de andras markörer står kvar på.
		p.begin(kindNone)
		if direction < 0 {
			neighbour := append([]rune{'\n'}, d.lines[upper]...)
			d.cut(p, Pos{upper, 0}, Pos{upper + 1, 0})
			d.put(p, Pos{upper, len(d.lines[upper])}, neighbour)
			p.Pos = Pos{upper, at.Col}
		} else {
			neighbour := append(append([]rune(nil), d.lines[upper+1]...), '\n')
			d.cut(p, Pos{upper, len(d.lines[upper])}, Pos{upper + 1, len(d.lines[upper+1])})
			d.put(p, Pos{upper, 0}, neighbour)
			p.Pos = Pos{upper + 1, at.Col}
		}
		return nil
	})
}

// Matches är platserna i raden där query står. Skillnaden mellan stora
// och små bokstäver räknas bara om query innehåller någon stor.
func Matches(line, query string) []int { return matches([]rune(line), newNeedle(query)) }

type needle struct {
	text []rune
	fold bool
}

func newNeedle(query string) needle {
	return needle{[]rune(query), strings.IndexFunc(query, unicode.IsUpper) < 0}
}

func (n needle) at(line []rune, i int) bool {
	if len(n.text) == 0 || i < 0 || i+len(n.text) > len(line) {
		return false
	}
	for j, want := range n.text {
		if got := line[i+j]; got != want && !(n.fold && unicode.ToLower(got) == want) {
			return false
		}
	}
	return true
}

func matches(line []rune, n needle) (cols []int) {
	for i := 0; i+len(n.text) <= len(line) && len(n.text) > 0; {
		if n.at(line, i) {
			cols = append(cols, i)
			i += len(n.text)
		} else {
			i++
		}
	}
	return cols
}

// Find är alla platser i dokumentet där query står, och versionen av
// texten som de gäller för.
func (d *Doc) Find(query string) (found []Pos, version int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := newNeedle(query)
	for i, line := range d.lines {
		for _, col := range matches(line, n) {
			found = append(found, Pos{i, col})
		}
	}
	return found, d.version
}

// ReplaceHere byter query mot text om det står vid markören, och
// ställer markören efter den nya texten.
func (d *Doc) ReplaceHere(session int64, query, text string) (replaced bool, err error) {
	err = d.edit(session, func(p *participant) error {
		n, at, added := newNeedle(query), p.Pos, []rune(text)
		if !n.at(d.lines[at.Line], at.Col) {
			return nil
		}
		if d.size-len(n.text)+len(added) > MaxSize {
			return ErrTooLarge
		}
		p.begin(kindNone)
		d.cut(p, at, Pos{at.Line, at.Col + len(n.text)})
		if len(added) > 0 {
			d.put(p, at, added)
		}
		replaced = true
		return nil
	})
	return replaced, err
}

// replaceLines är hur många rader ReplaceAll ändrar på en gång. Under
// tiden väntar alla andra i dokumentet.
const replaceLines = 1000

// ReplaceAll byter query mot text överallt, som ett enda steg att
// ångra. more säger att det finns fler rader kvar att byta på.
func (d *Doc) ReplaceAll(session int64, query, text string) (count int, more bool, err error) {
	err = d.edit(session, func(p *participant) error {
		n, added := newNeedle(query), []rune(text)
		type change struct {
			line, offset int
			cols         []int
		}
		var changes []change
		offset, size := 0, d.size
		for i, line := range d.lines {
			if cols := matches(line, n); len(cols) > 0 {
				if len(changes) == replaceLines {
					more = true
					break
				}
				changes = append(changes, change{i, offset, cols})
				count += len(cols)
				size += len(cols) * (len(added) - len(n.text))
			}
			offset += len(line) + 1
		}
		if size > MaxSize {
			count, more = 0, false
			return ErrTooLarge
		}
		if count == 0 {
			return nil
		}
		p.begin(kindNone)
		// Nerifrån och upp, så att platserna högre upp fortfarande stämmer.
		for i := len(changes) - 1; i >= 0; i-- {
			c := changes[i]
			line := d.lines[c.line]
			from, to := c.cols[0], c.cols[len(c.cols)-1]+len(n.text)
			var fresh []rune
			at := from
			for _, col := range c.cols {
				fresh = append(append(fresh, line[at:col]...), added...)
				at = col + len(n.text)
			}
			p.record(d.removeRange(p, Pos{c.line, from}, Pos{c.line, to}, c.offset+from))
			if len(fresh) > 0 {
				inverse, _ := d.insertAt(p, Pos{c.line, from}, c.offset+from, fresh)
				p.record(inverse)
			}
		}
		p.wantCol = -1
		return nil
	})
	return count, more, err
}

// Comment är hur en rad kommenteras bort i ett språk.
type Comment struct{ Open, Close string }

var comments = map[Comment]string{
	{"// ", ""}:       "go c h cc cpp hpp cs java js jsx mjs cjs ts tsx rs swift kt kts scala php dart zig proto mod gradle scss less groovy",
	{"# ", ""}:        "py sh bash zsh fish rb pl r yaml yml toml conf cfg mk cmake tf nix ex exs jl ps1 env gitignore dockerignore service timer dockerfile containerfile makefile gemfile rakefile",
	{"-- ", ""}:       "sql lua hs elm ada",
	{"; ", ""}:        "ini lisp clj el asm s",
	{"% ", ""}:        "tex erl",
	{"\" ", ""}:       "vim vimrc",
	{"<!-- ", " -->"}: "html htm xml svg md markdown vue",
	{"/* ", " */"}:    "css",
}

// fileType är filens ändelse, eller namnet om den ingen har.
func fileType(name string) string {
	name = strings.ToLower(path.Base(name))
	if ext := path.Ext(name); ext != "" {
		return ext[1:]
	}
	return name
}

func oneOf(word, list string) bool {
	for _, w := range strings.Fields(list) {
		if w == word {
			return true
		}
	}
	return false
}

// CommentFor ger hur filen kommenteras. ok är falskt om filtypen är
// okänd eller saknar kommentarer.
func CommentFor(name string) (c Comment, ok bool) {
	kind := fileType(name)
	for c, list := range comments {
		if oneOf(kind, list) {
			return c, true
		}
	}
	return Comment{}, false
}

// ToggleComment kommenterar bort raden, eller tar bort kommentaren om
// den redan är en. En tom rad lämnas som den är.
func ToggleComment(line string, c Comment) string {
	text := strings.TrimLeft(line, " \t")
	if text == "" {
		return line
	}
	indent := line[:len(line)-len(text)]
	open, end := strings.TrimSpace(c.Open), strings.TrimSpace(c.Close)
	if rest, ok := strings.CutPrefix(text, open); ok {
		if end == "" {
			return indent + strings.TrimPrefix(rest, " ")
		}
		if body, ok := strings.CutSuffix(strings.TrimRight(rest, " \t"), end); ok {
			return indent + strings.TrimSuffix(strings.TrimPrefix(body, " "), " ")
		}
	}
	return indent + c.Open + text + c.Close
}

// IndentUnit är ett stegs indrag i filen: en tabb eller några
// mellanslag. Det räknas ut från hur filen ser ut, eller från filtypen
// om filen inte har några indrag än.
func IndentUnit(name string, lines []string) string {
	kind := fileType(name)
	if oneOf(kind, "makefile mk") {
		return "\t" // allt annat är fel i en makefil
	}
	tabs, total, last := 0, 0, 0
	steps := map[int]int{}
	for _, line := range lines {
		text := strings.TrimLeft(line, " \t")
		if text == "" {
			continue
		}
		if line[0] == '\t' {
			tabs++
			last = 0
			continue
		}
		width := len(line) - len(text)
		if step := width - last; step >= 2 && step <= 8 {
			steps[step]++
			total++
		}
		last = width
	}
	if tabs > 0 && tabs >= total {
		return "\t"
	}
	best := 0
	for step := 2; step <= 8; step++ {
		if steps[step] > steps[best] {
			best = step
		}
	}
	switch {
	case best > 0:
		return strings.Repeat(" ", best)
	case oneOf(kind, "go mod"):
		return "\t"
	case oneOf(kind, "js jsx mjs cjs ts tsx json yaml yml html htm xml svg css scss less vue rb lua sh bash zsh ex exs nix tf"):
		return "  "
	}
	return "    "
}

// Outdent tar bort ett steg indrag från raden.
func Outdent(line, unit string) string {
	if rest, ok := strings.CutPrefix(line, "\t"); ok {
		return rest
	}
	width := len(unit)
	if unit == "\t" {
		width = 4
	}
	for i := 0; i < width && strings.HasPrefix(line, " "); i++ {
		line = line[1:]
	}
	return line
}

// TabText är det som tabbtangenten skriver efter before: en tabb, eller
// mellanslag fram till nästa steg.
func TabText(before, unit string) string {
	if unit == "\t" {
		return unit
	}
	return strings.Repeat(" ", len(unit)-utf8.RuneCountInString(before)%len(unit))
}

// NewLine är det Enter skriver efter before: samma indrag, och ett steg
// till om raden öppnar ett block.
func NewLine(before, unit, name string) string {
	indent := before[:len(before)-len(strings.TrimLeft(before, " \t"))]
	text := strings.TrimRight(before, " \t")
	if text != "" {
		last := text[len(text)-1]
		if strings.IndexByte("{([", last) >= 0 || last == ':' && oneOf(fileType(name), "py yaml yml") {
			indent += unit
		}
	}
	return "\n" + indent
}

// blankIndent säger hur många tecken ett steg indrag är i slutet av
// before, om det inte står något annat på raden. Annars 0.
func blankIndent(before, unit string) int {
	if before == "" || strings.Trim(before, " \t") != "" {
		return 0
	}
	if strings.HasSuffix(before, "\t") {
		return 1
	}
	spaces := len(before) - len(strings.TrimRight(before, " "))
	if unit == "\t" {
		return min(spaces, 4)
	}
	if over := len(before) % len(unit); over > 0 {
		return min(spaces, over)
	}
	return min(spaces, len(unit))
}

// EraseBack är hur många tecken backsteg suddar: ett helt steg indrag
// i början av raden, annars ett tecken.
func EraseBack(before, unit string) int { return max(blankIndent(before, unit), 1) }

// CloseBlock är hur många tecken indrag som ska bort när en rad börjar
// med en parentes som stänger ett block.
func CloseBlock(before, unit string) int { return blankIndent(before, unit) }

// MatchBracket letar upp parentesen som hör ihop med den vid at, eller
// den strax före. Den räknar bara parenteser i raderna den får, och
// bryr sig inte om att en del kan stå i strängar.
func MatchBracket(lines []string, at Pos) (match Pos, ok bool) {
	if at.Line < 0 || at.Line >= len(lines) {
		return match, false
	}
	const open, shut = "([{", ")]}"
	text := make([][]rune, len(lines))
	for i, line := range lines {
		text[i] = []rune(line)
	}
	for _, col := range []int{at.Col, at.Col - 1} {
		if col < 0 || col >= len(text[at.Line]) {
			continue
		}
		own := text[at.Line][col]
		direction, other := 1, rune(0)
		if i := strings.IndexRune(open, own); i >= 0 {
			other = rune(shut[i])
		} else if i := strings.IndexRune(shut, own); i >= 0 {
			direction, other = -1, rune(open[i])
		} else {
			continue
		}
		depth := 0
		for line, c := at.Line, col; ; {
			for ; c >= 0 && c < len(text[line]); c += direction {
				switch text[line][c] {
				case own:
					depth++
				case other:
					depth--
				}
				if depth == 0 {
					return Pos{line, c}, true
				}
			}
			line += direction
			if line < 0 || line >= len(text) {
				return match, false
			}
			c = 0
			if direction < 0 {
				c = len(text[line]) - 1
			}
		}
	}
	return match, false
}
