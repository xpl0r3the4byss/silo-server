package discimage

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
)

// subpicture is a decoded DVD overlay: four pixel values that a palette and
// the button highlights give their colors.
type subpicture struct {
	area   image.Rectangle
	pixels []byte // values 0 to 3, by row
	colors [4]byte
	alphas [4]byte
}

const maxSubpictureSide = 1024

// decodeSubpicture decodes the first picture of a subpicture unit.
func decodeSubpicture(b []byte) (*subpicture, error) {
	bad := func(what string) error { return fmt.Errorf("%w: subpicture %s", errCorrupt, what) }
	if len(b) < 4 {
		return nil, bad("header")
	}
	s := &subpicture{}
	var fields [2]int
	at := int(binary.BigEndian.Uint16(b[2:]))
	for range 16 { // display control sequences
		if at+4 > len(b) {
			return nil, bad("control")
		}
		next := int(binary.BigEndian.Uint16(b[at+2:]))
		c := b[at+4:]
		for done := false; !done; {
			if len(c) == 0 {
				return nil, bad("control")
			}
			size := map[byte]int{3: 3, 4: 3, 5: 7, 6: 5}[c[0]]
			size = max(size, 1)
			if len(c) < size {
				return nil, bad("control")
			}
			switch c[0] {
			case 0, 1, 2: // force display, start, stop
			case 3:
				s.colors = [4]byte{c[2] & 15, c[2] >> 4, c[1] & 15, c[1] >> 4}
			case 4:
				s.alphas = [4]byte{c[2] & 15, c[2] >> 4, c[1] & 15, c[1] >> 4}
			case 5:
				s.area = image.Rect(int(c[1])<<4|int(c[2])>>4, int(c[4])<<4|int(c[5])>>4,
					(int(c[2])&15<<8|int(c[3]))+1, (int(c[5])&15<<8|int(c[6]))+1)
			case 6:
				fields = [2]int{int(binary.BigEndian.Uint16(c[1:])), int(binary.BigEndian.Uint16(c[3:]))}
			default:
				done = true
			}
			c = c[size:]
		}
		if fields[0] != 0 && !s.area.Empty() || next == at {
			break
		}
		at = next
	}
	w, h := s.area.Dx(), s.area.Dy()
	if s.area.Empty() || w > maxSubpictureSide || h > maxSubpictureSide || fields[0] == 0 {
		return nil, bad("size")
	}
	s.pixels = make([]byte, w*h)
	for field := range 2 {
		n := nibbles{b, 2 * fields[field]}
		for y := field; y < h; y += 2 {
			for x := 0; x < w; {
				v, ok := n.code()
				if !ok {
					return s, nil // cut short: show what there is
				}
				run := v >> 2
				if run == 0 {
					run = w - x
				}
				for run = min(run, w-x); run > 0; run-- {
					s.pixels[y*w+x] = byte(v & 3)
					x++
				}
			}
			n.at = (n.at + 1) &^ 1
		}
	}
	return s, nil
}

type nibbles struct {
	b  []byte
	at int
}

func (n *nibbles) next() (int, bool) {
	if n.at/2 >= len(n.b) {
		return 0, false
	}
	v := int(n.b[n.at/2]) >> (4 * (1 - n.at%2)) & 15
	n.at++
	return v, true
}

// code reads a run-length code of one to four nibbles.
func (n *nibbles) code() (int, bool) {
	v := 0
	for _, least := range []int{4, 0x10, 0x40, 0} {
		d, ok := n.next()
		if !ok {
			return 0, false
		}
		if v = v<<4 | d; v >= least {
			break
		}
	}
	return v, true
}

// palette is the 16 colors of a program chain.
type palette [16]color.NRGBA

func parsePalette(b []byte) palette {
	var p palette
	for i := range p {
		y, cr, cb := int(b[4*i+1])-16, int(b[4*i+2])-128, int(b[4*i+3])-128
		channel := func(v int) byte { return byte(min(max(v/1000, 0), 255)) }
		p[i] = color.NRGBA{channel(1164*y + 1596*cr), channel(1164*y - 813*cr - 391*cb), channel(1164*y + 2018*cb), 255}
	}
	return p
}

// draw returns the part of s inside r, a rectangle of the video, in the
// given colors.
func (s *subpicture) draw(p palette, colors, alphas [4]byte, r image.Rectangle) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	in := r.Intersect(s.area)
	for y := in.Min.Y; y < in.Max.Y; y++ {
		for x := in.Min.X; x < in.Max.X; x++ {
			v := s.pixels[(y-s.area.Min.Y)*s.area.Dx()+x-s.area.Min.X]
			c := p[colors[v]&15]
			c.A = alphas[v] * 17
			out.SetNRGBA(x-r.Min.X, y-r.Min.Y, c)
		}
	}
	return out
}
