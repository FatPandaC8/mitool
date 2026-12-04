# The state repo format

`mitool init` creates the state repo (default `~/mitool-state`, mode 0700):

```
mitool-state/
├── mitool.yaml          # layout version
├── groups/              # what to restore, one file per purpose
│   ├── main.yaml
│   └── mitool.yaml      # mitool's own config
├── apt-keys/            # signing keys of third-party apt repositories
├── ignore.yaml          # what capture should not ask about again
├── dotfiles/            # dotfile contents, at their path relative to ~
│   ├── .bashrc
│   └── .config/fcitx5/
└── README.md
```

Push it to a **private** git remote. `mitool doctor` warns when the remote
is public (checked through `gh` when installed), when changes are not
committed and when commits are not pushed.

## mitool.yaml

```yaml
version: 1
```

A mitool that does not know the version refuses the repo instead of
guessing.

## groups/*.yaml

A group is a file name (`[a-z0-9][a-z0-9_-]*`) for a set of things that
belong together: `main`, `desktop`, `dev`. mitool edits these files
through the YAML tree, so your comments and ordering are kept; you may also
edit them by hand. Unknown keys are an error (typos are caught, not
ignored), and the same item in two groups is an error.

```yaml
# groups/desktop.yaml
dotfiles:
  - path: ~/.config/fcitx5      # Vietnamese input
  - path: ~/.config/kwinrc
```

### dotfiles

Each entry is a file or directory under `~`, written `~/...`. Its content
lives in `dotfiles/<same path>` and the original location is a symlink to
it. On another machine `apply` creates the symlinks.

| On this machine | doctor | apply |
|---|---|---|
| symlink into the repo | ok | nothing |
| nothing | drift | create the symlink |
| symlink elsewhere | drift | move it to the backup, link |
| regular file identical to the repo | drift | move it to the backup, link |
| regular file that differs (an app rewrote it) | drift | move it to the backup, link — or keep it: `mitool dotfiles add` again |
| repo copy missing | FAIL | nothing (restore it from git, or `dotfiles rm`) |

Not allowed: paths outside `~`, the state repo itself, directories that are
git repositories, special files (sockets, fifos), and credential paths
(private SSH keys, `~/.gnupg`, `~/.password-store`, keyrings,
`~/.config/gh/hosts.yml`, `~/.docker/config.json`, `~/.aws`, `~/.kube`,
`.netrc`, `.git-credentials`, `.env*`, `*.pem`, `*.key`, `*.kdbx`, browser
profiles). A directory containing any of them is refused as a whole.

### apt

```yaml
# groups/dev.yaml
apt:
  repos:
    - name: docker
      uris: ['https://download.docker.com/linux/debian']
      suites: ['{codename}']
      components: [stable]
      architectures: [amd64]
      key: apt-keys/docker.asc
  packages:
    - ripgrep
    - docker-ce
```

`repos` are third-party repositories (the distribution's own archives are
set up by the installer and left alone). apply writes each as
`/etc/apt/sources.list.d/<name>.sources` (deb822) with its key installed as
`/etc/apt/keyrings/<name>.asc|.gpg`. The key file lives in the state repo, so
a restore never trusts whatever a URL serves that day.

`{codename}` in `suites` becomes `VERSION_CODENAME` from `/etc/os-release`
on the machine being restored (`resolute` on Ubuntu 26.04, `trixie` on
Debian 13). capture writes it for you. A URL itself may still be
distribution-specific (`/linux/ubuntu` vs `/linux/debian`); capture warns
about that, and you edit the URL.

A repository counts as present when any source on the machine serves the
same URI and suites with the same key content, wherever the file and key
live; apply then leaves it alone. If another file serves it with a
different key, apply refuses (apt rejects two Signed-By values for one URI)
and doctor tells you which file.

`packages` are installed with one `apt-get install` (after `apt-get update`,
and after `ca-certificates` when an https repository is being added). A
package no configured repository provides is reported and the others are
installed anyway; if the batch fails, packages are retried one by one to
name the culprit. apply never removes packages.

