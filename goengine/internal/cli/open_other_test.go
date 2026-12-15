//go:build !windows

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenMissingFileReportsAbsolutePath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope-missing.pkt")
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"open", missing}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if got := stderr.String(); !strings.Contains(got, missing) {
		t.Fatalf("stderr = %q, want it to contain %q", got, missing)
	}
}

func TestOpenExistingFileExplainsWindowsRequirement(t *testing.T) {
	existing := filepath.Join(t.TempDir(), "lab.pkt")
	if err := os.WriteFile(existing, []byte("not a pkt"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"open", existing}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if got := stderr.String(); !strings.Contains(got, "the open command needs Windows and Packet Tracer 8.1.x") {
		t.Fatalf("stderr = %q, want the platform message", got)
	}
}

func TestOpenRejectsBadArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"open"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if got := stderr.String(); !strings.Contains(got, "the following arguments are required: pkt") {
		t.Fatalf("stderr = %q, want the missing-argument message", got)
	}
}
