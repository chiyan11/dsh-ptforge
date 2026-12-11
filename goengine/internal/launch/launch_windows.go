//go:build windows

// Package launch starts Packet Tracer itself and verifies what it opened.
package launch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"dsh-ptforge/goengine/internal/winapi"
)

// DefaultExe is where Packet Tracer 8.1.1 installs by default.
const DefaultExe = "D:\\Cisco Packet Tracer 8.1.1\\bin\\PacketTracer.exe"

// Windows creation flags that let PT outlive the agent process that started it.
// DSH (and most agent runners) put tool commands in a job object; a plain child
// would be killed the moment the tool call returns.
const (
	createBreakawayFromJob = 0x01000000
	detachedProcess        = 0x00000008
	createNewProcessGroup  = 0x00000200
)

// FindWindows returns every visible top level window of pid.
func FindWindows(pid int) []winapi.Window { return winapi.WindowsOfPID(pid) }

// OpenInPT starts Packet Tracer with path and returns the process id.
func OpenInPT(path string) (int, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	if _, err := os.Stat(absolute); err != nil {
		// Python raises FileNotFoundError(path); keep the message identical so
		// the plugin error and the CLI stderr carry the path, not a syscall text.
		if os.IsNotExist(err) {
			return 0, fmt.Errorf("%s", absolute)
		}
		return 0, err
	}
	exe := DefaultExe
	dir := filepath.Dir(exe)
	flags := uint32(detachedProcess | createNewProcessGroup)
	pid, err := start(exe, absolute, dir, flags|createBreakawayFromJob)
	if err != nil {
		// The surrounding job may forbid breakaway; detached is still better
		// than inheriting the console, so retry without the breakaway bit.
		pid, err = start(exe, absolute, dir, flags)
		if err != nil {
			return 0, err
		}
	}
	return pid, nil
}

func start(exe, argument, dir string, flags uint32) (int, error) {
	command := exec.Command(exe, argument)
	command.Dir = dir
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
	if err := command.Start(); err != nil {
		return 0, err
	}
	pid := command.Process.Pid
	if releaseErr := command.Process.Release(); releaseErr != nil && !errors.Is(releaseErr, os.ErrProcessDone) {
		return pid, nil
	}
	return pid, nil
}

// WaitUntilOpen polls the PT window titles until one names path.
// A rejected file keeps a bare "Cisco Packet Tracer" title and pops an
// "Invalid File" dialog, which is reported as a failure.
func WaitUntilOpen(pid int, path string, timeout time.Duration) (bool, string) {
	name := filepath.Base(path)
	deadline := time.Now().Add(timeout)
	last := ""
	for time.Now().Before(deadline) {
		for _, window := range FindWindows(pid) {
			if window.Title != "" {
				last = window.Title
			}
			if strings.Contains(window.Title, name) {
				return true, window.Title
			}
			if strings.Contains(window.Title, "Invalid File") {
				return false, window.Title
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false, last
}

// Maximize brings the main PT window of pid to the foreground and maximises it.
func Maximize(pid int) bool {
	best := uintptr(0)
	for _, window := range FindWindows(pid) {
		if strings.Contains(window.Title, "Cisco Packet Tracer") {
			best = window.Hwnd
		}
	}
	if best == 0 {
		return false
	}
	winapi.Maximize(best)
	return true
}
