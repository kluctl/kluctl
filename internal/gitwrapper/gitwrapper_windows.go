package gitwrapper

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
)

func installAlias(self, alias string) error {
	// Hard links do not require symlink privileges on Windows. The executable
	// and the temp directory may be on different volumes, so fall back to a copy.
	if err := os.Link(self, alias); err == nil {
		return nil
	}
	src, err := os.Open(self)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(alias, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return errors.Join(err, dst.Close())
}

func execGit(git string, args, env []string) int {
	cmd := exec.Command(git, args...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exitErr):
		return exitErr.ExitCode()
	default:
		fmt.Fprintf(os.Stderr, "Kluctl Git wrapper: %v\n", err)
		return 1
	}
}
