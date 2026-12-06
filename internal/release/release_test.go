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
		{"♻️ Refactor ops", "", None, true},
		{"🔧 Tweak goreleaser", "", Patch, true},
		{"🧑‍💻 Improve dev experience", "", None, true}, // ZWJ sequence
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

func TestEmbeddedList(t *testing.T) {
	if len(Gitmojis) < 70 {
		t.Fatalf("only %d gitmojis loaded", len(Gitmojis))
	}
	for _, g := range Gitmojis {
		for _, subject := range []string{g.Emoji + " x", g.Code + " x", stripVS(g.Emoji) + " x"} {
			if _, emoji := Classify(Commit{Subject: subject}); emoji == "" {
				t.Errorf("%s (%s) not recognized in %q", g.Emoji, g.Code, subject)
			}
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

func TestCheckSubject(t *testing.T) {
	for _, ok := range []string{"✨ Add diff", ":bug: Fix it", "🚑️ Hotfix", "✨Add (tight)"} {
		if err := CheckSubject(ok); err != nil {
			t.Errorf("CheckSubject(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"Add diff", "feat: add diff", "✨", "✨  ", "", "🦄 Unicorn"} {
		if err := CheckSubject(bad); err == nil {
			t.Errorf("CheckSubject(%q) accepted", bad)
		}
	}
}

func TestLogRange(t *testing.T) {
	testgit.Isolate(t)
	dir := testgit.Repo(t)
	base := testgit.Git(t, dir, "rev-parse", "HEAD")
	testgit.Git(t, dir, "checkout", "--quiet", "-b", "topic")
	testgit.WriteFile(t, filepath.Join(dir, "a"), "a")
	testgit.Git(t, dir, "add", ".")
	testgit.Git(t, dir, "commit", "--quiet", "-m", "✨ One")
	testgit.Git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "Two", "-m", "body line")
	commits, err := Log(dir, base+"..HEAD", "--no-merges")
	if err != nil || len(commits) != 2 || commits[0].Subject != "Two" || commits[0].Body != "body line\n" || commits[1].Subject != "✨ One" {
		t.Fatalf("%+v %v", commits, err)
	}
}
