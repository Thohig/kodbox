package edit

import (
	"strconv"
	"strings"
	"unicode"
)

// Snabb kontroll av Python, utan att starta Python. Den ser det som
// oftast blir fel medan man skriver: parenteser och citattecken som inte
// stängs, fel indrag, glömda kolon och = i stället för ==. Den ska
// aldrig klaga på kod som är rätt, så det den är osäker på släpper den
// igenom. Riktiga Python i en container ser resten.
//
// Precis som Python ger den bara det första felet, med Pythons egna ord.

// IsPython säger om filen är Python-kod.
func IsPython(name string) bool { return oneOf(fileType(name), "py pyw pyi") }

type pyToken struct {
	kind rune // 'n' namn, '0' tal, 's' sträng, 'o' annat
	text string
	at   int
}

type pyError struct {
	at   int
	text string
}

type pyScanner struct {
	src []rune
	at  int
}

// CheckPython ger det första syntaxfelet i texten, om kontrollen hittar
// något.
func CheckPython(text string) (problems []Problem) {
	if len(text) > goSize {
		return nil
	}
	s := &pyScanner{src: []rune(text)}
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		problems = nil
		if e, ok := r.(pyError); ok {
			before := s.src[:min(max(e.at, 0), len(s.src))]
			var p Problem
			for _, c := range before {
				if p.Pos.Col++; c == '\n' {
					p.Pos = Pos{p.Pos.Line + 1, 0}
				}
			}
			p.Text = e.text
			problems = []Problem{p}
		}
	}()
	s.file()
	return nil
}

func (s *pyScanner) fail(at int, text string) { panic(pyError{at, text}) }

func (s *pyScanner) peek(ahead int) rune {
	if s.at+ahead < len(s.src) {
		return s.src[s.at+ahead]
	}
	return 0
}

func (s *pyScanner) lineOf(at int) int {
	n := 1
	for _, c := range s.src[:at] {
		if c == '\n' {
			n++
		}
	}
	return n
}

// file går igenom filen en logisk rad i taget: en rad med parenteser
// som fortsätter på nästa räknas som en.
func (s *pyScanner) file() {
	type indent struct{ wide, narrow int }
	stack := []indent{{}}
	opener, openerAt := "", 0 // raden före öppnade ett block
	for s.at < len(s.src) {
		var in indent
		start := s.at
	spaces:
		for ; s.at < len(s.src); s.at++ {
			switch s.src[s.at] {
			case ' ':
				in.wide++
				in.narrow++
			case '\t':
				in.wide = in.wide/8*8 + 8
				in.narrow++
			case '\f':
				in = indent{}
			default:
				break spaces
			}
		}
		if c := s.peek(0); c == 0 || c == '\n' || c == '\r' || c == '#' {
			s.skipLine() // en tom rad har inget indrag
			continue
		}
		if s.peek(0) == '\\' {
			// En rad som bara är en fortsättning: ovanligt, och indraget
			// räknas på ett särskilt sätt. Då kontrolleras inte mer.
			return
		}
		first := s.at
		top := stack[len(stack)-1]
		switch {
		case in.wide > top.wide:
			if in.narrow <= top.narrow {
				s.fail(start, "inconsistent use of tabs and spaces in indentation")
			}
			if opener == "" {
				s.fail(first, "unexpected indent")
			}
			stack = append(stack, in)
		case opener != "":
			s.fail(first, "expected an indented block after "+opener+" on line "+strconv.Itoa(s.lineOf(openerAt)))
		default:
			for in.wide < stack[len(stack)-1].wide {
				stack = stack[:len(stack)-1]
			}
			if now := stack[len(stack)-1]; in.wide != now.wide {
				s.fail(first, "unindent does not match any outer indentation level")
			} else if in.narrow != now.narrow {
				s.fail(start, "inconsistent use of tabs and spaces in indentation")
			}
		}
		tokens := s.logicalLine()
		opener, openerAt = s.statement(tokens), first
	}
	if opener != "" {
		s.fail(len(s.src), "expected an indented block after "+opener+" on line "+strconv.Itoa(s.lineOf(openerAt)))
	}
}

func (s *pyScanner) skipLine() {
	for s.at < len(s.src) && s.src[s.at] != '\n' {
		s.at++
	}
	s.at++
}

