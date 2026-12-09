package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kluctl/kluctl/v2/e2e/test-utils"
	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/kluctl/kluctl/v2/pkg/utils/uo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type hooksTestContext struct {
	k        *test_utils.EnvTestCluster
	p        *test_project.TestProject
	runCount int
}

const hooksTestRunLabel = "tests.kluctl.io/runCount"

func (s *hooksTestContext) addHookConfigMap(dir string, opts resourceOpts, isHelm bool, hook string, hookDeletionPolicy string) {
	annotations := make(map[string]string)
	if isHelm {
		annotations["helm.sh/hook"] = hook
		if hookDeletionPolicy != "" {
			annotations["helm.sh/hook-deletion-policy"] = hookDeletionPolicy
		}
	} else {
		annotations["kluctl.io/hook"] = hook
	}
	if hookDeletionPolicy != "" {
		annotations["kluctl.io/hook-deletion-policy"] = hookDeletionPolicy
	}

	opts.annotations = uo.CopyMergeStrMap(opts.annotations, annotations)

	s.addConfigMap(dir, opts)
}

func (s *hooksTestContext) addConfigMap(dir string, opts resourceOpts) {
	o := uo.New()
	o.SetK8sGVKs("", "v1", "ConfigMap")
	mergeMetadata(o, opts)
	o.SetNestedField(map[string]interface{}{}, "data")
	s.p.AddKustomizeResources(dir, []test_project.KustomizeResource{
		{Name: fmt.Sprintf("%s.yml", opts.name), Content: o},
	})
}

func prepareHookTestProject(t *testing.T, hook string, hookDeletionPolicy string, isHelm bool) *hooksTestContext {
	s := prepareHookTestProjectBase(t)

	s.p.AddKustomizeDeployment("hook", nil, nil)

	s.addConfigMap("hook", resourceOpts{name: "cm1", namespace: s.p.TestSlug()})
	s.addHookConfigMap("hook", resourceOpts{name: "hook1", namespace: s.p.TestSlug()}, isHelm, hook, hookDeletionPolicy)

	return s
}

func prepareHookTestProjectBase(t *testing.T) *hooksTestContext {
	s := &hooksTestContext{
		k: defaultCluster2,
		p: test_project.NewTestProject(t),
	}

	createNamespace(t, s.k, s.p.TestSlug())

	s.p.UpdateTarget("test", func(target *uo.UnstructuredObject) {
		_ = target.SetNestedField(s.k.Context, "context")
	})

	return s
}

func (s *hooksTestContext) ensureHookExecuted(t *testing.T, expectedCms ...string) {
	t.Helper()
	_, err := s.ensureHookExecuted2(t, 0, expectedCms...)
	assert.NoError(t, err)
}

func (s *hooksTestContext) ensureHookExecuted2(t *testing.T, timeout time.Duration, expectedCms ...string) (string, error) {
	t.Helper()
	var args []string
	if timeout != 0 {
		args = append(args, "--timeout", timeout.String())
	}
	return s.deployAndAssertConfigMaps(t, expectedCms, args...)
}

