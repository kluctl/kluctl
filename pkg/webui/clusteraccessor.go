package webui

import (
	kluctlv1 "github.com/kluctl/kluctl/v2/api/v1beta1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ClusterConnection describes a result store's source. Key can identify a local
// kubeconfig context when the Kubernetes cluster ID could not be determined.
type ClusterConnection struct {
	Config    *rest.Config
	Mapper    meta.RESTMapper
	Key       string
	Namespace string
}

type clusterAccessorManager struct {
	connections []ClusterConnection
	scheme      *runtime.Scheme
}

func newClusterAccessorManager(connections []ClusterConnection) (*clusterAccessorManager, error) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := kluctlv1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	return &clusterAccessorManager{connections: connections, scheme: scheme}, nil
}

func (cam *clusterAccessorManager) watchesNamespace(namespace string) bool {
	for _, c := range cam.connections {
		if c.Namespace == "" || c.Namespace == namespace {
			return true
		}
	}
	return false
}

func (cam *clusterAccessorManager) getForCluster(key, namespace string) *ClusterConnection {
	for i := range cam.connections {
		c := &cam.connections[i]
		if key != "" && c.Key == key && (c.Namespace == "" || c.Namespace == namespace) {
			return c
		}
	}
	return nil
}

func (cam *clusterAccessorManager) getClient(connection *ClusterConnection, asUser string) (client.Client, error) {
	config := rest.CopyConfig(connection.Config)
	if asUser != "" {
		config.Impersonate = rest.ImpersonationConfig{UserName: asUser}
	}
	return client.New(config, client.Options{Scheme: cam.scheme, Mapper: connection.Mapper})
}
