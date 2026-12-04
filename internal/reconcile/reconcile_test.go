package reconcile

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExecuteContinuesAndJournals(t *testing.T) {
	dir := t.TempDir()
	j := &Journal{Path: filepath.Join(dir, "journal.log"), Now: func() time.Time { return time.Unix(0, 0) }}
	var ran []string
	act := func(name string, phase Phase, err error) Action {
		return Action{Phase: phase, Subject: name, Summary: "do", Do: func(context.Context, *Env) error {
			ran = append(ran, name)
			return err
		}}
	}
	p := Plan{Actions: []Action{
		act("script", PhaseScripts, nil),
		act("dot1", PhaseDotfiles, errors.New("boom")),
		act("apt", PhaseAptPackages, nil),
		act("dot2", PhaseDotfiles, nil),
	}}
	p.Sort()
	res := Execute(context.Background(), p, &Env{Journal: j}, nil)
	if strings.Join(ran, ",") != "apt,dot1,dot2,script" {
		t.Fatalf("order = %v", ran)
	}
	if res[1].Err == nil || res[2].Err != nil {
		t.Fatalf("results = %+v", res)
	}
	data, _ := os.ReadFile(j.Path)
	if !strings.Contains(string(data), "1970-01-01T00:00:00Z\tapply\tdot1\tdo: FAILED: boom") {
		t.Fatalf("journal:\n%s", data)
	}
	if st, _ := os.Stat(j.Path); st.Mode().Perm() != 0o600 {
		t.Fatalf("journal mode = %v", st.Mode().Perm())
	}
}

func TestBackupMoveKeepsBoth(t *testing.T) {
	home := t.TempDir()
	b := NewBackup(filepath.Join(home, ".local/state/mitool"), home, time.Unix(0, 0))
	for i, body := range []string{"one", "two"} {
		p := filepath.Join(home, ".x")
		_ = os.WriteFile(p, []byte(body), 0o644)
		saved, err := b.Move(p)
		if err != nil {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(saved); string(data) != body {
			t.Fatalf("move %d: %q", i, data)
		}
		if _, err := os.Lstat(p); err == nil {
			t.Fatal("source still there")
		}
	}
	entries, _ := os.ReadDir(b.Root)
	if len(entries) != 2 {
		t.Fatalf("a second backup of the same path must not overwrite the first: %v", entries)
	}
}

func TestCopyTreeRefusesSpecialFiles(t *testing.T) {
	dir := t.TempDir()
	l, err := net.Listen("unix", filepath.Join(dir, "sock"))
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = l.Close() }()
	if err := CopyTree(dir, filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("sockets must be refused")
	}
}
