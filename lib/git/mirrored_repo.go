package git

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	formatcfg "github.com/go-git/go-git/v6/plumbing/format/config"
	"github.com/go-git/go-git/v6/plumbing/object"
	auth2 "github.com/kluctl/kluctl/lib/git/auth"
	_ "github.com/kluctl/kluctl/lib/git/ssh-pool"
	ssh_pool "github.com/kluctl/kluctl/lib/git/ssh-pool"
	"github.com/kluctl/kluctl/lib/git/types"
	"github.com/kluctl/kluctl/lib/status"
	"github.com/rogpeppe/go-internal/lockedfile"
)

// initialFetch is the initial fetch config of the "origin" remote of new mirrors. Additional refs (e.g.
// refs/merge-requests/<iid>/merge or refs/pull/<id>/head) are added on demand to the on-disk remote config via FetchRef,
// so that update() keeps them up-to-date by simply relying on the on-disk config.
var initialFetch = []config.RefSpec{
	"+refs/heads/*:refs/heads/*",
	"+refs/tags/*:refs/tags/*",
}

type MirroredGitRepo struct {
	ctx context.Context

	baseDir       string
	sshPool       *ssh_pool.SshPool
	authProviders *auth2.GitAuthProviders

	url       types.GitUrl
	mirrorDir string

	hasUpdated bool

	fileLock     *lockedfile.File
	fileLockPath string

	mutex sync.Mutex
}

func NewMirroredGitRepo(ctx context.Context, u types.GitUrl, baseDir string, sshPool *ssh_pool.SshPool, authProviders *auth2.GitAuthProviders) (*MirroredGitRepo, error) {
	mirrorRepoName := buildMirrorRepoName(u)
	o := &MirroredGitRepo{
		ctx:           ctx,
		baseDir:       baseDir,
		sshPool:       sshPool,
		authProviders: authProviders,
		url:           u,
		mirrorDir:     filepath.Join(baseDir, mirrorRepoName),
	}

	st, err := os.Stat(o.mirrorDir)
	if err != nil {
		err = os.MkdirAll(o.mirrorDir, 0o700)
		if err != nil {
			return nil, fmt.Errorf("failed to create mirror repo for %v: %w", u.String(), err)
		}
	} else if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", o.mirrorDir)
	}

	o.fileLockPath = filepath.Join(o.mirrorDir, ".cache.lock")
	return o, nil
}

func (g *MirroredGitRepo) Url() types.GitUrl {
	return g.url
}

func (g *MirroredGitRepo) HasUpdated() bool {
	return g.hasUpdated
}

func (g *MirroredGitRepo) SetUpdated(u bool) {
	g.hasUpdated = u
}

func (g *MirroredGitRepo) Lock() error {
	g.mutex.Lock()
	defer g.mutex.Unlock()

	if g.fileLock != nil {
		return fmt.Errorf("file %s already locked", g.fileLockPath)
	}

	var err error
	g.fileLock, err = lockedfile.Create(g.fileLockPath)
	if err != nil {
		return fmt.Errorf("locking of %s failed: %w", g.fileLockPath, err)
	}

	return nil
}

func (g *MirroredGitRepo) Unlock() error {
	g.mutex.Lock()
	defer g.mutex.Unlock()

	if g.fileLock == nil {
		return fmt.Errorf("file %s is not locked", g.fileLockPath)
	}

	err := g.fileLock.Close()
	if err != nil {
		return err
	}
	g.fileLock = nil
	return nil
}

func (g *MirroredGitRepo) IsLocked() bool {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	return g.fileLock != nil
}

func (g *MirroredGitRepo) LastUpdateTime() time.Time {
	s, err := os.ReadFile(filepath.Join(g.mirrorDir, ".update-time"))
	if err != nil {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, string(s))
	if err != nil {
		return time.Time{}
	}
	return t
}

func (g *MirroredGitRepo) RemoteRefHashesMap() (map[string]string, error) {
	r, err := git.PlainOpen(g.mirrorDir)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	localRemoteRefs, err := r.References()
	if err != nil {
		return nil, err
	}

	refs := make(map[string]string)
	err = localRemoteRefs.ForEach(func(reference *plumbing.Reference) error {
		name := reference.Name().String()
		hash := reference.Hash().String()
		if reference.Hash().IsZero() {
			reference, err = r.Reference(reference.Name(), true)
			if err != nil {
				return err
			}
			hash = reference.Hash().String()
		}
		refs[name] = hash
		return nil
	})
	if err != nil {
		return nil, err
	}
	return refs, nil
}

