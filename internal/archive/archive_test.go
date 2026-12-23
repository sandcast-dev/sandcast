package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The archives of these tests are created in code; only bzip2, for which Go
// has no writer, comes as data.

type file struct{ name, content string }

func zipOf(t testing.TB, files ...file) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		e, err := w.Create(f.name)
		require.NoError(t, err)
		_, err = io.WriteString(e, f.content)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func tarOf(t testing.TB, files ...file) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.content)), Typeflag: tar.TypeReg}
		if strings.HasSuffix(f.name, "/") {
			h.Typeflag = tar.TypeDir
		}
		require.NoError(t, w.WriteHeader(h))
		_, err := io.WriteString(w, f.content)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func gzipOf(t testing.TB, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, err := w.Write(data)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func decode(t testing.TB, s string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(s)
	require.NoError(t, err)
	return data
}

// walked is the outcome of one Walk: the visited entries with their content
// and the reasons.
func walked(name string, data []byte, l Limits) (map[string]string, []string) {
	got := map[string]string{}
	total := int64(MaxTotal)
	reasons := Walk(context.Background(), name, data, l, &total, func(entry string, content []byte, _ bool) { got[entry] += string(content) })
	return got, reasons
}

func TestWalkFormats(t *testing.T) {
	content := "line one\nneedle\n"
	files := []file{{"docs/a.txt", content}, {"b.yaml", "k: v\n"}}
	v7 := tarOf(t, files...)
	copy(v7[257:265], make([]byte, 8)) // a tar of the time before ustar
	rechecksum(v7)
	tests := []struct {
		name string
		file string
		data []byte
		want map[string]string
	}{
		{"zip", "x.zip", zipOf(t, files...), map[string]string{"docs/a.txt": content, "b.yaml": "k: v\n"}},
		{"zip with a prefix", "x", append([]byte("#!/bin/sh\nexec unzip\n"), zipOf(t, files...)...), map[string]string{"docs/a.txt": content, "b.yaml": "k: v\n"}},
		{"zip with a comment", "x.zip", zipWithComment(t, strings.Repeat("c", 60000), files...), map[string]string{"docs/a.txt": content, "b.yaml": "k: v\n"}},
		{"empty zip", "x.zip", zipOf(t), map[string]string{}},
		{"tar", "x.tar", tarOf(t, files...), map[string]string{"docs/a.txt": content, "b.yaml": "k: v\n"}},
		{"old tar", "x.tar", v7, map[string]string{"docs/a.txt": content, "b.yaml": "k: v\n"}},
		{"two tars in a row", "x.tar", append(tarOf(t, files[0]), tarOf(t, files[1])...), map[string]string{"docs/a.txt": content, "b.yaml": "k: v\n"}},
		{"gzip", "notes.txt.gz", gzipOf(t, []byte(content)), map[string]string{"notes.txt": content}},
		{"gzip without the suffix", "notes", gzipOf(t, []byte(content)), map[string]string{"notes": content}},
		{"gzip of two members", "notes.gz", append(gzipOf(t, []byte(content)), gzipOf(t, []byte("more\n"))...), map[string]string{"notes": content + "more\n"}},
		{"gzip with zero padding", "notes.gz", append(gzipOf(t, []byte(content)), make([]byte, 700)...), map[string]string{"notes": content}},
		{"a zip behind a gzip", "x", append(gzipOf(t, []byte("front\n")), zipOf(t, files[0])...), map[string]string{"x": "front\n", "docs/a.txt": content}},
		{"bzip2", "notes.txt.bz2", decode(t, bz2Text), map[string]string{"notes.txt": content}},
		{"wrong name", "x.png", zipOf(t, files[0]), map[string]string{"docs/a.txt": content}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reasons := walked(tt.file, tt.data, DefaultLimits)
			assert.Equal(t, tt.want, got)
			assert.Empty(t, reasons)
		})
	}
}

