package kluctl_jinja2

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v6"
	kluctlGit "github.com/kluctl/kluctl/lib/git"
	mj "github.com/mitsuhiko/minijinja/minijinja-go/v2"
	"github.com/mitsuhiko/minijinja/minijinja-go/v2/value"
	"github.com/ohler55/ojg/jp"
)

func registerFunctions(env *mj.Environment, loader *miniJinjaLoader, shadow bool) {
	addFunction(env, "render", boundFunc(renderTemplateString, "string"))
	addFunction(env, "get_var", boundFunc(getVar, "path", "default"))
	addFunction(env, "merge_dict", boundFunc(mergeDict, "a", "b", "clone"))
	addFunction(env, "update_dict", boundFunc(updateDict, "a", "b"))
	addFunction(env, "raise", boundFunc(func(_ *mj.State, args []value.Value) (value.Value, error) {
		return value.Undefined(), mj.NewError(mj.ErrInvalidOperation, args[0].String())
	}, "msg"))
	addFunction(env, "debug_print", boundFunc(func(_ *mj.State, args []value.Value) (value.Value, error) {
		if !shadow {
			fmt.Fprintln(os.Stderr, "debug_print: "+args[0].String())
		}
		return value.FromString(""), nil
	}, "msg"))

	addFunction(env, "load_template", loadTemplate)
	addFunction(env, "load_base64", boundFunc(loader.loadBase64, "path", "width"))
	addFunction(env, "load_sha256", boundFunc(loadSHA256, "path", "digest_len"))
	addFunction(env, "load_latest_git_commit", boundFunc(loader.loadLatestGitCommit, "path", "sha_len"))
}

type nestedRenderDepthKey struct{}

func renderNested(state *mj.State, tmpl *mj.Template, overrides map[string]value.Value) (value.Value, error) {
	ctx := state.Context()
	depth, _ := ctx.Value(nestedRenderDepthKey{}).(int)
	if depth >= 64 {
		return value.Undefined(), fmt.Errorf("nested template render limit exceeded")
	}
	ctx = context.WithValue(ctx, nestedRenderDepthKey{}, depth+1)

	vars := currentVars(state)
	mergeInto(vars, overrides, true)
	s, err := tmpl.RenderCtx(ctx, value.FromMap(vars))
	return value.FromString(s), err
}

func currentVars(state *mj.State) map[string]value.Value {
	names := state.KnownVariables()
	vars := make(map[string]value.Value, len(names))
	for _, name := range names {
		vars[name] = state.Lookup(name)
	}
	return vars
}

func renderTemplateString(state *mj.State, args []value.Value) (value.Value, error) {
	s, err := stringArg(args[0], "string")
	if err != nil {
		return value.Undefined(), err
	}
	tmpl, err := state.Env().TemplateFromString(normalizeTemplateNewlines(s))
	if err != nil {
		return value.Undefined(), err
	}
	return renderNested(state, tmpl, nil)
}

func loadTemplate(state *mj.State, args []value.Value, kwargs map[string]value.Value) (value.Value, error) {
	kwargs = maps.Clone(kwargs)
	path, ok := kwargs["path"]
	if ok {
		if len(args) != 0 {
			return value.Undefined(), fmt.Errorf("multiple values for argument %q", "path")
		}
		delete(kwargs, "path")
	} else if len(args) == 1 {
		path = args[0]
	} else {
		return value.Undefined(), fmt.Errorf("load_template expects one path")
	}
	n, err := stringArg(path, "path")
	if err != nil {
		return value.Undefined(), err
	}
	tmpl, err := state.GetTemplate(joinTemplatePath(n, state.Name()))
	if err != nil {
		return value.Undefined(), err
	}
	return renderNested(state, tmpl, kwargs)
}

func loadSHA256(state *mj.State, args []value.Value) (value.Value, error) {
	if !state.Lookup("__calc_sha256__").IsUndefined() {
		return value.FromString("__self_sha256__"), nil
	}
	rendered, err := loadTemplate(state, args[:1], map[string]value.Value{"__calc_sha256__": value.True()})
	if err != nil {
		return value.Undefined(), err
	}
	return sha256Value(rendered.String(), args[1])
}

func sha256Value(s string, length value.Value) (value.Value, error) {
	return truncateDigest(fmt.Sprintf("%x", sha256.Sum256([]byte(s))), length)
}

