package discimage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// ErrNoMenu is a disc without a menu this package can run.
var ErrNoMenu = errors.New("discimage: the disc has no menu")

// HasMenu reports whether path is the main title of an image that may have
// menus to show: those of a DVD, told from a Blu-ray by the title's extension.
func HasMenu(path string) bool {
	image, name, ok := Split(path)
	return ok && equalName(name, strings.TrimSuffix(filepath.Base(image), filepath.Ext(image))+".mpg")
}

// Player runs a DVD the way a DVD player does: it executes the programs on
// the disc, which decide what is on screen and what each button does.
//
// It decides and does not play. Every call returns the Screen to show next;
// the caller shows it and reports back what the viewer did. A long title is
// handed over whole, so the caller plays it like any other video.
//
// Not covered: buttons over a running title, angles other than the first,
// and countdowns a program sets for itself.
type Player struct {
	mu   sync.Mutex
	disc dvdDisc
	playerState
}

// playerState is what changes as the disc plays.
type playerState struct {
	regs    registers
	at      place
	pgc     *chain
	cell    int // index of the cell on screen
	resume  *resumePoint
	current Screen
	video   []Range // of the current clip
	// toChapter is set when the last jump was to a chapter.
	toChapter bool
}

type domain int

const (
	firstPlay domain = iota
	managerMenu
	setMenu
	inTitle
)

type place struct {
	domain domain
	set    int
	chain  int
}

type resumePoint struct {
	at     place
	cell   int
	titles [4]uint16
	offset time.Duration
}

// ScreenKind says what a Screen is.
type ScreenKind string

const (
	// ScreenClip is a piece of video from the disc: a menu, a logo.
	ScreenClip ScreenKind = "clip"
	// ScreenTitle is a title of the disc, to play as a video of its own.
	ScreenTitle ScreenKind = "title"
	// ScreenStop is the end: the disc has nothing more to show.
	ScreenStop ScreenKind = "stop"
)

// Screen is what the disc wants shown.
type Screen struct {
	Kind ScreenKind `json:"kind"`
	// Clip names the video of a clip. The same clip has the same name each
	// time, so a menu that loops need not be loaded again.
	Clip string `json:"clip,omitempty"`
	// Hold is how long the last picture stays when the clip ends: 0 for not
	// at all, -1 until the viewer presses a button.
	Hold int `json:"hold"`
	// Selected is the highlighted button, from 1.
	Selected int `json:"selected,omitempty"`
	// Title is the path of a title inside the image and Start where to start
	// it, in seconds.
	Title string  `json:"title,omitempty"`
	Start float64 `json:"start"`
	// Chapter is set when the disc went to a chapter, as a scene menu does,
	// and not to the title as a whole.
	Chapter bool `json:"chapter,omitempty"`
	// Audio and Subtitle are the track numbers the disc's settings menus
	// chose, from 0, or -1 when they chose none. Subtitle is -2 for off.
	Audio    int `json:"audio"`
	Subtitle int `json:"subtitle"`
}

// dvdDisc is the navigation data of a disc.
type dvdDisc struct {
	r      io.ReaderAt
	files  []entry
	vmg    []byte
	sets   map[int][]byte
	titles []Title // as Disc.Titles
}

// NewPlayer starts the DVD in the image r. disc is what Read found in it.
func NewPlayer(r io.ReaderAt, disc *Disc) (*Player, error) {
	if disc.Kind != DVD {
		return nil, ErrNoMenu
	}
	var v volume
	v, err := openISO9660(r)
	if err != nil {
		if v, err = openUDF(r); err != nil {
			return nil, err
		}
	}
	_, files, err := find(v, "VIDEO_TS")
	if err != nil {
		return nil, err
	}
	p := &Player{disc: dvdDisc{r: r, files: files, sets: map[int][]byte{}, titles: disc.Titles}, playerState: playerState{regs: newRegisters()}}
	if p.disc.vmg, err = p.disc.load("VIDEO_TS.IFO", "DVDVIDEO-VMG"); err != nil {
		return nil, err
	}
	return p, nil
}

