package script

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

func load(t *testing.T, scripts ...state.Script) *state.State {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	if _, err := state.Init(root); err != nil {
		t.Fatal(err)
	}
	r := state.Repo{Root: root}
	for _, sc := range scripts {
		if err := r.AddScript("main", sc); err != nil {
			t.Fatal(err)
		}
	}
	st, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// Real bash: the scripts create a marker file their checks look for.
func TestPlanApplyWithBash(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "done")
	st := load(t,
		state.Script{Name: "make-marker", Check: "test -f " + marker, Apply: "# create it\ntouch " + marker + "\n"},
		state.Script{Name: "liar", Check: "false", Apply: "true"},
		state.Script{Name: "already", Check: "true", Apply: "exit 1"},
		state.Script{Name: "fails", Check: "false", Apply: "echo nope >&2; exit 3"},
	)
	r := Runner{Sys: &sys.Exec{}, Root: st.Repo.Root}
	p := r.Plan(context.Background(), st)
	var got []string
	for _, a := range p.Actions {
		got = append(got, a.Subject+": "+a.Summary)
	}
	want := "script make-marker: run (touch " + marker + ")|script liar: run (true)|script fails: run (echo nope >&2; exit 3)"
	if strings.Join(got, "|") != want {
		t.Fatalf("plan:\n%s", strings.Join(got, "\n"))
	}
	res := reconcile.Execute(context.Background(), p, &reconcile.Env{}, nil)
	if res[0].Err != nil {
		t.Fatalf("make-marker: %v", res[0].Err)
	}
	if res[1].Err == nil || !strings.Contains(res[1].Err.Error(), "check still fails") {
		t.Fatalf("liar: %v", res[1].Err)
	}
	if res[2].Err == nil {
		t.Fatal("fails must fail")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("apply did not run")
	}
	if p := r.Plan(context.Background(), st); len(p.Actions) != 2 {
		t.Fatalf("second plan should only retry liar and fails: %d actions", len(p.Actions))
	}
}

func TestScriptsRunInStateRepo(t *testing.T) {
	st := load(t, state.Script{Name: "pwd", Check: `test "$PWD" = "$MITOOL_STATE" && test -f mitool.yaml`, Apply: "true"})
	done, err := Runner{Sys: &sys.Exec{}, Root: st.Repo.Root}.Done(context.Background(), st.Scripts()[0].Script)
	if err != nil || !done {
		t.Fatalf("check should run in the state repo with MITOOL_STATE set: %v %v", done, err)
	}
}

func TestCheckTimeout(t *testing.T) {
	old := CheckTimeout
	CheckTimeout = 100e6 // 100ms
	defer func() { CheckTimeout = old }()
	st := load(t, state.Script{Name: "slow", Check: "sleep 5", Apply: "true"})
	p := Runner{Sys: &sys.Exec{}, Root: st.Repo.Root}.Plan(context.Background(), st)
	if len(p.Problems) != 1 || !strings.Contains(p.Problems[0].Msg, "took longer") {
		t.Fatalf("plan = %+v", p)
	}
}
