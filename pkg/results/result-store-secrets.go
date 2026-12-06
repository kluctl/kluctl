package results

import (
	"compress/gzip"
	"context"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	gittypes "github.com/kluctl/kluctl/lib/git/types"
	"github.com/kluctl/kluctl/lib/status"
	"github.com/kluctl/kluctl/lib/yaml"
	kluctlv1 "github.com/kluctl/kluctl/v2/api/v1beta1"
	"github.com/kluctl/kluctl/v2/pkg/k8s"
	"github.com/kluctl/kluctl/v2/pkg/types/result"
	"github.com/kluctl/kluctl/v2/pkg/utils"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/client-go/rest"
	toolscache "k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type ResultStoreSecrets struct {
	ctx context.Context

	client              client.Client
	cache               cache.Cache
	clusterKey          string
	clusterIdKnown      bool
	deploymentNamespace string
	skipDeployments     bool
	webUI               bool

	allowWrite               bool
	writeNamespace           string
	keepCommandResultsCount  int
	keepValidateResultsCount int
}

func NewResultStoreSecrets(ctx context.Context, config *rest.Config, client_ client.Client, allowWrite bool, writeNamespace string, keepCommandResultsCount int, keepValidateResultsCount int) (*ResultStoreSecrets, error) {
	return NewResultStoreSecretsWithOptions(ctx, config, client_, ResultStoreSecretsOptions{
		Namespace: writeNamespace, AllowWrite: allowWrite,
		KeepCommandResultsCount: keepCommandResultsCount, KeepValidateResultsCount: keepValidateResultsCount,
	})
}

type ResultStoreSecretsOptions struct {
	Namespace                string // Secret namespace; empty is allowed only for read-only access.
	AllowWrite               bool
	KeepCommandResultsCount  int
	KeepValidateResultsCount int
	DeploymentNamespace      string // Limits queries for KluctlDeployments and skips cluster-scoped namespace requests.
	ConnectionKey            string // WebUI-only fallback for routing and grouping; never persisted.
}

func NewResultStoreSecretsWithOptions(ctx context.Context, config *rest.Config, client_ client.Client, opts ResultStoreSecretsOptions) (*ResultStoreSecrets, error) {
	if opts.AllowWrite && opts.Namespace == "" {
		return nil, fmt.Errorf("a result namespace is required when writing results")
	}
	clusterKey := ""
	if opts.DeploymentNamespace == "" {
		var err error
		clusterKey, err = k8s.GetClusterId(ctx, client_)
		if err != nil {
			return nil, err
		}
	}
	clusterIdKnown := clusterKey != ""
	if !clusterIdKnown {
		clusterKey = opts.ConnectionKey
	}

	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = kluctlv1.AddToScheme(scheme)

	req, _ := labels.NewRequirement("kluctl.io/result", selection.Exists, nil)
	secretCache := cache.ByObject{Label: labels.NewSelector().Add(*req)}
	if opts.Namespace != "" {
		secretCache.Namespaces = map[string]cache.Config{opts.Namespace: {}}
	}
	// The cache is keyed by GVK, so this also scopes PartialObjectMetadata informers for Secrets.
	cacheOpts := cache.Options{
		Mapper:   client_.RESTMapper(),
		Scheme:   scheme,
		ByObject: map[client.Object]cache.ByObject{&corev1.Secret{}: secretCache},
	}
	if opts.DeploymentNamespace != "" {
		cacheOpts.DefaultNamespaces = map[string]cache.Config{opts.DeploymentNamespace: {}}
	}
	c1, err := cache.New(config, cacheOpts)
	if err != nil {
		return nil, err
	}

	s := &ResultStoreSecrets{
		ctx:                      ctx,
		client:                   client_,
		allowWrite:               opts.AllowWrite,
		writeNamespace:           opts.Namespace,
		cache:                    c1,
		clusterKey:               clusterKey,
		clusterIdKnown:           clusterIdKnown,
		deploymentNamespace:      opts.DeploymentNamespace,
		webUI:                    opts.ConnectionKey != "",
		keepCommandResultsCount:  opts.KeepCommandResultsCount,
		keepValidateResultsCount: opts.KeepValidateResultsCount,
	}
	// The scoped WebUI can display CLI results without the GitOps CRD or its RBAC.
	// Do not start a permanently failing informer when list/watch is not available.
	if s.webUI && s.deploymentNamespace != "" {
		s.skipDeployments = !s.canWatchDeployments()
	}
	go c1.Start(ctx)
	// No informers exist yet: wait for cache startup before serving direct list calls.
	if !c1.WaitForCacheSync(ctx) {
		return nil, ctx.Err()
	}
	return s, nil
}

