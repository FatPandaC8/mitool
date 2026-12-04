# Workflows

## First setup on the current machine

```sh
mitool init --remote git@github.com:you/mitool-state.git   # a PRIVATE repo
mitool dotfiles add ~/.bashrc ~/.gitconfig ~/.config/fcitx5
mitool doctor                     # shows what is not committed/pushed
git -C ~/mitool-state add -A
git -C ~/mitool-state commit -m "dotfiles"
git -C ~/mitool-state push -u origin main
```

Then record the rest of the machine:

```sh
mitool capture        # asks per item: add, script, ignore, later
```

capture proposes:

- third-party apt repositories and manually installed packages, minus what
  the installer put there (from `/var/log/installer/initial-status.gz`) and
  bootloader/kernel/library noise;
- programs installed outside apt: `~/.local/bin`, `~/go/bin`,
  `~/.cargo/bin`, `/usr/local/bin`, `/opt` (grouped by origin, e.g. all pip
  scripts in `~/.local/bin` as one item);
- common dotfiles that exist but are not managed yet (shell, git, tmux,
  editors, fcitx5, Openbox, KDE…).

Answers: `a` add to the group (`-g`, default `main`), `s` add a script stub
(for `.deb` packages and downloaded programs, which apt cannot reinstall),
`i` ignore from now on, `l` ask again next time, `A`/`I` add/ignore all the
remaining items, `q` stop. A script stub fails on apply until you write its
install commands in `groups/<group>.yaml` (see [manifest.md](manifest.md#scripts)).

Anything in `ignore.yaml` or listed under a script's `covers` is not
proposed again. Without a terminal, capture just lists what it found (exit 2
if anything).

`init` is safe to run again. It moves `~/.config/mitool/config.yaml` into
the repo (group `mitool`) so a restore brings mitool's settings back too.

## Day to day

```sh
mitool doctor        # exit 0 fine, 2 drift, 1 broken
mitool plan          # what apply would change; changes nothing
mitool capture       # record newly installed software
mitool apply         # shows the plan, asks once, then changes things
```

Some programs save their settings by writing a new file and renaming it
over the old one, which replaces the symlink with a regular file. doctor
reports this as drift with both ways out:

- keep this machine's version: `mitool dotfiles add <path>` (asks; the
  repo's version goes to the backup)
- keep the repo's version: `mitool apply` (this machine's goes to the
  backup)

## After a reinstall

```sh
curl -fsSL https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh -s -- you/mitool-state
```

That installs mitool and runs `mitool bootstrap you/mitool-state` (short for
`https://github.com/you/mitool-state.git`). The two steps can also be run
separately: install, then `mitool bootstrap <url>`.

Before anything needs root, bootstrap checks sudo: a Debian installed with a
root password has no sudo for your user, and mitool prints the fix
(`su -c 'apt-get install -y sudo && adduser <you> sudo'`, then log in again).

`bootstrap` installs git if needed (after asking), clones the repo to
`~/mitool-state` (or `--path`), and runs `apply`. Files that already exist
on the fresh system (the default `~/.bashrc`, say) are moved to
`~/.local/state/mitool/backup/<time>/` before being replaced.

A private GitHub repository (or an ssh alias such as
`git@github-personal:you/mitool-state.git`, which a fresh machine does not
have yet) needs no login beforehand: bootstrap creates `~/.ssh/id_ed25519`
(after asking), shows its public key, waits while you add it at
https://github.com/settings/ssh/new, checks it with `ssh -T`, and clones
over SSH. An alias URL is kept as the clone's `origin`; apply writes the
alias.

If the state repo has `github:` accounts, apply makes a new key for each
account whose key is not on this machine and adds it to GitHub: through
`gh` when it is logged in as that account, otherwise by showing the key and
waiting (Enter once it is saved, `s` to skip until the next apply), then
checking it with `ssh -T`. Record your main account with
`--key ~/.ssh/id_ed25519` and the key bootstrap made is the one apply uses.
The previous machine's keys stay on GitHub until you delete them there.

## GitHub accounts

```sh
mitool github add personal --user you --email you@users.noreply.github.com --key ~/.ssh/id_ed25519
mitool github add work --user you-at-work --email you@work.example --dir ~/work
mitool plan && mitool apply
```

Every account is reachable at `git@github-<name>:owner/repo` (the default
one at `git@github.com:` too), so `git clone git@github-work:acme/x.git`
picks the work key. Repositories under `~/work` also commit as the work
account and push through its key (git rewrites `git@github.com:` to
`git@github-work:` there).
Elsewhere, `mitool github use work` inside a repository switches just that
one. See [manifest.md](manifest.md#github) for what apply writes.

mitool before 0.8 kept accounts in `~/.config/mitool/accounts.yaml`; doctor
points at it until the accounts are added to the state repo and the file is
deleted.

## Undo

Nothing mitool replaces is deleted:

- `~/.local/state/mitool/backup/<time>/` holds every replaced file, at its
  path relative to `~`;
- `~/.local/state/mitool/journal.log` lists every change with its time;
- the state repo's git history has every version of every dotfile.

`mitool dotfiles rm <path>` stops managing a file and turns the symlink back
into a regular file.
