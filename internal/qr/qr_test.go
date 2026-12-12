package qr

import (
	"strings"
	"testing"
)

// The encoder was also checked against OpenCV's decoders (all eight masks,
// versions 1-15, ASCII and UTF-8); these tests guard the structure.

func TestSizesAndLimits(t *testing.T) {
	for _, tc := range []struct {
		n, version int
	}{{1, 1}, {14, 1}, {15, 2}, {120, 7}, {140, 8}, {410, 15}} {
		c, err := Encode(strings.Repeat("a", tc.n))
		if err != nil || c.Size != 17+4*tc.version {
			t.Errorf("%d bytes: size %v, err %v (want version %d)", tc.n, c, err, tc.version)
		}
	}
	if _, err := Encode(strings.Repeat("a", 413)); err == nil {
		t.Error("too-long text accepted")
	}
}

func TestFunctionPatterns(t *testing.T) {
	c, err := Encode("otpauth://totp/Lounge:ann?secret=JBSWY3DPEHPK3PXP&issuer=Lounge")
	if err != nil {
		t.Fatal(err)
	}
	n := c.Size
	finder := []string{"1111111", "1000001", "1011101", "1011101", "1011101", "1000001", "1111111"}
	for _, corner := range [][2]int{{0, 0}, {n - 7, 0}, {0, n - 7}} {
		for dy, row := range finder {
			for dx, ch := range row {
				if c.Modules[corner[1]+dy][corner[0]+dx] != (ch == '1') {
					t.Fatalf("finder at %v differs at %d,%d", corner, dx, dy)
				}
			}
		}
	}
	for i := 8; i < n-8; i++ { // timing patterns alternate
		if c.Modules[6][i] != (i%2 == 0) || c.Modules[i][6] != (i%2 == 0) {
			t.Fatalf("timing pattern broken at %d", i)
		}
	}
	if !c.Modules[n-8][8] {
		t.Fatal("dark module missing")
	}
	// Both copies of the format information agree and carry level M.
	var a, b int
	for i := 0; i <= 5; i++ {
		a |= bit(c.Modules[i][8]) << i
	}
	a |= bit(c.Modules[7][8])<<6 | bit(c.Modules[8][8])<<7 | bit(c.Modules[8][7])<<8
	for i := 9; i < 15; i++ {
		a |= bit(c.Modules[8][14-i]) << i
	}
	for i := 0; i < 8; i++ {
		b |= bit(c.Modules[8][n-1-i]) << i
	}
	for i := 8; i < 15; i++ {
		b |= bit(c.Modules[n-15+i][8]) << i
	}
	if a != b {
		t.Fatalf("format copies differ: %015b vs %015b", a, b)
	}
	if level := (a ^ 0x5412) >> 13; level != 0 {
		t.Fatalf("error correction level bits %02b, want 00 (M)", level)
	}
	if rows := c.Rows(); len(rows) != n || len(rows[0]) != n {
		t.Fatal("Rows has the wrong shape")
	}
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}
