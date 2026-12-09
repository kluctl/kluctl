package jinja2

import (
	"maps"
	"slices"

	"github.com/kluctl/go-embed-python/python"
)

// RenderOptions contains the effective options for a batch of render jobs.
type RenderOptions struct {
	DebugTrace   bool `json:"debugTrace"`
	NonStrict    bool `json:"nonStrict"`
	TrimBlocks   bool `json:"trimBlocks"`
	LstripBlocks bool `json:"lstripBlocks"`

	SearchDirs []string       `json:"searchDirs,omitempty"`
	Globals    map[string]any `json:"globals,omitempty"`

	Filters    map[string]string `json:"filters,omitempty"`
	Extensions []string          `json:"extensions,omitempty"`

	// not passed to renderer
	python                 python.Python
	pythonPath             []string
	embeddedExtractDir     string
	templateIgnoreRootPath string
	traceJsonSend          func(map[string]any)
	traceJsonReceive       func(map[string]any)
	wrapRenderer           func(RenderFunc) RenderFunc
}

type Jinja2Opt func(o *RenderOptions)

func (j *Jinja2) resolveOptions(opts []Jinja2Opt) RenderOptions {
	o := j.defaultOptions
	o.Globals = maps.Clone(o.Globals)
	o.Filters = maps.Clone(o.Filters)
	o.Extensions = slices.Clone(o.Extensions)
	o.SearchDirs = slices.Clone(o.SearchDirs)
	o.pythonPath = slices.Clone(o.pythonPath)
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// WithRendererWrapper wraps the renderer after jobs have been preprocessed.
func WithRendererWrapper(wrap func(RenderFunc) RenderFunc) Jinja2Opt {
	return func(o *RenderOptions) {
		o.wrapRenderer = wrap
	}
}

func WithDebugTrace(debugTrace bool) Jinja2Opt {
	return func(o *RenderOptions) {
		o.DebugTrace = debugTrace
	}
}

func WithPython(p python.Python) Jinja2Opt {
	return func(o *RenderOptions) {
		o.python = p
	}
}

func WithPythonPath(p string) Jinja2Opt {
	return func(o *RenderOptions) {
		o.pythonPath = append(o.pythonPath, p)
	}
}

func WithEmbeddedExtractDir(p string) Jinja2Opt {
	return func(o *RenderOptions) {
		o.embeddedExtractDir = p
	}
}

func WithStrict(strict bool) Jinja2Opt {
	return func(o *RenderOptions) {
		o.NonStrict = !strict
	}
}

func WithTrimBlocks(trimBlocks bool) Jinja2Opt {
	return func(o *RenderOptions) {
		o.TrimBlocks = trimBlocks
	}
}

func WithLStripBlocks(lstripBlocks bool) Jinja2Opt {
	return func(o *RenderOptions) {
		o.LstripBlocks = lstripBlocks
	}
}

func WithSearchDir(dir string) Jinja2Opt {
	return func(o *RenderOptions) {
		o.SearchDirs = append(o.SearchDirs, dir)
	}
}

func WithSearchDirs(dirs []string) Jinja2Opt {
	return func(o *RenderOptions) {
		o.SearchDirs = append(o.SearchDirs, dirs...)
	}
}

func WithGlobal(k string, v any) Jinja2Opt {
	return func(o *RenderOptions) {
		if o.Globals == nil {
			o.Globals = make(map[string]any)
		}
		o.Globals[k] = v
	}
}

func WithGlobals(globals map[string]any) Jinja2Opt {
	return func(o *RenderOptions) {
		if o.Globals == nil {
			o.Globals = make(map[string]any)
		}
		for k, v := range globals {
			o.Globals[k] = v
		}
	}
}

func WithTemplateIgnoreRootDir(dir string) Jinja2Opt {
	return func(o *RenderOptions) {
		o.templateIgnoreRootPath = dir
	}
}

// WithFilter adds a custom filter with `name` to the engine
//
// name: the name of the filter
// code: the code defines a filter function
//
// By default, name of the defined function should be same as the filter name.
// You can change this behaviour to set your filter name to 'xxx:yyy' format,
// then the real filter name is 'xxx' and the function name is 'yyy'.
//
// For example, you can use
//
//	WithFilter("add", "def add(x, y): return x + y")
//
// And also, you can use
//
//	WithFilter("add:my_add", "def my_add(x, y): return x + y")
func WithFilter(name string, code string) Jinja2Opt {
	return func(o *RenderOptions) {
		if o.Filters == nil {
			o.Filters = make(map[string]string)
		}

		o.Filters[name] = code
	}
}

func WithExtension(e string) Jinja2Opt {
	return func(o *RenderOptions) {
		o.Extensions = append(o.Extensions, e)
	}
}

func WithTraceJsonSend(f func(map[string]any)) Jinja2Opt {
	return func(o *RenderOptions) {
		o.traceJsonSend = f
	}
}

func WithTraceJsonReceive(f func(map[string]any)) Jinja2Opt {
	return func(o *RenderOptions) {
		o.traceJsonReceive = f
	}
}
