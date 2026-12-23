package redact

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLineWriter(t *testing.T) {
	const block = "-----BEGIN RSA PRIVATE KEY-----\nMIIfakefakefake\n-----END RSA PRIVATE KEY-----"
	const oneLine = `-----BEGIN PRIVATE KEY-----\nMIIfake\n-----END PRIVATE KEY-----`
	long := strings.Repeat("x", maxLine)
	tests := []struct {
		name   string
		writes []string
		// open is what the target holds before Close, closed after it.
		open, closed string
	}{
		{name: "line ends", writes: []string{"a\nb\rc\r\nd\n\ne\n"}, open: "a\nb\nc\nd\n\ne\n", closed: "a\nb\nc\nd\n\ne\n"},
		{name: "a split CR LF is one line end", writes: []string{"a\r", "\nb\n"}, open: "a\nb\n", closed: "a\nb\n"},
		{name: "missing last line end", writes: []string{"a\nb"}, open: "a\n", closed: "a\nb\n"},
		{name: "nothing", closed: ""},
		{name: "credential split over two writes", writes: []string{"token ghp_xxxx", strings.Repeat("x", 32) + " end\n"},
			open: "token ${SANDCAST_SECRET_1} end\n", closed: "token ${SANDCAST_SECRET_1} end\n"},
		{name: "credential in the unfinished last line", writes: []string{"token " + fakeGitHub}, open: "", closed: "token ${SANDCAST_SECRET_1}\n"},
		{name: "the same secret keeps its number", writes: []string{fakeGitHub + "\n" + fakeGitLab + "\n" + fakeGitHub + "\n"},
			open: "${SANDCAST_SECRET_1}\n${SANDCAST_SECRET_2}\n${SANDCAST_SECRET_1}\n", closed: "${SANDCAST_SECRET_1}\n${SANDCAST_SECRET_2}\n${SANDCAST_SECRET_1}\n"},
		{name: "key block", writes: []string{"before\nkey: " + block + " tail\nafter\n"},
			open: "before\nkey: ${SANDCAST_SECRET_1} tail\nafter\n", closed: "before\nkey: ${SANDCAST_SECRET_1} tail\nafter\n"},
		{name: "key block with CR LF", writes: []string{strings.ReplaceAll(block, "\n", "\r\n") + "\r\n"}, open: "${SANDCAST_SECRET_1}\n", closed: "${SANDCAST_SECRET_1}\n"},
		{name: "two key blocks sharing a line", writes: []string{block + block + "\nafter\n"},
			open: "${SANDCAST_SECRET_1}${SANDCAST_SECRET_1}\nafter\n", closed: "${SANDCAST_SECRET_1}${SANDCAST_SECRET_1}\nafter\n"},
		{name: "key block on one line", writes: []string{`{"k":"` + oneLine + `"} tail` + "\nafter\n"},
			open: `{"k":"${SANDCAST_SECRET_1}"} tail` + "\nafter\n", closed: `{"k":"${SANDCAST_SECRET_1}"} tail` + "\nafter\n"},
		{name: "a second key block starts behind one on the same line", writes: []string{oneLine + " -----BEGIN PRIVATE KEY-----\nMIIother\n-----END PRIVATE KEY----- s\nafter\n"},
			open: "${SANDCAST_SECRET_1} ${SANDCAST_SECRET_2} s\nafter\n", closed: "${SANDCAST_SECRET_1} ${SANDCAST_SECRET_2} s\nafter\n"},
		{name: "unfinished key block", writes: []string{"a\nkey: -----BEGIN PRIVATE KEY-----\nMIIfake\nMIIfake"}, open: "a\n", closed: "a\nkey: ${SANDCAST_SECRET_1}\n"},
		{name: "key block above the limit", writes: []string{"p -----BEGIN PRIVATE KEY-----\n", strings.Repeat(strings.Repeat("k", 63)+"\n", maxLine/64+1), "more\n-----END PRIVATE KEY----- s\nafter\n"},
			open: "p ${SANDCAST_SECRET_1} s\nafter\n", closed: "p ${SANDCAST_SECRET_1} s\nafter\n"},
		{name: "unfinished key block above the limit", writes: []string{"-----BEGIN PRIVATE KEY-----\n", strings.Repeat(strings.Repeat("k", 63)+"\n", maxLine/64+1), "more\n"},
			open: "", closed: "${SANDCAST_SECRET_1}\n"},
		{name: "a line at the limit stays", writes: []string{long + "\n"}, open: long + "\n", closed: long + "\n"},
		{name: "a line above the limit is left out", writes: []string{long, "y" + fakeGitHub + "\nnext\n"},
			open:   fmt.Sprintf("[sandcast: line of %d bytes left out]\nnext\n", maxLine+1+len(fakeGitHub)),
			closed: fmt.Sprintf("[sandcast: line of %d bytes left out]\nnext\n", maxLine+1+len(fakeGitHub))},
		{name: "an unfinished line above the limit", writes: []string{long + "y"}, open: "", closed: fmt.Sprintf("[sandcast: line of %d bytes left out]\n", maxLine+1)},
		{name: "a key block that starts in a line above the limit", writes: []string{long + "y -----BEGIN PRIV", "ATE KEY-----\nMIIfake\n-----END PRIVATE KEY-----\nafter\n"},
			open:   fmt.Sprintf("[sandcast: line of %d bytes left out]\n${SANDCAST_SECRET_1}\nafter\n", maxLine+29),
			closed: fmt.Sprintf("[sandcast: line of %d bytes left out]\n${SANDCAST_SECRET_1}\nafter\n", maxLine+29)},
		{name: "a key block that ends in a line above the limit", writes: []string{"-----BEGIN PRIVATE KEY-----\n" + long + "-----END PRIVATE KEY-----\nafter\n"},
			open:   fmt.Sprintf("${SANDCAST_SECRET_1}\n[sandcast: line of %d bytes left out]\nafter\n", maxLine+25),
			closed: fmt.Sprintf("${SANDCAST_SECRET_1}\n[sandcast: line of %d bytes left out]\nafter\n", maxLine+25)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			w := NewLineWriter(NewReplacer(1), &out)
			for _, s := range tt.writes {
				n, err := w.Write([]byte(s))
				require.NoError(t, err)
				assert.Equal(t, len(s), n)
				assert.NotContains(t, out.String(), "MII", "no part of a key is ever written")
				assert.NotContains(t, out.String(), "ghp_", "no part of a token is ever written")
			}
			assertText(t, tt.open, out.String(), "before Close")
			require.NoError(t, w.Close())
			assertText(t, tt.closed, out.String(), "after Close")
			require.NoError(t, w.Close(), "Close twice is harmless")
			assertText(t, tt.closed, out.String(), "after the second Close")
		})
	}
}

