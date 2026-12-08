package e2e

import (
	"context"
	kluctlv1 "github.com/kluctl/kluctl/v2/api/v1beta1"
	"github.com/kluctl/kluctl/v2/e2e/test_project"
	"github.com/kluctl/kluctl/v2/pkg/utils/uo"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"testing"
	"time"

	. "github.com/onsi/gomega"
)

type GitOpsPruneDeleteSuite struct {
	GitopsTestSuite
}

func TestGitOpsPruneDelete(t *testing.T) {
	t.Parallel()
	suite.Run(t, new(GitOpsPruneDeleteSuite))
}

func (suite *GitOpsPruneDeleteSuite) TestKluctlDeploymentReconciler_Prune() {
	g := NewWithT(suite.T())

	p := test_project.NewTestProject(suite.T())
	createNamespace(suite.T(), suite.k, p.TestSlug())

	p.UpdateTarget("target1", nil)

	p.AddKustomizeDeployment("d1", []test_project.KustomizeResource{
		{Name: "cm1.yaml", Content: uo.FromStringMust(`apiVersion: v1
kind: ConfigMap
metadata:
  name: cm1
  namespace: "{{ args.namespace }}"
data:
  k1: v1
`)},
	}, nil)
	p.AddKustomizeDeployment("d2", []test_project.KustomizeResource{
		{Name: "cm2.yaml", Content: uo.FromStringMust(`apiVersion: v1
kind: ConfigMap
metadata:
  name: cm2
  namespace: "{{ args.namespace }}"
data:
  k1: v1
`)},
	}, nil)

	key := suite.createKluctlDeployment(p, "target1", map[string]any{
		"namespace": p.TestSlug(),
	})

	suite.waitForCommit(key, getHeadRevision(suite.T(), p))

	cm := &corev1.ConfigMap{}

	suite.Run("cm1 and cm2 got deployed", func() {
		err := suite.k.Client.Get(context.TODO(), client.ObjectKey{
			Name:      "cm1",
			Namespace: p.TestSlug(),
		}, cm)
		g.Expect(err).To(Succeed())
		err = suite.k.Client.Get(context.TODO(), client.ObjectKey{
			Name:      "cm2",
			Namespace: p.TestSlug(),
		}, cm)
		g.Expect(err).To(Succeed())
	})

	p.UpdateDeploymentYaml("", func(o *uo.UnstructuredObject) error {
		_ = o.RemoveNestedField("deployments", 1)
		return nil
	})

	g.Eventually(func() bool {
		kd := suite.getKluctlDeploymentAllowNil(key)
		if kd.Status.LastDeployResult == nil {
			return false
		}
		ldr, err := kd.Status.GetLastDeployResult()
		g.Expect(err).To(Succeed())
		return ldr.GitInfo.Commit == getHeadRevision(suite.T(), p)
	}, timeout, time.Second).Should(BeTrue())

	suite.Run("cm1 and cm2 were not deleted", func() {
		err := suite.k.Client.Get(context.TODO(), client.ObjectKey{
			Name:      "cm1",
			Namespace: p.TestSlug(),
		}, cm)
		g.Expect(err).To(Succeed())
		err = suite.k.Client.Get(context.TODO(), client.ObjectKey{
			Name:      "cm2",
			Namespace: p.TestSlug(),
		}, cm)
		g.Expect(err).To(Succeed())
	})

	suite.updateKluctlDeployment(key, func(kd *kluctlv1.KluctlDeployment) {
		kd.Spec.Prune = true
	})

	suite.waitForReconcile(key)

	suite.Run("cm1 did not get deleted and cm2 got deleted", func() {
		err := suite.k.Client.Get(context.TODO(), client.ObjectKey{
			Name:      "cm1",
			Namespace: p.TestSlug(),
		}, cm)
		g.Expect(err).To(Succeed())
		err = suite.k.Client.Get(context.TODO(), client.ObjectKey{
			Name:      "cm2",
			Namespace: p.TestSlug(),
		}, cm)
		g.Expect(err).To(MatchError("configmaps \"cm2\" not found"))
	})
}

