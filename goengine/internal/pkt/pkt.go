// Package pkt implements Cisco Packet Tracer's .pkt container codec.
//
// Pipeline (Packet Tracer 8.1.1):
//
//	bytes -> stage-1 (reverse + XOR (L - i*L) & 0xFF)
//	      -> Twofish-128 (key 16*0x89) in EAX mode (nonce 16*0x10, 16-byte tag)
//	      -> stage-2 (XOR (L - i) & 0xFF)
//	      -> Qt qCompress payload
//	      -> UTF-8 XML
package pkt

import "errors"

const (
	tagSize = 16
	keyByte = 0x89
	nonceBt = 0x10
)

func maskStage1(size, i int) byte { return byte((uint64(size) - uint64(i)*uint64(size)) & 0xff) }
func maskStage2(size, i int) byte { return byte((uint64(size) - uint64(i)) & 0xff) }

func deobfuscateStage1(data []byte) []byte {
	size := len(data)
	out := make([]byte, size)
	for i := 0; i < size; i++ {
		out[i] = data[size-1-i] ^ maskStage1(size, i)
	}
	return out
}

func obfuscateStage1(data []byte) []byte {
	size := len(data)
	out := make([]byte, size)
	for i := 0; i < size; i++ {
		out[size-1-i] = data[i] ^ maskStage1(size, i)
	}
	return out
}

func deobfuscateStage2(data []byte) []byte {
	out := make([]byte, len(data))
	for i, b := range data {
		out[i] = b ^ maskStage2(len(data), i)
	}
	return out
}

// DecodeContainer decrypts and decompresses a .pkt payload into XML bytes.
func DecodeContainer(data []byte) ([]byte, error) {
	if len(data) <= tagSize {
		return nil, errors.New("pkt: file too short to be a Packet Tracer save")
	}
	stage1 := deobfuscateStage1(data)
	ciphertext, tag := stage1[:len(stage1)-tagSize], stage1[len(stage1)-tagSize:]

	tf, err := NewTwofish(bytesRepeat(keyByte, 16))
	if err != nil {
		return nil, err
	}
	e := newEAX(tf.EncryptBlock)
	plaintext, err := e.decrypt(bytesRepeat(nonceBt, 16), ciphertext, tag)
	if err != nil {
		return nil, errors.New("pkt: EAX authentication failed - not a PT 7.x/8.x container, or the fixed key/nonce has changed")
	}
	return uncompressQt(deobfuscateStage2(plaintext))
}

// EncodeContainer compresses and encrypts XML into .pkt container bytes.
func EncodeContainer(xml []byte) ([]byte, error) {
	payload := compressQt(xml)
	tf, err := NewTwofish(bytesRepeat(keyByte, 16))
	if err != nil {
		return nil, err
	}
	e := newEAX(tf.EncryptBlock)
	ciphertext, tag := e.encrypt(bytesRepeat(nonceBt, 16), deobfuscateStage2(payload))
	return obfuscateStage1(append(ciphertext, tag...)), nil
}

// LooksLikePkt is the cheap structural probe used by tools/probe_pkt.py.
func LooksLikePkt(data []byte) bool {
	if len(data) <= 32 || len(data) >= 64*1024*1024 {
		return false
	}
	head := data[:2]
	if head[0] == 'P' && head[1] == 'K' {
		return false
	}
	if head[0] == 0x1f && head[1] == 0x8b {
		return false
	}
	if head[0] == '<' && head[1] == '?' {
		return false
	}
	allPrintable := true
	for _, b := range data[:16] {
		if b < 32 || b >= 127 {
			allPrintable = false
			break
		}
	}
	return !allPrintable
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
