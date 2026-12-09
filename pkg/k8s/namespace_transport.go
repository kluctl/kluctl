package k8s

import (
	"fmt"
	"net/http"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
)

// Helm creates its own clients for template lookups. Keep those requests in the
// same namespace as requests made through K8sCluster. API discovery and
// requests for cluster-scoped resources retain their normal access.
func restrictRESTConfig(config *rest.Config, namespace string, mapper meta.RESTMapper) (*rest.Config, error) {
	server, _, err := rest.DefaultServerUrlFor(config)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(server.Path, "/")
	config.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return namespaceTransport{next: next, base: base, namespace: namespace, mapper: mapper}
	})
	return config, nil
}

type namespaceTransport struct {
	next      http.RoundTripper
	base      string
	namespace string
	mapper    meta.RESTMapper
}

func (t namespaceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p := strings.TrimPrefix(req.URL.Path, t.base)
	if !strings.HasPrefix(p, "/") || !requestInScope(p, t.namespace, req.Method, t.mapper) {
		return nil, fmt.Errorf("Kubernetes request %s %s is outside namespace %q", req.Method, req.URL.Path, t.namespace)
	}
	return t.next.RoundTrip(req)
}

func requestInScope(path, namespace, method string, mapper meta.RESTMapper) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for _, part := range parts {
		if part == "." || part == ".." || part == "" {
			return false
		}
	}
	var resourceOffset int
	switch parts[0] {
	case "api":
		resourceOffset = 2
	case "apis":
		resourceOffset = 3
	case "version", "openapi":
		return method == http.MethodGet
	default:
		return false
	}
	if len(parts) <= resourceOffset {
		return method == http.MethodGet // /api, /api/v1, /apis, /apis/<group>, /apis/<group>/<version>
	}
	resource := parts[resourceOffset:]
	gv := schema.GroupVersion{Version: parts[resourceOffset-1]}
	if parts[0] == "apis" {
		gv.Group = parts[1]
	}
	if len(resource) >= 3 && resource[0] == "namespaces" {
		// These subresources belong to the cluster-scoped Namespace itself.
		if gv != (schema.GroupVersion{Version: "v1"}) || (resource[2] != "status" && resource[2] != "finalize") {
			return resource[1] == namespace
		}
	}
	// A path without a namespace may refer to a cluster-scoped kind or be
	// an all-namespaces list. Only allow the former.
	kind, err := mapper.KindFor(gv.WithResource(resource[0]))
	if err != nil {
		return false
	}
	mapping, err := mapper.RESTMapping(kind.GroupKind(), kind.Version)
	return err == nil && mapping.Scope.Name() == meta.RESTScopeNameRoot
}
