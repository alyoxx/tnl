package qr

import (
	"errors"
	"strings"
)

// Pure-Go ISO/IEC 18004 QR Code generator (Byte mode, ECC Level L, Versions 1..8)
// Zero external dependencies. Renders scannable UTF-8 half-block matrices for CLI output.

type versionSpec struct {
	version       int
	size          int
	dataCodewords int
	ecPerBlock    int
	blocks        int
	alignCenters  []int
}

var versions = []versionSpec{
	{1, 21, 19, 7, 1, nil},
	{2, 25, 34, 10, 1, []int{6, 18}},
	{3, 29, 55, 15, 1, []int{6, 22}},
	{4, 33, 80, 20, 1, []int{6, 26}},
	{5, 37, 108, 26, 1, []int{6, 30}},
	{6, 41, 136, 18, 2, []int{6, 34}},
	{7, 45, 156, 20, 2, []int{6, 22, 38}},
	{8, 49, 194, 24, 2, []int{6, 24, 42}},
}

var (
	gfExp [512]byte
	gfLog [256]byte
)

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

func rsGeneratorPoly(degree int) []byte {
	poly := []byte{1}
	for i := 0; i < degree; i++ {
		next := make([]byte, len(poly)+1)
		factor := gfExp[i]
		for j, p := range poly {
			next[j] ^= p
			next[j+1] ^= gfMul(p, factor)
		}
		poly = next
	}
	return poly
}

func rsRemainder(data []byte, ecLen int) []byte {
	gen := rsGeneratorPoly(ecLen)
	rem := make([]byte, ecLen)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[ecLen-1] = 0
		if factor != 0 {
			for j := 0; j < ecLen; j++ {
				rem[j] ^= gfMul(gen[j+1], factor)
			}
		}
	}
	return rem
}

type bitBuffer struct {
	bytes  []byte
	bitLen int
}

func (bb *bitBuffer) put(val uint32, bits int) {
	for i := bits - 1; i >= 0; i-- {
		if bb.bitLen%8 == 0 {
			bb.bytes = append(bb.bytes, 0)
		}
		if (val>>uint(i))&1 == 1 {
			bb.bytes[bb.bitLen/8] |= 1 << uint(7-(bb.bitLen%8))
		}
		bb.bitLen++
	}
}

func encodeData(payload []byte, spec versionSpec) []byte {
	var bb bitBuffer
	// Mode: Byte (0100)
	bb.put(0x4, 4)
	// Char count (8 bits for Versions 1..9)
	bb.put(uint32(len(payload)), 8)
	for _, b := range payload {
		bb.put(uint32(b), 8)
	}
	capacityBits := spec.dataCodewords * 8
	rem := capacityBits - bb.bitLen
	if rem > 4 {
		rem = 4
	}
	if rem > 0 {
		bb.put(0, rem)
	}
	for bb.bitLen%8 != 0 {
		bb.put(0, 1)
	}
	padBytes := []byte{0xEC, 0x11}
	for i := 0; len(bb.bytes) < spec.dataCodewords; i++ {
		bb.bytes = append(bb.bytes, padBytes[i%2])
	}
	return bb.bytes
}

func interleaveCodewords(data []byte, spec versionSpec) []byte {
	blockSize := spec.dataCodewords / spec.blocks
	dataBlocks := make([][]byte, spec.blocks)
	ecBlocks := make([][]byte, spec.blocks)
	for i := 0; i < spec.blocks; i++ {
		start := i * blockSize
		end := start + blockSize
		dataBlocks[i] = data[start:end]
		ecBlocks[i] = rsRemainder(dataBlocks[i], spec.ecPerBlock)
	}

	out := make([]byte, 0, spec.dataCodewords+spec.blocks*spec.ecPerBlock)
	for col := 0; col < blockSize; col++ {
		for b := 0; b < spec.blocks; b++ {
			out = append(out, dataBlocks[b][col])
		}
	}
	for col := 0; col < spec.ecPerBlock; col++ {
		for b := 0; b < spec.blocks; b++ {
			out = append(out, ecBlocks[b][col])
		}
	}
	return out
}

type matrix struct {
	size int
	mod  [][]bool
	fn   [][]bool
}

func newMatrix(size int) *matrix {
	m := &matrix{
		size: size,
		mod:  make([][]bool, size),
		fn:   make([][]bool, size),
	}
	for i := 0; i < size; i++ {
		m.mod[i] = make([]bool, size)
		m.fn[i] = make([]bool, size)
	}
	return m
}

func (m *matrix) setFunc(r, c int, dark bool) {
	if r >= 0 && r < m.size && c >= 0 && c < m.size {
		m.mod[r][c] = dark
		m.fn[r][c] = true
	}
}

func (m *matrix) drawFinder(top, left int) {
	for dr := -1; dr <= 7; dr++ {
		for dc := -1; dc <= 7; dc++ {
			r, c := top+dr, left+dc
			if r < 0 || r >= m.size || c < 0 || c >= m.size {
				continue
			}
			dark := false
			if dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6 {
				if dr == 0 || dr == 6 || dc == 0 || dc == 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4) {
					dark = true
				}
			}
			m.setFunc(r, c, dark)
		}
	}
}