// In a compressed tar the member names are not in the raw bytes of the file,
// so the walker visits them as well.
func TestWalkCompressedTar(t *testing.T) {
	inner := tarOf(t, file{"docs/", ""}, file{"docs/a.txt", "needle\n"})
	for name, data := range map[string][]byte{"x.tar.gz": gzipOf(t, inner), "x.tar.bz2": decode(t, bz2Tar)} {
		got, reasons := walked(name, data, DefaultLimits)
		assert.Empty(t, reasons, name)
		assert.Contains(t, got["docs/a.txt"], "needle\n", name)
		assert.Contains(t, got["docs/a.txt"], "docs/a.txt", "%s: the name is visited", name)
	}
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	require.NoError(t, w.WriteHeader(&tar.Header{Name: "link", Linkname: "target-needle", Typeflag: tar.TypeSymlink, PAXRecords: map[string]string{"SANDCAST.note": "pax-needle"}}))
	require.NoError(t, w.Close())
	got, reasons := walked("x.tgz", gzipOf(t, buf.Bytes()), DefaultLimits)
	assert.Empty(t, reasons)
	assert.Contains(t, got["link"], "target-needle")
	assert.Contains(t, got["link"], "pax-needle")
}

func TestWalkNesting(t *testing.T) {
	level3 := zipOf(t, file{"deep.txt", "needle\n"})
	level2 := gzipOf(t, tarOf(t, file{"c.zip", string(level3)}))
	level1 := zipOf(t, file{"b.tar.gz", string(level2)}, file{"top.txt", "top\n"})
	got, reasons := walked("a.zip", level1, DefaultLimits)
	assert.Empty(t, reasons)
	assert.Equal(t, "needle\n", got["b.tar.gz!/c.zip!/deep.txt"])
	assert.Equal(t, "top\n", got["top.txt"])
	assert.Equal(t, string(level2), got["b.tar.gz"], "the raw bytes of a nested archive are visited too")

	level0 := tarOf(t, file{"a.zip", string(level1)}, file{"z.txt", "last\n"})
	got, reasons = walked("0.tar", level0, DefaultLimits)
	assert.Equal(t, []string{"over the limit of 3 nested levels"}, reasons)
	assert.NotContains(t, got, "a.zip!/b.tar.gz!/c.zip!/deep.txt")
	assert.Contains(t, got["a.zip!/b.tar.gz!/c.zip"], string(level3), "its raw bytes are still visited")
	assert.Equal(t, "last\n", got["z.txt"], "the rest is still scanned")

	// Two gzips around a file are two levels.
	got, reasons = walked("x.gz.gz", gzipOf(t, gzipOf(t, []byte("needle\n"))), Limits{Entries: 10, Bytes: 1 << 20, Levels: 2})
	assert.Empty(t, reasons)
	assert.Equal(t, "needle\n", got["x.gz!/x"])
}

