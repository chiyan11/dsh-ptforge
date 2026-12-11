//go:build windows

package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"dsh-ptforge/goengine/internal/guitool"
	"dsh-ptforge/goengine/internal/launch"
	"dsh-ptforge/goengine/internal/pyjson"
)

func cmdOpen(args []string, asJSON bool, stdout, stderr io.Writer) int {
	pkt := ""
	timeout := 25.0
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--timeout":
			if i+1 < len(args) {
				value, err := strconv.ParseFloat(args[i+1], 64)
				if err != nil {
					fmt.Fprintf(stderr, "argument --timeout: invalid float value: %s\n", args[i+1])
					return 2
				}
				timeout = value
				i++
			}
		default:
			if strings.HasPrefix(args[i], "-") {
				fmt.Fprintf(stderr, "unrecognized arguments: %s\n", args[i])
				return 2
			}
			if pkt == "" {
				pkt = args[i]
			}
		}
	}
	if pkt == "" {
		fmt.Fprintln(stderr, "the following arguments are required: pkt")
		return 2
	}
	pid, err := launch.OpenInPT(pkt)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ok, title := launch.WaitUntilOpen(pid, pkt, time.Duration(timeout*float64(time.Second)))
	if ok {
		launch.Maximize(pid)
	}
	if asJSON {
		payload := pyjson.NewObject()
		payload.Set("pid", pyjson.Int(int64(pid)))
		payload.Set("ok", pyjson.Bool(ok))
		payload.Set("title", pyjson.Str(title))
		fmt.Fprintln(stdout, pyjson.Obj(payload).DumpCompact())
	} else {
		fmt.Fprintf(stdout, "pid=%d ok=%t title=%s\n", pid, ok, title)
	}
	if ok {
		return 0
	}
	return 1
}

func guitoolMain(args []string, stdout, stderr io.Writer) int {
	return guitool.Main(args, stdout, stderr)
}