func (s *ResultStoreSecrets) ClusterKey() string {
	return s.clusterKey
}

func (s *ResultStoreSecrets) canWatchDeployments() bool {
	c, ok := s.client.(client.WithWatch)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	ns := client.InNamespace(s.deploymentNamespace)
	var deployments unstructured.UnstructuredList
	deployments.SetGroupVersionKind(kluctlv1.GroupVersion.WithKind("KluctlDeploymentList"))
	if err := c.List(ctx, &deployments, ns, client.Limit(1)); err != nil {
		return false
	}
	w, err := c.Watch(ctx, &deployments, ns)
	if err != nil {
		return false
	}
	w.Stop()
	return true
}

var invalidChars = regexp.MustCompile(`[^a-zA-Z0-9-]`)

func (s *ResultStoreSecrets) buildName(prefix string, id string, projectKey gittypes.ProjectKey) string {
	name := ""

	if projectKey.RepoKey.Path != "" {
		name = path.Base(projectKey.RepoKey.Path)
	}

	name = strings.ReplaceAll(name, "_", "-")
	name = invalidChars.ReplaceAllString(name, "")

	maxNameLen := 63
	maxNameLen -= len(id) + 1     // +1 for '-'
	maxNameLen -= len(prefix) + 1 // +1 for '-'
	if len(name) > maxNameLen {
		name = name[:maxNameLen]
	}

	ret := prefix + "-"
	if name != "" {
		ret += name + "-"
	}
	ret += id

	return ret
}

func (s *ResultStoreSecrets) ensureWriteNamespace() error {
	if s.writeNamespace == "" {
		return fmt.Errorf("missing writeNamespace")
	}
	if !s.allowWrite {
		return fmt.Errorf("result store is read-only")
	}
	if s.deploymentNamespace != "" {
		return nil // Namespace mode only operates in a namespace provisioned by the administrator.
	}
	var ns corev1.Namespace
	err := s.client.Get(s.ctx, client.ObjectKey{Name: s.writeNamespace}, &ns)
	if errors.IsForbidden(err) {
		return nil // Try the namespaced write itself, even if the namespace cannot be inspected.
	}
	if err != nil && errors.IsNotFound(err) {
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: s.writeNamespace,
			},
		}
		err = s.client.Create(s.ctx, ns)
		if err != nil && !errors.IsAlreadyExists(err) {
			return err
		}
	} else if err != nil {
		return err
	}

	return nil
}

