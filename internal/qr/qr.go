// Package qr makes QR codes (ISO/IEC 18004) for short text such as an
// authenticator app's otpauth:// link: byte mode, error correction level M,
// versions 1 to 15 (up to 412 bytes). No dependencies.
package qr

import (
	"errors"
	"strings"
)

// Code is a QR code: Size×Size modules, true = dark. Draw it with a quiet
// zone of 4 modules around it.
type Code struct {
	Size    int
	Modules [][]bool // [row][column]
}

// Rows renders the code as strings of '1' (dark) and '0'.
func (c *Code) Rows() []string {
	out := make([]string, c.Size)
	for y := range c.Modules {
		var b strings.Builder
		for _, dark := range c.Modules[y] {
			if dark {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		out[y] = b.String()
	}
	return out
}

// level M: error correction codewords per block, then (blocks, data codewords) for the two groups.
var eccM = [16][5]int{
	{}, // no version 0
	{10, 1, 16, 0, 0}, {16, 1, 28, 0, 0}, {26, 1, 44, 0, 0}, {18, 2, 32, 0, 0}, {24, 2, 43, 0, 0},
	{16, 4, 27, 0, 0}, {18, 4, 31, 0, 0}, {22, 2, 38, 2, 39}, {22, 3, 36, 2, 37}, {26, 4, 43, 1, 44},
	{30, 1, 50, 4, 51}, {22, 6, 36, 2, 37}, {22, 8, 37, 1, 38}, {24, 4, 40, 5, 41}, {24, 5, 41, 5, 42},
}

var alignment = [16][]int{
	{}, {}, {6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34}, {6, 22, 38}, {6, 24, 42}, {6, 26, 46},
	{6, 28, 50}, {6, 30, 54}, {6, 32, 58}, {6, 34, 62}, {6, 26, 46, 66}, {6, 26, 48, 70},
}

func dataCapacity(v int) int {
	e := eccM[v]
	return e[1]*e[2] + e[3]*e[4]
}

// forceMask, when 0-7, skips choosing a mask (tests only).
var forceMask = -1

// Encode makes the smallest code that holds text.
func Encode(text string) (*Code, error) {
	data := []byte(text)
	version := 0
	for v := 1; v <= 15; v++ {
		countBits := 8
		if v >= 10 {
			countBits = 16
		}
		if (4+countBits+8*len(data)+7)/8 <= dataCapacity(v) {
			version = v
			break
		}
	}
	if version == 0 {
		return nil, errors.New("qr: text too long")
	}
	codewords := addECC(version, bitstream(version, data))
	return build(version, codewords), nil
}

// ---------------------------------------------------------------- data

type bits struct {
	b []byte
	n int
}

func (w *bits) put(v uint, count int) {
	for i := count - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		if v>>uint(i)&1 == 1 {
			w.b[w.n/8] |= 0x80 >> uint(w.n%8)
		}
		w.n++
	}
}

func bitstream(version int, data []byte) []byte {
	var w bits
	w.put(0b0100, 4) // byte mode
	if version >= 10 {
		w.put(uint(len(data)), 16)
	} else {
		w.put(uint(len(data)), 8)
	}
	for _, c := range data {
		w.put(uint(c), 8)
	}
	capBits := dataCapacity(version) * 8
	w.put(0, min(4, capBits-w.n)) // terminator
	if r := w.n % 8; r != 0 {
		w.put(0, 8-r)
	}
	for pad := []uint{0xEC, 0x11}; len(w.b) < dataCapacity(version); pad[0], pad[1] = pad[1], pad[0] {
		w.put(pad[0], 8)
	}
	return w.b
}

// ---------------------------------------------------------------- error correction

func gfMul(x, y byte) byte {
	var z byte
	for i := 7; i >= 0; i-- {
		hi := z >> 7
		z = z<<1 ^ hi*0x1D
		z ^= (y >> uint(i) & 1) * x
	}
	return z
}

func rsDivisor(degree int) []byte {
	d := make([]byte, degree)
	d[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := range d {
			d[j] = gfMul(d[j], root)
			if j+1 < degree {
				d[j] ^= d[j+1]
			}
		}
		root = gfMul(root, 0x02)
	}
	return d
}

func rsRemainder(data, divisor []byte) []byte {
	out := make([]byte, len(divisor))
	for _, b := range data {
		factor := b ^ out[0]
		copy(out, out[1:])
		out[len(out)-1] = 0
		for i, c := range divisor {
			out[i] ^= gfMul(c, factor)
		}
	}
	return out
}

func addECC(version int, data []byte) []byte {
	e := eccM[version]
	ecLen := e[0]
	divisor := rsDivisor(ecLen)
	var blocks, eccs [][]byte
	pos := 0
	for g := 0; g < 2; g++ {
		n, size := e[1+2*g], e[2+2*g]
		for i := 0; i < n; i++ {
			blk := data[pos : pos+size]
			pos += size
			blocks = append(blocks, blk)
			eccs = append(eccs, rsRemainder(blk, divisor))
		}
	}
	var out []byte
	maxLen := max(e[2], e[4])
	for i := 0; i < maxLen; i++ {
		for _, b := range blocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	for i := 0; i < ecLen; i++ {
		for _, ec := range eccs {
			out = append(out, ec[i])
		}
	}
	return out
}

// ---------------------------------------------------------------- the matrix

type matrix struct {
	size     int
	dark     [][]bool
	function [][]bool
}

func (m *matrix) set(x, y int, dark bool) {
	m.dark[y][x] = dark
	m.function[y][x] = true
}

func build(version int, codewords []byte) *Code {
	size := 17 + 4*version
	m := &matrix{size: size, dark: make([][]bool, size), function: make([][]bool, size)}
	for i := range m.dark {
		m.dark[i] = make([]bool, size)
		m.function[i] = make([]bool, size)
	}
	// Timing patterns.
	for i := 0; i < size; i++ {
		m.set(6, i, i%2 == 0)
		m.set(i, 6, i%2 == 0)
	}
	// Finder patterns and their separators.
	for _, c := range [][2]int{{3, 3}, {size - 4, 3}, {3, size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				x, y := c[0]+dx, c[1]+dy
				if x < 0 || y < 0 || x >= size || y >= size {
					continue
				}
				d := max(abs(dx), abs(dy))
				m.set(x, y, d != 2 && d != 4)
			}
		}
	}
	// Alignment patterns (not over the finders).
	pos := alignment[version]
	for i, ax := range pos {
		for j, ay := range pos {
			if (i == 0 && j == 0) || (i == 0 && j == len(pos)-1) || (i == len(pos)-1 && j == 0) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					m.set(ax+dx, ay+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	m.formatBits(0) // reserve the areas; real bits once the mask is chosen
	if version >= 7 {
		rem := version
		for i := 0; i < 12; i++ {
			rem = rem<<1 ^ (rem>>11)*0x1F25
		}
		bits := version<<12 | rem
		for i := 0; i < 18; i++ {
			dark := bits>>uint(i)&1 == 1
			a, b := size-11+i%3, i/3
			m.set(a, b, dark)
			m.set(b, a, dark)
		}
	}
	m.placeData(codewords)

	best, bestScore := 0, -1
	for mask := 0; mask < 8; mask++ {
		if forceMask >= 0 && mask != forceMask {
			continue
		}
		m.applyMask(mask)
		m.formatBits(mask)
		if s := m.penalty(); bestScore < 0 || s < bestScore {
			best, bestScore = mask, s
		}
		m.applyMask(mask) // undo (XOR)
	}
	m.applyMask(best)
	m.formatBits(best)
	return &Code{Size: size, Modules: m.dark}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (m *matrix) formatBits(mask int) {
	data := 0<<3 | mask // level M = 00
	rem := data
	for i := 0; i < 10; i++ {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	bits := (data<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return bits>>uint(i)&1 == 1 }
	for i := 0; i <= 5; i++ {
		m.set(8, i, bit(i))
	}
	m.set(8, 7, bit(6))
	m.set(8, 8, bit(7))
	m.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		m.set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		m.set(m.size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		m.set(8, m.size-15+i, bit(i))
	}
	m.set(8, m.size-8, true) // the dark module
}

func (m *matrix) placeData(data []byte) {
	i := 0
	for right := m.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < m.size; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				upward := (right+1)&2 == 0
				y := vert
				if upward {
					y = m.size - 1 - vert
				}
				if !m.function[y][x] && i < len(data)*8 {
					m.dark[y][x] = data[i>>3]>>uint(7-i&7)&1 == 1
					i++
				}
			}
		}
	}
}

func (m *matrix) applyMask(mask int) {
	for y := 0; y < m.size; y++ {
		for x := 0; x < m.size; x++ {
			if m.function[y][x] {
				continue
			}
			var flip bool
			switch mask {
			case 0:
				flip = (x+y)%2 == 0
			case 1:
				flip = y%2 == 0
			case 2:
				flip = x%3 == 0
			case 3:
				flip = (x+y)%3 == 0
			case 4:
				flip = (x/3+y/2)%2 == 0
			case 5:
				flip = x*y%2+x*y%3 == 0
			case 6:
				flip = (x*y%2+x*y%3)%2 == 0
			case 7:
				flip = ((x+y)%2+x*y%3)%2 == 0
			}
			if flip {
				m.dark[y][x] = !m.dark[y][x]
			}
		}
	}
}

// penalty scores how hard the code is to read (lower is better): runs of
// one colour, 2×2 blocks, finder-like patterns, and dark/light balance.
func (m *matrix) penalty() int {
	n, score := m.size, 0
	at := func(x, y int, vertical bool) bool {
		if vertical {
			return m.dark[x][y]
		}
		return m.dark[y][x]
	}
	for _, vertical := range []bool{false, true} {
		for y := 0; y < n; y++ {
			run := 1
			for x := 1; x < n; x++ {
				if at(x, y, vertical) == at(x-1, y, vertical) {
					run++
					continue
				}
				if run >= 5 {
					score += run - 2
				}
				run = 1
			}
			if run >= 5 {
				score += run - 2
			}
			for x := 0; x+10 < n; x++ { // 1:1:3:1:1 with four light modules on a side
				p := [11]bool{}
				for k := range p {
					p[k] = at(x+k, y, vertical)
				}
				a := p[0] && !p[1] && p[2] && p[3] && p[4] && !p[5] && p[6] && !p[7] && !p[8] && !p[9] && !p[10]
				b := !p[0] && !p[1] && !p[2] && !p[3] && p[4] && !p[5] && p[6] && p[7] && p[8] && !p[9] && p[10]
				if a || b {
					score += 40
				}
			}
		}
	}
	dark := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if m.dark[y][x] {
				dark++
			}
			if x+1 < n && y+1 < n {
				c := m.dark[y][x]
				if m.dark[y][x+1] == c && m.dark[y+1][x] == c && m.dark[y+1][x+1] == c {
					score += 3
				}
			}
		}
	}
	total := n * n
	k := (abs(dark*20-total*10) + total - 1) / total
	return score + max(0, k-1)*10
}