func TestWalkLimits(t *testing.T) {
	small := Limits{Entries: 3, Bytes: 100, Levels: 3}
	many := []file{{"1", "a"}, {"2", "b"}, {"3", "c"}, {"4", "d"}}
	for name, data := range map[string][]byte{"x.zip": zipOf(t, many...), "x.tar": tarOf(t, many...)} {
		got, reasons := walked(name, data, small)
		assert.Equal(t, []string{"over the limit of 3 entries"}, reasons, name)
		assert.Len(t, got, 3, name)
	}
	_, reasons := walked("x.zip", zipOf(t, many[:3]...), small)
	assert.Empty(t, reasons, "the limit itself is fine")

	big := strings.Repeat("x", 60)
	for name, data := range map[string][]byte{"x.zip": zipOf(t, file{"1", big}, file{"2", big}, file{"3", "c"}), "x.tar": tarOf(t, file{"1", big}, file{"2", big}, file{"3", "c"})} {
		got, reasons := walked(name, data, small)
		assert.Equal(t, []string{"over the limit of 100 bytes of expanded content"}, reasons, name)
		assert.Equal(t, map[string]string{"1": big, "2": big[:40]}, got, "%s: what was read is visited", name)
	}
	_, reasons = walked("x.zip", zipOf(t, file{"1", strings.Repeat("x", 100)}), small)
	assert.Empty(t, reasons, "the limit itself is fine")
	// The limits hold for the nested content too.
	_, reasons = walked("x.zip", zipOf(t, file{"n.gz", string(gzipOf(t, bytes.Repeat([]byte("x"), 500)))}), small)
	assert.Equal(t, []string{"over the limit of 100 bytes of expanded content"}, reasons)

	// In a compressed tar the content counts once, and what was read before
	// the limit is visited, although the stream was cut there.
	roomy := Limits{Entries: 10, Bytes: 10000, Levels: 3}
	files := []file{{"config.env", "needle\n"}, {"big", strings.Repeat("x", 6000)}, {"tail", "last\n"}}
	got, reasons := walked("x.tar.gz", gzipOf(t, tarOf(t, files...)), roomy)
	assert.Empty(t, reasons)
	assert.Contains(t, got["tail"], "last\n")
	files[1].content = strings.Repeat("x", 20000)
	got, reasons = walked("x.tar.gz", gzipOf(t, tarOf(t, files...)), roomy)
	assert.Equal(t, []string{"over the limit of 10000 bytes of expanded content"}, reasons, "the cut is no damage")
	assert.Contains(t, got["config.env"], "needle\n")
	assert.Contains(t, got["big"], strings.Repeat("x", 5000), "the part of the entry before the cut")
	_, reasons = walked("x.tar.gz", gzipOf(t, tarOf(t, file{"n.gz", string(gzipOf(t, noise(20000)))})), roomy)
	assert.Equal(t, []string{"over the limit of 10000 bytes of expanded content"}, reasons, "a nested archive that was cut is no damage either")
	// A nested tar was counted as an entry of the archive around it.
	_, reasons = walked("x.zip", zipOf(t, file{"n.tar", string(tarOf(t, file{"big", strings.Repeat("x", 6000)}))}), roomy)
	assert.Empty(t, reasons)

	// The limit of one scan is shared by its archives.
	total := int64(70)
	visit := func(string, []byte, bool) {}
	assert.Empty(t, Walk(context.Background(), "1.zip", zipOf(t, file{"1", big}), DefaultLimits, &total, visit))
	assert.Equal(t, int64(10), total)
	assert.Equal(t, []string{"over the limit of 2 GiB of expanded content in one scan"}, Walk(context.Background(), "2.zip", zipOf(t, file{"1", big}), DefaultLimits, &total, visit))
	assert.Zero(t, total)
	assert.Equal(t, []string{"over the limit of 2 GiB of expanded content in one scan"}, Walk(context.Background(), "3.zip", zipOf(t, file{"1", "x"}), DefaultLimits, &total, visit))

	assert.Equal(t, Limits{Entries: 10000, Bytes: 256 << 20, Levels: 3}, DefaultLimits)
	assert.Equal(t, 2<<30, MaxTotal)
}

