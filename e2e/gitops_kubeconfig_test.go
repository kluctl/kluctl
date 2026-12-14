package e2e

import (
	"context"
	"testing"
	"time"

	kluctlv1 "github.com/kluctl/kluctl/v2/api/v1beta1"
	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type GitOpsKubeconfigSuite struct {
	GitopsTestSuite
}

func TestGitOpsKubeconfig(t *testing.T) {
	t.Parallel()
	suite.Run(t, new(GitOpsKubeconfigSuite))
}

func (s *GitOpsKubeconfigSuite) TestLocal() {
	s.testTargetKubeconfig(false, false, false)
}

func (s *GitOpsKubeconfigSuite) TestEncryptedGit() {
	s.testTargetKubeconfig(true, true, false)
}

func (s *GitOpsKubeconfigSuite) TestSecretOverride() {
	s.testTargetKubeconfig(false, true, true)
}

func (s *GitOpsKubeconfigSuite) testTargetKubeconfig(external, encrypted, secretOverride bool) {
	t := s.T()
	p := test_project.NewTestProject(t)
	ns := p.TestSlug()
	createNamespace(t, s.k, ns)
	createNamespace(t, defaultCluster2, ns)
	addConfigMapDeployment(p, "cm", nil, resourceOpts{name: "workload", namespace: ns})

	data := defaultCluster2.Kubeconfig
	var key string
	if encrypted {
		data, key = encryptTestKubeconfig(t, data)
	}
	setTestTargetKubeconfig(t, p, data, external)

	destination, other := defaultCluster2, s.k
	const ageKey = "identity.agekey"
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: p.TestSlug(), Namespace: s.gitopsNamespace}}
	if secretOverride {
		// With no decryption key, using the target config would fail.
		secret.Data = map[string][]byte{"value": s.k.Kubeconfig}
		destination, other = other, destination
	} else if encrypted {
		secret.Data = map[string][]byte{ageKey: []byte(key)}
	}
	if secret.Data != nil {
		require.NoError(t, s.k.Client.Create(t.Context(), secret))
		t.Cleanup(func() { _ = s.k.Client.Delete(context.Background(), secret) })
	}

	deployment := s.createKluctlDeployment2(p, "test", nil, func(kd *kluctlv1.KluctlDeployment) {
		kd.Spec.Source.Git = &kluctlv1.ProjectSourceGit{URL: p.GitUrl()}
		kd.Spec.Delete = true
		if secretOverride {
			kd.Spec.KubeConfig = &kluctlv1.KubeConfig{SecretRef: kluctlv1.SecretKeyReference{Name: secret.Name}}
		} else if encrypted {
			kd.Spec.Decryption = &kluctlv1.Decryption{
				Provider:  "sops",
				SecretRef: &kluctlv1.LocalObjectReference{Name: secret.Name},
			}
		}
	})
	s.waitForCommit(deployment, getHeadRevision(t, p))
	assertConfigMapExists(t, destination, ns, "workload")
	assertConfigMapNotExists(t, other, ns, "workload")

	s.deleteKluctlDeployment(deployment)
	require.Eventually(t, func() bool {
		return s.getKluctlDeploymentAllowNil(deployment) == nil
	}, timeout, time.Second)
	assertConfigMapNotExists(t, destination, ns, "workload")
}
