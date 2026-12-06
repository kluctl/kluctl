package k8s

import (
	"fmt"
	"net/http"
	"strings"

	"k8s.io/client-go/rest"
)

// Helm creates its own clients for template lookups. Keep those requests in the
// same namespace as requests made through K8sCluster, while allowing API discovery.
func restrictRESTConfig(config *rest.Config, namespace string) (*rest.Config, error) {
	server, _, err := rest.DefaultServerUrlFor(config)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(server.Path, "/")
	config.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return namespaceTransport{next: next, base: base, namespace: namespace}
	})
	return config, nil
}

type namespaceTransport struct {
	next      http.RoundTripper
	base      string
	namespace string
}

func (t namespaceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p := strings.TrimPrefix(req.URL.Path, t.base)
	if !strings.HasPrefix(p, "/") || !inNamespaceOrDiscovery(p, t.namespace, req.Method) {
		return nil, fmt.Errorf("Kubernetes request %s %s is outside namespace %q", req.Method, req.URL.Path, t.namespace)
	}
	return t.next.RoundTrip(req)
}

func inNamespaceOrDiscovery(path, namespace, method string) bool {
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
	if len(parts) < resourceOffset+3 || parts[resourceOffset] != "namespaces" || parts[resourceOffset+1] != namespace {
		return false
	}
	// These are subresources of the Namespace object, not resources in the namespace.
	return parts[0] != "api" || (parts[4] != "status" && parts[4] != "finalize")
}
