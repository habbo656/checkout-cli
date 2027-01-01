package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// safeText escapes all characters in s that could affect a terminal or distort
// the display, so that they are visible instead of taking effect. This applies
// to control characters (including ESC, CR/LF, tab, DEL), C1 characters,
// non-printable Unicode characters (e.g. bidi control characters, U+2028) and
// invalid UTF-8. Affected characters appear in Go notation (`\x1b`, `\n`,
// `\u202e`, invalid bytes as `\xNN`), all others stay unchanged.
//
// Every text from external sources (config values, repo and branch names, error
// messages from git or APIs) must go through safeText before it is shown in the
// TUI. Escaping belongs only in the display; values that are processed further
// (paths, names for git) stay unchanged.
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
