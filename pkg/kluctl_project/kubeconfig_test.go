package kluctl_project

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/getsops/sops/v3/age"
	"github.com/kluctl/kluctl/lib/yaml"
	"github.com/kluctl/kluctl/v2/pkg/types"
	"github.com/kluctl/kluctl/v2/pkg/vars/sops_test_resources"
	"github.com/stretchr/testify/require"
)

func TestLoadTargetKubeconfigSops(t *testing.T) {
	key, err := sops_test_resources.TestResources.ReadFile("test-key.txt")
	require.NoError(t, err)
	t.Setenv(age.SopsAgeKeyEnv, string(key))

	repo := t.TempDir()
	project := filepath.Join(repo, "project")
	require.NoError(t, os.Mkdir(project, 0700))
	data, err := os.ReadFile("testdata/kubeconfig.sops.yaml")
	require.NoError(t, err)
	// Use an extensionless filename and resolve it relative to the project, within the repo.
	path := filepath.Join(repo, "kubeconfig")
	require.NoError(t, os.WriteFile(path, data, 0600))
	target := &types.Target{Name: "test", Kubeconfig: &types.TargetKubeconfig{Path: "../kubeconfig"}}
	p := LoadedKluctlProject{Targets: []*types.Target{target}, LoadArgs: LoadKluctlProjectArgs{RepoRoot: repo, ProjectDir: project}}

	cfg, name, err := p.LoadK8sConfig(t.Context(), "test", "", false)
	require.NoError(t, err)
	require.Equal(t, "dev", name)
	require.Equal(t, "https://dev.example.invalid", cfg.Host)
	require.Equal(t, "fake-token-for-tests", cfg.BearerToken)

	cfg, name, err = p.LoadK8sConfig(t.Context(), "test", "prod", false)
	require.NoError(t, err)
	require.Equal(t, "prod", name)
	require.Equal(t, "https://prod.example.invalid", cfg.Host)

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, data, after)

	require.NoError(t, os.Remove(path))
	cfg, _, err = p.LoadK8sConfig(t.Context(), "test", "", true)
	require.NoError(t, err)
	require.Nil(t, cfg)
	_, _, err = p.LoadK8sConfig(t.Context(), "test", "", false)
	require.ErrorContains(t, err, "loading kubeconfig for target")
}

func TestReadKubeconfigRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, os.WriteFile(outside, []byte("not in repo"), 0600))
	if err := os.Symlink(outside, filepath.Join(root, "kubeconfig")); err != nil {
		t.Skipf("symlink creation not available: %v", err)
	}
	_, err := readKubeconfig(root, "kubeconfig")
	require.Error(t, err)
}

func TestLoadKubeconfigFromBytesRejectsLocalCredentials(t *testing.T) {
	const config = `apiVersion: v1
kind: Config
current-context: test
contexts:
- name: test
  context: {cluster: test, user: test}
clusters:
- name: test
  cluster: {server: https://example.invalid}
users:
- name: test
  user: `
	for _, user := range []string{
		`{tokenFile: /local/token}`,
		`{client-key: /local/key}`,
		`{exec: {command: example}}`,
		`{auth-provider: {name: example}}`,
	} {
		_, _, err := LoadKubeconfigFromBytes([]byte(config+user), nil)
		require.ErrorIs(t, err, errUnsupportedKubeconfig)
	}
}

func TestTargetKubeconfigSourceValidation(t *testing.T) {
	for _, invalid := range []string{
		`{}`,
		`{git: {url: https://example.invalid/configs}}`,
		`{git: {path: config.yaml}}`,
		`{path: local.yaml, git: {url: https://example.invalid/configs, path: config.yaml}}`,
	} {
		var source types.TargetKubeconfig
		require.Error(t, yaml.ReadYamlString(invalid, &source), invalid)
	}
}
