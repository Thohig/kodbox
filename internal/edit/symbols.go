package edit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Hjälp för att hitta i koden: funktioner och typer i en fil, ord att
// fylla i, och platser i en utskrift. Allt bygger på namnen i texten,
// inte på full förståelse av språket.

// Symbol är något som definieras i en fil.
type Symbol struct {
	Pos  Pos
	Name string
	Text string // raden den står på
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

const name = `([\p{L}_$][\p{L}\p{N}_$]*)`

// definitions är hur definitioner ser ut i olika språk. Namnet är den
// sista gruppen som träffar.
var definitions = []struct {
	kinds    string
	patterns []*regexp.Regexp
}{
	{"go", compile(`^func\s+(?:\([^)]*\)\s*)?`+name, `^(?:type|var|const)\s+`+name)},
	{"py", compile(`^\s*(?:async\s+)?(?:def|class)\s+`+name, `^([A-Z][A-Z0-9_]+)\s*=`)},
	{"js jsx mjs cjs ts tsx vue", compile(
		`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:abstract\s+)?(?:function\*?|class|interface|enum|type|namespace)\s+`+name,
		`^(?:export\s+)?(?:const|let|var)\s+`+name)},
	{"rs", compile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:unsafe\s+)?(?:fn|struct|enum|trait|type|mod|const|static)\s+(?:mut\s+)?` + name)},
	{"rb", compile(`^\s*(?:def|class|module)\s+(?:self\.)?` + name)},
	{"java cs kt kts scala swift php dart", compile(
		`^\s*(?:[a-z]+\s+)*(?:class|interface|enum|struct|record|object|trait|protocol|fun|func|def|function)\s+` + name)},
	{"c h cc cpp hpp", compile(`^(?:typedef\s+)?(?:struct|enum|class|union)\s+`+name+`\s*\{?$`, `^#define\s+`+name,
		`^[A-Za-z_][\w\s\*&:<>,]*?[\s\*&]`+name+`\s*\([^;]*$`)},
	{"sh bash zsh", compile(`^\s*(?:function\s+)?`+name+`\s*\(\)`, `^\s*function\s+`+name)},
	{"lua", compile(`^\s*(?:local\s+)?function\s+(?:[\w.:]*[.:])?` + name)},
	{"sql", compile(`(?i)^\s*create\s+(?:or\s+replace\s+)?(?:table|view|function|procedure|trigger|index)\s+(?:if\s+not\s+exists\s+)?` + name)},
	{"md markdown", compile(`^#{1,6}\s+(.+)$`)},
	{"makefile mk", compile(`^([\w.-]+)\s*:(?:[^=]|$)`)},
}

func compile(patterns ...string) (list []*regexp.Regexp) {
	for _, p := range patterns {
		list = append(list, regexp.MustCompile(p))
	}
	return list
}

// Symbols ger det som definieras i filen, i den ordning det står.
// supported är falskt om filtypen är okänd.
func Symbols(file, text string) (symbols []Symbol, supported bool) {
	lines := strings.Split(text, "\n")
	kind := fileType(file)
	if kind == "go" && len(text) <= goSize {
		if list, ok := goSymbols(text, lines); ok {
			return list, true
		}
	}
	for _, d := range definitions {
		if !oneOf(kind, d.kinds) {
			continue
		}
		for i, line := range lines {
			if len(line) > 1000 {
				continue
			}
			for _, p := range d.patterns {
				if m := p.FindStringSubmatchIndex(line); m != nil {
					symbols = append(symbols, Symbol{Pos{i, utf8.RuneCountInString(line[:m[2]])}, line[m[2]:m[3]], line})
					break
				}
			}
		}
		return symbols, true
	}
	return nil, false
}

// goSymbols använder Gos egen tolk, som även ser grupper av konstanter
// och typer. Det går bara när koden är hel.
func goSymbols(text string, lines []string) (symbols []Symbol, ok bool) {
	defer func() {
		if recover() != nil {
			symbols, ok = nil, false
		}
	}()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", text, parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	add := func(id *ast.Ident) {
		if id == nil || id.Name == "_" {
			return
		}
		at := fset.PositionFor(id.Pos(), false)
		line := lines[at.Line-1]
		symbols = append(symbols, Symbol{Pos{at.Line - 1, utf8.RuneCountInString(line[:at.Column-1])}, id.Name, line})
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			add(d.Name)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					add(s.Name)
				case *ast.ValueSpec:
					for _, id := range s.Names {
						add(id)
					}
				}
			}
		}
	}
	return symbols, true
}

// WordAt är ordet markören står i eller precis efter.
func WordAt(line string, col int) string {
	runes := []rune(line)
	col = min(max(col, 0), len(runes))
	from, to := col, col
	for from > 0 && isWord(runes[from-1]) {
		from--
	}
	for to < len(runes) && isWord(runes[to]) {
		to++
	}
	return string(runes[from:to])
}

// Prefix är början av ordet som skrivs vid markören, om markören står i
// slutet av det.
func Prefix(line string, col int) string {
	runes := []rune(line)
	col = min(max(col, 0), len(runes))
	if col < len(runes) && isWord(runes[col]) {
		return ""
	}
	word := WordAt(line, col)
	if word == "" || unicode.IsDigit([]rune(word)[0]) {
		return ""
	}
	return word
}

