package e2e

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/kluctl/kluctl/v2/pkg/utils/uo"
	"github.com/stretchr/testify/assert"
)

func testWaitReadiness(t *testing.T, fn func(p *test_project.TestProject)) {
	// don't run this in parallel to other tests as timing can easily go bad

	k := defaultCluster1

	p := test_project.NewTestProject(t)
	createNamespace(t, k, p.TestSlug())

	p.UpdateTarget("test", func(target *uo.UnstructuredObject) {
	})

	addConfigMapDeployment(p, "cm1", nil, resourceOpts{
		name:      "cm1",
		namespace: p.TestSlug(),
	})
	addConfigMapDeployment(p, "cm2", nil, resourceOpts{
		name:      "cm2",
		namespace: p.TestSlug(),
		annotations: map[string]string{
			"kluctl.io/is-ready": "false",
		},
	})
	p.AddDeploymentItem(".", uo.FromMap(map[string]interface{}{
		"barrier": true,
	}))
	addConfigMapDeployment(p, "cm3", nil, resourceOpts{
		name:      "cm3",
		namespace: p.TestSlug(),
	})

	fn(p)

	stdout, stderr, err := p.Kluctl(t, "deploy", "--yes", "-t", "test", "--timeout", (3 * time.Second).String())
	assert.Error(t, err)
	cm2 := p.TestSlug() + "/ConfigMap/cm2"
	// The deadline can expire between readiness polls or during the GET itself.
	if !strings.Contains(stderr, "context cancelled while waiting for readiness of "+cm2) {
		assert.Regexp(t, regexp.QuoteMeta(cm2+`: Get "`)+`[^\r\n]+": context deadline exceeded`, stdout,
			"expected the deployment deadline to interrupt the readiness wait for %s", cm2)
	}

	assertConfigMapExists(t, k, p.TestSlug(), "cm1")
	assertConfigMapExists(t, k, p.TestSlug(), "cm2")
	assertConfigMapNotExists(t, k, p.TestSlug(), "cm3")

	tt := time.Now()
	t.Logf("testReadiness: starting background goroutine startTime=%s", tt.String())

	// we run a goroutine in the background that will wait for a few seconds and then annotate kluctl.io/is-ready=true,
	// which will then cause the hook to get ready
	go func() {
		t.Logf("testReadiness (goroutine): begin elapsed=%s", time.Now().Sub(tt).String())
		time.Sleep(3 * time.Second)
		t.Logf("testReadiness (goroutine): patching elapsed=%s", time.Now().Sub(tt).String())
		patchConfigMap(t, k, p.TestSlug(), "cm2", func(o *uo.UnstructuredObject) {
			o.SetK8sAnnotation("kluctl.io/is-ready", "true")
		})
		t.Logf("testReadiness (goroutine): done elapsed=%s", time.Now().Sub(tt).String())
	}()

	p.KluctlMust(t, "deploy", "--yes", "-t", "test")
	assertConfigMapExists(t, k, p.TestSlug(), "cm3")
}

func TestWaitReadinessViaDeployment(t *testing.T) {
	testWaitReadiness(t, func(p *test_project.TestProject) {
		p.UpdateDeploymentItems(".", func(items []*uo.UnstructuredObject) []*uo.UnstructuredObject {
			items[1].SetNestedField(true, "waitReadiness")
			return items
		})
	})
}

func TestWaitReadinessViaDeployment2(t *testing.T) {
	testWaitReadiness(t, func(p *test_project.TestProject) {
		p.UpdateDeploymentItems(".", func(items []*uo.UnstructuredObject) []*uo.UnstructuredObject {
			items[2].SetNestedField([]map[string]any{
				{
					"kind":      "ConfigMap",
					"namespace": p.TestSlug(),
					"name":      "cm2",
				},
			}, "waitReadinessObjects")
			return items
		})
	})
}

