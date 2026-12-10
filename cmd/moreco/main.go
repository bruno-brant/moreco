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

const usage = `usage: moreco <command> [arguments]

Getting started:
  moreco init <remote>  once per machine: set up the store in a git repository
                        you control, e.g. an empty private one on GitHub
  moreco link           once per repository: run inside it to register it
  moreco push           save this worktree's editor config to the store
  moreco pull           restore it into any other clone or worktree, merging
                        it with your local edits

Commands:
  init <remote>       set up the store from a git remote you control
  link [--name NAME]  register the current repository in the store
  info                show the store and how the current repository maps to it
  pull                bring this worktree's files up to date, merging local edits
  push [-m MESSAGE]   save this worktree's files to the store
  status              compare this worktree, its last sync and the store
  diff [--store] [PATH...]
                      show local edits since the last sync (or, with --store,
                      the store's changes a pull would bring)
  resolve [FILE...]   mark conflicted files as resolved (all if none given)
  hook install        pull automatically into every new worktree of this repository
  hook uninstall      remove that hook
  version             print the moreco version

The store is cloned to $MORECO_STORE, or to the user cache directory by default.
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		if err != errDiffFound {
			fmt.Fprintln(os.Stderr, "moreco:", err)
		}
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return errors.New("no command given")
	}
	switch args[0] {
	case "init":
		return cmdInit(args[1:], out)
	case "link":
		return cmdLink(args[1:], out)
	case "info":
		return cmdInfo(args[1:], out)
	case "pull":
		return cmdPull(args[1:], out)
	case "push":
		return cmdPush(args[1:], out)
	case "status":
		return cmdStatus(args[1:], out)
	case "diff":
		return cmdDiff(args[1:], out)
	case "resolve":
		return cmdResolve(args[1:], out)
	case "hook":
		return cmdHook(args[1:], out)
	case "version", "--version":
		fmt.Fprintln(out, "moreco", versionString())
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(out, usage)
		return nil
	}
	return fmt.Errorf("unknown command %q (see `moreco help`)", args[0])
}

func cmdInit(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: moreco init <remote>")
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

func cmdLink(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	name := fs.String("name", "", "store folder for this repository (default: derived from the remote)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: moreco link [--name NAME]")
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

func cmdInfo(args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: moreco info")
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
	fmt.Fprintf(out, "folder:  %s (matched by %s)\nfiles:   %s\n", r.Folder, how, strings.Join(r.Files, ", "))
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

func noArgs(name string, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: moreco %s", name)
	}
	return nil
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

func cmdPull(args []string, out io.Writer) error {
	if err := noArgs("pull", args); err != nil {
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

func cmdPush(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	msg := fs.String("m", "", "store commit message")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: moreco push [-m MESSAGE]")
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

func cmdStatus(args []string, out io.Writer) error {
	if err := noArgs("status", args); err != nil {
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

func cmdResolve(args []string, out io.Writer) error {
	x, err := session(true)
	if err != nil {
		return err
	}
	defer x.Close()
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	resolved, err := x.Resolve(cwd, args)
	if err != nil {
		return err
	}
	for _, p := range resolved {
		fmt.Fprintf(out, "  resolved  %s\n", p)
	}
	return nil
}

func cmdHook(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: moreco hook install|uninstall")
	}
	switch args[0] {
	case "install", "uninstall":
		if len(args) != 1 {
			return fmt.Errorf("usage: moreco hook %s", args[0])
		}
		id, err := repoid.Identify(".")
		if err != nil {
			return err
		}
		if args[0] == "uninstall" {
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
	case "post-checkout":
		hookPostCheckout(args[1:])
		return nil
	}
	return fmt.Errorf("unknown hook command %q", args[0])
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

func cmdDiff(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fromStore := fs.Bool("store", false, "show the store's changes since the last sync (what `pull` would bring)")
	context := fs.Int("U", 3, "lines of context")
	color := fs.String("color", "auto", "colorize output: auto, always or never")
	exitCode := fs.Bool("exit-code", false, "exit with status 1 if there are differences")
	if err := fs.Parse(args); err != nil {
		return err
	}
	useColor, err := wantColor(*color, out)
	if err != nil {
		return err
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
