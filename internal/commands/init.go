package commands

import (
	"fmt"
	"os"

	"github.com/FatPandaC8/mitool/internal/config"
)

// InitCmd implements cli.Command for "mitool init".
type InitCmd struct{}

func (c *InitCmd) Name() string { return "init" }
func (c *InitCmd) Help() string {
	return "Bootstrap the mitool config directory and default config file"
}

func (c *InitCmd) Run(args []string) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("Usage: mitool init")
		fmt.Println()
		fmt.Println(c.Help())
		fmt.Println()
		fmt.Println("Safe to run multiple times — skips steps that are already done.")
		return nil
	}

	fmt.Println("[init] mitool")

	if err := os.MkdirAll(config.ConfigDir(), 0755); err != nil {
		return fmt.Errorf("[init] create config dir: %w", err)
	}

	if _, err := os.Stat(config.ConfigFile()); os.IsNotExist(err) {
		if err := config.CreateDefault(); err != nil {
			return fmt.Errorf("[init] create default config: %w", err)
		}
		fmt.Println("[init] created config")
	} else {
		fmt.Println("[init] config already exists")
	}

	fmt.Println("[init] ready at:", config.ConfigDir())
	return nil
}
