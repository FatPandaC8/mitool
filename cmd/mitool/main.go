package main

import (
	"os"

	"github.com/FatPandaC8/mitool/internal/cli"
	"github.com/FatPandaC8/mitool/internal/commands"
)

func main() {
	r := cli.New()
	r.Register(&commands.InitCmd{})
	r.Register(&commands.GithubCmd{})
	r.Register(&commands.ProcessCmd{})
	r.Register(&commands.DoctorCmd{})
	r.Run(os.Args[1:])
}
