#!/bin/sh
# End-to-end test of the restore path: a state repo made with mitool on
# "machine A" is restored with `mitool bootstrap` on a clean debian:stable
# ("machine B": a regular user with sudo, no git). Then: a second apply does
# nothing, doctor is clean, and a drifted dotfile is reported.
#
# Needs docker, git and go on the host and network access in the container
# (apt). Run from anywhere:
#
#   test/e2e/restore.sh
set -eu

root=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "### build"
(cd "$root" && CGO_ENABLED=0 go build -o "$tmp/mitool" ./cmd/mitool)

echo "### machine A: make the state repo"
a="$tmp/a"
mkdir -p "$a/.config/app"
printf 'alias ll="ls -l"\nexport FROM_STATE=1\n' >"$a/.bashrc"
printf 'colour = blue\n' >"$a/.config/app/settings.conf"
# Machine A's own environment: CI runners set XDG_CONFIG_HOME to the real ~.
ma() { env -u XDG_CONFIG_HOME -u XDG_STATE_HOME -u XDG_DATA_HOME -u XDG_CACHE_HOME HOME="$a" "$tmp/mitool" "$@" </dev/null; }
ma init
ma dotfiles add "$a/.bashrc" "$a/.config/app"
cat >>"$a/mitool-state/groups/main.yaml" <<'EOF'
apt:
  packages: [tree, jq]
scripts:
  - name: hello
    covers: [~/.local/bin/hello]
    check: test -x "$HOME/.local/bin/hello"
    apply: |
      mkdir -p "$HOME/.local/bin"
      printf '#!/bin/sh\necho "hello from %s"\n' "$MITOOL_STATE" >"$HOME/.local/bin/hello"
      chmod +x "$HOME/.local/bin/hello"
EOF
git -C "$a/mitool-state" add -A
git -C "$a/mitool-state" -c user.name=e2e -c user.email=e2e@example.org commit -qm state
git clone -q --bare "$a/mitool-state" "$tmp/state.git"

echo "### machine B: bootstrap on a clean debian:stable"
docker run --rm -v "$tmp:/fixture:ro" debian:stable sh -euc '
	apt-get update -qq >/dev/null
	apt-get install -y -qq sudo >/dev/null 2>&1
	useradd -m -s /bin/bash u
	echo "u ALL=(ALL) NOPASSWD: ALL" >/etc/sudoers.d/u
	install -m 0755 /fixture/mitool /usr/local/bin/mitool
	cp -r /fixture/state.git /srv/state.git && chown -R u /srv/state.git
	command -v git && { echo "FAIL: git must not be preinstalled"; exit 1; }

	cat >/tmp/b.sh <<"EOF"
set -eu
cd ~
fail() { echo "FAIL: $*"; exit 1; }
skel=$(cat ~/.bashrc)

# answer LOG PROMPT...: feed a pty (as a person would run it), typing "y"
# when each prompt appears. Answers typed ahead would be eaten by sudo/apt.
answer() {
	log=$1; shift
	rm -f /tmp/in && mkfifo /tmp/in && : >"$log"
	(
		exec 3>/tmp/in
		for p in "$@"; do
			n=0
			until grep -q "$p" "$log"; do
				n=$((n + 1)); [ $n -lt 1800 ] || exit 1; sleep 0.5
			done
			echo y >&3
		done
		sleep 5
	) &
}
answer /tmp/bootstrap.log "Install it now" "Apply [0-9]* change"
script -qfec "mitool bootstrap /srv/state.git" /dev/null </tmp/in >/tmp/bootstrap.log
cat /tmp/bootstrap.log
grep -q "done: " /tmp/bootstrap.log || fail "bootstrap did not finish"

[ -L ~/.bashrc ] || fail "~/.bashrc is not a symlink"
[ "$(readlink ~/.bashrc)" = "$HOME/mitool-state/dotfiles/.bashrc" ] || fail "~/.bashrc -> $(readlink ~/.bashrc)"
grep -q FROM_STATE ~/.bashrc || fail "~/.bashrc content"
[ "$(cat ~/.config/app/settings.conf)" = "colour = blue" ] || fail "~/.config/app"
saved=$(find ~/.local/state/mitool/backup -name .bashrc -type f)
[ -n "$saved" ] && [ "$(cat "$saved")" = "$skel" ] || fail "the default ~/.bashrc was not backed up"
dpkg-query -W -f="\${Status}\n" tree jq | grep -c "ok installed" | grep -qx 2 || fail "apt packages"
[ "$(~/.local/bin/hello)" = "hello from $HOME/mitool-state" ] || fail "script"
[ "$(stat -c %a ~/mitool-state)" = 700 ] || fail "state repo mode"

echo "--- plan / apply again"
mitool plan | tee /tmp/plan.log
grep -q "nothing to do" /tmp/plan.log || fail "second plan is not empty"
script -qec "mitool apply" /dev/null </dev/null | grep -q "nothing to do" || fail "second apply did something"

echo "--- doctor"
mitool doctor || fail "doctor exit $?"

echo "--- capture: covered and own programs are not proposed"
mitool capture </dev/null >/tmp/capture.log || true
cat /tmp/capture.log
if grep -E "^program .*(hello|mitool)" /tmp/capture.log; then fail "capture proposes a covered program or mitool itself"; fi

echo "--- drift"
cp --remove-destination "$(readlink -f ~/.bashrc)" ~/.bashrc
set +e
mitool doctor >/tmp/doctor.log
code=$?
set -e
cat /tmp/doctor.log
[ "$code" = 2 ] || fail "doctor exit $code on drift, want 2"
grep -q "drift.*\.bashrc" /tmp/doctor.log || fail "drift not reported"
echo "restore e2e: ok"
EOF
	su u -c "sh /tmp/b.sh"
'
