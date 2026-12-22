// Package archive looks into zip, tar, gzip and bzip2 files that go into an
// image, so that the credential scan sees their content. It recognizes them
// by content, works in memory within fixed limits and never writes expanded
// content to disk.
package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Limits bound the scan of one archive with everything nested in it.
type Limits struct {
	// Entries is the number of entries.
	Entries int
	// Bytes is the size of the expanded content.
	Bytes int64
	// Levels is the nesting depth. The outermost archive is level one, and a
	// compressed tar counts as one level.
	Levels int
}

// DefaultLimits are far above the skills and plugin marketplaces seen so far.
var DefaultLimits = Limits{Entries: 10000, Bytes: 256 << 20, Levels: 3}

// MaxTotal is the size of the expanded content of all archives in one scan.
const MaxTotal = 2 << 30

// Reasons why an archive was not scanned completely. Others name a format or
// a limit.
const (
	ReasonEncrypted = "encrypted"
	ReasonDamaged   = "damaged"
	ReasonMetadata  = "contains version control metadata"
)

// MetadataDirs are the directories version control systems keep in a working
// tree. Their history is compressed in formats of its own, so the credential
// scan cannot see into it.
var MetadataDirs = map[string]bool{".git": true, ".hg": true, ".svn": true, ".jj": true, ".bzr": true, "_darcs": true, "CVS": true}

// Separator joins the path of a nested archive and the path inside it.
const Separator = "!/"

// Walk visits every entry of the archive data, whose file name is name, and
// of the archives nested in it, with its path inside the outermost archive
// (b.tar.gz!/c.txt) and its content. A nested archive is visited itself
// before its entries, and an entry may be visited in several parts. total is
// what one scan may still expand; Walk reduces it.
//
// Walk returns the sorted reasons why some of the content was not visited,
// and visits all it can read before and after such a place. It does nothing
// for data that is no archive.
func Walk(name string, data []byte, limits Limits, total *int64, visit func(entry string, content []byte)) []string {
	w := &walker{limits: limits, total: total, visit: visit, reasons: map[string]bool{}}
	// The only error is a limit, which is a reason already.
	_ = w.archive("", path.Base(name), data, 1)
	return slices.Sorted(maps.Keys(w.reasons))
}

type walker struct {
	limits  Limits
	total   *int64
	visit   func(entry string, content []byte)
	entries int
	bytes   int64
	reasons map[string]bool
}

// errLimit ends the walk of the outermost archive.
var errLimit = errors.New("limit reached")

func (w *walker) problem(reason string) { w.reasons[reason] = true }

// limit records the limit that was reached and returns errLimit.
func (w *walker) limit(what string) error {
	w.problem("over the limit of " + what)
	return errLimit
}

// entry counts one entry.
func (w *walker) entry() error {
	if w.entries >= w.limits.Entries {
		return w.limit(fmt.Sprintf("%d entries", w.limits.Entries))
	}
	w.entries++
	return nil
}

// read reads r to its end within the limits. The data that was read before
// an error is returned with it.
func (w *walker) read(r io.Reader) ([]byte, error) {
	left := min(w.limits.Bytes-w.bytes, *w.total)
	data, err := io.ReadAll(io.LimitReader(r, left+1))
	over := int64(len(data)) > left
	if over {
		data = data[:left]
	}
	w.bytes += int64(len(data))
	*w.total -= int64(len(data))
	switch {
	case !over:
		return data, err
	case *w.total <= 0:
		return data, w.limit("2 GiB of expanded content in one scan")
	default:
		return data, w.limit(size(w.limits.Bytes) + " of expanded content")
	}
}

func size(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return strconv.FormatInt(n>>20, 10) + " MiB"
	}
	return strconv.FormatInt(n, 10) + " bytes"
}

// metadata records a path below a version control directory.
func (w *walker) metadata(name string, dir bool) {
	parts := strings.Split(strings.Trim(name, "/"), "/")
	if !dir {
		parts = parts[:len(parts)-1]
	}
	if slices.ContainsFunc(parts, func(p string) bool { return MetadataDirs[p] }) {
		w.problem(ReasonMetadata)
	}
}

// content visits an entry and, when it is an archive, what is inside it.
func (w *walker) content(entry string, data []byte, level int) error {
	w.visit(entry, data)
	if !recognized(data) {
		return nil
	}
	if level >= w.limits.Levels {
		w.problem(fmt.Sprintf("over the limit of %d nested levels", w.limits.Levels))
		return nil
	}
	return w.archive(entry+Separator, path.Base(entry), data, level+1)
}

// recognized reports whether data looks like an archive of any format.
func recognized(data []byte) bool {
	return signature(data) != "" || isTar(data) || zipEnd(data) >= 0
}

