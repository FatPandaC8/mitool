// Command mitool keeps a personal Debian-based machine reproducible.
package main

import (
	"os"

	"github.com/FatPandaC8/mitool/internal/cli"
)

func main() {
	os.Exit(cli.Main())
}
