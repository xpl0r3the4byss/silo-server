package discimage

import (
	"encoding/binary"
	"math/rand/v2"
)

// registers are the memory of a DVD player: 24 system parameters the player
// and disc share, and 16 general ones the disc's programs use.
type registers struct {
	system  [24]uint16
	general [16]uint16
}

// System parameters the menus rely on.
const (
	regMenuLanguage = 0
	regAudio        = 1
	regSubpicture   = 2
	regAngle        = 3
	regTitle        = 4
	regTitleInSet   = 5
	regTitlePGC     = 6
	regPart         = 7
	regButton       = 8 // the highlighted button, times 1024
	regParental     = 13
	regVideoMode    = 14
	regAudioLang    = 16
	regSubLang      = 18
	regRegion       = 20
)

func newRegisters() registers {
	const english = 'e'<<8 | 'n'
	var r registers
	r.system[regMenuLanguage] = english
	r.system[regAudio] = 15      // none chosen
	r.system[regSubpicture] = 62 // none chosen
	r.system[regAngle] = 1
	r.system[regTitle] = 1
	r.system[regTitleInSet] = 1
	r.system[regPart] = 1
	r.system[regButton] = 1 << 10
	r.system[12] = 'U'<<8 | 'S'
	r.system[regParental] = 15
	r.system[regVideoMode] = 0x0C00 // a 16:9 screen
	r.system[15] = 0x7CFC
	r.system[regAudioLang] = english
	r.system[regSubLang] = english
	r.system[regRegion] = 1
	return r
}

func (r *registers) get(n uint16) uint16 {
	if n&0x80 != 0 {
		if n &= 0x1f; int(n) < len(r.system) {
			return r.system[n]
		}
		return 0
	}
	return r.general[n&15]
}

type linkKind int

const (
	linkNone linkKind = iota
	linkTopCell
	linkNextCell
	linkPrevCell
	linkTopProgram
	linkNextProgram
	linkPrevProgram
	linkTopPGC
	linkNextPGC
	linkPrevPGC
	linkUpPGC
	linkTailPGC
	linkResume
	linkPGC
	linkPart
	linkProgram
	linkCell
	jumpExit
	jumpTitle
	jumpSetTitle
	jumpSetPart
	jumpFirstPlay
	jumpManagerMenu
	jumpSetMenu
	jumpManagerPGC
)

// link is where a program sends the player.
type link struct {
	kind    linkKind
	a, b, c int
	button  int // to highlight, or 0
	// call keeps the place in the title for a later resume, at cell resume
	// when that is not 0.
	call   bool
	resume int
}

type command [8]byte

// bits returns count bits whose highest is bit start, counting from the
// command's last bit.
func (c command) bits(start, count int) uint16 {
	return uint16(binary.BigEndian.Uint64(c[:]) >> (start - count + 1) & (1<<count - 1))
}

func (r *registers) operand(c command, immediate uint16, start int) uint16 {
	if immediate != 0 {
		return c.bits(start, 16)
	}
	return r.get(c.bits(start-8, 8))
}

func compare(op, a, b uint16) bool {
	switch op {
	case 1:
		return a&b != 0
	case 2:
		return a == b
	case 3:
		return a != b
	case 4:
		return a >= b
	case 5:
		return a > b
	case 6:
		return a <= b
	case 7:
		return a < b
	}
	return true
}

func (r *registers) set(op, reg, reg2, value uint16) {
	at := &r.general[reg]
	switch op {
	case 1:
		*at = value
	case 2:
		r.general[reg2], *at = *at, value
	case 3:
		*at = uint16(min(uint32(*at)+uint32(value), 0xffff))
	case 4:
		*at -= min(*at, value)
	case 5:
		*at = uint16(min(uint32(*at)*uint32(value), 0xffff))
	case 6:
		if value == 0 {
			*at = 0xffff
		} else {
			*at /= value
		}
	case 7:
		if value == 0 {
			*at = 0xffff
		} else {
			*at %= value
		}
	case 8:
		*at = uint16(rand.UintN(max(uint(value), 1))) + 1
	case 9:
		*at &= value
	case 10:
		*at |= value
	case 11:
		*at ^= value
	}
}

// run executes a program until it links somewhere or ends.
func (r *registers) run(program []command) link {
	// A loop that waits for the player to do something never ends here.
	const maxSteps = 100000
	for at, steps := 0, 0; at < len(program) && steps < maxSteps; steps++ {
		l, line := r.step(program[at])
		if l.kind != linkNone {
			return l
		}
		if line > 0 {
			at = line - 1
		} else {
			at++
		}
	}
	return link{}
}