func truncateDigest(digest string, length value.Value) (value.Value, error) {
	if !length.IsUndefined() && !length.IsNone() {
		n, ok := length.AsInt()
		if !ok {
			return value.Undefined(), fmt.Errorf("digest length must be an integer")
		}
		if n < 0 {
			n += int64(len(digest))
		}
		digest = digest[:max(0, min(n, int64(len(digest))))]
	}
	return value.FromString(digest), nil
}

func (l *miniJinjaLoader) loadBase64(state *mj.State, args []value.Value) (value.Value, error) {
	path, err := stringArg(args[0], "path")
	if err != nil {
		return value.Undefined(), err
	}
	b, err := l.read(joinTemplatePath(path, state.Name()))
	if err != nil {
		return value.Undefined(), err
	}
	s := base64.StdEncoding.EncodeToString(b)
	if args[1].IsTrue() {
		width, ok := args[1].AsInt()
		if !ok || width <= 0 {
			return value.Undefined(), fmt.Errorf("width must be a positive integer")
		}
		if width < int64(len(s)) {
			var wrapped strings.Builder
			for len(s) > int(width) {
				wrapped.WriteString(s[:width])
				wrapped.WriteByte('\n')
				s = s[width:]
			}
			wrapped.WriteString(s)
			s = wrapped.String()
		}
	}
	return value.FromString(s), nil
}

func (l *miniJinjaLoader) loadLatestGitCommit(state *mj.State, args []value.Value) (value.Value, error) {
	path, err := stringArg(args[0], "path")
	if err != nil {
		return value.Undefined(), err
	}
	filename, err := l.find(joinTemplatePath(path, state.Name()))
	if err != nil {
		return value.Undefined(), err
	}
	// Resolve the parent for repository discovery but keep the final path
	// component in case the file itself is a tracked symlink.
	dir, err := filepath.EvalSymlinks(filepath.Dir(filename))
	if err != nil {
		return value.Undefined(), err
	}
	root, err := kluctlGit.DetectGitRepositoryRoot(dir)
	if err != nil {
		return value.Undefined(), err
	}
	repo, err := git.PlainOpen(root)
	if err != nil {
		return value.Undefined(), err
	}
	defer repo.Close()
	file, err := filepath.Rel(root, filepath.Join(dir, filepath.Base(filename)))
	if err != nil {
		return value.Undefined(), err
	}
	file = filepath.ToSlash(file)
	commits, err := repo.Log(&git.LogOptions{FileName: &file, Order: git.LogOrderCommitterTime})
	if err != nil {
		return value.Undefined(), err
	}
	defer commits.Close()
	commit, err := commits.Next()
	if err == io.EOF {
		return value.Undefined(), fmt.Errorf("no commits found for path: %s", path)
	}
	if err != nil {
		return value.Undefined(), err
	}
	length := args[1]
	if !length.IsTrue() {
		length = value.None()
	}
	return truncateDigest(commit.Hash.String(), length)
}

func getVar(state *mj.State, args []value.Value) (value.Value, error) {
	paths, ok := args[0].AsSlice()
	if !ok {
		paths = args[:1]
	}
	vars := value.FromMap(currentVars(state))
	for _, p := range paths {
		path, err := stringArg(p, "path")
		if err != nil {
			return value.Undefined(), err
		}
		expr, err := jp.ParseString(path)
		if err != nil {
			return value.Undefined(), fmt.Errorf("invalid JSON path %q: %w", path, err)
		}
		// Use MiniJinja values directly for simple paths, preserving object identity.
		v, simple := lookupPath(vars, expr)
		if !simple {
			native, err := nativeValue(vars, 0)
			if err != nil {
				return value.Undefined(), err
			}
			matches := expr.Locate(native, 2)
			if len(matches) > 1 {
				return value.Undefined(), fmt.Errorf("only JSON paths with a single match are supported in get_var")
			}
			if len(matches) == 1 {
				v, _ = lookupPath(vars, matches[0])
			}
		}
		if !v.IsUndefined() {
			return v, nil
		}
	}
	if args[1].IsUndefined() {
		return value.None(), nil
	}
	return args[1], nil
}

func lookupPath(root value.Value, expr jp.Expr) (value.Value, bool) {
	v := root
	for _, f := range expr {
		switch f := f.(type) {
		case jp.Root:
			v = root
		case jp.At:
		case jp.Child:
			v = v.GetItem(value.FromString(string(f)))
		case jp.Nth:
			v = v.GetItem(value.FromInt(int64(f)))
		default:
			return value.Undefined(), false
		}
	}
	return v, true
}

func mergeDict(_ *mj.State, args []value.Value) (value.Value, error) {
	return mergeDictValues(args[0], args[1], args[2].IsUndefined() || args[2].IsTrue())
}

