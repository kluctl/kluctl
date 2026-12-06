package git

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	formatcfg "github.com/go-git/go-git/v6/plumbing/format/config"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/kluctl/kluctl/lib/git/auth"
	"github.com/kluctl/kluctl/lib/git/types"
	"github.com/stretchr/testify/require"
)

func TestMirroredGitRepoSHA256(t *testing.T) {
	sourceDir := t.TempDir()
	branch := plumbing.NewBranchReferenceName("main")
	source, err := git.PlainInit(sourceDir, false, git.WithObjectFormat(formatcfg.SHA256), git.WithDefaultBranch(branch))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, source.Close()) })
	worktree, err := source.Worktree()
	require.NoError(t, err)

	const filename = "config.yaml"
	commitFile := func(content string) string {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(sourceDir, filename), []byte(content), 0o600))
		_, err := worktree.Add(filename)
		require.NoError(t, err)
		id, err := worktree.Commit("Update config", &git.CommitOptions{
			Author: &object.Signature{Name: "Test", Email: "test@example.com", When: time.Unix(1, 0)},
		})
		require.NoError(t, err)
		require.Len(t, id.String(), 64)
		return id.String()
	}

	// Use a local transport so the mirror and checkout can be exercised without a server.
	remote := types.GitUrl{URL: url.URL{Scheme: "file", Path: filepath.ToSlash(sourceDir)}}
	mirror, err := NewMirroredGitRepo(t.Context(), remote, t.TempDir(), nil, &auth.GitAuthProviders{})
	require.NoError(t, err)
	require.NoError(t, mirror.Lock())
	t.Cleanup(func() { require.NoError(t, mirror.Unlock()) })

	for _, content := range []string{"version: 1\n", "version: 2\n"} {
		id := commitFile(content)
		require.NoError(t, mirror.Update())
		refs, err := mirror.RemoteRefHashesMap()
		require.NoError(t, err)
		require.Equal(t, id, refs[branch.String()])

		checkoutDir := t.TempDir()
		require.NoError(t, mirror.CloneProjectByCommit(id, checkoutDir))
		checkedOut, err := os.ReadFile(filepath.Join(checkoutDir, filename))
		require.NoError(t, err)
		require.Equal(t, content, string(checkedOut))
	}
}