func (s *hooksTestContext) deployAndAssertConfigMaps(t *testing.T, expectedCms []string, extraArgs ...string) (string, error) {
	t.Helper()
	s.runCount++
	run := fmt.Sprintf("%d", s.runCount)
	s.p.UpdateDeploymentYaml(".", func(o *uo.UnstructuredObject) error {
		return o.SetNestedField(run, "commonLabels", hooksTestRunLabel)
	})

	namespace := s.p.TestSlug()
	var cms corev1.ConfigMapList
	require.NoError(t, s.k.Client.List(t.Context(), &cms, client.InNamespace(namespace)))
	changes, err := s.k.Client.Watch(t.Context(), &corev1.ConfigMapList{}, &client.ListOptions{
		Namespace: namespace,
		Raw:       &metav1.ListOptions{ResourceVersion: cms.ResourceVersion},
	})
	require.NoError(t, err)
	defer changes.Stop()

	args := append([]string{"deploy", "--yes", "-t", "test"}, extraArgs...)
	_, stderr, deployErr := s.p.Kluctl(t, args...)

	// The marker is written after deploy returns. Seeing it on the same watch
	// means we have read all prior changes, including any unexpected writes.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	marker := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Namespace:    namespace,
		GenerateName: "hooks-test-watch-end-",
	}}
	require.NoError(t, s.k.Client.Create(ctx, marker))

	var seen []string
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for ConfigMap watch marker %s: %v (seen: %v)", marker.Name, ctx.Err(), seen)
		case event, ok := <-changes.ResultChan():
			require.True(t, ok, "ConfigMap watch closed before marker %s (seen: %v)", marker.Name, seen)
			if event.Type == watch.Error {
				t.Fatalf("ConfigMap watch failed before marker %s: %v", marker.Name, apierrors.FromObject(event.Object))
			}
			if event.Type != watch.Added && event.Type != watch.Modified {
				continue
			}
			cm, ok := event.Object.(*corev1.ConfigMap)
			require.True(t, ok, "unexpected ConfigMap watch object %T", event.Object)
			if cm.UID == marker.UID {
				assert.Equal(t, expectedCms, seen)
				return stderr, deployErr
			}
			if cm.Labels[hooksTestRunLabel] == run {
				t.Logf("ConfigMap watch: %s %s/%s (uid=%s)", event.Type, cm.Namespace, cm.Name, cm.UID)
				seen = append(seen, cm.Name)
			}
		}
	}
}

func TestHooksPreDeployInitial(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "pre-deploy-initial", "", false)
	s.ensureHookExecuted(t, "hook1", "cm1")
	s.ensureHookExecuted(t, "cm1")
}

func TestHooksPostDeployInitial(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "post-deploy-initial", "", false)
	s.ensureHookExecuted(t, "cm1", "hook1")
	s.ensureHookExecuted(t, "cm1")
}

func TestHooksPreDeployUpgrade(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "pre-deploy-upgrade", "", false)
	s.ensureHookExecuted(t, "cm1")
	s.ensureHookExecuted(t, "hook1", "cm1")
	s.ensureHookExecuted(t, "hook1", "cm1")
}

func TestHooksPostDeployUpgrade(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "post-deploy-upgrade", "", false)
	s.ensureHookExecuted(t, "cm1")
	s.ensureHookExecuted(t, "cm1", "hook1")
	s.ensureHookExecuted(t, "cm1", "hook1")
}

func doTestHooksPreDeploy(t *testing.T, hooks string) {
	s := prepareHookTestProject(t, hooks, "", false)
	s.ensureHookExecuted(t, "hook1", "cm1")
	s.ensureHookExecuted(t, "hook1", "cm1")
}

func doTestHooksPostDeploy(t *testing.T, hooks string) {
	s := prepareHookTestProject(t, hooks, "", false)
	s.ensureHookExecuted(t, "cm1", "hook1")
	s.ensureHookExecuted(t, "cm1", "hook1")
}

func doTestHooksPrePostDeploy(t *testing.T, hooks string) {
	s := prepareHookTestProject(t, hooks, "", false)
	s.ensureHookExecuted(t, "hook1", "cm1", "hook1")
	s.ensureHookExecuted(t, "hook1", "cm1", "hook1")
}

func TestHooksPreDeploy(t *testing.T) {
	t.Parallel()
	doTestHooksPreDeploy(t, "pre-deploy")
}

func TestHooksPreDeploy2(t *testing.T) {
	t.Parallel()
	// same as pre-deploy
	doTestHooksPreDeploy(t, "pre-deploy-initial,pre-deploy-upgrade")
}

func TestHooksPostDeploy(t *testing.T) {
	t.Parallel()
	doTestHooksPostDeploy(t, "post-deploy")
}

