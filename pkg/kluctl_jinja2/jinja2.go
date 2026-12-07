package kluctl_jinja2

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kluctl/go-embed-python/embed_util"
	"github.com/kluctl/go-embed-python/python"
	"github.com/kluctl/kluctl/lib/go-jinja2"
	"github.com/kluctl/kluctl/v2/pkg/utils"
)

const parallelism = 4

type RendererOptions struct {
	Strict                bool
	UseSystemPython       bool
	ExperimentalMiniJinja bool
}

// NewRenderer selects the templating engine for a CLI command or reconciliation.
func NewRenderer(ctx context.Context, opts RendererOptions) (*jinja2.Jinja2, error) {
	if opts.ExperimentalMiniJinja {
		return jinja2.NewWithRenderer(newMiniJinjaRenderer(ctx, false), jinja2.WithStrict(opts.Strict)), nil
	}
	return NewKluctlJinja2(ctx, opts.Strict, opts.UseSystemPython)
}

func NewKluctlJinja2(ctx context.Context, strict bool, useSystemPython bool) (*jinja2.Jinja2, error) {
	tmpDir := filepath.Join(utils.GetCacheDir(ctx), "go-embed-jinja2")

	if testing.Testing() && os.Getenv("KLUCTL_TEST_JINJA2_CACHE") != "1" {
		// we share the cache for all tests, even though WithCacheDir is used in tests
		// otherwise things get really slow
		tmpDir = filepath.Join(os.TempDir(), "kluctl-tests-jinja2")
	}

	extSrc, err := embed_util.NewEmbeddedFilesWithTmpDir(ExtSource, filepath.Join(tmpDir, "kluctl-ext"), true)
	if err != nil {
		return nil, err
	}

	var systemPython python.Python
	if useSystemPython {
		systemPython = python.NewPython()
	}

	pythonExtensions := []string{
		"jinja2.ext.loopcontrols",
		"go_jinja2.ext.kluctl",
		"go_jinja2.ext.time",
		"ext.images_ext.ImagesExtension",
	}
	shadow := newMiniJinjaRenderer(ctx, true)
	return jinja2.NewJinja2("kluctl",
		parallelism,
		jinja2.WithPython(systemPython),
		jinja2.WithStrict(strict),
		jinja2.WithRendererWrapper(func(renderPython jinja2.RenderFunc) jinja2.RenderFunc {
			primary := func(jobs []*jinja2.RenderJob, isString bool, opts jinja2.RenderOptions) error {
				// MiniJinja already has native equivalents for these extensions.
				opts.Extensions = slices.Concat(pythonExtensions, opts.Extensions)
				return renderPython(jobs, isString, opts)
			}
			return compareRenderers(ctx, primary, shadow)
		}),
		jinja2.WithPythonPath(extSrc.GetExtractedPath()),
		jinja2.WithEmbeddedExtractDir(tmpDir),
	)
}
