package kluctl_jinja2

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kluctl/kluctl/lib/go-jinja2"
	"github.com/kluctl/kluctl/lib/status"
	"github.com/stretchr/testify/require"
)

func TestCompareRenderers(t *testing.T) {
	for _, tc := range []struct {
		name       string
		primary    string
		shadow     string
		primaryErr error
		shadowErr  error
		wantReason string
	}{
		{name: "formatting only", primary: "a: 1\nb: 'text'\n---\n- 2\n- 3", shadow: "{b: text, a: 1} # comment\n---\n[2, 3]"},
		{name: "second document differs", primary: "a: 1\n---\n[2, 3]", shadow: "a: 1\n---\n[3, 2]", wantReason: "document 2[0]: value changed; document 2[1]: value changed"},
		{name: "scalar type differs", primary: "a: 1", shadow: "a: '1'", wantReason: `document 1["a"]: type changed (Python Jinja2: number, MiniJinja: string)`},
		{name: "field value differs", primary: "data: {token: sensitive-primary}", shadow: "data: {token: sensitive-shadow}", wantReason: `document 1["data"]["token"]: value changed`},
		{name: "fields added and removed", primary: "{z: null, a: 1}", shadow: "{b: 1, a: 1}", wantReason: `document 1["b"]: only in MiniJinja; document 1["z"]: only in Python Jinja2`},
		{name: "list length differs", primary: "items: [1, 2]", shadow: "items: [1]", wantReason: `document 1["items"]: list length changed (Python Jinja2: 2, MiniJinja: 1)`},
		{name: "document count differs", primary: "a: 1\n---\nb: 2", shadow: "a: 1", wantReason: "document count: Python Jinja2 2, MiniJinja 1"},
		{name: "non YAML", primary: "[not YAML", shadow: "[also not YAML"},
		{name: "shadow produced invalid YAML", primary: "a: 1", shadow: "[not YAML", wantReason: "MiniJinja did not produce valid YAML"},
		{name: "only shadow render failed", primary: "[not YAML", shadowErr: errors.New("sensitive error"), wantReason: "MiniJinja failed to render"},
		{name: "only primary render failed", primaryErr: errors.New("Python error"), shadow: "a: 1"},
		{name: "both renders failed", primaryErr: errors.New("Python error"), shadowErr: errors.New("MiniJinja error")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warnings []string
			ctx := status.NewContext(t.Context(), status.NewSimpleStatusHandler(func(level status.Level, message string) {
				require.Equal(t, status.Level(status.LevelWarning), level)
				warnings = append(warnings, message)
			}, false))
			primary := func(jobs []*jinja2.RenderJob, _ bool, _ jinja2.RenderOptions) error {
				if tc.primaryErr != nil {
					jobs[0].Error = tc.primaryErr
				} else {
					jobs[0].Result = &tc.primary
				}
				return nil
			}
			shadow := func(jobs []*jinja2.RenderJob, _ bool, _ jinja2.RenderOptions) error {
				jobs[0].Result = &tc.shadow
				jobs[0].Error = tc.shadowErr
				return nil
			}
			job := &jinja2.RenderJob{Template: "sensitive template"}
			require.NoError(t, compareRenderers(ctx, primary, shadow)([]*jinja2.RenderJob{job}, true, jinja2.RenderOptions{}))
			if tc.primaryErr != nil {
				require.ErrorIs(t, job.Error, tc.primaryErr)
				require.Nil(t, job.Result)
			} else {
				require.Equal(t, &tc.primary, job.Result)
				require.NoError(t, job.Error)
			}
			if tc.wantReason == "" {
				require.Empty(t, warnings)
			} else {
				require.Len(t, warnings, 1)
				require.Contains(t, warnings[0], tc.wantReason)
				require.Contains(t, warnings[0], "Please report this at https://github.com/kluctl/kluctl/issues")
				require.NotContains(t, warnings[0], "sensitive")
			}
		})
	}
}

func TestRenderedYAMLDifferenceLimitsDetails(t *testing.T) {
	got := renderedYAMLDifference("[1, 1, 1, 1, 1, 1]", "[2, 2, 2, 2, 2, 2]")
	require.Equal(t, "the rendered YAML differs: document 1[0]: value changed; document 1[1]: value changed; "+
		"document 1[2]: value changed; document 1[3]: value changed; document 1[4]: value changed; further differences omitted", got)
}

func TestPythonRendererComparesMiniJinja(t *testing.T) {
	var warnings []string
	ctx := status.NewContext(t.Context(), status.NewSimpleStatusHandler(func(level status.Level, message string) {
		if level == status.LevelWarning {
			warnings = append(warnings, message)
		}
	}, false))

	file := filepath.Join(t.TempDir(), "template.yaml")
	// Python rounds ties to even; MiniJinja rounds ties away from zero.
	require.NoError(t, os.WriteFile(file, []byte("value: {{ n | round }}\n"), 0o600))

	python, err := NewRenderer(ctx, RendererOptions{Strict: true})
	require.NoError(t, err)
	t.Cleanup(python.Close)
	got, err := python.RenderFile(file, jinja2.WithGlobal("n", 2.5))
	require.NoError(t, err)
	require.Equal(t, "value: 2.0", got)
	require.Len(t, warnings, 1)
	require.Contains(t, warnings[0], "template.yaml")
	require.Contains(t, warnings[0], `the rendered YAML differs: document 1["value"]: value changed`)

	warnings = nil
	mini, err := NewRenderer(ctx, RendererOptions{Strict: true, ExperimentalMiniJinja: true})
	require.NoError(t, err)
	t.Cleanup(mini.Close)
	got, err = mini.RenderFile(file, jinja2.WithGlobal("n", 2.5))
	require.NoError(t, err)
	require.Contains(t, got, "value: 3")
	require.Empty(t, warnings)
}
