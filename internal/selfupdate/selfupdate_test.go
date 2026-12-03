package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeArchive(t *testing.T, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{"README.md": "readme", "mitool": content} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func server(t *testing.T, archive []byte, sums string) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/"+Repo+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v1.2.0"}`))
	})
	mux.HandleFunc("/download/v1.2.0/mitool_linux_amd64.tar.gz", func(w http.ResponseWriter, r *http.Request) { w.Write(archive) })
	mux.HandleFunc("/download/v1.2.0/checksums.txt", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sums)) })
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func TestUpgradeFlow(t *testing.T) {
	archive := makeArchive(t, "NEW-BINARY")
	s := server(t, archive, sum(archive)+"  mitool_linux_amd64.tar.gz\n")
	u := &Updater{APIBase: s.URL, DownloadBase: s.URL, Arch: "amd64"}
	ctx := context.Background()

	tag, err := u.Latest(ctx)
	if err != nil || tag != "v1.2.0" {
		t.Fatalf("Latest = %q, %v", tag, err)
	}
	bin, err := u.Download(ctx, tag)
	if err != nil || string(bin) != "NEW-BINARY" {
		t.Fatalf("Download = %q, %v", bin, err)
	}

	exe := filepath.Join(t.TempDir(), "mitool")
	os.WriteFile(exe, []byte("OLD"), 0o755)
	if err := Replace(exe, bin); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(exe)
	fi, _ := os.Stat(exe)
	if string(got) != "NEW-BINARY" || fi.Mode().Perm() != 0o755 {
		t.Fatalf("binary not replaced correctly: %q %v", got, fi.Mode())
	}
}

func TestDownloadRejectsBadChecksum(t *testing.T) {
	archive := makeArchive(t, "EVIL")
	s := server(t, archive, strings.Repeat("0", 64)+"  mitool_linux_amd64.tar.gz\n")
	u := &Updater{APIBase: s.URL, DownloadBase: s.URL, Arch: "amd64"}
	if _, err := u.Download(context.Background(), "v1.2.0"); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("want checksum mismatch, got %v", err)
	}
}

func TestVerifyChecksumMissingEntry(t *testing.T) {
	if err := VerifyChecksum("a.tar.gz", []byte("x"), []byte("abc  b.tar.gz\n")); err == nil {
		t.Fatal("missing entry must fail")
	}
}

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v1.2.0", "1.1.9", true},
		{"v1.10.0", "v1.9.0", true},
		{"v1.0.0", "v1.0.0", false},
		{"v1.0.0", "v1.0.0-rc1", true},
		{"v1.0.0-rc1", "v1.0.0", false},
		{"v0.9.0", "v1.0.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}
