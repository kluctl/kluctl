package jinja2

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Masterminds/semver/v3"
	"github.com/go-git/go-git/v6/plumbing/format/gitignore"
	"github.com/gobwas/glob"
	"github.com/hashicorp/go-multierror"
	"github.com/kluctl/go-embed-python/embed_util"
	"github.com/kluctl/go-embed-python/python"
	"github.com/kluctl/kluctl/lib/go-jinja2/internal/data"
	"github.com/kluctl/kluctl/lib/go-jinja2/python_src"
)

var minimumPythonVersion = semver.MustParse("3.11.0")

type Jinja2 struct {
	ep          python.Python
	extractDir  string
	jinja2Lib   *embed_util.EmbeddedFiles
	rendererSrc *embed_util.EmbeddedFiles

	name        string
	parallelism int
	pj          chan *pythonJinja2Renderer
	globCache   map[string]interface{}
	mutex       sync.Mutex

	defaultOptions RenderOptions
	render         RenderFunc
}

type RenderJob struct {
	Template string
	Result   *string
	Error    error

	target string
}

type Jinja2Error struct {
	error string
}

func (m *Jinja2Error) Error() string {
	return m.error
}

// RenderFunc renders preprocessed jobs without using Python. File jobs contain
// resolved paths. It sets Result or Error for each job and may be called concurrently.
type RenderFunc func(jobs []*RenderJob, isString bool, opts RenderOptions) error

// NewWithRenderer uses the same rendering API (including directory and struct
// rendering) as NewJinja2, but does not initialize or start Python.
func NewWithRenderer(render RenderFunc, opts ...Jinja2Opt) *Jinja2 {
	j := &Jinja2{render: render, globCache: map[string]interface{}{}}
	for _, o := range opts {
		o(&j.defaultOptions)
	}
	return j
}

func NewJinja2(name string, parallelism int, opts ...Jinja2Opt) (*Jinja2, error) {
	var wg sync.WaitGroup
	var mutex sync.Mutex
	var err error

	j2 := &Jinja2{
		name:        name,
		parallelism: parallelism,
		globCache:   map[string]interface{}{},
		pj:          make(chan *pythonJinja2Renderer, parallelism),
	}

	for _, o := range opts {
		o(&j2.defaultOptions)
	}

	tmpDir := j2.defaultOptions.embeddedExtractDir
	if tmpDir == "" {
		tmpDir = filepath.Join(os.TempDir(), "go-jinja2-embedded")
	}
	tmpDir = filepath.Join(tmpDir, name)

	if j2.defaultOptions.python != nil {
		j2.ep = j2.defaultOptions.python
	} else {
		j2.ep, err = python.NewEmbeddedPythonWithTmpDir(tmpDir+"-python", true)
		if err != nil {
			return nil, err
		}
	}
	j2.jinja2Lib, err = embed_util.NewEmbeddedFilesWithTmpDir(data.Data, tmpDir+"-jinja2-lib", true)
	if err != nil {
		return nil, err
	}
	j2.ep.AddPythonPath(j2.jinja2Lib.GetExtractedPath())

	err = j2.checkPythonVersion()
	if err != nil {
		return nil, err
	}

	j2.rendererSrc, err = embed_util.NewEmbeddedFilesWithTmpDir(python_src.RendererSource, tmpDir+"-jinja2-renderer", true)
	if err != nil {
		return nil, err
	}

	for _, p := range j2.defaultOptions.pythonPath {
		j2.ep.AddPythonPath(p)
	}

	for i := 0; i < parallelism; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pj, err2 := newPythonJinja2Renderer(j2)
			if err2 != nil {
				mutex.Lock()
				defer mutex.Unlock()
				err = err2
				return
			}
			j2.pj <- pj
		}()
	}
	wg.Wait()
	if err != nil {
		return nil, err
	}

	return j2, nil
}

func (j *Jinja2) checkPythonVersion() error {
	cmd, err := j.ep.PythonCmd("-c", `import platform; print(platform.python_version())`)
	if err != nil {
		return fmt.Errorf("failed to prepare Python version check: %w", err)
	}
	v, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
				return fmt.Errorf("failed to check Python version using %q: %w: %s", cmd.Path, err, stderr)
			}
		}
		return fmt.Errorf("failed to check Python version using %q: %w", cmd.Path, err)
	}
	v2, err := semver.NewVersion(strings.TrimSpace(string(v)))
	if err != nil {
		return fmt.Errorf("failed to parse python version: %w", err)
	}
	if v2.LessThan(minimumPythonVersion) {
		return fmt.Errorf("python version (%s) must be at least %s", v2.String(), minimumPythonVersion)
	}
	return nil
}