// signature returns the format whose signature data starts with.
func signature(data []byte) string {
	for _, s := range []struct{ format, magic string }{
		{"zip", "PK\x03\x04"},
		{"zip", "PK\x05\x06"},
		{"gzip", "\x1f\x8b\x08"},
		{"xz", "\xfd7zXZ\x00"},
		{"zstd", "\x28\xb5\x2f\xfd"},
		{"7z", "7z\xbc\xaf\x27\x1c"},
		{"rar", "Rar!\x1a\x07"},
	} {
		if bytes.HasPrefix(data, []byte(s.magic)) {
			return s.format
		}
	}
	// BZh1 to BZh9 and the signature of a block or of an empty stream.
	if len(data) >= 10 && bytes.HasPrefix(data, []byte("BZh")) && data[3] >= '1' && data[3] <= '9' {
		if m := string(data[4:10]); m == "1AY&SY" || m == "\x17\x72\x45\x38\x50\x90" {
			return "bzip2"
		}
	}
	return ""
}

// archive walks data, an archive at the given level. prefix is put before
// the entry names, name is the file name of the archive.
func (w *walker) archive(prefix, name string, data []byte, level int) error {
	format := signature(data)
	end := zipEnd(data)
	switch format {
	case "zip":
		return w.zip(prefix, data, level, true)
	case "gzip", "bzip2":
		// Data behind a gzip stream is damage, unless it is a zip.
		if err := w.compressed(prefix, name, format, data, level, end >= 0); err != nil {
			return err
		}
	case "xz", "zstd", "7z", "rar":
		w.problem("unsupported format " + format)
	default:
		if isTar(data) {
			used, err := w.tar(prefix, data, level, tarMode{counted: level > 1})
			if err != nil || end < used {
				// A zip that ends inside the tar is one of its entries.
				return err
			}
		}
	}
	if end >= 0 {
		return w.zip(prefix, data, level, false)
	}
	return nil
}

const (
	zipEndLen      = 22
	zipMaxComment  = 1<<16 - 1
	zipEndCommentN = 20
)

// zipEnd returns the position of the end record of a zip file in data, which
// is followed by nothing but its comment and maybe trailing bytes, or -1.
func zipEnd(data []byte) int {
	from := max(0, len(data)-zipEndLen-zipMaxComment)
	tail := data[from:]
	for {
		i := bytes.LastIndex(tail, []byte("PK\x05\x06"))
		if i < 0 {
			return -1
		}
		rec := data[from+i:]
		if len(rec) >= zipEndLen && zipEndLen+int(binary.LittleEndian.Uint16(rec[zipEndCommentN:])) <= len(rec) {
			return from + i
		}
		tail = tail[:i]
	}
}

// zip walks a zip file. certain is false for data that only ends like one:
// when it cannot be read, it is a plain file and not a damaged archive.
func (w *walker) zip(prefix string, data []byte, level int, certain bool) error {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		if certain {
			w.problem(ReasonDamaged)
		}
		return nil
	}
	for _, f := range r.File {
		if err := w.entry(); err != nil {
			return err
		}
		dir := strings.HasSuffix(f.Name, "/")
		w.metadata(f.Name, dir)
		if dir && f.UncompressedSize64 == 0 {
			continue
		}
		if f.Flags&1 != 0 {
			w.problem(ReasonEncrypted)
			continue
		}
		rc, err := f.Open()
		if err != nil {
			if errors.Is(err, zip.ErrAlgorithm) {
				w.problem(fmt.Sprintf("unsupported format zip method %d", f.Method))
			} else {
				w.problem(ReasonDamaged)
			}
			continue
		}
		content, err := w.read(rc)
		_ = rc.Close()
		if err := w.member(prefix+entryName(f.Name), content, err, level); err != nil {
			return err
		}
	}
	return nil
}

// member visits the content of an entry that was read with err and returns
// only a limit.
func (w *walker) member(entry string, content []byte, err error, level int) error {
	if err != nil && !errors.Is(err, errLimit) {
		w.problem(ReasonDamaged)
	}
	if errors.Is(err, errLimit) {
		// The content is cut, so nothing nested in it can be walked.
		w.visit(entry, content)
		return err
	}
	return w.content(entry, content, level)
}

func entryName(name string) string { return strings.TrimPrefix(name, "./") }

// compressed walks a gzip or bzip2 stream: a tar at the same level, or one
// file.
func (w *walker) compressed(prefix, name, format string, data []byte, level int, more bool) error {
	content, err := w.expand(format, data, more)
	cut := errors.Is(err, errLimit)
	if err != nil && !cut {
		w.problem(ReasonDamaged)
	}
	if isTar(content) {
		mode := tarMode{counted: true, stream: prefix + tarName(name), cut: cut}
		if _, terr := w.tar(prefix, content, level, mode); terr != nil {
			return terr
		}
	} else if len(content) > 0 || err == nil {
		if cerr := w.entry(); cerr != nil {
			return cerr
		}
		entry := prefix + strings.TrimSuffix(strings.TrimSuffix(name, ".gz"), ".bz2")
		if cut {
			w.visit(entry, content)
		} else if cerr := w.content(entry, content, level); cerr != nil {
			return cerr
		}
	}
	if cut {
		return err
	}
	return nil
}

