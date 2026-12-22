package safetext

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEscape(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"empty", "", ""},
		{"plain", `component go: PATH=/usr/bin; C:\x1b "quoted" ünïcode 日本 🙂`, `component go: PATH=/usr/bin; C:\x1b "quoted" ünïcode 日本 🙂`},
		{"C0", "a\x00b\x07c\x1b[31md\te\r\n", `a\x00b\x07c\x1b[31md\x09e\x0d\x0a`},
		{"DEL", "a\x7fb", `a\x7fb`},
		{"C1", "a\u0080b\u009b31m\u009f", `a\x80b\x9b31m\x9f`},
		{"first character after C1 stays", "a\u00a0b", "a\u00a0b"},
		{"bidirectional controls", "\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069", `\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069`},
		{"neighbors of the bidirectional controls stay", "\u200b\u200d\u2010\u202f\u2065\u206a", "\u200b\u200d\u2010\u202f\u2065\u206a"},
		{"invalid UTF-8", "a\xffb\x9bc\xc3", `a\xffb\x9bc\xc3`},
		{"a real replacement character stays", "a\ufffdb", "a\ufffdb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Escape(tt.in)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, got, Escape(got), "escaping twice changes nothing")
		})
	}
}

func TestEscapeLines(t *testing.T) {
	assert.Equal(t, "a\tb\n\\x1b[2Jc\n", EscapeLines("a\tb\n\x1b[2Jc\n"))
	assert.Equal(t, "a\nb\\x0dc\n", EscapeLines("a\r\nb\rc\n"), "a CR belongs to a line end only before an LF")
	assert.Equal(t, `\u202e`, EscapeLines("\u202e"))
	clean := "one\n\ttwo\n"
	assert.Equal(t, clean, EscapeLines(clean))
	assert.Equal(t, EscapeLines("x\x1b\ny"), EscapeLines(EscapeLines("x\x1b\ny")))
}

func TestEscapeAllocatesOnlyWhenNeeded(t *testing.T) {
	s := strings.Repeat("plain text ", 100)
	assert.Zero(t, testing.AllocsPerRun(10, func() { _ = Escape(s) }))
}
