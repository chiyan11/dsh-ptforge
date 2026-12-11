package assets

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// The embedded copy is produced by copying ptforge/assets.  This test fails as
// soon as the two drift, which is the same failure mode scripts/sync_engine.ps1
// allowed for the Python engine copy.
func TestAssetsMatchPythonTree(t *testing.T) {
	pythonRoot, err := filepath.Abs(filepath.Join("..", "..", "ptforge", "assets"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pythonRoot); err != nil {
		t.Skip("python asset tree not present")
	}
	check := func(rel string) {
		t.Helper()
		want, err := os.ReadFile(filepath.Join(pythonRoot, rel))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		got, err := content.ReadFile(filepath.ToSlash(rel))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s differs from ptforge/assets; re-run the asset copy", rel)
		}
	}
	check("skeleton_8.1.1.xml")
	check("port_names.json")
	entries, err := os.ReadDir(filepath.Join(pythonRoot, "templates"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if got := Models(); len(got) != len(names) {
		t.Fatalf("models: %d embedded vs %d python", len(got), len(names))
	}
	for _, name := range names {
		check(filepath.Join("templates", name))
	}
}