func (m *matrix) drawAlignment(cr, cc int) {
	for dr := -2; dr <= 2; dr++ {
		for dc := -2; dc <= 2; dc++ {
			dark := dr == -2 || dr == 2 || dc == -2 || dc == 2 || (dr == 0 && dc == 0)
			m.setFunc(cr+dr, cc+dc, dark)
		}
	}
}

func (m *matrix) drawFunctionPatterns(spec versionSpec) {
	m.drawFinder(0, 0)
	m.drawFinder(0, m.size-7)
	m.drawFinder(m.size-7, 0)

	// Timing patterns
	for i := 8; i < m.size-8; i++ {
		dark := i%2 == 0
		m.setFunc(6, i, dark)
		m.setFunc(i, 6, dark)
	}

	// Alignment patterns
	for _, r := range spec.alignCenters {
		for _, c := range spec.alignCenters {
			if (r <= 8 && c <= 8) || (r <= 8 && c >= m.size-9) || (r >= m.size-9 && c <= 8) {
				continue
			}
			m.drawAlignment(r, c)
		}
	}

	// Reserve format info areas
	for i := 0; i <= 8; i++ {
		if i != 6 {
			m.setFunc(8, i, false)
			m.setFunc(i, 8, false)
		}
	}
	for i := 0; i < 8; i++ {
		m.setFunc(8, m.size-1-i, false)
		if i < 7 {
			m.setFunc(m.size-1-i, 8, false)
		}
	}
	// Dark module
	m.setFunc(m.size-8, 8, true)

	// Version info for V7+
	if spec.version >= 7 {
		bits := bchVersionInfo(spec.version)
		for i := 0; i < 18; i++ {
			dark := (bits>>uint(i))&1 == 1
			a := m.size - 11 + (i % 3)
			b := i / 3
			m.setFunc(a, b, dark)
			m.setFunc(b, a, dark)
		}
	}
}

func bchVersionInfo(ver int) uint32 {
	rem := uint32(ver)
	for i := 0; i < 12; i++ {
		rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
	}
	return (uint32(ver) << 12) | rem
}

func bchFormatInfo(mask int) uint32 {
	// ECC L = 01
	data := uint32((1 << 3) | mask)
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	bits := (data << 10) | rem
	return bits ^ 0x5412
}

func (m *matrix) drawFormatInfo(mask int) {
	bits := bchFormatInfo(mask)
	for i := 0; i < 15; i++ {
		dark := (bits>>uint(14-i))&1 == 1
		switch {
		case i < 6:
			m.mod[8][i] = dark
		case i < 8:
			m.mod[8][i+1] = dark
		case i == 8:
			m.mod[7][8] = dark
		default:
			m.mod[14-i][8] = dark
		}

		if i < 8 {
			m.mod[m.size-1-i][8] = dark
		} else {
			m.mod[8][m.size-15+i] = dark
		}
	}
	m.mod[m.size-8][8] = true
}

func (m *matrix) placeData(codewords []byte) {
	bitIdx := 0
	totalBits := len(codewords) * 8
	upward := true
	for right := m.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for step := 0; step < m.size; step++ {
			r := step
			if upward {
				r = m.size - 1 - step
			}
			for dx := 0; dx < 2; dx++ {
				c := right - dx
				if m.fn[r][c] {
					continue
				}
				dark := false
				if bitIdx < totalBits {
					dark = (codewords[bitIdx/8]>>uint(7-(bitIdx%8)))&1 == 1
					bitIdx++
				}
				m.mod[r][c] = dark
			}
		}
		upward = !upward
	}
}

func maskBit(mask, r, c int) bool {
	switch mask {
	case 0:
		return (r+c)%2 == 0
	case 1:
		return r%2 == 0
	case 2:
		return c%3 == 0
	case 3:
		return (r+c)%3 == 0
	case 4:
		return (r/2+c/3)%2 == 0
	case 5:
		return (r*c)%2+(r*c)%3 == 0
	case 6:
		return ((r*c)%2+(r*c)%3)%2 == 0
	case 7:
		return ((r+c)%2+(r*c)%3)%2 == 0
	default:
		return false
	}
}

func (m *matrix) applyMask(mask int) {
	for r := 0; r < m.size; r++ {
		for c := 0; c < m.size; c++ {
			if !m.fn[r][c] && maskBit(mask, r, c) {
				m.mod[r][c] = !m.mod[r][c]
			}
		}
	}
}

func (m *matrix) clone() *matrix {
	cp := newMatrix(m.size)
	for r := 0; r < m.size; r++ {
		copy(cp.mod[r], m.mod[r])
		copy(cp.fn[r], m.fn[r])
	}
	return cp
}

