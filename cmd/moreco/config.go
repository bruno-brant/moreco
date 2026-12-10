package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/term"
	"gopkg.in/yaml.v3"

	"github.com/bruno-brant/moreco/internal/gitx"
	"github.com/bruno-brant/moreco/internal/manifest"
	"github.com/bruno-brant/moreco/internal/repoid"
	"github.com/bruno-brant/moreco/internal/store"
)

// settings are the parts of a project's manifest entry that `moreco config`
// shows and edits.
type settings struct {
	Include []string `yaml:"include"`
	Exclude []string `yaml:"exclude"`
}

func settingsOf(r *manifest.Repo) settings {
	return settings{Include: r.Include, Exclude: r.Exclude}
}

func (s settings) equal(o settings) bool {
	return slices.Equal(s.Include, o.Include) && slices.Equal(s.Exclude, o.Exclude)
}

const settingsHelp = `#
# include: the files moreco syncs, as patterns relative to the repository
#   root. "**" matches any number of folders; "*" and "?" match within one
#   name: "**/.vscode/launch.json", "apps/*/.vscode/*.json".
# exclude: files or folders never synced, even when included: "legacy",
#   "**/.vscode/settings.json". A folder excludes everything inside it.
#
# Folders of dependencies, build output and caches (node_modules, vendor,
# .venv, Rust's target, ...) and files the project's own git tracks are
# never searched, unless an include pattern spells the folder's name, as in
# "tools/vendor/.vscode/launch.json".
#
# Files in the store that these settings leave out are removed from it on
# the next "moreco push".
`

// renderSettings formats a project's settings as YAML, under a comment
// naming the project; with help, also a comment explaining them.
func renderSettings(r *manifest.Repo, help bool) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# moreco settings for store folder %q", r.Folder)
	if len(r.Remotes) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(r.Remotes, ", "))
	}
	b.WriteString("\n")
	if help {
		b.WriteString(settingsHelp)
	}
	s := settingsOf(r)
	if s.Exclude == nil {
		s.Exclude = []string{} // show the key, so it's there to fill in
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		panic(err) // a struct of string lists always marshals
	}
	b.Write(data)
	return b.Bytes()
}

// parseSettings reads edited settings back. Unknown keys are refused, so a
// typo isn't silently ignored.
func parseSettings(data []byte) (settings, error) {
	var s settings
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil && !errors.Is(err, io.EOF) {
		return s, err
	}
	r := manifest.Repo{Include: s.Include, Exclude: s.Exclude}
	if err := r.ValidatePatterns(); err != nil {
		return s, err
	}
	if len(s.Exclude) == 0 {
		s.Exclude = nil
	}
	return s, nil
}

// onlyComments reports whether data holds nothing but comments and blank
// lines: an emptied file cancels the edit.
func onlyComments(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
			return false
		}
	}
	return true
}

// loadProject syncs the store and returns it with the current repository's
// manifest entry. The caller must call unlock.
func loadProject() (s *store.Store, m *manifest.Manifest, r *manifest.Repo, unlock func(), err error) {
	id, err := repoid.Identify(".")
	if err != nil {
		return nil, nil, nil, nil, err
	}
	s, err = openStore()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	unlock, err = s.Lock()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	fail := func(err error) (*store.Store, *manifest.Manifest, *manifest.Repo, func(), error) {
		unlock()
		return nil, nil, nil, nil, err
	}
	if err := s.Sync(); err != nil {
		return fail(err)
	}
	if m, err = s.Manifest(); err != nil {
		return fail(err)
	}
	if r, _, err = m.Find(id); err != nil {
		return fail(err)
	}
	return s, m, r, unlock, nil
}

