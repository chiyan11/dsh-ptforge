//go:build !windows

package cli

import (
	"fmt"
	"io"
)

func cmdOpen(args []string, asJSON bool, stdout, stderr io.Writer) int {
	fmt.Fprintln(stderr, "the open command needs Windows and Packet Tracer 8.1.x")
	return 1
}

func guitoolMain(args []string, stdout, stderr io.Writer) int {
	fmt.Fprintln(stderr, "the guitool commands need Windows")
	return 1
}
