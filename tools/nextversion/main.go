// Command nextversion prints the next release version of the repository in
// the current directory, worked out from gitmoji commits since the last
// version tag, or nothing if no release is due. With -force it validates and
// prints the given version instead. Its reasoning goes to stderr.
//
// Used by .github/workflows/release.yml.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/bruno-brant/moreco/internal/release"
)

func main() {
	force := flag.String("force", "", "release this version (vX.Y.Z) instead of computing one")
	flag.Parse()
	if err := run(*force); err != nil {
		fmt.Fprintln(os.Stderr, "nextversion:", err)
		os.Exit(1)
	}
}

func run(force string) error {
	if force != "" {
		if err := release.CheckForced(".", force); err != nil {
			return err
		}
		fmt.Println(force)
		return nil
	}
	v, err := release.Next(".", os.Stderr)
	if err != nil {
		return err
	}
	if v != "" {
		fmt.Println(v)
	}
	return nil
}
