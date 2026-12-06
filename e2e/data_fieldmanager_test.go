package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/kluctl/kluctl/v2/pkg/types/result"
	"github.com/kluctl/kluctl/v2/pkg/utils/uo"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestRetainedDataKeys(t *testing.T) {
	t.Parallel()

	k := defaultCluster1
	p := test_project.NewTestProject(t)
	createNamespace(t, k, p.TestSlug())
	p.UpdateTarget("test", nil)

	const sameKey = "shared.key" // A literal map key, not a path.
	const changedKey = "changed"
	const externalKey = "external"
	var resources []test_project.KustomizeResource
	cases := []struct {
		kind, name, field, initial, changed string
	}{
		{"ConfigMap", "config", "data", "initial", "changed"},
		{"ConfigMap", "binary", "binaryData", "aW5pdGlhbA==", "Y2hhbmdlZA=="},
		{"Secret", "secret", "data", "aW5pdGlhbA==", "Y2hhbmdlZA=="},
	}
	for _, tc := range cases {
		o := createCoreV1Object(tc.kind, resourceOpts{name: tc.name, namespace: p.TestSlug()})
		require.NoError(t, o.SetNestedField(tc.initial, tc.field, "base"))
		resources = append(resources, test_project.KustomizeResource{Name: tc.name + ".yaml", Content: o})
	}
	p.AddKustomizeDeployment("resources", resources, nil)
	deploy := func(extra ...string) *result.CommandResult {
		r, _ := p.KluctlMustCommandResult(t, append([]string{"deploy", "--yes", "-t", "test", "-oyaml"}, extra...)...)
		return r
	}
	get := func(kind, name string) *unstructured.Unstructured {
		o := &unstructured.Unstructured{}
		o.SetAPIVersion("v1")
		o.SetKind(kind)
		require.NoError(t, k.Client.Get(context.Background(), client.ObjectKey{Namespace: p.TestSlug(), Name: name}, o))
		return o
	}
	assertData := func(kind, name, field string, want map[string]string) {
		data, _, err := unstructured.NestedStringMap(get(kind, name).Object, field)
		require.NoError(t, err)
		require.Equal(t, want, data, name)
	}

	deploy()
	for _, tc := range cases {
		live := get(tc.kind, tc.name)
		patch := client.MergeFrom(live.DeepCopy())
		for _, key := range []string{sameKey, changedKey, externalKey} {
			require.NoError(t, unstructured.SetNestedField(live.Object, tc.initial, tc.field, key))
		}
		require.NoError(t, k.Client.Patch(context.Background(), live, patch, client.FieldOwner("kubectl-edit")))

		p.UpdateYaml("resources/"+tc.name+".yaml", func(o *uo.UnstructuredObject) error {
			require.NoError(t, o.SetNestedField(tc.initial, tc.field, sameKey))
			return o.SetNestedField(tc.changed, tc.field, changedKey)
		}, "")
	}
	require.Empty(t, deploy().Warnings)

	for _, tc := range cases {
		assertData(tc.kind, tc.name, tc.field, map[string]string{
			"base": tc.initial, sameKey: tc.initial, changedKey: tc.changed, externalKey: tc.initial,
		})
		p.UpdateYaml("resources/"+tc.name+".yaml", func(o *uo.UnstructuredObject) error {
			require.NoError(t, o.RemoveNestedField(tc.field, sameKey))
			return o.RemoveNestedField(tc.field, changedKey)
		}, "")
	}
	checkWarnings := func(r *result.CommandResult) {
		warnings := map[string]string{}
		require.Len(t, r.Warnings, len(cases))
		for _, w := range r.Warnings {
			warnings[w.Ref.Name] = w.Message
		}
		for _, tc := range cases {
			require.Equal(t, fmt.Sprintf("%s[%q] was omitted from the manifest but remains managed by another field manager", tc.field, sameKey), warnings[tc.name])
		}
	}
	checkWarnings(deploy("--dry-run"))
	checkWarnings(deploy())

	for _, tc := range cases {
		assertData(tc.kind, tc.name, tc.field, map[string]string{
			"base": tc.initial, sameKey: tc.initial, externalKey: tc.initial,
		})
	}
	// The retained key is now only managed by kubectl-edit. Do not warn on every deploy.
	require.Empty(t, deploy().Warnings)
}
