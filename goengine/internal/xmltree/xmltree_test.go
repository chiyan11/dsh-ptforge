package xmltree

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func goldenFiles(t *testing.T) (string, []string) {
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
		if filepath.Ext(e.Name()) == ".xml" {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		t.Skip("no .xml samples")
	}
	return dir, names
}

// Byte equality with ElementTree output is what makes .pkt files re-savable.
func TestRoundTrip(t *testing.T) {
	dir, names := goldenFiles(t)
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		root, err := Parse(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := Serialize(root)
		if !bytes.Equal(got, raw) {
			i := 0
			for i < len(got) && i < len(raw) && got[i] == raw[i] {
				i++
			}
			lo := i - 120
			if lo < 0 {
				lo = 0
			}
			t.Fatalf("%s: serialisation differs at byte %d\n got: %q\nwant: %q", name, i, snippet(got, i), snippet(raw, i))
		}
	}
}

func snippet(b []byte, at int) string {
	lo := at - 60
	if lo < 0 {
		lo = 0
	}
	hi := at + 60
	if hi > len(b) {
		hi = len(b)
	}
	return string(b[lo:hi])
}

func TestQueries(t *testing.T) {
	root, err := Parse([]byte("<A><B x=\"1\"><C>hi</C><C>there</C></B><B x=\"2\" /></A>"))
	if err != nil {
		t.Fatal(err)
	}
	if got := root.FindText("B/C"); got != "hi" {
		t.Fatalf("findtext = %q", got)
	}
	if got := len(root.FindAll("B")); got != 2 {
		t.Fatalf("findall B = %d", got)
	}
	if got := root.Find("B").Get("x"); got != "1" {
		t.Fatalf("attr = %q", got)
	}
	if got := len(root.Iter("C")); got != 2 {
		t.Fatalf("iter C = %d", got)
	}
}
