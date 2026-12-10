// Command moreco keeps per-repository editor configuration in a private git
// repository and restores it into any clone or worktree.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"github.com/bruno-brant/moreco/internal/hook"
	"github.com/bruno-brant/moreco/internal/manifest"
	"github.com/bruno-brant/moreco/internal/ops"
	"github.com/bruno-brant/moreco/internal/repoid"
	"github.com/bruno-brant/moreco/internal/store"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run runs moreco with args and returns the exit status: 0, 1 when the
// command failed, 2 when it was used wrongly.
func run(args []string, out, errOut io.Writer) int {
	err := dispatch(args, out)
	var usage *usageError
	switch {
	case err == nil, errors.Is(err, errHelpShown):
		return 0
	case err == errNoCommand:
		printUsage(errOut)
		return 2
	case errors.As(err, &usage):
		printUsageError(errOut, usage)
		return 2
	case err != errDiffFound:
		fmt.Fprintln(errOut, "moreco:", err)
	}
	return 1
}

func dispatch(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errNoCommand
	}
	name := args[0]
	switch name {
	case "-h", "--help", "-help":
		name = "help"
	case "--version", "-version":
		name = "version"
	}
	c := lookup(name)
	if c == nil {
		return &usageError{msg: fmt.Sprintf("unknown command %q", args[0])}
	}
	return c.run(c, args[1:], out)
}

func cmdInit(c *command, args []string, out io.Writer) error {
	fs := c.flags()
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	switch fs.NArg() {
	case 0:
		return c.usageErr("missing the store's git remote")
	case 1:
	default:
		return c.usageErr("expected one argument, the store's git remote")
	}
	dir, err := store.DefaultDir()
	if err != nil {
		return err
	}
	s, err := store.Init(fs.Arg(0), dir)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "store ready at %s (branch %s)\n", s.Dir, s.Branch)
	return nil
}

func openStore() (*store.Store, error) {
	dir, err := store.DefaultDir()
	if err != nil {
		return nil, err
	}
	return store.Open(dir)
}

