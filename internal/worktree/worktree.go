// Package worktree reads and writes managed files in a project checkout and
// keeps moreco's per-worktree sync state.
package worktree

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bruno-brant/moreco/internal/gitx"
)

// Worktree is a checkout of a project.
type Worktree struct {
	Root string
}

// skipDirs are never searched for managed files. They hold other people's
// code (dependencies, which may ship their own .vscode folders), build
// output or tool caches: often large, and never editor configuration of the
// project's own. Only names that tools pick are listed, not ones a project
// might give its own code, like "build" or "deps".
var skipDirs = map[string]bool{
	".git": true,
	// JavaScript and TypeScript
	"node_modules": true, "bower_components": true, "jspm_packages": true,
	".yarn": true, ".pnpm-store": true, ".next": true, ".nuxt": true,
	".svelte-kit": true, ".turbo": true, ".parcel-cache": true, ".angular": true,
	// Python
	".venv": true, "venv": true, "__pycache__": true, "__pypackages__": true,
	".tox": true, ".nox": true, ".mypy_cache": true, ".pytest_cache": true,
	".ruff_cache": true,
	// Go, PHP (Composer) and Ruby vendored dependencies
	"vendor": true, ".bundle": true,
	// JVM
	".gradle": true, ".m2": true,
	// Apple platforms
	"Pods": true, "Carthage": true, "DerivedData": true,
	// Dart and Flutter, Elixir, Haskell, Elm
	".dart_tool": true, ".pub-cache": true, "_build": true,
	".stack-work": true, "dist-newstyle": true, "elm-stuff": true,
	// Infrastructure and environments
	".terraform": true, ".terragrunt-cache": true, ".direnv": true,
	".cache": true,
}

// isCacheDir reports whether dir is tagged as a cache by the Cache Directory
// Tagging convention, as Cargo does for Rust's target directory: a
// CACHEDIR.TAG file starting with this signature.
func isCacheDir(dir string) bool {
	f, err := os.Open(filepath.Join(dir, "CACHEDIR.TAG"))
	if err != nil {
		return false
	}
	defer f.Close()
	const signature = "Signature: 8a477f597d28d172789f06886806bc55"
	buf := make([]byte, len(signature))
	_, err = io.ReadFull(f, buf)
	return err == nil && string(buf) == signature
}

// Selector chooses the files Find returns (manifest.Repo is one).
type Selector interface {
	// Excludes reports whether to leave out the file or directory at rel.
	Excludes(rel string) bool
	// Names reports whether to search a directory moreco normally skips
	// (one of skipDirs, a tagged cache directory or a Go module cache),
	// called dir.
	Names(dir string) bool
	// Selects reports whether the file at rel is wanted. guarded[i] is true
	// when the i-th directory of rel is one moreco normally skips.
	Selects(rel string, guarded []bool) bool
}

// linkMode marks directory entries moreco treats as links: symlinks, and on
// Windows junctions, which Go reports as irregular files.
const linkMode = fs.ModeSymlink | fs.ModeIrregular

// Find returns the slash-separated paths, relative to the root, of the files
// sel selects. It does not descend into directories sel excludes, symlinked
// directories, nested git repositories and worktrees (directories with their
// own .git), which are separate checkouts, or, unless sel names them,
// skipDirs, cache directories (tagged with CACHEDIR.TAG, like Rust's target)
// and Go module caches.
//
// Selected paths that are links, or that sit directly in a linked directory
// (a .vscode linked to a shared folder, say), are returned in links instead:
// moreco never reads or writes through a link, since that would change the
// file it points to for everything else that links to it.
func (w *Worktree) Find(sel Selector) (found, links []string, err error) {
	guardedDirs := map[string]bool{} // skipped-by-default directories sel opened
	// guard returns rel's guarded flags for sel.Selects: which of the
	// directories above it are ones moreco normally skips.
	guard := func(rel string) []bool {
		if len(guardedDirs) == 0 {
			return nil
		}
		segs := strings.Split(rel, "/")
		g := make([]bool, len(segs))
		for i := range segs[:len(segs)-1] {
			g[i] = guardedDirs[strings.Join(segs[:i+1], "/")]
		}
		return g
	}
	err = filepath.WalkDir(w.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				return nil
			}
			return err
		}
		if p == w.Root {
			return nil
		}
		rel, err := filepath.Rel(w.Root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".git" || sel.Excludes(rel) {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
				return filepath.SkipDir
			}
			if skipDirs[d.Name()] || isCacheDir(p) || (d.Name() == "mod" && isGoModuleCache(p)) {
				if !sel.Names(d.Name()) {
					return filepath.SkipDir
				}
				guardedDirs[rel] = true
			}
			return nil
		}
		if d.Type()&linkMode != 0 {
			if sel.Selects(rel, guard(rel)) {
				links = append(links, rel)
				return nil
			}
			// A linked directory: report the selected files directly in it.
			entries, err := os.ReadDir(p)
			if err != nil {
				return nil // a linked file, or a dangling link
			}
			if skipDirs[d.Name()] || isCacheDir(p) || (d.Name() == "mod" && isGoModuleCache(p)) {
				guardedDirs[rel] = true
			}
			for _, e := range entries {
				if child := rel + "/" + e.Name(); sel.Selects(child, guard(child)) {
					links = append(links, child)
				}
			}
			return nil
		}
		if d.Type().IsRegular() && sel.Selects(rel, guard(rel)) {
			found = append(found, rel)
		}
		return nil
	})
	sort.Strings(found)
	sort.Strings(links)
	return found, links, err
}

