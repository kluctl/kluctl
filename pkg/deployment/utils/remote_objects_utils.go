package utils

import (
	"context"
	"fmt"
	"github.com/kluctl/kluctl/lib/status"
	"github.com/kluctl/kluctl/v2/pkg/k8s"
	k8s2 "github.com/kluctl/kluctl/v2/pkg/types/k8s"
	"github.com/kluctl/kluctl/v2/pkg/utils"
	"github.com/kluctl/kluctl/v2/pkg/utils/uo"
	errors2 "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sync"
)

type RemoteObjectUtils struct {
	ctx           context.Context
	dew           *DeploymentErrorsAndWarnings
	remoteObjects map[k8s2.ObjectRef]*uo.UnstructuredObject

	remoteNamespacesOk bool
	remoteNamespaces   map[string]*uo.UnstructuredObject
}

func NewRemoteObjectsUtil(ctx context.Context, dew *DeploymentErrorsAndWarnings) *RemoteObjectUtils {
	return &RemoteObjectUtils{
		ctx:              ctx,
		dew:              dew,
		remoteObjects:    map[k8s2.ObjectRef]*uo.UnstructuredObject{},
		remoteNamespaces: map[string]*uo.UnstructuredObject{},
	}
}

func (u *RemoteObjectUtils) getAllByDiscriminator(k *k8s.K8sCluster, discriminator *string, usedNamespaces map[string]bool, usedGKs map[schema.GroupKind]bool, onlyUsedGKs bool) error {
	var mutex sync.Mutex
	if discriminator == nil {
		return nil
	}
	if *discriminator == "" {
		status.Warning(u.ctx, "No discriminator configured for target, retrieval of remote objects will be slow.")
		return nil
	}

	labels := map[string]string{
		"kluctl.io/discriminator": *discriminator,
	}

	baseStatus := "Getting remote objects by discriminator"
	s := status.Start(u.ctx, baseStatus)
	defer s.Failed()

	errCount := 0
	permissionErrCount := 0

	ars, err := k.GetFilteredPreferredAPIResources(func(ar *v1.APIResource) bool {
		if onlyUsedGKs {
			gk := schema.GroupKind{
				Group: ar.Group,
				Kind:  ar.Kind,
			}
			if !usedGKs[gk] {
				return false
			}
		}
		return utils.FindStrInSlice(ar.Verbs, "list") != -1
	})
	if err != nil {
		return err
	}

	g := utils.NewGoHelper(u.ctx, 0)
	for _, ar := range ars {
		ar := ar
		gvk := schema.GroupVersionKind{
			Group:   ar.Group,
			Version: ar.Version,
			Kind:    ar.Kind,
		}
		g.Run(func() {
			namespace := ""
			if ar.Namespaced {
				namespace = k.Namespace
			}
			l, apiWarnings, err := k.ListObjects(gvk, namespace, labels)
			for _, w := range apiWarnings {
				status.Tracef(u.ctx, "API warning while getting %s by discriminator: code=%d, agent=%s, text=%s", gvk.String(), w.Code, w.Agent, w.Text)
			}
			mutex.Lock()
			defer mutex.Unlock()
			if errors2.IsNotFound(err) {
				// ignore this error
				return
			} else if errors2.IsForbidden(err) || errors2.IsUnauthorized(err) {
				if k.Namespace != "" {
					if usedGKs[gvk.GroupKind()] || errors2.IsUnauthorized(err) {
						errCount++
						u.dew.AddWarning(k8s2.ObjectRef{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind, Namespace: namespace}, err)
					} else {
						// Discovery includes resources unrelated to the project. A namespaced Role need not allow listing those.
						status.Tracef(u.ctx, "Skipping %s during discriminator search: %v", gvk, err)
					}
					return
				}
				errCount += 1
				permissionErrCount += 1

				// fall back to ListObjects per namespace
				for ns, _ := range usedNamespaces {
					l2, _, err2 := k.ListObjects(gvk, ns, labels)
					if err2 == nil && len(l2) != 0 {
						u.dew.AddWarning(k8s2.ObjectRef{}, fmt.Errorf("listing objects by discriminator on global level failed due to permission errors, so Kluctl reverted to listing on namespace level. "+
							"This is not realiable and might end up missing detection for some orphan object"))
						for _, o := range l2 {
							u.remoteObjects[o.GetK8sRef()] = o
						}
					}
				}
			} else if err != nil {
				errCount += 1
				u.dew.AddWarning(k8s2.ObjectRef{
					Group:   gvk.Group,
					Version: gvk.Version,
					Kind:    gvk.Kind,
				}, err)
			} else {
				// no error
				for _, o := range l {
					u.remoteObjects[o.GetK8sRef()] = o
				}
			}
		})
	}
	g.Wait()
	if g.ErrorOrNil() == nil {
		if errCount != 0 {
			s.UpdateAndInfoFallbackf("%s: Failed with %d errors", baseStatus, errCount)
			s.Warning()
			if permissionErrCount != 0 {
				u.dew.AddWarning(k8s2.ObjectRef{}, fmt.Errorf("at least one permission error was encountered while gathering objects by discriminator labels. This might result in orphan object detection to not work properly (run kluctl with \"--debug\" to see which resources were inaccessible)"))
			}
		} else {
			s.Success()
		}
	}
	return g.ErrorOrNil()
}

