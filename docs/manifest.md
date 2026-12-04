# The state repo format

`mitool init` creates the state repo (default `~/mitool-state`, mode 0700):

```
mitool-state/
├── mitool.yaml          # layout version
├── groups/              # what to restore, one file per purpose
│   ├── main.yaml
│   └── mitool.yaml      # mitool's own config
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

Coming in later versions: `apt` (packages and third-party repositories),
`scripts`, `github`.