func (s *ResultStoreSecrets) WriteCommandResult(cr *result.CommandResult) error {
	if !s.allowWrite {
		return fmt.Errorf("result store is read-only")
	}

	err := s.ensureWriteNamespace()
	if err != nil {
		return err
	}

	crJson, err := yaml.WriteJsonString(cr.ToReducedObjects())
	if err != nil {
		return err
	}
	compressedCr, err := utils.CompressGzip([]byte(crJson), gzip.BestCompression)
	if err != nil {
		return err
	}

	objectsJson, err := yaml.WriteJsonString(result.CompactedObjects(cr.Objects))
	if err != nil {
		return err
	}
	compressedObjects, err := utils.CompressGzip([]byte(objectsJson), gzip.BestCompression)
	if err != nil {
		return err
	}

	summary := cr.BuildSummary()
	summaryJson, err := yaml.WriteJsonString(summary)
	if err != nil {
		return err
	}

	secret := corev1.Secret{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Secret",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      s.buildName("cr", cr.Id, cr.ProjectKey),
			Namespace: s.writeNamespace,
			Labels: map[string]string{
				"kluctl.io/result":            "true",
				"kluctl.io/command-result-id": cr.Id,
			},
			Annotations: map[string]string{
				"kluctl.io/command-result-summary": summaryJson,
			},
		},
		Data: map[string][]byte{
			"reducedResult":    compressedCr,
			"compactedObjects": compressedObjects,
		},
	}
	if cr.ProjectKey.RepoKey.String() != "" {
		secret.Annotations["kluctl.io/result-project-repo-key"] = cr.ProjectKey.RepoKey.String()
	}
	if cr.ProjectKey.SubDir != "" {
		secret.Annotations["kluctl.io/result-project-subdir"] = cr.ProjectKey.SubDir
	}
	if cr.KluctlDeployment != nil {
		secret.Annotations["kluctl.io/result-deployment-name"] = cr.KluctlDeployment.Name
		secret.Annotations["kluctl.io/result-deployment-namespace"] = cr.KluctlDeployment.Namespace
	}

	err = s.client.Patch(s.ctx, &secret, client.Apply, client.FieldOwner("kluctl-results"))
	if err != nil {
		return err
	}

	err = s.cleanupOldCommandResults(cr.ProjectKey, cr.TargetKey, cr.Id)
	if err != nil {
		return err
	}

	return nil
}

func (s *ResultStoreSecrets) DeleteCommandResult(rsId string) error {
	if !s.allowWrite {
		return fmt.Errorf("result store is read-only")
	}
	if rsId == "" {
		return fmt.Errorf("empty rsId is not allowed")
	}

	var l metav1.PartialObjectMetadataList
	l.SetGroupVersionKind(schema.GroupVersionKind{Version: "v1", Kind: "SecretList"})
	if err := s.client.List(s.ctx, &l, client.InNamespace(s.writeNamespace), client.MatchingLabels{"kluctl.io/command-result-id": rsId}, client.HasLabels{"kluctl.io/result"}); err != nil {
		return err
	}
	for _, secret := range l.Items {
		if err := s.deleteResultSecret(client.ObjectKeyFromObject(&secret)); err != nil {
			return err
		}
	}
	return nil
}

func (s *ResultStoreSecrets) WriteValidateResult(vr *result.ValidateResult) error {
	if !s.allowWrite {
		return fmt.Errorf("result store is read-only")
	}

	err := s.ensureWriteNamespace()
	if err != nil {
		return err
	}

	vrJson, err := yaml.WriteJsonString(vr)
	if err != nil {
		return err
	}
	compressedVr, err := utils.CompressGzip([]byte(vrJson), gzip.BestCompression)
	if err != nil {
		return err
	}

	summary := vr.BuildSummary()
	summaryJson, err := yaml.WriteJsonString(summary)
	if err != nil {
		return err
	}

	secret := corev1.Secret{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Secret",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      s.buildName("vr", vr.Id, vr.ProjectKey),
			Namespace: s.writeNamespace,
			Labels: map[string]string{
				"kluctl.io/result":             "true",
				"kluctl.io/validate-result-id": vr.Id,
			},
			Annotations: map[string]string{
				"kluctl.io/validate-result-summary": summaryJson,
			},
		},
		Data: map[string][]byte{
			"result": compressedVr,
		},
	}
	if vr.ProjectKey.RepoKey.String() != "" {
		secret.Annotations["kluctl.io/result-project-repo-key"] = vr.ProjectKey.RepoKey.String()
	}
	if vr.ProjectKey.SubDir != "" {
		secret.Annotations["kluctl.io/result-project-subdir"] = vr.ProjectKey.SubDir
	}
	if vr.KluctlDeployment != nil {
		secret.Annotations["kluctl.io/result-deployment-name"] = vr.KluctlDeployment.Name
		secret.Annotations["kluctl.io/result-deployment-namespace"] = vr.KluctlDeployment.Namespace
	}

	err = s.client.Patch(s.ctx, &secret, client.Apply, client.FieldOwner("kluctl-results"))
	if err != nil {
		return err
	}

	err = s.cleanupValidateResults(vr.ProjectKey, vr.TargetKey, vr.Id)
	if err != nil {
		return err
	}

	return nil
}

