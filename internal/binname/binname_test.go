package binname

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValid(t *testing.T) {
	for _, b := range []string{"go", "g++", "python3.12", "clang-format", "_x", ".hidden", "...", "-v"} {
		assert.True(t, Valid(b), "%q", b)
	}
	for _, b := range []string{"", ".", "..", "a b", "a\tb", "a\nb", "go\n", "a\x00b", "a/b", "/bin/sh", "$x", "a;b", "a'b", "ä"} {
		assert.False(t, Valid(b), "%q", b)
	}
}
