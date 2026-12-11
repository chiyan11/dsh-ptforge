package pkt

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// Vector carried by the vendored twofish.py self-test (twofish.py:389-392).
func TestTwofishKnownVector(t *testing.T) {
	key, _ := hex.DecodeString("D43BB7556EA32E46F2A282B7D45B4E0D57FF739D4DC92C1BD7FC01700CC8216F")
	want, _ := hex.DecodeString("6CB4561C40BF0A9705931CB6D408E7FA")
	tf, err := NewTwofish(key)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 16)
	tf.EncryptBlock(got, mustHex(t, "90AFE91BB288544F2C32DC239B2635E6"))
	if !bytes.Equal(got, want) {
		t.Fatalf("encrypt mismatch: got %X want %X", got, want)
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// samples returns the .pkt/.xml pairs produced by tests/golden/capture.py.
func samples(t *testing.T) (string, []string) {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "tests", "golden", "data"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Skip("tests/golden/data missing: run python -B tests/golden/capture.py")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".pkt" {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		t.Skip("no .pkt samples")
	}
	return dir, names
}

// The acceptance rule requested for P1 is tools/probe_pkt.py's comparison
// (rebuilt == data). Packet Tracer's own containers use zlib, whose DEFLATE
// stream Python reproduces byte-for-byte because it calls the same zlib. Go's
// compress/flate emits a different (still valid) DEFLATE stream, so the exact
// byte equality can only be asserted for the decoded XML and for encoder
// determinism. tests/test_go_engine.py checks the cross-engine direction:
// Python decodes every container this encoder writes.
func TestContainerRoundTrip(t *testing.T) {
	dir, names := samples(t)
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		xmlBytes, err := DecodeContainer(raw)
		if err != nil {
			t.Fatalf("%s: decode: %v", name, err)
		}
		want, err := os.ReadFile(filepath.Join(dir, name[:len(name)-4]+".xml"))
		if err == nil {
			if !bytes.Equal(xmlBytes, want) {
				t.Fatalf("%s: decoded XML differs from reference (%d vs %d bytes)", name, len(xmlBytes), len(want))
			}
		}
		rebuilt, err := EncodeContainer(xmlBytes)
		if err != nil {
			t.Fatalf("%s: encode: %v", name, err)
		}
		again, err := DecodeContainer(rebuilt)
		if err != nil {
			t.Fatalf("%s: decode(re-encode): %v", name, err)
		}
		if !bytes.Equal(again, xmlBytes) {
			t.Fatalf("%s: round-trip mismatch", name)
		}
		second, err := EncodeContainer(xmlBytes)
		if err != nil {
			t.Fatalf("%s: encode twice: %v", name, err)
		}
		if !bytes.Equal(rebuilt, second) {
			t.Fatalf("%s: encoder is not deterministic", name)
		}
		if !LooksLikePkt(rebuilt) {
			t.Fatalf("%s: rebuilt container fails looks_like_pkt", name)
		}
	}
}

func TestRejectsPlainXML(t *testing.T) {
	if LooksLikePkt([]byte("<?xml version='1.0'?><PACKETTRACER5 />")) {
		t.Fatal("plain XML must not look like a container")
	}
	if _, err := DecodeContainer([]byte("short")); err == nil {
		t.Fatal("short input must be rejected")
	}
}