func (s *ResultStoreSecrets) cleanupOldCommandResults(project gittypes.ProjectKey, target result.TargetKey, writtenId string) error {
	if !s.allowWrite {
		return fmt.Errorf("result store is read-only")
	}

	results, err := s.doListCommandResultSummaries(ListResultSummariesOptions{
		ProjectFilter: &project,
	})
	if err != nil {
		if errors.IsForbidden(err) {
			return nil
		}
		return err
	}

	remaining := s.keepCommandResultsCount
	if remaining > 0 {
		remaining-- // Keep the new result, even if timestamps tie with an older one.
	}
	for _, rs := range results {
		if rs.summary.TargetKey != target || (s.keepCommandResultsCount > 0 && rs.summary.Id == writtenId) {
			continue
		}
		if remaining > 0 {
			remaining--
			continue
		}
		if err := s.deleteResultSecret(rs.name); err != nil {
			status.Warningf(s.ctx, "Failed to delete old command result %s: %s", rs.summary.Id, err)
		} else {
			status.Infof(s.ctx, "Deleted old command result %s", rs.summary.Id)
		}
	}
	return nil
}

func (s *ResultStoreSecrets) cleanupOrphanedResults() error {
	if !s.allowWrite {
		return fmt.Errorf("result store is read-only")
	}
	if s.skipDeployments {
		return nil // No deployment visibility is not evidence that results are orphaned.
	}

	commandResults, err := s.doListCommandResultSummaries(ListResultSummariesOptions{})
	if err != nil {
		return err
	}
	validateResults, err := s.doListValidateResultSummaries(ListResultSummariesOptions{})
	if err != nil {
		return err
	}

	deployments, err := s.ListKluctlDeployments()
	if err != nil {
		return err
	}

	deploymentsMap := map[client.ObjectKey]bool{}
	for _, d := range deployments {
		deploymentsMap[client.ObjectKeyFromObject(d.Deployment)] = true
	}

	tryDeleteResult := func(secretKey client.ObjectKey, deployment *result.KluctlDeploymentInfo, id string, t string) {
		if deployment.ClusterId != "" && deployment.ClusterId != s.clusterKey {
			return // A different or unidentifiable cluster is not evidence that the deployment was deleted.
		}
		if s.deploymentNamespace != "" && deployment.Namespace != s.deploymentNamespace {
			return
		}
		if deploymentsMap[client.ObjectKey{Name: deployment.Name, Namespace: deployment.Namespace}] {
			return
		}
		err := s.deleteResultSecret(secretKey)
		if err != nil {
			status.Warningf(s.ctx, "Failed to delete orphaned %s %s for KluctlDeployment %s: %s", t, id, deployment.Name, err)
		} else {
			status.Infof(s.ctx, "Deleted orphaned %s %s for KluctlDeployment %s", t, id, deployment.Name)
		}
	}

	for _, e := range commandResults {
		if e.summary.KluctlDeployment == nil {
			continue
		}
		tryDeleteResult(e.name, e.summary.KluctlDeployment, e.summary.Id, "command result")
	}
	for _, e := range validateResults {
		if e.summary.KluctlDeployment == nil {
			continue
		}
		tryDeleteResult(e.name, e.summary.KluctlDeployment, e.summary.Id, "validate result")
	}
	return nil
}

func (s *ResultStoreSecrets) StartCleanupOrphans() error {
	if !s.allowWrite {
		return fmt.Errorf("result store is read-only")
	}

	ch, _, err := s.WatchKluctlDeployments()
	if err != nil {
		return err
	}

	go func() {
		// perform initial cleanup so that we catch all deployments that got deleted since last run
		_ = s.cleanupOrphanedResults()

		for d := range ch {
			if d.Delete {
				_ = s.cleanupOrphanedResults()
			}
		}
	}()

	return nil
}

