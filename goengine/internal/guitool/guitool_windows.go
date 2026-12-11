//go:build windows

// Package guitool ports ptforge.guitool: the small input driver the runtime
// tools call, printing one compact JSON object per action.
package guitool

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"dsh-ptforge/goengine/internal/guirun"
	"dsh-ptforge/goengine/internal/pyjson"
	"dsh-ptforge/goengine/internal/winapi"
)

type parsed struct {
	action     string
	positional []string
	flags      map[string][]string
}

var booleanFlags = map[string]bool{"--double": true, "--enter": true, "--no-read": true}

func parseArgs(argv []string) (*parsed, error) {
	if len(argv) == 0 {
		return nil, fmt.Errorf("guitool needs an action")
	}
	result := &parsed{action: argv[0], flags: map[string][]string{}}
	for i := 1; i < len(argv); i++ {
		arg := argv[i]
		if strings.HasPrefix(arg, "--") {
			name := arg
			value := ""
			equals := strings.IndexByte(arg, '=')
			if equals >= 0 {
				name, value = arg[:equals], arg[equals+1:]
			}
			if booleanFlags[name] {
				result.flags[name] = append(result.flags[name], "true")
				continue
			}
			if value == "" && equals < 0 {
				if i+1 >= len(argv) {
					return nil, fmt.Errorf("argument %s: expected one argument", name)
				}
				i++
				value = argv[i]
			}
			result.flags[name] = append(result.flags[name], value)
			continue
		}
		result.positional = append(result.positional, arg)
	}
	return result, nil
}

func (p *parsed) flag(name, fallback string) string {
	values, ok := p.flags[name]
	if !ok || len(values) == 0 {
		return fallback
	}
	return values[len(values)-1]
}

func (p *parsed) all(name string) []string { return p.flags[name] }

func (p *parsed) has(name string) bool { _, ok := p.flags[name]; return ok }

