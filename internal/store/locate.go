package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bruno-brant/moreco/internal/repoid"
)

// Local lists the store clones on this machine: the default one, then those
// under <user cache dir>/moreco/stores, then the one in $MORECO_STORE.
// Directories that aren't stores are left out.
func Local() ([]*Store, error) {
	root, err := Root()
	if err != nil {
		return nil, err
	}
	dirs := []string{filepath.Join(root, "store")}
	entries, err := os.ReadDir(filepath.Join(root, "stores"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(root, "stores", e.Name()))
		}
	}
	if env, err := EnvDir(); err != nil {
		return nil, err
	} else if env != "" {
		dirs = append(dirs, env)
	}

	var stores []*Store
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d] {
			continue
		}
		seen[d] = true
		if s, err := Open(d); err == nil {
			stores = append(stores, s)
		}
	}
	return stores, nil
}

// FindLocal returns the local clone of the store at remote, compared in
// normalized form (so the SSH and HTTPS spellings match), or nil.
func FindLocal(remote string) (*Store, error) {
	stores, err := Local()
	if err != nil {
		return nil, err
	}
	want := repoid.NormalizeRemote(remote)
	for _, s := range stores {
		if u, err := s.RemoteURL(); err == nil && repoid.NormalizeRemote(u) == want {
			return s, nil
		}
	}
	return nil, nil
}

// DirFor is where a store for remote is cloned when the default location
// already holds another store: <user cache dir>/moreco/stores/<name>, the
// name made from the normalized remote.
func DirFor(remote string) (string, error) {
	root, err := Root()
	if err != nil {
		return "", err
	}
	name := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
			return r
		}
		return '_'
	}, strings.TrimPrefix(repoid.NormalizeRemote(remote), "file:"))
	name = strings.Trim(name, "_.")
	if name == "" {
		name = "store"
	}
	return filepath.Join(root, "stores", name), nil
}
