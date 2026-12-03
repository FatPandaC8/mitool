// Package github manages GitHub SSH accounts.
//
// This is the pre-v1 implementation, ported onto the new runtime with its
// worst bugs fixed. It is replaced by the manifest-driven resource in M7.
package github

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/sys"
)

// Account is one GitHub identity.
type Account struct {
	Name     string `yaml:"name"`
	Username string `yaml:"username"`
	Email    string `yaml:"email"`
	Host     string `yaml:"host"`
	KeyPath  string `yaml:"key_path"`
}

type store struct {
	Accounts []Account `yaml:"accounts"`
}

// Manager reads and writes accounts, keys and ~/.ssh/config.
type Manager struct {
	Home         string
	AccountsFile string
	Sys          sys.Runner
}

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,38}$`)

// ValidateName rejects names that are unsafe in file paths and ssh config.
func ValidateName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("invalid account name %q: use letters, digits, '-' or '_'", name)
	}
	return nil
}

// List returns all accounts.
func (m *Manager) List() ([]Account, error) {
	data, err := os.ReadFile(m.AccountsFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s store
	if err := config.DecodeStrict(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", m.AccountsFile, err)
	}
	return s.Accounts, nil
}

func (m *Manager) save(accs []Account) error {
	data, err := config.Encode(store{Accounts: accs})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.AccountsFile), 0o755); err != nil {
		return err
	}
	return config.WriteFileAtomic(m.AccountsFile, data, 0o600)
}

// Get returns the named account.
func (m *Manager) Get(name string) (Account, error) {
	accs, err := m.List()
	if err != nil {
		return Account{}, err
	}
	for _, a := range accs {
		if a.Name == name {
			return a, nil
		}
	}
	return Account{}, fmt.Errorf("no account named %q (see `mitool github ls`)", name)
}

// Add creates the key, the ssh config block and the account record. On
// failure it removes what it already created, so no half-state is left.
func (m *Manager) Add(ctx context.Context, acc Account) (pubKey string, err error) {
	if err := ValidateName(acc.Name); err != nil {
		return "", err
	}
	if _, err := m.Get(acc.Name); err == nil {
		return "", fmt.Errorf("account %q already exists", acc.Name)
	}
	acc.Host = "github-" + acc.Name
	acc.KeyPath = filepath.Join(m.Home, ".ssh", "mitool_"+acc.Name)
	if _, err := os.Stat(acc.KeyPath); err == nil {
		return "", fmt.Errorf("key %s already exists; remove it or pick another name", acc.KeyPath)
	}

	var undo []func()
	defer func() {
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
		}
	}()

	if err = os.MkdirAll(filepath.Dir(acc.KeyPath), 0o700); err != nil {
		return "", err
	}
	if _, err = m.Sys.Run(ctx, sys.Cmd{Name: "ssh-keygen", Args: []string{"-q", "-t", "ed25519", "-C", acc.Email, "-f", acc.KeyPath, "-N", ""}}); err != nil {
		return "", fmt.Errorf("generate key: %w", err)
	}
	undo = append(undo, func() { _ = os.Remove(acc.KeyPath); _ = os.Remove(acc.KeyPath + ".pub") })

	if err = m.addSSHBlock(acc); err != nil {
		return "", fmt.Errorf("update ssh config: %w", err)
	}
	undo = append(undo, func() { _ = m.removeSSHBlock(acc.Name) })

	accs, err := m.List()
	if err != nil {
		return "", err
	}
	if err = m.save(append(accs, acc)); err != nil {
		return "", fmt.Errorf("save account: %w", err)
	}
	pub, _ := os.ReadFile(acc.KeyPath + ".pub")
	return string(pub), nil
}

// Remove deletes the account record and its ssh config block. Key files are
// left in place; the caller reports their paths.
func (m *Manager) Remove(name string) (Account, error) {
	acc, err := m.Get(name)
	if err != nil {
		return Account{}, err
	}
	accs, err := m.List()
	if err != nil {
		return Account{}, err
	}
	kept := accs[:0]
	for _, a := range accs {
		if a.Name != name {
			kept = append(kept, a)
		}
	}
	if err := m.removeSSHBlock(name); err != nil {
		return Account{}, err
	}
	return acc, m.save(kept)
}

// Test checks that GitHub accepts the account's key. GitHub never opens a
// shell, so `ssh -T` exits 1 even on success; success is recognised by the
// greeting text, not by the presence of any output.
func (m *Manager) Test(ctx context.Context, name string) (string, error) {
	acc, err := m.Get(name)
	if err != nil {
		return "", err
	}
	res, runErr := m.Sys.Run(ctx, sys.Cmd{Name: "ssh", Args: []string{
		"-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "git@" + acc.Host,
	}})
	out := strings.TrimSpace(string(res.Stdout) + string(res.Stderr))
	if strings.Contains(out, "successfully authenticated") {
		return out, nil
	}
	if runErr != nil && out == "" {
		return "", runErr
	}
	return "", fmt.Errorf("GitHub did not accept the key for %q: %s", name, out)
}

func (m *Manager) sshConfigPath() string { return filepath.Join(m.Home, ".ssh", "config") }

func beginMarker(name string) string { return "# BEGIN MITOOL " + name }
func endMarker(name string) string   { return "# END MITOOL " + name }

func (m *Manager) addSSHBlock(acc Account) error {
	path := m.sshConfigPath()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if hasLine(string(data), beginMarker(acc.Name)) {
		return nil
	}
	content := string(data)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += fmt.Sprintf("%s\nHost %s\n    HostName github.com\n    User git\n    IdentityFile %s\n    IdentitiesOnly yes\n%s\n",
		beginMarker(acc.Name), acc.Host, acc.KeyPath, endMarker(acc.Name))
	return config.WriteFileAtomic(path, []byte(content), 0o600)
}

func (m *Manager) removeSSHBlock(name string) error {
	path := m.sshConfigPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var out []string
	inside := false
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.TrimSpace(line) == beginMarker(name):
			inside = true
		case inside && strings.TrimSpace(line) == endMarker(name):
			inside = false
		case !inside:
			out = append(out, line)
		}
	}
	result := strings.Join(out, "\n")
	if result != "" {
		result += "\n"
	}
	return config.WriteFileAtomic(path, []byte(result), 0o600)
}

// hasLine matches whole lines, so "work" never matches "work2".
func hasLine(content, line string) bool {
	for _, l := range strings.Split(content, "\n") {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}
