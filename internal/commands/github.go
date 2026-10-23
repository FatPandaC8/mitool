package commands

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/FatPandaC8/mitool/internal/github"
)

// GithubCmd implements cli.Command for "mitool github".
type GithubCmd struct{}

func (c *GithubCmd) Name() string { return "github" }
func (c *GithubCmd) Help() string { return "Manage GitHub SSH accounts" }

func (c *GithubCmd) Run(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printGithubUsage()
		return nil
	}

	switch args[0] {

	case "add":
		if len(args) < 2 {
			return fmt.Errorf("usage: mitool github add <name>")
		}

		name := args[1]
		username := ask("github username: ")
		email := ask("email: ")

		key, err := github.GenerateKey(name, email)
		if err != nil {
			return fmt.Errorf("generate key: %w", err)
		}

		if err := github.AddSSHConfig(name, key); err != nil {
			return fmt.Errorf("update ssh config: %w", err)
		}

		store, err := github.LoadAccounts()
		if err != nil {
			return fmt.Errorf("load accounts: %w", err)
		}

		store.Accounts = append(store.Accounts, github.Account{
			Name:     name,
			Username: username,
			Email:    email,
			Host:     "github-" + name,
			KeyPath:  key,
		})

		if err := github.SaveAccounts(store); err != nil {
			return fmt.Errorf("save accounts: %w", err)
		}

		fmt.Println("account saved:", name)
		pubKey, _ := os.ReadFile(key + ".pub")
		if len(pubKey) > 0 {
			fmt.Println("\nAdd this public key to GitHub → Settings → SSH Keys:")
			fmt.Println()
			fmt.Print(string(pubKey))
		}

	case "remove":
		if len(args) < 2 {
			return fmt.Errorf("usage: mitool github remove <name>")
		}

		name := args[1]

		if err := github.RemoveAccount(name); err != nil {
			return fmt.Errorf("remove account: %w", err)
		}

		if err := github.RemoveSSHConfig(name); err != nil {
			return fmt.Errorf("remove ssh config: %w", err)
		}

		fmt.Println("removed account:", name)

	case "test":
		if len(args) < 2 {
			return fmt.Errorf("usage: mitool github test <name>")
		}

		if err := github.TestSSHAccount(args[1]); err != nil {
			return fmt.Errorf("SSH test failed: %w", err)
		}

		fmt.Println("SSH works for", args[1])

	case "list":
		store, err := github.LoadAccounts()
		if err != nil {
			return fmt.Errorf("load accounts: %w", err)
		}

		if len(store.Accounts) == 0 {
			fmt.Println("no accounts configured — run 'mitool github add <name>'")
			return nil
		}

		for _, acc := range store.Accounts {
			fmt.Println(acc.Name)
			fmt.Println("  username:", acc.Username)
			fmt.Println("  email:   ", acc.Email)
			fmt.Println("  host:    ", acc.Host)
			fmt.Println("  key:     ", acc.KeyPath)
			fmt.Println()
		}

	case "use":
		if len(args) < 2 {
			return fmt.Errorf("usage: mitool github use <name>")
		}

		return GithubUse(args[1])

	default:
		return fmt.Errorf("unknown github command %q — run 'mitool github --help'", args[0])
	}

	return nil
}

func printGithubUsage() {
	fmt.Println("Usage: mitool github <command>")
	fmt.Println()
	fmt.Println("Commands:")
	fmt.Println("  add <name>     Add a new GitHub SSH account")
	fmt.Println("  remove <name>  Remove an account")
	fmt.Println("  list           List all accounts")
	fmt.Println("  test <name>    Test SSH connection for an account")
	fmt.Println("  use <name>     Set git user.name/email and update remote for an account")
}

// GithubUse applies account settings to the current git repository.
func GithubUse(name string) error {
	acc, err := github.GetAccount(name)
	if err != nil {
		return err
	}

	if err := runGitConfig("user.name", acc.Username); err != nil {
		return fmt.Errorf("set git user.name: %w", err)
	}

	if err := runGitConfig("user.email", acc.Email); err != nil {
		return fmt.Errorf("set git user.email: %w", err)
	}

	if err := setRemote(acc.Host); err != nil {
		return fmt.Errorf("update remote: %w", err)
	}

	fmt.Println("using github account:", acc.Name)
	return nil
}

func runGitConfig(key, value string) error {
	return exec.Command("git", "config", "--local", key, value).Run()
}

func setRemote(host string) error {
	out, err := exec.Command("git", "remote", "get-url", "origin").Output()
	if err != nil {
		return err
	}

	oldURL := strings.TrimSpace(string(out))

	if !strings.Contains(oldURL, "github.com") {
		return nil
	}

	newURL := strings.Replace(oldURL, "github.com", host, 1)
	return exec.Command("git", "remote", "set-url", "origin", newURL).Run()
}

func ask(message string) string {
	fmt.Print(message)
	reader := bufio.NewReader(os.Stdin)
	value, _ := reader.ReadString('\n')
	return strings.TrimSpace(value)
}