func (d *dvdDisc) load(name, magic string) ([]byte, error) {
	for _, f := range d.files {
		if !equalName(f.name, name) {
			continue
		}
		b, err := f.read(d.r)
		if err != nil {
			return nil, err
		}
		if len(b) < 0x400 || string(b[:len(magic)]) != magic {
			return nil, fmt.Errorf("%w: bad %s", errCorrupt, name)
		}
		return b, nil
	}
	return nil, fmt.Errorf("%w: %s is missing", errCorrupt, name)
}

func (d *dvdDisc) set(n int) ([]byte, error) {
	if b, ok := d.sets[n]; ok {
		return b, nil
	}
	b, err := d.load(fmt.Sprintf("VTS_%02d_0.IFO", n), "DVDVIDEO-VTS")
	if err != nil {
		return nil, err
	}
	d.sets[n] = b
	return b, nil
}

// table returns the program chains of a place, and the video they play.
func (d *dvdDisc) table(at place) (chains []byte, video []Range, header []byte, err error) {
	ifo, pointer, attributes := d.vmg, 0xC8, 0x100
	name := func(n string) bool { return equalName(n, "VIDEO_TS.VOB") }
	if at.domain != managerMenu {
		if ifo, err = d.set(at.set); err != nil {
			return nil, nil, nil, err
		}
		pointer = 0xD0
		name = func(n string) bool { return equalName(n, fmt.Sprintf("VTS_%02d_0.VOB", at.set)) }
	}
	if at.domain == inTitle {
		pointer, attributes = 0xCC, 0x200
		name = func(n string) bool {
			return len(n) == 12 && equalName(n[:7], fmt.Sprintf("VTS_%02d_", at.set)) && equalName(n[8:], ".VOB") && n[7] >= '1' && n[7] <= '9'
		}
	}
	var parts []entry
	for _, f := range d.files {
		if name(f.name) {
			parts = append(parts, f)
		}
	}
	slices.SortFunc(parts, func(a, b entry) int { return int(a.name[len(a.name)-5]) - int(b.name[len(b.name)-5]) })
	for _, f := range parts {
		for _, r := range f.ranges {
			video = appendRange(video, r)
		}
	}
	sector := int64(binary.BigEndian.Uint32(ifo[pointer:]))
	if sector == 0 {
		return nil, nil, nil, fmt.Errorf("%w: no program chains", errCorrupt)
	}
	b, err := from(ifo, sector*sectorSize, 8)
	if err != nil {
		return nil, nil, nil, err
	}
	header = ifo[attributes:]
	if at.domain == inTitle {
		return b, video, header, nil
	}
	// Menus come in languages. English, or else the first.
	var pick int64
	for i := range int64(binary.BigEndian.Uint16(b)) {
		unit, err := from(b, 8+8*i, 8)
		if err != nil {
			break
		}
		if i == 0 || string(unit[:2]) == "en" {
			pick = int64(binary.BigEndian.Uint32(unit[4:]))
		}
	}
	if pick == 0 {
		return nil, nil, nil, fmt.Errorf("%w: no menus", errCorrupt)
	}
	b, err = from(b, pick, 8)
	return b, video, header, err
}

// Start inserts the disc.
func (p *Player) Start() (Screen, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.follow(link{kind: jumpFirstPlay})
}

// Current is the screen last returned.
func (p *Player) Current() Screen {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current
}

// Highlight records the button the viewer moved to, which the disc's programs
// can read when the clip ends.
func (p *Player) Highlight(button int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current.Kind == ScreenClip && button >= 1 && button <= 36 {
		p.regs.system[regButton] = uint16(button) << 10
	}
}

