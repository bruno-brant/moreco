package hook

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bruno-brant/moreco/internal/testgit"
)

func TestIsNullOID(t *testing.T) {
	for s, want := range map[string]bool{
		strings.Repeat("0", 40):       true,
		strings.Repeat("0", 64):       true,
		strings.Repeat("0", 39):       false,
		"":                            false,
		strings.Repeat("0", 39) + "1": false,
	} {
		if IsNullOID(s) != want {
			t.Errorf("IsNullOID(%q) != %v", s, want)
		}
	}
}

func TestInstallFreshIdempotentUninstall(t *testing.T) {
	testgit.Isolate(t)
	repo := testgit.Repo(t)
	file, err := Install(repo, "/opt/bin/moreco")
	if err != nil {
		t.Fatal(err)
	}
	if file != filepath.Join(repo, ".git", "hooks", "post-checkout") {
		t.Fatalf("file: %s", file)
	}
	fi, _ := os.Stat(file)
	if runtime.GOOS != "windows" && fi.Mode()&0o111 == 0 {
		t.Fatal("hook not executable")
	}
	first, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(first), "#!/bin/sh\n"+beginMarker) {
		t.Fatalf("content:\n%s", first)
	}

	// Reinstalling (e.g. with a new binary path) updates the block in place.
	if _, err := Install(repo, "/usr/local/bin/moreco"); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(file)
	if strings.Count(string(second), beginMarker) != 1 || !strings.Contains(string(second), "/usr/local/bin/moreco") {
		t.Fatalf("reinstall:\n%s", second)
	}
	if ok, _, _ := Installed(repo); !ok {
		t.Fatal("Installed = false")
	}

	// From a linked worktree, the same (shared) hook file is used.
	wt := filepath.Join(testgit.TempDir(t), "wt")
	testgit.Git(t, repo, "worktree", "add", "--quiet", "-b", "wt", wt)
	if f, _, _ := File(wt); f != file {
		t.Fatalf("worktree hook file: %s", f)
	}

	_, removed, err := Uninstall(wt)
	if err != nil || !removed {
		t.Fatalf("uninstall: %v %v", removed, err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("hook file should be gone")
	}
	if _, removed, _ := Uninstall(repo); removed {
		t.Fatal("second uninstall found a block")
	}
}

func TestInstallIntoExistingShellHook(t *testing.T) {
	testgit.Isolate(t)
	repo := testgit.Repo(t)
	file := filepath.Join(repo, ".git", "hooks", "post-checkout")
	orig := "#!/usr/bin/env bash\nset -e\necho mine\nexit 0\n"
	testgit.WriteFile(t, file, orig)

	if _, err := Install(repo, "/bin/moreco"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(got), "#!/usr/bin/env bash\n"+beginMarker) || !strings.HasSuffix(string(got), "echo mine\nexit 0\n") {
		t.Fatalf("content:\n%s", got)
	}
	if _, _, err := Uninstall(repo); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != orig {
		t.Fatalf("original not restored:\n%s", got)
	}
}

func TestInstallRefusals(t *testing.T) {
	testgit.Isolate(t)
	repo := testgit.Repo(t)
	file := filepath.Join(repo, ".git", "hooks", "post-checkout")
	testgit.WriteFile(t, file, "#!/usr/bin/env python3\nprint('hi')\n")
	var manual *ErrManual
	if _, err := Install(repo, "/bin/moreco"); !errors.As(err, &manual) || !strings.Contains(manual.Snippet, beginMarker) {
		t.Fatalf("non-shell hook: %v", err)
	}

	// Hooks committed to the project (husky and friends) are left alone.
	other := testgit.Repo(t)
	testgit.Git(t, other, "config", "core.hooksPath", ".husky")
	if _, err := Install(other, "/bin/moreco"); !errors.As(err, &manual) {
		t.Fatalf("external hooksPath: %v", err)
	}
	if manual.File != filepath.Join(other, ".husky", "post-checkout") {
		t.Fatalf("file: %s", manual.File)
	}
	// But a hooksPath inside the git directory is fine.
	testgit.Git(t, other, "config", "core.hooksPath", ".git/my-hooks")
	if f, err := Install(other, "/bin/moreco"); err != nil || f != filepath.Join(other, ".git", "my-hooks", "post-checkout") {
		t.Fatalf("private hooksPath: %v %v", f, err)
	}
}

func TestBlockOnlyRunsForNewWorktrees(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec-bit semantics differ under Git for Windows' sh; covered by the end-to-end hook test")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := testgit.TempDir(t)
	log := filepath.Join(dir, "calls")
	fake := filepath.Join(dir, "it's moreco") // quote in the path
	testgit.WriteFile(t, fake, "#!/bin/sh\necho \"$@\" >> '"+log+"'\n")
	os.Chmod(fake, 0o755)
	script := filepath.Join(dir, "hook")
	testgit.WriteFile(t, script, "#!/bin/sh\n"+Block(fake))

	null := strings.Repeat("0", 40)
	for _, args := range [][]string{{null, "abc", "1"}, {"abc", "def", "1"}, {}} {
		if out, err := exec.Command("sh", append([]string{script}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	got, _ := os.ReadFile(log)
	if string(got) != "hook post-checkout "+null+" abc 1\n" {
		t.Fatalf("calls:\n%q", got)
	}

	// A missing binary (and no moreco on PATH) is silent and harmless.
	testgit.WriteFile(t, script, "#!/bin/sh\n"+Block(filepath.Join(dir, "gone")))
	cmd := exec.Command("sh", script, null, "abc", "1")
	cmd.Env = []string{"PATH=/nonexistent"}
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("missing binary: %v %q", err, out)
	}
}
