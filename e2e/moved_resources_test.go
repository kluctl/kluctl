package e2e

import (
	"context"
	"strings"
	"testing"

	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/kluctl/kluctl/v2/pkg/prompts"
	"github.com/stretchr/testify/require"
)

type movedResourcesPrompt func(string) string

func (p movedResourcesPrompt) Prompt(_ context.Context, _ bool, message string) (string, error) {
	return p(message), nil
}

func TestMovedResources(t *testing.T) {
	t.Parallel()
	p := test_project.NewTestProject(t)
	createNamespace(t, defaultCluster1, p.TestSlug())
	p.UpdateTarget("test", nil)

	opts := resourceOpts{name: "app", namespace: p.TestSlug(), tags: []string{"legacy"}}
	data := map[string]string{"config": "unchanged"}
	addConfigMapDeployment(p, "legacy", data, opts)
	p.KluctlMust(t, "deploy", "--yes", "-t", "test")
	p.DeleteKustomizeDeployment("legacy")
	opts.tags = []string{"api"}
	addConfigMapDeployment(p, "api", data, opts)

	const section = "Moved/adopted resources:\n"
	const rawDirPath = `metadata.annotations["kluctl.io/deployment-item-dir"]`
	want := section + "  " + p.TestSlug() + "/ConfigMap/app\n" +
		"    Tags: -legacy, +api\n    Deployment item dir: legacy → api\n"
	stdout, _ := p.KluctlMust(t, "diff", "-t", "test")
	require.Contains(t, stdout, want)
	require.NotContains(t, stdout, "Changed objects:")
	require.NotContains(t, stdout, rawDirPath)

	stdout, _ = p.KluctlMust(t, "diff", "-t", "test", "--ignore-kluctl-metadata")
	require.Empty(t, stdout)
	stdout, _ = p.KluctlMust(t, "diff", "-t", "test", "--ignore-tags")
	require.Contains(t, stdout, "Deployment item dir: legacy → api")
	require.NotContains(t, stdout, "Tags:")
	stdout, _ = p.KluctlMust(t, "diff", "-t", "test", "--ignore-labels")
	require.Contains(t, stdout, "Deployment item dir: legacy → api")
	require.NotContains(t, stdout, "Tags:")
	stdout, _ = p.KluctlMust(t, "diff", "-t", "test", "--ignore-annotations")
	require.Contains(t, stdout, "Tags: -legacy, +api")
	require.NotContains(t, stdout, "Deployment item dir:")

	asked := 0
	ctx := prompts.NewContext(t.Context(), movedResourcesPrompt(func(message string) string {
		asked++
		require.Contains(t, message, "The diff succeeded, do you want to proceed?")
		return "yes"
	}))
	stdout, _, err := test_project.KluctlExecute(t, ctx, t.Log, "deploy", "--project-dir", p.LocalProjectDir(), "-t", "test")
	require.NoError(t, err)
	require.Equal(t, 1, asked)
	require.Equal(t, 2, strings.Count(stdout, want), "expected the move in both the preview and the deploy result")
	require.NotContains(t, stdout, rawDirPath)

	stdout, _ = p.KluctlMust(t, "diff", "-t", "test")
	require.Empty(t, stdout)
}
