package state

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"go.yaml.in/yaml/v4"

	"github.com/FatPandaC8/mitool/internal/config"
)

// The functions below edit group files through the YAML node tree, so the
// user's comments, ordering and other keys are kept.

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
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: expected a mapping at the top level", path)
	}
	return &doc, nil
}

func saveDoc(path string, doc *yaml.Node) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	// Validate before writing: never leave a file mitool cannot read back.
	var g Group
	if err := config.DecodeStrict(buf.Bytes(), &g); err != nil {
		return fmt.Errorf("refusing to write %s: %w", path, err)
	}
	return config.WriteFileAtomic(path, buf.Bytes(), 0o644)
}

// list returns the sequence under key in the top mapping, creating it.
func list(doc *yaml.Node, key string, create bool) *yaml.Node {
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			v := m.Content[i+1]
			if v.Kind == yaml.ScalarNode && (v.Tag == "!!null" || v.Value == "") && create {
				*v = yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			}
			if v.Kind != yaml.SequenceNode {
				return nil
			}
			return v
		}
	}
	if !create {
		return nil
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, seq)
	return seq
}

func pathItem(path string) *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "path"},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: path},
	}}
}

func itemPath(n *yaml.Node) string {
	if n.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == "path" {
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
	file := r.GroupFile(group)
	doc, err := loadDoc(file)
	if err != nil {
		return err
	}
	seq := list(doc, "dotfiles", true)
	if seq == nil {
		return fmt.Errorf("%s: dotfiles is not a list", file)
	}
	for _, it := range seq.Content {
		if itemPath(it) == path {
			return nil
		}
	}
	seq.Content = append(seq.Content, pathItem(path))
	return saveDoc(file, doc)
}

// RemoveDotfile deletes path from the group's dotfiles.
func (r Repo) RemoveDotfile(group, path string) error {
	file := r.GroupFile(group)
	doc, err := loadDoc(file)
	if err != nil {
		return err
	}
	seq := list(doc, "dotfiles", false)
	if seq == nil {
		return fmt.Errorf("%s is not in groups/%s.yaml", path, group)
	}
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
	return saveDoc(file, doc)
}
