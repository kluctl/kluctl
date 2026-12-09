package e2e

import (
	"path/filepath"
	"testing"

	testutils "github.com/kluctl/kluctl/v2/e2e/test-utils"
	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/kluctl/kluctl/v2/pkg/utils/uo"
	"github.com/stretchr/testify/require"
)

func TestNamespaceHelmLookupWithAdminCredentials(t *testing.T) {
	t.Parallel()
	k := defaultCluster1
	p := test_project.NewTestProject(t)
	ns := p.TestSlug()
	otherNS := ns + "-other"
	p.AddExtraArgs("--kubeconfig", getKubeconfigTmpFile(t, k.Kubeconfig))
	for namespace, value := range map[string]string{ns: "local-value", otherNS: "other-value"} {
		createNamespace(t, k, namespace)
		k.MustApply(t, createConfigMapObject(map[string]string{"a": value}, resourceOpts{name: "lookup-cm", namespace: namespace}))
	}

	p.AddHelmDeployment("helm", testutils.NewHelmTestRepoLocal("../test-chart"), "", "", "lookup", ns, map[string]any{
		"lookup": true, "lookupName": "lookup-cm", "lookupNamespace": ns,
	})
	testutils.CreateHelmDir(t, "test-chart", "0.1.0", filepath.Join(p.LocalProjectDir(), "test-chart"))

	rendered, _ := p.KluctlMust(t, "render", "--print-all", "--namespace", ns)
	assertNestedFieldEquals(t, uo.FromStringMust(rendered), "local-value", "data", "lookup")

	p.UpdateYaml("helm/helm-values.yaml", func(values *uo.UnstructuredObject) error {
		return values.SetNestedField(otherNS, "lookupNamespace")
	}, "")
	// The same credentials can look up the object without namespace mode.
	rendered, _ = p.KluctlMust(t, "render", "--print-all")
	assertNestedFieldEquals(t, uo.FromStringMust(rendered), "other-value", "data", "lookup")

	_, _, err := p.Kluctl(t, "render", "--print-all", "--namespace", ns)
	require.ErrorContains(t, err, "outside namespace")
	require.ErrorContains(t, err, "/namespaces/"+otherNS+"/configmaps/lookup-cm")
}
