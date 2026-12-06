package k8s

import (
	"net/http"
	"testing"
)

func TestNamespaceTransportPaths(t *testing.T) {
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
		{http.MethodGet, "/api/v1/namespaces/team-a", false},
		{http.MethodGet, "/api/v1/namespaces/team-a/status", false},
		{http.MethodGet, "/api/v1/namespaces/team-b/secrets", false},
		{http.MethodGet, "/api/v1/secrets", false},
		{http.MethodGet, "/apis/apps/v1/deployments", false},
		{http.MethodGet, "/api/v1/namespaces/team-a/secrets/../../team-b/secrets", false},
	}
	for _, tc := range tests {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			if got := inNamespaceOrDiscovery(tc.path, "team-a", tc.method); got != tc.allow {
				t.Fatalf("allowed = %t, want %t", got, tc.allow)
			}
		})
	}
}