func (u *RemoteObjectUtils) getMissingObjects(k *k8s.K8sCluster, refs []k8s2.ObjectRef) error {
	notFoundRefsMap := make(map[k8s2.ObjectRef]bool)
	for _, ref := range refs {
		if _, ok := u.remoteObjects[ref]; !ok {
			if _, ok = notFoundRefsMap[ref]; !ok {
				notFoundRefsMap[ref] = true
			}
		}
	}

	var mutex sync.Mutex
	if len(notFoundRefsMap) == 0 {
		return nil
	}

	errCount := 0
	permissionErrCount := 0

	baseStatus := fmt.Sprintf("Getting %d additional remote objects", len(notFoundRefsMap))
	s := status.Start(u.ctx, baseStatus)
	defer s.Failed()

	g := utils.NewGoHelper(u.ctx, 0)
	for ref, _ := range notFoundRefsMap {
		ref := ref
		g.Run(func() {
			r, apiWarnings, err := k.GetSingleObject(ref)
			u.dew.AddApiWarnings(ref, apiWarnings)
			if err != nil {
				if errors2.IsNotFound(err) || meta.IsNoMatchError(err) {
					return
				}
				mutex.Lock()
				defer mutex.Unlock()
				if errors2.IsForbidden(err) || errors2.IsUnauthorized(err) {
					permissionErrCount++
					if k.Namespace != "" {
						u.dew.AddWarning(ref, err)
						errCount++
					}
					return
				}
				u.dew.AddError(ref, err)
				errCount++
				return
			}
			mutex.Lock()
			defer mutex.Unlock()
			u.remoteObjects[r.GetK8sRef()] = r
			return
		})
	}
	g.Wait()
	if g.ErrorOrNil() == nil {
		if errCount != 0 {
			s.UpdateAndInfoFallbackf("%s: Failed with %d errors", baseStatus, errCount)
			s.Warning()
			if permissionErrCount != 0 {
				u.dew.AddWarning(k8s2.ObjectRef{}, fmt.Errorf("at least one permission error was encountered while gathering known objects. This might result in orphan object detection and diffs to not work properly (run kluctl with \"--debug\" to see which resources were inaccessible)"))
			}
		} else {
			s.Success()
		}
	}
	return g.ErrorOrNil()
}

func (u *RemoteObjectUtils) UpdateRemoteObjects(k *k8s.K8sCluster, discriminator *string, refs []k8s2.ObjectRef, onlyUsedGKs bool) error {
	return u.updateRemoteObjects(k, discriminator, refs, onlyUsedGKs, false)
}