// Finished reports that the current screen has played to its end, with the
// time it holds its last picture.
func (p *Player) Finished() (Screen, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pgc == nil || p.current.Kind == ScreenStop {
		return p.current, nil
	}
	if p.current.Kind == ScreenTitle {
		p.cell = len(p.pgc.cells) - 1
	}
	if p.at.domain == inTitle {
		return p.follow(p.afterCell())
	}
	return p.skipWarnings(p.follow(p.afterCell()))
}

// Press activates a button of the current clip.
func (p *Player) Press(button int, layout *Layout) (Screen, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current.Kind != ScreenClip || layout == nil || button < 1 || button > len(layout.Buttons) {
		return p.current, nil
	}
	p.regs.system[regButton] = uint16(button) << 10
	p.current.Selected = button
	l := p.regs.run([]command{layout.Buttons[button-1].command})
	if l.kind == linkNone {
		return p.current, nil
	}
	return p.skipWarnings(p.follow(l))
}

// skipWarnings goes straight to the title a menu led to, past the copyright
// warnings discs put in front of it: clips the viewer can do nothing in. What
// plays when the disc is inserted, or leads to another menu, is kept.
func (p *Player) skipWarnings(s Screen, err error) (Screen, error) {
	const longest = time.Minute // of all of them together
	if err != nil || s.Kind != ScreenClip || p.at.domain != inTitle {
		return s, err
	}
	before := p.playerState
	var length time.Duration
	for {
		c := p.pgc.cells[p.cell]
		if length += c.duration; length > longest || c.still == 255 { // 255 waits for the viewer
			break
		}
		if _, layout, err := p.clip(); err != nil || len(layout.Buttons) > 0 {
			break
		}
		next, err := p.follow(p.afterCell())
		if err == nil && next.Kind == ScreenTitle {
			return next, nil
		}
		if err != nil || next.Kind == ScreenStop || p.at.domain != inTitle {
			break
		}
	}
	p.playerState = before
	return s, nil
}

// Menu is the menu key of the remote. at is where the current title is.
func (p *Player) Menu(at time.Duration) (Screen, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	const root = 3
	l := link{kind: jumpSetMenu, a: root}
	if p.at.domain == inTitle {
		l.call = true
	}
	if p.at.set == 0 {
		l = link{kind: jumpManagerMenu, a: 2}
	}
	before := p.playerState
	s, err := p.follow(l)
	if err != nil || s.Kind == ScreenStop {
		// Some discs only have the main menu.
		p.playerState = before
		l.kind, l.a = jumpManagerMenu, 2
		s, err = p.follow(l)
	}
	if err != nil {
		p.playerState = before
		return p.current, err
	}
	if l.call && p.resume != nil {
		p.resume.offset = at
	}
	return s, nil
}

// Back returns to a menu shown before, as it was then. What the viewer has
// chosen since stays: the audio, the subtitles and the angle.
func (p *Player) Back(to *Player) (Screen, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	to.mu.Lock()
	defer to.mu.Unlock()
	if to.current.Kind != ScreenClip {
		return p.current, ErrBadState
	}
	now, resume := p.regs, p.resume
	p.playerState = to.playerState
	for _, n := range []int{regAudio, regSubpicture, regAngle} {
		p.regs.system[n] = now.system[n]
	}
	p.resume = resume
	return p.current, nil
}

// afterCell is where the disc goes when the current cell ends.
func (p *Player) afterCell() link {
	if c := p.pgc.cells[p.cell].command; c > 0 && c <= len(p.pgc.inner) {
		if l := p.regs.run(p.pgc.inner[c-1 : c]); l.kind != linkNone {
			return l
		}
	}
	for next := p.cell + 1; next < len(p.pgc.cells); next++ {
		if !p.pgc.cells[next].skip {
			return link{kind: linkCell, a: next + 1}
		}
	}
	return link{kind: linkTailPGC}
}