var pyPairs = map[rune]rune{')': '(', ']': '[', '}': '{'}

// logicalLine läser till radens slut och ger det som står utanför alla
// parenteser.
func (s *pyScanner) logicalLine() (tokens []pyToken) {
	type bracket struct {
		char rune
		at   int
	}
	var open []bracket
	add := func(t pyToken) {
		if len(open) == 0 {
			tokens = append(tokens, t)
		}
	}
	for s.at < len(s.src) {
		c, at := s.src[s.at], s.at
		switch {
		case c == '\n':
			s.at++
			if len(open) == 0 {
				return tokens
			}
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			s.at++
		case c == '#':
			for s.at < len(s.src) && s.src[s.at] != '\n' {
				s.at++
			}
		case c == '\\':
			s.at++
			if s.peek(0) == '\r' {
				s.at++
			}
			if s.at < len(s.src) && s.src[s.at] != '\n' {
				s.fail(at, "unexpected character after line continuation character")
			}
			s.at++
		case c == '"' || c == '\'':
			s.text("")
			add(pyToken{'s', "", at})
		case c == '_' || unicode.IsLetter(c):
			for s.at < len(s.src) && (isWord(s.src[s.at]) || unicode.IsMark(s.src[s.at])) {
				s.at++
			}
			word := string(s.src[at:s.at])
			if q := s.peek(0); (q == '"' || q == '\'') && len(word) <= 2 && strings.Trim(strings.ToLower(word), "rbuft") == "" {
				s.text(strings.ToLower(word))
				add(pyToken{'s', "", at})
				continue
			}
			add(pyToken{'n', word, at})
		case unicode.IsDigit(c):
			for s.at < len(s.src) && (isWord(s.src[s.at]) || s.src[s.at] == '.') {
				s.at++
			}
			add(pyToken{'0', "", at})
		case c == '(' || c == '[' || c == '{':
			add(pyToken{'o', string(c), at})
			open = append(open, bracket{c, at})
			s.at++
		case c == ')' || c == ']' || c == '}':
			if len(open) == 0 {
				s.fail(at, "unmatched '"+string(c)+"'")
			}
			last := open[len(open)-1]
			if last.char != pyPairs[c] {
				text := "closing parenthesis '" + string(c) + "' does not match opening parenthesis '" + string(last.char) + "'"
				if line := s.lineOf(last.at); line != s.lineOf(at) {
					text += " on line " + strconv.Itoa(line)
				}
				s.fail(at, text)
			}
			open = open[:len(open)-1]
			s.at++
		case c == '$' || c == '?' || c == '!' && s.peek(1) != '=':
			s.fail(at, "invalid syntax")
		case strings.ContainsRune("“”‘’´…–", c):
			s.fail(at, "invalid character '"+string(c)+"'")
		default:
			op := string(c)
			switch next := s.peek(1); {
			case next == '=' && strings.ContainsRune(":=!<>+-*/%&|^@", c):
				op += "="
			case c == '-' && next == '>':
				op += ">"
			}
			s.at += len([]rune(op))
			add(pyToken{'o', op, at})
		}
	}
	if len(open) > 0 {
		last := open[len(open)-1]
		s.fail(last.at, "'"+string(last.char)+"' was never closed")
	}
	return tokens
}

// text läser en sträng som börjar med citattecknet på platsen.
func (s *pyScanner) text(prefix string) {
	at, quote := s.at, s.src[s.at]
	formatted := strings.ContainsAny(prefix, "ft")
	triple := s.peek(1) == quote && s.peek(2) == quote
	if triple {
		s.at += 2
	}
	s.at++
	for s.at < len(s.src) {
		switch c := s.src[s.at]; {
		case c == '\\':
			s.at += 2
			if s.at <= len(s.src) && s.src[s.at-1] == '\r' && s.peek(0) == '\n' {
				s.at++
			}
		case c == '\n' && !triple:
			s.fail(at, "unterminated string literal")
		case c == quote && !triple:
			s.at++
			return
		case c == quote && s.peek(1) == quote && s.peek(2) == quote:
			s.at += 3
			return
		case formatted && c == '{' && s.peek(1) == '{':
			s.at += 2
		case formatted && c == '{':
			s.field(at, quote, triple)
		default:
			s.at++
		}
	}
	if triple {
		s.fail(at, "unterminated triple-quoted string literal")
	}
	s.fail(at, "unterminated string literal")
}