func TestWalkProblems(t *testing.T) {
	good := zipOf(t, file{"a.txt", strings.Repeat("needle ", 100)}, file{"b.txt", "tail\n"})
	encrypted := bytes.Clone(good)
	setZipField(t, encrypted, 0, 6, 8, 1) // general purpose flag of the first entry
	method := bytes.Clone(good)
	setZipField(t, method, 0, 8, 10, 93) // zstd
	broken := bytes.Clone(good)
	broken[45] ^= 0xff // inside the deflated data of the first entry
	tgz := gzipOf(t, tarOf(t, file{"a.txt", strings.Repeat("needle\n", 5000)}))
	tests := []struct {
		name    string
		data    []byte
		reasons []string
		visited string
	}{
		{"encrypted zip entry", encrypted, []string{"encrypted"}, "b.txt"},
		{"zip method", method, []string{"unsupported format zip method 93"}, "b.txt"},
		{"damaged zip entry", broken, []string{"damaged"}, "b.txt"},
		{"truncated zip", good[:len(good)-30], []string{"damaged"}, ""},
		{"truncated tar", tarOf(t, file{"a.txt", strings.Repeat("x", 2000)})[:1500], []string{"damaged"}, "a.txt"},
		{"damaged tar header", append(append(bytes.Repeat([]byte("a"), 257), "ustar\x00"...), bytes.Repeat([]byte("b"), 300)...), []string{"damaged"}, ""},
		{"truncated tar.gz", tgz[:len(tgz)-40], []string{"damaged"}, "a.txt"},
		{"gzip header only", []byte{0x1f, 0x8b, 0x08, 0, 0}, []string{"damaged"}, ""},
		{"gzip with garbage behind", append(gzipOf(t, []byte("needle\n")), "garbage"...), []string{"damaged"}, "x"},
		{"xz", []byte("\xfd7zXZ\x00rest"), []string{"unsupported format xz"}, ""},
		{"zstd", []byte("\x28\xb5\x2f\xfdrest"), []string{"unsupported format zstd"}, ""},
		{"7z", []byte("7z\xbc\xaf\x27\x1crest"), []string{"unsupported format 7z"}, ""},
		{"rar", []byte("Rar!\x1a\x07\x01\x00rest"), []string{"unsupported format rar"}, ""},
		{"xz inside", zipOf(t, file{"n.tar.xz", "\xfd7zXZ\x00rest"}), []string{"unsupported format xz"}, "n.tar.xz"},
		{"metadata directory", zipOf(t, file{"repo/.git/objects/ab/cd", "x"}, file{"repo/.git/HEAD", "ref"}), []string{"contains version control metadata"}, "repo/.git/HEAD"},
		{"metadata directory alone", tarOf(t, file{"repo/.svn/", ""}), []string{"contains version control metadata"}, ""},
		{"two problems", zipOf(t, file{".hg/store", "x"}, file{"n.xz", "\xfd7zXZ\x00"}, file{"m.xz", "\xfd7zXZ\x00"}), []string{"contains version control metadata", "unsupported format xz"}, "n.xz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reasons := walked("x", tt.data, DefaultLimits)
			assert.Equal(t, tt.reasons, reasons)
			if tt.visited != "" {
				assert.Contains(t, got, tt.visited, "what can be read is visited")
			}
		})
	}
}

// Data of a compressed tar that the tar reader does not reach shows nowhere
// else, so it is visited under the name of the tar.
func TestWalkRestOfACompressedTar(t *testing.T) {
	behind := append(tarOf(t, file{"a.txt", "a\n"}), "needle behind the tar\n"...)
	for name, entry := range map[string]string{"x.tar.gz": "x.tar", "x.tgz": "x.tar", "x": "x"} {
		got, reasons := walked(name, gzipOf(t, behind), DefaultLimits)
		assert.Equal(t, []string{ReasonOutside}, reasons, name)
		assert.Contains(t, got[entry], "needle behind the tar", name)
	}
	three := tarOf(t, file{"a.txt", "a\n"}, file{"b.txt", "b\n"}, file{"c.txt", "needle in the third\n"})
	copy(three[1024:1124], bytes.Repeat([]byte("\xff"), 100)) // the header of b.txt
	got, reasons := walked("x.tar.gz", gzipOf(t, three), DefaultLimits)
	assert.Equal(t, []string{"damaged"}, reasons)
	assert.Contains(t, got["a.txt"], "a\n")
	assert.Contains(t, got["x.tar"], "needle in the third")
	// An uncompressed tar is scanned as a file.
	got, reasons = walked("x.tar", behind, DefaultLimits)
	assert.Equal(t, []string{ReasonOutside}, reasons)
	assert.NotContains(t, got, "x.tar")
}

