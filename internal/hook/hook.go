// Package hook installs moreco's git post-checkout hook, which restores
// managed files into new worktrees.
//
// `git worktree add` runs post-checkout in the new worktree with an all-zero
// "previous HEAD". The hook recognizes that and runs `moreco hook
// post-checkout`, which pulls. Ordinary branch switches are ignored.
//
// Hooks live in the repository's common git directory, so one install covers
// every worktree. moreco adds a marked block to the hook script rather than
// owning the file, so it coexists with other post-checkout logic.
package hook

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bruno-brant/moreco/internal/gitx"
)

const (
	beginMarker = "# >>> moreco >>>"
	endMarker   = "# <<< moreco <<<"
	hookName    = "post-checkout"
)

// ErrManual means moreco will not edit the hook file itself; Snippet is what
// the user should add by hand.
type ErrManual struct {
	Reason  string
	File    string
	Snippet string
}

func (e *ErrManual) Error() string {
	return fmt.Sprintf("%s; add this to %s yourself:\n\n%s", e.Reason, e.File, e.Snippet)
}

// IsNullOID reports whether s is git's all-zero object id (SHA-1 or SHA-256).
func IsNullOID(s string) bool {
	return len(s) >= 40 && strings.Trim(s, "0") == ""
}

// Block returns the hook block that calls the moreco binary at exe (falling
// back to `moreco` on PATH if that file is gone).
func Block(exe string) string {
	exe = strings.ReplaceAll(filepath.ToSlash(exe), "'", `'\''`)
	return beginMarker + `
# Restores moreco-managed files (e.g. .vscode/launch.json) into new worktrees.
# Remove with ` + "`moreco hook uninstall`" + `.
case "$1" in ""|*[!0]*) ;; *)
  moreco_bin='` + exe + `'
  [ -x "$moreco_bin" ] || moreco_bin=moreco
  if command -v "$moreco_bin" >/dev/null 2>&1; then "$moreco_bin" hook post-checkout "$@" || true; fi ;;
esac
` + endMarker + "\n"
}

// File returns the path of the repository's post-checkout hook, and whether
// it is inside the repository's git directory (false when core.hooksPath
// points elsewhere, e.g. a hooks folder committed to the project).
func File(root string) (file string, private bool, err error) {
	dir, err := gitx.Run(root, "rev-parse", "--git-path", "hooks")
	if err != nil {
		return "", false, err
	}
	common, err := gitx.Run(root, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", false, err
	}
	dir, common = absUnder(root, dir), absUnder(root, common)
	rel, err := filepath.Rel(common, dir)
	private = err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	return filepath.Join(dir, hookName), private, nil
}

func absUnder(root, p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return filepath.Clean(p)
}

// Installed reports whether the hook block is present.
func Installed(root string) (bool, string, error) {
	file, _, err := File(root)
	if err != nil {
		return false, "", err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, file, nil
	}
	return err == nil && strings.Contains(string(data), beginMarker), file, err
}

// Install adds (or updates) the moreco block in the repository's
// post-checkout hook and returns the hook's path.
func Install(root, exe string) (string, error) {
	file, private, err := File(root)
	if err != nil {
		return "", err
	}
	block := Block(exe)
	if !private {
		return "", &ErrManual{Reason: "core.hooksPath points outside the repository's git directory (hooks there are usually shared with your team)", File: file, Snippet: block}
	}

	data, err := os.ReadFile(file)
	var content string
	switch {
	case errors.Is(err, fs.ErrNotExist):
		content = "#!/bin/sh\n" + block
	case err != nil:
		return "", err
	default:
		existing := string(data)
		if replaced, ok := replaceBlock(existing, block); ok {
			content = replaced
			break
		}
		first, rest, _ := strings.Cut(existing, "\n")
		if !isShellShebang(first) {
			return "", &ErrManual{Reason: "the existing post-checkout hook is not a shell script", File: file, Snippet: block}
		}
		// Right after the shebang, so an `exit` later in the script cannot
		// skip it. The block never exits and reads no input.
		content = first + "\n" + block + rest
	}

	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(file, []byte(content), 0o755); err != nil {
		return "", err
	}
	return file, os.Chmod(file, 0o755) // WriteFile keeps the mode of an existing file
}

// Uninstall removes the moreco block. The hook file is deleted if nothing but
// a shebang is left. It reports whether a block was found.
func Uninstall(root string) (string, bool, error) {
	file, _, err := File(root)
	if err != nil {
		return "", false, err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return file, false, nil
	}
	if err != nil {
		return "", false, err
	}
	content, ok := replaceBlock(string(data), "")
	if !ok {
		return file, false, nil
	}
	first, rest, _ := strings.Cut(content, "\n")
	if isShellShebang(first) && strings.TrimSpace(rest) == "" {
		return file, true, os.Remove(file)
	}
	return file, true, os.WriteFile(file, []byte(content), 0o755)
}

// replaceBlock swaps an existing moreco block for block.
func replaceBlock(s, block string) (string, bool) {
	i := strings.Index(s, beginMarker)
	if i < 0 {
		return s, false
	}
	j := strings.Index(s[i:], endMarker)
	if j < 0 {
		return s, false
	}
	end := i + j + len(endMarker)
	if end < len(s) && s[end] == '\n' {
		end++
	}
	return s[:i] + block + s[end:], true
}

func isShellShebang(line string) bool {
	if !strings.HasPrefix(line, "#!") {
		return false
	}
	f := strings.Fields(strings.TrimPrefix(line, "#!"))
	if len(f) == 0 {
		return false
	}
	interp := filepath.Base(f[0])
	if interp == "env" && len(f) > 1 {
		interp = f[1]
	}
	switch interp {
	case "sh", "bash", "dash", "zsh", "ksh", "ash":
		return true
	}
	return false
}
