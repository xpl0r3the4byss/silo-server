package discimage

import (
	"encoding/binary"
	"io"
	"net/http"
	"time"
)

// inks are the 16 colors of a program chain, as Y, Cr and Cb.
type inks [16][3]byte

// pgsWriter writes pictures as a stream of Blu-ray subtitles.
type pgsWriter struct {
	w             io.Writer
	width, height int
	number        uint16
	hide          time.Duration // when to clear the picture on screen; 0 for not
	buf           []byte
}

const (
	pgsPalette     = 0x14
	pgsObject      = 0x15
	pgsComposition = 0x16
	pgsWindow      = 0x17
	pgsEnd         = 0x80
	pgsMaxSegment  = 0xFFFF
)

func (p *pgsWriter) segment(at time.Duration, kind byte, body []byte) {
	p.buf = append(p.buf, 'P', 'G')
	p.buf = binary.BigEndian.AppendUint32(p.buf, uint32(at*dvdClock/time.Second))
	p.buf = binary.BigEndian.AppendUint32(p.buf, 0)
	p.buf = append(p.buf, kind)
	p.buf = binary.BigEndian.AppendUint16(p.buf, uint16(len(body)))
	p.buf = append(p.buf, body...)
}

func words(b []byte, values ...int) []byte {
	for _, v := range values {
		b = binary.BigEndian.AppendUint16(b, uint16(v))
	}
	return b
}

func (p *pgsWriter) composition(at time.Duration, state, objects byte, object []byte) {
	b := append(words(nil, p.width, p.height), 0x10)
	b = append(words(b, int(p.number)), state, 0, 0, objects)
	p.segment(at, pgsComposition, append(b, object...))
	p.number++
}

// show puts a picture on screen in place of any before it. Without a
// positive length it stays until the next one.
func (p *pgsWriter) show(s *subpicture, colors inks, at, length time.Duration, forced bool) error {
	if p.hide > 0 && p.hide < at {
		p.clear()
	}
	p.hide = 0
	if length > 0 {
		p.hide = at + length
	}
	w, h := s.area.Dx(), s.area.Dy()
	object := []byte{0, 0, 0, 0}
	if forced {
		object[3] = 0x40
	}
	p.composition(at, 0x80, 1, words(object, s.area.Min.X, s.area.Min.Y))
	p.segment(at, pgsWindow, words([]byte{1, 0}, s.area.Min.X, s.area.Min.Y, w, h))
	palette := []byte{0, 0}
	for v := range 4 {
		c := colors[s.colors[v]&15]
		palette = append(palette, byte(v+1), c[0], c[1], c[2], s.alphas[v]*17)
	}
	p.segment(at, pgsPalette, palette)
	data := words(nil, w, h)
	for y := range h {
		data = appendPGSRow(data, s.pixels[y*w:(y+1)*w])
	}
	size := len(data)
	for first := true; first || len(data) > 0; first = false {
		b := []byte{0, 0, 0, 0}
		if first {
			b[3] |= 0x80
			b = append(b, byte(size>>16), byte(size>>8), byte(size))
		}
		n := min(len(data), pgsMaxSegment-len(b))
		if n == len(data) {
			b[3] |= 0x40
		}
		p.segment(at, pgsObject, append(b, data[:n]...))
		data = data[n:]
	}
	p.segment(at, pgsEnd, nil)
	return p.flush()
}

// appendPGSRow run-length encodes a row of pixel values 0 to 3 as the
// palette entries 1 to 4.
func appendPGSRow(b, row []byte) []byte {
	for x := 0; x < len(row); {
		run := 1
		for x+run < len(row) && row[x+run] == row[x] && run < 0x3FFF {
			run++
		}
		entry := row[x] + 1
		switch {
		case run < 3:
			for range run {
				b = append(b, entry)
			}
		case run < 64:
			b = append(b, 0, 0x80|byte(run), entry)
		default:
			b = append(b, 0, 0xC0|byte(run>>8), byte(run), entry)
		}
		x += run
	}
	return append(b, 0, 0)
}

func (p *pgsWriter) clear() {
	p.composition(p.hide, 0, 0, nil)
	p.segment(p.hide, pgsEnd, nil)
}

func (p *pgsWriter) finish() error {
	if p.hide > 0 {
		p.clear()
	}
	return p.flush()
}

func (p *pgsWriter) flush() error {
	_, err := p.w.Write(p.buf)
	p.buf = p.buf[:0]
	if f, ok := p.w.(http.Flusher); ok && err == nil {
		f.Flush()
	}
	return err
}