func TestWalkPlainFiles(t *testing.T) {
	end := "PK\x05\x06" + strings.Repeat("\x01", 18)
	for name, data := range map[string]string{
		"empty":                      "",
		"text":                       "hello\n",
		"end record look-alike":      strings.Repeat("text ", 100) + end,
		"end record in the middle":   "text" + end + strings.Repeat("x", 70000),
		"only the letters PK":        "PK and so on",
		"bzip2 look-alike":           "BZh9 is how a bzip2 file starts",
		"a git file is no directory": "gitdir: ../.git/modules/x",
		"a block of zeros":           strings.Repeat("\x00", 1024),
		"ustar without a header":     strings.Repeat("a", 257) + "ustar" + strings.Repeat("b", 300),
	} {
		got, reasons := walked("x", []byte(data), DefaultLimits)
		assert.Empty(t, got, name)
		assert.Empty(t, reasons, name)
	}
	_, reasons := walked("x.zip", zipOf(t, file{"sub/.git", "gitdir: ../.git/modules/sub"}), DefaultLimits)
	assert.Empty(t, reasons, "a .git file holds no history")
}

// A zip inside a tar ends near the end of the tar; it is not taken for a
// second archive around it.
func TestWalkZipAtTheEndOfATar(t *testing.T) {
	got, reasons := walked("x.tar", tarOf(t, file{"a.zip", string(zipOf(t, file{"in.txt", "needle\n"}))}), DefaultLimits)
	assert.Empty(t, reasons)
	assert.Contains(t, got, "a.zip!/in.txt")
	assert.NotContains(t, got, "in.txt")
	got, _ = walked("x.tar", append(tarOf(t, file{"b.txt", "b"}), tarOf(t, file{"a.zip", string(zipOf(t, file{"in.txt", "needle\n"}))})...), DefaultLimits)
	assert.Contains(t, got, "a.zip!/in.txt")
	assert.NotContains(t, got, "in.txt", "also in the second of two tars")
}

// noise returns n bytes that do not compress.
func noise(n int) []byte {
	out := make([]byte, n)
	x := uint32(1)
	for i := range out {
		x = x*1664525 + 1013904223
		out[i] = byte(x >> 24)
	}
	return out
}

func rechecksum(block []byte) {
	copy(block[148:156], "        ")
	sum := 0
	for _, b := range block[:512] {
		sum += int(b)
	}
	copy(block[148:156], fmt.Sprintf("%06o\x00 ", sum))
}

func zipWithComment(t *testing.T, comment string, files ...file) []byte {
	t.Helper()
	data := zipOf(t, files...)
	binary.LittleEndian.PutUint16(data[len(data)-2:], uint16(len(comment)))
	return append(data, comment...)
}

// setZipField sets a two byte field of entry n in its local header and in
// the central directory.
func setZipField(t *testing.T, data []byte, n, local, central int, v uint16) {
	t.Helper()
	at := func(sig string) int {
		pos := -1
		for range n + 1 {
			i := bytes.Index(data[pos+1:], []byte(sig))
			require.GreaterOrEqual(t, i, 0)
			pos += 1 + i
		}
		return pos
	}
	binary.LittleEndian.PutUint16(data[at("PK\x03\x04")+local:], v)
	binary.LittleEndian.PutUint16(data[at("PK\x01\x02")+central:], v)
}

// bz2Text is notes.txt with the lines "line one" and "needle", bz2Tar a tar
// with docs/a.txt.
const (
	bz2Text = "QlpoOTFBWSZTWRwFu6gAAAXRAAAQQAAGJaAAIaNGnqEMCMSnJ25oM8XckU4UJAcBbuoA"
	bz2Tar  = "QlpoOTFBWSZTWfCQE0UAAH97kNEQAAhAAf+AAQBuBZ5ABAAACCAAdQ1NDKNAA9T1A9QElE00aANABppKbJWwchBW9ISIuD2hAh6Omqwiwa6riUHIaEIBMig0om0mK4mohGZpMMcwtAyvrj5F3+JfZy5+ndHHNJB+LuSKcKEh4SAmig=="
)
