package discimage

import (
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"time"
)

// Layout is what lies over a clip: its buttons and the picture they light
// up.
type Layout struct {
	// Width and Height are the size of the picture the buttons are placed
	// on, and Wide is whether it is shown as 16:9 rather than 4:3.
	Width  int  `json:"width"`
	Height int  `json:"height"`
	Wide   bool `json:"wide"`
	// From is when the buttons appear, in seconds from the clip's start.
	From    float64  `json:"from"`
	Buttons []Button `json:"buttons"`
	// Selected is the button the disc wants highlighted first, or 0 for the
	// one the screen names.
	Selected int `json:"selected"`

	overlay *subpicture
	palette palette
}

// Button is one button of a menu. The directions name the button the remote's
// arrows lead to, from 1.
type Button struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
	Up     int `json:"up"`
	Down   int `json:"down"`
	Left   int `json:"left"`
	Right  int `json:"right"`
	// Auto buttons act when they are highlighted, without a press.
	Auto bool `json:"auto"`

	command           command
	selected, pressed uint32
}

// maxClipBytes bounds the video read to find a clip's buttons.
const maxClipBytes = 256 << 20

// Clip returns the video of the current clip and its layout.
func (p *Player) Clip() (Title, *Layout, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.clip()
}

func (p *Player) clip() (Title, *Layout, error) {
	if p.current.Kind != ScreenClip {
		return Title{}, nil, ErrNoMenu
	}
	_, _, header, err := p.disc.table(p.at)
	if err != nil {
		return Title{}, nil, err
	}
	t := Title{Ranges: p.video, Duration: p.pgc.cells[p.cell].duration, Name: p.current.Clip}
	l, err := readLayout(io.NewSectionReader(newRangeReader(p.disc.r, p.video), 0, min(t.Size(), maxClipBytes)), p.pgc, header)
	return t, l, err
}

func readLayout(r io.Reader, pgc *chain, header []byte) (*Layout, error) {
	l := &Layout{Width: 720, Height: 480, Wide: header[0]>>2&3 == 3, palette: pgc.palette, Buttons: []Button{}}
	if header[0]>>4&3 == 1 {
		l.Height = 576
	}
	// The overlay stream depends on the screen's shape.
	stream := byte(pgc.overlay >> 24 & 0x1f)
	if l.Wide {
		stream = byte(pgc.overlay >> 16 & 0x1f)
	}
	var (
		start             uint32
		started           bool
		unit, last        []byte
		pack              = make([]byte, sectorSize)
		buttonsFrom       uint32
		overlayAfterwards bool
	)
	for {
		if _, err := io.ReadFull(r, pack); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return nil, err
		}
		if binary.BigEndian.Uint32(pack) != 0x1BA {
			continue
		}
		if binary.BigEndian.Uint32(pack[14:]) == 0x1BB && binary.BigEndian.Uint32(pack[38:]) == 0x1BF {
			pci := pack[45:]
			if !started {
				start, started = binary.BigEndian.Uint32(pci[0x0C:]), true
			}
			if len(l.Buttons) == 0 && pci[0x61]&3 != 0 {
				buttonsFrom = binary.BigEndian.Uint32(pci[0x62:])
				l.readButtons(pci)
				l.overlay, _ = decodeSubpicture(last)
				overlayAfterwards = l.overlay == nil
			}
			continue
		}
		// The rest of the pack is one PES packet.
		for at := 14; at+9 < sectorSize; {
			id := binary.BigEndian.Uint32(pack[at:])
			n := int(binary.BigEndian.Uint16(pack[at+4:]))
			end := min(at+6+n, sectorSize)
			if id == 0x1BD {
				body := at + 9 + int(pack[at+8])
				if body < end && pack[body] == 0x20|stream {
					if unit == nil || pack[at+7]&0x80 != 0 {
						unit = nil
					}
					unit = append(unit, pack[body+1:end]...)
					if len(unit) >= 2 && len(unit) >= int(binary.BigEndian.Uint16(unit)) {
						last, unit = unit, nil
						if l.overlay == nil && (len(l.Buttons) == 0 || overlayAfterwards) {
							if s, err := decodeSubpicture(last); err == nil && len(l.Buttons) > 0 {
								l.overlay, overlayAfterwards = s, false
							}
						}
					}
				}
			}
			if id>>8 != 1 || n == 0 {
				break
			}
			at = end
		}
		if len(l.Buttons) > 0 && l.overlay != nil {
			break
		}
	}
	if buttonsFrom > start {
		l.From = (time.Duration(buttonsFrom-start) * time.Second / 90000).Seconds()
	}
	return l, nil
}

// readButtons reads the highlight information of a navigation packet.
func (l *Layout) readButtons(pci []byte) {
	count := min(int(pci[0x71]), 36)
	if n := int(pci[0x74] & 0x3f); n <= count {
		l.Selected = n
	}
	for i := range count {
		b := pci[0x8E+18*i:]
		group := int(b[0] >> 6)
		x0, x1 := int(b[0]&0x3f)<<4|int(b[1]>>4), int(b[1]&3)<<8|int(b[2])
		y0, y1 := int(b[3]&0x3f)<<4|int(b[4]>>4), int(b[4]&3)<<8|int(b[5])
		button := Button{
			X: x0, Y: y0, Width: max(x1-x0+1, 0), Height: max(y1-y0+1, 0),
			Up: int(b[6] & 0x3f), Down: int(b[7] & 0x3f), Left: int(b[8] & 0x3f), Right: int(b[9] & 0x3f),
			Auto: b[3]>>6 != 0, command: command(b[10:18]),
		}
		if group > 0 {
			at := 0x76 + 8*(group-1)
			button.selected, button.pressed = binary.BigEndian.Uint32(pci[at:]), binary.BigEndian.Uint32(pci[at+4:])
		}
		l.Buttons = append(l.Buttons, button)
	}
}

// Overlay draws what lies over the clip while a button is highlighted, or
// pressed: a transparent picture the size of the layout.
func (l *Layout) Overlay(button int, pressed bool) *image.NRGBA {
	full := image.Rect(0, 0, l.Width, l.Height)
	s := l.overlay
	if s == nil {
		return image.NewNRGBA(full)
	}
	out := s.draw(l.palette, s.colors, s.alphas, full)
	if button < 1 || button > len(l.Buttons) {
		return out
	}
	b := l.Buttons[button-1]
	look := b.selected
	if pressed {
		look = b.pressed
	}
	var colors, alphas [4]byte
	for v := range 4 {
		colors[v], alphas[v] = byte(look>>(16+4*v))&15, byte(look>>(4*v))&15
	}
	area := image.Rect(b.X, b.Y, b.X+b.Width, b.Y+b.Height).Intersect(full)
	lit := s.draw(l.palette, colors, alphas, area)
	for y := range area.Dy() {
		for x := range area.Dx() {
			c := lit.NRGBAAt(x, y)
			if c.A == 0 {
				c = color.NRGBA{}
			}
			out.SetNRGBA(area.Min.X+x, area.Min.Y+y, c)
		}
	}
	return out
}
