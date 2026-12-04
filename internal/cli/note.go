package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/note"
	"github.com/FatPandaC8/mitool/internal/sys"
	"github.com/FatPandaC8/mitool/internal/ui"
)

func newNoteCmd(app *App) *cobra.Command {
	var folder, name string
	cmd := &cobra.Command{
		Use:   "note [CONTENT...]",
		Short: "Write a quick note into your Obsidian vault",
		Long: `Write a note into your Obsidian vault. You choose the folder, the name and
the content: give them as -d/-n and arguments, or mitool asks for what is
missing and opens $EDITOR for the content. Content can also be piped:

  mitool note -d Inbox -n "call bank" "before Friday"
  mitool note -d Projects/mitool              # asks the name, opens $EDITOR
  git log -1 | mitool note -d Dev -n "last commit"

A note is never overwritten: if it exists, mitool asks before appending to
it. A missing folder is created only after asking. Folders and names are
kept inside the vault (no "..", no hidden folders, no symlinks out).

The vault is note.vault in mitool's config; the first run offers the vaults
Obsidian knows about and asks before saving your choice.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := noteVault(app, true)
			if err != nil {
				return err
			}
			return writeNote(cmd.Context(), app, v, cmd.Flags().Changed("folder"), folder, cmd.Flags().Changed("name"), name, args)
		},
	}
	cmd.Flags().StringVarP(&folder, "folder", "d", "", "folder inside the vault (\"\" or / for the vault root)")
	cmd.Flags().StringVarP(&name, "name", "n", "", "note name (without .md)")
	_ = cmd.RegisterFlagCompletionFunc("folder", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		v, err := noteVault(app, false)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return v.Folders(), cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("name", func(c *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		v, err := noteVault(app, false)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		d, _ := c.Flags().GetString("folder")
		d, err = note.CleanFolder(d)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var names []string
		entries, _ := os.ReadDir(filepath.Join(v.Root, d))
		for _, e := range entries {
			if n, ok := strings.CutSuffix(e.Name(), ".md"); ok && !e.IsDir() {
				names = append(names, n)
			}
		}
		return names, cobra.ShellCompDirectiveNoFileComp
	})
	cmd.AddCommand(newNoteSearchCmd(app))
	return cmd
}

// noteVault returns the configured vault. With setup, a missing setting is
// resolved interactively (and saved only if the user agrees).
func noteVault(app *App, setup bool) (note.Vault, error) {
	cfg, err := app.Config()
	if err != nil {
		return note.Vault{}, err
	}
	if cfg.Note.Vault != "" {
		return note.Open(app.Expand(cfg.Note.Vault))
	}
	cfgPath := config.Contract(app.Paths.ConfigFile, app.Paths.Home)
	detected := note.DetectVaults(app.Paths.Home)
	if !setup || !app.UI.Interactive() {
		hint := ""
		if len(detected) > 0 {
			hint = fmt.Sprintf(" (Obsidian knows %s)", config.Contract(detected[0], app.Paths.Home))
		}
		return note.Vault{}, fmt.Errorf("no vault configured: set note.vault in %s%s, or run `mitool note` in a terminal", cfgPath, hint)
	}

	path := ""
	if len(detected) > 0 {
		app.UI.Infof("No vault configured yet. Vaults Obsidian knows about:")
		choices := make([]ui.Choice, 0, len(detected)+1)
		for i, d := range detected {
			key := fmt.Sprint(i + 1)
			app.UI.Infof("  %s) %s", key, config.Contract(d, app.Paths.Home))
			choices = append(choices, ui.Choice{Key: key, Label: key})
		}
		choices = append(choices, ui.Choice{Key: "o", Label: "other"})
		k, err := app.UI.Choose("Use which vault?", choices, "1")
		if err != nil {
			return note.Vault{}, err
		}
		if k != "o" {
			i, _ := strconv.Atoi(k)
			path = detected[i-1]
		}
	}
	if path == "" {
		p, err := app.UI.Ask("Path of your Obsidian vault", "")
		if err != nil {
			return note.Vault{}, err
		}
		if p == "" {
			return note.Vault{}, ui.ErrAborted
		}
		path = app.Expand(p)
	}
	v, err := note.Open(path)
	if err != nil {
		return note.Vault{}, err
	}
	ok, err := app.UI.Confirm(fmt.Sprintf("Save note.vault = %s in %s?", config.Contract(v.Root, app.Paths.Home), cfgPath))
	if err != nil {
		return note.Vault{}, err
	}
	if ok {
		cfg.Note.Vault = config.Contract(v.Root, app.Paths.Home)
		if err := config.Save(app.Paths.ConfigFile, cfg); err != nil {
			return note.Vault{}, err
		}
	}
	return v, nil
}

func writeNote(ctx context.Context, app *App, v note.Vault, haveFolder bool, folder string, haveName bool, name string, args []string) error {
	interactive := app.UI.Interactive()
	content := strings.Join(args, " ")
	if content == "" && !interactive {
		in, err := app.UI.ReadAll()
		if err != nil {
			return err
		}
		content = in
	}
	if !interactive && (!haveFolder || !haveName) {
		return errors.New("without a terminal, give the folder and name: mitool note -d FOLDER -n NAME")
	}

	if !haveFolder {
		if top := topFolders(v); len(top) > 0 {
			app.UI.Infof("Folders: %s", strings.Join(top, ", "))
		}
		f, err := app.UI.Ask("Folder (empty = vault root)", "")
		if err != nil {
			return err
		}
		folder = f
	}
	if !haveName {
		n, err := app.UI.Ask("Name", time.Now().Format("2006-01-02 1504"))
		if err != nil {
			return err
		}
		name = n
	}
	t, err := v.Resolve(folder, name)
	if err != nil {
		return err
	}
	if t.Name != strings.TrimSuffix(strings.TrimSpace(name), ".md") {
		app.UI.Infof("name changed to %q (characters Obsidian does not allow in file names were removed)", t.Name)
	}

	dirExists, noteExists := t.Exists()
	if !dirExists {
		if err := app.confirm(fmt.Sprintf("Folder %s does not exist. Create it?", t.Folder)); err != nil {
			return err
		}
	}
	if noteExists {
		if err := app.confirm(fmt.Sprintf("%s already exists. Append to it?", t.Rel())); err != nil {
			return err
		}
	}

	if strings.TrimSpace(content) == "" {
		if !interactive {
			return errors.New("no content: pass it as arguments or pipe it in")
		}
		c, err := editContent(ctx, app, t)
		if err != nil {
			return err
		}
		content = c
	}
	if strings.TrimSpace(content) == "" {
		app.UI.Infof("empty note, nothing written")
		return nil
	}

	if noteExists {
		if err := note.Append(t, content); err != nil {
			return err
		}
		app.UI.Printf("appended to %s\n", t.Rel())
		return nil
	}
	if err := note.Create(t, content, !dirExists); err != nil {
		return err
	}
	app.UI.Printf("saved %s\n", t.Rel())
	return nil
}

func topFolders(v note.Vault) []string {
	var out []string
	for _, f := range v.Folders() {
		if !strings.Contains(f, string(filepath.Separator)) {
			out = append(out, f)
		}
	}
	if len(out) > 12 {
		out = append(out[:12], "…")
	}
	return out
}

// editorCommand picks $VISUAL, $EDITOR, then nano or vi.
func editorCommand(r sys.Runner) ([]string, error) {
	for _, env := range []string{"VISUAL", "EDITOR"} {
		if f := strings.Fields(os.Getenv(env)); len(f) > 0 {
			return f, nil
		}
	}
	for _, e := range []string{"nano", "vi"} {
		if sys.Has(r, e) {
			return []string{e}, nil
		}
	}
	return nil, errors.New("no editor found: set $EDITOR, or pass the content as arguments")
}

func editContent(ctx context.Context, app *App, t note.Target) (string, error) {
	ed, err := editorCommand(app.Sys)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "mitool-note-*.md")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if err := f.Close(); err != nil {
		return "", err
	}
	app.UI.Infof("opening %s for %s (save and quit when done; leave it empty to cancel)", ed[0], t.Rel())
	if _, err := app.Sys.Run(ctx, sys.Cmd{Name: ed[0], Args: append(ed[1:], tmp), Interactive: true}); err != nil {
		return "", fmt.Errorf("editor: %w", err)
	}
	data, err := os.ReadFile(tmp)
	return string(data), err
}

func newNoteSearchCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "search <QUERY...>",
		Short: "Find notes by name or content (case-insensitive)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := noteVault(app, true)
			if err != nil {
				return err
			}
			ms, err := v.Search(cmd.Context(), app.Sys, strings.Join(args, " "))
			if err != nil {
				return err
			}
			if len(ms) == 0 {
				app.UI.Infof("no notes match %q", strings.Join(args, " "))
				return nil
			}
			for _, m := range ms {
				if m.Line == 0 {
					app.UI.Printf("%s\n", m.Rel)
					continue
				}
				app.UI.Printf("%s:%d: %s\n", m.Rel, m.Line, truncateName(strings.TrimSpace(m.Text), 160))
			}
			return nil
		},
	}
}
