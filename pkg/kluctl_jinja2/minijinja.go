package kluctl_jinja2

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/kluctl/kluctl/lib/go-jinja2"
	mj "github.com/mitsuhiko/minijinja/minijinja-go/v2"
	"github.com/mitsuhiko/minijinja/minijinja-go/v2/syntax"
	"github.com/mitsuhiko/minijinja/minijinja-go/v2/value"
)

func newMiniJinjaRenderer(ctx context.Context, shadow bool) jinja2.RenderFunc {
	return func(jobs []*jinja2.RenderJob, isString bool, opts jinja2.RenderOptions) error {
		if len(opts.Filters) != 0 || len(opts.Extensions) != 0 {
			return fmt.Errorf("MiniJinja does not support Python filters or extensions")
		}

		env := mj.NewEnvironment()
		env.SetAutoEscapeFunc(func(string) mj.AutoEscape { return mj.AutoEscapeNone })
		env.SetWhitespace(syntax.WhitespaceConfig{TrimBlocks: opts.TrimBlocks, LstripBlocks: opts.LstripBlocks})
		env.SetUndefinedBehavior(mj.UndefinedStrict)
		if opts.NonStrict {
			env.SetUndefinedBehavior(mj.UndefinedChainable)
		}
		env.SetDebug(opts.DebugTrace)
		env.SetUnknownMethodCallback(callPythonMethod)

		loader := &miniJinjaLoader{debug: opts.DebugTrace}
		for _, dir := range opts.SearchDirs {
			abs, err := filepath.Abs(dir)
			if err != nil {
				return err
			}
			loader.searchDirs = append(loader.searchDirs, abs)
		}
		env.SetLoader(loader.load)
		env.SetPathJoinCallback(joinTemplatePath)
		for k, v := range opts.Globals {
			env.AddGlobal(k, value.FromAny(v))
		}
		// As in Jinja2, the Kluctl extensions take precedence over project
		// globals, such as the images variable for fixed image definitions.
		registerFunctions(env, loader, shadow)
		registerFilters(env)
		registerTime(env)
		registerImages(env)

		for _, job := range jobs {
			var tmpl *mj.Template
			var err error
			if isString {
				tmpl, err = env.TemplateFromString(normalizeTemplateNewlines(job.Template))
			} else {
				var abs string
				abs, err = filepath.Abs(job.Template)
				if err == nil {
					loader.root = filepath.ToSlash(abs)
					tmpl, err = env.GetTemplate(loader.root)
					if e, ok := err.(*mj.Error); ok && e.Kind == mj.ErrTemplateNotFound {
						// Vars sources with ignoreMissing also recognize this error from Jinja2.
						err = fmt.Errorf("template %s not found", job.Template)
					}
				}
			}
			if err == nil {
				var result string
				result, err = tmpl.RenderCtx(ctx, nil)
				if err == nil {
					job.Result = &result
				}
			}
			job.Error = formatMiniJinjaError(err)
			if loader.root != "" {
				// Only the current top-level file is exempt from the search path rules.
				env.RemoveTemplate(loader.root)
				loader.root = ""
			}
		}
		return nil
	}
}

func callPythonMethod(state *mj.State, receiver value.Value, method string, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
	switch receiver.Kind() {
	case value.KindString:
		return callPythonStringMethod(state, receiver, method, args, kwargs)
	case value.KindMap:
		return callPythonDictMethod(receiver, method, args, kwargs)
	default:
		return value.Undefined(), value.ErrUnknownMethod
	}
}

func formatMiniJinjaError(err error) error {
	if e, ok := err.(*mj.Error); ok {
		if e.Cause != nil {
			return fmt.Errorf("%s: %w", e, formatMiniJinjaError(e.Cause))
		}
		if e.Kind == mj.ErrInvalidOperation && strings.HasPrefix(e.Message, "cannot modulo string by ") {
			const hint = `MiniJinja does not support Python-style string formatting with '%'. Use the 'format' filter instead: {{ "%s" | format(name) }} instead of {{ "%s" % name }}.`
			return fmt.Errorf("%w\nHint: %s", e, hint)
		}
	}
	return err
}

func normalizeTemplateNewlines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

type miniJinjaLoader struct {
	root       string
	searchDirs []string
	debug      bool
}

func joinTemplatePath(name, parent string) string {
	name = filepath.ToSlash(name)
	if strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../") {
		return filepath.ToSlash(filepath.Join(filepath.Dir(parent), name))
	}
	return name
}

func (l *miniJinjaLoader) find(name string) (string, error) {
	if l.debug {
		fmt.Fprintf(os.Stderr, "MiniJinja: looking for template %q\n", name)
	}
	if name != "" && name == l.root {
		return filepath.FromSlash(name), nil
	}
	p := filepath.FromSlash(name)
	if filepath.IsAbs(p) {
		for _, dir := range l.searchDirs {
			rel, err := filepath.Rel(dir, p)
			if err == nil && rel != "." && filepath.IsLocal(rel) {
				return filepath.Clean(p), nil
			}
		}
	} else if filepath.IsLocal(p) && !strings.Contains("/"+name+"/", "/../") {
		for _, dir := range l.searchDirs {
			candidate := filepath.Join(dir, p)
			if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() {
				return candidate, nil
			}
		}
	}
	return "", mj.NewError(mj.ErrTemplateNotFound, name)
}

func (l *miniJinjaLoader) read(name string) ([]byte, error) {
	p, err := l.find(name)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, mj.NewError(mj.ErrTemplateNotFound, name)
	}
	return b, nil
}

func (l *miniJinjaLoader) load(name string) (string, error) {
	b, err := l.read(name)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", fmt.Errorf("template %q is not valid UTF-8", name)
	}
	return normalizeTemplateNewlines(string(b)), nil
}

// Unlike AddFunction, this callable uses the state it is invoked with, not the
// state it was looked up in. This matters when render/load_template pass the
// surrounding scope into another template.
type templateCallable mj.FunctionFunc

func (f templateCallable) Call(state value.State, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
	return f(state.(*mj.State), args, kwargs)
}

func addFunction(env *mj.Environment, name string, f mj.FunctionFunc) {
	env.AddGlobal(name, value.FromCallable(templateCallable(f)))
}

func bindArgs(args []value.Value, kwargs map[string]value.Value, names ...string) ([]value.Value, error) {
	if len(args) > len(names) {
		return nil, fmt.Errorf("expected at most %d arguments, got %d", len(names), len(args))
	}
	bound := make([]value.Value, len(names))
	copy(bound, args)
	for i := len(args); i < len(bound); i++ {
		bound[i] = value.Undefined()
	}
	for i, name := range names {
		if v, ok := kwargs[name]; ok {
			if i < len(args) {
				return nil, fmt.Errorf("multiple values for argument %q", name)
			}
			bound[i] = v
		}
	}
	for name := range kwargs {
		if !slices.Contains(names, name) {
			return nil, fmt.Errorf("unexpected argument %q", name)
		}
	}
	return bound, nil
}

func boundFunc(f func(*mj.State, []value.Value) (value.Value, error), names ...string) mj.FunctionFunc {
	return func(state *mj.State, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
		args, err := bindArgs(args, kwargs, names...)
		if err != nil {
			return value.Undefined(), err
		}
		return f(state, args)
	}
}

func stringArg(v value.Value, name string) (string, error) {
	if s, ok := v.AsString(); ok {
		return s, nil
	}
	return "", fmt.Errorf("%s must be a string, got %s", name, v.Kind())
}
