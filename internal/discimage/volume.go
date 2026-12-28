// Package discimage reads decrypted DVD-Video and Blu-ray disc images
// (.iso) without unpacking them. It finds the titles on a disc and the byte
// ranges of the image each one is stored in, so a title can be read, probed
// and streamed as if it were a file of its own while the image stays as it
// is.
//
// The package only reads. It does not decrypt: an image that is still
// copy-protected is refused with ErrEncrypted where the disc says so.
package discimage

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

const sectorSize = 2048

var (
	// ErrNotDisc is an image without a DVD-Video or Blu-ray structure.
	ErrNotDisc = errors.New("discimage: no DVD-Video or Blu-ray structure")
	// ErrEncrypted is an image that is still copy-protected.
	ErrEncrypted = errors.New("discimage: the disc is still copy-protected")
	errCorrupt   = errors.New("discimage: damaged or unsupported disc structure")
)

// Limits on what a crafted image can make the reader allocate or follow.
const (
	maxDirBytes  = 16 << 20
	maxMetaBytes = 32 << 20
	maxExtents   = 1 << 16
)

// Range is a run of bytes of the image.
type Range struct{ Start, Length int64 }

// End is the offset of the first byte after r.
func (r Range) End() int64 { return r.Start + r.Length }

// appendRange adds r, joining it to the last range when they touch.
func appendRange(ranges []Range, r Range) []Range {
	if r.Length <= 0 {
		return ranges
	}
	if n := len(ranges); n > 0 && ranges[n-1].End() == r.Start {
		ranges[n-1].Length += r.Length
		return ranges
	}
	return append(ranges, r)
}

func totalLength(ranges []Range) int64 {
	var n int64
	for _, r := range ranges {
		n += r.Length
	}
	return n
}

// slice returns the part of ranges that covers length bytes from off.
func slice(ranges []Range, off, length int64) ([]Range, error) {
	if off < 0 || length < 0 || off > totalLength(ranges)-length {
		return nil, fmt.Errorf("%w: a range lies outside its file", errCorrupt)
	}
	var out []Range
	for _, r := range ranges {
		if off >= r.Length {
			off -= r.Length
			continue
		}
		if length == 0 {
			break
		}
		n := min(r.Length-off, length)
		out = appendRange(out, Range{r.Start + off, n})
		length -= n
		off = 0
	}
	return out, nil
}

// entry is a file or directory of a volume.
type entry struct {
	name   string
	dir    bool
	size   int64
	ranges []Range // nil for a file kept inline in its UDF file entry
	inline []byte
	icb    longAD // UDF only
}

// volume is the file system of an image.
type volume interface {
	root() entry
	list(dir entry) ([]entry, error)
}

// find walks path below the root, ignoring case.
func find(v volume, path ...string) (entry, []entry, error) {
	at := v.root()
	children, err := v.list(at)
	if err != nil {
		return entry{}, nil, err
	}
	for i, name := range path {
		found := false
		for _, child := range children {
			if strings.EqualFold(child.name, name) {
				at, found = child, true
				break
			}
		}
		if !found {
			return entry{}, nil, fmt.Errorf("%w: %s is missing", ErrNotDisc, strings.Join(path[:i+1], "/"))
		}
		children = nil
		if at.dir {
			if children, err = v.list(at); err != nil {
				return entry{}, nil, err
			}
		}
	}
	return at, children, nil
}

func readRanges(r io.ReaderAt, ranges []Range, limit int64) ([]byte, error) {
	n := totalLength(ranges)
	if n > limit {
		return nil, fmt.Errorf("%w: a structure of %d bytes is too large", errCorrupt, n)
	}
	buf := make([]byte, n)
	at := int64(0)
	for _, rg := range ranges {
		if err := readFull(r, buf[at:at+rg.Length], rg.Start); err != nil {
			return nil, err
		}
		at += rg.Length
	}
	return buf, nil
}

func (e entry) read(r io.ReaderAt) ([]byte, error) {
	if e.inline != nil {
		return e.inline, nil
	}
	return readRanges(r, e.ranges, maxMetaBytes)
}

func readFull(r io.ReaderAt, p []byte, off int64) error {
	n, err := r.ReadAt(p, off)
	if n == len(p) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: the image ends early", errCorrupt)
	}
	return err
}
