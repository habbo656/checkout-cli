package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// safeText maskiert alle Zeichen in s, die ein Terminal beeinflussen oder die
// Anzeige verfälschen könnten, damit sie sichtbar statt wirksam sind. Das
// betrifft Steuerzeichen (inkl. ESC, CR/LF, Tab, DEL), C1-Zeichen,
// nicht druckbare Unicode-Zeichen (z. B. Bidi-Steuerzeichen, U+2028) und
// ungültiges UTF-8. Betroffene Zeichen erscheinen in Go-Schreibweise
// (`\x1b`, `\n`, `\u202e`, ungültige Bytes als `\xNN`), alle anderen bleiben
// unverändert.
//
// Jeder Text aus externen Quellen (Config-Werte, Repo- und Branch-Namen,
// Fehlermeldungen von git oder APIs) muss vor der Ausgabe in der TUI durch
// safeText laufen. Die Maskierung gehört nur in die Anzeige; Werte, die
// weiterverarbeitet werden (Pfade, Namen für git), bleiben unverändert.
func safeText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case !unicode.IsPrint(r):
			q := strconv.QuoteRune(r)
			b.WriteString(q[1 : len(q)-1])
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}