func (g *MirroredGitRepo) DefaultRef() (*types.GitRef, error) {
	r, err := git.PlainOpen(g.mirrorDir)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	ref, err := r.Reference("HEAD", false)
	if err != nil {
		return nil, err
	}

	s := ref.Target().String()
	ret, err := types.ParseGitRef(s)
	if err != nil {
		return nil, err
	}
	return &ret, nil
}

func (g *MirroredGitRepo) Delete() error {
	if !g.IsLocked() {
		panic("tried to delete a project that is not locked")
	}
	err := os.RemoveAll(g.mirrorDir)
	if err != nil {
		return err
	}
	return nil
}

func (g *MirroredGitRepo) cleanupMirrorDir() error {
	st, err := os.Stat(g.mirrorDir)
	if err == nil && st.IsDir() {
		files, err := os.ReadDir(g.mirrorDir)
		if err != nil {
			return err
		}
		for _, fi := range files {
			if fi.Name() == ".cache.lock" {
				continue
			}
			_ = os.RemoveAll(filepath.Join(g.mirrorDir, fi.Name()))
		}
	}
	return nil
}

func (g *MirroredGitRepo) update(repoDir string, auth *auth2.AuthMethodAndCA, remoteRefs []*plumbing.Reference) error {
	r, err := git.PlainOpen(repoDir)
	if err != nil {
		return err
	}
	defer r.Close()

	remoteRefsMap := make(map[plumbing.ReferenceName]*plumbing.Reference)
	for _, reference := range remoteRefs {
		remoteRefsMap[reference.Name()] = reference
	}

	localRemoteRefs, err := r.References()
	if err != nil {
		return err
	}

	localRemoteRefsMap := make(map[plumbing.ReferenceName]*plumbing.Reference)
	_ = localRemoteRefs.ForEach(func(reference *plumbing.Reference) error {
		localRemoteRefsMap[reference.Name()] = reference
		return nil
	})

	// remove single-ref fetch specs (added via FetchRef) for refs that vanished on the remote, e.g. because the merge
	// request got merged. Otherwise the fetch would fail with "couldn't find remote ref"
	fetchSpecs, err := g.pruneFetchSpecs(r, remoteRefsMap)
	if err != nil {
		return err
	}

	var toDelete []*plumbing.Reference
	changed := false
	for name, ref := range remoteRefsMap {
		if name.String() != "HEAD" && !matchesAnyRefSpec(fetchSpecs, name) {
			continue
		}
		if x, ok := localRemoteRefsMap[name]; !ok {
			changed = true
		} else if *x != *ref {
			changed = true
		}
	}
	for name, ref := range localRemoteRefsMap {
		if _, ok := remoteRefsMap[name]; !ok {
			toDelete = append(toDelete, ref)
		}
	}

	if changed {
		remote, err := r.Remote("origin")
		if err != nil {
			return err
		}

		// go-git does not respect the context deadline in some situations, especially after errors occur internally.
		// This leads to hanging fetches, which can easily deadlock the whole kluctl process. The only way to handle
		// this currently is to panic when the deadline is exceeded too much.
		err = RunWithDeadlineAndPanic(g.ctx, 5*time.Second, func() error {
			// RefSpecs are not passed, so that the on-disk config of the remote is used
			return remote.FetchContext(g.ctx, &git.FetchOptions{
				ClientOptions: auth.ClientOptions,
				Tags:          git.AllTags,
				Force:         true,
			})
		})
		if err != nil && err != git.NoErrAlreadyUpToDate {
			return err
		}
	}

	for _, ref := range toDelete {
		err = r.Storer.RemoveReference(ref.Name())
		if err != nil {
			return err
		}
	}

	// update default branch, referenced via HEAD
	// we assume that HEAD is a symbolic ref and don't care about old git versions
	for _, ref := range remoteRefs {
		if ref.Name() == "HEAD" {
			err = r.Storer.SetReference(ref)
			if err != nil {
				return err
			}
			break
		}
	}

	_ = os.WriteFile(filepath.Join(g.mirrorDir, ".update-time"), []byte(time.Now().Format(time.RFC3339Nano)), 0644)

	return nil
}

