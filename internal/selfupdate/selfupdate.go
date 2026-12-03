// Package selfupdate upgrades and uninstalls the mitool binary.
//
// It only ever touches the binary and the completion files the installer
// wrote. The state repo, the config and ~/.local/state/mitool are never
// modified: dotfiles are symlinks into the state repo, so removing it would
// break the user's shell.
package selfupdate

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/FatPandaC8/mitool/internal/config"
)

// Repo is the GitHub repository releases come from.
const Repo = "FatPandaC8/mitool"

// Updater talks to GitHub releases. Zero values get sensible defaults.
type Updater struct {
	HTTP         *http.Client
	APIBase      string // default https://api.github.com
	DownloadBase string // default https://github.com/<Repo>/releases
	Arch         string // default runtime.GOARCH
}

func (u *Updater) client() *http.Client {
	if u.HTTP != nil {
		return u.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (u *Updater) apiBase() string {
	if u.APIBase != "" {
		return strings.TrimSuffix(u.APIBase, "/")
	}
	return "https://api.github.com"
}

func (u *Updater) downloadBase() string {
	if u.DownloadBase != "" {
		return strings.TrimSuffix(u.DownloadBase, "/")
	}
	return "https://github.com/" + Repo + "/releases"
}

// Asset is the archive name for this machine.
func (u *Updater) Asset() string {
	arch := u.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	return "mitool_linux_" + arch + ".tar.gz"
}

func (u *Updater) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mitool-selfupdate")
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 200<<20))
}

// Latest returns the tag of the newest published release.
func (u *Updater) Latest(ctx context.Context) (string, error) {
	data, err := u.get(ctx, u.apiBase()+"/repos/"+Repo+"/releases/latest")
	if err != nil {
		return "", fmt.Errorf("check latest release: %w", err)
	}
	var rel struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal(data, &rel); err != nil || rel.TagName == "" {
		return "", fmt.Errorf("check latest release: unexpected response from GitHub")
	}
	return rel.TagName, nil
}

// Download fetches the release archive for tag, verifies it against
// checksums.txt and returns the mitool binary inside it.
func (u *Updater) Download(ctx context.Context, tag string) ([]byte, error) {
	base := u.downloadBase() + "/download/" + tag
	asset := u.Asset()
	archive, err := u.get(ctx, base+"/"+asset)
	if err != nil {
		return nil, err
	}
	sums, err := u.get(ctx, base+"/checksums.txt")
	if err != nil {
		return nil, err
	}
	if err := VerifyChecksum(asset, archive, sums); err != nil {
		return nil, err
	}
	return ExtractBinary(archive)
}

// VerifyChecksum checks data against the sha256 line for name in sums.
func VerifyChecksum(name string, data, sums []byte) error {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && f[1] == name {
			got := sha256.Sum256(data)
			if hex.EncodeToString(got[:]) != f[0] {
				return fmt.Errorf("checksum mismatch for %s; refusing to install it", name)
			}
			return nil
		}
	}
	return fmt.Errorf("checksums.txt has no entry for %s", name)
}

// ExtractBinary returns the "mitool" file from a .tar.gz archive.
func ExtractBinary(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("read archive: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("archive does not contain the mitool binary")
		}
		if err != nil {
			return nil, fmt.Errorf("read archive: %w", err)
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == "mitool" {
			return io.ReadAll(io.LimitReader(tr, 200<<20))
		}
	}
}

// Replace atomically swaps the binary at exe for data.
func Replace(exe string, data []byte) error {
	if err := config.WriteFileAtomic(exe, data, 0o755); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("cannot replace %s: permission denied (it was installed somewhere you cannot write; reinstall with the install script)", exe)
		}
		return err
	}
	return nil
}

// Newer reports whether release tag a is newer than b. Tags look like
// v1.2.3 or 1.2.3, optionally with a -prerelease suffix that sorts lower.
func Newer(a, b string) bool {
	pa, preA := parse(a)
	pb, preB := parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return preB && !preA
}

func parse(v string) ([3]int, bool) {
	v = strings.TrimPrefix(v, "v")
	core, _, pre := strings.Cut(v, "-")
	var out [3]int
	for i, part := range strings.SplitN(core, ".", 3) {
		n, _ := strconv.Atoi(part)
		out[i] = n
	}
	return out, pre
}

// CompletionFiles are the files install.sh writes besides the binary.
func CompletionFiles(dataHome string) []string {
	return []string{
		filepath.Join(dataHome, "bash-completion", "completions", "mitool"),
		filepath.Join(dataHome, "zsh", "site-functions", "_mitool"),
	}
}
