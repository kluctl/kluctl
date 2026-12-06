package git

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/protocol/packp"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/storage/memory"
	auth2 "github.com/kluctl/kluctl/lib/git/auth"
	ssh_pool "github.com/kluctl/kluctl/lib/git/ssh-pool"
	"github.com/kluctl/kluctl/lib/git/types"
)

var uploadPackPathEscaper = strings.NewReplacer("'", `'\''`, "!", `'\!'`)

// buildUploadPackCommand quotes the path as one shell argument, using Git's
// sq_quote_buf convention for compatibility with git-shell.
func buildUploadPackCommand(path string) string {
	return transport.UploadPackService + " '" + uploadPackPathEscaper.Replace(path) + "'"
}

// ListRemoteRefsFastSsh will reuse existing ssh connections from a pool
func ListRemoteRefsFastSsh(ctx context.Context, url types.GitUrl, sshPool *ssh_pool.SshPool, auth auth2.AuthMethodAndCA) ([]*plumbing.Reference, error) {
	var portInt int64 = 22
	if url.Port() != "" {
		var err error
		portInt, err = strconv.ParseInt(url.Port(), 10, 32)
		if err != nil {
			return nil, err
		}
	}

	s, err := sshPool.GetSession(ctx, url.Hostname(), int(portInt), auth)
	if err != nil {
		return nil, err
	}
	defer s.Close()

	cmd := buildUploadPackCommand(url.Path)

	stdout := bytes.NewBuffer(nil)
	stderr := bytes.NewBuffer(nil)
	stdin := bytes.NewBuffer([]byte("0000\n"))

	s.Session.Stdout = stdout
	s.Session.Stderr = stderr
	s.Session.Stdin = stdin

	err = s.Session.Run(cmd)
	if err != nil {
		return nil, fmt.Errorf("git-upload-pack failed: %w\nstderr=%s", err, stderr.String())
	}

	var ar packp.AdvRefs
	err = ar.Decode(stdout)
	if err != nil {
		return nil, err
	}

	allRefs, err := ar.ResolvedReferences()
	if err != nil {
		return nil, err
	}

	return allRefs, nil
}

func ListRemoteRefsSlow(ctx context.Context, url types.GitUrl, auth auth2.AuthMethodAndCA) ([]*plumbing.Reference, error) {
	storage := memory.NewStorage()
	remote := git.NewRemote(storage, &config.RemoteConfig{
		Name: "origin",
		URLs: []string{url.String()},
	})

	remoteRefs, err := remote.ListContext(ctx, &git.ListOptions{
		ClientOptions: auth.ClientOptions,
	})
	if err != nil {
		return nil, err
	}
	return remoteRefs, nil
}

func ListRemoteRefs(ctx context.Context, url types.GitUrl, sshPool *ssh_pool.SshPool, auth auth2.AuthMethodAndCA) ([]*plumbing.Reference, error) {
	if url.IsSsh() {
		refs, err := ListRemoteRefsFastSsh(ctx, url, sshPool, auth)
		if err == nil {
			return refs, nil
		}
	}
	return ListRemoteRefsSlow(ctx, url, auth)
}

func FindCommitByRef(mr *MirroredGitRepo, refsMap map[string]string, ref types.GitRef) (string, error) {
	objectHash, ok := refsMap[ref.String()]
	if !ok {
		return "", fmt.Errorf("ref %s not found", ref)
	}

	o, err := mr.GetObjectByHash(objectHash)
	if err != nil {
		return "", err
	}

	if o.Type() == plumbing.CommitObject {
		return objectHash, nil
	} else if o.Type() == plumbing.TagObject {
		o2 := o.(*object.Tag)
		return o2.Target.String(), nil
	} else {
		return "", fmt.Errorf("unsupported object type %s", o.Type().String())
	}
}
