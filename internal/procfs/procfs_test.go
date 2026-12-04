package procfs

import (
	"testing"
	"time"
)

func TestParseStat(t *testing.T) {
	line := "1234 (my (weird) proc) S 1 1234 1234 0 -1 4194560 100 0 0 0 50 20 0 0 20 0 1 0 9876543 1234567 800 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0 0"
	s, err := ParseStat([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	if s.PID != 1234 || s.Comm != "my (weird) proc" || s.State != "S" || s.PPID != 1 ||
		s.UTime != 50 || s.STime != 20 || s.StartTime != 9876543 {
		t.Fatalf("got %+v", s)
	}
	for _, bad := range []string{"1234 noparen S 1", "1 (short) S 1"} {
		if _, err := ParseStat([]byte(bad)); err == nil {
			t.Errorf("ParseStat(%q) should fail", bad)
		}
	}
}

func TestFixtureRoundTrip(t *testing.T) {
	f, err := NewFixture(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddProc(Proc{PID: 42, PPID: 1, UID: 1000, Comm: "code", Exe: "/usr/share/code/code",
		Cmdline: []string{"/usr/share/code/code", "--type=renderer"}, Cgroup: "/user.slice/user-1000.slice/user@1000.service/app.slice/app-code-123.scope",
		RSSKB: 2000, PSSKB: 1500, StartTicks: 100, Sockets: []uint64{777}}); err != nil {
		t.Fatal(err)
	}
	fs := f.FS
	pids, _ := fs.PIDs()
	if len(pids) != 1 || pids[0] != 42 {
		t.Fatalf("PIDs = %v", pids)
	}
	st, _ := fs.Status(42)
	if st.Name != "code" || st.UID != 1000 || st.RSSKB != 2000 {
		t.Fatalf("Status = %+v", st)
	}
	if pss, _ := fs.PSS(42); pss != 1500*1024 {
		t.Fatalf("PSS = %d", pss)
	}
	if exe, _ := fs.Exe(42); exe != "/usr/share/code/code" {
		t.Fatalf("Exe = %q", exe)
	}
	if args, _ := fs.Cmdline(42); len(args) != 2 || args[1] != "--type=renderer" {
		t.Fatalf("Cmdline = %q", args)
	}
	if ino, _ := fs.SocketInodes(42); len(ino) != 1 || ino[0] != 777 {
		t.Fatalf("SocketInodes = %v", ino)
	}
	if _, err := fs.Stat(99); err == nil {
		t.Fatal("missing pid must fail")
	}
	m, err := fs.MemInfo()
	if err != nil || m.TotalKB != 8000000 || m.SwapFreeKB != 1500000 {
		t.Fatalf("MemInfo = %+v %v", m, err)
	}
	ss, err := fs.SystemStat()
	if err != nil || ss.CPU.Total != 1000 || ss.CPU.Idle != 850 || ss.BootTime.Unix() != 1700000000 {
		t.Fatalf("SystemStat = %+v %v", ss, err)
	}
	if la, _ := fs.LoadAvg(); la[0] != 0.5 {
		t.Fatalf("LoadAvg = %v", la)
	}
}

func TestParseSockets(t *testing.T) {
	tcp := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:1538 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 981352 1 0 100 0 0 10 0\n" +
		"   1: 0100007F:B225 0100007F:1538 01 00000000:00000000 00:00000000 00000000  1000        0 1001551 2 0 100 0 0 10 0\n"
	s, err := ParseSockets("tcp", []byte(tcp))
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 2 || s[0].IP.String() != "127.0.0.1" || s[0].Port != 5432 || !s[0].Listening() || s[1].Listening() {
		t.Fatalf("got %+v", s)
	}
	tcp6 := "header\n   0: 00000000000000000000000001000000:0277 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 981351 1 0 100 0 0 10 0\n"
	s6, err := ParseSockets("tcp6", []byte(tcp6))
	if err != nil || s6[0].IP.String() != "::1" || s6[0].Port != 631 || s6[0].UID != 0 {
		t.Fatalf("tcp6 got %+v %v", s6, err)
	}
	udp := "header\n   0: 00000000:14E9 00000000:0000 07 00000000:00000000 00:00000000 00000000   111        0 5555 2 0 0\n"
	su, _ := ParseSockets("udp", []byte(udp))
	if !su[0].Listening() || su[0].Port != 5353 {
		t.Fatalf("udp got %+v", su)
	}
}

func TestSocketOwners(t *testing.T) {
	f, _ := NewFixture(t.TempDir())
	f.AddProc(Proc{PID: 10, Comm: "a", Sockets: []uint64{1, 2}})
	f.AddProc(Proc{PID: 11, Comm: "b", Sockets: []uint64{2}})
	f.AddProc(Proc{PID: 12, Comm: "c", HideFDs: true})
	owners, err := f.FS.SocketOwners()
	if err != nil {
		t.Fatal(err)
	}
	if len(owners[1]) != 1 || len(owners[2]) != 2 {
		t.Fatalf("owners = %v", owners)
	}
}

func TestParseOwner(t *testing.T) {
	id := "9f39ac033d75aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cases := map[string]Owner{
		"/system.slice/postgresql.service":      {Kind: OwnerService, Name: "postgresql.service"},
		"/system.slice/docker-" + id + ".scope": {Kind: OwnerContainer, Name: id, Runtime: "docker"},
		"/docker/" + id:                         {Kind: OwnerContainer, Name: id, Runtime: "docker"},
		"/user.slice/user-1000.slice/user@1000.service/user.slice/libpod-" + id + ".scope/container":              {Kind: OwnerContainer, Name: id, Runtime: "podman"},
		"/user.slice/user-1000.slice/user@1000.service/app.slice/app-com.microsoft.VSCode-145844.scope":           {Kind: OwnerApp, Name: "com.microsoft.VSCode"},
		"/user.slice/user-1000.slice/user@1000.service/app.slice/app-org.kde.konsole@a1b2c3.service":              {Kind: OwnerApp, Name: "org.kde.konsole"},
		"/user.slice/user-1000.slice/user@1000.service/app.slice/app-org.kde.kdeconnect.daemon@autostart.service": {Kind: OwnerApp, Name: "org.kde.kdeconnect.daemon"},
		"/user.slice/user-1000.slice/user@1000.service/app.slice/pipewire.service":                                {Kind: OwnerUserService, Name: "pipewire.service"},
		"/user.slice/user-1000.slice/session-2.scope":                                                             {},
		"/init.scope": {},
	}
	for cg, want := range cases {
		if got := ParseOwner(cg); got != want {
			t.Errorf("ParseOwner(%q) = %+v, want %+v", cg, got, want)
		}
	}
}

func TestElapsed(t *testing.T) {
	boot := time.Unix(1000, 0)
	if got := Elapsed(500, boot, time.Unix(1105, 0)); got != 100*time.Second {
		t.Fatalf("Elapsed = %v", got)
	}
}
