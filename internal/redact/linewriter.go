package redact

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	// maxLine limits a line and a held private key block in bytes. A longer
	// line cannot be checked as a whole, so it is left out with a remark; a
	// longer block is still replaced by one placeholder.
	maxLine = 1 << 20
	// tailLines is the number of redacted lines Tail returns, and
	// tailLineLen the number of bytes it keeps of each.
	tailLines   = 5
	tailLineLen = 2048
	// markerWindow is the part of a line above maxLine that is kept to find
	// a private key marker split over two writes.
	markerWindow = 256
)

var (
	keyBeginRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	keyEndRe   = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
)

// LineWriter redacts streamed text. It passes complete lines to its target,
// one write per line, with every credential replaced by a placeholder. CR,
// LF and CR LF each end a line and become LF. From a line that starts a
// private key block until the line that ends it, nothing is written; the
// block then becomes one placeholder. Close flushes what is left.
//
// Only what is recognizable within one line, and private key blocks, are
// caught. A credential that needs several lines to be recognized has to be
// found by a scan of the whole text afterwards.
//
// Write never fails, so a full disk does not stop the program whose output
// is written; Close returns the first error of the target.
type LineWriter struct {
	r   *Replacer
	out io.Writer

	// pending is the current line, at most maxLine bytes.
	pending []byte
	// long is set while the current line is above maxLine.
	long *longLine
	// afterCR is true when the last byte was a CR, so an LF ends no line.
	afterCR bool
	// held is the open private key block.
	held *heldKey
	tail []string
	err  error
}

// longLine is the state of a line above maxLine, whose text is dropped.
type longLine struct {
	size   int
	window []byte
	// marker tells which private key marker came last: keyBegin, keyEnd or
	// keyNone.
	marker int
}

const (
	keyNone = iota
	keyBegin
	keyEnd
)

// heldKey is a private key block without its end. prefix is the redacted
// text before the block on its first line; body is the block so far, empty
// once over is set because it got too long.
type heldKey struct {
	prefix string
	body   strings.Builder
	over   bool
}

// NewLineWriter returns a LineWriter that writes to out and numbers the
// placeholders through r.
func NewLineWriter(r *Replacer, out io.Writer) *LineWriter {
	return &LineWriter{r: r, out: out}
}

// Write implements io.Writer. It always accepts all of p.
func (w *LineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if w.afterCR && p[0] == '\n' {
			w.afterCR = false
			p = p[1:]
			continue
		}
		w.afterCR = false
		i := bytes.IndexAny(p, "\r\n")
		if i < 0 {
			w.collect(p)
			break
		}
		w.collect(p[:i])
		w.endLine()
		w.afterCR = p[i] == '\r'
		p = p[i+1:]
	}
	return n, nil
}

// Close writes an unfinished last line and replaces an unfinished private
// key block. It returns the first error of the target.
func (w *LineWriter) Close() error {
	if len(w.pending) > 0 || w.long != nil {
		w.endLine()
	}
	if w.held != nil {
		w.emit(w.held.prefix + w.placeholder(""))
		w.held = nil
	}
	return w.err
}

// Tail returns the last redacted lines that hold any text, at most five.
func (w *LineWriter) Tail() []string { return w.tail }

// collect adds part of a line to the current one.
func (w *LineWriter) collect(p []byte) {
	if w.long == nil {
		if len(w.pending)+len(p) <= maxLine {
			w.pending = append(w.pending, p...)
			return
		}
		w.long = &longLine{}
		w.long.add(w.pending)
		w.pending = w.pending[:0]
	}
	w.long.add(p)
}

// add drops p after looking for private key markers in it.
func (l *longLine) add(p []byte) {
	l.size += len(p)
	l.window = append(l.window, p...)
	begin, end := lastStart(keyBeginRe, l.window), lastStart(keyEndRe, l.window)
	switch {
	case begin > end:
		l.marker = keyBegin
	case end > begin:
		l.marker = keyEnd
	}
	if cut := len(l.window) - markerWindow; cut > 0 {
		l.window = append(l.window[:0], l.window[cut:]...)
	}
}

// lastStart returns the start of the last match of re in b, or -1.
func lastStart(re *regexp.Regexp, b []byte) int {
	m := re.FindAllIndex(b, -1)
	if len(m) == 0 {
		return -1
	}
	return m[len(m)-1][0]
}

// endLine handles the current line, which is complete.
func (w *LineWriter) endLine() {
	if l := w.long; l != nil {
		w.long = nil
		w.endLongLine(l)
		return
	}
	text := string(w.pending)
	w.pending = w.pending[:0]
	if w.held == nil {
		w.line("", text)
		return
	}
	loc := keyEndRe.FindStringIndex(text)
	if loc == nil {
		w.held.add("\n" + text)
		return
	}
	done := w.held.prefix + w.placeholder("\n"+text[:loc[1]])
	w.held = nil
	w.line(done, text[loc[1]:])
}

// endLongLine writes the remark for a line whose text was dropped, unless it
// lies inside a private key block.
func (w *LineWriter) endLongLine(l *longLine) {
	if w.held != nil {
		if l.marker != keyEnd {
			w.held.drop()
			return
		}
		w.held.drop()
		w.emit(w.held.prefix + w.placeholder(""))
		w.held = nil
	}
	w.emit(fmt.Sprintf("[sandcast: line of %d bytes left out]", l.size))
	if l.marker == keyBegin {
		w.held = &heldKey{over: true}
	}
}

// line writes done, which is redacted already, and the redacted text, or
// holds both when text starts a private key block that it does not end.
func (w *LineWriter) line(done, text string) {
	from := 0
	if ends := keyEndRe.FindAllStringIndex(text, -1); len(ends) > 0 {
		from = ends[len(ends)-1][1]
	}
	loc := keyBeginRe.FindStringIndex(text[from:])
	if loc == nil {
		out, _ := w.r.Replace(text)
		w.emit(done + out)
		return
	}
	start := from + loc[0]
	before, _ := w.r.Replace(text[:start])
	w.held = &heldKey{prefix: done + before}
	w.held.add(text[start:])
}

func (h *heldKey) add(text string) {
	if h.over {
		return
	}
	if h.body.Len()+len(text) > maxLine {
		h.drop()
		return
	}
	h.body.WriteString(text)
}

// drop forgets the body of a block that is too long to keep.
func (h *heldKey) drop() {
	h.over = true
	h.body.Reset()
}

// placeholder returns the placeholder of the held block, which rest
// completes. A block whose body was dropped always gets a new number.
func (w *LineWriter) placeholder(rest string) string {
	if w.held.over {
		return w.r.fresh()
	}
	return w.r.placeholder(w.held.body.String() + rest)
}

// emit writes one redacted line and remembers it for Tail.
func (w *LineWriter) emit(text string) {
	if _, err := io.WriteString(w.out, text+"\n"); err != nil && w.err == nil {
		w.err = err
	}
	w.tail = appendTail(w.tail, text)
}

// Tail returns the last lines of a redacted text that hold any text, at most
// five, like LineWriter.Tail.
func Tail(text string) []string {
	var tail []string
	for line := range strings.Lines(text) {
		tail = appendTail(tail, strings.TrimRight(line, "\r\n"))
	}
	return tail
}

func appendTail(tail []string, line string) []string {
	if strings.TrimSpace(line) == "" {
		return tail
	}
	if len(line) > tailLineLen {
		line = strings.ToValidUTF8(line[:tailLineLen], "") + "..."
	}
	tail = append(tail, line)
	if len(tail) > tailLines {
		tail = tail[1:]
	}
	return tail
}