func TestHooksPostDeploy2(t *testing.T) {
	t.Parallel()
	// same as post-deploy
	doTestHooksPostDeploy(t, "post-deploy-initial,post-deploy-upgrade")
}

func TestHooksPrePostDeploy(t *testing.T) {
	t.Parallel()
	doTestHooksPrePostDeploy(t, "pre-deploy,post-deploy")
}

func TestHooksPrePostDeploy2(t *testing.T) {
	t.Parallel()
	doTestHooksPrePostDeploy(t, "pre-deploy-initial,pre-deploy-upgrade,post-deploy-initial,post-deploy-upgrade")
}

func TestHooksPreDelete(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "pre-delete", "", true)
	s.ensureHookExecuted(t, "cm1") // none is executed actually
}

func TestHooksPostDelete(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "post-delete", "", true)
	s.ensureHookExecuted(t, "cm1") // none is executed actually
}

func TestHooksDeleteAndDeploy(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "post-delete,post-install", "", true)
	s.ensureHookExecuted(t, "cm1", "hook1")
}

func TestHooksPreRollback(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "pre-rollback", "", true)
	s.ensureHookExecuted(t, "cm1") // none is executed actually
}

func TestHooksPostRollback(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "post-rollback", "", true)
	s.ensureHookExecuted(t, "cm1") // none is executed actually
}

func TestHooksRollbackAndDeploy(t *testing.T) {
	t.Parallel()
	s := prepareHookTestProject(t, "post-rollback,post-install", "", true)
	s.ensureHookExecuted(t, "cm1", "hook1")
}

func TestHooksWait(t *testing.T) {
	t.Parallel()

	s := prepareHookTestProjectBase(t)

	s.p.AddKustomizeDeployment("hook", nil, nil)

	s.addConfigMap("hook", resourceOpts{name: "cm1", namespace: s.p.TestSlug()})
	s.addHookConfigMap("hook", resourceOpts{name: "hook1", namespace: s.p.TestSlug()}, false, "post-deploy", "")
	s.addHookConfigMap("hook", resourceOpts{name: "hook2", namespace: s.p.TestSlug(), annotations: map[string]string{
		"kluctl.io/is-ready": "false",
	}}, false, "post-deploy", "")
	s.addHookConfigMap("hook", resourceOpts{name: "hook3", namespace: s.p.TestSlug()}, false, "post-deploy", "")

	stderr, err := s.ensureHookExecuted2(t, 3*time.Second, "cm1", "hook1", "hook2")
	if err == nil {
		t.Fatal("err == nil, but it should have timed out")
	}
	assert.Contains(t, stderr, "context deadline")

	// we run a goroutine in the background that will wait for a few seconds and then annotate kluctl.io/is-ready=true,
	// which will then cause the hook to get ready
	go func() {
		time.Sleep(10 * time.Second)
		patchConfigMap(t, s.k, s.p.TestSlug(), "hook2", func(o *uo.UnstructuredObject) {
			o.SetK8sAnnotation("kluctl.io/is-ready", "true")
		})
	}()

	// hook2 appears twice: deploy writes it, then the readiness patch modifies it.
	stderr, err = s.ensureHookExecuted2(t, 20*time.Second, "cm1", "hook1", "hook2", "hook2", "hook3")
	assert.NoError(t, err)
	assert.Contains(t, stderr, "Still waiting")

	patchConfigMap(t, s.k, s.p.TestSlug(), "hook2", func(o *uo.UnstructuredObject) {
		o.SetK8sAnnotation("kluctl.io/is-ready", "false")
	})
	s.p.UpdateYaml("hook/hook2.yml", func(o *uo.UnstructuredObject) error {
		o.SetK8sAnnotation("kluctl.io/hook-wait", "false")
		return nil
	}, "")

	_, err = s.ensureHookExecuted2(t, 5*time.Second, "cm1", "hook1", "hook2", "hook3")
	assert.NoError(t, err)
}