// step executes one command. It returns the link it takes, or the line to go
// to when that is not the next.
func (r *registers) step(c command) (link, int) {
	op := c.bits(54, 3)
	version1 := func() bool { return compare(op, r.get(c.bits(39, 8)), r.operand(c, c.bits(55, 1), 31)) }
	version2 := func() bool { return compare(op, r.get(c.bits(15, 8)), r.get(c.bits(7, 8))) }
	version3 := func() bool { return compare(op, r.get(c.bits(47, 8)), r.operand(c, c.bits(55, 1), 15)) }
	version4 := func() bool { return compare(op, r.general[c.bits(51, 4)], r.operand(c, c.bits(55, 1), 31)) }
	set2 := func() {
		r.set(c.bits(59, 4), c.bits(51, 4), c.bits(35, 4), r.operand(c, c.bits(60, 1), 47))
	}
	switch c.bits(63, 3) {
	case 0:
		if !version1() {
			return link{}, 0
		}
		switch c.bits(51, 4) {
		case 1:
			return link{}, int(c.bits(7, 8))
		case 2:
			return link{}, 1 << 16
		case 3:
			r.system[regParental] = c.bits(11, 4)
			return link{}, int(c.bits(7, 8))
		}
	case 1:
		if c.bits(60, 1) != 0 {
			if version2() {
				return c.jump(), 0
			}
		} else if version1() {
			return c.link(), 0
		}
	case 2:
		if !version2() {
			return link{}, 0
		}
		r.setSystem(c)
		if c.bits(51, 4) != 0 {
			return c.link(), 0
		}
	case 3:
		if !version3() {
			return link{}, 0
		}
		r.set(c.bits(59, 4), c.bits(35, 4), c.bits(19, 4), r.operand(c, c.bits(60, 1), 31))
		if c.bits(51, 4) != 0 {
			return c.link(), 0
		}
	case 4:
		set2()
		if version4() {
			return c.sublink(), 0
		}
	case 5:
		if version4() {
			set2()
			return c.sublink(), 0
		}
	case 6:
		if version4() {
			set2()
		}
		return c.sublink(), 0
	}
	return link{}, 0
}

func (r *registers) setSystem(c command) {
	immediate := c.bits(60, 1)
	switch c.bits(59, 4) {
	case 1:
		for i := 1; i <= 3; i++ {
			at := 47 - 8*i
			if c.bits(at, 1) == 0 {
				continue
			}
			if immediate != 0 {
				r.system[i] = c.bits(at-1, 7)
			} else {
				r.system[i] = r.general[c.bits(at-4, 4)]
			}
		}
	case 2:
		r.system[9] = r.operand(c, immediate, 47)
		r.system[10] = c.bits(23, 8)
	case 3:
		r.general[c.bits(19, 4)] = r.operand(c, immediate, 47)
	case 6:
		r.system[regButton] = r.operand(c, immediate, 31)
	}
}

func (c command) sublink() link {
	kind, ok := map[uint16]linkKind{
		1: linkTopCell, 2: linkNextCell, 3: linkPrevCell, 5: linkTopProgram, 6: linkNextProgram,
		7: linkPrevProgram, 9: linkTopPGC, 10: linkNextPGC, 11: linkPrevPGC, 12: linkUpPGC,
		13: linkTailPGC, 16: linkResume,
	}[c.bits(4, 5)]
	if !ok {
		return link{}
	}
	return link{kind: kind, button: int(c.bits(15, 6))}
}

func (c command) link() link {
	button := int(c.bits(15, 6))
	switch c.bits(51, 4) {
	case 1:
		return c.sublink()
	case 4:
		return link{kind: linkPGC, a: int(c.bits(14, 15))}
	case 5:
		return link{kind: linkPart, a: int(c.bits(9, 10)), button: button}
	case 6:
		return link{kind: linkProgram, a: int(c.bits(6, 7)), button: button}
	case 7:
		return link{kind: linkCell, a: int(c.bits(7, 8)), button: button}
	}
	return link{}
}

func (c command) jump() link {
	title := int(c.bits(22, 7))
	switch op := c.bits(51, 4); op {
	case 1:
		return link{kind: jumpExit}
	case 2:
		return link{kind: jumpTitle, a: title}
	case 3:
		return link{kind: jumpSetTitle, a: title}
	case 5:
		return link{kind: jumpSetPart, a: title, b: int(c.bits(41, 10))}
	case 6, 8:
		l := link{call: op == 8}
		if l.call {
			l.resume = int(c.bits(31, 8))
		}
		menu := int(c.bits(19, 4))
		switch c.bits(23, 2) {
		case 0:
			l.kind = jumpFirstPlay
		case 1:
			l.kind, l.a = jumpManagerMenu, menu
		case 2:
			l.kind, l.a = jumpSetMenu, menu
			if !l.call { // 0 stays in the current title set
				l.b, l.c = int(c.bits(31, 8)), int(c.bits(39, 8))
			}
		case 3:
			l.kind, l.a = jumpManagerPGC, int(c.bits(46, 15))
		}
		return l
	}
	return link{}
}
