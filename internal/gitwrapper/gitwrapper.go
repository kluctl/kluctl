// Package gitwrapper interposes on the Git subprocesses of embedded Kustomize.
package gitwrapper

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const (
	// Subcommand is handled before normal Kluctl command initialization.
	Subcommand    = "__git-wrapper"
	realGitEnv    = "KLUCTL_INTERNAL_REAL_GIT"
	wrapperDirEnv = "KLUCTL_INTERNAL_GIT_WRAPPER_DIR"
)

// Install prepends a private directory containing Kluctl under the name git.
// This sets process-wide state and must run once, at CLI startup, before builds.
func Install() (cleanup func(), err error) {
	git, err := exec.LookPath("git")
	if errors.Is(err, exec.ErrNotFound) {
		return func() {}, nil // Local builds do not need Git.
	}
	if err != nil {
		return nil, err
	}
	git, err = filepath.Abs(git)
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// Child Kluctl commands can reuse the parent's wrapper instead of wrapping
	// it again. A Git on PATH that is Kluctl without this setup is an error.
	if filepath.Dir(git) == os.Getenv(wrapperDirEnv) && filepath.IsAbs(os.Getenv(realGitEnv)) {
		return func() {}, nil
	}
	if sameExecutable(git, self) {
		return nil, errors.New("git resolves to the Kluctl executable")
	}

	tempRoot, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, err
	}
	if strings.ContainsRune(tempRoot, os.PathListSeparator) {
		return nil, errors.New("temporary directory cannot be added to PATH")
	}
	dir, err := os.MkdirTemp(tempRoot, "kluctl-git-wrapper-")
	if err != nil {
		return nil, err
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	if err := installAlias(self, filepath.Join(dir, gitName())); err != nil {
		cleanup()
		return nil, err
	}

	path := dir
	if oldPath := os.Getenv("PATH"); oldPath != "" {
		path += string(os.PathListSeparator) + oldPath
	}
	for _, v := range []struct{ key, value string }{
		{realGitEnv, git},
		{wrapperDirEnv, dir},
		{"PATH", path},
	} {
		old, existed := os.LookupEnv(v.key)
		if err := os.Setenv(v.key, v.value); err != nil {
			cleanup()
			return nil, err
		}
		previousCleanup := cleanup
		cleanup = func() {
			if existed {
				_ = os.Setenv(v.key, old)
			} else {
				_ = os.Unsetenv(v.key)
			}
			previousCleanup()
		}
	}
	return cleanup, nil
}

func gitName() string {
	if runtime.GOOS == "windows" {
		return "git.exe"
	}
	return "git"
}

func sameExecutable(a, b string) bool {
	aInfo, aErr := os.Stat(a)
	bInfo, bErr := os.Stat(b)
	return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
}

// Dispatch handles both the Git alias and the internal Kluctl subcommand.
func Dispatch(argv []string) (exitCode int, handled bool) {
	if len(argv) == 0 {
		return 0, false
	}
	args := argv[1:]
	if !strings.EqualFold(filepath.Base(argv[0]), gitName()) {
		if len(args) == 0 || args[0] != Subcommand {
			return 0, false
		}
		args = args[1:]
	}

	args, err := rewriteArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, true
	}
	git := os.Getenv(realGitEnv)
	self, err := os.Executable()
	if err != nil || !filepath.IsAbs(git) || sameExecutable(git, self) {
		fmt.Fprintln(os.Stderr, "Kluctl Git wrapper: real Git executable is not configured")
		return 1, true
	}

	return execGit(git, args, gitEnv()), true
}

func gitEnv() []string {
	// Git may spawn its own Git subprocesses (e.g. for submodule updates).
	// Those are not Kustomize invocations and must see the original Git.
	dir := os.Getenv(wrapperDirEnv)
	path := slices.DeleteFunc(strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)), func(entry string) bool {
		return dir != "" && entry == dir
	})
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "PATH") || key == realGitEnv || key == wrapperDirEnv
	})
	return append(env, "PATH="+strings.Join(path, string(os.PathListSeparator)))
}

func rewriteArgs(args []string) ([]string, error) {
	// Match only the invocations emitted by Kustomize v0.21 and Kluctl's
	// status check. Do not pass unknown forms through: a Kustomize upgrade
	// that changes the invocation must fail rather than lose protection.
	switch {
	case len(args) == 4 && slices.Equal(args[:2], []string{"fetch", "--depth=1"}):
		if strings.HasPrefix(args[3], "-") {
			return nil, errors.New("invalid remote Git ref: must not begin with '-'")
		}
		return []string{"fetch", "--depth=1", "--end-of-options", args[2], args[3]}, nil
	case len(args) == 4 && slices.Equal(args[:3], []string{"remote", "add", "origin"}):
		return []string{"remote", "add", "--", "origin", args[3]}, nil
	case slices.Equal(args, []string{"init"}),
		slices.Equal(args, []string{"checkout", "FETCH_HEAD"}),
		slices.Equal(args, []string{"submodule", "update", "--init", "--recursive"}),
		slices.Equal(args, []string{"status", "--porcelain"}),
		slices.Equal(args, []string{"--version"}):
		return args, nil
	default:
		return nil, errors.New("Kluctl Git wrapper: unsupported Git invocation")
	}
}