// field läser {...} i en f-sträng. Där inne får det stå strängar med
// samma citattecken, från och med Python 3.12.
func (s *pyScanner) field(start int, quote rune, triple bool) {
	s.at++
	depth := 0
	for s.at < len(s.src) {
		switch c := s.src[s.at]; {
		case c == '#': // en kommentar, tillåten från och med Python 3.12
			for s.at < len(s.src) && s.src[s.at] != '\n' {
				s.at++
			}
		case c == '"' || c == '\'':
			prefix := ""
			for i := s.at - 1; i > start && unicode.IsLetter(s.src[i]) && len(prefix) < 2; i-- {
				prefix = strings.ToLower(string(s.src[i])) + prefix
			}
			s.text(prefix)
		case c == '(' || c == '[' || c == '{':
			depth++
			s.at++
		case (c == ')' || c == ']') && depth > 0:
			depth--
			s.at++
		case c == '}':
			s.at++
			if depth == 0 {
				return
			}
			depth--
		case c == ':' && depth == 0:
			// Formatet efter kolon är text, där {} får stå igen.
			s.at++
			for s.at < len(s.src) {
				switch f := s.src[s.at]; {
				case f == '}':
					s.at++
					return
				case f == '{':
					s.field(start, quote, triple)
				case f == '\n' && !triple, f == quote && !triple:
					s.fail(start, "f-string: expecting '}'")
				default:
					s.at++
				}
			}
		default:
			s.at++
		}
	}
	s.fail(start, "unterminated string literal")
}

// pyBlocks är orden som börjar en sats med ett block, och vad Python
// kallar dem.
var pyBlocks = map[string]string{
	"if": "'if' statement", "elif": "'elif' statement", "else": "'else' statement",
	"for": "'for' statement", "while": "'while' statement", "with": "'with' statement",
	"try": "'try' statement", "except": "'except' statement", "finally": "'finally' statement",
	"def": "function definition", "class": "class definition",
}

const pyKeywords = "False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield"

// statement kontrollerar en logisk rad. Svaret är vad raden kallas om
// nästa rad måste vara indragen.
func (s *pyScanner) statement(tokens []pyToken) (opener string) {
	if len(tokens) == 0 {
		return ""
	}
	first, last := tokens[0], tokens[len(tokens)-1]
	word := first.text
	if word == "async" && len(tokens) > 1 {
		word = tokens[1].text
	}
	name, block := pyBlocks[word]
	block = block && first.kind == 'n'
	if !block {
		if first.kind == 'n' && word == "print" && len(tokens) > 1 {
			next := tokens[1]
			if next.kind == 's' || next.kind == '0' || next.kind == 'n' && !oneOf(next.text, pyKeywords) {
				s.fail(first.at, "Missing parentheses in call to 'print'. Did you mean print(...)?")
			}
		}
		if last.kind == 'o' && last.text == ":" {
			switch word {
			case "match", "case":
				return "'" + word + "' statement"
			}
			s.fail(first.at, "invalid syntax")
		}
		return ""
	}
	// Ett kolon som hör till en lambda avslutar inte raden.
	lambdas, colon, hadLambda := 0, -1, false
	for i, t := range tokens {
		switch {
		case t.kind == 'n' && t.text == "lambda":
			lambdas++
			hadLambda = true
		case t.kind == 'o' && t.text == ":" && lambdas > 0:
			lambdas--
		case t.kind == 'o' && t.text == ":":
			colon = i
		case t.kind == 'o' && t.text == "=" && !hadLambda && oneOf(word, "if elif while"):
			s.fail(t.at, "invalid syntax. Maybe you meant '==' or ':=' instead of '='?")
		}
		if colon >= 0 {
			break
		}
	}
	if colon < 0 {
		end := s.at
		for end > 0 && (end > len(s.src) || unicode.IsSpace(s.src[end-1])) {
			end--
		}
		if last.kind == 'n' || last.kind == 'o' && last.text != "(" && last.text != "[" && last.text != "{" {
			end = last.at + len([]rune(last.text))
		}
		s.fail(end, "expected ':'")
	}
	if colon == len(tokens)-1 {
		return name
	}
	return ""
}
