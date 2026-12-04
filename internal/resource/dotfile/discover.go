package dotfile

import (
	"os"
	"strings"

	"github.com/FatPandaC8/mitool/internal/secret"
	"github.com/FatPandaC8/mitool/internal/state"
)

// Known lists configuration people usually want back after a reinstall.
// capture proposes the ones that exist here and are not managed yet.
var Known = []string{
	// shell and terminal
	"~/.bashrc", "~/.bash_aliases", "~/.profile", "~/.zshrc", "~/.inputrc",
	"~/.tmux.conf", "~/.config/tmux", "~/.config/starship.toml", "~/.config/fish",
	"~/.config/alacritty", "~/.config/kitty", "~/.config/wezterm",
	// git and ssh (config only; keys are never proposed)
	"~/.gitconfig", "~/.config/git", "~/.ssh/config",
	// editors
	"~/.vimrc", "~/.config/nvim", "~/.config/helix",
	"~/.config/Code/User/settings.json", "~/.config/Code/User/keybindings.json", "~/.config/Code/User/snippets",
	// input method
	"~/.config/fcitx5",
	// X / lightweight desktops
	"~/.Xresources", "~/.xinitrc", "~/.xprofile", "~/.config/openbox", "~/.config/tint2",
	"~/.config/i3", "~/.config/i3status", "~/.config/rofi", "~/.config/picom", "~/.config/picom.conf",
	"~/.config/dunst", "~/.config/btop",
	// KDE (panel layout is not included: it is machine-specific)
	"~/.config/kdeglobals", "~/.config/kwinrc", "~/.config/kglobalshortcutsrc",
	"~/.config/konsolerc", "~/.local/share/konsole", "~/.config/dolphinrc",
}

// Discover returns Known paths that exist as regular files or directories,
// are not managed (nor inside a managed directory), not ignored and not
// credential paths.
func Discover(st *state.State, home string, ignored []string) []string {
	skip := map[string]bool{}
	for _, p := range ignored {
		skip[p] = true
	}
	var managed []string
	for _, d := range st.Dotfiles() {
		managed = append(managed, d.Path)
	}
	var out []string
	for _, p := range Known {
		if skip[p] || within(p, managed) || secret.Denied(strings.TrimPrefix(p, "~/")) != "" {
			continue
		}
		fi, err := os.Lstat(Target(home, p))
		if err != nil || (!fi.Mode().IsRegular() && !fi.IsDir()) {
			continue // missing, or already a symlink (managed by something)
		}
		out = append(out, p)
	}
	return out
}

func within(p string, managed []string) bool {
	for _, m := range managed {
		if p == m || strings.HasPrefix(p, m+"/") || strings.HasPrefix(m, p+"/") {
			return true
		}
	}
	return false
}
