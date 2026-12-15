//go:build windows

package cli

import (
	"fmt"
	"io"
	"time"

	"dsh-ptforge/goengine/internal/guitool"
	"dsh-ptforge/goengine/internal/launch"
	"dsh-ptforge/goengine/internal/pyjson"
)

func cmdOpen(args []string, asJSON bool, stdout, stderr io.Writer) int {
	opts, err := parseOpenArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	pid, err := launch.OpenInPT(opts.pkt)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ok, title := launch.WaitUntilOpen(pid, opts.pkt, time.Duration(opts.timeout*float64(time.Second)))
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
