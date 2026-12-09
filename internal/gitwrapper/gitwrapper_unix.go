//go:build !windows

package gitwrapper

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func installAlias(self, alias string) error {
	return os.Symlink(self, alias)
}

func execGit(git string, args, env []string) int {
	// Replace the alias process so Git receives signals and its exit status is
	// preserved without keeping a second process around.
	if err := unix.Exec(git, append([]string{git}, args...), env); err != nil {
		fmt.Fprintf(os.Stderr, "Kluctl Git wrapper: %v\n", err)
	}
	return 1
}
