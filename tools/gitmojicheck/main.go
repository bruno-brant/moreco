// Command gitmojicheck fails when a pull request title or commit subject
// does not start with a gitmoji. Releases are versioned from gitmojis (see
// internal/release), so a commit without one would never trigger a release.
//
//	gitmojicheck -title "✨ Add moreco diff"
//	gitmojicheck -commits BASE..HEAD
//
// Used by .github/workflows/gitmoji.yml. In GitHub Actions, problems are
// also reported as annotations.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/bruno-brant/moreco/internal/release"
)

func main() {
	title := flag.String("title", "", "check this pull request title")
	commits := flag.String("commits", "", "check the subject of every non-merge commit in this range (BASE..HEAD)")
	flag.Parse()
	if (*title == "") == (*commits == "") {
		fmt.Fprintln(os.Stderr, "usage: gitmojicheck -title TITLE | -commits BASE..HEAD")
		os.Exit(2)
	}

	failed := 0
	if *title != "" {
		if err := release.CheckSubject(*title); err != nil {
			report("Pull request title", err)
			failed++
		} else {
			fmt.Println("ok: pull request title")
		}
	} else {
		list, err := release.Log(".", *commits, "--no-merges")
		if err != nil {
			fmt.Fprintln(os.Stderr, "gitmojicheck:", err)
			os.Exit(2)
		}
		for _, c := range list {
			if err := release.CheckSubject(c.Subject); err != nil {
				report("Commit "+c.Hash[:7], err)
				failed++
			} else {
				fmt.Printf("ok: %.7s %s\n", c.Hash, c.Subject)
			}
		}
	}
	if failed > 0 {
		fmt.Fprintf(os.Stderr, "\n%d problem(s). Commits and PR titles must start with a gitmoji: see CONTRIBUTING.md.\n", failed)
		os.Exit(1)
	}
}

func report(what string, err error) {
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		// Workflow command values must not contain raw newlines or '%'.
		msg := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(err.Error())
		fmt.Printf("::error title=%s has no gitmoji::%s\n", what, msg)
	}
	fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
}
