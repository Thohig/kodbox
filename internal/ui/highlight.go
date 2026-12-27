package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	"kodbox/internal/sanitize"
)

// Kod färgas med samma sexton grundfärger som resten av gränssnittet,
// så att den följer användarens eget färgtema.
var (
	codeKeyword = lipgloss.NewStyle().Foreground(magenta)
	codeString  = lipgloss.NewStyle().Foreground(green)
	codeNumber  = lipgloss.NewStyle().Foreground(yellow)
	codeName    = lipgloss.NewStyle().Foreground(cyan)
	codeComment = styleDim
)

func codeStyle(t chroma.TokenType) (lipgloss.Style, bool) {
	switch {
	case t.InCategory(chroma.Comment):
		return codeComment, true
	case t.InCategory(chroma.Keyword):
		return codeKeyword, true
	case t.InCategory(chroma.LiteralString):
		return codeString, true
	case t.InCategory(chroma.LiteralNumber):
		return codeNumber, true
	case t == chroma.NameFunction, t == chroma.NameClass, t == chroma.NameTag, t == chroma.NameBuiltin, t == chroma.NameDecorator:
		return codeName, true
	}
	return lipgloss.Style{}, false
}

// highlight gör om en fil till färgade rader. Texten rensas först från
// styrkoder: en fil i ett arkiv är text från användare som allt annat.
// Känns språket inte igen, eller går något fel, blir raderna ofärgade.
func highlight(name, text string) (lines []string) {
	text = strings.TrimRight(sanitize.Code(text), "\n")
	plain := strings.Split(text, "\n")
	lexer := lexers.Match(name)
	if lexer == nil || len(text) > 300_000 {
		return plain
	}
	defer func() {
		if recover() != nil {
			lines = plain
		}
	}()
	iter, err := chroma.Coalesce(lexer).Tokenise(nil, text)
	if err != nil {
		return plain
	}
	for _, tokens := range chroma.SplitTokensIntoLines(iter.Tokens()) {
		var b strings.Builder
		for _, token := range tokens {
			value := strings.TrimRight(token.Value, "\n")
			if style, ok := codeStyle(token.Type); ok && value != "" {
				value = style.Render(value)
			}
			b.WriteString(value)
		}
		lines = append(lines, b.String())
	}
	if len(lines) != len(plain) {
		return plain // färgningen har tappat eller lagt till rader
	}
	return lines
}

// numbered sätter radnummer framför raderna.
func numbered(lines []string) []string {
	width := len(itoa(len(lines)))
	out := make([]string, len(lines))
	for i, line := range lines {
		number := itoa(i + 1)
		out[i] = styleDim.Render(strings.Repeat(" ", width-len(number))+number+" ") + line
	}
	return out
}

// colorDiff färgar en diff: tillagt grönt, borttaget rött.
func colorDiff(diff string) []string {
	lines := strings.Split(strings.TrimRight(sanitize.Code(diff), "\n"), "\n")
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"), strings.HasPrefix(line, "diff "):
			lines[i] = styleBold.Render(line)
		case strings.HasPrefix(line, "@@"):
			lines[i] = styleTitle.Render(line)
		case strings.HasPrefix(line, "+"):
			lines[i] = styleGood.Render(line)
		case strings.HasPrefix(line, "-"):
			lines[i] = styleError.Render(line)
		case strings.HasPrefix(line, "index "), strings.HasPrefix(line, "new file"), strings.HasPrefix(line, "deleted file"):
			lines[i] = styleDim.Render(line)
		}
	}
	return lines
}
