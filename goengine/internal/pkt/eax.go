package pkt

import "errors"

// eax is EAX mode (Bellare/Rogaway/Wagner) over Twofish.
type eax struct {
	enc  func(dst, src []byte)
	cmac *cmac
}

func newEAX(enc func(dst, src []byte)) *eax {
	return &eax{enc: enc, cmac: newCMAC(enc)}
}

func (e *eax) omac(prefix byte, data []byte) []byte {
	buf := make([]byte, 16, 16+len(data))
	buf[15] = prefix
	buf = append(buf, data...)
	return e.cmac.digest(buf)
}

func xorBytes(a, b []byte) []byte {
	out := make([]byte, len(a))
	for i := range a {
		out[i] = a[i] ^ b[i]
	}
	return out
}

func (e *eax) encrypt(nonce, plaintext []byte) (ciphertext, tag []byte) {
	nTag := e.omac(0x00, nonce)
	hTag := e.omac(0x01, nil)
	var initial [16]byte
	copy(initial[:], nTag)
	c := newCTR(e.enc, initial)
	ciphertext = c.process(plaintext)
	cTag := e.omac(0x02, ciphertext)
	return ciphertext, xorBytes(xorBytes(nTag, hTag), cTag)
}

var errAuth = errors.New("eax authentication failed")

func (e *eax) decrypt(nonce, ciphertext, tag []byte) ([]byte, error) {
	nTag := e.omac(0x00, nonce)
	var initial [16]byte
	copy(initial[:], nTag)
	c := newCTR(e.enc, initial)
	plaintext := c.process(ciphertext)
	hTag := e.omac(0x01, nil)
	cTag := e.omac(0x02, ciphertext)
	expected := xorBytes(xorBytes(nTag, hTag), cTag)
	if len(expected) != len(tag) || !bytesEqual(expected, tag) {
		return nil, errAuth
	}
	return plaintext, nil
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