func cmdConfig(c *command, args []string, out io.Writer) error {
	fs := c.flags()
	edit := fs.Bool("edit", false, "open the settings in your editor, and save them to the store when you close it")
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	if err := noArgs(c, fs); err != nil {
		return err
	}

	_, _, r, unlock, err := loadProject()
	if err != nil {
		return err
	}
	unlock() // don't hold the store while an editor is open
	if !*edit {
		_, err := out.Write(renderSettings(r, false))
		return err
	}

	before := settingsOf(r)
	text := renderSettings(r, true)
	var after settings
	for {
		text, err = editText(text)
		if err != nil {
			return err
		}
		if onlyComments(text) {
			fmt.Fprintln(out, "empty settings: nothing changed")
			return nil
		}
		if after, err = parseSettings(text); err == nil {
			break
		}
		fmt.Fprintf(os.Stderr, "moreco config: %v\n", err)
		if !askYes("Edit again?") {
			return errors.New("settings not saved")
		}
		text = withError(text, err)
	}
	if after.equal(before) {
		fmt.Fprintln(out, "no changes")
		return nil
	}

	s, m, r, unlock, err := loadProject()
	if err != nil {
		return err
	}
	defer unlock()
	if !settingsOf(r).equal(before) {
		return fmt.Errorf("the settings changed in the store while you were editing; run `moreco config --edit` again\nyour version:\n%s", text)
	}
	r.Include, r.Exclude = after.Include, after.Exclude
	if err := s.SaveManifest(m); err != nil {
		return err
	}
	if _, err := s.CommitAndPush("Configure " + r.Folder); err != nil {
		return err
	}
	fmt.Fprintf(out, "saved the settings of %q to the store\n", r.Folder)
	return nil
}

// withError puts err at the top of the text, as comments, for another edit.
func withError(text []byte, err error) []byte {
	lines := strings.Split(string(text), "\n")
	for len(lines) > 0 && strings.HasPrefix(lines[0], "# error: ") {
		lines = lines[1:] // the previous attempt's error
	}
	var b strings.Builder
	for _, l := range strings.Split(err.Error(), "\n") {
		b.WriteString("# error: " + l + "\n")
	}
	return []byte(b.String() + strings.Join(lines, "\n"))
}

// askYes asks a yes/no question on the terminal, defaulting to yes. Without a
// terminal, the answer is no.
func askYes(question string) bool {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return false
	}
	fmt.Fprintf(os.Stderr, "%s [Y/n] ", question)
	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && answer == "" {
		return false // end of input: no
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "" || answer == "y" || answer == "yes"
}

// editText opens text in the user's editor, the one git uses (core.editor,
// $GIT_EDITOR, $VISUAL, $EDITOR), and returns what they saved.
func editText(text []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "moreco-config-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "moreco-settings.yaml")
	if err := os.WriteFile(file, text, 0o600); err != nil {
		return nil, err
	}

	editor, err := gitx.Run(".", "var", "GIT_EDITOR")
	if err != nil || editor == "" {
		return nil, fmt.Errorf("no editor configured: set $EDITOR or git's core.editor (%v)", err)
	}
	cmd, err := editorCommand(editor, file)
	if err != nil {
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("editor %q failed: %w", editor, err)
	}
	return os.ReadFile(file)
}

// editorCommand runs editor, a command line that may hold arguments (like
// "code --wait"), on file. Like git, it goes through the shell, except on
// Windows, where it's split on spaces outside double quotes.
func editorCommand(editor, file string) (*exec.Cmd, error) {
	if runtime.GOOS != "windows" {
		return exec.Command("sh", "-c", editor+` "$@"`, editor, file), nil
	}
	var args []string
	var cur strings.Builder
	quoted, started := false, false
	for _, r := range editor {
		switch {
		case r == '"':
			quoted, started = !quoted, true
		case r == ' ' && !quoted:
			if started {
				args = append(args, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if started {
		args = append(args, cur.String())
	}
	if len(args) == 0 {
		return nil, errors.New("empty editor command")
	}
	return exec.Command(args[0], append(args[1:], file)...), nil
}
