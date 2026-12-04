#!/bin/sh
# End-to-end test of scripts/install.sh and `mitool uninstall` in a clean
# debian:stable container. Needs docker and a GoReleaser dist/ directory.
#
#   test/e2e/install.sh dist/
set -eu

dist=$(cd "${1:?usage: $0 <goreleaser dist dir>}" && pwd)
root=$(cd "$(dirname "$0")/../.." && pwd)
srv=$(mktemp -d)
port=18765
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$srv"' EXIT

mkdir -p "$srv/latest/download" "$srv/bad/latest/download"
cp "$dist"/mitool_linux_*.tar.gz "$dist/checksums.txt" "$srv/latest/download/"
cp "$dist"/mitool_linux_*.tar.gz "$srv/bad/latest/download/"
# Flip the first hex digit of every hash (always a change, unlike forcing a
# fixed digit, which is a no-op for hashes that already start with it).
awk '{ c = substr($1, 1, 1); print (c == "0" ? "1" : "0") substr($1, 2) "  " $2 }' \
	"$dist/checksums.txt" >"$srv/bad/latest/download/checksums.txt"
(cd "$srv" && exec python3 -m http.server "$port" --bind 127.0.0.1) >/dev/null 2>&1 &
pid=$!
sleep 1

for tool in wget curl; do
	echo "### installer with $tool only"
	docker run --rm --network host -e TOOL="$tool" -e PORT="$port" -v "$root/scripts:/inst:ro" debian:stable sh -euc '
		apt-get update -qq >/dev/null
		apt-get install -y -qq "$TOOL" ca-certificates >/dev/null 2>&1
		useradd -m u
		base="http://127.0.0.1:$PORT"
		su u -c "MITOOL_BASE_URL=$base sh /inst/install.sh"
		su u -c "~/.local/bin/mitool version"
		su u -c "cp ~/.local/bin/mitool /tmp/before"
		if su u -c "MITOOL_BASE_URL=$base/bad sh /inst/install.sh"; then
			echo "FAIL: installed despite a bad checksum"; exit 1
		fi
		su u -c "cmp ~/.local/bin/mitool /tmp/before"
		# One-liner restore: the installer hands over to bootstrap, which on
		# a Debian without sudo (root password set at install) says how to fix it.
		su u -c "script -qec \"MITOOL_BASE_URL=$base sh /inst/install.sh me/state\" /dev/null </dev/null" >/tmp/r.log 2>&1 || true
		grep -q "restoring this machine from me/state" /tmp/r.log || { cat /tmp/r.log; echo "FAIL: no bootstrap"; exit 1; }
		grep -q "sudo is not installed" /tmp/r.log || { cat /tmp/r.log; echo "FAIL: no sudo hint"; exit 1; }
		su u -c "mkdir -p ~/mitool-state && echo keep >~/mitool-state/marker"
		su u -c "printf \"y\n\" | script -qec \"~/.local/bin/mitool uninstall\" /dev/null"
		test ! -e /home/u/.local/bin/mitool || { echo "FAIL: binary still there"; exit 1; }
		test -f /home/u/mitool-state/marker || { echo "FAIL: uninstall touched the state repo"; exit 1; }
		echo "PASS ($TOOL)"
	'
done
