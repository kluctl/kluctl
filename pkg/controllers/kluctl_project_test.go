package controllers

import (
	"testing"

	kluctlv1 "github.com/kluctl/kluctl/v2/api/v1beta1"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestKubeconfigSecretUsesSharedValidation(t *testing.T) {
	const config = `apiVersion: v1
kind: Config
current-context: remote
contexts:
- name: remote
  context: {cluster: remote, user: remote}
clusters:
- name: remote
  cluster: {server: https://example.invalid}
users:
- name: remote
  user: `

	for _, tc := range []struct {
		name     string
		user     string
		rejected bool
	}{
		{name: "embedded token", user: `{token: test-token}`},
		{name: "token file", user: `{tokenFile: /local/token}`, rejected: true},
		{name: "exec", user: `{exec: {command: example}}`, rejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "remote", Namespace: "test"},
				Data:       map[string][]byte{"value": []byte(config + tc.user)},
			}
			pt := &preparedTarget{pp: &preparedProject{
				r: &KluctlDeploymentReconciler{Client: fake.NewClientBuilder().WithObjects(secret).Build()},
				obj: &kluctlv1.KluctlDeployment{
					ObjectMeta: metav1.ObjectMeta{Namespace: secret.Namespace},
					Spec: kluctlv1.KluctlDeploymentSpec{
						KubeConfig: &kluctlv1.KubeConfig{SecretRef: kluctlv1.SecretKeyReference{Name: secret.Name}},
					},
				},
			}}
			cfg, raw, err := pt.clientConfigGetter(t.Context())(nil)
			if tc.rejected {
				require.EqualError(t, err, `loading spec.kubeConfig from secret "remote": unsupported kubeconfig configuration`)
				require.Nil(t, cfg)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "https://example.invalid", cfg.Host)
			require.Equal(t, "test-token", cfg.BearerToken)
			require.Equal(t, "default", raw.CurrentContext)
		})
	}
}
