package pkt

import "errors"

var errKeySize = errors.New("twofish: key must be 16, 24 or 32 bytes")

// cmac is the AES-CMAC construction of RFC 4493 applied to Twofish.
type cmac struct {
	enc    func(dst, src []byte)
	k1, k2 [16]byte
}

func leftShiftOne(in [16]byte) (out [16]byte) {
	carry := byte(0)
	for i := 15; i >= 0; i-- {
		out[i] = (in[i] << 1) | carry
		carry = in[i] >> 7
	}
	return out
}

func xor16(a, b [16]byte) (out [16]byte) {
	for i := range out {
		out[i] = a[i] ^ b[i]
	}
	return out
}

func padBlock(block []byte) [16]byte {
	var out [16]byte
	copy(out[:], block)
	out[len(block)] = 0x80
	return out
}

func newCMAC(enc func(dst, src []byte)) *cmac {
	c := &cmac{enc: enc}
	var zero [16]byte
	var l [16]byte
	enc(l[:], zero[:])
	k1 := leftShiftOne(l)
	if l[0]&0x80 != 0 {
		k1[15] ^= 0x87
	}
	k2 := leftShiftOne(k1)
	if k1[0]&0x80 != 0 {
		k2[15] ^= 0x87
	}
	c.k1, c.k2 = k1, k2
	return c
}

func (c *cmac) digest(data []byte) []byte {
	var last [16]byte
	n := len(data) / 16
	rem := len(data) % 16
	var blocks [][16]byte
	for i := 0; i < n; i++ {
		var block [16]byte
		copy(block[:], data[i*16:])
		blocks = append(blocks, block)
	}
	if rem == 0 && n == 0 {
		last = xor16(padBlock(nil), c.k2)
	} else if rem == 0 {
		last = xor16(blocks[n-1], c.k1)
		blocks = blocks[:n-1]
	} else {
		last = xor16(padBlock(data[n*16:]), c.k2)
	}
	var x, out [16]byte
	for _, block := range blocks {
		sum := xor16(x, block)
		c.enc(out[:], sum[:])
		x = out
	}
	sum := xor16(x, last)
	c.enc(out[:], sum[:])
	return out[:]
}
