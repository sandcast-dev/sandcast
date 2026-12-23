package redact

import (
	"slices"
	"sort"
	"strings"
)

// matchSet collects matches that never overlap. A text can hold very many of
// them, a file from an archive for example, so every lookup is a binary
// search.
type matchSet struct {
	// done are the matches of earlier passes over the text, pass those of
	// the current one. Both are sorted. A pass finds its matches almost in
	// order, so adding one costs next to nothing.
	done, pass []match
}

// overlaps reports whether a match covers part of the text from s to e.
func (ms *matchSet) overlaps(s, e int) bool {
	in := func(list []match) bool {
		i := sort.Search(len(list), func(i int) bool { return list[i].end > s })
		return i < len(list) && list[i].start < e
	}
	return in(ms.done) || in(ms.pass)
}

// size returns the number of matches.
func (ms *matchSet) size() int { return len(ms.done) + len(ms.pass) }

// add adds a match that overlaps no other.
func (ms *matchSet) add(m match) {
	i := sort.Search(len(ms.pass), func(i int) bool { return ms.pass[i].start > m.start })
	ms.pass = slices.Insert(ms.pass, i, m)
}

// endPass starts the next pass over the text.
func (ms *matchSet) endPass() {
	if len(ms.pass) == 0 {
		return
	}
	ms.done = append(ms.done, ms.pass...)
	slices.SortFunc(ms.done, func(a, b match) int { return a.start - b.start })
	ms.pass = nil
}

// lineCounter returns the line numbers of ascending offsets without counting
// from the start of the text each time.
type lineCounter struct {
	text   string
	offset int
	breaks int
}

// line returns the 1-based line of offset, which must not be smaller than in
// the call before.
func (c *lineCounter) line(offset int) int {
	c.breaks += strings.Count(c.text[c.offset:offset], "\n")
	c.offset = offset
	return 1 + c.breaks
}
