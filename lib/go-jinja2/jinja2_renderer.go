package jinja2

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type pythonJinja2Renderer struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser

	stdoutReader *bufio.Reader
}

func newPythonJinja2Renderer(j2 *Jinja2) (*pythonJinja2Renderer, error) {
	isOk := false
	j2r := &pythonJinja2Renderer{}
	defer func() {
		if !isOk {
			j2r.Close()
		}
	}()

	args := []string{filepath.Join(j2.rendererSrc.GetExtractedPath(), "main.py")}

	var err error
	j2r.cmd, err = j2.ep.PythonCmd(args...)
	if err != nil {
		return nil, err
	}
	j2r.cmd.Stderr = os.Stderr

	stdout, err := j2r.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	j2r.stdout = stdout

	stdin, err := j2r.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	j2r.stdin = stdin

	err = j2r.cmd.Start()
	if err != nil {
		return nil, fmt.Errorf("failed to start python for Jinja2: %w", err)
	}

	j2r.stdoutReader = bufio.NewReader(j2r.stdout)

	_, err = j2r.runCmd(&jinja2Cmd{
		Cmd: "init",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to initialize renderer: %w", err)
	}

	isOk = true

	return j2r, nil
}

func (j *pythonJinja2Renderer) Close() {
	if j.stdin != nil {
		args := jinja2Cmd{Cmd: "exit"}
		_ = json.NewEncoder(j.stdin).Encode(args)

		_ = j.stdin.Close()
		j.stdin = nil
	}
	if j.stdout != nil {
		_ = j.stdout.Close()
		j.stdout = nil
	}
	if j.cmd != nil {
		if j.cmd.Process != nil {
			timer := time.AfterFunc(5*time.Second, func() {
				_ = j.cmd.Process.Kill()
			})
			_ = j.cmd.Wait()
			timer.Stop()
		}
		j.cmd = nil
	}
}

func resolveAbsolutePath(template string, searchDirs []string) (string, bool) {
	if filepath.IsAbs(template) {
		return template, true
	}
	for _, s := range searchDirs {
		p := filepath.Join(s, template)
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		if !st.Mode().IsRegular() {
			continue
		}
		return p, true
	}
	return "", false
}

func isMaybeTemplateString(template string) bool {
	return strings.IndexRune(template, '{') != -1
}

func isMaybeTemplateBytes(template []byte) bool {
	return bytes.IndexRune(template, '{') != -1
}

func isMaybeTemplate(template string, isString bool) (bool, *string, error) {
	if isString {
		if !isMaybeTemplateString(template) {
			return false, &template, nil
		}
	} else {
		b, err := os.ReadFile(template)
		if err != nil {
			return false, nil, err
		}
		if !isMaybeTemplateBytes(b) {
			x := string(b)
			return false, &x, nil
		} else {
			return true, nil, nil
		}
	}
	return true, nil, nil
}

type jinja2Cmd struct {
	Cmd       string   `json:"cmd"`
	Templates []string `json:"templates"`

	Opts *RenderOptions `json:"opts"`
}

type jinja2TemplateResult struct {
	Result *string `json:"result,omitempty"`
	Error  *string `json:"error,omitempty"`
}

type jinja2CmdResult struct {
	TemplateResults []jinja2TemplateResult `json:"templateResults,omitempty"`
}

func (j *Jinja2) renderJobs(jobs []*RenderJob, isString bool, opts []Jinja2Opt) error {
	options := j.resolveOptions(opts)
	var originals, pending []*RenderJob
	for _, job := range jobs {
		job.Result, job.Error = nil, nil
		t := job.Template
		if !isString {
			p, ok := resolveAbsolutePath(t, options.SearchDirs)
			if !ok {
				job.Error = fmt.Errorf("absolute path of %s could not be resolved", t)
				continue
			}
			t = p
		}
		if maybe, literal, err := isMaybeTemplate(t, isString); err == nil && !maybe {
			job.Result = literal
			continue
		}
		originals = append(originals, job)
		pending = append(pending, &RenderJob{Template: t})
	}
	if len(pending) == 0 {
		return nil
	}

	render := j.render
	if render == nil {
		render = j.renderPython
	}
	if options.wrapRenderer != nil {
		render = options.wrapRenderer(render)
	}
	if err := render(pending, isString, options); err != nil {
		return err
	}
	for i, p := range pending {
		if p.Result == nil && p.Error == nil {
			return fmt.Errorf("missing result and error from template %q", p.Template)
		}
		originals[i].Result, originals[i].Error = p.Result, p.Error
	}
	return nil
}

func (j *Jinja2) renderPython(jobs []*RenderJob, isString bool, opts RenderOptions) error {
	pj := <-j.pj
	defer func() { j.pj <- pj }()
	return pj.render(jobs, isString, opts)
}

func (j *pythonJinja2Renderer) render(jobs []*RenderJob, isString bool, opts RenderOptions) error {
	jargs := jinja2Cmd{Cmd: "render-files", Opts: &opts}
	if isString {
		jargs.Cmd = "render-strings"
	}
	for _, job := range jobs {
		jargs.Templates = append(jargs.Templates, job.Template)
	}
	cmdResult, err := j.runCmd(&jargs)
	if err != nil {
		return fmt.Errorf("failed to run jinja2 cmd: %w", err)
	}

	if len(cmdResult.TemplateResults) != len(jobs) {
		return fmt.Errorf("unexpected number of Jinja2 results: got %d, want %d", len(cmdResult.TemplateResults), len(jobs))
	}
	for i, item := range cmdResult.TemplateResults {
		jobs[i].Result = item.Result
		if item.Error != nil {
			jobs[i].Error = &Jinja2Error{*item.Error}
		}
	}

	return nil
}

func (j *pythonJinja2Renderer) runCmd(jargs *jinja2Cmd) (*jinja2CmdResult, error) {
	b, err := json.Marshal(jargs)
	if err != nil {
		j.Close()
		return nil, fmt.Errorf("failed to marshal jinja2 cmd args: %w", err)
	}
	b = append(b, '\n')

	if jargs.Opts != nil && jargs.Opts.traceJsonSend != nil {
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		jargs.Opts.traceJsonSend(m)
	}

	_, err = j.stdin.Write(b)
	if err != nil {
		j.Close()
		return nil, fmt.Errorf("failed to write jinja2 cmd args: %w", err)
	}

	line, err := j.stdoutReader.ReadBytes('\n')
	if err != nil && err != io.EOF {
		return nil, fmt.Errorf("failed to read jinja2 cmd result: %w", err)
	}

	if jargs.Opts != nil && jargs.Opts.traceJsonReceive != nil {
		var m map[string]any
		_ = json.Unmarshal(line, &m)
		jargs.Opts.traceJsonReceive(m)
	}

	var result jinja2CmdResult
	err = json.Unmarshal(line, &result)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal jinja2 cmd result: %w", err)
	}

	return &result, nil
}
