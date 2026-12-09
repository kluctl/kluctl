package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	porttool "github.com/kluctl/kluctl/v2/e2e/test-utils/port-tool"
	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/kluctl/kluctl/v2/pkg/types/result"
	"github.com/kluctl/kluctl/v2/pkg/utils/uo"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestNamespaceModeRoleOnly(t *testing.T) {
	t.Parallel()
	k := defaultCluster1
	p := test_project.NewTestProject(t)
	ns := p.TestSlug()
	otherNS := ns + "-other"
	createNamespace(t, k, ns)
	createNamespace(t, k, otherNS)

	user, err := k.AddUser(envtest.User{Name: ns}, nil)
	require.NoError(t, err)
	rbac := buildSingleNamespaceRbac(ns, ns, nil, []schema.GroupResource{{Resource: "configmaps"}, {Resource: "secrets"}})
	for _, obj := range rbac {
		if kind := obj.GetK8sGVK().Kind; kind == "Role" || kind == "RoleBinding" {
			k.MustApply(t, obj)
		}
	}
	kc, err := user.KubeConfig()
	require.NoError(t, err)
	kubeconfig := getKubeconfigTmpFile(t, kc)
	p.AddExtraArgs("--kubeconfig", kubeconfig)
	p.UpdateTarget("test", func(target *uo.UnstructuredObject) {
		require.NoError(t, target.SetNestedField(ns, "discriminator"))
		require.NoError(t, target.SetNestedField(ns, "namespace"))
	})

	addConfigMapDeployment(p, "cm", nil, resourceOpts{name: "workload"})
	k.MustApply(t, createConfigMapObject(nil, resourceOpts{
		name: "workload", namespace: otherNS, labels: map[string]string{"kluctl.io/discriminator": ns},
	}))

	p.KluctlMust(t, "deploy", "-t", "test", "--namespace", ns, "--yes", "--dry-run")
	assertConfigMapNotExists(t, k, ns, "workload")
	first, _ := p.KluctlMustCommandResult(t, "deploy", "-t", "test", "--yes", "-oyaml")
	assertConfigMapExists(t, k, ns, "workload")
	require.Empty(t, first.ClusterInfo.ClusterId)
	require.Empty(t, first.Warnings)

	p.DeleteKustomizeDeployment("cm")
	last, _ := p.KluctlMustCommandResult(t, "prune", "-t", "test", "--yes", "--keep-command-results-count=1", "-oyaml")
	assertConfigMapNotExists(t, k, ns, "workload")
	assertConfigMapExists(t, k, otherNS, "workload")
	var secrets corev1.SecretList
	require.NoError(t, k.Client.List(t.Context(), &secrets, client.InNamespace(ns), client.HasLabels{"kluctl.io/command-result-id"}))
	require.Len(t, secrets.Items, 1)
	require.Equal(t, last.Id, secrets.Items[0].Labels["kluctl.io/command-result-id"])

	// The WebUI runs under the same Role-only credentials and reads the saved result.
	baseURL := startNamespaceWebUI(t, kubeconfig, ns)
	hc := &http.Client{Timeout: time.Second}
	url := baseURL + "/api/getCommandResult?resultId=" + last.Id
	var stored result.CommandResult
	require.Eventually(t, func() bool {
		res, err := hc.Get(url)
		if err != nil {
			return false
		}
		defer res.Body.Close()
		return res.StatusCode == http.StatusOK && json.NewDecoder(res.Body).Decode(&stored) == nil
	}, 15*time.Second, 100*time.Millisecond)
	require.Equal(t, last.Id, stored.Id)
	require.Empty(t, stored.ClusterInfo.ClusterId)
	require.NotEmpty(t, stored.TargetKey.ClusterId) // WebUI uses the source connection for grouping, without changing the saved identity.

	addConfigMapDeployment(p, "other", nil, resourceOpts{name: "rejected", namespace: otherNS})
	_, _, err = p.Kluctl(t, "deploy", "-t", "test", "--namespace", ns, "--yes")
	require.ErrorContains(t, err, "outside namespace")
	assertConfigMapNotExists(t, k, otherNS, "rejected")

	p.DeleteKustomizeDeployment("other")
	p.AddKustomizeDeployment("ns", []test_project.KustomizeResource{{Name: "namespace.yml", Content: createCoreV1Object("Namespace", resourceOpts{name: ns})}}, nil)
	// The API denied Namespace discovery earlier, but no manifest used that kind.
	// Once Namespace is present in the project, even prune must report the denial.
	r, _ := p.KluctlMustCommandResult(t, "prune", "-t", "test", "--namespace", ns, "--yes", "-oyaml")
	require.NotEmpty(t, r.Warnings)
	require.Contains(t, fmt.Sprint(r.Warnings), "cannot list resource \"namespaces\"")
}

