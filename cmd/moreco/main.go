// Command moreco keeps per-repository editor configuration in a private git
// repository and restores it into any clone or worktree.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"text/tabwriter"

	"github.com/bruno-brant/moreco/internal/hook"
	"github.com/bruno-brant/moreco/internal/manifest"
	"github.com/bruno-brant/moreco/internal/ops"
	"github.com/bruno-brant/moreco/internal/repoid"
	"github.com/bruno-brant/moreco/internal/store"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func runInit(out io.Writer, remote string) error {
	dir, err := initDir(remote)
	if err != nil {
		return err
	}
	s, err := store.Init(remote, dir)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "store ready at %s (branch %s)\n", s.Dir, s.Branch)
	if stores, err := store.Local(); err == nil && len(stores) > 1 {
		fmt.Fprintf(out, "this machine has %d stores: link a project to this one with `moreco link %s`\n", len(stores), remote)
	}
	return nil
}

// openStore opens the store for the current directory's repository.
func openStore() (*store.Store, error) {
	s, _, err := chooseStore(".")
	return s, err
}

func runLink(out io.Writer, name, storeRemote string) error {
	id, err := repoid.Identify(".")
	if err != nil {
		return err
	}
	s, err := linkStore(out, storeRemote)
	if err != nil {
		return err
	}
	if err := rememberStore(id.Root, s); err != nil {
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

	folder := name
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

func runInfo(out io.Writer) error {
	s, why, err := chooseStore(".")
	if err != nil {
		return err
	}
	remote, _ := s.RemoteURL()
	head, _ := s.Head()
	fmt.Fprintf(out, "store:   %s (%s)\nremote:  %s\nbranch:  %s\ncommit:  %s\n", s.Dir, why, remote, s.Branch, head)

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

// printReport prints what pull or push did. Files left alone (tracked by
// the project's git, or links) are only counted, unless all is set.
func printReport(out io.Writer, r *ops.Report, verb string, all bool) {
	skipped := 0
	for _, a := range r.Actions {
		if a.Kind == ops.Skipped {
			skipped++
		}
	}
	if len(r.Actions)-skipped == 0 && !(all && skipped > 0) {
		fmt.Fprintf(out, "%s: already up to date\n", r.Folder)
	} else {
		for _, a := range r.Actions {
			if a.Kind == ops.Skipped && !all {
				continue
			}
			line := fmt.Sprintf("  %-9s %s", a.Kind, a.Path)
			if a.Note != "" {
				line += "  (" + a.Note + ")"
			}
			fmt.Fprintln(out, line)
		}
		fmt.Fprintf(out, "%s %s at store commit %.12s\n", verb, r.Folder, r.StoreCommit)
	}
	if skipped > 0 && !all {
		fmt.Fprintln(out, ignoredLine(skipped, strings.TrimSuffix(verb, "ed")))
	}
}

// ignoredLine tells how many matching files moreco ignored, and how to list
// them with the given command.
func ignoredLine(n int, command string) string {
	files := "files"
	if n == 1 {
		files = "file"
	}
	return fmt.Sprintf("%d matching %s ignored: tracked by the project's git, or symlinks (`moreco %s --all` lists them)", n, files, command)
}

func runPull(out io.Writer, all bool) error {
	x, err := session(false)
	if err != nil {
		return err
	}
	defer x.Close()
	r, err := x.Pull()
	if err != nil {
		return err
	}
	printReport(out, r, "pulled", all)
	if c := r.Conflicts(); len(c) > 0 {
		return fmt.Errorf("%d file(s) in conflict: fix them, then run `moreco resolve` and `moreco push`", len(c))
	}
	return nil
}

func runPush(out io.Writer, msg string, all bool) error {
	x, err := session(false)
	if err != nil {
		return err
	}
	defer x.Close()
	if msg == "" {
		msg = x.PushMessage()
	}
	r, err := x.Push(msg)
	if err != nil {
		return err
	}
	printReport(out, r, "pushed", all)
	return nil
}

// runStatus prints how this worktree, its last sync and the store differ.
// Files moreco leaves alone (tracked by the project's git, or links) are
// only counted, unless all is set.
func runStatus(out io.Writer, all bool) error {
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

	var shown []ops.FileStatus
	ignored := 0
	for _, f := range st.Files {
		if (f.Tracked || f.Link) && !f.Conflict {
			ignored++
			if !all {
				continue
			}
		}
		shown = append(shown, f)
	}
	if len(shown) == 0 {
		fmt.Fprintln(out, "no changes")
	} else {
		fmt.Fprintln(out)
		tw := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
		fmt.Fprintln(tw, "WORKTREE\tSTORE\tFILE")
		for _, f := range shown {
			here, store, note := changeWord(f.Local), changeWord(f.Store), ""
			switch {
			case f.Conflict:
				here = "conflict"
			case f.Tracked:
				here, store, note = "ignored", "-", "  (tracked by the project's git)"
			case f.Link:
				here, store, note = "ignored", "-", "  (a symlink: moreco only manages real files)"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s%s\n", here, store, f.Path, note)
		}
		tw.Flush()
	}
	if ignored > 0 && !all {
		fmt.Fprintln(out, ignoredLine(ignored, "status"))
	}
	return nil
}

// changeWord names a change since the last sync, for the status table.
func changeWord(c ops.Change) string {
	switch c {
	case ops.New:
		return "new"
	case ops.Modified:
		return "modified"
	case ops.Removed:
		return "deleted"
	}
	return "-"
}

func runResolve(out io.Writer, files []string) error {
	x, err := session(true)
	if err != nil {
		return err
	}
	defer x.Close()
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	resolved, err := x.Resolve(cwd, files)
	if err != nil {
		return err
	}
	for _, p := range resolved {
		fmt.Fprintf(out, "  resolved  %s\n", p)
	}
	return nil
}

// runHook installs the post-checkout hook, or with uninstall removes it.
func runHook(out io.Writer, uninstall bool) error {
	id, err := repoid.Identify(".")
	if err != nil {
		return err
	}
	if uninstall {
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

// diffOptions are moreco diff's flags.
type diffOptions struct {
	store    bool
	context  int
	color    string
	exitCode bool
}

func runDiff(out io.Writer, o diffOptions, paths []string) error {
	if o.context < 0 {
		return usageErr("--unified must not be negative")
	}
	useColor, err := wantColor(o.color, out)
	if err != nil {
		return usageErr("%v", err)
	}
	mode := ops.DiffLocal
	if o.store {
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
	diffs, err := x.Diff(mode, cwd, paths)
	if err != nil {
		return err
	}
	for _, d := range diffs {
		text := d.Unified(o.context)
		if useColor {
			text = colorize(text)
		}
		fmt.Fprint(out, text)
	}
	if o.exitCode && len(diffs) > 0 {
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
