// Command ptforge is the Go engine for dsh-ptforge.  It speaks the same CLI
// contract as "python -m ptforge" so the plugin can switch spawn targets tool
// by tool without changing its arguments.
package main

import (
	"os"

	"dsh-ptforge/goengine/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
