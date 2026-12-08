package udiff

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExample(t *testing.T) {
	a := "{\n\t// debug\n\t\"port\": 9229,\n\t\"x\": 1,\n}\n"
	b := "{\n\t// debug\n\t\"port\": 9300,\n\t\"x\": 1,\n}\n"
	got := Unified(File{".vscode/launch.json", []byte(a), true}, File{".vscode/launch.json", []byte(b), true}, 3)
	want := `diff --git a/.vscode/launch.json b/.vscode/launch.json
--- a/.vscode/launch.json
+++ b/.vscode/launch.json
@@ -1,5 +1,5 @@
 {
 	// debug
-	"port": 9229,
+	"port": 9300,
 	"x": 1,
 }
`
	if got != want {
		t.Fatalf("got:\n%s", got)
	}
}

func TestSpecialCases(t *testing.T) {
	if Unified(File{"f", []byte("x\n"), true}, File{"f", []byte("x\n"), true}, 3) != "" {
		t.Error("identical files should give no diff")
	}
	added := Unified(File{"f", nil, false}, File{"f", []byte("a\nb"), true}, 3)
	if added != "diff --git a/f b/f\nnew file mode 100644\n--- /dev/null\n+++ b/f\n@@ -0,0 +1,2 @@\n+a\n+b\n\\ No newline at end of file\n" {
		t.Errorf("added:\n%s", added)
	}
	deleted := Unified(File{"f", []byte("a\n"), true}, File{"f", nil, false}, 3)
	if deleted != "diff --git a/f b/f\ndeleted file mode 100644\n--- a/f\n+++ /dev/null\n@@ -1 +0,0 @@\n-a\n" {
		t.Errorf("deleted:\n%s", deleted)
	}
	bin := Unified(File{"f", []byte("a\x00"), true}, File{"f", []byte("b\x00"), true}, 3)
	if !strings.Contains(bin, "Binary files a/f and b/f differ") {
		t.Errorf("binary:\n%s", bin)
	}
	empty := Unified(File{"f", nil, false}, File{"f", []byte{}, true}, 3)
	if empty != "diff --git a/f b/f\nnew file mode 100644\n" {
		t.Errorf("empty file:\n%q", empty)
	}
}

func TestHunksSplitAndMerge(t *testing.T) {
	var a, b []string
	for i := 1; i <= 30; i++ {
		a = append(a, fmt.Sprintf("line %d\n", i))
	}
	b = append(b, a...)
	b[1] = "changed 2\n"
	b[25] = "changed 26\n"
	got := Unified(File{"f", []byte(strings.Join(a, "")), true}, File{"f", []byte(strings.Join(b, "")), true}, 3)
	if strings.Count(got, "@@ -") != 2 || !strings.Contains(got, "@@ -1,5 +1,5 @@") || !strings.Contains(got, "@@ -23,7 +23,7 @@") {
		t.Fatalf("expected two hunks:\n%s", got)
	}
	b[8] = "changed 9\n" // 7 lines from line 2: within 2*context, so hunks merge
	got = Unified(File{"f", []byte(strings.Join(a, "")), true}, File{"f", []byte(strings.Join(b, "")), true}, 3)
	if strings.Count(got, "@@ -") != 2 || !strings.Contains(got, "@@ -1,12 +1,12 @@") {
		t.Fatalf("expected merged first hunk:\n%s", got)
	}
}

// TestGitApply checks random diffs by applying them with git.
func TestGitApply(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	rng := rand.New(rand.NewSource(1))
	gen := func() []byte {
		var s strings.Builder
		for n := rng.Intn(12); n > 0; n-- {
			s.WriteString(string(rune('a' + rng.Intn(4))))
			s.WriteByte('\n')
		}
		out := []byte(s.String())
		if len(out) > 0 && rng.Intn(4) == 0 {
			out = out[:len(out)-1] // no final newline
		}
		return out
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	for i := 0; i < 300; i++ {
		a, b := gen(), gen()
		aOK, bOK := true, true
		if len(a) == 0 && rng.Intn(2) == 0 {
			aOK = false
		}
		if len(b) == 0 && rng.Intn(2) == 0 && aOK {
			bOK = false
		}
		ctx := rng.Intn(4)
		patch := Unified(File{"f", a, aOK}, File{"f", b, bOK}, ctx)
		os.Remove(filepath.Join(dir, "f"))
		if aOK {
			os.WriteFile(filepath.Join(dir, "f"), a, 0o644)
		}
		if patch == "" {
			continue
		}
		os.WriteFile(filepath.Join(dir, "p.diff"), []byte(patch), 0o644)
		args := []string{"apply"}
		if ctx == 0 {
			args = append(args, "--unidiff-zero")
		}
		run(append(args, "p.diff")...)
		got, err := os.ReadFile(filepath.Join(dir, "f"))
		if bOK && (err != nil || string(got) != string(b)) || !bOK && err == nil {
			t.Fatalf("case %d: applying\n%s\nto %q gave %q (err %v), want %q", i, patch, a, got, err, b)
		}
	}
}