// follow goes where l leads until there is something to show.
func (p *Player) follow(l link) (Screen, error) {
	// Programs hand over to each other a few times; a disc that never shows
	// anything is stopped.
	for range 2000 {
		if l.button != 0 {
			p.regs.system[regButton] = uint16(l.button) << 10
		}
		shown, next, err := p.step(l)
		if err != nil {
			return Screen{}, err
		}
		if shown {
			return p.current, nil
		}
		l = next
	}
	return Screen{}, fmt.Errorf("%w: the disc's programs go in circles", errCorrupt)
}

func (p *Player) stop() (bool, link, error) {
	p.current = Screen{Kind: ScreenStop, Audio: -1, Subtitle: -1}
	return true, link{}, nil
}

// step takes one step. It reports whether there is a screen to show, or
// returns the next link.
func (p *Player) step(l link) (bool, link, error) {
	if l.call && p.at.domain == inTitle && p.pgc != nil {
		p.resume = &resumePoint{at: p.at, cell: p.cell, titles: [4]uint16(p.regs.system[regTitle : regPart+1])}
		if l.resume > 0 {
			p.resume.cell = l.resume - 1
			p.resume.offset = p.offset(p.resume.cell)
		}
	}
	program := func() int {
		n := 1
		for i, first := range p.pgc.programs {
			if first <= p.cell+1 {
				n = i + 1
			}
		}
		return n
	}
	switch l.kind {
	case jumpSetPart, linkPart:
		p.toChapter = true
	case jumpTitle, jumpSetTitle, jumpManagerMenu, jumpSetMenu, jumpManagerPGC:
		p.toChapter = false
	}
	switch l.kind {
	case jumpExit:
		return p.stop()
	case jumpFirstPlay:
		at := int64(binary.BigEndian.Uint32(p.disc.vmg[0x84:]))
		p.at = place{domain: firstPlay, set: p.at.set}
		b, err := from(p.disc.vmg, at, 0xEC)
		if at == 0 || err != nil {
			return false, link{kind: jumpTitle, a: 1}, nil
		}
		if p.pgc, err = parseChainAt(b); err != nil {
			return false, link{}, err
		}
		if next := p.regs.run(p.pgc.pre); next.kind != linkNone {
			return false, next, nil
		}
		return false, link{kind: jumpTitle, a: 1}, nil
	case jumpManagerMenu, jumpSetMenu, jumpManagerPGC:
		at := place{domain: managerMenu, set: p.at.set}
		if l.kind == jumpSetMenu {
			at.domain = setMenu
			if l.b != 0 {
				at.set = l.b
				p.regs.system[regTitleInSet] = uint16(max(l.c, 1))
			}
			at.set = max(at.set, 1)
		}
		if at.chain = l.a; l.kind != jumpManagerPGC {
			table, _, _, err := p.disc.table(at)
			if err != nil {
				return false, link{}, err
			}
			at.chain = 1
			for n := 1; n <= int(binary.BigEndian.Uint16(table)); n++ {
				if c, err := parseChain(table, n); err == nil && int(c.entry) == l.a {
					at.chain = n
					break
				}
			}
		}
		return p.enter(at, 0)
	case jumpTitle:
		table, err := from(p.disc.vmg, int64(binary.BigEndian.Uint32(p.disc.vmg[0xC4:]))*sectorSize, 8)
		if err != nil {
			return false, link{}, err
		}
		if l.a < 1 || l.a > int(binary.BigEndian.Uint16(table)) {
			return p.stop()
		}
		rec, err := from(table, int64(8+12*(l.a-1)), 12)
		if err != nil {
			return false, link{}, err
		}
		p.regs.system[regTitle] = uint16(l.a)
		p.at.set = int(rec[6])
		return p.part(int(rec[7]), 1)
	case jumpSetTitle:
		return p.part(l.a, 1)
	case jumpSetPart:
		return p.part(l.a, l.b)
	case linkPart:
		return p.part(int(p.regs.system[regTitleInSet]), l.a)
	case linkPGC:
		return p.enter(place{p.at.domain, p.at.set, l.a}, 0)
	case linkResume:
		r := p.resume
		if r == nil {
			return p.stop()
		}
		p.resume = nil
		table, _, _, err := p.disc.table(r.at)
		if err != nil {
			return false, link{}, err
		}
		if p.pgc, err = parseChain(table, r.at.chain); err != nil {
			return false, link{}, err
		}
		p.at = r.at
		copy(p.regs.system[regTitle:], r.titles[:])
		if r.cell >= len(p.pgc.cells) {
			return false, link{kind: linkTailPGC}, nil
		}
		shown, next, err := p.show(r.cell)
		if p.current.Kind == ScreenTitle && r.offset > 0 {
			p.current.Start = r.offset.Seconds()
		}
		return shown, next, err
	}
	if p.pgc == nil {
		return p.stop()
	}
	switch l.kind {
	case linkTopCell:
		return p.show(p.cell)
	case linkNextCell:
		return p.show(p.cell + 1)
	case linkPrevCell:
		return p.show(max(p.cell-1, 0))
	case linkCell:
		return p.show(l.a - 1)
	case linkTopProgram, linkNextProgram, linkPrevProgram, linkProgram:
		n := map[linkKind]int{linkTopProgram: program(), linkNextProgram: program() + 1, linkPrevProgram: max(program()-1, 1), linkProgram: l.a}[l.kind]
		if n < 1 || n > len(p.pgc.programs) {
			return false, link{kind: linkTailPGC}, nil
		}
		return p.show(p.pgc.programs[n-1] - 1)
	case linkTopPGC:
		return p.enter(p.at, 0)
	case linkNextPGC, linkPrevPGC, linkUpPGC:
		n := map[linkKind]int{linkNextPGC: p.pgc.next, linkPrevPGC: p.pgc.prev, linkUpPGC: p.pgc.up}[l.kind]
		if n == 0 {
			return p.stop()
		}
		return p.enter(place{p.at.domain, p.at.set, n}, 0)
	case linkTailPGC:
		if next := p.regs.run(p.pgc.post); next.kind != linkNone {
			return false, next, nil
		}
		return false, link{kind: linkNextPGC}, nil
	}
	return p.stop()
}

