package redact

import (
	"encoding/base64"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rhuss/sandcast/internal/testutil"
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
	assert.Less(t, time.Since(start), testutil.TimeLimit(20*time.Second))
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

// Every key inside a value without a space is examined, but the value is not
// read again for each of them.
func TestScanLongValues(t *testing.T) {
	start := time.Now()
	const size = 1 << 17
	for _, unit := range []string{"a=", "field1=value1&field2=value2&", "k:v:", "auth=a", "auth:a", "?key=${", "?token=a://", "token=a", "token=aB3xyz", "token=<", "token=f(", "auth:", "auth=."} {
		text := strings.Repeat(unit, size/len(unit))
		for _, end := range []string{"", "${", "://" + strings.Repeat("]", size), "/" + fakeGitHub, strings.Repeat("=", size)} {
			Scan(text + end)
		}
		Scan(strings.Repeat(text[:4000]+" ", size/4000))
	}
	assert.Less(t, time.Since(start), testutil.TimeLimit(15*time.Second))
}

// A long value is judged and replaced as a whole.
func TestReplaceLongValues(t *testing.T) {
	const longLen = 4096
	long := strings.Repeat(fakeGeneric, 1+longLen/len(fakeGeneric))
	basic := base64.StdEncoding.EncodeToString([]byte("user:" + long))
	hex := "sha256:" + strings.Repeat("0123456789abcdef", longLen/8)
	tests := []struct{ in, want string }{
		{"password=" + long + " next", "password=${SANDCAST_SECRET_1} next"},
		{"password=[" + long + "] next", "password=[${SANDCAST_SECRET_1}] next"},
		{"x?password=" + long + "&mode=ro#top", "x?password=${SANDCAST_SECRET_1}&mode=ro#top"},
		{"//registry/:_auth=" + basic + "\n", "//registry/:_auth=${SANDCAST_SECRET_1}\n"},
		{"token=" + hex, "token=" + hex},
		{"token=" + hex + "xyz", "token=${SANDCAST_SECRET_1}"},
		{"token=" + strings.Repeat("x", 2*longLen), "token=" + strings.Repeat("x", 2*longLen)},
		{"token=" + strings.Repeat("x", 2*longLen) + "yz1", "token=${SANDCAST_SECRET_1}"},
	}
	for _, tt := range tests {
		got, _ := Replace(tt.in)
		assertText(t, tt.want, got, tt.in[:20])
	}
}

// Overlapping values are judged up to a limit, then the next one counts as a
// secret. Values that do not overlap have nothing to do with each other.
func TestScanOverlappingValues(t *testing.T) {
	url := "token=https://" + strings.Repeat("ab1", 1500)
	assert.Empty(t, Scan(strings.Repeat(url, 5)))
	assert.Len(t, Scan(strings.Repeat(url, 40)), 1)
	assert.Empty(t, Scan(strings.Repeat(url+"\n", 40)), "one per line")
	assert.Empty(t, Scan("https://host/?a=b"+strings.Repeat("&"+url, 40)), "parameters of one query")
	assert.Empty(t, Scan(strings.Repeat("token=${T}/", 40)))
	// A call at the end of such a run is still examined for its arguments.
	const argument = "aB3dE5gH7jK9mN1pQ3sT5vX7"
	call := "token=f(" + fakeGitHub + ",\"" + argument + "\")"
	for _, n := range []int{0, 2000} {
		out, _ := Replace(strings.Repeat("token=a://", n) + call)
		assert.False(t, strings.Contains(out, fakeGitHub) || strings.Contains(out, argument), "%d keys before the call", n)
	}
}

// What only looks like a credential must not use up the limit.
func TestReplacerScanSkipsLookAlikes(t *testing.T) {
	for name, tt := range map[string]struct{ alike, secret, kind string }{
		"key":          {".sk-fading-circle-container-item {}", "use sk-aB3dE5gH7jK9mN1pQ2rS4t", KindOpenAI},
		"basic":        {"the basic configuration", "Basic dXNlcjpwYXNzd29yZA==", KindBasicAuth},
		"url password": {"https://user:${PASS}@host/x", "https://user:s3cretpassw0rd@host/x", KindURLSecret},
	} {
		for _, n := range []int{9, 10, 11, 100, 1000} {
			text := strings.Repeat(tt.alike+"\n", n) + tt.secret + "\n"
			hits := NewReplacer(1).Scan(text, 10)
			require.Len(t, hits, 1, "%s, %d", name, n)
			assert.Equal(t, tt.kind, hits[0].Kind, name)
			assert.Equal(t, n+1, hits[0].Line, name)
		}
	}
}

func TestReplacerScan(t *testing.T) {
	text := "password=" + fakeGeneric + "\n" + fakeGitHub + "\npassword=" + fakeGeneric + "\n"
	r := NewReplacer(1)
	hits := r.Scan(text, 100)
	_, want := NewReplacer(1).Replace(text)
	assert.Equal(t, want, hits, "the same hits and placeholders as Replace")
	many := strings.Repeat(text, 50)
	assert.Len(t, r.Scan(many, 10), 10)
	assert.Len(t, r.Scan(many, 60), 60, "the limit covers all patterns together")
}

// Base64 may be wrapped, as in a YAML block.
func TestIsBasicCredential(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString([]byte("user:password-of-some-length"))
	for s, want := range map[string]bool{enc: true, enc[:12] + "\n" + enc[12:] + "\n": true, enc[:len(enc)-1] + "\r\n" + enc[len(enc)-1:]: true, enc + "x": false, "a:b": false, "": false} {
		assert.Equal(t, want, isBasicCredential(s), "%q", s)
	}
}
