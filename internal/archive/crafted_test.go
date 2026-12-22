package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The archives of this file are built to get content past the scan or to
// make it expensive: sparse entries, many gzip members, data outside the
// entries.

// sparseTar returns a tar whose only entry is a hole of the given size.
func sparseTar(t testing.TB, size int64) []byte {
	t.Helper()
	header := func(name string, typ byte, n int) []byte {
		b := make([]byte, tarBlock)
		copy(b, name)
		for at, v := range map[int]string{100: "0000644\x00", 108: "0000000\x00", 116: "0000000\x00", 124: fmt.Sprintf("%011o\x00", n), 136: "00000000000\x00", 257: "ustar\x0000"} {
			copy(b[at:], v)
		}
		b[156] = typ
		rechecksum(b)
		return b
	}
	record := func(k, v string) string {
		n := len(k) + len(v) + 3
		for {
			if s := fmt.Sprintf("%d %s=%s\n", n, k, v); len(s) == n {
				return s
			}
			n++
		}
	}
	block := func(s string) []byte { return append([]byte(s), make([]byte, tarBlock-len(s))...) }
	pax := record("GNU.sparse.major", "1") + record("GNU.sparse.minor", "0") + record("GNU.sparse.name", "big") + record("GNU.sparse.realsize", fmt.Sprint(size))
	return bytes.Join([][]byte{
		header("pax", tar.TypeXHeader, len(pax)), block(pax),
		header("big", tar.TypeReg, tarBlock), block(fmt.Sprintf("1\n%d\n0\n", size)),
		make([]byte, 2*tarBlock),
	}, nil)
}

func TestWalkSparseTar(t *testing.T) {
	limits := Limits{Entries: 10, Bytes: 1 << 20, Levels: 3}
	for name, data := range map[string][]byte{
		"x.tar":    sparseTar(t, 8<<20),
		"x.tar.gz": gzipOf(t, sparseTar(t, 8<<20)),
		"n.tar":    tarOf(t, file{"x.tar", string(sparseTar(t, 8<<20))}),
	} {
		largest := 0
		total := int64(MaxTotal)
		reasons := Walk(context.Background(), name, data, limits, &total, func(_ string, c []byte) { largest = max(largest, len(c)) })
		assert.Equal(t, []string{"over the limit of 1 MiB of expanded content"}, reasons, name)
		assert.LessOrEqual(t, largest, 1<<20, name)
		assert.LessOrEqual(t, int64(MaxTotal)-total, int64(1<<20), name)
	}
	// Holes within the limits are expanded and count.
	total := int64(MaxTotal)
	reasons := Walk(context.Background(), "x.tar.gz", gzipOf(t, sparseTar(t, 1<<19)), limits, &total, func(string, []byte) {})
	assert.Empty(t, reasons)
	assert.GreaterOrEqual(t, int64(MaxTotal)-total, int64(1<<19))
}

// The cost of a gzip file grows with its size, not with the product of its
// members and the zeros behind them.
func TestWalkManyGzipMembers(t *testing.T) {
	data := append(bytes.Repeat(gzipOf(t, nil), 4000), make([]byte, 32<<20)...)
	start := time.Now()
	_, reasons := walked("x.gz", data, DefaultLimits)
	assert.Empty(t, reasons)
	assert.Less(t, time.Since(start), 10*time.Second)
}

