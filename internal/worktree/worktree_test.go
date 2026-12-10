package worktree

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bruno-brant/moreco/internal/manifest"
	"github.com/bruno-brant/moreco/internal/testgit"
)

func TestFindSkipsGoModuleCache(t *testing.T) {
	root := testgit.TempDir(t)
	for _, rel := range []string{
		".vscode/launch.json",
		"src/example.com/svc/.vscode/launch.json",
		// GOPATH/pkg/mod: a dependency that ships its own editor config.
		"pkg/mod/cache/download/github.com/golang/vscode-go/@v/list",
		"pkg/mod/github.com/golang/vscode-go@v0.59.1/.vscode/launch.json",
		// A project folder that happens to be named mod is still searched.
		"tools/mod/.vscode/launch.json",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	w := &Worktree{Root: root}
	got, _, err := w.Find(&manifest.Repo{Include: []string{"**/.vscode/launch.json"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		".vscode/launch.json",
		"src/example.com/svc/.vscode/launch.json",
		"tools/mod/.vscode/launch.json",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Find = %q, want %q", got, want)
	}
}

// symlink creates a symlink or skips the test where that isn't allowed (on
// Windows it needs Developer Mode or admin rights).
func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
}

func TestFindReportsLinks(t *testing.T) {
	root := testgit.TempDir(t)
	shared := testgit.TempDir(t)
	for _, rel := range []string{"launch.json", "vscode/launch.json", "build/out.txt"} {
		testgit.WriteFile(t, filepath.Join(shared, filepath.FromSlash(rel)), "{}")
	}
	testgit.WriteFile(t, filepath.Join(root, "real", ".vscode", "launch.json"), "{}")
	// A linked file, a linked .vscode folder, and an unrelated linked folder
	// (like Bazel's bazel-out), which must not be reported.
	symlink(t, filepath.Join(shared, "launch.json"), filepath.Join(root, "file", ".vscode", "launch.json"))
	symlink(t, filepath.Join(shared, "vscode"), filepath.Join(root, "dir", ".vscode"))
	symlink(t, filepath.Join(shared, "build"), filepath.Join(root, "bazel-out"))

	w := &Worktree{Root: root}
	found, links, err := w.Find(&manifest.Repo{Include: []string{"**/.vscode/launch.json"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"real/.vscode/launch.json"}; !reflect.DeepEqual(found, want) {
		t.Errorf("found = %q, want %q", found, want)
	}
	if want := []string{"dir/.vscode/launch.json", "file/.vscode/launch.json"}; !reflect.DeepEqual(links, want) {
		t.Errorf("links = %q, want %q", links, want)
	}

	// Exclude rules apply to links too.
	_, links, err = w.Find(&manifest.Repo{Include: []string{"**/.vscode/launch.json"}, Exclude: []string{"dir"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"file/.vscode/launch.json"}; !reflect.DeepEqual(links, want) {
		t.Errorf("links with dir excluded = %q, want %q", links, want)
	}

	for rel, want := range map[string]bool{
		"real/.vscode/launch.json":    false,
		"file/.vscode/launch.json":    true, // the file is a link
		"dir/.vscode/launch.json":     true, // its folder is a link
		"missing/.vscode/launch.json": false,
	} {
		if got, err := w.Linked(rel); err != nil || got != want {
			t.Errorf("Linked(%q) = %v, %v; want %v", rel, got, err, want)
		}
	}
}