// Only discover objects matching the discriminator for deletion. Rendered refs
// determine which permission errors to report, not which objects to delete.
func (u *RemoteObjectUtils) UpdateRemoteObjectsForDeletion(k *k8s.K8sCluster, discriminator *string, refs []k8s2.ObjectRef) error {
	if k != nil && k.Namespace == "" {
		refs = nil // Preserve the cluster-wide mode's discovery behavior.
	}
	return u.updateRemoteObjects(k, discriminator, refs, false, true)
}

func (u *RemoteObjectUtils) updateRemoteObjects(k *k8s.K8sCluster, discriminator *string, refs []k8s2.ObjectRef, onlyUsedGKs, discoverOnly bool) error {
	if k == nil {
		return nil
	}

	usedNamespaces := map[string]bool{}
	nsKind := schema.GroupKind{
		Group: "",
		Kind:  "Namespace",
	}
	for _, ref := range refs {
		if ref.GroupKind() == nsKind {
			usedNamespaces[ref.Name] = true
		} else if ref.Namespace != "" {
			usedNamespaces[ref.Namespace] = true
		}
	}

	usedGKs := map[schema.GroupKind]bool{}
	for _, ref := range refs {
		usedGKs[ref.GroupKind()] = true
	}

	err := u.getAllByDiscriminator(k, discriminator, usedNamespaces, usedGKs, onlyUsedGKs)
	if err != nil {
		return err
	}

	if !discoverOnly {
		if err := u.getMissingObjects(k, refs); err != nil {
			return err
		}
	}

	if k.Namespace != "" {
		return nil
	}

	s := status.Start(u.ctx, "Getting namespaces")
	defer s.Failed()

	r, _, err := k.ListObjects(schema.GroupVersionKind{
		Group:   "",
		Version: "v1",
		Kind:    "Namespace",
	}, "", nil)
	if err != nil {
		// listing namespaces might be forbidden by the user, while getting individual ones is allowed
		// in that case, GetRemoteNamespace will do a GET
		if !errors2.IsForbidden(err) {
			return err
		}
	} else {
		u.remoteNamespacesOk = true
		for _, o := range r {
			u.remoteNamespaces[o.GetK8sName()] = o
		}
	}

	s.Success()

	return nil
}

func (u *RemoteObjectUtils) GetRemoteObject(ref k8s2.ObjectRef) *uo.UnstructuredObject {
	return u.remoteObjects[ref]
}

func (u *RemoteObjectUtils) GetRemoteNamespace(k *k8s.K8sCluster, name string) (*uo.UnstructuredObject, error) {
	if u.remoteNamespacesOk {
		return u.remoteNamespaces[name], nil
	}

	ref := k8s2.NewObjectRef("", "v1", "Namespace", name, "")
	o, _, err := k.GetSingleObject(ref)
	if err != nil && !errors2.IsNotFound(err) {
		return nil, err
	}

	return o, nil
}

func (u *RemoteObjectUtils) ForgetRemoteObject(ref k8s2.ObjectRef) {
	delete(u.remoteObjects, ref)
}

func (u *RemoteObjectUtils) GetFilteredRemoteObjects(inclusion *utils.Inclusion) []*uo.UnstructuredObject {
	var ret []*uo.UnstructuredObject

	for _, o := range u.remoteObjects {
		iv := u.getInclusionEntries(o)
		if inclusion.CheckIncluded(iv, false) {
			ret = append(ret, o)
		}
	}

	return ret
}

func (u *RemoteObjectUtils) getInclusionEntries(o *uo.UnstructuredObject) []utils.InclusionEntry {
	var iv []utils.InclusionEntry
	for _, v := range o.GetK8sLabelsWithRegex("^kluctl.io/tag-\\d+$") {
		iv = append(iv, utils.InclusionEntry{
			Type:  "tag",
			Value: v,
		})
	}

	if itemDir := o.GetK8sAnnotation("kluctl.io/deployment-item-dir"); itemDir != nil {
		iv = append(iv, utils.InclusionEntry{
			Type:  "deploymentItemDir",
			Value: *itemDir,
		})
	}
	return iv
}