func TestWalkDataOutsideTheEntries(t *testing.T) {
	needle := strings.Repeat("needle ", 50)
	one, two := zipOf(t, file{"one.txt", needle}), zipOf(t, file{"two.txt", "two\n"})
	xz := []byte("\xfd7zXZ\x00rest")

	got, reasons := walked("x.zip", bytes.Join([][]byte{one, two}, nil), DefaultLimits)
	assert.Empty(t, reasons)
	assert.Equal(t, map[string]string{"one.txt": needle, "two.txt": "two\n"}, got, "two zips in a row")

	got, reasons = walked("x.sh", bytes.Join([][]byte{[]byte("#!/bin/sh\n"), one, two}, nil), DefaultLimits)
	assert.Empty(t, reasons)
	assert.Equal(t, map[string]string{"one.txt": needle, "two.txt": "two\n"}, got, "two zips behind a script")

	got, reasons = walked("x", bytes.Join([][]byte{gzipOf(t, []byte("front\n")), xz, two}, nil), DefaultLimits)
	assert.Equal(t, []string{"unsupported format xz"}, reasons, "between a gzip and a zip")
	assert.Equal(t, map[string]string{"x": "front\n", "two.txt": "two\n"}, got)

	got, reasons = walked("x.tar", bytes.Join([][]byte{tarOf(t, file{"a.txt", "a\n"}), gzipOf(t, []byte(needle))}, nil), DefaultLimits)
	assert.Empty(t, reasons)
	assert.Equal(t, needle, got["x.tar"], "a gzip behind a tar")

	// The entry is in the file, but the directory does not name it.
	entry, _, _ := bytes.Cut(one, []byte("PK\x01\x02"))
	for name, data := range map[string][]byte{
		"before the first entry":    bytes.Join([][]byte{[]byte("#!/bin/sh\n"), entry, two}, nil),
		"in front of the directory": insertBeforeDirectory(t, two, entry),
	} {
		got, reasons = walked("x.zip", data, DefaultLimits)
		assert.Equal(t, []string{ReasonOutside}, reasons, name)
		assert.Equal(t, "two\n", got["two.txt"], name)
	}

	// Archives behind a zip and between its entries and its directory.
	gz := gzipOf(t, []byte(needle))
	for name, data := range map[string][]byte{
		"behind":                bytes.Join([][]byte{two, gz}, nil),
		"behind zeros":          bytes.Join([][]byte{two, make([]byte, 30), gz}, nil),
		"behind with a comment": bytes.Join([][]byte{zipWithComment(t, "comment", file{"two.txt", "two\n"}), gz}, nil),
		"before the directory":  insertBeforeDirectory(t, two, gz),
	} {
		got, reasons = walked("x.zip", data, DefaultLimits)
		assert.Empty(t, reasons, name)
		assert.Equal(t, map[string]string{"x.zip": needle, "two.txt": "two\n"}, got, name)
	}
	_, reasons = walked("x.zip", bytes.Join([][]byte{two, xz}, nil), DefaultLimits)
	assert.Equal(t, []string{"unsupported format xz"}, reasons)

	// An entry that claims the bytes of another one behind its own stream.
	hidden := insertBeforeDirectory(t, two, entry)
	size := bytes.Index(two, []byte("PK\x01\x02")) - 30 - len("two.txt") + len(entry)
	central := bytes.Index(hidden, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(hidden[central+20:], uint32(size))
	_, reasons = walked("x.zip", hidden, DefaultLimits)
	assert.Contains(t, reasons, ReasonOutside)

	// A directory entry that has content after all.
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	_, err := w.CreateRaw(&zip.FileHeader{Name: "dir/", Method: zip.Store, CompressedSize64: uint64(len(needle))})
	require.NoError(t, err)
	require.NoError(t, w.Close())
	data := insertBeforeDirectory(t, buf.Bytes(), []byte(needle))
	_, reasons = walked("x.zip", data, DefaultLimits)
	assert.Equal(t, []string{ReasonOutside}, reasons)

	// The padding behind an entry of a compressed tar.
	long := tarOf(t, file{strings.Repeat("n", 150), "a\n"})
	copy(long[tarBlock+200:], "needle behind the name")
	got, reasons = walked("x.tar.gz", gzipOf(t, long), DefaultLimits)
	assert.Empty(t, reasons)
	assert.Contains(t, got[strings.Repeat("n", 150)], "needle behind the name", "a record of the header")

	tarData := tarOf(t, file{"a.txt", "a\n"}, file{"b.txt", "b\n"})
	copy(tarData[tarBlock+10:], "needle in the padding")
	got, reasons = walked("x.tar.gz", gzipOf(t, tarData), DefaultLimits)
	assert.Empty(t, reasons)
	assert.Contains(t, got["x.tar"], "needle in the padding")
	assert.Contains(t, got["b.txt"], "b\n")
}

// insertBeforeDirectory puts more in front of the central directory of a zip
// file and adjusts the end record.
func insertBeforeDirectory(t *testing.T, data, more []byte) []byte {
	t.Helper()
	dir := bytes.Index(data, []byte("PK\x01\x02"))
	require.Positive(t, dir)
	out := bytes.Join([][]byte{data[:dir], more, data[dir:]}, nil)
	end := bytes.LastIndex(out, []byte("PK\x05\x06"))
	out[end+16], out[end+17] = byte(dir+len(more)), byte((dir+len(more))>>8)
	return out
}

func TestWalkUnreadableArchives(t *testing.T) {
	good := zipOf(t, file{"a.txt", strings.Repeat("needle ", 50)})
	wrongCount, noDirectory := bytes.Clone(good), bytes.Clone(good)
	wrongCount[len(wrongCount)-14]++ // the number of entries on this disk
	wrongCount[len(wrongCount)-12]++ // the number of all entries
	noDirectory = bytes.Replace(noDirectory, []byte("PK\x01\x02"), []byte("XXXX"), 1)
	for name, data := range map[string][]byte{"entry count": wrongCount, "directory": noDirectory} {
		_, reasons := walked("x.zip", data, DefaultLimits)
		assert.Equal(t, []string{ReasonDamaged}, reasons, name)
		_, reasons = walked("x.sh", append([]byte("#!/bin/sh\n"), data...), DefaultLimits)
		assert.Equal(t, []string{ReasonDamaged}, reasons, "%s, behind a script", name)
	}
	_, reasons := walked("x.zst", []byte("\x50\x2a\x4d\x18\x04\x00\x00\x00abcd\x28\xb5\x2f\xfdrest"), DefaultLimits)
	assert.Equal(t, []string{"unsupported format zstd"}, reasons, "zstd that starts with a skippable frame")
}

// No input makes the walk panic: a changed byte can turn any length or
// offset into one far outside the file.
func TestWalkSurvivesDamage(t *testing.T) {
	header := zipOf(t, file{"a.txt", strings.Repeat("needle ", 50)})
	header[28], header[29] = 0xff, 0xff // the length of the extra field of the local header
	_, reasons := walked("x.zip", header, DefaultLimits)
	assert.Contains(t, reasons, ReasonDamaged)

	inner := zipOf(t, file{"a.txt", strings.Repeat("needle ", 20)}, file{"b.gz", string(gzipOf(t, []byte("b\n")))})
	seeds := [][]byte{inner, bytes.Join([][]byte{[]byte("#!/bin/sh\n"), inner, inner}, nil), tarOf(t, file{"n.zip", string(inner)}), gzipOf(t, []byte("x")), sparseTar(t, 4096)}
	limits := Limits{Entries: 100, Bytes: 1 << 16, Levels: 3}
	r := rand.New(rand.NewSource(4))
	for range 60000 {
		data := bytes.Clone(seeds[r.Intn(len(seeds))])
		for range 1 + r.Intn(4) {
			data[r.Intn(len(data))] = []byte{0, 0xff, 0x80, byte(r.Intn(256))}[r.Intn(4)]
		}
		if r.Intn(4) == 0 {
			data = data[:r.Intn(len(data))]
		}
		total := int64(1 << 20)
		Walk(context.Background(), "x", data, limits, &total, func(string, []byte) {})
	}
}

func TestWalkStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	total := int64(MaxTotal)
	visited := 0
	reasons := Walk(ctx, "x.zip", zipOf(t, file{"1", "a"}, file{"2", "b"}, file{"3", "c"}), DefaultLimits, &total, func(string, []byte) {
		visited++
		cancel()
	})
	assert.Equal(t, 1, visited)
	assert.Empty(t, reasons, "the caller reports the interrupt")
}
