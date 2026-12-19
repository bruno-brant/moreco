package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"

	"github.com/bruno-brant/moreco/internal/gitx"
	"github.com/bruno-brant/moreco/internal/manifest"
	"github.com/bruno-brant/moreco/internal/repoid"
	"github.com/bruno-brant/moreco/internal/store"
)

// storeConfigKey is the git config key, in the project's repository, that
// names the store clone the project is linked in. Worktrees share it.
const storeConfigKey = "moreco.store"

// Why chooseStore picked a store, as `moreco info` shows it.
const (
	byEnv     = "$MORECO_STORE"
	byConfig  = "git config " + storeConfigKey
	byListing = "the store that lists this repository"
	byOnly    = "the only store"
	byDefault = "the default store"
)

// chooseStore opens the store for the repository at dir (any directory
// works outside one), and says why it was chosen:
//
//  1. $MORECO_STORE;
//  2. git config moreco.store, which `moreco link` writes;
//  3. the one local store whose manifest lists the repository;
//  4. the default store, or the only local one.
func chooseStore(dir string) (*store.Store, string, error) {
	if env, err := store.EnvDir(); err != nil {
		return nil, "", err
	} else if env != "" {
		s, err := store.Open(env)
		return s, byEnv, err
	}
	if d, err := gitx.Run(dir, "config", "--get", storeConfigKey); err == nil && d != "" {
		s, err := store.Open(d)
		if err != nil {
			return nil, "", fmt.Errorf("git config %s is %s, which isn't a moreco store (%v); run `moreco link <store-remote>`", storeConfigKey, d, err)
		}
		return s, byConfig, nil
	}

	stores, err := store.Local()
	if err != nil {
		return nil, "", err
	}
	if id, err := repoid.Identify(dir); err == nil && len(stores) > 1 {
		if s, err := storeListing(stores, id); s != nil || err != nil {
			return s, byListing, err
		}
	}
	def, err := store.DefaultDir()
	if err != nil {
		return nil, "", err
	}
	if _, err := os.Stat(def); err != nil && len(stores) == 1 {
		return stores[0], byOnly, nil
	}
	s, err := store.Open(def)
	return s, byDefault, err
}

// storeListing returns the one store whose manifest lists id, preferring a
// match by remote over one by history; nil if none does.
func storeListing(stores []*store.Store, id repoid.Identity) (*store.Store, error) {
	var byRemote, byHistory []*store.Store
	for _, s := range stores {
		m, err := s.Manifest()
		if err != nil {
			continue
		}
		switch _, kind, err := m.Find(id); {
		case errors.Is(err, manifest.ErrNotLinked):
		case err == nil && kind == manifest.ByRootCommit:
			byHistory = append(byHistory, s)
		default:
			byRemote = append(byRemote, s)
		}
	}
	for _, found := range [][]*store.Store{byRemote, byHistory} {
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		}
		return nil, fmt.Errorf("several stores list this repository (%s); pick one with `moreco link <store-remote>`", strings.Join(storeRemotes(found), ", "))
	}
	return nil, nil
}

// initDir is where `moreco link remote` (or init) clones the store: $MORECO_STORE,
// an existing clone of remote, the default location if it is free, or a
// directory of its own under <user cache dir>/moreco/stores.
func initDir(remote string) (string, error) {
	if env, err := store.EnvDir(); env != "" || err != nil {
		return env, err
	}
	if s, err := store.FindLocal(remote); s != nil || err != nil {
		if s == nil {
			return "", err
		}
		return s.Dir, nil
	}
	def, err := store.DefaultDir()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(def); errors.Is(err, os.ErrNotExist) {
		return def, nil
	}
	return store.DirFor(remote)
}

// rememberStore records s in the repository's git config, so that every
// later command, in any of its worktrees, uses it.
func rememberStore(root string, s *store.Store) error {
	if d, err := gitx.Run(root, "config", "--local", "--get", storeConfigKey); err == nil && d == s.Dir {
		return nil
	}
	_, err := gitx.Run(root, "config", "--local", storeConfigKey, s.Dir)
	return err
}

// linkStore is the store `moreco link` links the current repository to: the
// one named by remote (cloned first if this machine doesn't have it), or
// the one chooseStore picks. A project no store knows yet, on a machine
// with several stores, gets a question, or an error without a terminal.
func linkStore(out io.Writer, remote string) (*store.Store, error) {
	if remote != "" {
		s, err := store.FindLocal(remote)
		if s != nil || err != nil {
			return s, err
		}
		dir, err := initDir(remote)
		if err != nil {
			return nil, err
		}
		if s, err = store.Init(remote, dir); err != nil {
			return nil, err
		}
		fmt.Fprintf(out, "store ready at %s (branch %s)\n", s.Dir, s.Branch)
		return s, nil
	}

	s, why, err := chooseStore(".")
	if err != nil || (why != byDefault && why != byOnly) {
		return s, err
	}
	stores, err := store.Local()
	if err != nil || len(stores) < 2 {
		return s, err
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil, fmt.Errorf("this machine has %d stores and none lists this repository yet: pick one with `moreco link <store-remote>` (%s)", len(stores), strings.Join(storeRemotes(stores), ", "))
	}
	return pickStore(os.Stdin, os.Stderr, stores)
}

// pickStore asks which of stores to use, by number; the first is the default.
func pickStore(in io.Reader, out io.Writer, stores []*store.Store) (*store.Store, error) {
	fmt.Fprintln(out, "No store lists this repository yet. Which one should it go to?")
	for i, r := range storeRemotes(stores) {
		fmt.Fprintf(out, "  %d) %s\n", i+1, r)
	}
	answers := bufio.NewReader(in)
	for {
		fmt.Fprintf(out, "Store [1-%d, default 1]: ", len(stores))
		answer, err := answers.ReadString('\n')
		answer = strings.TrimSpace(answer)
		if answer == "" {
			if err != nil {
				return nil, errors.New("no store chosen")
			}
			return stores[0], nil
		}
		if n, convErr := strconv.Atoi(answer); convErr == nil && n >= 1 && n <= len(stores) {
			return stores[n-1], nil
		}
		if err != nil {
			return nil, fmt.Errorf("no store numbered %q", answer)
		}
		fmt.Fprintf(out, "Type a number from 1 to %d.\n", len(stores))
	}
}

// storeRemotes lists the stores' remotes, or their directories when a
// remote can't be read.
func storeRemotes(stores []*store.Store) []string {
	var rs []string
	for _, s := range stores {
		r, err := s.RemoteURL()
		if err != nil || r == "" {
			r = s.Dir
		}
		rs = append(rs, r)
	}
	return rs
}
