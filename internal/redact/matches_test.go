package redact

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The time of a scan grows with the size of the text, not with the square of
// the number of credentials in it.
func TestScanManyCredentials(t *testing.T) {
	const n = 150000
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "key AKIA%016d\n", i)
	}
	text := b.String()
	start := time.Now()
	hits := Scan(text)
	require.Len(t, hits, n)
	assert.Equal(t, n, hits[n-1].Line)
	replaced, _ := Replace(text)
	assert.NotContains(t, replaced, "AKIA")
	assert.Less(t, time.Since(start), 20*time.Second)
}

// TestMatchSet compares the set with a plain list.
func TestMatchSet(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var set matchSet
	var list []match
	for i := range 5000 {
		s := r.Intn(20000)
		e := s + 1 + r.Intn(6)
		want := slices.ContainsFunc(list, func(m match) bool { return s < m.end && m.start < e })
		require.Equal(t, want, set.overlaps(s, e), "%d-%d", s, e)
		if !want {
			m := match{start: s, end: e}
			set.add(m)
			list = append(list, m)
		}
		if i%700 == 0 {
			set.endPass()
		}
	}
	set.endPass()
	slices.SortFunc(list, func(a, b match) int { return a.start - b.start })
	assert.Equal(t, list, set.done)
}
