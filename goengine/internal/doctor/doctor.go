// Package doctor ports ptforge/doctor.py: environment and .pkt compatibility
// checks.  The Go build replaces Pillow with native Win32 capture, so the
// pillow flag reports the capability (always true) rather than a module.
package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/topo"
)

// SupportedPrefix is the only Packet Tracer container version accepted.
const SupportedPrefix = "8.1."

// DefaultPTExe is where Packet Tracer 8.1.1 installs by default.
const DefaultPTExe = "D:\\Cisco Packet Tracer 8.1.1\\bin\\PacketTracer.exe"

// Error mirrors DoctorError.
type Error struct{ Message string }

// Error implements error.
func (e *Error) Error() string { return e.Message }

// PacketTracerPath resolves the executable, honouring PT_EXE.
func PacketTracerPath() string {
	override := strings.TrimSpace(os.Getenv("PT_EXE"))
	if override != "" {
		return filepath.FromSlash(override)
	}
	return DefaultPTExe
}

// Environment reports whether the host can run Packet Tracer topologies.
func Environment() pyjson.Value {
	issues := []pyjson.Value{}
	candidate := PacketTracerPath()
	var exe *string
	if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
		value := candidate
		exe = &value
	} else {
		issues = append(issues, pyjson.Str(fmt.Sprintf(
			"Packet Tracer executable not found at %s; install Packet Tracer 8.1.1 or set PT_EXE before opening files",
			candidate)))
	}
	payload := pyjson.NewObject()
	payload.Set("ok", pyjson.Bool(len(issues) == 0))
	payload.Set("packet_tracer", pyjson.StrPtr(exe))
	payload.Set("pillow", pyjson.Bool(true))
	payload.Set("supported_prefix", pyjson.Str(SupportedPrefix))
	payload.Set("issues", pyjson.Arr(issues))
	return pyjson.Obj(payload)
}

// VerifyFile decodes a .pkt and reports whether Packet Tracer 8.1 can load it.
func VerifyFile(path string) (pyjson.Value, error) {
	target := filepath.FromSlash(path)
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return pyjson.Null(), &Error{Message: fmt.Sprintf("%s does not exist", target)}
	}
	root, err := topo.Load(target)
	if err != nil {
		return pyjson.Null(), &Error{Message: fmt.Sprintf("%s is not a readable .pkt: %v", filepath.Base(target), err)}
	}
	issues := []pyjson.Value{}
	version := root.FindText("VERSION")
	if !strings.HasPrefix(version, SupportedPrefix) {
		shown := version
		if shown == "" {
			shown = "?"
		}
		issues = append(issues, pyjson.Str(fmt.Sprintf(
			"file version %s is not %sx; Packet Tracer 8.1.1 expects a 8.1 container",
			shown, SupportedPrefix)))
	}
	devices := len(root.FindAll("NETWORK/DEVICES/DEVICE"))
	links := len(root.FindAll("NETWORK/LINKS/LINK"))
	if devices == 0 {
		issues = append(issues, pyjson.Str("topology has no devices"))
	}
	payload := pyjson.NewObject()
	payload.Set("ok", pyjson.Bool(len(issues) == 0))
	payload.Set("path", pyjson.Str(target))
	payload.Set("version", pyjson.Str(version))
	payload.Set("devices", pyjson.Int(int64(devices)))
	payload.Set("links", pyjson.Int(int64(links)))
	payload.Set("bytes", pyjson.Int(info.Size()))
	payload.Set("issues", pyjson.Arr(issues))
	return pyjson.Obj(payload), nil
}