func TestWaitReadinessViaAnnotation(t *testing.T) {
	testWaitReadiness(t, func(p *test_project.TestProject) {
		p.UpdateYaml("cm2/configmap-cm2.yml", func(o *uo.UnstructuredObject) error {
			o.SetK8sAnnotation("kluctl.io/wait-readiness", "true")
			return nil
		}, "")
	})
}

func TestWaitReadinessViaKustomization(t *testing.T) {
	testWaitReadiness(t, func(p *test_project.TestProject) {
		p.UpdateYaml("cm2/kustomization.yml", func(o *uo.UnstructuredObject) error {
			o.SetK8sAnnotation("kluctl.io/wait-readiness", "true")
			return nil
		}, "")
	})
}

func TestWaitReadinessViaKustomizationWithHook(t *testing.T) {
	testWaitReadiness(t, func(p *test_project.TestProject) {
		// the kustomization.yaml wait-readiness should actually be ignored in this case...
		p.UpdateYaml("cm2/kustomization.yml", func(o *uo.UnstructuredObject) error {
			o.SetK8sAnnotation("kluctl.io/wait-readiness", "true")
			return nil
		}, "")
		// because the hook object is what is waited for instead
		p.UpdateYaml("cm2/configmap-cm2.yml", func(o *uo.UnstructuredObject) error {
			o.SetK8sAnnotation("kluctl.io/hook", "post-deploy")
			return nil
		}, "")
	})
}

func newReadinessTimeoutProject(t *testing.T, dir string) *test_project.TestProject {
	t.Helper()
	p := test_project.NewTestProject(t)
	createNamespace(t, defaultCluster1, p.TestSlug())
	p.UpdateTarget("test", func(target *uo.UnstructuredObject) {})
	addConfigMapDeployment(p, dir, nil, resourceOpts{
		name:        "unready",
		namespace:   p.TestSlug(),
		annotations: map[string]string{"kluctl.io/is-ready": "false"},
	})
	return p
}

func TestReadinessTimeoutAtBarrier(t *testing.T) {
	p := newReadinessTimeoutProject(t, "cm")
	p.AddDeploymentItem(".", uo.FromMap(map[string]any{
		"barrier": true,
		"waitReadinessObjects": []any{map[string]any{
			"kind":      "ConfigMap",
			"namespace": p.TestSlug(),
			"name":      "unready",
		}},
	}))

	stdout, stderr, err := p.Kluctl(t, "deploy", "--yes", "-t", "test", "--readiness-timeout", "3s")
	assert.Error(t, err)
	want := "timed out while waiting for readiness of " + p.TestSlug() + "/ConfigMap/unready " +
		"(deployment.yml:deployments[1].waitReadinessObjects[0], barrier at deployment.yml:deployments[1])"
	assert.Regexp(t, regexp.QuoteMeta(want)+` \(\d+s elapsed\)`, stderr)
	assert.Contains(t, stdout, want)
}

func TestReadinessTimeoutAtParentBarrier(t *testing.T) {
	p := newReadinessTimeoutProject(t, "infrastructure/cm")
	p.UpdateDeploymentItems("infrastructure", func(items []*uo.UnstructuredObject) []*uo.UnstructuredObject {
		_ = items[0].SetNestedField(true, "waitReadiness")
		return items
	})
	p.UpdateDeploymentItems(".", func(items []*uo.UnstructuredObject) []*uo.UnstructuredObject {
		barrier := uo.FromMap(map[string]any{"barrier": true})
		return []*uo.UnstructuredObject{barrier, items[0], barrier, barrier}
	})

	_, stderr, err := p.Kluctl(t, "deploy", "--yes", "-t", "test", "--readiness-timeout", "3s")
	assert.Error(t, err)
	assert.Contains(t, stderr, "timed out while waiting for readiness of "+p.TestSlug()+"/ConfigMap/unready "+
		"(infrastructure/deployment.yml:deployments[0].waitReadiness, barrier at deployment.yml:deployments[2])")
	assert.NotContains(t, stderr, "barrier at deployment.yml:deployments[0]")
	assert.NotContains(t, stderr, "barrier at deployment.yml:deployments[3]")
}