func (j *Jinja2) Close() {
	for i := 0; i < j.parallelism; i++ {
		pj := <-j.pj
		pj.Close()
	}
}

func (j *Jinja2) Cleanup() {
	if j.render != nil {
		return
	}
	_ = j.rendererSrc.Cleanup()
	_ = j.jinja2Lib.Cleanup()

	if ep, ok := j.ep.(*python.EmbeddedPython); ok {
		_ = ep.Cleanup()
	}
}

func (j *Jinja2) RenderStrings(jobs []*RenderJob, opts ...Jinja2Opt) error {
	return j.renderJobs(jobs, true, opts)
}

func (j *Jinja2) RenderString(template string, opts ...Jinja2Opt) (string, error) {
	jobs := []*RenderJob{{
		Template: template,
	}}
	err := j.RenderStrings(jobs, opts...)
	if err != nil {
		return "", err
	}
	if jobs[0].Error != nil {
		return "", jobs[0].Error
	}
	return *jobs[0].Result, nil
}

func (j *Jinja2) RenderFiles(jobs []*RenderJob, opts ...Jinja2Opt) error {
	return j.renderJobs(jobs, false, opts)
}

func (j *Jinja2) RenderFile(template string, opts ...Jinja2Opt) (string, error) {
	jobs := []*RenderJob{{
		Template: template,
	}}
	err := j.RenderFiles(jobs, opts...)
	if err != nil {
		return "", err
	}
	if jobs[0].Error != nil {
		return "", jobs[0].Error
	}
	return *jobs[0].Result, nil
}

func (j *Jinja2) getGlob(pattern string) (*glob.Pattern, error) {
	j.mutex.Lock()
	defer j.mutex.Unlock()

	g, ok := j.globCache[pattern]
	if ok {
		if compiled, ok := g.(*glob.Pattern); ok {
			return compiled, nil
		}
		return nil, g.(error)
	}
	compiled, err := glob.Compile(pattern, '/')
	if err != nil {
		j.globCache[pattern] = err
		return nil, err
	}
	j.globCache[pattern] = compiled
	return compiled, nil
}

func (j *Jinja2) RenderDirectory(sourceDir string, targetDir string, excludePatterns []string, opts ...Jinja2Opt) error {
	var jobs []*RenderJob

	tmpOpts := j.resolveOptions(opts)

	rootDir := sourceDir
	subdir := ""
	if tmpOpts.templateIgnoreRootPath != "" {
		rootDir = tmpOpts.templateIgnoreRootPath
		abs, err := filepath.Abs(rootDir)
		if err != nil {
			return err
		}
		subdir, err = filepath.Rel(abs, sourceDir)
		if err != nil {
			return err
		}
	}

	ignore, err := j.readAllIgnoreFiles(rootDir, subdir, excludePatterns)
	if err != nil {
		return err
	}

	ignoreMatcher := gitignore.NewMatcher(ignore)

	symlinks := map[string]string{}
	err = filepath.WalkDir(sourceDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(sourceDir, p)
		if err != nil {
			return err
		}

		targetPath := filepath.Join(targetDir, relPath)

		if d.Type() == fs.ModeSymlink {
			lnk, err := os.Readlink(p)
			if err != nil {
				return err
			}
			symlinks[targetPath] = lnk
			return nil
		} else if d.IsDir() {
			err = os.MkdirAll(targetPath, 0o700)
			if err != nil {
				return err
			}
			return nil
		}

		pathSlice := strings.Split(filepath.Join(subdir, relPath), string(filepath.Separator))

		if ignoreMatcher.Match(pathSlice, d.IsDir()) {
			if !d.IsDir() {
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				err = os.WriteFile(targetPath, b, 0o600)
				if err != nil {
					return err
				}
			}
			return nil
		}

		job := &RenderJob{
			Template: filepath.ToSlash(p),
			target:   targetPath,
		}
		jobs = append(jobs, job)
		return nil
	})
	if err != nil {
		return err
	}

	err = j.RenderFiles(jobs, opts...)
	if err != nil {
		return err
	}

	var retErr *multierror.Error
	for _, job := range jobs {
		if job.Error != nil {
			retErr = multierror.Append(retErr, fmt.Errorf("failed rendering template '%s': %w", job.Template, job.Error))
			continue
		}

		err = os.WriteFile(job.target, []byte(*job.Result), 0o600)
		if err != nil {
			return err
		}
	}
	if retErr.ErrorOrNil() != nil {
		return retErr
	}

	for n, o := range symlinks {
		err = os.Symlink(o, n)
		if err != nil {
			return err
		}
	}

	return nil
}
