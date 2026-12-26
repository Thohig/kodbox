// Package sanitize rensar text från användare innan den sparas eller visas,
// så att ingen kan skicka styrkoder till någon annans terminal.
package sanitize

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Line gör om text till en ofarlig rad: radbrytningar och tabbar blir
// mellanslag, styrtecken (ESC, C0, C1), osynliga formattecken som
// riktningsbyten och ogiltig UTF-8 tas bort. Resultatet är NFC-normaliserat
// och utan mellanslag i början och slutet.
func Line(s string) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteRune(' ')
		case r == unicode.ReplacementChar:
			// hoppa över
		case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Zl, unicode.Zp):
			// styrtecken, formattecken, privata tecken, rad- och styckeavskiljare
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(norm.NFC.String(b.String()))
}
