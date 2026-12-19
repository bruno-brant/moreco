package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bruno-brant/moreco/internal/store"
	"github.com/bruno-brant/moreco/internal/testgit"
)

// buildBinary compiles moreco once per test into a temp dir.
func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(testgit.TempDir(t), "moreco")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

type cli struct {
	t   *testing.T
	bin string
}

// run runs a command in dir and returns combined output; it fails the test
// on error unless allowFail.
func (c cli) cmd(dir string, env []string, allowFail bool, name string, args ...string) string {
	c.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil && !allowFail {
		c.t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

func (c cli) moreco(dir string, args ...string) string {
	c.t.Helper()
	return c.cmd(dir, nil, false, c.bin, args...)
}

func (c cli) git(dir string, args ...string) string {
	c.t.Helper()
	return c.cmd(dir, nil, false, "git", args...)
}

func TestHookRestoresFilesIntoNewWorktrees(t *testing.T) {
	testgit.Isolate(t)
	t.Setenv("MORECO_STORE", filepath.Join(testgit.TempDir(t), "store"))
	c := cli{t, buildBinary(t)}

	remote := testgit.BareRemote(t)
	main := testgit.Repo(t)
	c.git(main, "remote", "add", "origin", "git@github.com:acme/mono.git")
	if out := c.moreco(main, "link", remote); !strings.Contains(out, "moreco hook install") {
		t.Errorf("link should suggest the hook:\n%s", out)
	}
	launch := func(root string) string {
		return "{\n\t// keep me\n\t\"program\": \"" + root + "/apps/api/main.go\",\n}\n"
	}
	testgit.WriteFile(t, filepath.Join(main, ".vscode", "launch.json"), launch(main))
	c.moreco(main, "push")
	if out := c.moreco(main, "hook", "install"); !strings.Contains(out, "installed in") {
		t.Fatalf("install: %s", out)
	}
	if out := c.moreco(main, "info"); !strings.Contains(out, "hook:    installed") {
		t.Fatalf("info: %s", out)
	}

	// New worktree: the hook pulls.
	wt := filepath.Join(testgit.TempDir(t), "feature")
	out := c.git(main, "worktree", "add", "-b", "feature", wt)
	if !strings.Contains(out, "moreco: restored 1 file(s) from the store (mono)") {
		t.Fatalf("worktree add output:\n%s", out)
	}
	got, err := os.ReadFile(filepath.Join(wt, ".vscode", "launch.json"))
	if err != nil || string(got) != launch(wt) {
		t.Fatalf("restored file: %v\n%s", err, got)
	}

	// Ordinary checkouts do not pull: change the store from the worktree,
	// switch branches in main, and main's file stays as it was.
	testgit.WriteFile(t, filepath.Join(wt, ".vscode", "launch.json"), "{ \"changed\": true }\n")
	c.moreco(wt, "push")
	c.git(main, "checkout", "-q", "-b", "other")
	if got, _ := os.ReadFile(filepath.Join(main, ".vscode", "launch.json")); string(got) != launch(main) {
		t.Fatalf("branch switch pulled:\n%s", got)
	}

	// Inside a hook git may export GIT_DIR / GIT_INDEX_FILE for the project;
	// they must not leak into store commands.
	wt2 := filepath.Join(testgit.TempDir(t), "plain")
	c.git(main, "worktree", "add", "--no-checkout", "-b", "plain", wt2) // no hook run
	c.git(wt2, "checkout", "-q", "plain")
	gitDir := strings.TrimSpace(c.git(wt2, "rev-parse", "--absolute-git-dir"))
	env := []string{"GIT_DIR=" + gitDir, "GIT_INDEX_FILE=" + filepath.Join(gitDir, "index"), "GIT_WORK_TREE=" + wt2}
	out = c.cmd(wt2, env, false, c.bin, "hook", "post-checkout", strings.Repeat("0", 40), "x", "1")
	if !strings.Contains(out, "restored 1 file") {
		t.Fatalf("hook with git env:\n%s", out)
	}
	if got, _ := os.ReadFile(filepath.Join(wt2, ".vscode", "launch.json")); string(got) != "{ \"changed\": true }\n" {
		t.Fatalf("wt2 file: %s", got)
	}
	if st := c.git(wt2, "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Fatalf("project index touched:\n%s", st)
	}

	// Unreachable store: the worktree is still created, with a warning.
	if err := os.Rename(remote, remote+".gone"); err != nil {
		t.Fatal(err)
	}
	wt3 := filepath.Join(testgit.TempDir(t), "offline")
	out = c.git(main, "worktree", "add", "-b", "offline", wt3)
	if !strings.Contains(out, "could not restore files") || !strings.Contains(out, "moreco pull") {
		t.Fatalf("offline output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(wt3, "README")); err != nil {
		t.Fatal("worktree not created")
	}

	// Uninstall.
	if out := c.moreco(main, "hook", "uninstall"); !strings.Contains(out, "removed") {
		t.Fatalf("uninstall: %s", out)
	}
	if out := c.moreco(main, "hook", "uninstall"); !strings.Contains(out, "no moreco hook installed") {
		t.Fatalf("second uninstall: %s", out)
	}
}

func TestHookIgnoresUnlinkedRepos(t *testing.T) {
	testgit.Isolate(t)
	t.Setenv("MORECO_STORE", filepath.Join(testgit.TempDir(t), "store"))
	c := cli{t, buildBinary(t)}
	repo := testgit.Repo(t)
	c.git(repo, "remote", "add", "origin", "git@github.com:acme/unlinked.git")
	// The store exists, with another project in it.
	other := testgit.Repo(t)
	c.git(other, "commit", "--quiet", "--amend", "-m", "another history")
	c.git(other, "remote", "add", "origin", "git@github.com:acme/other.git")
	c.moreco(other, "link", testgit.BareRemote(t))
	c.moreco(repo, "hook", "install")
	out := c.git(repo, "worktree", "add", "-b", "x", filepath.Join(testgit.TempDir(t), "x"))
	if strings.Contains(out, "moreco") {
		t.Fatalf("unlinked repo should be silent:\n%s", out)
	}
}

func TestDiffCommand(t *testing.T) {
	testgit.Isolate(t)
	t.Setenv("MORECO_STORE", filepath.Join(testgit.TempDir(t), "store"))
	c := cli{t, buildBinary(t)}
	repo := testgit.Repo(t)
	c.git(repo, "remote", "add", "origin", "git@github.com:acme/mono.git")
	c.moreco(repo, "link", testgit.BareRemote(t))
	file := filepath.Join(repo, ".vscode", "launch.json")
	testgit.WriteFile(t, file, "{\n\t\"port\": 1\n}\n")
	c.moreco(repo, "push")

	if out := c.moreco(repo, "diff", "--exit-code"); out != "" {
		t.Fatalf("clean diff: %q", out)
	}
	testgit.WriteFile(t, file, "{\n\t\"port\": 2\n}\n")
	// Not a terminal: no color by default.
	out := c.cmd(repo, nil, true, c.bin, "diff", "--exit-code")
	want := "diff --git a/.vscode/launch.json b/.vscode/launch.json\n--- a/.vscode/launch.json\n+++ b/.vscode/launch.json\n" +
		"@@ -1,3 +1,3 @@\n {\n-\t\"port\": 1\n+\t\"port\": 2\n }\n"
	if out != want {
		t.Fatalf("diff:\n%q", out)
	}
	cmd := exec.Command(c.bin, "diff", "--exit-code")
	cmd.Dir = repo
	if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("--exit-code: %v", err)
	}
	if out := c.moreco(repo, "diff", "--color=always"); !strings.Contains(out, "\x1b[32m+\t\"port\": 2\x1b[m") {
		t.Fatalf("color: %q", out)
	}
	if out := c.moreco(repo, "diff", "--store"); out != "" {
		t.Fatalf("store diff should be empty: %q", out)
	}
	// The output applies with git: revert the change through the patch.
	patch := filepath.Join(testgit.TempDir(t), "p.diff")
	os.WriteFile(patch, []byte(c.moreco(repo, "diff")), 0o644)
	c.git(repo, "apply", "-R", patch)
	if got, _ := os.ReadFile(file); string(got) != "{\n\t\"port\": 1\n}\n" {
		t.Fatalf("after git apply -R: %q", got)
	}
}

func TestVersion(t *testing.T) {
	c := cli{t, buildBinary(t)}
	if out := c.moreco(testgit.TempDir(t), "version"); !strings.HasPrefix(out, "moreco ") {
		t.Fatalf("version: %q", out)
	}
	bin := filepath.Join(testgit.TempDir(t), "moreco-rel")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-ldflags", "-X main.version=v1.2.3", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out := (cli{t, bin}).moreco(testgit.TempDir(t), "--version"); out != "moreco v1.2.3\n" {
		t.Fatalf("release version: %q", out)
	}
}

// runMoreco runs moreco in-process and returns its exit status and output.
func runMoreco(args ...string) (code int, stdout, stderr string) {
	var out, errOut strings.Builder
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestHelp(t *testing.T) {
	root := newRootCmd(io.Discard, io.Discard)
	for _, c := range root.Commands() {
		if c.Hidden || c.Name() == "help" || c.Name() == "completion" {
			continue
		}
		name := c.Name()
		for _, args := range [][]string{{name, "-h"}, {name, "--help"}, {"help", name}} {
			code, out, errOut := runMoreco(args...)
			if code != 0 || errOut != "" {
				t.Errorf("moreco %s: exit %d, stderr %q", strings.Join(args, " "), code, errOut)
			}
			if !strings.Contains(out, "Usage:\n  moreco "+name) {
				t.Errorf("moreco %s:\n%s", strings.Join(args, " "), out)
			}
		}
	}

	// Flags are listed with their values and defaults.
	_, out, _ := runMoreco("diff", "-h")
	for _, want := range []string{"-U, --unified n", "show n lines of context (default 3)", "--color when", "--store"} {
		if !strings.Contains(out, want) {
			t.Errorf("diff -h lacks %q:\n%s", want, out)
		}
	}
	if _, out, _ := runMoreco("hook", "install", "-h"); !strings.Contains(out, "moreco hook install") {
		t.Errorf("hook install -h:\n%s", out)
	}

	// The overview lists the commands in workflow order.
	for _, args := range [][]string{nil, {"help"}, {"-h"}, {"--help"}} {
		code, out, _ := runMoreco(args...)
		if code != 0 || !strings.Contains(out, "Getting started") || !strings.Contains(out, "  completion ") ||
			strings.Contains(out, "\n  init ") || strings.Index(out, "\n  link ") > strings.Index(out, "\n  push ") {
			t.Errorf("moreco %v: exit %d\n%s", args, code, out)
		}
	}
	if code, out, _ := runMoreco("--version"); code != 0 || !strings.HasPrefix(out, "moreco ") {
		t.Errorf("--version: %d %q", code, out)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"init"}, "moreco: unknown command \"init\""},
		{[]string{"link", "a", "b"}, "moreco link: expected at most one argument"},
		{[]string{"link", "--bogus"}, "moreco link: unknown flag: --bogus\n"},
		{[]string{"push", "-m"}, "moreco push: flag needs an argument"},
		{[]string{"diff", "-U", "x"}, "moreco diff: invalid argument \"x\""},
		{[]string{"diff", "-U", "-1"}, "moreco diff: --unified must not be negative"},
		{[]string{"diff", "--color=sometimes"}, "moreco diff: --color must be auto, always or never"},
		{[]string{"status", "extra"}, "moreco status: unexpected argument \"extra\"\n"},
		{[]string{"hook", "install", "extra"}, "moreco hook install: unexpected argument \"extra\""},
		{[]string{"pus"}, "moreco: unknown command \"pus\""},
		{[]string{"pus"}, "Did you mean this?\n\tpull\n\tpush\n"},
		{[]string{"--bogus"}, "moreco: unknown flag: --bogus\nRun \"moreco --help\" for usage.\n"},
	} {
		code, out, errOut := runMoreco(tc.args...)
		if code != 2 || out != "" || !strings.Contains(errOut, tc.want) {
			t.Errorf("moreco %s: exit %d, stdout %q, stderr:\n%s", strings.Join(tc.args, " "), code, out, errOut)
		}
	}
}

