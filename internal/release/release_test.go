package release

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bruno-brant/moreco/internal/testgit"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		subject, body string
		want          Bump
		gitmoji       bool
	}{
		{"✨ Add moreco diff", "", Minor, true},
		{"✨ moreco: store, push/pull (#1)", "", Minor, true},
		{":sparkles: Add diff", "", Minor, true},
		{"🐛 Fix line endings", "", Patch, true},
		{"🚑️ Hotfix", "", Patch, true}, // with variation selector
		{"🚑 Hotfix", "", Patch, true},  // without
		{"♻️ Refactor ops", "", Patch, true},
		{"⬆️ Upgrade yaml", "", Patch, true},
		{"💥 Change the manifest format", "", Major, true},
		{"✨ New flag", "BREAKING CHANGE: old flag removed", Major, true},
		{"📝 Document hook", "", None, true},
		{"✅ Add tests", "", None, true},
		{"👷 Add CI", "", None, true},
		{"Add moreco diff", "", None, false},
		{"  ✨Add (no space)", "", Minor, true},
	}
	for _, c := range cases {
		got, emoji := Classify(Commit{Subject: c.subject, Body: c.body})
		if got != c.want || (emoji != "") != c.gitmoji {
			t.Errorf("Classify(%q) = %v, %q; want %v (gitmoji %v)", c.subject, got, emoji, c.want, c.gitmoji)
		}
	}
}

func TestVersions(t *testing.T) {
	for _, bad := range []string{"1.2.3", "v1.2", "v01.2.3", "v1.2.3-rc.1", ""} {
		if _, err := ParseVersion(bad); err == nil {
			t.Errorf("ParseVersion(%q) accepted", bad)
		}
	}
	v, _ := ParseVersion("v0.4.2")
	for b, want := range map[Bump]string{None: "v0.4.2", Patch: "v0.4.3", Minor: "v0.5.0", Major: "v0.5.0"} {
		if got := v.Apply(b).String(); got != want {
			t.Errorf("v0.4.2 + %v = %s, want %s", b, got, want)
		}
	}
	v, _ = ParseVersion("v1.4.2")
	if got := v.Apply(Major).String(); got != "v2.0.0" {
		t.Errorf("v1.4.2 + major = %s", got)
	}
	a, _ := ParseVersion("v0.9.0")
	b, _ := ParseVersion("v0.10.0")
	if !a.Less(b) || b.Less(a) {
		t.Error("v0.9.0 < v0.10.0 (numeric, not lexical)")
	}
}

func TestNext(t *testing.T) {
	testgit.Isolate(t)
	dir := testgit.Repo(t) // "initial", not a gitmoji commit
	commit := func(subject string) {
		testgit.WriteFile(t, filepath.Join(dir, "f"), subject)
		testgit.Git(t, dir, "add", ".")
		testgit.Git(t, dir, "commit", "--quiet", "-m", subject)
	}
	next := func() string {
		t.Helper()
		v, err := Next(dir, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	commit("📝 Docs")
	if v := next(); v != "" {
		t.Fatalf("docs only should not release, got %s", v)
	}
	commit("✨ First feature")
	if v := next(); v != "v0.1.0" {
		t.Fatalf("first release = %s", v)
	}
	testgit.Git(t, dir, "tag", "v0.1.0")
	if v := next(); v != "" {
		t.Fatalf("nothing since tag, got %s", v)
	}
	commit("🐛 Fix")
	commit("✅ Test")
	if v := next(); v != "v0.1.1" {
		t.Fatalf("patch = %s", v)
	}
	commit("💥 Break")
	if v := next(); v != "v0.2.0" {
		t.Fatalf("breaking before 1.0 = %s", v)
	}
	testgit.Git(t, dir, "tag", "v1.0.0")
	testgit.Git(t, dir, "tag", "not-a-version")
	commit("💥 Break again")
	var log strings.Builder
	if v, _ := Next(dir, &log); v != "v2.0.0" {
		t.Fatalf("breaking after 1.0 = %s\n%s", v, log.String())
	}
	if !strings.Contains(log.String(), "last release: v1.0.0") {
		t.Fatalf("log:\n%s", log.String())
	}

	if err := CheckForced(dir, "v1.0.0"); err == nil {
		t.Error("forced version equal to last release accepted")
	}
	if err := CheckForced(dir, "v1.1.0"); err != nil {
		t.Error(err)
	}
	if err := CheckForced(dir, "1.1.0"); err == nil {
		t.Error("forced version without v accepted")
	}
}
