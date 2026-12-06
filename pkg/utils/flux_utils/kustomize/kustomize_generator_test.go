package kustomize

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kluctl/kluctl/v2/internal/gitwrapper"
)

func TestMain(m *testing.M) {
	// Let the wrapper invoke the current test binary as Git, just as Kluctl
	// dispatches to its internal Git subcommand during a real build.
	if code, handled := gitwrapper.Dispatch(os.Args); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func TestRemoteBaseWithGitWrapper(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)

	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command(git, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	newRepo := func(name string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), name+".git")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		runGit(dir, "init")
		runGit(dir, "config", "user.name", "Kluctl Test")
		runGit(dir, "config", "user.email", "test@example.invalid")
		return dir
	}

	repo := newRepo("base")
	writeKustomization(t, repo, "configmap.yaml")
	commit := func(name string) {
		t.Helper()
		manifest := fmt.Sprintf("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: %s\n", name)
		if err := os.WriteFile(filepath.Join(repo, "configmap.yaml"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		runGit(repo, "add", ".")
		runGit(repo, "commit", "-m", name)
	}
	commit("pinned")
	sha := runGit(repo, "rev-parse", "HEAD")
	runGit(repo, "branch", "pinned-branch")
	runGit(repo, "tag", "pinned-tag")
	commit("latest")

	outer := newRepo("outer")
	writeKustomization(t, outer, fileRepoURL(repo, "ref=pinned-tag"))
	runGit(outer, "add", ".")
	runGit(outer, "commit", "-m", "valid nested base")
	runGit(outer, "tag", "valid")
	writeKustomization(t, outer, fileRepoURL(repo, "version=%2D"))
	runGit(outer, "add", ".")
	runGit(outer, "commit", "-m", "invalid nested base")

	cleanup, err := gitwrapper.Install()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	if wrappedGit, err := exec.LookPath("git"); err != nil || wrappedGit == git {
		t.Fatalf("expected the Git wrapper, got %q: %v", wrappedGit, err)
	}

	for _, tc := range []struct{ name, repo, query, want string }{
		{"default", repo, "", "latest"},
		{"branch", repo, "ref=pinned-branch", "pinned"},
		{"tag", repo, "ref=pinned-tag", "pinned"},
		{"commit", repo, "ref=" + sha, "pinned"},
		{"version alias", repo, "version=pinned-tag", "pinned"},
		{"option-like ref", repo, "ref=-", ""},
		{"encoded option-like ref", repo, "ref=%2D", ""},
		{"option-like version alias", repo, "version=%2D", ""},
		{"nested base", outer, "ref=valid", "pinned"},
		{"option-like ref in nested base", outer, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeKustomization(t, root, fileRepoURL(tc.repo, tc.query))
			rm, err := SecureBuild(root, root, true)
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "invalid remote Git ref: must not begin with '-'") {
					t.Fatalf("expected a ref validation error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if resources := rm.Resources(); len(resources) != 1 || resources[0].GetName() != tc.want {
				t.Fatalf("expected one ConfigMap named %q, got %v", tc.want, rm.AllIds())
			}
		})
	}
}

func fileRepoURL(repo, query string) string {
	path := filepath.ToSlash(repo)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: query}
	return u.String()
}

func writeKustomization(t *testing.T, dir, resource string) {
	t.Helper()
	yaml := fmt.Sprintf("apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n- %q\n", resource)
	if err := os.WriteFile(filepath.Join(dir, "kustomization.yaml"), []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
}
