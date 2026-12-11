package pkt

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
)

var errFormat = errors.New("pkt: not a Packet Tracer 7.x/8.x container")

// uncompressQt decodes Qt's qCompress layout: big-endian u32 raw size, then a
// zlib stream.
func uncompressQt(blob []byte) ([]byte, error) {
	if len(blob) < 5 {
		return nil, errors.New("compressed payload too short")
	}
	size := binary.BigEndian.Uint32(blob[:4])
	zr, err := zlib.NewReader(bytes.NewReader(blob[4:]))
	if err != nil {
		return nil, errFormat
	}
	raw, err := io.ReadAll(zr)
	zr.Close()
	if err != nil {
		return nil, errFormat
	}
	if int(size) > len(raw) {
		return nil, errFormat
	}
	return raw[:size], nil
}

// compressQt encodes the qCompress layout.  Packet Tracer's own saves use
// zlib level 6; the exact stream need not match, only the format (level 9 is
// rejected by PT, so never raise the level here).
func compressQt(raw []byte) []byte {
	var buf bytes.Buffer
	buf.Grow(len(raw)/2 + 16)
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], uint32(len(raw)))
	buf.Write(head[:])
	zw := zlib.NewWriter(&buf)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	return buf.Bytes()
}
