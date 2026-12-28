package discimage

import (
	"io"
	"iter"
	"time"
)

// longestMenu is the longest clip that Clips takes for part of the menus.
const longestMenu = 2 * time.Minute

// Clips yields the names of up to limit clips a viewer can reach, for
// OpenClip: those of the disc's start first, then what each button leads to.
func Clips(r io.ReaderAt, disc *Disc, limit int) iter.Seq[string] {
	return func(yield func(string) bool) {
		p, err := NewPlayer(r, disc)
		if err != nil {
			return
		}
		seen := map[string]bool{}
		var queue []playerState
		add := func(s Screen, err error) {
			at := s.Clip + "|" + s.Title
			if err != nil || s.Kind == ScreenStop || seen[at] {
				return
			}
			seen[at] = true
			// Going on changes these in place or shares them: keep a copy.
			state := p.playerState
			if p.resume != nil {
				resume := *p.resume
				state.resume = &resume
			}
			queue = append(queue, state)
		}
		add(p.Start())
		for ; len(queue) > 0 && limit > 0; queue = queue[1:] {
			from := queue[0]
			back := func() {
				p.playerState = from
				if from.resume != nil {
					resume := *from.resume
					p.resume = &resume
				}
			}
			back()
			if from.current.Kind == ScreenClip {
				t, layout, err := p.Clip()
				if err != nil {
					continue
				}
				if t.Duration <= longestMenu {
					if limit--; !yield(from.current.Clip) {
						return
					}
				}
				for b := range layout.Buttons {
					back()
					add(p.Press(b+1, layout))
				}
			}
			back()
			add(p.Finished())
		}
	}
}