func (suite *GitOpsPruneDeleteSuite) TestNamespaceMode() {
	for _, override := range []bool{false, true} {
		name := "target"
		if override {
			name = "spec-override"
		}
		suite.Run(name, func() {
			t := suite.T()
			p := test_project.NewTestProject(t)
			ns := p.TestSlug()
			otherNS := ns + "-other"
			createNamespace(t, suite.k, ns)
			createNamespace(t, suite.k, otherNS)

			targetNS := ns
			if override {
				targetNS = otherNS
			}
			p.UpdateTarget("test", func(target *uo.UnstructuredObject) {
				require.NoError(t, target.SetNestedField(targetNS, "namespace"))
				require.NoError(t, target.SetNestedField(ns, "discriminator"))
			})
			addConfigMapDeployment(p, "cm", nil, resourceOpts{name: "workload"})
			addConfigMapDeployment(p, "orphan", nil, resourceOpts{name: "orphan"})

			// These objects share the same discriminator and field manager. Only
			// the namespace prevents prune and finalization from deleting them.
			for _, name := range []string{"workload", "orphan"} {
				o := createConfigMapObject(nil, resourceOpts{
					name: name, namespace: otherNS, labels: map[string]string{"kluctl.io/discriminator": ns},
				})
				require.NoError(t, suite.k.Client.Patch(t.Context(), o.ToUnstructured(), client.Apply, client.FieldOwner("kluctl")))
			}

			key := suite.createKluctlDeployment2(p, "test", nil, func(kd *kluctlv1.KluctlDeployment) {
				kd.Spec.Source.Git = &kluctlv1.ProjectSourceGit{URL: p.GitUrl()}
				kd.Spec.Prune = true
				kd.Spec.Delete = true
				if override {
					kd.Spec.Namespace = ns
				}
			})
			kd := suite.waitForCommit(key, getHeadRevision(t, p))
			require.Equal(t, ns, kd.Status.TargetNamespace)
			var kubeSystem corev1.Namespace
			require.NoError(t, suite.k.Client.Get(t.Context(), client.ObjectKey{Name: "kube-system"}, &kubeSystem))
			require.NotEmpty(t, kubeSystem.UID)
			require.Equal(t, string(kubeSystem.UID), kd.Status.TargetKey.ClusterId)
			deployResult, err := kd.Status.GetLastDeployResult()
			require.NoError(t, err)
			require.Equal(t, string(kubeSystem.UID), deployResult.ClusterInfo.ClusterId)
			require.Equal(t, string(kubeSystem.UID), deployResult.TargetKey.ClusterId)
			assertConfigMapExists(t, suite.k, ns, "workload")
			assertConfigMapExists(t, suite.k, ns, "orphan")

			p.DeleteKustomizeDeployment("orphan")
			suite.waitForCommit(key, getHeadRevision(t, p))
			assertConfigMapNotExists(t, suite.k, ns, "orphan")
			assertConfigMapExists(t, suite.k, otherNS, "orphan")

			suite.deleteKluctlDeployment(key)
			require.Eventually(t, func() bool {
				return suite.getKluctlDeploymentAllowNil(key) == nil
			}, timeout, time.Second)
			assertConfigMapNotExists(t, suite.k, ns, "workload")
			assertConfigMapExists(t, suite.k, otherNS, "workload")
		})
	}
}

func (suite *GitOpsPruneDeleteSuite) doTestDelete(delete bool) {
	g := NewWithT(suite.T())

	p := test_project.NewTestProject(suite.T())
	createNamespace(suite.T(), suite.k, p.TestSlug())

	p.UpdateTarget("target1", nil)

	p.AddKustomizeDeployment("d1", []test_project.KustomizeResource{
		{Name: "cm1.yaml", Content: uo.FromStringMust(`apiVersion: v1
kind: ConfigMap
metadata:
  name: cm1
  namespace: "{{ args.namespace }}"
data:
  k1: v1
`)},
	}, nil)

	key := suite.createKluctlDeployment(p, "target1", map[string]any{
		"namespace": p.TestSlug(),
	})

	suite.updateKluctlDeployment(key, func(kd *kluctlv1.KluctlDeployment) {
		kd.Spec.Delete = delete
	})

	suite.waitForCommit(key, getHeadRevision(suite.T(), p))

	cm := &corev1.ConfigMap{}

	suite.Run("cm1 got deployed", func() {
		err := suite.k.Client.Get(context.TODO(), client.ObjectKey{
			Name:      "cm1",
			Namespace: p.TestSlug(),
		}, cm)
		g.Expect(err).To(Succeed())
	})

	suite.deleteKluctlDeployment(key)

	g.Eventually(func() bool {
		return suite.getKluctlDeploymentAllowNil(key) == nil
	}, timeout, time.Second).Should(BeTrue())

	if delete {
		suite.Run("cm1 was deleted", func() {
			err := suite.k.Client.Get(context.TODO(), client.ObjectKey{
				Name:      "cm1",
				Namespace: p.TestSlug(),
			}, cm)
			g.Expect(err).To(MatchError("configmaps \"cm1\" not found"))
		})
	} else {
		suite.Run("cm1 was not deleted", func() {
			err := suite.k.Client.Get(context.TODO(), client.ObjectKey{
				Name:      "cm1",
				Namespace: p.TestSlug(),
			}, cm)
			g.Expect(err).To(Succeed())
		})
	}
}

func (suite *GitOpsPruneDeleteSuite) Test_Delete_True() {
	suite.doTestDelete(true)
}

func (suite *GitOpsPruneDeleteSuite) Test_Delete_False() {
	suite.doTestDelete(false)
}
