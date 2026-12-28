package commands

import (
	"context"
	"path/filepath"
	stdruntime "runtime"
	"testing"
	"time"

	kluctlv1 "github.com/kluctl/kluctl/v2/api/v1beta1"
	"github.com/stretchr/testify/require"
    corev1 "k8s.io/api/core/v1"
    rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

func TestControllerCacheScopesKluctlDeploymentsToTenantNamespace(t *testing.T) {
	t.Parallel()

	_, sourceFile, _, ok := stdruntime.Caller(0)
	require.True(t, ok)
	env := &envtest.Environment{
		CRDDirectoryPaths: []string{
			filepath.Join(filepath.Dir(sourceFile), "../../../config/crd/bases"),
		},
	}
	adminConfig, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, env.Stop())
	})

	const (
		controllerNamespace = "controller"
		tenantNamespace     = "tenant"
		userName            = "tenant-controller"
	)
	admin, err := kubernetes.NewForConfig(adminConfig)
	require.NoError(t, err)
	for _, namespace := range []string{controllerNamespace, tenantNamespace} {
		_, err = admin.CoreV1().Namespaces().Create(t.Context(), &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: namespace},
		}, metav1.CreateOptions{})
		require.NoError(t, err)
	}

	// The controller identity can only list and watch KluctlDeployments in the
	// tenant namespace. A cache that also watches its controller namespace must
	// fail with a forbidden error.
	_, err = admin.RbacV1().Roles(tenantNamespace).Create(t.Context(), &rbacv1.Role{
		ObjectMeta: metav1.ObjectMeta{Name: "tenant-controller"},
		Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{kluctlv1.GroupVersion.Group},
			Resources: []string{"kluctldeployments"},
			Verbs:     []string{"get", "list", "watch"},
		}},
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	_, err = admin.RbacV1().RoleBindings(tenantNamespace).Create(t.Context(), &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "tenant-controller"},
		RoleRef: rbacv1.RoleRef{
			APIGroup: rbacv1.SchemeGroupVersion.Group,
			Kind:     "Role",
			Name:     "tenant-controller",
		},
		Subjects: []rbacv1.Subject{{Kind: "User", Name: userName}},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	user, err := env.AddUser(envtest.User{Name: userName}, &rest.Config{})
	require.NoError(t, err)
	userConfig := user.Config()

	scheme := runtimeScheme(t)
	adminClient, err := client.New(adminConfig, client.Options{Scheme: scheme})
	require.NoError(t, err)
	tenantDeployment := &kluctlv1.KluctlDeployment{
		ObjectMeta: metav1.ObjectMeta{Name: "tenant-deployment", Namespace: tenantNamespace},
	}
	require.NoError(t, adminClient.Create(t.Context(), tenantDeployment))

	mgr, err := ctrl.NewManager(userConfig, ctrl.Options{
		Scheme: scheme,
		Metrics: metricsserver.Options{BindAddress: "0"},
		Cache: buildControllerCacheOptions(
			tenantNamespace,
			map[string]cache.Config{
				controllerNamespace: {},
				tenantNamespace:     {},
			},
		),
	})
	require.NoError(t, err)
	_, err = mgr.GetCache().GetInformer(t.Context(), &kluctlv1.KluctlDeployment{})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	startErr := make(chan error, 1)
	go func() {
		startErr <- mgr.Start(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-startErr)
	})

	syncCtx, syncCancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer syncCancel()
	require.True(t, mgr.GetCache().WaitForCacheSync(syncCtx), "cache did not sync")
	var deployments kluctlv1.KluctlDeploymentList
	require.NoError(t, mgr.GetClient().List(t.Context(), &deployments, client.InNamespace(tenantNamespace)))
	require.Len(t, deployments.Items, 1)
	require.Equal(t, tenantDeployment.Name, deployments.Items[0].Name)
}

func runtimeScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, kluctlv1.AddToScheme(scheme))
	require.NoError(t, apiextensionsv1.AddToScheme(scheme))
	return scheme
}