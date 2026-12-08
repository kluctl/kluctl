package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	kluctlv1 "github.com/kluctl/kluctl/v2/api/v1beta1"
	testutils "github.com/kluctl/kluctl/v2/e2e/test-utils"
	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/kluctl/kluctl/v2/pkg/webui"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestNamespaceWebUIReconcileUsesSourceContext(t *testing.T) {
	t.Parallel()
	first := gitopsCluster
	second := testutils.CreateEnvTestCluster("webui-second")
	second.CRDDirectoryPaths = []string{"../config/crd/bases"}
	require.NoError(t, second.Start())
	t.Cleanup(func() { require.NoError(t, second.Stop()) })

	p := test_project.NewTestProject(t)
	ns := p.TestSlug()
	key := client.ObjectKey{Namespace: ns, Name: "same-deployment"}
	createDeployment := func(k *testutils.EnvTestCluster) types.UID {
		createNamespace(t, k, ns)
		deployment := &kluctlv1.KluctlDeployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
			Spec: kluctlv1.KluctlDeploymentSpec{
				Source:   kluctlv1.ProjectSource{Git: &kluctlv1.ProjectSourceGit{URL: p.GitUrl()}},
				Interval: metav1.Duration{Duration: time.Minute},
				Suspend:  true,
			},
		}
		require.NoError(t, k.Client.Create(t.Context(), deployment))
		return deployment.UID
	}
	firstUID, secondUID := createDeployment(first), createDeployment(second)
	require.NotEqual(t, firstUID, secondUID)

	kubeconfig := getKubeconfigTmpFile(t, first.Kubeconfig)
	mergeKubeconfig(kubeconfig, second.Kubeconfig)
	baseURL := startNamespaceWebUI(t, kubeconfig, ns, first.Context, second.Context)
	hc := &http.Client{Timeout: time.Second}
	require.Eventually(t, func() bool {
		resp, err := hc.Get(baseURL + "/api/getShortNames")
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 15*time.Second, 100*time.Millisecond)

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(baseURL, "http")+"/api/events", nil)
	require.NoError(t, err)
	defer conn.CloseNow()
	sources := map[types.UID]string{}
	for sources[firstUID] == "" || sources[secondUID] == "" {
		_, msg, err := conn.Read(ctx)
		require.NoError(t, err, "waiting for both deployment events")
		var events []struct {
			Type       string                    `json:"type"`
			ClusterID  string                    `json:"clusterId"`
			Deployment kluctlv1.KluctlDeployment `json:"deployment"`
		}
		require.NoError(t, json.Unmarshal(msg, &events))
		for _, event := range events {
			if event.Type == "update_kluctl_deployment" && event.Deployment.Name == key.Name && event.Deployment.Namespace == key.Namespace {
				sources[event.Deployment.UID] = event.ClusterID
			}
		}
	}
	for k, uid := range map[*testutils.EnvTestCluster]types.UID{first: firstUID, second: secondUID} {
		var kubeSystem corev1.Namespace
		require.NoError(t, k.Client.Get(t.Context(), client.ObjectKey{Name: "kube-system"}, &kubeSystem))
		require.Equal(t, string(kubeSystem.UID), sources[uid])
	}

	// Use the key from the second cluster's event rather than the first configured connection.
	body, err := json.Marshal(webui.KluctlDeploymentParam{Cluster: sources[secondUID], Name: key.Name, Namespace: key.Namespace})
	require.NoError(t, err)
	resp, err := hc.Post(baseURL+"/api/reconcileNow", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var untouched, reconciled kluctlv1.KluctlDeployment
	require.NoError(t, first.Client.Get(t.Context(), key, &untouched))
	require.NoError(t, second.Client.Get(t.Context(), key, &reconciled))
	require.NotContains(t, untouched.Annotations, kluctlv1.KluctlRequestReconcileAnnotation)
	require.NotEmpty(t, reconciled.Annotations[kluctlv1.KluctlRequestReconcileAnnotation])
}
