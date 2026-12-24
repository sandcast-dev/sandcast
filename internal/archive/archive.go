// Package archive looks into zip, tar, gzip and bzip2 files that go into an
// image, so that the credential scan sees their content. It recognizes them
// by content, works in memory within fixed limits and never writes expanded
// content to disk.
package archive

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/flate"
	"compress/gzip"
	"context"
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
	ReasonOutside   = "contains data outside its entries"
)

// directoryFactor is how many times the entry limit the directory of a zip
// file may name. archive/zip reads the whole directory before the first entry
// can be visited, so a larger one is refused instead of filling the memory.
const directoryFactor = 10

// maxParts is the number of archives that may follow one another in one
// file, such as a zip behind a gzip.
const maxParts = 16

// MetadataDirs are the directories version control systems keep in a working
// tree. Their history is compressed in formats of its own, so the credential
// scan cannot see into it.
var MetadataDirs = map[string]bool{".git": true, ".hg": true, ".svn": true, ".jj": true, ".bzr": true, "_darcs": true, "CVS": true}

// Separator joins the path of a nested archive and the path inside it.
const Separator = "!/"

// Visit gets the content of an entry. header is set for the header of an
// entry in a compressed tar, which holds its name and is scanned nowhere
// else.
type Visit func(entry string, content []byte, header bool)

// Walk visits every entry of the archive data, whose file name is name, and
// of the archives nested in it, with its path inside the outermost archive
// (b.tar.gz!/c.txt) and its content. A nested archive is visited itself
// before its entries, and an entry may be visited in several parts. total is
// what one scan may still expand; Walk reduces it.
//
// Walk returns the sorted reasons why some of the content was not visited,
// and visits all it can read before and after such a place. It does nothing
// for data that is no archive. It stops when ctx is cancelled, which is no
// reason: the caller has to check ctx.
func Walk(ctx context.Context, name string, data []byte, limits Limits, total *int64, visit Visit) []string {
	w := &walker{ctx: ctx, limits: limits, total: total, visit: visit, reasons: map[string]bool{}}
	// The only errors are a limit, which is a reason already, and that of
	// ctx.
	_ = w.archive("", path.Base(name), data, 1)
	return slices.Sorted(maps.Keys(w.reasons))
}

type walker struct {
	ctx     context.Context
	limits  Limits
	total   *int64
	visit   Visit
	entries int
	bytes   int64
	parts   int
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
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if w.entries >= w.limits.Entries {
		return w.tooManyEntries()
	}
	w.entries++
	return nil
}

func (w *walker) tooManyEntries() error {
	return w.limit(fmt.Sprintf("%d entries", w.limits.Entries))
}

// left is the size of the content that may still be expanded.
func (w *walker) left() int64 { return min(w.limits.Bytes-w.bytes, *w.total) }

// charge counts n expanded bytes and returns how many of them are too many,
// with the limit as the error then.
func (w *walker) charge(n int64) (int64, error) {
	over := max(0, n-w.left())
	w.bytes += n - over
	*w.total -= n - over
	switch {
	case over == 0:
		return 0, nil
	case *w.total <= 0:
		return over, w.limit(size(MaxTotal) + " of expanded content in one scan")
	default:
		return over, w.limit(size(w.limits.Bytes) + " of expanded content")
	}
}

// read reads r to its end within the limits. The data that was read before
// an error is returned with it.
func (w *walker) read(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, w.left()+1))
	over, limit := w.charge(int64(len(data)))
	if limit != nil {
		return data[:int64(len(data))-over], limit
	}
	return data, err
}

