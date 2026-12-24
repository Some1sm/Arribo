package main

// The QR code of an address: ISO/IEC 18004, bytes, error correction M,
// versions 1 to 10 (up to 213 characters). Drawn by us, so that no one else
// learns which stop is opened.

import (
	"html"
	"strconv"
	"strings"
)

// Per version, from 1: codewords of correction in each block, and blocks.
var (
	qrCorrection = [...]int{10, 16, 26, 18, 24, 16, 18, 22, 22, 26}
	qrBlocks     = [...]int{1, 1, 1, 2, 2, 4, 4, 4, 5, 5}
	qrAlign      = [...][]int{nil, {6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34}, {6, 22, 38}, {6, 24, 42}, {6, 26, 46}, {6, 28, 50}}
)

// qrRaw is how many codewords fit in a version.
func qrRaw(version int) int {
	bits := (16*version+128)*version + 64
	if version >= 2 {
		n := version/7 + 2
		bits -= (25*n-10)*n - 55
		if version >= 7 {
			bits -= 36
		}
	}
	return bits / 8
}

func qrDataWords(version int) int {
	return qrRaw(version) - qrCorrection[version-1]*qrBlocks[version-1]
}

// ---- the field GF(256) of the correction ----

func gfMul(a, b byte) byte {
	z := 0
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ z>>7*0x11d
		z ^= int(b>>i&1) * int(a)
	}
	return byte(z)
}