// assertText compares without printing a megabyte on failure.
func assertText(t *testing.T, want, got, msg string) {
	t.Helper()
	if want != got {
		cut := func(s string) string {
			if len(s) > 300 {
				return fmt.Sprintf("%q ... %q (%d bytes)", s[:150], s[len(s)-150:], len(s))
			}
			return fmt.Sprintf("%q", s)
		}
		t.Errorf("%s: want %s\ngot %s", msg, cut(want), cut(got))
	}
}

// TestLineWriterByteByByte checks that the result does not depend on how the
// output is cut into writes.
func TestLineWriterByteByByte(t *testing.T) {
	in := "Copying blob\r 10%\r 20%\r\nAuthorization: Bearer " + fakeBearer + "\n" + fakePEM + "\ndone"
	var whole, single strings.Builder
	w := NewLineWriter(NewReplacer(1), &whole)
	_, _ = w.Write([]byte(in))
	require.NoError(t, w.Close())
	w = NewLineWriter(NewReplacer(1), &single)
	for i := range len(in) {
		_, _ = w.Write([]byte{in[i]})
	}
	require.NoError(t, w.Close())
	assert.Equal(t, "Copying blob\n 10%\n 20%\nAuthorization: Bearer ${SANDCAST_SECRET_1}\n${SANDCAST_SECRET_2}\ndone\n", whole.String())
	assert.Equal(t, whole.String(), single.String())
}

func TestTail(t *testing.T) {
	assert.Empty(t, Tail(""))
	assert.Equal(t, []string{"2", "3", "4", "5", "denied"}, Tail("1\n2\n3\n\n4\n5\r\ndenied"), "the last five lines with text")
	assert.Equal(t, []string{strings.Repeat("x", tailLineLen) + "..."}, Tail(strings.Repeat("x", tailLineLen+1)))
}

type failingWriter struct {
	fail bool
	got  []string
}

func (f *failingWriter) Write(p []byte) (int, error) {
	f.got = append(f.got, string(p))
	if f.fail {
		return 0, errors.New("no space left on device")
	}
	return len(p), nil
}

func TestLineWriterFailingTarget(t *testing.T) {
	f := &failingWriter{}
	w := NewLineWriter(NewReplacer(1), f)
	_, err := w.Write([]byte("one\n"))
	require.NoError(t, err)
	f.fail = true
	n, err := w.Write([]byte("two\nthree\n"))
	require.NoError(t, err, "the producer never sees the error, so the push goes on")
	assert.Equal(t, 10, n)
	assert.EqualError(t, w.Close(), "no space left on device")
	assert.Equal(t, []string{"one\n", "two\n", "three\n"}, f.got, "one write per line")
}