func size(n int64) string {
	if n >= 1<<30 && n%(1<<30) == 0 {
		return strconv.FormatInt(n>>30, 10) + " GiB"
	}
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
	w.visit(entry, data, false)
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
	// A zstd file can start with a frame to skip, whose magic number ends in
	// any digit.
	if len(data) >= 4 && data[0]&0xf0 == 0x50 && string(data[1:4]) == "\x2a\x4d\x18" {
		return "zstd"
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
	switch format := signature(data); format {
	case "zip", "":
		if format == "" && isTar(data) {
			return w.tars(prefix, name, data, level, tarMode{counted: level > 1})
		}
		return w.zip(prefix, name, data, level)
	case "gzip":
		return w.compressed(prefix, name, format, data, level)
	case "bzip2":
		if err := w.compressed(prefix, name, format, data, level); err != nil {
			return err
		}
	default:
		w.problem("unsupported format " + format)
	}
	if zipEnd(data) >= 0 {
		return w.zip(prefix, name, data, level)
	}
	return nil
}

// more walks data that lies in the same file as an archive, before or behind
// it, when it is an archive too. It reports whether it is one.
func (w *walker) more(prefix, name string, data []byte, level int) (bool, error) {
	data = bytes.TrimLeft(data, "\x00")
	if !recognized(data) {
		return false, nil
	}
	if w.parts++; w.parts > maxParts {
		w.problem(ReasonOutside)
		return true, nil
	}
	return true, w.archive(prefix, name, data, level)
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

// Signatures of the records of a zip file.
var (
	zipLocal   = []byte("PK\x03\x04")
	zipCentral = []byte("PK\x01\x02")
)

// zip walks a zip file. Data that has the end record of one, but neither
// starts like a zip nor holds another record of one, is a plain file and not
// a damaged archive.
func (w *walker) zip(prefix, name string, data []byte, level int) error {
	if end := zipEnd(data); end >= 0 && directoryAbove(data, end, directoryFactor*w.limits.Entries) {
		return w.tooManyEntries()
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		if signature(data) == "zip" || zipEnd(data) >= 0 && (bytes.Contains(data, zipLocal) || bytes.Contains(data, zipCentral)) {
			w.problem(ReasonDamaged)
		}
		return nil
	}
	r.RegisterDecompressor(zip.Deflate, func(in io.Reader) io.ReadCloser {
		br := bufio.NewReader(in)
		return &deflated{ReadCloser: flate.NewReader(br), in: br, w: w}
	})
	for _, f := range r.File {
		if err := w.entry(); err != nil {
			return err
		}
		dir := strings.HasSuffix(f.Name, "/")
		w.metadata(f.Name, dir)
		if dir && f.UncompressedSize64 == 0 {
			// archive/zip does not open it. An empty stream of any method
			// takes a few bytes.
			if f.CompressedSize64 > 16 || f.Method == zip.Store && f.CompressedSize64 > 0 {
				w.problem(ReasonOutside)
			}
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
	return w.zipGaps(prefix, name, data, r.File, level)
}

// directoryAbove reports whether the directory of a zip file with the end
// record at end has more than limit records. It looks where archive/zip does:
// at the place that follows from the size of the directory and at its offset,
// in the end record and in the one of zip64. Records that are the content of
// an entry, such as a stored zip, do not count.
func directoryAbove(data []byte, end, limit int) bool {
	le := binary.LittleEndian
	starts := []uint64{uint64(end) - uint64(le.Uint32(data[end+12:])), uint64(le.Uint32(data[end+16:]))} //nolint:gosec // end is a position
	if at := end - 20; at >= 0 && bytes.HasPrefix(data[at:], []byte("PK\x06\x07")) {
		p := le.Uint64(data[at+8:])
		// archive/zip accepts the record anywhere in the file, but looks for
		// it only when a field of the end record is a marker.
		rec := data[end:]
		marker := le.Uint16(rec[10:]) == 0xffff || le.Uint32(rec[12:]) == 0xffff || le.Uint32(rec[12:]) == 0xffffffff || le.Uint32(rec[16:]) == 0xffffffff
		if n := uint64(len(data)); marker && p <= n && n-p >= 56 && bytes.HasPrefix(data[p:], []byte("PK\x06\x06")) {
			starts = append(starts, p-le.Uint64(data[p+40:]), le.Uint64(data[p+48:]))
		}
	}
	for _, s := range starts {
		// A size above the position wraps around and is no place in data.
		if s >= uint64(len(data)) {
			continue
		}
		left := data[s:]
		for n := 0; len(left) >= 46 && bytes.HasPrefix(left, zipCentral); {
			if n++; n > limit {
				return true
			}
			size := 46 + int(le.Uint16(left[28:])) + int(le.Uint16(left[30:])) + int(le.Uint16(left[32:]))
			left = left[min(size, len(left)):]
		}
	}
	return false
}

// deflated reads the content of a zip entry and reports data that the entry
// claims, but that lies behind the end of its stream.
type deflated struct {
	io.ReadCloser
	in *bufio.Reader
	w  *walker
}

func (d *deflated) Read(p []byte) (int, error) {
	n, err := d.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		if _, perr := d.in.Peek(1); perr == nil {
			d.w.problem(ReasonOutside)
		}
	}
	return n, err
}

// zipGaps looks at the parts of a zip file that belong to no entry of its
// directory: before, between and behind the entries, and behind the end
// record. They can hold another archive, which is walked. An entry there is
// one that the directory does not name: its raw bytes are scanned, but
// nothing expands them.
func (w *walker) zipGaps(prefix, name string, data []byte, files []*zip.File, level int) error {
	type span struct{ from, to int }
	var spans []span
	for _, f := range files {
		body, err := f.DataOffset()
		if err != nil || body > int64(len(data)) {
			// DataOffset trusts the lengths in the local header.
			w.problem(ReasonDamaged)
			continue
		}
		// The local header ends where the body starts and holds two fields
		// of up to 64 KiB.
		low := max(0, int(body)-30-2*(1<<16))
		from := bytes.LastIndex(data[low:body], zipLocal)
		size := len(data) - int(body)
		if n := f.CompressedSize64; n < uint64(max(0, size)) { //nolint:gosec // not negative
			size = int(n) //nolint:gosec // smaller than size
		}
		spans = append(spans, span{low + max(0, from), int(body) + size})
	}
	directory, behind := len(data), len(data)
	if end := zipEnd(data); end >= 0 {
		directory = end
		if n := int(binary.LittleEndian.Uint32(data[end+12:])); n <= end {
			directory = end - n
		}
		behind = end + zipEndLen + int(binary.LittleEndian.Uint16(data[end+zipEndCommentN:]))
	}
	slices.SortFunc(spans, func(a, b span) int { return a.from - b.from })
	spans = append(spans, span{directory, behind}, span{len(data), len(data)})
	at := 0
	for _, s := range spans {
		if gap := data[min(at, s.from):s.from]; len(gap) > 0 {
			if err := w.gap(prefix, name, gap, level); err != nil {
				return err
			}
		}
		at = max(at, s.to)
	}
	return nil
}

// gap walks an archive between the entries of a zip file and reports an
// entry there.
func (w *walker) gap(prefix, name string, data []byte, level int) error {
	// A record of 16 or 24 bytes can follow an entry whose size was not
	// known when it was written.
	starts := []int{0}
	if bytes.HasPrefix(data, []byte("PK\x07\x08")) {
		starts = []int{16, 24}
	}
	for _, n := range starts {
		part := data[min(n, len(data)):]
		if bytes.HasPrefix(part, zipLocal) && zipEnd(part) < 0 {
			break
		}
		if found, err := w.more(prefix, name, part, level); found || err != nil {
			return err
		}
	}
	if bytes.Contains(data, zipLocal) {
		w.problem(ReasonOutside)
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
		w.visit(entry, content, false)
		return err
	}
	return w.content(entry, content, level)
}

func entryName(name string) string { return strings.TrimPrefix(name, "./") }

// compressed walks a gzip or bzip2 stream: a tar at the same level, or one
// file.
func (w *walker) compressed(prefix, name, format string, data []byte, level int) error {
	content, rest, err := w.expand(format, data)
	cut := errors.Is(err, errLimit)
	if err != nil && !cut {
		w.problem(ReasonDamaged)
	}
	if isTar(content) {
		if terr := w.tars(prefix, tarName(name), content, level, tarMode{counted: true, stream: prefix + tarName(name), cut: cut}); terr != nil {
			return terr
		}
	} else if len(content) > 0 || err == nil {
		if cerr := w.entry(); cerr != nil {
			return cerr
		}
		entry := prefix + strings.TrimSuffix(strings.TrimSuffix(name, ".gz"), ".bz2")
		if cut {
			w.visit(entry, content, false)
		} else if cerr := w.content(entry, content, level); cerr != nil {
			return cerr
		}
	}
	if cut {
		return err
	}
	if len(rest) == 0 {
		return nil
	}
	found, err := w.more(prefix, name, rest, level)
	if !found {
		w.problem(ReasonDamaged)
	}
	return err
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

// expand returns the content of a compressed stream and what follows it.
func (w *walker) expand(format string, data []byte) (content, rest []byte, err error) {
	if format == "bzip2" {
		content, err = w.read(bzip2.NewReader(bytes.NewReader(data)))
		return content, nil, err
	}
	// The members of a gzip file are read one by one, because gzip accepts
	// zeros behind the last one, which compress/gzip does not.
	src := bytes.NewReader(data)
	end := len(bytes.TrimRight(data, "\x00"))
	r, err := gzip.NewReader(src)
	for err == nil {
		if err = w.ctx.Err(); err != nil {
			break
		}
		r.Multistream(false)
		var part []byte
		part, err = w.read(r)
		if content == nil {
			content = part
		} else {
			content = append(content, part...)
		}
		if err != nil {
			break
		}
		at := len(data) - src.Len()
		if at >= end {
			return content, nil, nil
		}
		if !bytes.HasPrefix(data[at:], []byte("\x1f\x8b")) {
			return content, data[at:], nil
		}
		err = r.Reset(src)
	}
	return content, nil, err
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

// tars walks a tar file, or several in a row, and an archive behind them.
func (w *walker) tars(prefix, name string, data []byte, level int, mode tarMode) error {
	used, err := w.tar(prefix, data, level, mode)
	if err != nil || mode.cut {
		return err
	}
	_, err = w.more(prefix, name, data[used:], level)
	return err
}

// tar walks tar files and returns how many bytes of data belong to them.
func (w *walker) tar(prefix string, data []byte, level int, mode tarMode) (int, error) {
	src := bytes.NewReader(data)
	// tar.Reader reads whole blocks from src, so the position is exact.
	used := func() int { return len(data) - src.Len() }
	// rest visits what is left of a stream from position from on.
	rest := func(from int) {
		if left := data[from:]; mode.stream != "" && len(bytes.Trim(left, "\x00")) > 0 {
			w.visit(mode.stream, left, false)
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
				// The header as it is in the stream, with every record and
				// field that the reader drops, and as the reader sees it.
				w.visit(entry, slices.Concat(data[next:max(next, used())], []byte("\n"+headerText(h))), true)
			}
			if h.Typeflag != tar.TypeDir && h.Size > 0 {
				content, err := w.tarContent(r, src, mode)
				if err := w.member(entry, content, err, level); err != nil {
					return used(), err
				}
				// The rest of the last block is no part of the content.
				at := used()
				if pad := data[at:min(at+(tarBlock-at%tarBlock)%tarBlock, len(data))]; mode.stream != "" && len(bytes.Trim(pad, "\x00")) > 0 {
					w.visit(mode.stream, pad, false)
				}
			}
			next = min(used()+(tarBlock-used()%tarBlock)%tarBlock, len(data))
		}
		// Tars that were put one behind the other hold zero blocks between.
		at := used()
		for at+tarBlock <= len(data) && len(bytes.Trim(data[at:at+tarBlock], "\x00")) == 0 {
			at += tarBlock
		}
		if !isTar(data[at:]) {
			end := used()
			rest(end)
			// These bytes are scanned as they are, but nothing knows their
			// format.
			if left := bytes.TrimLeft(data[end:], "\x00"); len(left) > 0 && !recognized(left) {
				w.problem(ReasonOutside)
			}
			return end, nil
		}
		_, _ = src.Seek(int64(at), io.SeekStart)
	}
}

// tarContent reads the content of a tar entry. src is what r reads from.
func (w *walker) tarContent(r io.Reader, src *bytes.Reader, mode tarMode) ([]byte, error) {
	if !mode.counted {
		return w.read(r)
	}
	// The bytes of the entry are counted, but not the holes of a sparse one:
	// the reader makes zeros of them, as many as the header says.
	before := int64(src.Len())
	content, err := io.ReadAll(io.LimitReader(r, before+w.left()+1))
	holes := int64(len(content)) - (before - int64(src.Len()))
	if over, limit := w.charge(max(0, holes)); limit != nil {
		return content[:int64(len(content))-over], limit
	}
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
