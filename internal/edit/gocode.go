package edit

import (
	"errors"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kontroll och formatering av Go. Gos egen tolk läser bara texten, så
// ingenting av den körs, och det behövs ingen container.

// goSize är den största text, i byte, som kontrolleras och formateras.
// Det görs medan de andra i dokumentet väntar.
const goSize = 300_000

var (
	// ErrSyntax är att koden inte går att formatera förrän felen är rättade.
	ErrSyntax = errors.New("koden har syntaxfel")
	// ErrNoFormat är att filen inte är Go, eller för stor.
	ErrNoFormat = errors.New("det går bara att formatera Go här, i filer upp till 300 kB")
)

// Problem är ett syntaxfel.
type Problem struct {
	Pos  Pos
	Text string
}

// IsGo säger om filen är Go-kod.
func IsGo(name string) bool { return fileType(name) == "go" }

// CanCheck säger om det finns en kodkontroll för filen.
func CanCheck(name string) bool { return IsGo(name) || IsPython(name) }

// Check ger syntaxfelen i texten, om filens språk har en kodkontroll.
func Check(name, text string) []Problem {
	switch {
	case IsGo(name):
		return CheckGo(text)
	case IsPython(name):
		return CheckPython(text)
	}
	return nil
}

// CheckGo ger syntaxfelen i texten, högst ett tiotal. Bara syntaxen
// kontrolleras, inte typer eller om namn finns.
func CheckGo(text string) (problems []Problem) {
	if strings.TrimSpace(text) == "" || len(text) > goSize {
		return nil // en ny fil är inte fel
	}
	defer func() {
		if recover() != nil {
			problems = nil
		}
	}()
	_, err := parser.ParseFile(token.NewFileSet(), "", text, parser.SkipObjectResolution)
	var list scanner.ErrorList
	if !errors.As(err, &list) {
		return nil
	}
	for _, e := range list {
		// Offset, inte Line: raden kan vara omskriven av ett //line-direktiv.
		before := text[:min(max(e.Pos.Offset, 0), len(text))]
		start := strings.LastIndexByte(before, '\n') + 1
		problems = append(problems, Problem{
			Pos:  Pos{strings.Count(before, "\n"), utf8.RuneCountInString(before[start:])},
			Text: e.Msg,
		})
	}
	return problems
}

// FormatGo formaterar som gofmt.
func FormatGo(text string) (formatted string, err error) {
	if len(text) > goSize {
		return text, ErrNoFormat
	}
	if strings.TrimSpace(text) == "" {
		return text, nil
	}
	defer func() {
		if recover() != nil {
			formatted, err = text, ErrSyntax
		}
	}()
	// format.Source godtar även lösryckta bitar av kod. En fil ska vara hel.
	if len(CheckGo(text)) > 0 {
		return text, ErrSyntax
	}
	out, err := format.Source([]byte(text))
	if err != nil {
		return text, ErrSyntax
	}
	return string(out), nil
}

// Problems ger syntaxfelen i dokumentet och versionen de gäller för.
// Kontrollen görs högst en gång per version, hur många som än tittar.
// name är filens namn, som avgör språket.
func (d *Doc) Problems(name string) ([]Problem, int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.checked || d.checkedVersion != d.version {
		d.problems, d.checkedVersion, d.checked = Check(name, d.text()), d.version, true
	}
	return d.problems, d.checkedVersion
}

// spaceChanges är hur många mellanrum Format ändrar vart för sig.
const spaceChanges = 2000

// splice är en ändring från en text till en annan.
type splice struct {
	pos, del int
	ins      []rune
}

// respace jämför två texter som bara skiljer sig i mellanrum och
// radbrytningar. ok är falskt om något annat skiljer, eller om det är
// för många ändringar för att göra dem en och en.
func respace(old, fresh []rune) (changes []splice, ok bool) {
	i, j := 0, 0
	for {
		a, b := i, j
		for i < len(old) && unicode.IsSpace(old[i]) {
			i++
		}
		for j < len(fresh) && unicode.IsSpace(fresh[j]) {
			j++
		}
		if c := narrow(old[a:i], fresh[b:j]); c.del > 0 || len(c.ins) > 0 {
			c.pos += a
			if changes = append(changes, c); len(changes) > spaceChanges {
				return nil, false
			}
		}
		if i == len(old) || j == len(fresh) {
			return changes, i == len(old) && j == len(fresh)
		}
		if old[i] != fresh[j] {
			return nil, false
		}
		i, j = i+1, j+1
	}
}

// narrow är skillnaden mellan två texter, utan det som är lika i början
// och slutet.
func narrow(old, fresh []rune) splice {
	n := min(len(old), len(fresh))
	head := 0
	for head < n && old[head] == fresh[head] {
		head++
	}
	tail := 0
	for tail < n-head && old[len(old)-1-tail] == fresh[len(fresh)-1-tail] {
		tail++
	}
	return splice{pos: head, del: len(old) - tail - head, ins: fresh[head : len(fresh)-tail]}
}

// Format formaterar dokumentet som gofmt, som ett enda steg att ångra.
// Bara det som skiljer ändras, så att allas markörer står kvar vid
// samma kod.
func (d *Doc) Format(session int64) (changed bool, err error) {
	err = d.edit(session, func(p *participant) error {
		text := d.text()
		formatted, err := FormatGo(text)
		if err != nil {
			return err
		}
		if formatted == text {
			return nil
		}
		old, fresh := []rune(text), []rune(formatted)
		if len(fresh) > MaxSize {
			return ErrTooLarge
		}
		changes, small := respace(old, fresh)
		stay := map[*participant]Pos{}
		if !small {
			// Importer har bytt plats, eller nästan varje rad ändras. Allt
			// emellan byts på en gång, och markörerna får stå på samma rad.
			changes = []splice{narrow(old, fresh)}
			for _, other := range d.parts {
				stay[other] = other.Pos
			}
		}
		p.begin(kindNone)
		// Nerifrån och upp, så att platserna högre upp fortfarande stämmer.
		for i := len(changes) - 1; i >= 0; i-- {
			c := changes[i]
			at := d.posAt(c.pos)
			if c.del > 0 {
				p.record(d.removeRange(p, at, d.posAt(c.pos+c.del), c.pos))
			}
			if len(c.ins) > 0 {
				inverse, _ := d.insertAt(p, at, c.pos, c.ins)
				p.record(inverse)
			}
		}
		for other, pos := range stay {
			other.Pos = d.clamp(pos)
		}
		p.wantCol = -1
		changed = true
		return nil
	})
	return changed, err
}