func (s *ResultStoreSecrets) cleanupValidateResults(project gittypes.ProjectKey, target result.TargetKey, writtenId string) error {
	results, err := s.doListValidateResultSummaries(ListResultSummariesOptions{
		ProjectFilter: &project,
	})
	if err != nil {
		if errors.IsForbidden(err) {
			return nil
		}
		return err
	}

	remaining := s.keepValidateResultsCount
	if remaining > 0 {
		remaining--
	}
	for _, rs := range results {
		if rs.summary.TargetKey != target || (s.keepValidateResultsCount > 0 && rs.summary.Id == writtenId) {
			continue
		}
		if remaining > 0 {
			remaining--
			continue
		}
		if err := s.deleteResultSecret(rs.name); err != nil {
			status.Warningf(s.ctx, "Failed to delete old validate result %s: %s", rs.summary.Id, err)
		} else {
			status.Infof(s.ctx, "Deleted old validate result %s", rs.summary.Id)
		}
	}
	return nil
}

func (s *ResultStoreSecrets) deleteResultSecret(key client.ObjectKey) error {
	if s.writeNamespace == "" || key.Namespace != s.writeNamespace {
		return fmt.Errorf("refusing to delete Secret %s outside result namespace %q", key, s.writeNamespace)
	}
	return client.IgnoreNotFound(s.client.Delete(s.ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}}))
}

func (s *ResultStoreSecrets) listResultMetadata(l *metav1.PartialObjectMetadataList, idLabel string) error {
	l.SetGroupVersionKind(schema.GroupVersionKind{Version: "v1", Kind: "SecretList"})
	opts := []client.ListOption{client.InNamespace(s.writeNamespace), client.HasLabels{"kluctl.io/result", idLabel}}
	if s.allowWrite {
		// Retention after a write needs fresh metadata, without starting a watch in the CLI.
		return s.client.List(s.ctx, l, opts...)
	}
	return s.cache.List(s.ctx, l, opts...)
}

// Only the WebUI projection gets a local routing key. Persisted cluster IDs stay optional.
func (s *ResultStoreSecrets) associateResult(target *result.TargetKey, deployment *result.KluctlDeploymentInfo) {
	if !s.webUI {
		return
	}
	if deployment == nil && (target.ClusterId == "" || !s.clusterIdKnown) {
		target.ClusterId = s.clusterKey
	}
	if deployment != nil && (deployment.ClusterId == "" || !s.clusterIdKnown) {
		// Controller results are stored on the controller cluster. Do not assign
		// that identity to the target, which may be on another cluster.
		deployment.ClusterId = s.clusterKey
	}
}

type commandResultSummaryAndName struct {
	name    client.ObjectKey
	summary result.CommandResultSummary
}

func (s *ResultStoreSecrets) doListCommandResultSummaries(options ListResultSummariesOptions) ([]commandResultSummaryAndName, error) {
	var l metav1.PartialObjectMetadataList
	err := s.listResultMetadata(&l, "kluctl.io/command-result-id")
	if err != nil {
		return nil, err
	}

	ret := make([]commandResultSummaryAndName, 0, len(l.Items))

	for _, x := range l.Items {
		summary, err := s.parseCommandSummary(x.GetAnnotations())
		if err != nil || summary == nil {
			continue
		}
		if !FilterProject(summary.ProjectKey, options.ProjectFilter) {
			continue
		}

		ret = append(ret, commandResultSummaryAndName{
			name:    client.ObjectKeyFromObject(&x),
			summary: *summary,
		})
	}

	sort.Slice(ret, func(i, j int) bool {
		return lessCommandSummary(&ret[i].summary, &ret[j].summary)
	})

	return ret, nil
}

func (s *ResultStoreSecrets) ListCommandResultSummaries(options ListResultSummariesOptions) ([]result.CommandResultSummary, error) {
	summaries, err := s.doListCommandResultSummaries(options)
	if err != nil {
		return nil, err
	}

	ret := make([]result.CommandResultSummary, 0, len(summaries))
	for _, sn := range summaries {
		ret = append(ret, sn.summary)
	}

	return ret, nil
}