func startNamespaceWebUI(t *testing.T, kubeconfig, namespace string, contexts ...string) string {
	t.Helper()
	port := porttool.NextFreePort("127.0.0.1")
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	exe, err := os.Executable()
	require.NoError(t, err)
	args := []string{"webui", "run", "--only-api", "--kubeconfig", kubeconfig, "--namespace", namespace,
		"--host", "127.0.0.1", "--port", fmt.Sprint(port), "--no-update-check"}
	for _, name := range contexts {
		args = append(args, "--context", name)
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = append(os.Environ(), "CALL_KLUCTL=true")
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func TestNamespaceModeClusterScoped(t *testing.T) {
	t.Parallel()
	k := defaultCluster1
	p := test_project.NewTestProject(t)
	ns := p.TestSlug()
	otherNS := ns + "-other"
	createNamespace(t, k, ns)
	createNamespace(t, k, otherNS)
	p.AddExtraArgs("--kubeconfig", getKubeconfigTmpFile(t, k.Kubeconfig))
	p.UpdateTarget("test", func(target *uo.UnstructuredObject) {
		require.NoError(t, target.SetNestedField(ns, "discriminator"))
		require.NoError(t, target.SetNestedField(otherNS, "namespace"))
	})
	addConfigMapDeployment(p, "cm", nil, resourceOpts{name: "workload"})
	addConfigMapDeployment(p, "orphan", nil, resourceOpts{name: "orphan"})
	role := &rbacv1.ClusterRole{}
	role.SetGroupVersionKind(rbacv1.SchemeGroupVersion.WithKind("ClusterRole"))
	role.Name = ns
	roleObject := uo.FromStructMust(role)
	p.AddKustomizeDeployment("cluster", []test_project.KustomizeResource{{Name: "role.yml", Content: roleObject}}, nil)

	p.KluctlMust(t, "deploy", "-t", "test", "--namespace", ns, "--yes")
	require.NoError(t, k.Client.Get(t.Context(), client.ObjectKey{Name: role.Name}, roleObject.Clone().ToUnstructured()))
	assertConfigMapExists(t, k, ns, "workload")

	assertConfigMapExists(t, k, ns, "orphan")
	// Use the same name, discriminator and field manager so only the
	// namespace prevents prune from also deleting this object.
	otherOrphan := createConfigMapObject(nil, resourceOpts{
		name: "orphan", namespace: otherNS, labels: map[string]string{"kluctl.io/discriminator": ns},
	})
	require.NoError(t, k.Client.Patch(t.Context(), otherOrphan.ToUnstructured(), client.Apply, client.FieldOwner("kluctl")))

	p.DeleteKustomizeDeployment("cluster")
	p.DeleteKustomizeDeployment("orphan")
	p.KluctlMust(t, "prune", "-t", "test", "--namespace", ns, "--yes")
	assertConfigMapNotExists(t, k, ns, "orphan")
	assertConfigMapExists(t, k, otherNS, "orphan")
	err := k.Client.Get(t.Context(), client.ObjectKey{Name: role.Name}, roleObject.Clone().ToUnstructured())
	require.True(t, apierrors.IsNotFound(err), "expected the orphaned cluster-scoped resource to be pruned, got %v", err)
	assertConfigMapExists(t, k, ns, "workload")
}
