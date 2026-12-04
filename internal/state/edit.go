package state

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/FatPandaC8/mitool/internal/config"
)

// The functions below edit YAML files through the node tree, so the user's
// comments, ordering and other keys are kept.

func loadDoc(path string) (*yaml.Node, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data = nil
	} else if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if len(bytes.TrimSpace(data)) > 0 {
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if doc.Kind == 0 || (doc.Kind == yaml.DocumentNode && len(doc.Content) == 0) {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: expected a mapping at the top level", path)
	}
	return &doc, nil
}

// saveDoc writes doc after checking that it still decodes strictly into a
// fresh value of the file's type: mitool never leaves a file it cannot read.
func saveDoc(path string, doc *yaml.Node, target func() any) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if err := config.DecodeStrict(buf.Bytes(), target()); err != nil {
		return fmt.Errorf("refusing to write %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(path, buf.Bytes(), 0o644)
}

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "" || n.Value == "~")
}

// child returns the value under key in mapping m, creating it with kind.
func child(m *yaml.Node, key string, kind yaml.Kind, create bool) (*yaml.Node, error) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value != key {
			continue
		}
		v := m.Content[i+1]
		if isNull(v) && create {
			tag := "!!map"
			if kind == yaml.SequenceNode {
				tag = "!!seq"
			}
			*v = yaml.Node{Kind: kind, Tag: tag}
		}
		if v.Kind != kind && !isNull(v) {
			return nil, fmt.Errorf("%s has an unexpected type", key)
		}
		if isNull(v) {
			return nil, nil
		}
		return v, nil
	}
	if !create {
		return nil, nil
	}
	tag := "!!map"
	if kind == yaml.SequenceNode {
		tag = "!!seq"
	}
	v := &yaml.Node{Kind: kind, Tag: tag}
	m.Content = append(m.Content, scalar(key), v)
	return v, nil
}

// seqAt walks keys (mappings, then a final sequence) from the top mapping.
func seqAt(doc *yaml.Node, create bool, keys ...string) (*yaml.Node, error) {
	m := doc.Content[0]
	for i, k := range keys {
		kind := yaml.MappingNode
		if i == len(keys)-1 {
			kind = yaml.SequenceNode
		}
		n, err := child(m, k, kind, create)
		if err != nil || n == nil {
			return nil, err
		}
		m = n
	}
	return m, nil
}

// editList loads file, lets fn change the sequence at keys, and saves.
func editList(file string, target func() any, keys []string, create bool, fn func(seq *yaml.Node) error) error {
	doc, err := loadDoc(file)
	if err != nil {
		return err
	}
	seq, err := seqAt(doc, create, keys...)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if seq == nil {
		seq = &yaml.Node{Kind: yaml.SequenceNode}
	}
	if err := fn(seq); err != nil {
		return err
	}
	return saveDoc(file, doc, target)
}

func newGroup() any  { return new(Group) }
func newIgnore() any { return new(Ignore) }

func itemPath(n *yaml.Node) string { return mapValue(n, "path") }

func mapValue(n *yaml.Node, key string) string {
	if n.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1].Value
		}
	}
	return ""
}

// AddDotfile appends path to the group's dotfiles (creating the group file).
func (r Repo) AddDotfile(group, path string) error {
	if err := ValidateGroup(group); err != nil {
		return err
	}
	if err := ValidateDotfilePath(path); err != nil {
		return err
	}
	return editList(r.GroupFile(group), newGroup, []string{"dotfiles"}, true, func(seq *yaml.Node) error {
		for _, it := range seq.Content {
			if itemPath(it) == path {
				return nil
			}
		}
		seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map",
			Content: []*yaml.Node{scalar("path"), scalar(path)}})
		return nil
	})
}

