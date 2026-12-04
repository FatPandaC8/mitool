package port

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/FatPandaC8/mitool/internal/procfs"
	"github.com/FatPandaC8/mitool/internal/sys"
)

const ctrID = "9f39ac033d75aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func setup(t *testing.T) (*Scanner, *procfs.Fixture, *sys.Fake) {
	t.Helper()
	f, err := procfs.NewFixture(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fake := &sys.Fake{Paths: map[string]bool{"docker": true}}
	return &Scanner{FS: f.FS, Sys: fake}, f, fake
}

func TestServiceListener(t *testing.T) {
	s, f, _ := setup(t)
	f.AddProc(procfs.Proc{PID: 100, PPID: 1, Comm: "postgres", UID: 0, Cmdline: []string{"/usr/lib/postgresql/16/bin/postgres", "-D", "/var/lib/postgresql"},
		Cgroup: "/system.slice/postgresql@16-main.service", Sockets: []uint64{5001}})
	f.AddProc(procfs.Proc{PID: 101, PPID: 100, Comm: "postgres", Cgroup: "/system.slice/postgresql@16-main.service", Sockets: []uint64{5001}})
	f.AddSocketLine("tcp", procfs.TCPListen("127.0.0.1", 5432, 0, 5001))

	ls, err := s.Lookup(context.Background(), 5432)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 1 {
		t.Fatalf("got %+v", ls)
	}
	l := ls[0]
	if l.Process != "postgres" || l.Addr != "127.0.0.1" || l.Owner.Kind != procfs.OwnerService || l.ManagedBy() != "service postgresql@16-main.service" {
		t.Fatalf("got %+v", l)
	}
	if roots := s.RootPIDs(l); len(roots) != 1 || roots[0] != 100 {
		t.Fatalf("RootPIDs = %v, want the master only", roots)
	}
}

func TestHiddenRootListenerResolvedToDockerContainer(t *testing.T) {
	s, f, fake := setup(t)
	// docker-proxy runs as root: its socket is visible, its fds are not.
	f.AddSocketLine("tcp", procfs.TCPListen("127.0.0.1", 5434, 0, 7001))
	fake.On("docker ps", ctrID+"\tsupportiq-local-postgres-1\t127.0.0.1:5434->5432/tcp", 0)

	ls, err := s.Lookup(context.Background(), 5434)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 1 || ls[0].Container == nil || ls[0].Container.Name != "supportiq-local-postgres-1" {
		t.Fatalf("got %+v", ls)
	}
	if !ls[0].Hidden || ls[0].User != "root" && ls[0].User != "0" {
		t.Fatalf("expected hidden root-owned socket, got %+v", ls[0])
	}
	if !strings.Contains(ls[0].ManagedBy(), "(docker)") {
		t.Fatalf("ManagedBy = %q", ls[0].ManagedBy())
	}
}

func TestPublishedPortWithoutSocket(t *testing.T) {
	s, _, fake := setup(t)
	fake.On("docker ps", ctrID+"\tweb\t0.0.0.0:8080->80/tcp, :::8080->80/tcp", 0)
	ls, err := s.Lookup(context.Background(), 8080)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) == 0 || ls[0].Container == nil || ls[0].Container.Name != "web" {
		t.Fatalf("got %+v", ls)
	}
}

func TestDockerUnavailableIsNotFatal(t *testing.T) {
	s, f, fake := setup(t)
	f.AddSocketLine("tcp", procfs.TCPListen("127.0.0.1", 6000, 0, 8001))
	fake.On("docker ps", "", 1)
	ls, err := s.List(context.Background())
	if err != nil || len(ls) != 1 || !ls[0].Hidden || ls[0].Container != nil {
		t.Fatalf("got %+v %v", ls, err)
	}
}

func TestAppListener(t *testing.T) {
	s, f, fake := setup(t)
	fake.Paths = map[string]bool{} // no container runtimes installed
	f.AddProc(procfs.Proc{PID: 300, PPID: 1, UID: 1000, Comm: "code", Sockets: []uint64{9001},
		Cgroup: "/user.slice/user-1000.slice/user@1000.service/app.slice/app-com.microsoft.VSCode-145844.scope"})
	f.AddSocketLine("tcp", procfs.TCPListen("127.0.0.1", 45573, 1000, 9001))
	ls, _ := s.List(context.Background())
	if len(ls) != 1 || ls[0].ManagedBy() != "app com.microsoft.VSCode" || ls[0].Hidden {
		t.Fatalf("got %+v", ls)
	}
	if len(fake.Calls) != 0 {
		t.Fatalf("no runtime should be queried for a plain app: %v", fake.Commands())
	}
}

func TestParsePortSpec(t *testing.T) {
	c := Container{Runtime: "podman", ID: "x", Name: "n"}
	cases := map[string][]string{
		"127.0.0.1:5434->5432/tcp":         {"tcp 127.0.0.1 5434"},
		"[::]:80->80/tcp":                  {"tcp * 80"},
		":::80->80/tcp":                    {"tcp * 80"},
		"0.0.0.0:8000-8001->8000-8001/udp": {"udp * 8000", "udp * 8001"},
		"5432/tcp":                         nil,
	}
	for spec, want := range cases {
		var got []string
		for _, p := range parsePortSpec(spec, c) {
			got = append(got, p.proto+" "+p.addr+" "+strconv.Itoa(p.port))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("parsePortSpec(%q) = %v, want %v", spec, got, want)
		}
	}
}
