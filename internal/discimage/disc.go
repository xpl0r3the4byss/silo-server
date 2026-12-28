package discimage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Kind is the format of a disc.
type Kind string

const (
	DVD    Kind = "dvd"
	Bluray Kind = "bluray"
)

// Title is one playable title of a disc.
type Title struct {
	// Number is the title's place on the disc, from 1.
	Number   int
	Duration time.Duration
	// Chapters are the times the chapters start.
	Chapters []time.Duration
	// Ranges are the bytes of the image that hold the title, in order.
	Ranges []Range
	// Audio are the audio tracks in the order FFmpeg finds them, when the
	// disc describes them.
	Audio []AudioTrack
	// Subtitles are the subtitle tracks of a DVD title in the disc's order.
	Subtitles []SubtitleTrack
	inks      inks // the colors of the subtitles
	height    int  // of the picture, on a DVD
	// Name is the title's path inside the image, with forward slashes. See
	// Disc.name.
	Name string
}

// Size is the title's length in bytes.
func (t Title) Size() int64 { return totalLength(t.Ranges) }

// Disc is the content of an image.
type Disc struct {
	Kind Kind
	// Titles holds the main title first, then the extras in disc order.
	Titles []Title
}

const (
	extension = ".iso"
	// ExtrasDir is the folder the titles besides the main one appear in. The
	// scanner knows the name as a folder of extras.
	ExtrasDir = "Extras"
	// Shorter titles are logos, warnings and menu loops.
	minExtra  = 30 * time.Second
	maxTitles = 200
)

// Read finds the titles of the image r. name is the image's file name.
func Read(r io.ReaderAt, name string) (*Disc, error) {
	d, err := read(r)
	if err != nil {
		return nil, err
	}
	if err := d.arrange(r); err != nil {
		return nil, err
	}
	d.name(strings.TrimSuffix(name, filepath.Ext(name)))
	return d, nil
}

func read(r io.ReaderAt) (*Disc, error) {
	// A Blu-ray has only a UDF volume. A DVD has both kinds; some images
	// carry just one.
	v, udfErr := openUDF(r)
	if udfErr == nil {
		titles, err := blurayTitles(r, v)
		if err == nil {
			return &Disc{Kind: Bluray, Titles: titles}, nil
		}
		if !errors.Is(err, ErrNotDisc) {
			return nil, err
		}
	}
	iso, isoErr := openISO9660(r)
	if isoErr == nil {
		titles, err := dvdTitles(r, iso)
		if err == nil {
			return &Disc{Kind: DVD, Titles: titles}, nil
		}
		isoErr = err
	}
	if udfErr == nil {
		titles, err := dvdTitles(r, v)
		if err == nil {
			return &Disc{Kind: DVD, Titles: titles}, nil
		}
		return nil, err
	}
	return nil, isoErr
}

// arrange puts the main title first and drops repeats and scraps.
func (d *Disc) arrange(r io.ReaderAt) error {
	if len(d.Titles) == 0 {
		return fmt.Errorf("%w: no titles", ErrNotDisc)
	}
	main := 0
	for i, t := range d.Titles {
		if t.Duration > d.Titles[main].Duration {
			main = i
		}
	}
	titles := []Title{d.Titles[main]}
	for i, t := range d.Titles {
		if i == main || t.Duration < minExtra || len(titles) == maxTitles {
			continue
		}
		if !slices.ContainsFunc(titles, func(o Title) bool { return slices.Equal(o.Ranges, t.Ranges) }) {
			titles = append(titles, t)
		}
	}
	d.Titles = titles
	encrypted := dvdEncrypted
	if d.Kind == Bluray {
		encrypted = blurayEncrypted
	}
	locked, err := encrypted(r, titles[0])
	if err != nil {
		return err
	}
	if locked {
		return ErrEncrypted
	}
	for i := range titles {
		if err := sortAudio(r, &titles[i]); err != nil {
			return err
		}
	}
	return nil
}

// name gives every title a path inside the image: the main title is named
// after the image, so it is matched like a movie file of that name, and the
// others are numbered files in an extras folder.
func (d *Disc) name(base string) {
	ext := ".mpg"
	if d.Kind == Bluray {
		ext = ".m2ts"
	}
	for i := range d.Titles {
		if i == 0 {
			d.Titles[i].Name = base + ext
		} else {
			d.Titles[i].Name = fmt.Sprintf("%s/Title %02d%s", ExtrasDir, d.Titles[i].Number, ext)
		}
	}
}

// IsImage reports whether path has the extension of a disc image.
func IsImage(path string) bool { return strings.EqualFold(filepath.Ext(path), extension) }

// Split parts the path of a title into its image and its name inside it. It
// looks only at the spelling: a folder can also be called something.iso.
func Split(path string) (image, name string, ok bool) {
	for at := 0; at < len(path); {
		i := strings.IndexByte(path[at:], filepath.Separator)
		if i < 0 {
			return "", "", false
		}
		if head := path[:at+i]; IsImage(head) && at+i+1 < len(path) {
			return head, filepath.ToSlash(path[at+i+1:]), true
		}
		at += i + 1
	}
	return "", "", false
}

func equalName(a, b string) bool { return strings.EqualFold(a, b) }

