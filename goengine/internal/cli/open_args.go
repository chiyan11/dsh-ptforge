package cli

import (
	"fmt"
	"strconv"
	"strings"
)

// openArgs is the parsed form of `ptforge open` arguments shared by every platform.
type openArgs struct {
	pkt     string
	timeout float64
}

// parseOpenArgs mirrors the Python argparse contract for `open`.
func parseOpenArgs(args []string) (openArgs, error) {
	opts := openArgs{timeout: 25.0}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--timeout":
			if i+1 < len(args) {
				value, err := strconv.ParseFloat(args[i+1], 64)
				if err != nil {
					return opts, fmt.Errorf("argument --timeout: invalid float value: %s", args[i+1])
				}
				opts.timeout = value
				i++
			}
		default:
			if strings.HasPrefix(args[i], "-") {
				return opts, fmt.Errorf("unrecognized arguments: %s", args[i])
			}
			if opts.pkt == "" {
				opts.pkt = args[i]
			}
		}
	}
	if opts.pkt == "" {
		return opts, fmt.Errorf("the following arguments are required: pkt")
	}
	return opts, nil
}
