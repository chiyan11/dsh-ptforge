package pkt

// Twofish-128/192/256 block cipher.
//
// Ported line-for-line from ptforge/ptcrypto/twofish.py, which is Bjorn
// Edstrom's Python translation of Dr Brian Gladman's reference implementation
// (vendor code: the algorithm and the q-permutation constants must not be
// "improved" here).  Only the 128-bit key form is exercised by Packet Tracer.

const blockSize = 16

var (
	tab5b = [4]uint32{0, 90, 180, 238}
	tabEF = [4]uint32{0, 238, 180, 90}
	ror4  = [16]uint32{0, 8, 1, 9, 2, 10, 3, 11, 4, 12, 5, 13, 6, 14, 7, 15}
	ashx  = [16]uint32{0, 9, 2, 11, 4, 13, 6, 15, 8, 1, 10, 3, 12, 5, 14, 7}
	qt0   = [2][16]uint32{{8, 1, 7, 13, 6, 15, 3, 2, 0, 11, 5, 9, 14, 12, 10, 4}, {2, 8, 11, 13, 15, 7, 6, 14, 3, 1, 9, 4, 0, 10, 12, 5}}
	qt1   = [2][16]uint32{{14, 12, 11, 8, 1, 2, 3, 5, 15, 4, 10, 6, 7, 0, 9, 13}, {1, 14, 2, 11, 4, 12, 3, 7, 6, 13, 10, 5, 15, 9, 0, 8}}
	qt2   = [2][16]uint32{{11, 10, 5, 14, 6, 13, 9, 0, 12, 8, 15, 3, 2, 4, 7, 1}, {4, 12, 7, 5, 1, 6, 9, 10, 0, 14, 13, 8, 2, 11, 3, 15}}
	qt3   = [2][16]uint32{{13, 7, 15, 4, 1, 2, 6, 14, 9, 11, 3, 0, 8, 5, 12, 10}, {11, 9, 5, 1, 12, 3, 13, 14, 6, 4, 7, 15, 2, 0, 8, 10}}
)

// Twofish holds an expanded key.
type Twofish struct {
	kLen int
	lKey [40]uint32
	sKey [4]uint32
	qTab [2][256]uint32
	mTab [4][256]uint32
	mk   [4][256]uint32
}

func byteOf(x uint32, n uint) uint32 { return (x >> (8 * n)) & 0xff }

func rotr32(x uint32, n uint) uint32 { return (x >> n) | (x << (32 - n)) }
func rotl32(x uint32, n uint) uint32 { return (x << n) | (x >> (32 - n)) }

func qp(n int, x uint32) uint32 {
	a0 := x >> 4
	b0 := x & 15
	a1 := a0 ^ b0
	b1 := ror4[b0] ^ ashx[a0]
	a2 := qt0[n][a1]
	b2 := qt1[n][b1]
	a3 := a2 ^ b2
	b3 := ror4[b2] ^ ashx[a2]
	a4 := qt2[n][a3]
	b4 := qt3[n][b3]
	return (b4 << 4) | a4
}

// NewTwofish expands key (16, 24 or 32 bytes).  The Python source rejects
// anything else with KeyError; callers only ever pass 16 bytes.
func NewTwofish(key []byte) (*Twofish, error) {
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return nil, errKeySize
	}
	t := &Twofish{}
	for i := 0; i < 256; i++ {
		t.qTab[0][i] = qp(0, uint32(i))
		t.qTab[1][i] = qp(1, uint32(i))
	}
	for i := 0; i < 256; i++ {
		f01 := t.qTab[1][i]
		f5b := f01 ^ (f01 >> 2) ^ tab5b[f01&3]
		fef := f01 ^ (f01 >> 1) ^ (f01 >> 2) ^ tabEF[f01&3]
		t.mTab[0][i] = f01 + (f5b << 8) + (fef << 16) + (fef << 24)
		t.mTab[2][i] = f5b + (fef << 8) + (f01 << 16) + (fef << 24)

		f01 = t.qTab[0][i]
		f5b = f01 ^ (f01 >> 2) ^ tab5b[f01&3]
		fef = f01 ^ (f01 >> 1) ^ (f01 >> 2) ^ tabEF[f01&3]
		t.mTab[1][i] = fef + (fef << 8) + (f5b << 16) + (f01 << 24)
		t.mTab[3][i] = f5b + (f01 << 8) + (fef << 16) + (f5b << 24)
	}

	var inKey [32]uint32
	for i := 0; i < len(key)/4; i++ {
		inKey[i] = uint32(key[4*i]) | uint32(key[4*i+1])<<8 | uint32(key[4*i+2])<<16 | uint32(key[4*i+3])<<24
	}
	t.kLen = len(key) / 8
	var meKey, moKey [4]uint32
	for i := 0; i < t.kLen; i++ {
		meKey[i] = inKey[2*i]
		moKey[i] = inKey[2*i+1]
		t.sKey[t.kLen-i-1] = mdsRem(meKey[i], moKey[i])
	}
	for i := 0; i < 40; i += 2 {
		a := uint32(0x01010101) * uint32(i)
		b := a + 0x01010101
		a = t.hFun(a, meKey)
		b = rotl32(t.hFun(b, moKey), 8)
		t.lKey[i] = a + b
		t.lKey[i+1] = rotl32(a+2*b, 9)
	}
	t.genMkTab()
	return t, nil
}

