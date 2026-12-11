package pkt

// ctr is a big-endian 128-bit counter mode, matching Crypto++ (the reference
// the Python port was written against).
type ctr struct {
	enc     func(dst, src []byte)
	counter [16]byte
	stream  [16]byte
}

func newCTR(enc func(dst, src []byte), initial [16]byte) *ctr {
	return &ctr{enc: enc, counter: initial}
}

func incCounterBE(c *[16]byte) {
	for i := 15; i >= 0; i-- {
		c[i]++
		if c[i] != 0 {
			return
		}
	}
}

func (c *ctr) process(data []byte) []byte {
	out := make([]byte, len(data))
	off := 0
	for off < len(data) {
		c.enc(c.stream[:], c.counter[:])
		incCounterBE(&c.counter)
		block := data[off:]
		if len(block) > 16 {
			block = block[:16]
		}
		for i := range block {
			out[off+i] = block[i] ^ c.stream[i]
		}
		off += 16
	}
	return out
}