func (m *matrix) penaltyScore() int {
	score := 0
	// Rule 1: 5+ consecutive same color in row/col
	for r := 0; r < m.size; r++ {
		runColor := m.mod[r][0]
		runLen := 1
		for c := 1; c < m.size; c++ {
			if m.mod[r][c] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					score += 3 + (runLen - 5)
				}
				runColor = m.mod[r][c]
				runLen = 1
			}
		}
		if runLen >= 5 {
			score += 3 + (runLen - 5)
		}
	}
	for c := 0; c < m.size; c++ {
		runColor := m.mod[0][c]
		runLen := 1
		for r := 1; r < m.size; r++ {
			if m.mod[r][c] == runColor {
				runLen++
			} else {
				if runLen >= 5 {
					score += 3 + (runLen - 5)
				}
				runColor = m.mod[r][c]
				runLen = 1
			}
		}
		if runLen >= 5 {
			score += 3 + (runLen - 5)
		}
	}

	// Rule 2: 2x2 blocks
	for r := 0; r < m.size-1; r++ {
		for c := 0; c < m.size-1; c++ {
			v := m.mod[r][c]
			if m.mod[r][c+1] == v && m.mod[r+1][c] == v && m.mod[r+1][c+1] == v {
				score += 3
			}
		}
	}

	// Rule 3: finder-like patterns
	p1 := []bool{true, false, true, true, true, false, true, false, false, false, false}
	p2 := []bool{false, false, false, false, true, false, true, true, true, false, true}
	for r := 0; r < m.size; r++ {
		for c := 0; c <= m.size-11; c++ {
			m1, m2 := true, true
			for k := 0; k < 11; k++ {
				if m.mod[r][c+k] != p1[k] {
					m1 = false
				}
				if m.mod[r][c+k] != p2[k] {
					m2 = false
				}
			}
			if m1 || m2 {
				score += 40
			}
		}
	}
	for c := 0; c < m.size; c++ {
		for r := 0; r <= m.size-11; r++ {
			m1, m2 := true, true
			for k := 0; k < 11; k++ {
				if m.mod[r+k][c] != p1[k] {
					m1 = false
				}
				if m.mod[r+k][c] != p2[k] {
					m2 = false
				}
			}
			if m1 || m2 {
				score += 40
			}
		}
	}

	// Rule 4: dark ratio
	darkCount := 0
	for r := 0; r < m.size; r++ {
		for c := 0; c < m.size; c++ {
			if m.mod[r][c] {
				darkCount++
			}
		}
	}
	pct := (darkCount * 100) / (m.size * m.size)
	prev5 := (pct / 5) * 5
	next5 := prev5 + 5
	d1 := abs(prev5-50) / 5
	d2 := abs(next5-50) / 5
	if d1 < d2 {
		score += d1 * 10
	} else {
		score += d2 * 10
	}
	return score
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// Matrix generates a QR code boolean grid (true = dark module).
func Matrix(text string) ([][]bool, error) {
	payload := []byte(text)
	var chosen *versionSpec
	for i := range versions {
		maxBytes := (versions[i].dataCodewords*8 - 12) / 8
		if len(payload) <= maxBytes {
			chosen = &versions[i]
			break
		}
	}
	if chosen == nil {
		return nil, errors.New("text too long for QR code")
	}

	data := encodeData(payload, *chosen)
	codewords := interleaveCodewords(data, *chosen)

	base := newMatrix(chosen.size)
	base.drawFunctionPatterns(*chosen)
	base.placeData(codewords)

	var best *matrix
	bestPenalty := 1 << 30
	for mask := 0; mask < 8; mask++ {
		cand := base.clone()
		cand.applyMask(mask)
		cand.drawFormatInfo(mask)
		p := cand.penaltyScore()
		if p < bestPenalty {
			bestPenalty = p
			best = cand
		}
	}
	return best.mod, nil
}

// RenderTerminal renders the QR matrix as compact UTF-8 half-block art with a 2-module quiet zone.
func RenderTerminal(text string) (string, error) {
	mod, err := Matrix(text)
	if err != nil {
		return "", err
	}
	n := len(mod)
	quiet := 2
	total := n + quiet*2

	isDark := func(r, c int) bool {
		rr, cc := r-quiet, c-quiet
		if rr < 0 || rr >= n || cc < 0 || cc >= n {
			return false
		}
		return mod[rr][cc]
	}

	var sb strings.Builder
	// Render white border around dark modules (inverted half-blocks look crisp on dark terminals,
	// while using light background characters ensures reliable scanning on both light & dark themes).
	for r := 0; r < total; r += 2 {
		sb.WriteString("  ")
		for c := 0; c < total; c++ {
			topDark := isDark(r, c)
			botDark := false
			if r+1 < total {
				botDark = isDark(r+1, c)
			}
			// On standard dark terminal backgrounds, bright block = white module, space = dark module.
			topWhite := !topDark
			botWhite := !botDark
			switch {
			case topWhite && botWhite:
				sb.WriteRune('█')
			case topWhite && !botWhite:
				sb.WriteRune('▀')
			case !topWhite && botWhite:
				sb.WriteRune('▄')
			default:
				sb.WriteRune(' ')
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String(), nil
}
