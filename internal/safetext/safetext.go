// Package safetext makes text from a base image, a build or an archive safe
// to print: control characters, which could move the cursor, change the
// title or reorder what a reader sees, become a visible escaped form.
package safetext

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Escape replaces every control character in s: C0 (with tab and line
// ends), DEL, C1 and the Unicode bidirectional controls. Values below 256
// become \xNN, others \uNNNN, and a byte that is no valid UTF-8 becomes
// \xNN. Backslashes stay as they are, so escaping twice changes nothing.
func Escape(s string) string { return escape(s, false) }

// EscapeLines is Escape for text of several lines: tabs and line ends stay.
// CR LF becomes LF.
func EscapeLines(s string) string { return escape(s, true) }

func escape(s string, lines bool) string {
	unsafe := func(r rune) bool {
		return r == utf8.RuneError || control(r) && (!lines || r != '\t' && r != '\n')
	}
	if strings.IndexFunc(s, unsafe) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case lines && (r == '\t' || r == '\n'):
			b.WriteByte(s[i])
		case lines && r == '\r' && i+1 < len(s) && s[i+1] == '\n':
			// Part of the line end.
		case !control(r):
			b.WriteString(s[i : i+n])
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
		i += n
	}
	return b.String()
}

// control reports C0, DEL, C1 and the bidirectional controls.
func control(r rune) bool {
	switch {
	case r < 0x20, r >= 0x7f && r <= 0x9f:
		return true
	case r == 0x061c, r == 0x200e, r == 0x200f:
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
