package jinja2

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/kluctl/go-embed-python/python"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExternalPython(t *testing.T) {
	rndName := fmt.Sprintf("test-%d", rand.Uint32())
	ep, err := python.NewEmbeddedPython(rndName)
	assert.NoError(t, err)

	j2 := newJinja2(t, WithPython(ep))
	t1 := newTemplateFile(t, `{{ "a" }}`)

	r1, err := j2.RenderFile(t1)
	assert.NoError(t, err)
	assert.Equal(t, "a", r1)
}

func TestSystemPython(t *testing.T) {
	ep := python.NewPython()
	if _, err := ep.GetExePath(); err != nil {
		t.Skipf("skipping due to missing python binary")
	}

	j2, err := newJinja2WithErr(t, WithPython(ep))
	if err != nil {
		if strings.Contains(err.Error(), "must be at least "+minimumPythonVersion.String()) {
			t.Skipf("skipping due to unsupported system Python: %v", err)
		}
		t.Fatal(err)
	}
	t1 := newTemplateFile(t, `{{ "a" }}`)

	r1, err := j2.RenderFile(t1)
	assert.NoError(t, err)
	assert.Equal(t, "a", r1)
}

func TestPythonVersionCheckReportsStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires /bin/sh")
	}

	home := t.TempDir()
	binDir := filepath.Join(home, "bin")
	path := filepath.Join(binDir, "python3")
	const diagnostic = "error while loading shared libraries: failed to map segment from shared object"
	require.NoError(t, os.Mkdir(binDir, 0o700))
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\necho '"+diagnostic+"' >&2\nexit 127\n"), 0o700))

	j2 := Jinja2{ep: python.NewPython(python.WithPythonHome(home))}
	err := j2.checkPythonVersion()
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	assert.Equal(t, 127, exitErr.ExitCode())
	assert.ErrorContains(t, err, "failed to check Python version")
	assert.ErrorContains(t, err, path)
	assert.ErrorContains(t, err, "exit status 127")
	assert.ErrorContains(t, err, diagnostic)
}

func TestSystemPythonVersion(t *testing.T) {
	backup := minimumPythonVersion
	t.Cleanup(func() {
		minimumPythonVersion = backup
	})

	minimumPythonVersion = semver.MustParse("10.0.0")

	ep := python.NewPython()
	if _, err := ep.GetExePath(); err != nil {
		t.Skipf("skipping due to missing python binary")
	}

	_, err := newJinja2WithErr(t, WithPython(ep))
	assert.ErrorContains(t, err, "must be at least 10.0.0")
}