func (g *MirroredGitRepo) cloneOrUpdate() error {
	auth, err := g.authProviders.BuildAuth(g.ctx, g.url)
	if err != nil {
		return err
	}
	if auth == nil {
		auth = &auth2.AuthMethodAndCA{}
	}

	remoteRefs, err := ListRemoteRefs(g.ctx, g.url, g.sshPool, *auth)
	if err != nil {
		return err
	}

	initMarker := filepath.Join(g.mirrorDir, ".cache2.init")
	st, err := os.Stat(initMarker)
	if err == nil && st.Mode().IsRegular() {
		err = g.update(g.mirrorDir, auth, remoteRefs)
		if err == nil {
			return nil
		} else if strings.Contains(err.Error(), "multi_ack") {
			// looks like the server tried to do multi_ack/multi_ack_detailed, which is not supported.
			// in that case, retry a full clone which does hopefully not rely on multi_ack.
			// See https://github.com/go-git/go-git/pull/613
			// TODO remove this when https://github.com/go-git/go-git/issues/64 gets fully fixed
			status.Tracef(g.ctx, "Got multi_ack related error from remote. Retrying full clone: %v", err)
		} else {
			return err
		}
	}
	err = g.cleanupMirrorDir()
	if err != nil {
		return err
	}

	tmpMirrorDir, err := os.MkdirTemp(g.baseDir, "tmp-mirror-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpMirrorDir)

	// Fetch requires the mirror and the remote to use the same object format.
	objectFormat := formatcfg.DefaultObjectFormat
	for _, ref := range remoteRefs {
		if ref.Type() == plumbing.HashReference {
			objectFormat = ref.Hash().Format()
			break
		}
	}
	repo, err := git.PlainInit(tmpMirrorDir, true, git.WithObjectFormat(objectFormat))
	if err != nil {
		return err
	}
	defer repo.Close()

	_, err = repo.CreateRemote(&config.RemoteConfig{
		Name:  "origin",
		URLs:  []string{g.url.String()},
		Fetch: initialFetch,
	})
	if err != nil {
		return err
	}

	err = g.update(tmpMirrorDir, auth, remoteRefs)
	if err != nil {
		return err
	}

	files, err := os.ReadDir(tmpMirrorDir)
	if err != nil {
		return err
	}
	for _, fi := range files {
		err = os.Rename(filepath.Join(tmpMirrorDir, fi.Name()), filepath.Join(g.mirrorDir, fi.Name()))
		if err != nil {
			return err
		}
	}
	f, err := os.Create(initMarker)
	if err != nil {
		return err
	}
	defer f.Close()
	return nil
}

func (g *MirroredGitRepo) Update() error {
	if !g.IsLocked() {
		panic("tried to update a project that is not locked")
	}

	err := g.cloneOrUpdate()
	if err != nil {
		return err
	}
	g.hasUpdated = true
	return nil
}

func matchesAnyRefSpec(specs []config.RefSpec, name plumbing.ReferenceName) bool {
	for _, s := range specs {
		if s.Match(name) {
			return true
		}
	}
	return false
}

func buildSingleRefSpec(name plumbing.ReferenceName) config.RefSpec {
	return config.RefSpec(fmt.Sprintf("+%s:%s", name, name))
}

// pruneFetchSpecs removes non-wildcard fetch specs from the on-disk config of the "origin" remote when the referenced
// ref does not exist on the remote anymore. It returns the resulting fetch specs.
func (g *MirroredGitRepo) pruneFetchSpecs(r *git.Repository, remoteRefsMap map[plumbing.ReferenceName]*plumbing.Reference) ([]config.RefSpec, error) {
	cfg, err := r.Config()
	if err != nil {
		return nil, err
	}
	rc, ok := cfg.Remotes["origin"]
	if !ok {
		return nil, fmt.Errorf("remote origin not found in mirror of %s", g.url.String())
	}

	var newSpecs []config.RefSpec
	for _, s := range rc.Fetch {
		if !s.IsWildcard() {
			if _, ok := remoteRefsMap[plumbing.ReferenceName(s.Src())]; !ok {
				status.Tracef(g.ctx, "Removing fetch spec %s from mirror of %s as the ref vanished", s, g.url.String())
				continue
			}
		}
		newSpecs = append(newSpecs, s)
	}
	if len(newSpecs) != len(rc.Fetch) {
		rc.Fetch = newSpecs
		err = r.SetConfig(cfg)
		if err != nil {
			return nil, err
		}
	}
	return newSpecs, nil
}

// HasRef returns true if the given ref is covered by the fetch config of the mirror, meaning that it is already
// mirrored and kept up-to-date by Update.
func (g *MirroredGitRepo) HasRef(refName string) (bool, error) {
	r, err := git.PlainOpen(g.mirrorDir)
	if err != nil {
		return false, err
	}
	defer r.Close()

	rc, err := r.Remote("origin")
	if err != nil {
		return false, err
	}
	return matchesAnyRefSpec(rc.Config().Fetch, plumbing.ReferenceName(refName)), nil
}

// FetchRef adds a single ref (e.g. refs/merge-requests/123/merge) to the on-disk fetch config of the mirror and fetches
// it. This is used for refs that are not covered by the initial fetch config (branches and tags), so that the mirror
// does not need to fetch all refs of the remote. Once added, the ref is kept up-to-date by subsequent updates and
// removed when it vanishes on the remote.
func (g *MirroredGitRepo) FetchRef(refName string) error {
	if !g.IsLocked() {
		panic("tried to fetch a ref on a project that is not locked")
	}
	name := plumbing.ReferenceName(refName)

	r, err := git.PlainOpen(g.mirrorDir)
	if err != nil {
		return err
	}
	defer r.Close()

	auth, err := g.authProviders.BuildAuth(g.ctx, g.url)
	if err != nil {
		return err
	}
	if auth == nil {
		auth = &auth2.AuthMethodAndCA{}
	}

	remote, err := r.Remote("origin")
	if err != nil {
		return err
	}

	spec := buildSingleRefSpec(name)
	err = RunWithDeadlineAndPanic(g.ctx, 5*time.Second, func() error {
		return remote.FetchContext(g.ctx, &git.FetchOptions{
			ClientOptions: auth.ClientOptions,
			RefSpecs:      []config.RefSpec{spec},
			Tags:          git.NoTags,
			Force:         true,
		})
	})
	if err != nil && err != git.NoErrAlreadyUpToDate {
		return fmt.Errorf("failed to fetch ref %s from %s: %w", refName, g.url.String(), err)
	}

	// only persist the fetch spec after a successful fetch, so that non-existing refs do not end up in the config
	cfg, err := r.Config()
	if err != nil {
		return err
	}
	rc := cfg.Remotes["origin"]
	if !matchesAnyRefSpec(rc.Fetch, name) {
		rc.Fetch = append(rc.Fetch, spec)
		err = r.SetConfig(cfg)
		if err != nil {
			return err
		}
	}
	return nil
}

func (g *MirroredGitRepo) CloneProjectByCommit(commit string, targetDir string) error {
	if !g.IsLocked() || !g.hasUpdated {
		panic("tried to clone from a project that is not locked/updated")
	}

	err := FastSharedClone(g.ctx, g.mirrorDir, targetDir, &git.CheckoutOptions{Hash: plumbing.NewHash(commit)})
	if err != nil {
		return fmt.Errorf("failed to clone %s from %s: %w", commit, g.url.String(), err)
	}
	return nil
}

func (g *MirroredGitRepo) GetGitTreeByCommit(commitHash string) (*object.Tree, error) {
	if !g.IsLocked() || !g.hasUpdated {
		panic("tried to read a file from a project that is not locked/updated")
	}

	doError := func(err error) (*object.Tree, error) {
		return nil, fmt.Errorf("failed to read file from git repostory: %w", err)
	}

	r, err := git.PlainOpen(g.mirrorDir)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	h := plumbing.NewHash(commitHash)

	commit, err := object.GetCommit(r.Storer, h)
	if err != nil {
		return doError(err)
	}
	tree, err := commit.Tree()
	if err != nil {
		return doError(err)
	}
	return tree, nil
}

func (g *MirroredGitRepo) GetObjectByHash(hash string) (object.Object, error) {
	if !g.IsLocked() || !g.hasUpdated {
		panic("tried to read a file from a project that is not locked/updated")
	}

	r, err := git.PlainOpen(g.mirrorDir)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	h := plumbing.NewHash(hash)
	return object.GetObject(r.Storer, h)
}

func buildMirrorRepoName(u types.GitUrl) string {
	h := sha256.New()
	h.Write([]byte(u.String()))
	h2 := hex.EncodeToString(h.Sum(nil))

	r := filepath.Base(u.Path)
	r = strings.ReplaceAll(r, "/", "-")
	r = strings.ReplaceAll(r, "\\", "-")
	if r != ".git" && strings.HasSuffix(r, ".git") {
		r = r[:len(r)-len(".git")]
	}
	r += "-" + h2[:6]
	return r
}
