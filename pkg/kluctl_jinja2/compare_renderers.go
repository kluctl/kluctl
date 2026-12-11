package kluctl_jinja2

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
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

			// Report YAML field paths, not their values, template strings, or raw
			// renderer errors, which can contain secrets.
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
	if reflect.DeepEqual(primaryDocs, shadowDocs) {
		return ""
	}

	var diff yamlDiff
	if len(primaryDocs) != len(shadowDocs) {
		diff.add(fmt.Sprintf("document count: Python Jinja2 %d, MiniJinja %d", len(primaryDocs), len(shadowDocs)))
	}
	for i := 0; i < min(len(primaryDocs), len(shadowDocs)) && !diff.truncated; i++ {
		diff.compare(fmt.Sprintf("document %d", i+1), primaryDocs[i], shadowDocs[i])
	}
	if len(diff.details) == 0 {
		return ""
	}
	if diff.truncated {
		diff.details = append(diff.details, "further differences omitted")
	}
	return "the rendered YAML differs: " + strings.Join(diff.details, "; ")
}

const maxYAMLDiffDetails = 5

type yamlDiff struct {
	details   []string
	truncated bool
}

func (d *yamlDiff) add(detail string) {
	if len(d.details) == maxYAMLDiffDetails {
		d.truncated = true
		return
	}
	d.details = append(d.details, detail)
}

func (d *yamlDiff) compare(path string, primary, shadow any) {
	if reflect.TypeOf(primary) != reflect.TypeOf(shadow) {
		d.add(fmt.Sprintf("%s: type changed (Python Jinja2: %s, MiniJinja: %s)", path, yamlType(primary), yamlType(shadow)))
		return
	}
	switch p := primary.(type) {
	case map[string]any:
		s := shadow.(map[string]any)
		keys := slices.AppendSeq(slices.Collect(maps.Keys(p)), maps.Keys(s))
		slices.Sort(keys)
		for _, key := range slices.Compact(keys) {
			if d.truncated {
				return
			}
			field := fmt.Sprintf("%s[%q]", path, key)
			pv, inPrimary := p[key]
			sv, inShadow := s[key]
			switch {
			case !inPrimary:
				d.add(field + ": only in MiniJinja")
			case !inShadow:
				d.add(field + ": only in Python Jinja2")
			default:
				d.compare(field, pv, sv)
			}
		}
	case []any:
		s := shadow.([]any)
		if len(p) != len(s) {
			d.add(fmt.Sprintf("%s: list length changed (Python Jinja2: %d, MiniJinja: %d)", path, len(p), len(s)))
		}
		for i := 0; i < min(len(p), len(s)) && !d.truncated; i++ {
			d.compare(fmt.Sprintf("%s[%d]", path, i), p[i], s[i])
		}
	default:
		if !reflect.DeepEqual(primary, shadow) {
			d.add(path + ": value changed")
		}
	}
}

func yamlType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "mapping"
	case []any:
		return "list"
	case float64:
		return "number"
	default:
		return fmt.Sprintf("%T", v)
	}
}