// qrRemainder is the correction of some data.
func qrRemainder(data []byte, degree int) []byte {
	divisor := make([]byte, degree)
	divisor[degree-1] = 1
	root := byte(1)
	for range degree {
		for j := range divisor {
			divisor[j] = gfMul(divisor[j], root)
			if j+1 < degree {
				divisor[j] ^= divisor[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	out := make([]byte, degree)
	for _, b := range data {
		factor := b ^ out[0]
		copy(out, out[1:])
		out[degree-1] = 0
		for i := range out {
			out[i] ^= gfMul(divisor[i], factor)
		}
	}
	return out
}

type qrBits struct {
	words []byte
	n     int
}

func (b *qrBits) add(v, bits int) {
	for i := bits - 1; i >= 0; i-- {
		if b.n%8 == 0 {
			b.words = append(b.words, 0)
		}
		b.words[b.n/8] |= byte(v>>i&1) << (7 - b.n%8)
		b.n++
	}
}

// qrCode is a square of modules, true for the dark ones; nil when the text does
// not fit.
func qrCode(text string) [][]bool {
	version := 1
	var lengthBits int
	for ; ; version++ {
		if version > len(qrBlocks) {
			return nil
		}
		lengthBits = 8
		if version > 9 {
			lengthBits = 16
		}
		if 4+lengthBits+8*len(text) <= 8*qrDataWords(version) {
			break
		}
	}
	var b qrBits
	b.add(4, 4) // bytes
	b.add(len(text), lengthBits)
	for i := range len(text) {
		b.add(int(text[i]), 8)
	}
	size := qrDataWords(version)
	b.add(0, min(4, 8*size-b.n))
	b.add(0, (8-b.n%8)%8)
	for pad := 0xec; len(b.words) < size; pad ^= 0xec ^ 0x11 {
		b.add(pad, 8)
	}

	m := newQRMatrix(version)
	m.place(qrInterleave(b.words, version))
	return m.masked()
}

// qrInterleave cuts the data in blocks, adds the correction of each one and
// deals them out one by one.
func qrInterleave(data []byte, version int) []byte {
	blocks, correction, raw := qrBlocks[version-1], qrCorrection[version-1], qrRaw(version)
	short := blocks - raw%blocks
	length := raw / blocks
	var parts, extra [][]byte
	for i, at := 0, 0; i < blocks; i++ {
		n := length - correction
		if i >= short {
			n++
		}
		parts = append(parts, data[at:at+n])
		extra = append(extra, qrRemainder(data[at:at+n], correction))
		at += n
	}
	var out []byte
	for _, set := range [][][]byte{parts, extra} {
		for i := range length + 1 {
			for _, p := range set {
				if i < len(p) {
					out = append(out, p[i])
				}
			}
		}
	}
	return out
}

type qrMatrix struct {
	version, size int
	dark, fixed   [][]bool
}

func newQRMatrix(version int) *qrMatrix {
	m := &qrMatrix{version: version, size: version*4 + 17}
	for range m.size {
		m.dark = append(m.dark, make([]bool, m.size))
		m.fixed = append(m.fixed, make([]bool, m.size))
	}
	for i := range m.size {
		m.set(6, i, i%2 == 0)
		m.set(i, 6, i%2 == 0)
	}
	for _, at := range [][2]int{{3, 3}, {m.size - 4, 3}, {3, m.size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				if x, y := at[0]+dx, at[1]+dy; x >= 0 && x < m.size && y >= 0 && y < m.size {
					ring := max(dx, -dx, dy, -dy)
					m.set(x, y, ring != 2 && ring != 4)
				}
			}
		}
	}
	align := qrAlign[version-1]
	last := len(align) - 1
	for i, x := range align {
		for j, y := range align {
			if i == 0 && j == 0 || i == 0 && j == last || i == last && j == 0 {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					m.set(x+dx, y+dy, max(dx, -dx, dy, -dy) != 1)
				}
			}
		}
	}
	m.format(0)
	if version >= 7 {
		rem := version
		for range 12 {
			rem = rem<<1 ^ rem>>11*0x1f25
		}
		bits := version<<12 | rem
		for i := range 18 {
			on := bits>>i&1 == 1
			m.set(m.size-11+i%3, i/3, on)
			m.set(i/3, m.size-11+i%3, on)
		}
	}
	return m
}

func (m *qrMatrix) set(x, y int, on bool) { m.dark[y][x], m.fixed[y][x] = on, true }

// format writes the correction level (M is 0) and the mask.
func (m *qrMatrix) format(mask int) {
	rem := mask
	for range 10 {
		rem = rem<<1 ^ rem>>9*0x537
	}
	bits := (mask<<10 | rem) ^ 0x5412
	on := func(i int) bool { return bits>>i&1 == 1 }
	for i := range 6 {
		m.set(8, i, on(i))
		m.set(14-(i+9), 8, on(i+9))
	}
	m.set(8, 7, on(6))
	m.set(8, 8, on(7))
	m.set(7, 8, on(8))
	for i := range 8 {
		m.set(m.size-1-i, 8, on(i))
	}
	for i := 8; i < 15; i++ {
		m.set(8, m.size-15+i, on(i))
	}
	m.set(8, m.size-8, true)
}

// place writes the codewords in the two columns wide zigzag.
func (m *qrMatrix) place(words []byte) {
	i := 0
	for right := m.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for step := range m.size {
			for side := range 2 {
				x, y := right-side, step
				if (right+1)&2 == 0 {
					y = m.size - 1 - step
				}
				if !m.fixed[y][x] && i < len(words)*8 {
					m.dark[y][x] = words[i/8]>>(7-i%8)&1 == 1
					i++
				}
			}
		}
	}
}

func (m *qrMatrix) flip(mask int) {
	for y := range m.size {
		for x := range m.size {
			if m.fixed[y][x] {
				continue
			}
			var on bool
			switch mask {
			case 0:
				on = (x+y)%2 == 0
			case 1:
				on = y%2 == 0
			case 2:
				on = x%3 == 0
			case 3:
				on = (x+y)%3 == 0
			case 4:
				on = (x/3+y/2)%2 == 0
			case 5:
				on = x*y%2+x*y%3 == 0
			case 6:
				on = (x*y%2+x*y%3)%2 == 0
			case 7:
				on = ((x+y)%2+x*y%3)%2 == 0
			}
			m.dark[y][x] = m.dark[y][x] != on
		}
	}
}

// masked keeps the mask that is easiest to read.
func (m *qrMatrix) masked() [][]bool {
	best, least := 0, 1<<30
	for mask := range 8 {
		m.flip(mask)
		m.format(mask)
		if p := m.penalty(); p < least {
			best, least = mask, p
		}
		m.flip(mask)
	}
	m.flip(best)
	m.format(best)
	return m.dark
}

func (m *qrMatrix) penalty() int {
	total, dark := 0, 0
	for pass := range 2 {
		at := func(a, b int) bool {
			if pass == 0 {
				return m.dark[a][b]
			}
			return m.dark[b][a]
		}
		for a := range m.size {
			run := 0
			recent := 0
			for b := range m.size {
				if b > 0 && at(a, b) == at(a, b-1) {
					run++
				} else {
					run = 1
				}
				if run == 5 {
					total += 3
				} else if run > 5 {
					total++
				}
				recent = recent << 1 & 0x7ff
				if at(a, b) {
					recent |= 1
				}
				// A corner square's own pattern beside four light modules.
				if b >= 10 && (recent == 0x5d0 || recent == 0x05d) {
					total += 40
				}
			}
		}
	}
	for y := range m.size {
		for x := range m.size {
			if m.dark[y][x] {
				dark++
			}
			if x > 0 && y > 0 && m.dark[y][x] == m.dark[y-1][x] && m.dark[y][x] == m.dark[y][x-1] && m.dark[y][x] == m.dark[y-1][x-1] {
				total += 3
			}
		}
	}
	all := m.size * m.size
	off := dark*20 - all*10
	return total + (max(off, -off)+all-1)/all*10 - 10
}

// qrPicture is the code to print or show, with what it is written under it.
func qrPicture(address, title, sub string) []byte {
	code := qrCode(address)
	if code == nil {
		return nil
	}
	const quiet = 4
	side := len(code) + 2*quiet
	var b strings.Builder
	num := strconv.Itoa
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ` + num(side) + ` ` + num(side+7) + `" width="` + num(side*12) + `" height="` + num((side+7)*12) + `" role="img" aria-label="` + html.EscapeString(title) + `">`)
	b.WriteString(`<rect width="100%" height="100%" fill="#fff"/><path shape-rendering="crispEdges" d="`)
	for y, row := range code {
		for x := 0; x < len(row); x++ {
			if !row[x] {
				continue
			}
			n := 1
			for x+n < len(row) && row[x+n] {
				n++
			}
			b.WriteString("M" + num(x+quiet) + " " + num(y+quiet) + "h" + num(n) + "v1h-" + num(n) + "z")
			x += n
		}
	}
	b.WriteString(`"/>`)
	line := func(s string, y, most float64, weight string) {
		size := min(most, float64(side-2)/(float64(len([]rune(s)))*0.56))
		b.WriteString(`<text x="50%" y="` + strconv.FormatFloat(y, 'f', 1, 64) + `" text-anchor="middle" font-family="system-ui,sans-serif" font-weight="` + weight + `" font-size="` + strconv.FormatFloat(size, 'f', 2, 64) + `">` + html.EscapeString(s) + `</text>`)
	}
	line(title, float64(side)+1.2, 3, "700")
	line(sub, float64(side)+4.6, 2, "400")
	b.WriteString(`</svg>`)
	return []byte(b.String())
}
