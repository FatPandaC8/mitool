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

Then record installed software:

```sh
mitool capture        # asks per repository/package: add, ignore, later
```

capture proposes third-party apt repositories and manually installed
packages, minus what the installer put there (from
`/var/log/installer/initial-status.gz`), bootloader/kernel/library noise and
anything in `ignore.yaml`. Packages installed from a `.deb` file can only be
ignored or left for later: apt cannot install them on another machine.
Without a terminal, capture just lists what it found (exit 2 if anything).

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
curl -fsSL https://raw.githubusercontent.com/FatPandaC8/mitool/main/scripts/install.sh | sh
mitool bootstrap git@github.com:you/mitool-state.git
```

`bootstrap` installs git if needed (after asking), clones the repo to
`~/mitool-state` (or `--path`), and runs `apply`. Files that already exist
on the fresh system (the default `~/.bashrc`, say) are moved to
`~/.local/state/mitool/backup/<time>/` before being replaced.

Cloning over SSH needs a key GitHub knows; on a fresh machine clone over
HTTPS instead (`https://github.com/you/mitool-state.git`), which asks for a
token for a private repository.

## Undo

Nothing mitool replaces is deleted:

- `~/.local/state/mitool/backup/<time>/` holds every replaced file, at its
  path relative to `~`;
- `~/.local/state/mitool/journal.log` lists every change with its time;
- the state repo's git history has every version of every dotfile.

`mitool dotfiles rm <path>` stops managing a file and turns the symlink back
into a regular file.
