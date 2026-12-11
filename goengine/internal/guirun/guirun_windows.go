//go:build windows

// Package guirun drives a Packet Tracer device console with synthetic input.
//
// Packet Tracer keeps every device's CLI in a Qt widget that ignores synthetic
// key events but honours clipboard paste, so the runtime path is: bring the
// device window forward, click into its console, paste each command, press
// Enter, and grab a screenshot as evidence.
package guirun

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/winapi"
)

// Error mirrors ptforge.runtime.ConsoleError.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func consoleErrorf(format string, args ...any) error {
	return &Error{Message: fmt.Sprintf(format, args...)}
}

// FindDeviceWindow locates the top-level window PT opened for device.
func FindDeviceWindow(device string, timeout time.Duration) (uintptr, string, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, window := range winapi.ListWindows(device) {
			if strings.EqualFold(strings.TrimSpace(window.Title), strings.TrimSpace(device)) {
				return window.Hwnd, window.Title, nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return 0, "", consoleErrorf(
		"no Packet Tracer window titled %s; open the device first (double-click it on the canvas) or pass --open",
		pyjson.ReprString(device))
}

func sleepSeconds(seconds float64) { time.Sleep(time.Duration(seconds * float64(time.Second))) }

func consoleClick(hwnd uintptr, fx, fy float64) (int, int, error) {
	left, top, right, bottom, err := winapi.WindowRect(hwnd)
	if err != nil {
		return 0, 0, err
	}
	x := int(float64(left) + float64(right-left)*fx)
	y := int(float64(top) + float64(bottom-top)*fy)
	winapi.Click(x, y, "left")
	return x, y, nil
}

func contextPaste(x, y int) {
	winapi.Move(x, y)
	winapi.Click(x, y, "right")
	sleepSeconds(0.5)
	winapi.Click(x+45, y+34, "left")
	sleepSeconds(0.5)
}

func drag(x0, y0, x1, y1 int, steps int, duration float64) {
	winapi.Move(x0, y0)
	sleepSeconds(0.06)
	winapi.MouseDown()
	for index := 1; index <= steps; index++ {
		x := int(float64(x0) + float64(x1-x0)*float64(index)/float64(steps))
		y := int(float64(y0) + float64(y1-y0)*float64(index)/float64(steps))
		winapi.Move(x, y)
		sleepSeconds(duration / float64(steps))
	}
	winapi.MouseUp()
	sleepSeconds(0.1)
}

// ConsoleCopy selects the console transcript and copies it through the
// context menu.
func ConsoleCopy(hwnd uintptr) string {
	left, top, right, bottom, err := winapi.WindowRect(hwnd)
	if err != nil {
		return ""
	}
	width, height := right-left, bottom-top
	cx := int((left + right) / 2)
	cy := int(float64(top) + float64(height)*0.6)
	drag(int(float64(left)+float64(width)*0.06), int(float64(top)+float64(height)*0.24),
		int(float64(left)+float64(width)*0.94), int(float64(top)+float64(height)*0.95), 14, 0.4)
	sleepSeconds(0.25)
	winapi.Click(cx, cy, "right")
	sleepSeconds(0.45)
	winapi.Click(cx+40, cy+20, "left")
	sleepSeconds(0.45)
	return winapi.GetClipboard()
}

// ExecCommands pastes commands into the device console and screenshots the
// result.
func ExecCommands(device string, commands []string, out *string, wait, fx, fy float64, read bool) (pyjson.Value, error) {
	if len(commands) == 0 {
		return pyjson.Null(), consoleErrorf("no commands to run")
	}
	hwnd, title, err := FindDeviceWindow(device, 5*time.Second)
	if err != nil {
		return pyjson.Null(), err
	}
	winapi.Activate(hwnd, false)
	sleepSeconds(0.5)
	x, y, err := consoleClick(hwnd, fx, fy)
	if err != nil {
		return pyjson.Null(), err
	}
	sleepSeconds(0.3)

	results := make([]pyjson.Value, 0, len(commands))
	for _, command := range commands {
		if !winapi.SetClipboard(command) {
			return pyjson.Null(), consoleErrorf("could not put the command on the clipboard")
		}
		contextPaste(x, y)
		if err := winapi.Press("enter"); err != nil {
			return pyjson.Null(), err
		}
		sleepSeconds(wait)
		item := pyjson.NewObject()
		item.Set("command", pyjson.Str(command))
		item.Set("pasted", pyjson.Bool(true))
		results = append(results, pyjson.Obj(item))
	}

	left, top, right, bottom, err := winapi.WindowRect(hwnd)
	if err != nil {
		return pyjson.Null(), err
	}
	target := ""
	if out != nil {
		target = *out
	} else {
		target = filepath.Join("fixtures", "console_"+device+".png")
	}
	region := [4]int{left, top, right - left, bottom - top}
	if _, err := winapi.Screenshot(target, &region); err != nil {
		return pyjson.Null(), err
	}
	transcript := ""
	if read {
		transcript = ConsoleCopy(hwnd)
	}

	payload := pyjson.NewObject()
	payload.Set("device", pyjson.Str(device))
	payload.Set("window", pyjson.Str(title))
	payload.Set("click", pyjson.Arr([]pyjson.Value{pyjson.Int(int64(x)), pyjson.Int(int64(y))}))
	payload.Set("commands", pyjson.Arr(results))
	payload.Set("output", pyjson.Str(transcript))
	payload.Set("screenshot", pyjson.Str(target))
	payload.Set("bytes", pyjson.Int(fileSize(target)))
	return pyjson.Obj(payload), nil
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil || info == nil {
		return 0
	}
	if info.IsDir() {
		return 0
	}
	return info.Size()
}

// CheckOutput runs commands and asserts on their transcript.
func CheckOutput(device string, checks []pyjson.Value, wait float64) (pyjson.Value, error) {
	if len(checks) == 0 {
		return pyjson.Null(), consoleErrorf("no checks to run")
	}
	commands := []string{}
	for _, check := range checks {
		commandValue, ok := check.Field("command")
		command := commandValue.StringValue()
		if !ok || commandValue.K != pyjson.KStr || strings.TrimSpace(command) == "" {
			return pyjson.Null(), consoleErrorf("every check needs a non-empty `command`")
		}
		seen := false
		for _, existing := range commands {
			if existing == command {
				seen = true
				break
			}
		}
		if !seen {
			commands = append(commands, command)
		}
	}
	run, err := ExecCommands(device, commands, nil, wait, 0.5, 0.62, true)
	if err != nil {
		return pyjson.Null(), err
	}
	transcriptValue, _ := run.Field("output")
	transcript := transcriptValue.StringValue()

	results := make([]pyjson.Value, 0, len(checks))
	for _, check := range checks {
		command, _ := check.Field("command")
		problems := []pyjson.Value{}
		if containsValue, ok := check.Field("contains"); ok {
			text := pyText(containsValue)
			if !strings.Contains(transcript, text) {
				problems = append(problems, pyjson.Str("missing "+pyjson.ReprString(text)))
			}
		}
		if notContains, ok := check.Field("not_contains"); ok {
			text := pyText(notContains)
			if strings.Contains(transcript, text) {
				problems = append(problems, pyjson.Str("unexpected "+pyjson.ReprString(text)))
			}
		}
		if regexValue, ok := check.Field("regex"); ok {
			pattern := pyText(regexValue)
			compiled, err := regexp.Compile("(?m)" + pattern)
			if err != nil {
				problems = append(problems, pyjson.Str("bad regex: "+err.Error()))
			} else if !compiled.MatchString(transcript) {
				problems = append(problems, pyjson.Str("regex "+pyjson.ReprString(pattern)+" did not match"))
			}
		}
		expect := pyjson.NewObject()
		if object := check.ObjectValue(); object != nil {
			for _, key := range object.Keys {
				if key == "command" {
					continue
				}
				expect.Set(key, object.Vals[key])
			}
		}
		item := pyjson.NewObject()
		item.Set("command", command)
		item.Set("expect", pyjson.Obj(expect))
		item.Set("ok", pyjson.Bool(len(problems) == 0))
		item.Set("problems", pyjson.Arr(problems))
		results = append(results, pyjson.Obj(item))
	}

	allOK := true
	for _, item := range results {
		okValue, _ := item.Field("ok")
		if !okValue.Truthy() {
			allOK = false
		}
	}
	payload := pyjson.NewObject()
	payload.Set("device", pyjson.Str(device))
	payload.Set("ok", pyjson.Bool(allOK))
	payload.Set("results", pyjson.Arr(results))
	payload.Set("output", pyjson.Str(transcript))
	screenshot, _ := run.Field("screenshot")
	payload.Set("screenshot", screenshot)
	return pyjson.Obj(payload), nil
}

func pyText(value pyjson.Value) string {
	if value.K == pyjson.KStr {
		return value.S
	}
	return value.Repr()
}

var pingSummary = regexp.MustCompile("(?i)Packets:\\s*Sent\\s*=\\s*(\\d+),\\s*Received\\s*=\\s*(\\d+),\\s*Lost\\s*=\\s*(\\d+)\\s*\\((\\d+)%\\s*loss\\)")

// Ping pings target from device and parses the summary PT prints.
func Ping(device, target string, count int, wait float64) (pyjson.Value, error) {
	command := "ping " + target
	if count != 4 {
		command = fmt.Sprintf("ping %s -n %d", target, count)
	}
	run, err := ExecCommands(device, []string{command}, nil, wait, 0.5, 0.62, true)
	if err != nil {
		return pyjson.Null(), err
	}
	outputValue, _ := run.Field("output")
	transcript := outputValue.StringValue()
	match := pingSummary.FindStringSubmatch(transcript)
	if match == nil {
		return pyjson.Null(), consoleErrorf("no ping summary in the console output for %s", pyjson.ReprString(target))
	}
	numbers := make([]int, 4)
	for i := 0; i < 4; i++ {
		fmt.Sscanf(match[i+1], "%d", &numbers[i])
	}
	payload := pyjson.NewObject()
	payload.Set("device", pyjson.Str(device))
	payload.Set("target", pyjson.Str(target))
	payload.Set("sent", pyjson.Int(int64(numbers[0])))
	payload.Set("received", pyjson.Int(int64(numbers[1])))
	payload.Set("lost", pyjson.Int(int64(numbers[2])))
	payload.Set("loss_percent", pyjson.Int(int64(numbers[3])))
	payload.Set("ok", pyjson.Bool(numbers[1] > 0))
	payload.Set("output", pyjson.Str(transcript))
	screenshot, _ := run.Field("screenshot")
	payload.Set("screenshot", screenshot)
	return pyjson.Obj(payload), nil
}

var httpFailures = []string{
	"Request Timeout", "Host Unreachable", "Host unreachable", "Not Supported",
	"Timed Out", "Destination", "Error 404", "Failed to",
}

// HTTPGet loads url in the device's Web Browser app and returns the page text.
func HTTPGet(device, url string, wait float64, out *string) (pyjson.Value, error) {
	hwnd, title, err := FindDeviceWindow(device, 5*time.Second)
	if err != nil {
		return pyjson.Null(), err
	}
	winapi.Activate(hwnd, false)
	sleepSeconds(0.5)
	left, top, right, bottom, err := winapi.WindowRect(hwnd)
	if err != nil {
		return pyjson.Null(), err
	}
	width, height := right-left, bottom-top

	urlX := int(float64(left) + float64(width)*0.45)
	urlY := int(float64(top) + float64(height)*0.161)
	goX := int(float64(left) + float64(width)*0.80)
	goY := urlY
	winapi.Click(urlX, urlY, "left")
	sleepSeconds(0.25)
	if err := winapi.Hotkey("ctrl", "a"); err != nil {
		return pyjson.Null(), err
	}
	sleepSeconds(0.1)
	winapi.SetClipboard(url)
	if err := winapi.Hotkey("ctrl", "v"); err != nil {
		return pyjson.Null(), err
	}
	sleepSeconds(0.25)
	winapi.Click(goX, goY, "left")
	sleepSeconds(wait)

	winapi.Click(int(float64(left)+float64(width)*0.5), int(float64(top)+float64(height)*0.5), "left")
	sleepSeconds(0.2)
	winapi.SetClipboard("")
	drag(int(float64(left)+float64(width)*0.056), int(float64(top)+float64(height)*0.21),
		int(float64(left)+float64(width)*0.944), int(float64(top)+float64(height)*0.60), 14, 0.4)
	sleepSeconds(0.25)
	if err := winapi.Hotkey("ctrl", "c"); err != nil {
		return pyjson.Null(), err
	}
	sleepSeconds(0.35)
	body := winapi.GetClipboard()

	target := ""
	if out != nil {
		target = *out
	} else {
		target = filepath.Join("fixtures", "http_"+device+".png")
	}
	region := [4]int{left, top, width, height}
	if _, err := winapi.Screenshot(target, &region); err != nil {
		return pyjson.Null(), err
	}
	failed := false
	for _, marker := range httpFailures {
		if strings.Contains(body, marker) {
			failed = true
			break
		}
	}
	payload := pyjson.NewObject()
	payload.Set("device", pyjson.Str(device))
	payload.Set("window", pyjson.Str(title))
	payload.Set("url", pyjson.Str(url))
	payload.Set("body", pyjson.Str(body))
	payload.Set("ok", pyjson.Bool(strings.TrimSpace(body) != "" && !failed))
	payload.Set("screenshot", pyjson.Str(target))
	return pyjson.Obj(payload), nil
}

func sendLine(pointX, pointY int, text string) error {
	if !winapi.SetClipboard(text) {
		return consoleErrorf("could not put the command on the clipboard")
	}
	contextPaste(pointX, pointY)
	if err := winapi.Press("enter"); err != nil {
		return err
	}
	sleepSeconds(0.35)
	return nil
}

func transcriptTail(transcript string, limit int) string {
	runes := []rune(transcript)
	if len(runes) <= limit {
		return transcript
	}
	return string(runes[len(runes)-limit:])
}

// FTPSession runs an FTP session from a PC console and returns the transcript.
func FTPSession(device, server, username, password string, commands []string, wait float64, out *string) (pyjson.Value, error) {
	if commands == nil {
		commands = []string{"dir"}
	}
	hwnd, title, err := FindDeviceWindow(device, 5*time.Second)
	if err != nil {
		return pyjson.Null(), err
	}
	winapi.Activate(hwnd, false)
	sleepSeconds(0.5)
	left, top, right, bottom, err := winapi.WindowRect(hwnd)
	if err != nil {
		return pyjson.Null(), err
	}
	x := int(float64(left) + float64(right-left)*0.5)
	y := int(float64(top) + float64(bottom-top)*0.62)
	winapi.Click(x, y, "left")
	sleepSeconds(0.3)

	transcript := ""
	best := ""
	steps := []pyjson.Value{}

	step := func(label, text, token string, timeout float64) error {
		if err := sendLine(x, y, text); err != nil {
			return err
		}
		deadline := time.Now().Add(time.Duration(timeout * float64(time.Second)))
		seen := false
		for time.Now().Before(deadline) {
			sleepSeconds(0.6)
			transcript = ConsoleCopy(hwnd)
			if strings.Contains(transcriptTail(transcript, 800), token) {
				seen = true
				break
			}
		}
		if len(transcript) > len(best) {
			best = transcript
		}
		item := pyjson.NewObject()
		item.Set("step", pyjson.Str(label))
		item.Set("sent", pyjson.Str(text))
		item.Set("prompt", pyjson.Str(token))
		item.Set("ok", pyjson.Bool(seen))
		steps = append(steps, pyjson.Obj(item))
		return nil
	}

	if err := step("connect", "ftp "+server, "Username:", wait+4); err != nil {
		return pyjson.Null(), err
	}
	if err := step("username", username, "Password:", wait); err != nil {
		return pyjson.Null(), err
	}
	if err := step("password", password, "ftp>", wait); err != nil {
		return pyjson.Null(), err
	}
	for index, command := range commands {
		if err := step(fmt.Sprintf("command%d", index+1), command, "ftp>", wait); err != nil {
			return pyjson.Null(), err
		}
	}
	if err := step("quit", "quit", "C:\\>", wait); err != nil {
		return pyjson.Null(), err
	}

	transcript = ConsoleCopy(hwnd)
	if len(transcript) < len(best) {
		transcript = best
	}
	target := ""
	if out != nil {
		target = *out
	} else {
		target = filepath.Join("fixtures", "ftp_"+device+".png")
	}
	region := [4]int{left, top, right - left, bottom - top}
	if _, err := winapi.Screenshot(target, &region); err != nil {
		return pyjson.Null(), err
	}

	allOK := true
	for _, item := range steps {
		okValue, _ := item.Field("ok")
		if !okValue.Truthy() {
			allOK = false
		}
	}
	payload := pyjson.NewObject()
	payload.Set("device", pyjson.Str(device))
	payload.Set("window", pyjson.Str(title))
	payload.Set("server", pyjson.Str(server))
	payload.Set("steps", pyjson.Arr(steps))
	payload.Set("output", pyjson.Str(transcript))
	payload.Set("screenshot", pyjson.Str(target))
	payload.Set("ok", pyjson.Bool(allOK))
	return pyjson.Obj(payload), nil
}
