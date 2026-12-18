package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bruno-brant/moreco/internal/testgit"
)

// The test binary doubles as an editor: with MORECO_FAKE_EDITOR set, it
// saves the file it was given to $MORECO_FAKE_EDITOR_SEEN and replaces it
// with the variable's value.
func TestMain(m *testing.M) {
	if content, ok := os.LookupEnv("MORECO_FAKE_EDITOR"); ok {
		file := os.Args[len(os.Args)-1]
		if seen := os.Getenv("MORECO_FAKE_EDITOR_SEEN"); seen != "" {
			data, _ := os.ReadFile(file)
			os.WriteFile(seen, data, 0o644)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestConfigCommand(t *testing.T) {
	testgit.Isolate(t)
	t.Setenv("MORECO_STORE", filepath.Join(testgit.TempDir(t), "store"))
	c := cli{t, buildBinary(t)}
	remote := testgit.BareRemote(t)
	main := testgit.Repo(t)
	c.git(main, "remote", "add", "origin", "git@github.com:acme/mono.git")
	c.moreco(main, "init", remote)
	c.moreco(main, "link")

	want := `# moreco settings for store folder "mono" (github.com/acme/mono)
include:
    - '**/.vscode/**'
exclude:
    - '**/.vscode/ipch'
    - '**/.vscode/*.db'
    - '**/.vscode/*.db-*'
`
	if out := c.moreco(main, "config"); out != want {
		t.Fatalf("config:\n%s", out)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	seen := filepath.Join(testgit.TempDir(t), "seen.yaml")
	edit := func(content string) (string, error) {
		env := []string{
			"GIT_EDITOR=\"" + exe + "\"",
			"MORECO_FAKE_EDITOR=" + content,
			"MORECO_FAKE_EDITOR_SEEN=" + seen,
		}
		out := c.cmd(main, env, true, c.bin, "config", "--edit")
		data, err := os.ReadFile(seen)
		if err != nil {
			t.Fatalf("editor not run: %v\n%s", err, out)
		}
		if !strings.Contains(string(data), "# include: the files moreco syncs") || !strings.Contains(string(data), "include:\n") {
			t.Fatalf("editor was given:\n%s", data)
		}
		return out, nil
	}

	out, _ := edit("include: ['**/.vscode/*.json']\nexclude: [legacy]\n")
	if !strings.Contains(out, `saved the settings of "mono"`) {
		t.Fatalf("edit: %s", out)
	}
	want = `# moreco settings for store folder "mono" (github.com/acme/mono)
include:
    - '**/.vscode/*.json'
exclude:
    - legacy
`
	if out := c.moreco(main, "config"); out != want {
		t.Fatalf("config after edit:\n%s", out)
	}
	if out := c.moreco(main, "info"); !strings.Contains(out, "include: **/.vscode/*.json\nexclude: legacy\n") {
		t.Fatalf("info: %s", out)
	}

	// Unchanged, emptied, and invalid edits change nothing.
	if out, _ := edit("include: ['**/.vscode/*.json']\nexclude: [legacy]\n"); !strings.Contains(out, "no changes") {
		t.Fatalf("unchanged: %s", out)
	}
	if out, _ := edit("# nothing\n"); !strings.Contains(out, "nothing changed") {
		t.Fatalf("emptied: %s", out)
	}
	for content, msg := range map[string]string{
		"include: []\n":                         "include is empty",
		"include: [x]\nexlcude: [y]\n":          "field exlcude not found",
		"include: ['../x']\n":                   "invalid file pattern",
		"include: [x]\nexclude: ['.git/hooks']": "cannot manage files inside .git",
	} {
		out, _ := edit(content)
		if !strings.Contains(out, msg) || !strings.Contains(out, "settings not saved") {
			t.Errorf("%q: %s", content, out)
		}
	}
	if out := c.moreco(main, "config"); out != want {
		t.Fatalf("config changed by a failed edit:\n%s", out)
	}
}