// part goes to a chapter of a title of the current title set.
func (p *Player) part(title, part int) (bool, link, error) {
	ifo, err := p.disc.set(max(p.at.set, 1))
	if err != nil {
		return false, link{}, err
	}
	chain, program, err := chapter(ifo, title, max(part, 1))
	if err != nil {
		return p.stop()
	}
	p.regs.system[regTitleInSet], p.regs.system[regPart] = uint16(title), uint16(part)
	if n, ok := p.disc.titleNumber(p.at.set, title); ok {
		p.regs.system[regTitle] = uint16(n)
	}
	return p.enter(place{inTitle, max(p.at.set, 1), chain}, program)
}

// chapter finds the program chain and program of a title's chapter.
func chapter(ifo []byte, title, part int) (chain, program int, err error) {
	parts, err := from(ifo, int64(binary.BigEndian.Uint32(ifo[0xC8:]))*sectorSize, 8)
	if err != nil {
		return 0, 0, err
	}
	if title < 1 || title > int(binary.BigEndian.Uint16(parts)) {
		return 0, 0, fmt.Errorf("%w: title %d", errCorrupt, title)
	}
	at, err := from(parts, int64(8+4*(title-1)), 4)
	if err != nil {
		return 0, 0, err
	}
	b, err := from(parts, int64(binary.BigEndian.Uint32(at))+int64(4*(part-1)), 4)
	if err != nil {
		return 0, 0, err
	}
	return int(binary.BigEndian.Uint16(b)), int(binary.BigEndian.Uint16(b[2:])), nil
}