type cached struct {
	size int64
	mod  time.Time
	disc *Disc
	err  error
}

var (
	cacheMu sync.Mutex
	cache   = map[string]cached{}
)

const maxCached = 512

// Open returns the content of the image file at path. It is kept until the
// file changes, as every read of a title starts here.
func Open(path string) (*Disc, os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: not a file", ErrNotDisc)
	}
	cacheMu.Lock()
	c, ok := cache[path]
	cacheMu.Unlock()
	if ok && c.size == info.Size() && c.mod.Equal(info.ModTime()) {
		return c.disc, info, c.err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	disc, err := Read(f, filepath.Base(path))
	// Only what the content decides is kept: a failed read may work later.
	if err == nil || errors.Is(err, ErrNotDisc) || errors.Is(err, ErrEncrypted) || errors.Is(err, errCorrupt) {
		cacheMu.Lock()
		if len(cache) >= maxCached {
			clear(cache)
		}
		cache[path] = cached{info.Size(), info.ModTime(), disc, err}
		cacheMu.Unlock()
	}
	return disc, info, err
}

// Lookup finds the title at a path made of an image and a title's name.
func Lookup(path string) (image string, title Title, info os.FileInfo, err error) {
	image, name, ok := Split(path)
	if !ok {
		return "", Title{}, nil, os.ErrNotExist
	}
	disc, info, err := Open(image)
	if err != nil {
		return "", Title{}, nil, err
	}
	for _, t := range disc.Titles {
		if t.Name == name {
			return image, t, titleInfo{info, filepath.Base(path), t.Size()}, nil
		}
	}
	return "", Title{}, nil, fmt.Errorf("%s: %w", name, os.ErrNotExist)
}

// titleInfo describes a title as a file of the image's age.
type titleInfo struct {
	os.FileInfo
	name string
	size int64
}

func (i titleInfo) Name() string { return i.name }
func (i titleInfo) Size() int64  { return i.size }

// Sys is nil: the image's inode would make all its titles look like one file.
func (i titleInfo) Sys() any { return nil }

// File reads one title.
type File struct {
	*rangeReader
	f    *os.File
	info os.FileInfo
}

// OpenTitle opens the title at path for reading.
func OpenTitle(path string) (*File, error) {
	image, t, info, err := Lookup(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(image)
	if err != nil {
		return nil, err
	}
	return &File{newRangeReader(f, t.Ranges), f, info}, nil
}

func (f *File) Close() error               { return f.f.Close() }
func (f *File) Stat() (os.FileInfo, error) { return f.info, nil }

// rangeReader presents ranges of r as one run of bytes.
type rangeReader struct {
	r      io.ReaderAt
	ranges []Range
	ends   []int64 // where each range ends in the run
}

func newRangeReader(r io.ReaderAt, ranges []Range) *rangeReader {
	ends := make([]int64, len(ranges))
	var n int64
	for i, rg := range ranges {
		n += rg.Length
		ends[i] = n
	}
	return &rangeReader{r, ranges, ends}
}

func (r *rangeReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("discimage: negative offset")
	}
	done := 0
	for i := sort.Search(len(r.ends), func(i int) bool { return r.ends[i] > off }); done < len(p); i++ {
		if i == len(r.ranges) {
			return done, io.EOF
		}
		left := r.ends[i] - off
		n := min(int64(len(p)-done), left)
		got, err := r.r.ReadAt(p[done:done+int(n)], r.ranges[i].End()-left)
		done += got
		off += int64(got)
		if int64(got) < n {
			if err == nil || errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return done, err
		}
	}
	return done, nil
}

// maxInputPart is the longest part of an image to read as one FFmpeg subfile.
// Up to FFmpeg 9.0 a subfile cannot seek past 2 GiB of itself: it cuts the
// position to 32 bits. Longer ranges are given as several.
const maxInputPart = 1 << 30

// maxInputRanges bounds the length of the URL FFmpegInput builds.
const maxInputRanges = 512

// FFmpegInput returns the FFmpeg URL that reads a title straight from its
// image, and the protocols FFmpeg needs for it.
func FFmpegInput(image string, t Title) (url, protocols string, err error) {
	if len(t.Ranges) > maxInputRanges {
		return "", "", fmt.Errorf("%w: a title in %d pieces", errCorrupt, len(t.Ranges))
	}
	part := func(r Range) string {
		return fmt.Sprintf("subfile,,start,%d,end,%d,,:file:%s", r.Start, r.End(), image)
	}
	// The concat protocol splits at every | and has no way to escape one.
	unsplittable := strings.Contains(image, "|")
	var parts []string
	for _, r := range t.Ranges {
		for r.Length > maxInputPart && !unsplittable {
			parts = append(parts, part(Range{r.Start, maxInputPart}))
			r = Range{r.Start + maxInputPart, r.Length - maxInputPart}
		}
		parts = append(parts, part(r))
	}
	if len(parts) == 1 {
		return parts[0], "file,subfile", nil
	}
	if unsplittable {
		return "", "", fmt.Errorf("%w: a title in several pieces cannot be read from an image with | in its path", errCorrupt)
	}
	return "concat:" + strings.Join(parts, "|"), "file,subfile,concat", nil
}
