package kluctl_jinja2

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"github.com/kluctl/kluctl/lib/go-jinja2"
	"github.com/kluctl/kluctl/lib/status"
	"github.com/kluctl/kluctl/lib/yaml"
)

func compareRenderers(ctx context.Context, primary, shadow jinja2.RenderFunc) jinja2.RenderFunc {
	return func(jobs []*jinja2.RenderJob, isString bool, opts jinja2.RenderOptions) error {
		shadowJobs := make([]*jinja2.RenderJob, len(jobs))
		for i, job := range jobs {
			shadowJobs[i] = &jinja2.RenderJob{Template: job.Template}
		}

		shadowOpts := opts
		shadowOpts.DebugTrace = false
		var shadowErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			shadowErr = shadow(shadowJobs, isString, shadowOpts)
		})
		primaryErr := primary(jobs, isString, opts)
		wg.Wait()
		if primaryErr != nil {
			return primaryErr
		}
		if ctx.Err() != nil {
			return nil
		}

		for i, job := range jobs {
			if job.Error != nil || job.Result == nil {
				continue
			}
			other := shadowJobs[i]
			var reason string
			if shadowErr != nil || other.Error != nil || other.Result == nil {
				reason = "MiniJinja failed to render"
			} else {
				reason = renderedYAMLDifference(*job.Result, *other.Result)
				if reason == "" {
					continue
				}
			}

			// Don't include rendered values, template strings, or renderer errors:
			// they can contain secrets.
			source := "a template string"
			if !isString {
				source = fmt.Sprintf("%q", job.Template)
			}
			status.Warningf(ctx, "MiniJinja compatibility issue in %s: %s. Using Python Jinja2 output. Please report this at https://github.com/kluctl/kluctl/issues.", source, reason)
		}
		return nil
	}
}

func renderedYAMLDifference(primary, shadow string) string {
	if primary == shadow {
		return ""
	}
	primaryDocs, err := yaml.ReadYamlAllString(primary)
	if err != nil {
		// Templates can render arbitrary text, not just YAML.
		return ""
	}
	shadowDocs, err := yaml.ReadYamlAllString(shadow)
	if err != nil {
		return "MiniJinja did not produce valid YAML"
	}
	if !reflect.DeepEqual(primaryDocs, shadowDocs) {
		return "the rendered YAML differs"
	}
	return ""
}