// q is the table accessor used by the key-schedule expressions below.
func (t *Twofish) q(tab int, v uint32) uint32 { return t.qTab[tab][v&0xff] }

func (t *Twofish) genMkTab() {
	k := t.sKey
	b := byteOf
	for i := 0; i < 256; i++ {
		by := uint32(i)
		switch t.kLen {
		case 2:
			t.mk[0][i] = t.mTab[0][t.q(0, t.q(0, by)^b(k[1], 0))^b(k[0], 0)]
			t.mk[1][i] = t.mTab[1][t.q(0, t.q(1, by)^b(k[1], 1))^b(k[0], 1)]
			t.mk[2][i] = t.mTab[2][t.q(1, t.q(0, by)^b(k[1], 2))^b(k[0], 2)]
			t.mk[3][i] = t.mTab[3][t.q(1, t.q(1, by)^b(k[1], 3))^b(k[0], 3)]
		case 3:
			t.mk[0][i] = t.mTab[0][t.q(0, t.q(0, t.q(1, by)^b(k[2], 0))^b(k[1], 0))^b(k[0], 0)]
			t.mk[1][i] = t.mTab[1][t.q(0, t.q(1, t.q(1, by)^b(k[2], 1))^b(k[1], 1))^b(k[0], 1)]
			t.mk[2][i] = t.mTab[2][t.q(1, t.q(0, t.q(0, by)^b(k[2], 2))^b(k[1], 2))^b(k[0], 2)]
			t.mk[3][i] = t.mTab[3][t.q(1, t.q(1, t.q(0, by)^b(k[2], 3))^b(k[1], 3))^b(k[0], 3)]
		case 4:
			t.mk[0][i] = t.mTab[0][t.q(0, t.q(0, t.q(1, t.q(1, by)^b(k[3], 0))^b(k[2], 0))^b(k[1], 0))^b(k[0], 0)]
			t.mk[1][i] = t.mTab[1][t.q(0, t.q(1, t.q(1, t.q(0, by)^b(k[3], 1))^b(k[2], 1))^b(k[1], 1))^b(k[0], 1)]
			t.mk[2][i] = t.mTab[2][t.q(1, t.q(0, t.q(0, t.q(0, by)^b(k[3], 2))^b(k[2], 2))^b(k[1], 2))^b(k[0], 2)]
			t.mk[3][i] = t.mTab[3][t.q(1, t.q(1, t.q(0, t.q(1, by)^b(k[3], 3))^b(k[2], 3))^b(k[1], 3))^b(k[0], 3)]
		}
	}
}