func TestCompletion(t *testing.T) {
	code, out, _ := runMoreco("__complete", "diff", "--color", "")
	if code != 0 || !strings.Contains(out, "auto\nalways\nnever\n") {
		t.Errorf("completion of --color: %d\n%s", code, out)
	}
	if code, out, _ := runMoreco("completion", "bash"); code != 0 || !strings.Contains(out, "bash completion") {
		t.Errorf("completion bash: %d", code)
	}
}

// TestIgnoredFilesAreCounted checks that status and push only count the
// files moreco leaves alone, unless --all asks to list them.
func TestIgnoredFilesAreCounted(t *testing.T) {
	testgit.Isolate(t)
	t.Setenv("MORECO_STORE", filepath.Join(testgit.TempDir(t), "store"))
	c := cli{t, buildBinary(t)}
	remote := testgit.BareRemote(t)
	main := testgit.Repo(t)
	c.git(main, "remote", "add", "origin", "git@github.com:acme/mono.git")
	c.moreco(main, "link", remote)
	// The project's git tracks tasks.json, so moreco leaves it alone.
	testgit.WriteFile(t, filepath.Join(main, ".vscode", "tasks.json"), "{}\n")
	c.git(main, "add", ".vscode/tasks.json")
	c.git(main, "commit", "--quiet", "-m", "team tasks")

	out := c.moreco(main, "status")
	if !strings.Contains(out, "no changes\n") ||
		!strings.Contains(out, "1 matching file ignored: tracked by the project's git, or symlinks (`moreco status --all` lists them)\n") ||
		strings.Contains(out, "tasks.json") {
		t.Fatalf("status:\n%s", out)
	}

	testgit.WriteFile(t, filepath.Join(main, ".vscode", "launch.json"), "{}\n")
	out = c.moreco(main, "status")
	if !strings.Contains(out, "\nWORKTREE   STORE   FILE\nnew        -       .vscode/launch.json\n") || !strings.Contains(out, "1 matching file ignored") || strings.Contains(out, "tasks.json") {
		t.Fatalf("status with a change:\n%s", out)
	}

	for _, flag := range []string{"--all", "-a"} {
		out = c.moreco(main, "status", flag)
		if !strings.Contains(out, "new        -       .vscode/launch.json\n") ||
			!strings.Contains(out, "ignored    -       .vscode/tasks.json  (tracked by the project's git)\n") || strings.Contains(out, "matching file ignored") {
			t.Fatalf("status %s:\n%s", flag, out)
		}
	}
	out = c.moreco(main, "push")
	if !strings.Contains(out, "  added     .vscode/launch.json\n") ||
		!strings.Contains(out, "1 matching file ignored: tracked by the project's git, or symlinks (`moreco push --all` lists them)\n") ||
		strings.Contains(out, "tasks.json") {
		t.Fatalf("push:\n%s", out)
	}
	out = c.moreco(main, "push")
	if !strings.Contains(out, "mono: already up to date\n") || !strings.Contains(out, "1 matching file ignored") {
		t.Fatalf("push with nothing to push:\n%s", out)
	}
	out = c.moreco(main, "push", "-a")
	if !strings.Contains(out, "  skipped   .vscode/tasks.json  (tracked by the project's git)\n") || strings.Contains(out, "matching file ignored") {
		t.Fatalf("push -a:\n%s", out)
	}
}