const goWords = "break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var " +
	"append any bool byte cap clear close complex64 complex128 copy delete error false float32 float64 imag int int8 int16 int32 int64 iota len make max min new nil panic print println real recover rune string true uint uint8 uint16 uint32 uint64 uintptr"

const pyWords = "False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield " +
	"abs all any bool bytes dict enumerate filter float format input int isinstance len list map max min open print range repr reversed round self set sorted str sum super tuple type zip"

// hasPrefix jämför utan att skilja på stora och små bokstäver, om inte
// prefix har någon stor.
func hasPrefix(word, prefix string) bool {
	if strings.HasPrefix(word, prefix) {
		return true
	}
	return strings.IndexFunc(prefix, unicode.IsUpper) < 0 && strings.HasPrefix(strings.ToLower(word), prefix)
}

// Complete föreslår ord som börjar på prefix: först de i den egna
// texten, närmast raden line först, sedan språkets egna ord och sist de
// i others.
func Complete(file, prefix, text string, line int, others []string, limit int) (words []string) {
	if prefix == "" {
		return nil
	}
	seen := map[string]bool{prefix: true}
	each := func(text string, found func(word string)) {
		start := -1
		for i, r := range text {
			if isWord(r) {
				if start < 0 {
					start = i
				}
			} else if start >= 0 {
				found(text[start:i])
				start = -1
			}
		}
		if start >= 0 {
			found(text[start:])
		}
	}
	add := func(word string) {
		if !seen[word] && len(word) > len(prefix) && hasPrefix(word, prefix) {
			seen[word] = true
			words = append(words, word)
		}
	}
	nearest := map[string]int{}
	for i, row := range strings.Split(text, "\n") {
		each(row, func(word string) {
			if !hasPrefix(word, prefix) || len(word) <= len(prefix) {
				return
			}
			distance := max(i-line, line-i)
			if best, ok := nearest[word]; !ok || distance < best {
				nearest[word] = distance
			}
		})
	}
	own := make([]string, 0, len(nearest))
	for word := range nearest {
		own = append(own, word)
	}
	slices.SortFunc(own, func(a, b string) int {
		if nearest[a] != nearest[b] {
			return nearest[a] - nearest[b]
		}
		return strings.Compare(a, b)
	})
	for _, word := range own {
		add(word)
	}
	switch fileType(file) {
	case "go":
		each(goWords, add)
	case "py":
		each(pyWords, add)
	}
	mark := len(words)
	for _, other := range others {
		each(other, add)
	}
	slices.Sort(words[mark:])
	return words[:min(len(words), limit)]
}

// SameType säger om två filer är av samma slag.
func SameType(a, b string) bool { return fileType(a) == fileType(b) }

// Location är en plats som nämns i en utskrift.
type Location struct {
	Path string
	Pos  Pos
	Row  int // raden i utskriften, från noll
}

var (
	colonPlace  = regexp.MustCompile(`([\p{L}\p{N}_./+-]+\.[A-Za-z]\w*):(\d{1,7})(?::(\d{1,5}))?`)
	pythonPlace = regexp.MustCompile(`File "([^"]+)", line (\d{1,7})()`)
)

// Locations letar upp platser som main.go:12:5 i en utskrift. paths är
// projektets filer: det som inte går att para ihop med exakt en av dem
// hoppas över. current är den fil som väljs om flera heter likadant.
func Locations(output, current string, paths []string) (found []Location) {
	seen := map[Location]bool{}
	for row, line := range strings.Split(output, "\n") {
		if len(line) > 4000 {
			continue
		}
		for _, p := range []*regexp.Regexp{colonPlace, pythonPlace} {
			for _, m := range p.FindAllStringSubmatch(line, 5) {
				file, ok := resolve(m[1], current, paths)
				if !ok {
					continue
				}
				at := Location{Path: file, Pos: Pos{number(m[2]) - 1, max(number(m[3])-1, 0)}}
				if at.Pos.Line < 0 || seen[at] {
					continue
				}
				seen[at] = true
				at.Row = row
				if found = append(found, at); len(found) == 100 {
					return found
				}
			}
		}
	}
	return found
}

func number(s string) (n int) {
	for _, r := range s {
		n = n*10 + int(r-'0')
	}
	return n
}

func resolve(file, current string, paths []string) (string, bool) {
	file = strings.TrimPrefix(file, "/work/")
	if path.IsAbs(file) {
		return "", false // något i systemet, inte i projektet
	}
	file = path.Clean(file)
	if slices.Contains(paths, file) && strings.Contains(file, "/") {
		return file, true
	}
	if path.Base(current) == path.Base(file) && strings.HasSuffix("/"+current, "/"+file) {
		return current, true
	}
	if slices.Contains(paths, file) {
		return file, true
	}
	match := ""
	for _, p := range paths {
		if strings.HasSuffix(p, "/"+file) {
			if match != "" {
				return "", false
			}
			match = p
		}
	}
	return match, match != ""
}