func updateDict(_ *mj.State, args []value.Value) (value.Value, error) {
	_, err := mergeDictValues(args[0], args[1], false)
	return value.FromString(""), err
}

func mergeDictValues(a, b value.Value, clone bool) (value.Value, error) {
	left, ok := a.AsMap()
	if !ok && !a.IsNone() {
		return value.Undefined(), fmt.Errorf("a must be a dictionary")
	}
	right, ok := b.AsMap()
	if !ok && !b.IsNone() {
		return value.Undefined(), fmt.Errorf("b must be a dictionary")
	}
	if left == nil {
		left = make(map[string]value.Value)
	} else if clone {
		a, err := copyContainers(a, 0)
		if err != nil {
			return value.Undefined(), err
		}
		left, _ = a.AsMap()
	}
	// Copy the input so that updating a dictionary with a map that refers to
	// itself does not create cycles in MiniJinja's map values.
	b, err := copyContainers(value.FromMap(right), 0)
	if err != nil {
		return value.Undefined(), err
	}
	right, _ = b.AsMap()
	mergeInto(left, right, false)
	return value.FromMap(left), nil
}

func mergeInto(dst, src map[string]value.Value, copyOnWrite bool) {
	for k, v := range src {
		if sub, ok := v.AsMap(); ok {
			if existing, ok := dst[k].AsMap(); ok {
				if copyOnWrite {
					existing = maps.Clone(existing)
				}
				mergeInto(existing, sub, copyOnWrite)
				v = value.FromMap(existing)
			}
		}
		dst[k] = v
	}
}

func copyContainers(v value.Value, depth int) (value.Value, error) {
	if depth > maxValueDepth {
		return value.Undefined(), fmt.Errorf("value is nested too deeply")
	}
	if m, ok := v.AsMap(); ok {
		result := make(map[string]value.Value, len(m))
		for k, x := range m {
			y, err := copyContainers(x, depth+1)
			if err != nil {
				return value.Undefined(), err
			}
			result[k] = y
		}
		return value.FromMap(result), nil
	}
	if s, ok := v.AsSlice(); ok {
		result := make([]value.Value, len(s))
		for i, x := range s {
			y, err := copyContainers(x, depth+1)
			if err != nil {
				return value.Undefined(), err
			}
			result[i] = y
		}
		return value.FromSlice(result), nil
	}
	return v, nil
}

func registerImages(env *mj.Environment) {
	env.AddGlobal("images", value.FromMap(map[string]value.Value{
		"get_image": value.FromCallable(templateCallable(boundFunc(func(_ *mj.State, args []value.Value) (value.Value, error) {
			image, err := stringArg(args[0], "image")
			if err != nil {
				return value.Undefined(), err
			}
			// The markers and payload are consumed by the deployment image resolver.
			payload, err := marshalJSON(map[string]string{"image": image})
			if err != nil {
				return value.Undefined(), err
			}
			return value.FromString("XXXXXbegin_get_image_" + base64.StdEncoding.EncodeToString([]byte(payload)) + "_end_get_imageXXXXX"), nil
		}, "image"))),
	}))
	env.AddGlobal("version", value.FromMap(map[string]value.Value{
		"semver": value.FromCallable(templateCallable(boundFunc(func(_ *mj.State, args []value.Value) (value.Value, error) {
			return value.FromString("semver(allow_no_nums=" + value.FromBool(args[0].IsTrue()).String() + ")"), nil
		}, "allow_no_nums"))),
		"prefix": value.FromCallable(templateCallable(boundFunc(func(_ *mj.State, args []value.Value) (value.Value, error) {
			s, err := stringArg(args[0], "s")
			if err != nil {
				return value.Undefined(), err
			}
			if args[1].IsNone() || args[1].IsUndefined() {
				return value.FromString(fmt.Sprintf(`prefix("%s")`, s)), nil
			}
			return value.FromString(fmt.Sprintf(`prefix("%s", suffix="%s")`, s, args[1].String())), nil
		}, "s", "suffix"))),
		"number": value.FromCallable(templateCallable(boundFunc(func(_ *mj.State, _ []value.Value) (value.Value, error) {
			return value.FromString("number()"), nil
		}))),
		"regex": value.FromCallable(templateCallable(boundFunc(func(_ *mj.State, args []value.Value) (value.Value, error) {
			r, err := stringArg(args[0], "r")
			if err != nil {
				return value.Undefined(), err
			}
			return value.FromString(fmt.Sprintf(`regex("%s")`, r)), nil
		}, "r"))),
	}))
}
