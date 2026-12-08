// Package release works out the next semantic version from gitmoji commit
// messages since the last version tag.
//
// Bumps follow the "semver" field of the official gitmoji list (highest
// wins): 💥 (or a "BREAKING CHANGE:" footer) is major, ✨ minor, fixes,
// dependency and config changes (🐛 🚑️ 🔒️ ⚡️ 🩹 ⬆️ 🔧 ...) patch, and docs,
// tests, CI, refactors and anything not starting with a gitmoji call for no
// release.
//
// Before 1.0.0 a breaking change bumps the minor version, as is usual for
// 0.x releases; going to 1.0.0 is a deliberate, manual decision.
package release

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bruno-brant/moreco/internal/gitx"
)

// Bump is the kind of version increment a commit calls for.
type Bump int

const (
	None Bump = iota
	Patch
	Minor
	Major
)

func (b Bump) String() string {
	return [...]string{"none", "patch", "minor", "major"}[b]
}

// gitmojis.json is the official gitmoji list (https://gitmoji.dev, MIT
// licensed), trimmed to the fields used here. Its "semver" field says which
// version bump each gitmoji calls for.
//
//go:embed gitmojis.json
var gitmojisJSON []byte

// Gitmoji is one entry of the official list.
type Gitmoji struct {
	Emoji       string `json:"emoji"`
	Code        string `json:"code"`
	Description string `json:"description"`
	Semver      string `json:"semver"` // "major", "minor", "patch" or ""
}

// Gitmojis is the official gitmoji list.
var Gitmojis []Gitmoji

// prefixes maps each gitmoji, as emoji and as :shortcode:, to its bump.
// Emojis are stored without the U+FE0F variation selector, which commit
// messages may or may not include.
var prefixes = map[string]Bump{}

func init() {
	var doc struct{ Gitmojis []Gitmoji }
	if err := json.Unmarshal(gitmojisJSON, &doc); err != nil {
		panic("release: bad embedded gitmojis.json: " + err.Error())
	}
	Gitmojis = doc.Gitmojis
	for _, g := range Gitmojis {
		b := map[string]Bump{"major": Major, "minor": Minor, "patch": Patch}[g.Semver]
		prefixes[stripVS(g.Emoji)] = b
		prefixes[g.Code] = b
	}
}

func stripVS(s string) string { return strings.ReplaceAll(s, "\uFE0F", "") }

// Commit is a commit message.
type Commit struct {
	Hash, Subject, Body string
}

var breaking = regexp.MustCompile(`(?m)^BREAKING[ -]CHANGE:`)

// Classify returns the bump a commit calls for and the gitmoji it starts
// with ("" if it does not start with a known gitmoji).
func Classify(c Commit) (Bump, string) {
	subject := stripVS(strings.TrimSpace(c.Subject))
	var emoji string
	bump := None
	for g, b := range prefixes {
		if strings.HasPrefix(subject, g) && len(g) > len(emoji) {
			emoji, bump = g, b
		}
	}
	if breaking.MatchString(c.Body) {
		bump = Major
	}
	return bump, emoji
}

// Version is a release version vMAJOR.MINOR.PATCH.
type Version struct{ Major, Minor, Patch int }