func (t *Twofish) hFun(x uint32, key [4]uint32) uint32 {
	b0 := byteOf(x, 0)
	b1 := byteOf(x, 1)
	b2 := byteOf(x, 2)
	b3 := byteOf(x, 3)
	if t.kLen >= 4 {
		b0 = t.q(1, b0) ^ byteOf(key[3], 0)
		b1 = t.q(0, b1) ^ byteOf(key[3], 1)
		b2 = t.q(0, b2) ^ byteOf(key[3], 2)
		b3 = t.q(1, b3) ^ byteOf(key[3], 3)
	}
	if t.kLen >= 3 {
		b0 = t.q(1, b0) ^ byteOf(key[2], 0)
		b1 = t.q(1, b1) ^ byteOf(key[2], 1)
		b2 = t.q(0, b2) ^ byteOf(key[2], 2)
		b3 = t.q(0, b3) ^ byteOf(key[2], 3)
	}
	if t.kLen >= 2 {
		b0 = t.q(0, t.q(0, b0)^byteOf(key[1], 0)) ^ byteOf(key[0], 0)
		b1 = t.q(0, t.q(1, b1)^byteOf(key[1], 1)) ^ byteOf(key[0], 1)
		b2 = t.q(1, t.q(0, b2)^byteOf(key[1], 2)) ^ byteOf(key[0], 2)
		b3 = t.q(1, t.q(1, b3)^byteOf(key[1], 3)) ^ byteOf(key[0], 3)
	}
	return t.mTab[0][b0] ^ t.mTab[1][b1] ^ t.mTab[2][b2] ^ t.mTab[3][b3]
}

func mdsRem(p0, p1 uint32) uint32 {
	for i := 0; i < 8; i++ {
		t := p1 >> 24
		p1 = (p1 << 8) | (p0 >> 24)
		p0 = p0 << 8
		u := t << 1
		if t&0x80 != 0 {
			u ^= 0x0000014d
		}
		p1 ^= t ^ (u << 16)
		u ^= t >> 1
		if t&0x01 != 0 {
			u ^= 0x0000014d >> 1
		}
		p1 ^= (u << 24) | (u << 8)
	}
	return p1
}

// EncryptBlock encrypts one 16-byte block from src into dst.
func (t *Twofish) EncryptBlock(dst, src []byte) {
	var blk [4]uint32
	for i := 0; i < 4; i++ {
		blk[i] = (uint32(src[4*i]) | uint32(src[4*i+1])<<8 | uint32(src[4*i+2])<<16 | uint32(src[4*i+3])<<24) ^ t.lKey[i]
	}
	for i := 0; i < 8; i++ {
		t1 := t.mk[0][byteOf(blk[1], 3)] ^ t.mk[1][byteOf(blk[1], 0)] ^ t.mk[2][byteOf(blk[1], 1)] ^ t.mk[3][byteOf(blk[1], 2)]
		t0 := t.mk[0][byteOf(blk[0], 0)] ^ t.mk[1][byteOf(blk[0], 1)] ^ t.mk[2][byteOf(blk[0], 2)] ^ t.mk[3][byteOf(blk[0], 3)]
		blk[2] = rotr32(blk[2]^(t0+t1+t.lKey[4*i+8]), 1)
		blk[3] = rotl32(blk[3], 1) ^ (t0 + 2*t1 + t.lKey[4*i+9])

		t1 = t.mk[0][byteOf(blk[3], 3)] ^ t.mk[1][byteOf(blk[3], 0)] ^ t.mk[2][byteOf(blk[3], 1)] ^ t.mk[3][byteOf(blk[3], 2)]
		t0 = t.mk[0][byteOf(blk[2], 0)] ^ t.mk[1][byteOf(blk[2], 1)] ^ t.mk[2][byteOf(blk[2], 2)] ^ t.mk[3][byteOf(blk[2], 3)]
		blk[0] = rotr32(blk[0]^(t0+t1+t.lKey[4*i+10]), 1)
		blk[1] = rotl32(blk[1], 1) ^ (t0 + 2*t1 + t.lKey[4*i+11])
	}
	out := [4]uint32{blk[2] ^ t.lKey[4], blk[3] ^ t.lKey[5], blk[0] ^ t.lKey[6], blk[1] ^ t.lKey[7]}
	for i := 0; i < 4; i++ {
		dst[4*i] = byte(out[i])
		dst[4*i+1] = byte(out[i] >> 8)
		dst[4*i+2] = byte(out[i] >> 16)
		dst[4*i+3] = byte(out[i] >> 24)
	}
}

// Encrypt encrypts every 16-byte block of src into dst.
func (t *Twofish) Encrypt(dst, src []byte) {
	for off := 0; off+blockSize <= len(src); off += blockSize {
		t.EncryptBlock(dst[off:off+blockSize], src[off:off+blockSize])
	}
}
