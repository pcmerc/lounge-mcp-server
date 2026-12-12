package chat

// Compact word vectors for the in-memory stores (MemStore, FileStore). The
// vectors they rank messages by (memory.HashEmbedder: one slot per hashed
// word, 512 slots) are almost all zeros, so only the slots that aren't are
// kept: a typical message's vector shrinks from 2 KB to about 100 bytes,
// and scoring one touches only its words. A vector that isn't mostly zeros
// (another embedder) is kept whole.

import "math"

type compactVec struct {
	dims  int
	idx   []uint16  // the slots that aren't zero, in order
	val   []float32 // their values
	dense []float32 // or the whole vector
}

// compactOf keeps v small; nil for no vector.
func compactOf(v []float32) *compactVec {
	if len(v) == 0 {
		return nil
	}
	n := 0
	for _, x := range v {
		if x != 0 {
			n++
		}
	}
	c := &compactVec{dims: len(v)}
	// A slot costs 6 bytes kept apart (index and value), 4 kept whole.
	if len(v) > math.MaxUint16+1 || n*6 >= len(v)*4 {
		c.dense = append([]float32(nil), v...)
		return c
	}
	c.idx, c.val = make([]uint16, 0, n), make([]float32, 0, n)
	for i, x := range v {
		if x != 0 {
			c.idx = append(c.idx, uint16(i))
			c.val = append(c.val, x)
		}
	}
	return c
}

// dot is the cosine with q (both L2-normalised, as memory.Cosine), or 0
// when the sizes differ.
func (c *compactVec) dot(q []float32) float64 {
	if c == nil || len(q) != c.dims {
		return 0
	}
	var s float64
	if c.dense != nil {
		for i, x := range c.dense {
			s += float64(x * q[i])
		}
		return s
	}
	for j, i := range c.idx {
		s += float64(c.val[j] * q[i])
	}
	return s
}