func cmdLink(c *command, args []string, out io.Writer) error {
	fs := c.flags()
	name := fs.String("name", "", "the `name` of the store folder for this repository")
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	if err := noArgs(c, fs); err != nil {
		return err
	}
	id, err := repoid.Identify(".")
	if err != nil {
		return err
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	unlock, err := s.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.Sync(); err != nil {
		return err
	}
	m, err := s.Manifest()
	if err != nil {
		return err
	}

	folder := *name
	if folder == "" {
		existing, _, err := m.Find(id)
		switch {
		case err == nil:
			folder = existing.Folder
		case errors.Is(err, manifest.ErrNotLinked):
			folder = manifest.SuggestFolder(id)
		default:
			return err
		}
	}

	r, changed, err := m.Link(folder, id)
	if err != nil {
		return err
	}
	if !changed {
		fmt.Fprintf(out, "already linked to %q\n", r.Folder)
		return nil
	}
	if err := s.SaveManifest(m); err != nil {
		return err
	}
	if _, err := s.CommitAndPush(fmt.Sprintf("Link %s (%s)", r.Folder, strings.Join(id.Remotes, ", "))); err != nil {
		if errors.Is(err, store.ErrRemoteAhead) {
			return fmt.Errorf("%w; run the command again", err)
		}
		return err
	}
	fmt.Fprintf(out, "linked to %q\n", r.Folder)
	if ok, _, err := hook.Installed(id.Root); err == nil && !ok {
		fmt.Fprintln(out, "tip: run `moreco hook install` to restore files into new worktrees automatically")
	}
	return nil
}

func cmdInfo(c *command, args []string, out io.Writer) error {
	if err := noFlagsOrArgs(c, args, out); err != nil {
		return err
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	remote, _ := s.RemoteURL()
	head, _ := s.Head()
	fmt.Fprintf(out, "store:   %s\nremote:  %s\nbranch:  %s\ncommit:  %s\n", s.Dir, remote, s.Branch, head)

	id, err := repoid.Identify(".")
	if err != nil {
		fmt.Fprintln(out, "repo:    (not inside a git repository)")
		return nil
	}
	fmt.Fprintf(out, "repo:    %s\nremotes: %s\nroot:    %s\n", id.Root, strings.Join(id.Remotes, ", "), orNone(id.RootCommit()))

	m, err := s.Manifest()
	if err != nil {
		return err
	}
	r, kind, err := m.Find(id)
	if err != nil {
		fmt.Fprintf(out, "folder:  (%v)\n", err)
		return nil
	}
	how := "remote"
	if kind == manifest.ByRootCommit {
		how = "history; run `moreco link` to add this remote"
	}
	fmt.Fprintf(out, "folder:  %s (matched by %s)\ninclude: %s\n", r.Folder, how, strings.Join(r.Include, ", "))
	if len(r.Exclude) > 0 {
		fmt.Fprintf(out, "exclude: %s\n", strings.Join(r.Exclude, ", "))
	}
	if ok, file, err := hook.Installed(id.Root); err == nil {
		state := "not installed (run `moreco hook install`)"
		if ok {
			state = "installed in " + file
		}
		fmt.Fprintf(out, "hook:    %s\n", state)
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func session(offline bool) (*ops.Session, error) {
	s, err := openStore()
	if err != nil {
		return nil, err
	}
	return ops.Open(".", s, ops.Options{Offline: offline})
}

// noArgs refuses arguments left after the flags.
func noArgs(c *command, fs *flag.FlagSet) error {
	if fs.NArg() != 0 {
		return c.usageErr("unexpected argument %q", fs.Arg(0))
	}
	return nil
}

// noFlagsOrArgs parses args for a command that takes none, which still
// answers -h.
func noFlagsOrArgs(c *command, args []string, out io.Writer) error {
	fs := c.flags()
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	return noArgs(c, fs)
}

func printReport(out io.Writer, r *ops.Report, verb string) {
	if len(r.Actions) == 0 {
		fmt.Fprintf(out, "%s: already up to date\n", r.Folder)
		return
	}
	for _, a := range r.Actions {
		line := fmt.Sprintf("  %-9s %s", a.Kind, a.Path)
		if a.Note != "" {
			line += "  (" + a.Note + ")"
		}
		fmt.Fprintln(out, line)
	}
	fmt.Fprintf(out, "%s %s at store commit %.12s\n", verb, r.Folder, r.StoreCommit)
}

func cmdPull(c *command, args []string, out io.Writer) error {
	if err := noFlagsOrArgs(c, args, out); err != nil {
		return err
	}
	x, err := session(false)
	if err != nil {
		return err
	}
	defer x.Close()
	r, err := x.Pull()
	if err != nil {
		return err
	}
	printReport(out, r, "pulled")
	if c := r.Conflicts(); len(c) > 0 {
		return fmt.Errorf("%d file(s) in conflict: fix them, then run `moreco resolve` and `moreco push`", len(c))
	}
	return nil
}

func cmdPush(c *command, args []string, out io.Writer) error {
	fs := c.flags()
	msg := fs.String("m", "", "the store commit's `message` (default: one naming the files)")
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	if err := noArgs(c, fs); err != nil {
		return err
	}
	x, err := session(false)
	if err != nil {
		return err
	}
	defer x.Close()
	if *msg == "" {
		*msg = x.PushMessage()
	}
	r, err := x.Push(*msg)
	if err != nil {
		return err
	}
	printReport(out, r, "pushed")
	return nil
}

func cmdStatus(c *command, args []string, out io.Writer) error {
	if err := noFlagsOrArgs(c, args, out); err != nil {
		return err
	}
	x, err := session(false)
	if err != nil {
		return err
	}
	defer x.Close()
	st, err := x.Status()
	if err != nil {
		return err
	}
	synced := "never synced"
	if st.StoreCommit != "" {
		synced = fmt.Sprintf("last synced at %.12s", st.StoreCommit)
	}
	fmt.Fprintf(out, "folder %s, %s\n", st.Folder, synced)
	if st.Behind {
		fmt.Fprintln(out, "the store has changes for this project: run `moreco pull`")
	}
	if len(st.Files) == 0 {
		fmt.Fprintln(out, "no changes")
		return nil
	}
	fmt.Fprintln(out, "(first column: this worktree, second: the store; relative to the last sync)")
	for _, f := range st.Files {
		code := string([]byte{byte(f.Local), byte(f.Store)})
		note := ""
		switch {
		case f.Conflict:
			code, note = "UU", "  (conflict)"
		case f.Tracked:
			code, note = "--", "  (tracked by the project's git; ignored)"
		}
		fmt.Fprintf(out, "  %s %s%s\n", code, f.Path, note)
	}
	return nil
}

func cmdResolve(c *command, args []string, out io.Writer) error {
	fs := c.flags()
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	x, err := session(true)
	if err != nil {
		return err
	}
	defer x.Close()
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	resolved, err := x.Resolve(cwd, fs.Args())
	if err != nil {
		return err
	}
	for _, p := range resolved {
		fmt.Fprintf(out, "  resolved  %s\n", p)
	}
	return nil
}

func cmdHook(c *command, args []string, out io.Writer) error {
	// git runs "moreco hook post-checkout <old> <new> <flag>"; not for people,
	// and its arguments aren't flags.
	if len(args) > 0 && args[0] == "post-checkout" {
		hookPostCheckout(args[1:])
		return nil
	}
	fs := c.flags()
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return c.usageErr("missing what to do: install or uninstall")
	}
	sub := fs.Arg(0)
	if sub != "install" && sub != "uninstall" {
		return c.usageErr("unknown hook command %q (want install or uninstall)", sub)
	}
	// Flags may follow the subcommand too: "moreco hook install -h".
	if err := c.parse(fs, fs.Args()[1:], out); err != nil {
		return err
	}
	if err := noArgs(c, fs); err != nil {
		return err
	}
	id, err := repoid.Identify(".")
	if err != nil {
		return err
	}
	if sub == "uninstall" {
		file, removed, err := hook.Uninstall(id.Root)
		if err != nil {
			return err
		}
		if !removed {
			fmt.Fprintln(out, "no moreco hook installed")
			return nil
		}
		fmt.Fprintf(out, "removed the moreco hook from %s\n", file)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	file, err := hook.Install(id.Root, exe)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "installed in %s\nnew worktrees of this repository will pull automatically\n", file)
	return nil
}

// hookPostCheckout runs from the git hook. It only acts when a worktree is
// created (previous HEAD is the null id), and it never fails: a broken or
// unreachable store must not break `git worktree add`.
func hookPostCheckout(args []string) {
	if len(args) == 0 || !hook.IsNullOID(args[0]) {
		return
	}
	os.Setenv("GIT_TERMINAL_PROMPT", "0") // never block on a credential prompt
	x, err := session(false)
	if err != nil {
		if errors.Is(err, manifest.ErrNotLinked) {
			return
		}
		fmt.Fprintf(os.Stderr, "moreco: could not restore files: %v\nmoreco: run `moreco pull` in the new worktree to retry\n", err)
		return
	}
	defer x.Close()
	r, err := x.Pull()
	if err != nil {
		fmt.Fprintf(os.Stderr, "moreco: could not restore files: %v\nmoreco: run `moreco pull` in the new worktree to retry\n", err)
		return
	}
	n := 0
	for _, a := range r.Actions {
		if a.Kind == ops.Created || a.Kind == ops.Updated {
			n++
		}
	}
	if n > 0 {
		fmt.Fprintf(os.Stderr, "moreco: restored %d file(s) from the store (%s)\n", n, r.Folder)
	}
	if c := r.Conflicts(); len(c) > 0 {
		fmt.Fprintf(os.Stderr, "moreco: %d file(s) in conflict; see `moreco status`\n", len(c))
	}
}

// errDiffFound makes `moreco diff --exit-code` exit 1 without a message.
var errDiffFound = errors.New("")

func cmdDiff(c *command, args []string, out io.Writer) error {
	fs := c.flags()
	fromStore := fs.Bool("store", false, "show the store's changes since the last sync (what pull would bring)")
	context := fs.Int("U", 3, "show `N` lines of context")
	color := fs.String("color", "auto", "`when` to colorize the output: auto, always or never")
	exitCode := fs.Bool("exit-code", false, "exit with status 1 if there are differences")
	if err := c.parse(fs, args, out); err != nil {
		return err
	}
	if *context < 0 {
		return c.usageErr("-U must not be negative")
	}
	useColor, err := wantColor(*color, out)
	if err != nil {
		return c.usageErr("%v", err)
	}
	mode := ops.DiffLocal
	if *fromStore {
		mode = ops.DiffStore
	}
	// Local edits need no network; incoming changes need a fresh fetch.
	x, err := session(mode == ops.DiffLocal)
	if err != nil {
		return err
	}
	defer x.Close()
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	diffs, err := x.Diff(mode, cwd, fs.Args())
	if err != nil {
		return err
	}
	for _, d := range diffs {
		text := d.Unified(*context)
		if useColor {
			text = colorize(text)
		}
		fmt.Fprint(out, text)
	}
	if *exitCode && len(diffs) > 0 {
		return errDiffFound
	}
	return nil
}

func wantColor(mode string, out io.Writer) (bool, error) {
	switch mode {
	case "always":
		return true, nil
	case "never":
		return false, nil
	case "auto":
		if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
			return false, nil
		}
		f, ok := out.(*os.File)
		if !ok {
			return false, nil
		}
		fi, err := f.Stat()
		return err == nil && fi.Mode()&os.ModeCharDevice != 0, nil
	}
	return false, fmt.Errorf("--color must be auto, always or never, not %q", mode)
}

// colorize applies git's default diff colors.
func colorize(diff string) string {
	const (
		bold, cyan, red, green, reset = "\x1b[1m", "\x1b[36m", "\x1b[31m", "\x1b[32m", "\x1b[m"
	)
	lines := strings.SplitAfter(diff, "\n")
	var b strings.Builder
	header := true
	for _, l := range lines {
		if l == "" {
			continue
		}
		text := strings.TrimSuffix(l, "\n")
		nl := l[len(text):]
		switch {
		case strings.HasPrefix(l, "diff --git "):
			header = true
			b.WriteString(bold + text + reset + nl)
		case strings.HasPrefix(l, "@@"):
			header = false
			b.WriteString(cyan + text + reset + nl)
		case header:
			b.WriteString(bold + text + reset + nl)
		case strings.HasPrefix(l, "-"):
			b.WriteString(red + text + reset + nl)
		case strings.HasPrefix(l, "+"):
			b.WriteString(green + text + reset + nl)
		default:
			b.WriteString(l)
		}
	}
	return b.String()
}

// version is set at release build time: -ldflags "-X main.version=v1.2.3".
var version = ""

// versionString returns the release version, or for other builds what Go
// recorded: the module version for `go install ...@vX.Y.Z`, else the commit.
func versionString() string {
	if version != "" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "(unknown)"
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	rev, dirty := "", false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return "(devel)"
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if dirty {
		rev += "-dirty"
	}
	return "(devel " + rev + ")"
}
