// Package config loads and saves mitool's own settings.
//
// The config file lives inside the state repo (it is managed like any other
// dotfile) so that `mitool bootstrap` restores it on a new machine.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v4"
)

// DefaultStateDir is where `mitool init` creates the state repo by default.
const DefaultStateDir = "~/mitool-state"

// Config is mitool's settings file.
type Config struct {
	Version int       `yaml:"version"`
	State   StateConf `yaml:"state"`
	Note    NoteConf  `yaml:"note,omitempty"`
}

// StateConf locates the state repo.
type StateConf struct {
	Path string `yaml:"path"`
}

// NoteConf configures `mitool note`.
type NoteConf struct {
	// Vault is the Obsidian vault directory.
	Vault string `yaml:"vault,omitempty"`
}

// Default returns the configuration used when no file exists yet.
func Default() Config {
	return Config{Version: 1, State: StateConf{Path: DefaultStateDir}}
}

// Load reads the config file at path. A missing file yields Default().
// Unknown keys are an error so typos are caught instead of ignored.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg := Default()
	if err := DecodeStrict(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	if cfg.State.Path == "" {
		cfg.State.Path = DefaultStateDir
	}
	return cfg, nil
}

// Save writes cfg to path, creating parent directories. If path is a symlink
// (the normal case once the state repo exists) the link target is written.
func Save(path string, cfg Config) error {
	data, err := Encode(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	return WriteFileAtomic(path, data, 0o644)
}

// DecodeStrict unmarshals YAML and rejects unknown fields.
func DecodeStrict(data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// Encode marshals v as YAML with two-space indentation.
func Encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteFileAtomic writes data to a temp file next to path, then renames it,
// so readers never observe a half-written file.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
