package state

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// GitHubAccount is one GitHub identity: an SSH key, the ssh config that
// selects it, and the git author that goes with it.
type GitHubAccount struct {
	Name  string `yaml:"name"`
	User  string `yaml:"user"` // GitHub login
	Email string `yaml:"email"`
	// Author is the commit author name; default: User.
	Author string `yaml:"author,omitempty"`
	// Key is the private key path; default ~/.ssh/id_ed25519_mitool_<name>.
	// It never goes into the state repo: apply generates it when missing.
	Key string `yaml:"key,omitempty"`
	// Default makes this the account for github.com and the global git
	// identity. With a single account it is the default anyway.
	Default bool `yaml:"default,omitempty"`
	// Dirs are directories (~/work) whose repositories use this account.
	Dirs []string `yaml:"dirs,omitempty"`
}

// KeyPath is the account's private key path as written in config (~/…).
func (a GitHubAccount) KeyPath() string {
	if a.Key != "" {
		return a.Key
	}
	return "~/.ssh/id_ed25519_mitool_" + a.Name
}

// AuthorName is the git user.name for the account.
func (a GitHubAccount) AuthorName() string {
	if a.Author != "" {
		return a.Author
	}
	return a.User
}

var (
	githubLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	emailRe     = regexp.MustCompile(`^[^\s@"<>]+@[^\s@"<>]+$`)
)

// ValidateGitHub checks one account on its own.
func ValidateGitHub(a GitHubAccount) error {
	if !repoName.MatchString(a.Name) {
		return fmt.Errorf("github account %q: name must be lowercase letters, digits, . _ -", a.Name)
	}
	if !githubLogin.MatchString(a.User) {
		return fmt.Errorf("github account %s: user %q is not a GitHub login", a.Name, a.User)
	}
	if !emailRe.MatchString(a.Email) {
		return fmt.Errorf("github account %s: email %q is not an email address", a.Name, a.Email)
	}
	if strings.ContainsAny(a.Author, "\n\"<>\\") {
		return fmt.Errorf("github account %s: author must not contain newlines, quotes, <, > or \\", a.Name)
	}
	if a.Key != "" {
		if err := ValidateDotfilePath(a.Key); err != nil {
			return fmt.Errorf("github account %s: key: %w", a.Name, err)
		}
	}
	if a.Default && len(a.Dirs) > 0 {
		return fmt.Errorf("github account %s: the default account applies everywhere, it takes no dirs", a.Name)
	}
	for _, d := range a.Dirs {
		if err := ValidateDotfilePath(strings.TrimSuffix(d, "/")); err != nil {
			return fmt.Errorf("github account %s: dir: %w", a.Name, err)
		}
	}
	return nil
}

// GitHubEntry is an account with the group it comes from.
type GitHubEntry struct {
	GitHubAccount
	Group string
}

// GitHub returns every account, in group order.
func (s *State) GitHub() []GitHubEntry {
	var out []GitHubEntry
	for _, g := range s.Groups {
		for _, a := range g.GitHub {
			out = append(out, GitHubEntry{GitHubAccount: a, Group: g.Name})
		}
	}
	return out
}

// DefaultGitHub returns the account for github.com: the one marked default,
// or the only one.
func (s *State) DefaultGitHub() (GitHubEntry, bool) {
	accs := s.GitHub()
	for _, a := range accs {
		if a.Default {
			return a, true
		}
	}
	if len(accs) == 1 && len(accs[0].Dirs) == 0 {
		return accs[0], true
	}
	return GitHubEntry{}, false
}

// FindGitHub returns the named account.
func (s *State) FindGitHub(name string) (GitHubEntry, bool) {
	for _, a := range s.GitHub() {
		if a.Name == name {
			return a, true
		}
	}
	return GitHubEntry{}, false
}

// validateGitHubAll checks rules across groups.
func validateGitHubAll(st *State) []error {
	var errs []error
	defaults, keys, dirs := []string{}, map[string]string{}, map[string]string{}
	for _, a := range st.GitHub() {
		if a.Default {
			defaults = append(defaults, a.Name)
		}
		if prev, ok := keys[a.KeyPath()]; ok {
			errs = append(errs, fmt.Errorf("github accounts %s and %s use the same key %s", prev, a.Name, a.KeyPath()))
		}
		keys[a.KeyPath()] = a.Name
		for _, d := range a.Dirs {
			d = strings.TrimSuffix(d, "/")
			if prev, ok := dirs[d]; ok {
				errs = append(errs, fmt.Errorf("github accounts %s and %s both claim %s", prev, a.Name, d))
			}
			dirs[d] = a.Name
		}
	}
	if len(defaults) > 1 {
		errs = append(errs, fmt.Errorf("only one github account can be the default, found: %s", strings.Join(defaults, ", ")))
	}
	return errs
}

// AddGitHub appends an account to the group.
func (r Repo) AddGitHub(group string, a GitHubAccount) error {
	if err := ValidateGroup(group); err != nil {
		return err
	}
	if err := ValidateGitHub(a); err != nil {
		return err
	}
	var item yaml.Node
	if err := item.Encode(a); err != nil {
		return err
	}
	for i := 1; i < len(item.Content); i += 2 {
		if item.Content[i].Kind == yaml.SequenceNode {
			item.Content[i].Style = yaml.FlowStyle
		}
	}
	return editList(r.GroupFile(group), newGroup, []string{"github"}, true, func(seq *yaml.Node) error {
		for _, it := range seq.Content {
			if mapValue(it, "name") == a.Name {
				return errors.New("github account " + a.Name + " is already in groups/" + group + ".yaml")
			}
		}
		seq.Content = append(seq.Content, &item)
		return nil
	})
}

// SetGitHubDefault marks the named account in the group as the default.
func (r Repo) SetGitHubDefault(group, name string) error {
	return editList(r.GroupFile(group), newGroup, []string{"github"}, false, func(seq *yaml.Node) error {
		for _, it := range seq.Content {
			if mapValue(it, "name") != name {
				continue
			}
			for i := 0; i+1 < len(it.Content); i += 2 {
				if it.Content[i].Value == "default" {
					it.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"}
					return nil
				}
			}
			it.Content = append(it.Content, scalar("default"), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
			return nil
		}
		return errors.New("github account " + name + " is not in groups/" + group + ".yaml")
	})
}

// CanAddGitHub checks a new account against the existing ones (one
// default, distinct keys and dirs) before anything is written.
func (s *State) CanAddGitHub(a GitHubAccount) error {
	if _, ok := s.FindGitHub(a.Name); ok {
		return fmt.Errorf("github account %s already exists", a.Name)
	}
	tmp := &State{Repo: s.Repo, Groups: append(append([]NamedGroup{}, s.Groups...), NamedGroup{Name: "new", Group: Group{GitHub: []GitHubAccount{a}}})}
	return errors.Join(validateGitHubAll(tmp)...)
}