// titleNumber is the disc-wide number of a title of a set.
func (d *dvdDisc) titleNumber(set, title int) (int, bool) {
	table, err := from(d.vmg, int64(binary.BigEndian.Uint32(d.vmg[0xC4:]))*sectorSize, 8)
	if err != nil {
		return 0, false
	}
	for i := range int(binary.BigEndian.Uint16(table)) {
		rec, err := from(table, int64(8+12*i), 12)
		if err != nil {
			break
		}
		if int(rec[6]) == set && int(rec[7]) == title {
			return i + 1, true
		}
	}
	return 0, false
}

// enter starts a program chain at a program, or at its start.
func (p *Player) enter(at place, program int) (bool, link, error) {
	table, _, _, err := p.disc.table(at)
	if err != nil {
		return false, link{}, err
	}
	pgc, err := parseChain(table, at.chain)
	if err != nil {
		return false, link{}, err
	}
	p.at, p.pgc, p.cell = at, pgc, 0
	if at.domain == inTitle {
		p.regs.system[regTitlePGC] = uint16(at.chain)
	}
	if next := p.regs.run(pgc.pre); next.kind != linkNone {
		return false, next, nil
	}
	first := 0
	if program > 0 && program <= len(pgc.programs) {
		first = pgc.programs[program-1] - 1
	}
	return p.show(first)
}

// offset is when a cell of the current chain starts.
func (p *Player) offset(cell int) time.Duration {
	var d time.Duration
	for i := range min(cell, len(p.pgc.cells)) {
		if !p.pgc.cells[i].skip {
			d += p.pgc.cells[i].duration
		}
	}
	return d
}

// show puts a cell of the current chain on screen: as the title it belongs
// to when that is one of the disc's listed titles, or else as a clip.
func (p *Player) show(index int) (bool, link, error) {
	if index < 0 || index >= len(p.pgc.cells) {
		return false, link{kind: linkTailPGC}, nil
	}
	p.cell = index
	s := Screen{Audio: -1, Subtitle: -1, Chapter: p.toChapter}
	if n := p.regs.system[regAudio]; n < 8 {
		s.Audio = int(n)
	}
	if n := p.regs.system[regSubpicture]; n&0x40 != 0 {
		s.Subtitle = int(n & 0x3f)
	} else if n < 32 {
		s.Subtitle = -2
	}
	if p.at.domain == inTitle {
		if t := p.listed(); t != nil {
			s.Kind, s.Title, s.Start = ScreenTitle, t.Name, p.offset(index).Seconds()
			s.Audio = t.audioIndex(s.Audio)
			if s.Subtitle >= 0 {
				s.Subtitle = t.subtitleIndex(s.Subtitle)
			}
			p.current = s
			return true, link{}, nil
		}
	}
	c := p.pgc.cells[index]
	var err error
	if p.video, err = p.disc.cellVideo(p.at, c); err != nil {
		return false, link{}, err
	}
	s.Kind = ScreenClip
	s.Clip = clipName(p.at, index)
	if s.Hold = int(c.still); c.still == 255 {
		s.Hold = -1
	}
	s.Selected = int(p.regs.system[regButton] >> 10)
	p.current = s
	return true, link{}, nil
}

// listed is the title being played, when the disc's list has it. A title
// with the same video as another is listed once.
func (p *Player) listed() *Title {
	ifo, err := p.disc.set(p.at.set)
	if err != nil {
		return nil
	}
	_, video, _, err := p.disc.table(p.at)
	if err != nil {
		return nil
	}
	t, err := (&titleSet{ifo: ifo, vobs: video}).title(int(p.regs.system[regTitleInSet]))
	if err != nil {
		return nil
	}
	for i := range p.disc.titles {
		if slices.Equal(p.disc.titles[i].Ranges, t.Ranges) {
			return &p.disc.titles[i]
		}
	}
	return nil
}
