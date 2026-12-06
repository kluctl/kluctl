package k8s

import (
	"net/http"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestNamespaceTransportPaths(t *testing.T) {
	core := schema.GroupVersion{Version: "v1"}
	apps := schema.GroupVersion{Group: "apps", Version: "v1"}
	rbac := schema.GroupVersion{Group: "rbac.authorization.k8s.io", Version: "v1"}
	mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{core, apps, rbac})
	mapper.Add(core.WithKind("Namespace"), meta.RESTScopeRoot)
	mapper.Add(core.WithKind("Secret"), meta.RESTScopeNamespace)
	mapper.Add(apps.WithKind("Deployment"), meta.RESTScopeNamespace)
	mapper.Add(rbac.WithKind("ClusterRole"), meta.RESTScopeRoot)
	tests := []struct {
		method string
		path   string
		allow  bool
	}{
		{http.MethodGet, "/api", true},
		{http.MethodGet, "/apis/apps/v1", true},
		{http.MethodGet, "/openapi/v3/apis/apps/v1", true},
		{http.MethodGet, "/api/v1/namespaces/team-a/secrets", true},
		{http.MethodPatch, "/apis/apps/v1/namespaces/team-a/deployments/test", true},
		{http.MethodGet, "/api/v1/namespaces", true},
		{http.MethodGet, "/api/v1/namespaces/team-a", true},
		{http.MethodGet, "/api/v1/namespaces/team-a/status", true},
		{http.MethodPatch, "/apis/rbac.authorization.k8s.io/v1/clusterroles/smoke-test", true},
		{http.MethodGet, "/api/v1/namespaces/team-b/secrets", false},
		{http.MethodGet, "/api/v1/secrets", false},
		{http.MethodGet, "/apis/apps/v1/deployments", false},
		{http.MethodGet, "/api/v1/namespaces/team-a/secrets/../../team-b/secrets", false},
	}
	for _, tc := range tests {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			if got := requestInScope(tc.path, "team-a", tc.method, mapper); got != tc.allow {
				t.Fatalf("allowed = %t, want %t", got, tc.allow)
			}
		})
	}
}
