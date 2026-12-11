package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// implemented lists commands whose Go port must already satisfy its golden
// contract.  Grow this set as commands are ported; the test never silently
// ignores a command it claims to support.
var implemented = map[string]bool{"models": true, "inspect": true, "state": true, "check": true, "report": true, "note": true, "web": true, "doctor": true, "build": true, "demo": true, "apply": true, "patch": true}

// mutating lists commands that write into the working tree.  Their contracts
// run against a private copy of tests/golden/data so one test cannot change the
// fixtures another test reads.
var mutating = map[string]bool{"build": true, "apply": true, "patch": true, "demo": true, "web": true, "note": true}

var uuidPattern = regexp.MustCompile("\\{[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\\}")

type contract struct {
	Argv   []string `json:"argv"`
	Code   int      `json:"code"`
	Stdout string   `json:"stdout"`
	Stderr string   `json:"stderr"`
}

func TestGoldenContracts(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "tests", "golden", "json")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skip("no golden contracts")
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var want contract
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("%s: %v", entry.Name(), err)
		}
		command := ""
		for _, arg := range want.Argv {
			if !strings.HasPrefix(arg, "-") {
				command = arg
				break
			}
		}
		if !implemented[command] {
			continue
		}
		argv := append([]string{}, want.Argv...)
		scratch := ""
		if mutating[command] {
			scratch = t.TempDir()
			copyDataDir(t, filepath.Join(root, "tests", "golden", "data"), scratch)
			for i, arg := range argv {
				const prefix = "tests/golden/data/"
				if strings.HasPrefix(arg, prefix) {
					argv[i] = filepath.ToSlash(filepath.Join(scratch, strings.TrimPrefix(arg, prefix)))
				}
			}
		}
		var stdout, stderr bytes.Buffer
		code := Run(argv, &stdout, &stderr)
		if code != want.Code {
			t.Fatalf("%s: exit %d want %d (stderr %q)", entry.Name(), code, want.Code, stderr.String())
		}
		got := stdout.String()
		expected := want.Stdout
		if scratch != "" {
			got = strings.ReplaceAll(got, filepath.ToSlash(scratch), "tests/golden/data")
			// Python's pathlib prints native separators for build/apply/demo output,
			// while the scratch path is injected in slash form.  Compare both sides
			// with forward slashes so only the actual path value matters.
			got = strings.ReplaceAll(got, "\\", "/")
			expected = strings.ReplaceAll(expected, "\\", "/")
		}
		if !jsonEqual(t, normalizeUUID(got), normalizeUUID(expected)) {
			t.Fatalf("%s: stdout differs\n got %s\nwant %s", entry.Name(), got, want.Stdout)
		}
	}
}

// jsonEqual compares two documents structurally; when either side is not JSON
// the comparison falls back to exact text so text mode is pinned too.
func jsonEqual(t *testing.T, got, want string) bool {
	t.Helper()
	left, okLeft := decodeAny(got)
	right, okRight := decodeAny(want)
	if !okLeft || !okRight {
		return normalizeText(got) == normalizeText(want)
	}
	left = normalizeSlashes(left)
	right = normalizeSlashes(right)
	ok, where := deepEqualPath(left, right, "$")
	if !ok {
		t.Logf("first difference at %s", where)
	}
	return ok
}

func deepEqualPath(a, b any, path string) (bool, string) {
	switch left := a.(type) {
	case map[string]any:
		right, ok := b.(map[string]any)
		if !ok {
			return false, path
		}
		for key := range left {
			if _, ok := right[key]; !ok {
				return false, path + "." + key
			}
		}
		for key := range right {
			if _, ok := left[key]; !ok {
				return false, path + "." + key
			}
		}
		for key, value := range left {
			if ok, where := deepEqualPath(value, right[key], path+"."+key); !ok {
				return false, where
			}
		}
		return true, path
	case []any:
		right, ok := b.([]any)
		if !ok || len(left) != len(right) {
			return false, path
		}
		for i := range left {
			if ok, where := deepEqualPath(left[i], right[i], path+"["+strconv.Itoa(i)+"]"); !ok {
				return false, where
			}
		}
		return true, path
	case json.Number:
		right, ok := b.(json.Number)
		if !ok {
			return false, path
		}
		l, err1 := strconv.ParseFloat(string(left), 64)
		r, err2 := strconv.ParseFloat(string(right), 64)
		return err1 == nil && err2 == nil && l == r, path
	default:
		return reflect.DeepEqual(a, b), path
	}
}

func normalizeUUID(text string) string { return uuidPattern.ReplaceAllString(text, "{UUID}") }

// normalizeText makes native path separators platform-neutral.  Golden records
// are captured on Windows (backslash) but CI regenerates and runs on Linux, so
// both sides are compared with forward slashes; text mode is otherwise verbatim.
func normalizeText(text string) string { return strings.ReplaceAll(text, "\\", "/") }

func normalizeSlashes(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = normalizeSlashes(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = normalizeSlashes(item)
		}
		return out
	case string:
		return strings.ReplaceAll(v, "\\", "/")
	default:
		return value
	}
}

func copyDataDir(t *testing.T, from, to string) {
	t.Helper()
	entries, err := os.ReadDir(from)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(from, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(to, entry.Name()), data, 0o666); err != nil {
			t.Fatal(err)
		}
	}
}

func decodeAny(text string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	return value, true
}

func deepEqual(a, b any) bool {
	switch left := a.(type) {
	case map[string]any:
		right, ok := b.(map[string]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for key, value := range left {
			if !deepEqual(value, right[key]) {
				return false
			}
		}
		return true
	case []any:
		right, ok := b.([]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for i := range left {
			if !deepEqual(left[i], right[i]) {
				return false
			}
		}
		return true
	case json.Number:
		right, ok := b.(json.Number)
		if !ok {
			return false
		}
		l, err1 := strconv.ParseFloat(string(left), 64)
		r, err2 := strconv.ParseFloat(string(right), 64)
		return err1 == nil && err2 == nil && l == r
	default:
		return reflect.DeepEqual(a, b)
	}
}
