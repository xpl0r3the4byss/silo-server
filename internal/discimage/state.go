package discimage

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// ErrBadState is a saved state that does not fit the disc.
var ErrBadState = errors.New("discimage: the saved state does not fit the disc")

type savedPlace struct{ D, S, C int }

type savedState struct {
	System  [24]uint16
	General [16]uint16
	At      savedPlace
	Cell    int
	Screen  Screen
	Resume  *savedResume `json:",omitempty"`
}

type savedResume struct {
	At     savedPlace
	Cell   int
	Titles [4]uint16
	Offset time.Duration
}

// State returns all the player remembers, for RestorePlayer. A server that
// hands it to the viewer's player and takes it back with the next key press
// needs to keep nothing itself.
func (p *Player) State() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	save := func(at place) savedPlace { return savedPlace{int(at.domain), at.set, at.chain} }
	s := savedState{System: p.regs.system, General: p.regs.general, At: save(p.at), Cell: p.cell, Screen: p.current}
	if r := p.resume; r != nil {
		s.Resume = &savedResume{save(r.at), r.cell, r.titles, r.offset}
	}
	b, err := json.Marshal(s)
	if err != nil { // a struct of numbers and strings
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// RestorePlayer continues where State left off. state may come from anyone:
// everything in it is checked against the disc.
func RestorePlayer(r io.ReaderAt, disc *Disc, state string) (*Player, error) {
	p, err := NewPlayer(r, disc)
	if err != nil {
		return nil, err
	}
	var s savedState
	b, err := base64.RawURLEncoding.DecodeString(state)
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadState, err)
	}
	p.regs = registers{s.System, s.General}
	p.current, p.toChapter = s.Screen, s.Screen.Chapter
	if s.Screen.Kind == ScreenStop {
		return p, nil
	}
	if p.at, p.pgc, err = p.disc.restore(s.At, s.Cell); err != nil {
		return nil, err
	}
	p.cell = s.Cell
	if s.Screen.Kind == ScreenClip {
		if p.video, err = p.disc.cellVideo(p.at, p.pgc.cells[p.cell]); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrBadState, err)
		}
		p.current.Clip = clipName(p.at, p.cell)
	}
	if s.Resume != nil {
		at, _, err := p.disc.restore(s.Resume.At, s.Resume.Cell)
		if err != nil {
			return nil, err
		}
		p.resume = &resumePoint{at, s.Resume.Cell, s.Resume.Titles, s.Resume.Offset}
	}
	return p, nil
}

// restore checks a place and a cell of it that come from outside.
func (d *dvdDisc) restore(s savedPlace, cell int) (place, *chain, error) {
	at := place{domain(s.D), s.S, s.C}
	if at.domain < managerMenu || at.domain > inTitle || at.set < 0 || at.set > 99 {
		return at, nil, ErrBadState
	}
	table, _, _, err := d.table(at)
	if err != nil {
		return at, nil, fmt.Errorf("%w: %w", ErrBadState, err)
	}
	pgc, err := parseChain(table, at.chain)
	if err != nil {
		return at, nil, fmt.Errorf("%w: %w", ErrBadState, err)
	}
	if cell < 0 || cell >= len(pgc.cells) {
		return at, nil, ErrBadState
	}
	return at, pgc, nil
}

func clipName(at place, cell int) string {
	return fmt.Sprintf("%d-%d-%d-%d", at.domain, at.set, at.chain, cell+1)
}

// OpenClip returns the video of the clip a Screen named: an MPEG program
// stream.
func OpenClip(r io.ReaderAt, disc *Disc, name string) (io.Reader, error) {
	p, err := NewPlayer(r, disc)
	if err != nil {
		return nil, err
	}
	var s savedPlace
	var cell int
	if n, err := fmt.Sscanf(name, "%d-%d-%d-%d", &s.D, &s.S, &s.C, &cell); n != 4 || err != nil {
		return nil, ErrBadState
	}
	at, pgc, err := p.disc.restore(s, cell-1)
	if err != nil {
		return nil, err
	}
	video, err := p.disc.cellVideo(at, pgc.cells[cell-1])
	if err != nil {
		return nil, err
	}
	t := Title{Ranges: video}
	return io.NewSectionReader(newRangeReader(r, video), 0, t.Size()), nil
}

func (d *dvdDisc) cellVideo(at place, c cell) ([]Range, error) {
	_, video, _, err := d.table(at)
	if err != nil {
		return nil, err
	}
	return slice(video, c.first*sectorSize, (c.last-c.first+1)*sectorSize)
}