func (s *ResultStoreSecrets) parseCommandSummary(a map[string]string) (*result.CommandResultSummary, error) {
	if len(a) == 0 {
		return nil, nil
	}
	summaryJson := a["kluctl.io/command-result-summary"]
	if summaryJson == "" {
		return nil, nil
	}

	var summary result.CommandResultSummary
	if err := yaml.ReadYamlString(summaryJson, &summary); err != nil {
		return nil, err
	}
	s.associateResult(&summary.TargetKey, summary.KluctlDeployment)
	return &summary, nil
}

func (s *ResultStoreSecrets) parseValidateSummary(a map[string]string) (*result.ValidateResultSummary, error) {
	if len(a) == 0 {
		return nil, nil
	}
	summaryJson := a["kluctl.io/validate-result-summary"]
	if summaryJson == "" {
		return nil, nil
	}

	var summary result.ValidateResultSummary
	if err := yaml.ReadYamlString(summaryJson, &summary); err != nil {
		return nil, err
	}
	s.associateResult(&summary.TargetKey, summary.KluctlDeployment)
	return &summary, nil
}

func (s *ResultStoreSecrets) WatchCommandResultSummaries(options ListResultSummariesOptions) (<-chan WatchCommandResultSummaryEvent, context.CancelFunc, error) {
	ch := make(chan WatchCommandResultSummaryEvent)

	buildEvent := func(obj any) *WatchCommandResultSummaryEvent {
		var o metav1.Object
		switch o2 := obj.(type) {
		case metav1.Object:
			o = o2
		case toolscache.DeletedFinalStateUnknown:
			o = o2.Obj.(metav1.Object)
		}
		if o == nil {
			return nil
		}
		summary, err := s.parseCommandSummary(o.GetAnnotations())
		if err != nil || summary == nil {
			return nil
		}
		if !FilterProject(summary.ProjectKey, options.ProjectFilter) {
			return nil
		}
		return &WatchCommandResultSummaryEvent{
			Summary: summary,
		}
	}

	doUpdate := func(obj any) {
		e := buildEvent(obj)
		if e == nil {
			return
		}
		ch <- *e
	}
	doDelete := func(obj any) {
		e := buildEvent(obj)
		if e == nil {
			return
		}
		e.Delete = true
		ch <- *e
	}

	inf, err := s.cache.GetInformer(s.ctx, &metav1.PartialObjectMetadata{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Secret",
			APIVersion: "v1",
		},
	})
	if err != nil {
		return nil, nil, err
	}

	handle, err := inf.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			doUpdate(obj)
		},
		UpdateFunc: func(oldObj, newObj interface{}) {
			doUpdate(newObj)
		},
		DeleteFunc: func(obj interface{}) {
			doDelete(obj)
		},
	})
	if err != nil {
		return nil, nil, err
	}

	cancel := func() {
		_ = inf.RemoveEventHandler(handle)
	}
	return ch, cancel, nil
}

func (s *ResultStoreSecrets) GetCommandResult(options GetCommandResultOptions) (*result.CommandResult, error) {
	var l corev1.SecretList
	err := s.client.List(s.ctx, &l, client.InNamespace(s.writeNamespace), client.MatchingLabels{
		"kluctl.io/command-result-id": options.Id,
	}, client.HasLabels{"kluctl.io/result"})
	if err != nil {
		return nil, err
	}
	if len(l.Items) == 0 {
		return nil, fmt.Errorf("command result with id %s not found", options.Id)
	}

	secret := l.Items[0]

	var crJson, objectsJson []byte
	err = utils.RunParallelE(s.ctx, func() error {
		j, ok := secret.Data["reducedResult"]
		if !ok {
			return fmt.Errorf("reducedResult field not present for %s", options.Id)
		}
		j, err := utils.UncompressGzip(j)
		if err != nil {
			return err
		}
		crJson = j
		return nil
	}, func() error {
		if options.Reduced {
			return nil
		}
		j, ok := secret.Data["compactedObjects"]
		if !ok {
			return fmt.Errorf("compactedObjects field not present for %s", options.Id)
		}
		j, err := utils.UncompressGzip(j)
		if err != nil {
			return err
		}
		objectsJson = j
		return nil
	})
	if err != nil {
		return nil, err
	}

	var cr result.CommandResult
	err = yaml.ReadYamlBytes(crJson, &cr)
	if err != nil {
		return nil, err
	}
	if !options.Reduced {
		var objects result.CompactedObjects
		err = yaml.ReadYamlBytes(objectsJson, &objects)
		if err != nil {
			return nil, err
		}
		cr.Objects = objects
	}

	s.associateResult(&cr.TargetKey, cr.KluctlDeployment)
	return &cr, nil
}