func (p *parsed) float(name string, fallback float64) (float64, error) {
	raw, ok := p.flags[name]
	if !ok || len(raw) == 0 {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(raw[len(raw)-1], 64)
	if err != nil {
		return 0, fmt.Errorf("argument %s: invalid float value: %s", name, raw[len(raw)-1])
	}
	return value, nil
}

func (p *parsed) integer(name string, fallback int) (int, error) {
	raw, ok := p.flags[name]
	if !ok || len(raw) == 0 {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw[len(raw)-1])
	if err != nil {
		return 0, fmt.Errorf("argument %s: invalid int value: %s", name, raw[len(raw)-1])
	}
	return value, nil
}

func needsPositional(p *parsed, count int) error {
	if len(p.positional) < count {
		return fmt.Errorf("%s needs %d argument(s), got %d", p.action, count, len(p.positional))
	}
	return nil
}

func activateByTitle(needle string) (uintptr, string, bool) {
	matches := winapi.ListWindows(needle)
	if len(matches) == 0 {
		return 0, "", false
	}
	window := matches[0]
	winapi.Activate(window.Hwnd, true)
	time.Sleep(400 * time.Millisecond)
	return window.Hwnd, window.Title, true
}

func windowValue(hwnd uintptr, title string) pyjson.Value {
	return pyjson.Arr([]pyjson.Value{pyjson.Int(int64(hwnd)), pyjson.Str(title)})
}

func pasteText(text string) bool {
	if !winapi.SetClipboard(text) {
		return false
	}
	time.Sleep(100 * time.Millisecond)
	if err := winapi.Hotkey("ctrl", "v"); err != nil {
		return false
	}
	time.Sleep(200 * time.Millisecond)
	return true
}

func merge(target *pyjson.Object, payload pyjson.Value) {
	object := payload.ObjectValue()
	if object == nil {
		return
	}
	for _, key := range object.Keys {
		target.Set(key, object.Vals[key])
	}
}

// Main runs one guitool action and prints its JSON result.
func Main(argv []string, stdout, stderr io.Writer) int {
	p, err := parseArgs(argv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	result := pyjson.NewObject()
	result.Set("action", pyjson.Str(p.action))

	switch p.action {
	case "focus":
		if err := needsPositional(p, 1); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		hwnd, title, found := activateByTitle(p.positional[0])
		result.Set("found", pyjson.Bool(found))
		if found {
			result.Set("window", windowValue(hwnd, title))
		} else {
			result.Set("window", pyjson.Null())
		}
	case "click", "type", "key", "paste":
		title := p.flag("--title", "")
		if title != "" {
			hwnd, matched, found := activateByTitle(title)
			if !found {
				fmt.Fprintln(stdout, pyjson.Obj(func() *pyjson.Object {
					o := pyjson.NewObject()
					o.Set("error", pyjson.Str("no window matching '"+title+"'"))
					return o
				}()).DumpCompact())
				return 1
			}
			result.Set("window", windowValue(hwnd, matched))
		}
		switch p.action {
		case "click":
			if err := needsPositional(p, 2); err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
			x, err := strconv.Atoi(p.positional[0])
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
			y, err := strconv.Atoi(p.positional[1])
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
			if p.has("--double") {
				winapi.DoubleClick(x, y)
			} else {
				winapi.Click(x, y, "left")
			}
			result.Set("point", pyjson.Arr([]pyjson.Value{pyjson.Int(int64(x)), pyjson.Int(int64(y))}))
		case "type":
			if err := needsPositional(p, 1); err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
			text := p.positional[0]
			winapi.TypeText(text)
			result.Set("chars", pyjson.Int(int64(utf8.RuneCountInString(text))))
		case "paste":
			if err := needsPositional(p, 1); err != nil {
				fmt.Fprintln(stderr, err)
				return 2
			}
			result.Set("pasted", pyjson.Bool(pasteText(p.positional[0])))
			if p.has("--enter") {
				if err := winapi.Press("enter"); err != nil {
					fmt.Fprintln(stderr, err)
					return 1
				}
			}
		case "key":
			if len(p.positional) == 0 {
				fmt.Fprintln(stderr, "key needs at least one key")
				return 2
			}
			for _, item := range p.positional {
				if strings.Contains(item, "+") {
					if err := winapi.Hotkey(strings.Split(item, "+")...); err != nil {
						fmt.Fprintln(stderr, err)
						return 1
					}
				} else if err := winapi.Press(item); err != nil {
					fmt.Fprintln(stderr, err)
					return 1
				}
			}
			keys := make([]pyjson.Value, 0, len(p.positional))
			for _, item := range p.positional {
				keys = append(keys, pyjson.Str(item))
			}
			result.Set("keys", pyjson.Arr(keys))
		}
	case "copy":
		title := p.flag("--title", "")
		if title != "" {
			hwnd, matched, found := activateByTitle(title)
			if !found {
				o := pyjson.NewObject()
				o.Set("error", pyjson.Str("no window matching '"+title+"'"))
				fmt.Fprintln(stdout, pyjson.Obj(o).DumpCompact())
				return 1
			}
			result.Set("window", windowValue(hwnd, matched))
		}
		winapi.SetClipboard("")
		if err := winapi.Hotkey("ctrl", "a"); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		time.Sleep(150 * time.Millisecond)
		if err := winapi.Hotkey("ctrl", "c"); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		time.Sleep(300 * time.Millisecond)
		text := winapi.GetClipboard()
		result.Set("text", pyjson.Str(text))
		result.Set("chars", pyjson.Int(int64(utf8.RuneCountInString(text))))
	case "clipboard":
		if p.has("--set") {
			result.Set("ok", pyjson.Bool(winapi.SetClipboard(p.flag("--set", ""))))
		} else {
			result.Set("text", pyjson.Str(winapi.GetClipboard()))
		}
	case "exec":
		if err := needsPositional(p, 2); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		wait, err := p.float("--wait", 1.2)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		var out *string
		if value := p.flag("--out", ""); value != "" {
			out = &value
		}
		payload, err := guirun.ExecCommands(p.positional[0], p.positional[1:], out, wait, 0.5, 0.62, !p.has("--no-read"))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		merge(result, payload)
	case "assert":
		if err := needsPositional(p, 1); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		wait, err := p.float("--wait", 2.0)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		checksValue, err := pyjson.Decode([]byte(p.flag("--checks", "")))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		payload, err := guirun.CheckOutput(p.positional[0], checksValue.Items(), wait)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		merge(result, payload)
	case "ping":
		if err := needsPositional(p, 2); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		count, err := p.integer("--count", 4)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		wait, err := p.float("--wait", 8.0)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		payload, err := guirun.Ping(p.positional[0], p.positional[1], count, wait)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		merge(result, payload)
	case "http":
		if err := needsPositional(p, 2); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		wait, err := p.float("--wait", 3.0)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		var out *string
		if value := p.flag("--out", ""); value != "" {
			out = &value
		}
		payload, err := guirun.HTTPGet(p.positional[0], p.positional[1], wait, out)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		merge(result, payload)
	case "ftp":
		if err := needsPositional(p, 2); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		wait, err := p.float("--wait", 3.0)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		var out *string
		if value := p.flag("--out", ""); value != "" {
			out = &value
		}
		commands := p.all("--cmd")
		payload, err := guirun.FTPSession(
			p.positional[0], p.positional[1],
			p.flag("--user", "cisco"), p.flag("--password", "cisco"),
			commands, wait, out)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		merge(result, payload)
	case "shot":
		if err := needsPositional(p, 1); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		var region *[4]int
		if raw := p.flag("--region", ""); raw != "" {
			parts := strings.Split(raw, ",")
			if len(parts) != 4 {
				fmt.Fprintln(stderr, "region needs 4 comma separated integers")
				return 1
			}
			values := [4]int{}
			for i, part := range parts {
				value, err := strconv.Atoi(strings.TrimSpace(part))
				if err != nil {
					fmt.Fprintln(stderr, err)
					return 1
				}
				values[i] = value
			}
			region = &values
		}
		path, err := winapi.Screenshot(p.positional[0], region)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		result.Set("path", pyjson.Str(path))
		if info, err := os.Stat(path); err == nil {
			result.Set("bytes", pyjson.Int(info.Size()))
		} else {
			result.Set("bytes", pyjson.Int(0))
		}
	default:
		fmt.Fprintf(stderr, "unknown guitool action %q\n", p.action)
		return 2
	}

	fmt.Fprintln(stdout, pyjson.Obj(result).DumpCompact())
	return 0
}
