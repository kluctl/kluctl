package e2e

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/kluctl/kluctl/v2/cmd/kluctl/commands"
	"helm.sh/helm/v4/pkg/registry"
)

func isCallKluctl() bool {
	return os.Getenv("CALL_KLUCTL") == "true"
}

func useMiniJinja() bool {
	enabled, _ := strconv.ParseBool(os.Getenv("KLUCTL_EXPERIMENTAL_MINIJINJA"))
	return enabled
}

func TestMain(m *testing.M) {
	// We use TestMain to run kluctl even though the test executable was invoked
	// This is clearly a hack, but it avoids the requirement to have a kluctl executable pre-built
	if isCallKluctl() {
		commands.Main()
		os.Exit(0)
	}

	registryConfigDir, err := os.MkdirTemp("", "kluctl-e2e-registry-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(registryConfigDir)

	helmConfigHome := filepath.Join(registryConfigDir, "helm")
	helmRegistryConfig := filepath.Join(helmConfigHome, registry.CredentialsFileBasename)
	dockerConfigDir := filepath.Join(registryConfigDir, "docker")
	// A dummy entry for an unused host prevents Helm's OCI client from detecting
	// the platform's default credential helper when it opens either config.
	for _, config := range []string{helmRegistryConfig, filepath.Join(dockerConfigDir, "config.json")} {
		if err := os.MkdirAll(filepath.Dir(config), 0700); err != nil {
			panic(err)
		}
		if err := os.WriteFile(config, []byte(`{"auths":{"unused.invalid":{}}}`), 0600); err != nil {
			panic(err)
		}
	}
	tmpFile2, err := os.CreateTemp("", "")
	if err != nil {
		panic(err)
	}
	tmpFile2.Close()
	defer func() {
		os.Remove(tmpFile2.Name())
	}()
	tmpDir1, err := os.MkdirTemp("", "")
	if err != nil {
		panic(err)
	}
	defer func() {
		os.RemoveAll(tmpDir1)
	}()
	tmpDir2, err := os.MkdirTemp("", "")
	if err != nil {
		panic(err)
	}
	defer func() {
		os.RemoveAll(tmpDir2)
	}()
	os.Setenv("HELM_CONFIG_HOME", helmConfigHome)
	os.Setenv("HELM_REGISTRY_CONFIG", helmRegistryConfig)
	os.Setenv("DOCKER_CONFIG", dockerConfigDir)
	os.Setenv("HELM_REPOSITORY_CONFIG", tmpFile2.Name())
	os.Setenv("HELM_REPOSITORY_CACHE", tmpDir1)
	os.Setenv("HELM_PLUGINS", tmpDir2)
	defer stopDefaultClusters()
	startDefaultClusters()

	// Returning lets the cleanup run before the test wrapper exits with m.Run's status.
	m.Run()
}