type validateResultSummaryAndName struct {
	name    client.ObjectKey
	summary result.ValidateResultSummary
}

func (s *ResultStoreSecrets) doListValidateResultSummaries(options ListResultSummariesOptions) ([]validateResultSummaryAndName, error) {
	var l metav1.PartialObjectMetadataList
	err := s.listResultMetadata(&l, "kluctl.io/validate-result-id")
	if err != nil {
		return nil, err
	}

	ret := make([]validateResultSummaryAndName, 0, len(l.Items))

	for _, x := range l.Items {
		summary, err := s.parseValidateSummary(x.GetAnnotations())
		if err != nil || summary == nil {
			continue
		}
		if !FilterProject(summary.ProjectKey, options.ProjectFilter) {
			continue
		}

		ret = append(ret, validateResultSummaryAndName{
			name:    client.ObjectKeyFromObject(&x),
			summary: *summary,
		})
	}

	sort.Slice(ret, func(i, j int) bool {
		return lessValidateSummary(&ret[i].summary, &ret[j].summary)
	})

	return ret, nil
}

func (s *ResultStoreSecrets) ListValidateResultSummaries(options ListResultSummariesOptions) ([]result.ValidateResultSummary, error) {
	summaries, err := s.doListValidateResultSummaries(options)
	if err != nil {
		return nil, err
	}

	ret := make([]result.ValidateResultSummary, 0, len(summaries))
	for _, sn := range summaries {
		ret = append(ret, sn.summary)
	}

	return ret, nil
}

func (s *ResultStoreSecrets) WatchValidateResultSummaries(options ListResultSummariesOptions) (<-chan WatchValidateResultSummaryEvent, context.CancelFunc, error) {
	ch := make(chan WatchValidateResultSummaryEvent)

	buildEvent := func(obj any) *WatchValidateResultSummaryEvent {
		var o metav1.Object
		switch o2 := obj.(type) {
		case metav1.Object:
			o = o2
		case toolscache.DeletedFinalStateUnknown:
			o = o2.Obj.(metav1.Object)
		}
		if o == nil {
			return nil
		}
		summary, err := s.parseValidateSummary(o.GetAnnotations())
		if err != nil || summary == nil {
			return nil
		}
		if !FilterProject(summary.ProjectKey, options.ProjectFilter) {
			return nil
		}
		return &WatchValidateResultSummaryEvent{
			Summary: summary,
		}
	}

	doUpdate := func(obj any) {
		e := buildEvent(obj)
		if e == nil {
			return
		}
		ch <- *e
	}
	doDelete := func(obj any) {
		e := buildEvent(obj)
		if e == nil {
			return
		}
		e.Delete = true
		ch <- *e
	}

	inf, err := s.cache.GetInformer(s.ctx, &metav1.PartialObjectMetadata{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Secret",
			APIVersion: "v1",
		},
	})
	if err != nil {
		return nil, nil, err
	}

	handle, err := inf.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			doUpdate(obj)
		},
		UpdateFunc: func(oldObj, newObj interface{}) {
			doUpdate(newObj)
		},
		DeleteFunc: func(obj interface{}) {
			doDelete(obj)
		},
	})
	if err != nil {
		return nil, nil, err
	}

	cancel := func() {
		_ = inf.RemoveEventHandler(handle)
	}
	return ch, cancel, nil
}

