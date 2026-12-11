// Package assets embeds the device templates and the blank topology skeleton
// that the Python engine reads from ptforge/assets at run time.  Embedding keeps
// the Go binary self-contained (P6: wheel/npm/Docker distribution) while a test
// pins the copy against the Python tree so the two cannot drift silently.
package assets

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

//go:embed skeleton_8.1.1.xml port_names.json templates/*.xml
var content embed.FS

// Models lists the available device models (template file stems), sorted.
func Models() []string {
	entries, err := fs.ReadDir(content, "templates")
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".xml") {
			continue
		}
		out = append(out, strings.TrimSuffix(entry.Name(), ".xml"))
	}
	sort.Strings(out)
	return out
}

// Template returns the raw XML of one device template.
func Template(model string) ([]byte, error) {
	data, err := content.ReadFile("templates/" + model + ".xml")
	if err != nil {
		return nil, fmt.Errorf("unknown device model %q; available: %s", model, strings.Join(Models(), ", "))
	}
	return data, nil
}

// Skeleton returns the blank 8.1.1 topology document.
func Skeleton() ([]byte, error) {
	data, err := content.ReadFile("skeleton_8.1.1.xml")
	if err != nil {
		return nil, fmt.Errorf("missing skeleton asset: %w", err)
	}
	return data, nil
}

// Names reads an optional auxiliary file (port_names.json and friends).
func Names(name string) ([]byte, error) { return content.ReadFile(name) }
