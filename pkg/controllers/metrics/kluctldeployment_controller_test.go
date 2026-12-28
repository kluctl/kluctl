package metrics

import (
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

func TestKluctlDeploymentConfigurationMetrics(t *testing.T) {
	const namespace = "metrics-test"
	const name = "deployment"

	NewKluctlDryRunEnabled(namespace, name).Set(0)
	NewKluctlDeploymentInterval(namespace, name).Set(300)
	NewKluctlGitSourceSpec(namespace, name, "https://example.com/repo.git", "deploy", "main").Set(1)
	NewKluctlOciSourceSpec(namespace, name, "oci://example.com/repo", "deploy", "v1").Set(1)
	t.Cleanup(func() {
		labels := map[string]string{"namespace": namespace, "name": name}
		dryRunEnabled.DeletePartialMatch(labels)
		deploymentInterval.DeletePartialMatch(labels)
		gitSourceSpec.DeletePartialMatch(labels)
		ociSourceSpec.DeletePartialMatch(labels)
	})

	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	urls := map[string]string{}
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			if labels["namespace"] == namespace && labels["name"] == name {
				got[family.GetName()] = metric.GetGauge().GetValue()
				urls[family.GetName()] = labels["url"]
			}
		}
	}

	want := map[string]float64{
		"kluctldeployments_dry_run_enabled":             0,
		"kluctldeployments_deployment_interval_seconds": 300,
		"kluctldeployments_git_source_spec":             1,
		"kluctldeployments_oci_source_spec":             1,
	}
	for metric, value := range want {
		actual, ok := got[metric]
		if !ok {
			t.Errorf("metric %s was not exported", metric)
		} else if actual != value {
			t.Errorf("metric %s = %v, want %v", metric, actual, value)
		}
	}
	if len(got) != len(want) {
		t.Errorf("exported metrics = %v, want %v", got, want)
	}
	wantURLs := map[string]string{
		"kluctldeployments_git_source_spec": "https://example.com/repo.git",
		"kluctldeployments_oci_source_spec": "oci://example.com/repo",
	}
	for metric, url := range wantURLs {
		if _, ok := got[metric]; ok && urls[metric] != url {
			t.Errorf("metric %s has URL %q, want %q", metric, urls[metric], url)
		}
	}
}