// Linked reports whether rel, or any directory on the way to it from the root,
// is a link (see Find). Reading or writing rel would then go through the link.
// A path that does not exist is not linked.
func (w *Worktree) Linked(rel string) (bool, error) {
	p := w.Root
	for _, part := range strings.Split(rel, "/") {
		p = filepath.Join(p, part)
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if fi.Mode()&linkMode != 0 {
			return true, nil
		}
	}
	return false, nil
}

// isGoModuleCache reports whether dir, a directory named "mod", is a Go module
// cache: GOPATH/pkg/mod, which lies inside the worktree when GOPATH is the
// worktree itself (a GOPATH-style monorepo). It holds downloaded dependencies,
// and some of them ship their own .vscode files, which are not this project's
// configuration. Go always creates cache/download in it.
func isGoModuleCache(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, "cache", "download"))
	return err == nil && fi.IsDir()
}

// Tracked returns the subset of rels that the project's own git tracks.
// moreco leaves those alone: they are already shared through the project.
func (w *Worktree) Tracked(rels []string) (map[string]bool, error) {
	tracked := map[string]bool{}
	if len(rels) == 0 {
		return tracked, nil
	}
	args := append([]string{"ls-files", "-z", "--cached", "--"}, rels...)
	out, err := gitx.RunRaw(w.Root, nil, args...)
	if err != nil {
		return nil, err
	}
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			tracked[p] = true
		}
	}
	return tracked, nil
}

// Read returns the content of a file, or ok=false if it does not exist.
func (w *Worktree) Read(rel string) (data []byte, ok bool, err error) {
	data, err = os.ReadFile(w.path(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return data, err == nil, err
}

// Write writes a file, creating directories as needed.
func (w *Worktree) Write(rel string, data []byte) error {
	p := w.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

// Remove deletes a file and any directories it leaves empty (up to the root).
func (w *Worktree) Remove(rel string) error {
	p := w.path(rel)
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for dir := filepath.Dir(p); dir != w.Root && strings.HasPrefix(dir, w.Root); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			break // not empty
		}
	}
	return nil
}

func (w *Worktree) path(rel string) string { return filepath.Join(w.Root, filepath.FromSlash(rel)) }

// Roots returns the root directories of all worktrees of the repository,
// including this one.
func (w *Worktree) Roots() ([]string, error) {
	out, err := gitx.Run(w.Root, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			roots = append(roots, filepath.Clean(p))
		}
	}
	return roots, nil
}

// Branch returns the checked-out branch, or "detached".
func (w *Worktree) Branch() string {
	b, err := gitx.Run(w.Root, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil || b == "" {
		return "detached"
	}
	return b
}

// HasConflictMarkers reports whether data contains git-style conflict
// markers at the start of a line.
func HasConflictMarkers(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "<<<<<<< ") || strings.HasPrefix(line, ">>>>>>> ") {
			return true
		}
	}
	return false
}

// State is moreco's record of a worktree's last sync. It lives inside the
// worktree's private git directory, so every worktree has its own.
type State struct {
	Version int `json:"version"`
	// Folder is the store folder the worktree was synced with.
	Folder string `json:"folder"`
	// StoreCommit is the store commit of the last pull or push. The store
	// content at that commit is the merge base for the next pull.
	StoreCommit string `json:"storeCommit"`
	// Conflicts are files left with unresolved conflicts by a pull.
	Conflicts []string `json:"conflicts,omitempty"`
}

const stateFile = "moreco-state.json"

func (w *Worktree) statePath() (string, error) {
	p, err := gitx.Run(w.Root, "rev-parse", "--git-path", stateFile)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(w.Root, p)
	}
	return p, nil
}

// LoadState returns the worktree's state, or an empty one if it has never
// been synced.
func (w *Worktree) LoadState() (*State, error) {
	p, err := w.statePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return &State{Version: 1}, nil
	}
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return &s, nil
}

// SaveState writes the worktree's state.
func (w *Worktree) SaveState(s *State) error {
	p, err := w.statePath()
	if err != nil {
		return err
	}
	s.Version = 1
	sort.Strings(s.Conflicts)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