// tarName returns the name of the tar inside the compressed file name.
func tarName(name string) string {
	for _, s := range []string{".tgz", ".tbz2", ".tbz"} {
		if base, ok := strings.CutSuffix(name, s); ok {
			return base + ".tar"
		}
	}
	return strings.TrimSuffix(strings.TrimSuffix(name, ".gz"), ".bz2")
}

// expand returns the content of a compressed stream. more says that a zip
// file follows the stream.
func (w *walker) expand(format string, data []byte, more bool) ([]byte, error) {
	if format == "bzip2" {
		return w.read(bzip2.NewReader(bytes.NewReader(data)))
	}
	// The members of a gzip file are read one by one, because gzip accepts
	// zeros behind the last one, which compress/gzip does not.
	src := bytes.NewReader(data)
	var content []byte
	r, err := gzip.NewReader(src)
	for err == nil {
		r.Multistream(false)
		var part []byte
		part, err = w.read(r)
		content = append(content, part...)
		if err != nil {
			break
		}
		rest := data[len(data)-src.Len():]
		if len(bytes.Trim(rest, "\x00")) == 0 || more && !bytes.HasPrefix(rest, []byte("\x1f\x8b")) {
			return content, nil
		}
		err = r.Reset(src)
	}
	return content, err
}

const tarBlock = 512

// isTar reports whether data starts with a tar header: it carries the ustar
// mark, or its checksum is right, as in tar files of the time before ustar.
func isTar(data []byte) bool {
	if len(data) > 262 && string(data[257:262]) == "ustar" && (data[262] == 0 || data[262] == ' ') {
		return true
	}
	if len(data) < tarBlock {
		return false
	}
	h := data[:tarBlock]
	want, err := strconv.ParseInt(strings.Trim(string(h[148:156]), " \x00"), 8, 64)
	if err != nil {
		return false
	}
	var sum int64
	for i, b := range h {
		if i >= 148 && i < 156 {
			b = ' '
		}
		sum += int64(b)
	}
	return sum == want
}

// tarMode says where the bytes of a tar come from.
type tarMode struct {
	// counted is set when the bytes count towards the limits already.
	counted bool
	// stream names a tar from a compressed stream. Its bytes are scanned
	// nowhere else, so the text of its headers and what the tar reader does
	// not reach are visited too, the latter under this name.
	stream string
	// cut is set when the stream was cut at a limit, so that its end is no
	// damage.
	cut bool
}

// tar walks a tar file and returns how many bytes of data belong to it.
func (w *walker) tar(prefix string, data []byte, level int, mode tarMode) (int, error) {
	src := bytes.NewReader(data)
	// tar.Reader reads whole blocks from src, so the position is exact.
	used := func() int { return len(data) - src.Len() }
	// rest visits what is left of a stream from position from on.
	rest := func(from int) {
		if left := data[from:]; mode.stream != "" && len(bytes.Trim(left, "\x00")) > 0 {
			w.visit(mode.stream, left)
		}
	}
	for {
		r := tar.NewReader(src)
		// next is where the header that is read next begins, or the padding
		// before it.
		next := used()
		for {
			h, err := r.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
				if !mode.cut {
					w.problem(ReasonDamaged)
				}
				rest(next)
				return used(), nil
			}
			if err := w.entry(); err != nil {
				return used(), err
			}
			w.metadata(h.Name, h.Typeflag == tar.TypeDir)
			entry := prefix + entryName(h.Name)
			if mode.stream != "" {
				w.visit(entry, []byte(headerText(h)))
			}
			if h.Typeflag != tar.TypeDir && h.Size > 0 {
				content, err := w.tarContent(r, mode)
				if err := w.member(entry, content, err, level); err != nil {
					return used(), err
				}
			}
			next = used()
		}
		// Tars that were put one behind the other hold zero blocks between.
		at := used()
		for at+tarBlock <= len(data) && len(bytes.Trim(data[at:at+tarBlock], "\x00")) == 0 {
			at += tarBlock
		}
		if !isTar(data[at:]) {
			end := used()
			rest(end)
			return end, nil
		}
		_, _ = src.Seek(int64(at), io.SeekStart)
	}
}

// tarContent reads the content of a tar entry.
func (w *walker) tarContent(r io.Reader, mode tarMode) ([]byte, error) {
	if !mode.counted {
		return w.read(r)
	}
	content, err := io.ReadAll(r)
	if err != nil && mode.cut {
		// The entry at the end of the cut stream.
		err = errLimit
	}
	return content, err
}

// headerText returns what a tar header can hold besides the content.
func headerText(h *tar.Header) string {
	lines := []string{h.Name, h.Linkname, h.Uname, h.Gname}
	for _, k := range slices.Sorted(maps.Keys(h.PAXRecords)) {
		lines = append(lines, k+"="+h.PAXRecords[k])
	}
	return strings.Join(lines, "\n") + "\n"
}
