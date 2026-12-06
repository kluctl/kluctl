package webui

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"
)

func TestClusterConnectionRoutingWithoutClusterID(t *testing.T) {
	first := &rest.Config{Host: "https://first.example"}
	second := &rest.Config{Host: "https://second.example"}
	cam, err := newClusterAccessorManager([]ClusterConnection{
		{Key: "context:first", Config: first, Namespace: "team"},
		{Key: "context:second", Config: second, Namespace: "team"},
	})
	require.NoError(t, err)
	require.Same(t, first, cam.getForCluster("context:first", "team").Config)
	require.Same(t, second, cam.getForCluster("context:second", "team").Config)
	require.Nil(t, cam.getForCluster("context:first", "other"))
	require.Nil(t, cam.getForCluster("", "team"))
}