func (s *ResultStoreSecrets) GetValidateResult(options GetValidateResultOptions) (*result.ValidateResult, error) {
	var l corev1.SecretList
	err := s.client.List(s.ctx, &l, client.InNamespace(s.writeNamespace), client.MatchingLabels{
		"kluctl.io/validate-result-id": options.Id,
	}, client.HasLabels{"kluctl.io/result"})
	if err != nil {
		return nil, err
	}
	if len(l.Items) == 0 {
		return nil, nil
	}

	secret := l.Items[0]

	j, ok := secret.Data["result"]
	if !ok {
		return nil, fmt.Errorf("result field not present for %s", options.Id)
	}
	j, err = utils.UncompressGzip(j)
	if err != nil {
		return nil, err
	}

	var vr result.ValidateResult
	err = yaml.ReadYamlBytes(j, &vr)
	if err != nil {
		return nil, err
	}

	s.associateResult(&vr.TargetKey, vr.KluctlDeployment)
	return &vr, nil
}

func (s *ResultStoreSecrets) ListKluctlDeployments() ([]WatchKluctlDeploymentEvent, error) {
	if s.skipDeployments {
		return nil, nil
	}
	var l kluctlv1.KluctlDeploymentList
	err := s.cache.List(s.ctx, &l, client.InNamespace(s.deploymentNamespace))
	if err != nil {
		return nil, err
	}
	ret := make([]WatchKluctlDeploymentEvent, 0, len(l.Items))
	for _, x := range l.Items {
		o := x.DeepCopy()
		o.Kind = kluctlv1.KluctlDeploymentKind
		o.APIVersion = kluctlv1.GroupVersion.String()
		ret = append(ret, WatchKluctlDeploymentEvent{
			ClusterId:  s.clusterKey,
			Deployment: o,
		})
	}
	return ret, nil
}

func (s *ResultStoreSecrets) WatchKluctlDeployments() (<-chan WatchKluctlDeploymentEvent, context.CancelFunc, error) {
	ch := make(chan WatchKluctlDeploymentEvent)
	if s.skipDeployments {
		close(ch)
		return ch, func() {}, nil
	}

	buildEvent := func(obj any) *WatchKluctlDeploymentEvent {
		var o *kluctlv1.KluctlDeployment
		switch o2 := obj.(type) {
		case *kluctlv1.KluctlDeployment:
			o = o2
		case toolscache.DeletedFinalStateUnknown:
			o = o2.Obj.(*kluctlv1.KluctlDeployment)
		}
		if o == nil {
			return nil
		}
		o = o.DeepCopy()
		o.Kind = kluctlv1.KluctlDeploymentKind
		o.APIVersion = kluctlv1.GroupVersion.String()
		return &WatchKluctlDeploymentEvent{
			Deployment: o,
			ClusterId:  s.clusterKey,
		}
	}

	doUpdate := func(obj any) {
		e := buildEvent(obj)
		if e == nil {
			return
		}
		ch <- *e
	}
	doDelete := func(obj any) {
		e := buildEvent(obj)
		if e == nil {
			return
		}
		e.Delete = true
		ch <- *e
	}

	inf, err := s.cache.GetInformer(s.ctx, &kluctlv1.KluctlDeployment{})
	if err != nil {
		return nil, nil, err
	}

	handle, err := inf.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			doUpdate(obj)
		},
		UpdateFunc: func(oldObj, newObj interface{}) {
			doUpdate(newObj)
		},
		DeleteFunc: func(obj interface{}) {
			doDelete(obj)
		},
	})
	if err != nil {
		return nil, nil, err
	}

	cancel := func() {
		_ = inf.RemoveEventHandler(handle)
	}
	return ch, cancel, nil
}

func (s *ResultStoreSecrets) GetKluctlDeployment(clusterId string, name string, namespace string) (*kluctlv1.KluctlDeployment, error) {
	if s.clusterKey != clusterId {
		return nil, fmt.Errorf("cluster does not match")
	}
	if s.skipDeployments || (s.deploymentNamespace != "" && namespace != s.deploymentNamespace) {
		return nil, fmt.Errorf("KluctlDeployment %s/%s is not in the watched scope", namespace, name)
	}

	var k kluctlv1.KluctlDeployment
	err := s.cache.Get(s.ctx, client.ObjectKey{Name: name, Namespace: namespace}, &k)
	if err != nil {
		return nil, err
	}
	return &k, nil
}