### scripts

The escape hatch for what apt cannot install: `.deb` downloads, install
scripts, tarballs.

```yaml
# groups/desktop.yaml
scripts:
  - name: obsidian
    covers: [obsidian]          # what it installs: capture stops asking about these
    check: dpkg-query -W -f='${Status}' obsidian 2>/dev/null | grep -q 'ok installed'
    apply: |
      curl -fsSLo /tmp/obsidian.deb https://github.com/obsidianmd/obsidian-releases/releases/download/v1.8.10/obsidian_1.8.10_amd64.deb
      sudo apt-get install -y /tmp/obsidian.deb
  - name: ollama
    covers: [/usr/local/bin/ollama]
    check: command -v ollama
    apply: curl -fsSL https://ollama.com/install.sh | sh
```

- `check` decides whether the script is needed: exit 0 means done. It runs
  on every `doctor` and `plan`, so it must be quick (30 s limit) and change
  nothing.
- `apply` runs only when `check` fails, then `check` runs again: if it still
  fails, apply reports the script as failed.
- Both run as your user with `bash -eo pipefail -c`, in the state repo
  directory, with `MITOOL_STATE` set to its path. Use `sudo` inside the
  script for what needs root.
- Scripts run last, after apt and dotfiles, in file order.
- `covers` is optional. It lists the package names and program paths (as
  capture shows them, e.g. `~/.local/bin/gh`) the script installs.

`mitool capture` writes a stub when you answer `s`: the check is filled in,
the apply part fails with a reminder until you edit it.

### github

```yaml
# groups/main.yaml
github:
  - name: personal
    user: FatPandaC8              # GitHub login
    email: me@users.noreply.github.com
    key: ~/.ssh/id_ed25519        # optional: keep using an existing key
    default: true
  - name: work
    user: me-at-work
    email: me@work.example
    author: Me At Work            # optional commit author name (default: the login)
    dirs: [~/work]                # repositories under ~/work use this account
```

For each account apply:

1. generates the key when it is missing (`ssh-keygen -t ed25519`, no
   passphrase; default path `~/.ssh/id_ed25519_mitool_<name>`; add one later
   with `ssh-keygen -p -f <key>`). Keys never go into the state repo;
2. checks whether GitHub lists the public key for `user` (the public
   `https://github.com/<user>.keys`) and, if not, adds it with
   `gh ssh-key add`, using the token of `gh` logged in as that user
   (`gh auth login`, scope `admin:public_key`). Without that, it shows the
   key and waits while you paste it at https://github.com/settings/ssh/new
   (Enter when saved, `s` to skip). Either way it then logs in once with
   `ssh -T` to check the key belongs to `user` (this also records GitHub's
   host key in `~/.ssh/known_hosts`);
3. writes one managed block at the top of `~/.ssh/config`
   (`# BEGIN MITOOL github` … `# END MITOOL github`). Every account gets
   `Host github-<name>`; the default account is also `Host github.com`;
4. sets the git identity: the default account's with `git config --global`;
   an account with `dirs` gets `~/.config/mitool/git/<name>.gitconfig`
   (`[user]` plus `url."git@github-<name>:".insteadOf git@github.com:`) and an
   `includeIf "gitdir:<dir>/"` line in the global git config.

With a single account it is the default (unless it has `dirs`). An account
that is neither default nor has `dirs` is used per repository:
`mitool github use <name>` sets the repository's identity and points its
`origin` at `github-<name>`.

The ssh config and git config are backed up before apply edits them; if
they are managed dotfiles the edit goes into the state repo copy (commit
it).

## ignore.yaml

```yaml
apt:
  packages: [acpi]
  repos: [google-chrome]
dotfiles: [~/.profile]
binaries: [~/.local/bin/uv, /opt/containerd]
```

Written by `mitool capture` when you answer "ignore"; edit freely.
