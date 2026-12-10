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
	got, err := w.Find(&manifest.Repo{Include: []string{"**/.vscode/launch.json"}})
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