// RemoveDotfile deletes path from the group's dotfiles.
func (r Repo) RemoveDotfile(group, path string) error {
	return editList(r.GroupFile(group), newGroup, []string{"dotfiles"}, false, func(seq *yaml.Node) error {
		kept := seq.Content[:0]
		found := false
		for _, it := range seq.Content {
			if itemPath(it) == path {
				found = true
				continue
			}
			kept = append(kept, it)
		}
		if !found {
			return fmt.Errorf("%s is not in groups/%s.yaml", path, group)
		}
		seq.Content = kept
		return nil
	})
}

// AddPackages appends packages to the group's apt.packages.
func (r Repo) AddPackages(group string, pkgs ...string) error {
	if err := ValidateGroup(group); err != nil {
		return err
	}
	for _, p := range pkgs {
		if err := ValidatePackage(p); err != nil {
			return err
		}
	}
	return editList(r.GroupFile(group), newGroup, []string{"apt", "packages"}, true, func(seq *yaml.Node) error {
		have := map[string]bool{}
		for _, it := range seq.Content {
			have[it.Value] = true
		}
		for _, p := range pkgs {
			if !have[p] {
				have[p] = true
				seq.Content = append(seq.Content, scalar(p))
			}
		}
		return nil
	})
}

// AddRepo appends an apt repository to the group (the key file must already
// be in the state repo).
func (r Repo) AddRepo(group string, repo AptRepo) error {
	if err := ValidateGroup(group); err != nil {
		return err
	}
	if err := ValidateRepo(repo); err != nil {
		return err
	}
	var item yaml.Node
	if err := item.Encode(repo); err != nil {
		return err
	}
	// Short lists read best inline: suites: [stable].
	for i := 1; i < len(item.Content); i += 2 {
		if item.Content[i].Kind == yaml.SequenceNode {
			item.Content[i].Style = yaml.FlowStyle
		}
	}
	return editList(r.GroupFile(group), newGroup, []string{"apt", "repos"}, true, func(seq *yaml.Node) error {
		for _, it := range seq.Content {
			if mapValue(it, "name") == repo.Name {
				return fmt.Errorf("apt repo %s is already in groups/%s.yaml", repo.Name, group)
			}
		}
		seq.Content = append(seq.Content, &item)
		return nil
	})
}

// AddScript appends a script to the group. Multi-line commands are written
// as YAML block scalars so they stay readable.
func (r Repo) AddScript(group string, sc Script) error {
	if err := ValidateGroup(group); err != nil {
		return err
	}
	if err := ValidateScript(sc); err != nil {
		return err
	}
	item := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{scalar("name"), scalar(sc.Name)}}
	if len(sc.Covers) > 0 {
		covers := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
		for _, c := range sc.Covers {
			covers.Content = append(covers.Content, scalar(c))
		}
		item.Content = append(item.Content, scalar("covers"), covers)
	}
	for _, kv := range [][2]string{{"check", sc.Check}, {"apply", sc.Apply}} {
		v := scalar(kv[1])
		if strings.Contains(kv[1], "\n") {
			v.Style = yaml.LiteralStyle
		}
		item.Content = append(item.Content, scalar(kv[0]), v)
	}
	return editList(r.GroupFile(group), newGroup, []string{"scripts"}, true, func(seq *yaml.Node) error {
		for _, it := range seq.Content {
			if mapValue(it, "name") == sc.Name {
				return fmt.Errorf("script %s is already in groups/%s.yaml", sc.Name, group)
			}
		}
		seq.Content = append(seq.Content, item)
		return nil
	})
}

// IgnoreItems adds names to ignore.yaml under keys, e.g. ("apt",
// "packages") or ("dotfiles").
func (r Repo) IgnoreItems(keys []string, names ...string) error {
	return editList(filepath.Join(r.Root, IgnoreFile), newIgnore, keys, true, func(seq *yaml.Node) error {
		have := map[string]bool{}
		for _, it := range seq.Content {
			have[it.Value] = true
		}
		for _, n := range names {
			if !have[n] {
				have[n] = true
				seq.Content = append(seq.Content, scalar(n))
			}
		}
		return nil
	})
}
