package ops

import (
	"strings"

	"github.com/bruno-brant/moreco/internal/udiff"
)

// DiffMode selects what Diff compares.
type DiffMode int

const (
	// DiffLocal compares the last sync with the worktree: the edits a push
	// would send.
	DiffLocal DiffMode = iota
	// DiffStore compares the last sync with the store: the changes a pull
	// would bring.
	DiffStore
)

// FileDiff is one changed file. Both sides are shown as they would appear in
// this worktree (path tokens expanded).
type FileDiff struct {
	Path     string
	Old, New udiff.File
}

// Unified renders the change as a git-style unified diff.
func (d FileDiff) Unified(context int) string { return udiff.Unified(d.Old, d.New, context) }

// Diff lists the files that changed since the last sync, in the worktree
// (DiffLocal) or in the store (DiffStore). paths, relative to cwd, limit the
// result to those files or directories.
func (x *Session) Diff(mode DiffMode, cwd string, paths []string) ([]FileDiff, error) {
	base, err := x.baseFiles()
	if err != nil {
		return nil, err
	}
	var other map[string][]byte
	var links []string
	if mode == DiffStore {
		other, err = x.store.ReadFolder(x.repo.Folder)
	} else {
		other, _, links, err = x.localFilesSince(base)
	}
	if err != nil {
		return nil, err
	}
	filter, err := x.relPaths(cwd, paths)
	if err != nil {
		return nil, err
	}

	isLink := set(links)
	var diffs []FileDiff
	for _, p := range union(base, other) {
		if !selected(p, filter) || isLink[p] {
			continue
		}
		o, ook := base[p]
		n, nok := other[p]
		if same(o, ook, n, nok) {
			continue
		}
		diffs = append(diffs, FileDiff{
			Path: p,
			Old:  udiff.File{Path: p, Data: x.codec.Decode(o), Exists: ook},
			New:  udiff.File{Path: p, Data: x.codec.Decode(n), Exists: nok},
		})
	}
	return diffs, nil
}

// selected reports whether p is one of filter or inside one of its
// directories. An empty filter selects everything.
func selected(p string, filter []string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, f := range filter {
		if f == "." || p == f || strings.HasPrefix(p, strings.TrimSuffix(f, "/")+"/") {
			return true
		}
	}
	return false
}
