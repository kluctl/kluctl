package e2e

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/go-git/go-git/v6"
	"github.com/kluctl/kluctl/lib/go-jinja2"
	"github.com/kluctl/kluctl/v2/pkg/kluctl_jinja2"
	"github.com/stretchr/testify/require"
)

func TestJinjaLoadLatestGitSha(t *testing.T) {
	t.Parallel()

	// empty repo (no commit)
	tmp := t.TempDir()
	gr, err := git.PlainInit(tmp, false)
	require.NoError(t, err)
	t.Cleanup(func() { _ = gr.Close() })

	cfg, err := gr.Config()
	require.NoError(t, err)
	cfg.User.Name = "Test User"
	cfg.User.Email = "no@mail.com"
	cfg.Author.Email = cfg.User.Email
	cfg.Author.Name = cfg.User.Name
	cfg.Committer.Name = cfg.User.Name
	cfg.Committer.Email = cfg.User.Email
	err = gr.SetConfig(cfg)
	require.NoError(t, err)

	w, err := gr.Worktree()
	require.NoError(t, err)

	// create file and commit
	filename := "README.md"
	err = os.WriteFile(filepath.Join(tmp, filename), []byte("Hello World!"), 0644)
	require.NoError(t, err)
	_, err = w.Add(filename)
	require.NoError(t, err)
	c, err := w.Commit("initial", &git.CommitOptions{})
	require.NoError(t, err)

	searchDir := tmp
	if runtime.GOOS != "windows" {
		// Exercise discovery through an alias even when the system temp path has no symlinks.
		searchDir = filepath.Join(t.TempDir(), "repo-link")
		if err := os.Symlink(tmp, searchDir); err != nil {
			t.Fatal(err)
		}
	}

	// A newer commit to another file must not affect the result.
	err = os.WriteFile(filepath.Join(tmp, "other.md"), []byte("Other file"), 0644)
	require.NoError(t, err)
	_, err = w.Add("other.md")
	require.NoError(t, err)
	_, err = w.Commit("unrelated", &git.CommitOptions{})
	require.NoError(t, err)

	renderer, err := kluctl_jinja2.NewRenderer(t.Context(), kluctl_jinja2.RendererOptions{
		Strict:                true,
		ExperimentalMiniJinja: useMiniJinja(),
	})
	require.NoError(t, err)
	t.Cleanup(renderer.Close)

	s, err := renderer.RenderString("{{ load_latest_git_commit('./README.md') }} {{ load_latest_git_commit('./README.md', sha_len=8) }}", jinja2.WithSearchDir(searchDir))
	require.NoError(t, err)
	require.Equal(t, c.String()+" "+c.String()[:8], s)
}
