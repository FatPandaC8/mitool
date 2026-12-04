package sys

import (
	"context"
	"strings"
	"testing"
)

func TestCmdString(t *testing.T) {
	c := Cmd{Name: "apt-get", Args: []string{"install", "-y", "a b", "it's"}, Sudo: true}
	want := `sudo apt-get install -y 'a b' 'it'\''s'`
	if got := c.String(); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if strings.HasPrefix(c.Key(), "sudo") {
		t.Fatal("Key must not include sudo")
	}
}

func TestExecRunCapturesOutputAndExitCode(t *testing.T) {
	e := &Exec{}
	res, err := e.Run(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "echo out; echo err >&2; exit 3"}})
	code, ok := IsExit(err)
	if !ok || code != 3 {
		t.Fatalf("want exit 3, got %v", err)
	}
	if strings.TrimSpace(string(res.Stdout)) != "out" {
		t.Errorf("stdout = %q", res.Stdout)
	}
	if !strings.Contains(err.Error(), "err") {
		t.Errorf("error should carry stderr: %v", err)
	}
}

func TestExecMissingBinary(t *testing.T) {
	e := &Exec{}
	_, err := e.Run(context.Background(), Cmd{Name: "definitely-not-a-real-binary-xyz"})
	if err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("got %v", err)
	}
}

func TestExecStdin(t *testing.T) {
	e := &Exec{}
	out, err := Output(context.Background(), e, Cmd{Name: "cat", Stdin: []byte("hello")})
	if err != nil || out != "hello" {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestFake(t *testing.T) {
	f := &Fake{}
	f.On("apt-cache policy", "x", 0).On("false", "", 1)
	out, err := Output(context.Background(), f, Cmd{Name: "apt-cache", Args: []string{"policy", "a"}})
	if err != nil || out != "x" {
		t.Fatalf("got %q %v", out, err)
	}
	if _, err := f.Run(context.Background(), Cmd{Name: "false"}); err == nil {
		t.Fatal("want error")
	}
	if _, err := f.Run(context.Background(), Cmd{Name: "apt-get", Args: []string{"install", "a"}, Sudo: true}); err != nil {
		t.Fatal(err)
	}
	if !f.Ran("sudo apt-get install a") {
		t.Fatalf("calls: %v", f.Commands())
	}
}

func TestExecEnvReachesCommand(t *testing.T) {
	// Without sudo the variable is in the child's environment.
	res, err := (&Exec{}).Run(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "echo $MITOOL_T"}, Env: []string{"MITOOL_T=x1"}})
	if err != nil || strings.TrimSpace(string(res.Stdout)) != "x1" {
		t.Fatalf("got %q, %v", res.Stdout, err)
	}
}

func TestArgvSudo(t *testing.T) {
	c := Cmd{Name: "apt-get", Args: []string{"install", "x"}, Sudo: true, Env: []string{"DEBIAN_FRONTEND=noninteractive"}}
	name, args, env := argv(c, 1000)
	if name != "sudo" || strings.Join(args, " ") != "env DEBIAN_FRONTEND=noninteractive apt-get install x" || env != nil {
		t.Fatalf("user: %s %v %v", name, args, env)
	}
	name, args, env = argv(c, 0)
	if name != "apt-get" || strings.Join(args, " ") != "install x" || len(env) != 1 {
		t.Fatalf("root: %s %v %v", name, args, env)
	}
	c.Env = nil
	if _, args, _ = argv(c, 1000); strings.Join(args, " ") != "apt-get install x" {
		t.Fatalf("no env: %v", args)
	}
}
