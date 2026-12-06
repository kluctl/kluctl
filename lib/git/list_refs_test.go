package git

import (
	"testing"

	"github.com/kluctl/kluctl/lib/git/types"
)

func TestBuildUploadPackCommand(t *testing.T) {
	for _, tc := range []struct {
		name, url, want string
	}{
		{"plain path", "ssh://git@git.example/team/repo.git", `git-upload-pack '/team/repo.git'`},
		{"spaces and punctuation", "ssh://git@git.example/team/R%26D%20%28pilot%29.git", `git-upload-pack '/team/R&D (pilot).git'`},
		{"apostrophe and exclamation mark", "ssh://git@git.example/team/O%27Brien%21.git", `git-upload-pack '/team/O'\''Brien'\!'.git'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := types.ParseGitUrl(tc.url)
			if err != nil {
				t.Fatal(err)
			}
			if got := buildUploadPackCommand(u.Path); got != tc.want {
				t.Errorf("upload-pack command = %q, want %q", got, tc.want)
			}
		})
	}
}
