package mail

import (
	"strings"

	"golang.org/x/net/html"
)

// htmlToText gör ett HTML-brev till vanlig text. Inget hämtas från
// nätet: bilder och spårningspixlar blir aldrig mer än text. Länkar
// visas med sin adress, så att man ser vart de leder.
func htmlToText(source string) string {
	z := html.NewTokenizer(strings.NewReader(source))
	var b strings.Builder
	skip := 0 // djupet i element vars innehåll inte ska visas
	href := ""
	linkStart := 0
	block := map[string]bool{"p": true, "div": true, "br": true, "tr": true, "li": true, "h1": true, "h2": true,
		"h3": true, "h4": true, "h5": true, "h6": true, "table": true, "ul": true, "ol": true, "blockquote": true, "hr": true, "pre": true}
	hidden := map[string]bool{"script": true, "style": true, "head": true, "title": true, "noscript": true, "template": true}
	for {
		switch z.Next() {
		case html.ErrorToken:
			return tidy(b.String(), true)
		case html.TextToken:
			if text := string(z.Text()); skip == 0 && text != "" {
				// Mellanrum i kanterna betyder något mellan element:
				// "till <b>halva</b> priset".
				if strings.TrimLeft(text, " \t\r\n") != text {
					b.WriteByte(' ')
				}
				b.WriteString(strings.Join(strings.Fields(text), " "))
				if strings.TrimRight(text, " \t\r\n") != text {
					b.WriteByte(' ')
				}
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			tag := string(name)
			if hidden[tag] {
				skip++
				continue
			}
			if block[tag] {
				b.WriteByte('\n')
			}
			if tag == "li" {
				b.WriteString("• ")
			}
			if tag == "a" {
				href, linkStart = "", b.Len()
				for hasAttr {
					var key, val []byte
					key, val, hasAttr = z.TagAttr()
					if string(key) == "href" {
						href = strings.TrimSpace(string(val))
					}
				}
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if hidden[tag] {
				skip = max(skip-1, 0)
				continue
			}
			if tag == "a" && skip == 0 && (strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://")) {
				// Visa adressen om den inte redan är länkens text.
				if text := strings.TrimSpace(b.String()[min(linkStart, b.Len()):]); text != href {
					b.WriteString(" <" + href + ">")
				}
				href = ""
			}
			if block[tag] {
				b.WriteByte('\n')
			}
		}
	}
}

// tidy tar bort mellanslag i radslut och fler än en tomrad i följd.
// collapse slår också ihop mellanslag inne i raderna, som i HTML.
func tidy(text string, collapse bool) string {
	var out []string
	blank := 0
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line = strings.TrimRight(strings.ReplaceAll(line, "\u00a0", " "), " \t")
		if collapse {
			line = strings.Join(strings.Fields(line), " ")
		}
		if line == "" {
			if blank++; blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
