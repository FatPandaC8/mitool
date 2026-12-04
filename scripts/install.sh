#!/bin/sh
# mitool installer.
#
#   curl -fsSL https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh
#   wget -qO-  https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh
#
# On a fresh machine, install and restore in one go: give your state repo
# (OWNER/REPO for GitHub, or any git URL) and the installer then runs
# `mitool bootstrap` with it:
#
#   curl -fsSL https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh -s -- you/mitool-state
#
# Environment:
#   MITOOL_VERSION      release tag to install, e.g. v0.3.0 (default: latest)
#   MITOOL_INSTALL_DIR  where to put the binary (default: ~/.local/bin)
#   MITOOL_BASE_URL     releases base URL (default: the GitHub releases page; for testing)
#
# Running it again upgrades or reinstalls. It never touches ~/mitool-state,
# your config, or ~/.local/state/mitool. It does not need root.
set -eu

STATE_REPO="${1:-}"
REPO="FatPandaC8/mitool"
DEFAULT_BASE_URL="https://github.com/$REPO/releases"
BASE_URL="${MITOOL_BASE_URL:-$DEFAULT_BASE_URL}"
VERSION="${MITOOL_VERSION:-latest}"
INSTALL_DIR="${MITOOL_INSTALL_DIR:-$HOME/.local/bin}"
DATA_HOME="${XDG_DATA_HOME:-$HOME/.local/share}"

say() { printf 'mitool-install: %s\n' "$*"; }
fail() {
	printf 'mitool-install: error: %s\n' "$*" >&2
	exit 1
}

# --- platform ---------------------------------------------------------------
os=$(uname -s)
[ "$os" = "Linux" ] || fail "unsupported OS '$os': mitool only runs on Linux"

case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) fail "unsupported CPU architecture '$(uname -m)': releases exist for x86_64 and aarch64" ;;
esac
asset="mitool_linux_${arch}.tar.gz"

# --- tools ------------------------------------------------------------------
if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL --retry 2 -o "$1" "$2"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -O "$1" "$2"; }
else
	fail "neither curl nor wget is installed; install one of them first (sudo apt install wget)"
fi

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
	fail "sha256sum is not available, so the download cannot be verified"
fi

command -v tar >/dev/null 2>&1 || fail "tar is not installed"

# --- download ---------------------------------------------------------------
case "$VERSION" in
latest) url="$BASE_URL/latest/download" ;;
v*) url="$BASE_URL/download/$VERSION" ;;
*) url="$BASE_URL/download/v$VERSION" ;;
esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

say "downloading $asset ($VERSION)"
fetch "$tmp/$asset" "$url/$asset" || fail "download failed: $url/$asset (does the release exist?)"
fetch "$tmp/checksums.txt" "$url/checksums.txt" || fail "download failed: $url/checksums.txt"

# --- verify -----------------------------------------------------------------
expected=$(awk -v f="$asset" '$2 == f { print $1 }' "$tmp/checksums.txt")
[ -n "$expected" ] || fail "checksums.txt has no entry for $asset"
actual=$(sha256 "$tmp/$asset")
[ "$expected" = "$actual" ] || fail "checksum mismatch for $asset (expected $expected, got $actual); not installing"
say "checksum ok"

if [ "$BASE_URL" = "$DEFAULT_BASE_URL" ] && command -v gh >/dev/null 2>&1 && gh auth status >/dev/null 2>&1; then
	gh attestation verify "$tmp/$asset" --repo "$REPO" >/dev/null 2>&1 ||
		fail "build provenance verification failed for $asset; not installing"
	say "build provenance ok"
else
	say "skipping build provenance check (needs a logged-in gh CLI)"
fi

# --- install ----------------------------------------------------------------
tar -xzf "$tmp/$asset" -C "$tmp" mitool || fail "could not extract mitool from $asset"
mkdir -p "$INSTALL_DIR" || fail "cannot create $INSTALL_DIR"
staged="$INSTALL_DIR/.mitool.install.$$"
cp "$tmp/mitool" "$staged" || fail "cannot write to $INSTALL_DIR"
chmod 0755 "$staged"
mv -f "$staged" "$INSTALL_DIR/mitool" # atomic replace on the same filesystem
bin="$INSTALL_DIR/mitool"
say "installed $("$bin" version)"
say "binary: $bin"

# --- shell completion (best effort) ------------------------------------------
bash_dir="$DATA_HOME/bash-completion/completions"
if mkdir -p "$bash_dir" 2>/dev/null && "$bin" completion bash >"$bash_dir/mitool" 2>/dev/null; then
	say "bash completion: $bash_dir/mitool"
fi
if command -v zsh >/dev/null 2>&1; then
	zsh_dir="$DATA_HOME/zsh/site-functions"
	if mkdir -p "$zsh_dir" 2>/dev/null && "$bin" completion zsh >"$zsh_dir/_mitool" 2>/dev/null; then
		say "zsh completion: $zsh_dir/_mitool (add 'fpath=($zsh_dir \$fpath)' before compinit in ~/.zshrc)"
	fi
fi

# --- PATH -------------------------------------------------------------------
case ":$PATH:" in
*":$INSTALL_DIR:"*) ;;
*)
	say "$INSTALL_DIR is not on your PATH yet."
	say "  Debian/Ubuntu's ~/.profile adds ~/.local/bin at your next login; to use it now run:"
	say "  export PATH=\"$INSTALL_DIR:\$PATH\""
	;;
esac

# --- restore (optional) -----------------------------------------------------
if [ -n "$STATE_REPO" ]; then
	# stdin is this script (curl | sh): mitool asks its questions on the
	# terminal instead.
	if ! (: </dev/tty) 2>/dev/null; then
		fail "installed, but there is no terminal to ask on; run: $bin bootstrap $STATE_REPO"
	fi
	say "restoring this machine from $STATE_REPO"
	PATH="$INSTALL_DIR:$PATH"
	export PATH
	exec "$bin" bootstrap "$STATE_REPO" </dev/tty
fi
