package e2e

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/getsops/sops/v3"
	"github.com/getsops/sops/v3/aes"
	sopsage "github.com/getsops/sops/v3/age"
	"github.com/getsops/sops/v3/config"
	"github.com/getsops/sops/v3/stores/yaml"
	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/kluctl/kluctl/v2/pkg/utils/uo"
	"github.com/stretchr/testify/require"
)

func encryptTestKubeconfig(t *testing.T, data []byte) ([]byte, string) {
	t.Helper()
	identity, err := age.GenerateX25519Identity()
	require.NoError(t, err)
	key, err := sopsage.MasterKeyFromRecipient(identity.Recipient().String())
	require.NoError(t, err)
	store := yaml.NewStore(&config.YAMLStoreConfig{})
	branches, err := store.LoadPlainFile(data)
	require.NoError(t, err)
	tree := sops.Tree{
		Branches: branches,
		Metadata: sops.Metadata{
			KeyGroups:    []sops.KeyGroup{{key}},
			LastModified: time.Now().UTC(),
		},
	}
	dataKey, errs := tree.GenerateDataKey()
	require.Empty(t, errs)
	cipher := aes.NewCipher()
	mac, err := tree.Encrypt(dataKey, cipher)
	require.NoError(t, err)
	tree.Metadata.MessageAuthenticationCode, err = cipher.Encrypt(mac, dataKey, tree.Metadata.LastModified.Format(time.RFC3339))
	require.NoError(t, err)
	encrypted, err := store.EmitEncryptedFile(tree)
	require.NoError(t, err)
	return encrypted, identity.String()
}

func setTestTargetKubeconfig(t *testing.T, p *test_project.TestProject, data []byte, external bool) {
	t.Helper()
	const path = "kubeconfigs/test.yaml"
	writeConfig := func(repo *test_project.TestProject) {
		repo.UpdateFile(path, func(string) (string, error) { return string(data), nil }, "")
	}
	if !external {
		writeConfig(p)
		p.UpdateTarget("test", func(target *uo.UnstructuredObject) {
			require.NoError(t, target.SetNestedField("kubeconfigs/{{ target.name }}.yaml", "kubeconfig", "path"))
		})
		return
	}

	configRepo := test_project.NewTestProject(t)
	const branch = "kubeconfigs"
	createBranchAndTag(t, configRepo, branch, "", "", func() { writeConfig(configRepo) })
	p.UpdateTarget("test", func(target *uo.UnstructuredObject) {
		require.NoError(t, target.SetNestedField(map[string]any{
			"url":  configRepo.GitUrl(),
			"ref":  map[string]any{"branch": branch},
			"path": path,
		}, "kubeconfig", "git"))
	})
}

func TestTargetKubeconfig(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		external  bool
		encrypted bool
	}{
		{name: "local"},
		{name: "git", external: true},
		{name: "local-sops", encrypted: true},
		{name: "git-sops", external: true, encrypted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := prepareContextTest(t)
			data := defaultCluster2.Kubeconfig
			var key string
			if tc.encrypted {
				data, key = encryptTestKubeconfig(t, data)
			}
			setTestTargetKubeconfig(t, p, data, tc.external)

			if tc.encrypted {
				_, stderr, _ := p.KluctlProcess(t, "deploy", "--yes", "-t", "test")
				require.Contains(t, stderr, "decrypting kubeconfig")
				assertConfigMapNotExists(t, defaultCluster1, p.TestSlug(), "cm")
				assertConfigMapNotExists(t, defaultCluster2, p.TestSlug(), "cm")
				p.SetEnv(sopsage.SopsAgeKeyEnv, key)
			}

			p.KluctlProcessMust(t, "deploy", "--yes", "-t", "test")
			assertConfigMapExists(t, defaultCluster2, p.TestSlug(), "cm")
			assertConfigMapNotExists(t, defaultCluster1, p.TestSlug(), "cm")

			if tc.encrypted {
				p.SetEnv(sopsage.SopsAgeKeyEnv, "")
			}
			explicit := filepath.Join(t.TempDir(), "kubeconfig")
			require.NoError(t, os.WriteFile(explicit, defaultCluster1.Kubeconfig, 0600))
			p.KluctlProcessMust(t, "deploy", "--yes", "-t", "test", "--kubeconfig", explicit)
			assertConfigMapExists(t, defaultCluster1, p.TestSlug(), "cm")
		})
	}
}