var versionRE = regexp.MustCompile(`^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

// ParseVersion parses "vX.Y.Z". Pre-release and build suffixes are not used
// by this project and are rejected.
func ParseVersion(s string) (Version, error) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, fmt.Errorf("%q is not a version like v1.2.3", s)
	}
	var v Version
	v.Major, _ = strconv.Atoi(m[1])
	v.Minor, _ = strconv.Atoi(m[2])
	v.Patch, _ = strconv.Atoi(m[3])
	return v, nil
}

func (v Version) String() string { return fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch) }

// Less reports whether v sorts before o.
func (v Version) Less(o Version) bool {
	if v.Major != o.Major {
		return v.Major < o.Major
	}
	if v.Minor != o.Minor {
		return v.Minor < o.Minor
	}
	return v.Patch < o.Patch
}

// Apply returns the version after a bump. Before 1.0.0, a major bump only
// increments the minor version.
func (v Version) Apply(b Bump) Version {
	if b == Major && v.Major == 0 {
		b = Minor
	}
	switch b {
	case Major:
		return Version{v.Major + 1, 0, 0}
	case Minor:
		return Version{v.Major, v.Minor + 1, 0}
	case Patch:
		return Version{v.Major, v.Minor, v.Patch + 1}
	}
	return v
}

// First is the version of the first release.
var First = Version{0, 1, 0}

// LastTag returns the highest version tag reachable from HEAD.
func LastTag(dir string) (Version, bool, error) {
	out, err := gitx.Run(dir, "tag", "--list", "v*", "--merged", "HEAD")
	if err != nil {
		return Version{}, false, err
	}
	var versions []Version
	for _, t := range strings.Fields(out) {
		if v, err := ParseVersion(t); err == nil {
			versions = append(versions, v)
		}
	}
	if len(versions) == 0 {
		return Version{}, false, nil
	}
	sort.Slice(versions, func(i, j int) bool { return versions[j].Less(versions[i]) })
	return versions[0], true, nil
}

// CommitsSince returns the commits reachable from HEAD but not from tag
// (all commits if tag is "").
func CommitsSince(dir, tag string) ([]Commit, error) {
	rev := "HEAD"
	if tag != "" {
		rev = tag + "..HEAD"
	}
	return Log(dir, rev)
}

// Log returns the commits in a git revision range (e.g. "base..head"),
// newest first. Extra git log options may follow the range.
func Log(dir, rev string, opts ...string) ([]Commit, error) {
	args := append([]string{"log", "--format=%H%x00%s%x00%b%x1e"}, opts...)
	out, err := gitx.RunRaw(dir, nil, append(args, rev, "--")...)
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, rec := range strings.Split(string(out), "\x1e") {
		f := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x00", 3)
		if len(f) == 3 {
			commits = append(commits, Commit{Hash: f[0], Subject: f[1], Body: f[2]})
		}
	}
	return commits, nil
}

// CheckSubject reports whether a commit subject or pull request title
// starts with a gitmoji followed by a summary.
func CheckSubject(subject string) error {
	_, emoji := Classify(Commit{Subject: subject})
	if emoji == "" {
		return fmt.Errorf("%q does not start with a gitmoji (e.g. \"✨ Add a feature\", \"🐛 Fix a bug\"; see https://gitmoji.dev)", subject)
	}
	rest := strings.TrimSpace(strings.TrimPrefix(stripVS(strings.TrimSpace(subject)), emoji))
	if rest == "" {
		return fmt.Errorf("%q has a gitmoji but no summary", subject)
	}
	return nil
}

// Next returns the version to release for the repository in dir, or "" if
// nothing since the last tag calls for a release. It explains its decision
// on log.
func Next(dir string, log io.Writer) (string, error) {
	last, ok, err := LastTag(dir)
	if err != nil {
		return "", err
	}
	tag := ""
	if ok {
		tag = last.String()
		fmt.Fprintf(log, "last release: %s\n", tag)
	} else {
		fmt.Fprintln(log, "no release yet")
	}
	commits, err := CommitsSince(dir, tag)
	if err != nil {
		return "", err
	}
	bump := None
	for _, c := range commits {
		b, emoji := Classify(c)
		note := b.String()
		if emoji == "" {
			note += ", not a gitmoji commit"
		}
		fmt.Fprintf(log, "  %.7s %-6s %s (%s)\n", c.Hash, b, c.Subject, note)
		if b > bump {
			bump = b
		}
	}
	if bump == None {
		fmt.Fprintln(log, "nothing to release")
		return "", nil
	}
	next := First
	if ok {
		next = last.Apply(bump)
	}
	fmt.Fprintf(log, "%s bump: next release %s\n", bump, next)
	return next.String(), nil
}

// CheckForced validates a manually chosen version: well formed and above the
// last release.
func CheckForced(dir, version string) error {
	v, err := ParseVersion(version)
	if err != nil {
		return err
	}
	last, ok, err := LastTag(dir)
	if err != nil {
		return err
	}
	if ok && !last.Less(v) {
		return fmt.Errorf("%s is not above the last release %s", v, last)
	}
	return nil
}
