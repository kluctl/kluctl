package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExperimentalMiniJinja(t *testing.T) {
	cacheDir := t.TempDir()
	p := test_project.NewTestProject(t, test_project.WithCacheDir(cacheDir))
	p.SetEnv("KLUCTL_TEST_JINJA2_CACHE", "1")
	// Verify the CLI flag selects MiniJinja even when the suite uses Jinja2.
	p.SetEnv("KLUCTL_EXPERIMENTAL_MINIJINJA", "false")

	addConfigMapDeployment(p, "cm", map[string]string{
		"k": `{{ "mácic".replace("c", "g", 1) | slugify }}{{ 40 + 2 }}`,
	}, resourceOpts{name: "cm", namespace: p.TestSlug()})

	stdout, stderr := p.KluctlProcessMust(t, "render", "--experimental-minijinja", "--print-all")
	assert.Contains(t, stdout, "magic42")
	const warning = "Using the experimental MiniJinja renderer"
	assert.Equal(t, 1, strings.Count(stderr, warning))
	assert.NotContains(t, stdout, warning)
	require.NoDirExists(t, filepath.Join(cacheDir, "go-embed-jinja2"))
}

func TestEmbeddedPython(t *testing.T) {
	if useMiniJinja() {
		t.Skip("tests Python Jinja2 only")
	}
	cacheDir := t.TempDir()

	p := test_project.NewTestProject(t, test_project.WithCacheDir(cacheDir))
	p.SetEnv("KLUCTL_TEST_JINJA2_CACHE", "1")

	addConfigMapDeployment(p, "cm", map[string]string{
		"k":       `{{ "magic" }}{{ 40 + 2 }}`,
		"rounded": `rounded-{{ 2.5 | round }}`,
	}, resourceOpts{
		name:      "cm",
		namespace: p.TestSlug(),
	})

	stdout, stderr := p.KluctlProcessMust(t, "render", "--print-all")
	assert.Contains(t, stdout, "magic42")
	assert.NotContains(t, stderr, "Using the experimental MiniJinja renderer")
	assert.Contains(t, stdout, "rounded-2.0")
	assert.Contains(t, stderr, "the rendered YAML differs")
	assert.Contains(t, stderr, "https://github.com/kluctl/kluctl/issues")

	des, err := os.ReadDir(filepath.Join(cacheDir, "go-embed-jinja2"))
	assert.NoError(t, err)

	found := false
	for _, de := range des {
		if strings.HasPrefix(de.Name(), "kluctl-python-") {
			found = true
		}
	}
	assert.Truef(t, found, "extracted python distribution not found")
}

func TestSystemPython(t *testing.T) {
	if useMiniJinja() {
		t.Skip("tests Python Jinja2 only")
	}
	cacheDir := t.TempDir()

	p := test_project.NewTestProject(t, test_project.WithCacheDir(cacheDir))
	p.SetEnv("KLUCTL_TEST_JINJA2_CACHE", "1")
	p.SetEnv("KLUCTL_USE_SYSTEM_PYTHON", "1")

	addConfigMapDeployment(p, "cm", map[string]string{
		"k": `{{ "magic" }}{{ 40 + 2 }}`,
	}, resourceOpts{
		name:      "cm",
		namespace: p.TestSlug(),
	})

	stdout, _ := p.KluctlProcessMust(t, "render", "--print-all")
	assert.Contains(t, stdout, "magic42")

	des, err := os.ReadDir(filepath.Join(cacheDir, "go-embed-jinja2"))
	assert.NoError(t, err)

	found := false
	for _, de := range des {
		if strings.HasPrefix(de.Name(), "kluctl-python-") {
			found = true
		}
	}
	assert.Falsef(t, found, "extracted python distribution found even though we should have used the system distribution")
}