// TestSeveralStores links two projects to two stores with `moreco link
// <remote>` alone, and checks that every later command, in a worktree too,
// finds the right store.
func TestSeveralStores(t *testing.T) {
	testgit.Isolate(t)
	// Build before moving HOME: go would put its module cache there, whose
	// read-only files the test's cleanup can't remove.
	c := cli{t, buildBinary(t)}
	cache := testgit.TempDir(t)
	t.Setenv("MORECO_STORE", "")
	t.Setenv("XDG_CACHE_HOME", cache) // os.UserCacheDir on Linux,
	t.Setenv("HOME", cache)           // macOS
	t.Setenv("LocalAppData", cache)   // and Windows
	userCache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	work, personal := testgit.BareRemote(t), testgit.BareRemote(t)
	project := func(remote string) string {
		dir := testgit.Repo(t)
		// Its own first commit, so moreco doesn't take it for another
		// project's clone.
		c.git(dir, "commit", "--quiet", "--amend", "-m", "initial "+remote)
		c.git(dir, "remote", "add", "origin", remote)
		return dir
	}
	api := project("git@github.com:acme/api.git")
	blog := project("git@github.com:me/blog.git")

	// link sets the store up: no init needed. The first store is the
	// default one; the second gets a directory of its own.
	defaultStore := filepath.Join(userCache, "moreco", "store")
	if out := c.moreco(api, "link", work); !strings.Contains(out, "store ready at "+defaultStore) || !strings.Contains(out, `linked to "api"`) {
		t.Fatalf("link api:\n%s", out)
	}
	out := c.moreco(blog, "link", personal)
	if !strings.Contains(out, "store ready at "+filepath.Join(userCache, "moreco", "stores")) || !strings.Contains(out, `linked to "blog"`) {
		t.Fatalf("link blog:\n%s", out)
	}
	if got := strings.TrimSpace(c.git(api, "config", "moreco.store")); got != defaultStore {
		t.Fatalf("api's moreco.store = %q, want %q", got, defaultStore)
	}
	blogStore := strings.TrimSpace(c.git(blog, "config", "moreco.store"))

	testgit.WriteFile(t, filepath.Join(api, ".vscode", "launch.json"), "{}\n")
	testgit.WriteFile(t, filepath.Join(blog, ".vscode", "tasks.json"), "{}\n")
	c.moreco(api, "push")
	c.moreco(blog, "push")
	if ls := c.git(defaultStore, "ls-files"); !strings.Contains(ls, "api/.vscode/launch.json") || strings.Contains(ls, "blog/") {
		t.Fatalf("work store:\n%s", ls)
	}
	if ls := c.git(blogStore, "ls-files"); !strings.Contains(ls, "blog/.vscode/tasks.json") || strings.Contains(ls, "api/") {
		t.Fatalf("personal store:\n%s", ls)
	}

	// A worktree shares the repository's git config, so it uses the store.
	wt := filepath.Join(testgit.TempDir(t), "blog-wt")
	c.git(blog, "worktree", "add", "--quiet", wt)
	c.moreco(wt, "pull")
	if _, err := os.Stat(filepath.Join(wt, ".vscode", "tasks.json")); err != nil {
		t.Fatalf("worktree pull: %v", err)
	}

	// A clone that never ran link (a new machine) finds its store by the
	// manifests.
	c.git(blog, "config", "--unset", "moreco.store")
	if out := c.moreco(blog, "info"); !strings.Contains(out, "(the store that lists this repository)") || !strings.Contains(out, "folder:  blog") {
		t.Fatalf("info without moreco.store:\n%s", out)
	}

	// Go's caches (GOPATH under HOME, go-build under the user cache) stay
	// out of the test's directories.
	for _, d := range []string{filepath.Join(cache, "go"), filepath.Join(userCache, "go-build")} {
		if _, err := os.Stat(d); err == nil {
			t.Errorf("%s exists: the binary was built with the test's HOME", d)
		}
	}

	// A new project, with two stores and no terminal to ask on, has to say
	// which store it goes to.
	other := project("git@github.com:acme/other.git")
	if out := c.cmd(other, nil, true, c.bin, "link"); !strings.Contains(out, "this machine has 2 stores and none lists this repository yet: pick one with `moreco link <store-remote>`") {
		t.Fatalf("link with several stores:\n%s", out)
	}
	if out := c.moreco(other, "link", work); !strings.Contains(out, `linked to "other"`) || strings.Contains(out, "store ready") {
		t.Fatalf("link to an existing store:\n%s", out)
	}
}

func TestPickStore(t *testing.T) {
	stores := []*store.Store{{Dir: "one"}, {Dir: "two"}, {Dir: "three"}}
	for _, tc := range []struct {
		in, want string
	}{
		{"\n", "one"},
		{"2\n", "two"},
		{"x\n9\n3\n", "three"}, // asks again after a bad answer
		{"", ""},               // end of input: no choice
		{"9", ""},
	} {
		var out strings.Builder
		s, err := pickStore(strings.NewReader(tc.in), &out, stores)
		got := ""
		if err == nil {
			got = s.Dir
		}
		if got != tc.want {
			t.Errorf("answers %q: got %q (%v), want %q\n%s", tc.in, got, err, tc.want, out.String())
		}
	}
}
