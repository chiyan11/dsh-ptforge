//go:build !windows

package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	openNeedsWindows    = "the open command needs Windows and Packet Tracer 8.1.x"
	guitoolNeedsWindows = "the guitool commands need Windows"
)

func cmdOpen(args []string, asJSON bool, stdout, stderr io.Writer) int {
	opts, err := parseOpenArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	absolute, err := filepath.Abs(opts.pkt)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if _, err := os.Stat(absolute); err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintln(stderr, absolute)
		} else {
			fmt.Fprintln(stderr, err)
		}
		return 1
	}
	fmt.Fprintln(stderr, openNeedsWindows)
	return 1
}

func guitoolMain(args []string, stdout, stderr io.Writer) int {
	fmt.Fprintln(stderr, guitoolNeedsWindows)
	return 1
}
