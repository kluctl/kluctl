package results

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	kluctlv1 "github.com/kluctl/kluctl/v2/api/v1beta1"
	"github.com/kluctl/kluctl/v2/pkg/types/result"
	"k8s.io/apimachinery/pkg/types"
)

type ResultsCollector struct {
	ctx context.Context

	stores []ResultStore

	commandResultSummaries map[string]commandSummaryEntry
	commandResultWatches   []*commandResultWatchEntry

	validateResultSummaries map[string]validateSummaryEntry
	validateResultWatches   []*validateResultWatchEntry

	kluctlDeployments       map[types.UID]kluctlDeploymentEntry
	kluctlDeploymentWatches []*resultWatch[WatchKluctlDeploymentEvent]

	mutex sync.Mutex
}

type commandSummaryEntry struct {
	store   ResultStore
	summary *result.CommandResultSummary
}

type validateSummaryEntry struct {
	store   ResultStore
	summary *result.ValidateResultSummary
}

type kluctlDeploymentEntry struct {
	store ResultStore
	event WatchKluctlDeploymentEvent
}

type commandResultWatchEntry struct {
	options ListResultSummariesOptions
	*resultWatch[WatchCommandResultSummaryEvent]
}

type validateResultWatchEntry struct {
	options ListResultSummariesOptions
	*resultWatch[WatchValidateResultSummaryEvent]
}

// resultWatch queues events under the collector mutex, but delivers them without
// holding it. Consumers can register multiple watches before reading any of them.
type resultWatch[T any] struct {
	ch      chan T
	ready   chan struct{}
	pending []T
}

func newResultWatch[T any](rc *ResultsCollector) (*resultWatch[T], context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &resultWatch[T]{ch: make(chan T), ready: make(chan struct{}, 1)}
	go func() {
		defer close(w.ch)
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.ready:
				rc.mutex.Lock()
				batch := w.pending
				w.pending = nil
				rc.mutex.Unlock()
				for _, event := range batch {
					select {
					case <-ctx.Done():
						return
					case w.ch <- event:
					}
				}
			}
		}
	}()
	return w, cancel
}

func (w *resultWatch[T]) enqueue(event T) {
	w.pending = append(w.pending, event)
	select {
	case w.ready <- struct{}{}:
	default:
	}
}

func removeWatch[T comparable](rc *ResultsCollector, watches *[]T, watch T, stop context.CancelFunc) context.CancelFunc {
	return func() {
		rc.mutex.Lock()
		if i := slices.Index(*watches, watch); i >= 0 {
			*watches = slices.Delete(*watches, i, i+1)
		}
		rc.mutex.Unlock()
		stop()
	}
}

func NewResultsCollector(ctx context.Context, stores []ResultStore) *ResultsCollector {
	ret := &ResultsCollector{
		ctx:                     ctx,
		stores:                  stores,
		commandResultSummaries:  map[string]commandSummaryEntry{},
		validateResultSummaries: map[string]validateSummaryEntry{},
		kluctlDeployments:       map[types.UID]kluctlDeploymentEntry{},
	}

	return ret
}

func (rc *ResultsCollector) Start() {
	rc.startWatchResults()
}

func (rc *ResultsCollector) WaitForResults(idleTimeout time.Duration, totalTimeout time.Duration) error {
	ch1, cancel1, err := rc.WatchCommandResultSummaries(ListResultSummariesOptions{})
	if err != nil {
		return err
	}
	defer cancel1()

	ch2, cancel2, err := rc.WatchValidateResultSummaries(ListResultSummariesOptions{})
	if err != nil {
		return err
	}
	defer cancel2()

	ch3, cancel3, err := rc.WatchValidateResultSummaries(ListResultSummariesOptions{})
	if err != nil {
		return err
	}
	defer cancel3()

	totalCh := time.After(totalTimeout)
	for {
		idleCh := time.After(idleTimeout)
		select {
		case <-ch1:
			continue
		case <-ch2:
			continue
		case <-ch3:
			continue
		case <-idleCh:
			return nil
		case <-totalCh:
			return fmt.Errorf("result collector kept receiving results even after the total timeout")
		}
	}
}

func (rc *ResultsCollector) startWatchResults() {
	for _, store := range rc.stores {
		go rc.runWatchCommandResults(store)
		go rc.runWatchValidateResults(store)
		go rc.runWatchKluctlDeployments(store)
	}
}

func (rc *ResultsCollector) runWatchCommandResults(store ResultStore) {
	for {
		ch, _, err := store.WatchCommandResultSummaries(ListResultSummariesOptions{})
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}

		go func() {
			for event := range ch {
				rc.handleCommandResultUpdate(store, event)
			}
		}()

		break
	}
}

func (rc *ResultsCollector) runWatchValidateResults(store ResultStore) {
	for {
		ch, _, err := store.WatchValidateResultSummaries(ListResultSummariesOptions{})
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}

		go func() {
			for event := range ch {
				rc.handleValidateResultUpdate(store, event)
			}
		}()

		break
	}
}

func (rc *ResultsCollector) runWatchKluctlDeployments(store ResultStore) {
	for {
		ch, _, err := store.WatchKluctlDeployments()
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}

		go func() {
			for event := range ch {
				rc.handleKluctlDeploymentUpdate(store, event)
			}
		}()

		break
	}
}

func (rc *ResultsCollector) handleCommandResultUpdate(store ResultStore, event WatchCommandResultSummaryEvent) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()

	if event.Delete {
		_, ok := rc.commandResultSummaries[event.Summary.Id]
		if ok {
			delete(rc.commandResultSummaries, event.Summary.Id)
		}
	} else {
		rc.commandResultSummaries[event.Summary.Id] = commandSummaryEntry{
			store:   store,
			summary: event.Summary,
		}
	}

	for _, w := range rc.commandResultWatches {
		if FilterProject(event.Summary.ProjectKey, w.options.ProjectFilter) {
			w.enqueue(event)
		}
	}
}

func (rc *ResultsCollector) handleValidateResultUpdate(store ResultStore, event WatchValidateResultSummaryEvent) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()

	if event.Delete {
		_, ok := rc.validateResultSummaries[event.Summary.Id]
		if ok {
			delete(rc.validateResultSummaries, event.Summary.Id)
		}
	} else {
		rc.validateResultSummaries[event.Summary.Id] = validateSummaryEntry{
			store:   store,
			summary: event.Summary,
		}
	}

	for _, w := range rc.validateResultWatches {
		if FilterProject(event.Summary.ProjectKey, w.options.ProjectFilter) {
			w.enqueue(event)
		}
	}
}

func (rc *ResultsCollector) handleKluctlDeploymentUpdate(store ResultStore, event WatchKluctlDeploymentEvent) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()

	if event.Delete {
		_, ok := rc.kluctlDeployments[event.Deployment.UID]
		if ok {
			delete(rc.kluctlDeployments, event.Deployment.UID)
		}
	} else {
		rc.kluctlDeployments[event.Deployment.UID] = kluctlDeploymentEntry{
			store: store,
			event: event,
		}
	}

	for _, w := range rc.kluctlDeploymentWatches {
		w.enqueue(event)
	}
}

func (rc *ResultsCollector) WriteCommandResult(cr *result.CommandResult) error {
	return fmt.Errorf("WriteCommandResult is not supported in ResultsCollector")
}

func (rc *ResultsCollector) WriteValidateResult(vr *result.ValidateResult) error {
	return fmt.Errorf("WriteValidateResult is not supported in ResultsCollector")
}

func (rc *ResultsCollector) DeleteCommandResult(rsId string) error {
	return fmt.Errorf("DeleteCommandResult is not supported in ResultsCollector")
}

func (rc *ResultsCollector) ListCommandResultSummaries(options ListResultSummariesOptions) ([]result.CommandResultSummary, error) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()
	summaries := make([]result.CommandResultSummary, 0, len(rc.commandResultSummaries))
	for _, x := range rc.commandResultSummaries {
		if !FilterProject(x.summary.ProjectKey, options.ProjectFilter) {
			continue
		}
		summaries = append(summaries, *x.summary)
	}
	sort.Slice(summaries, func(i, j int) bool {
		return lessCommandSummary(&summaries[i], &summaries[j])
	})
	return summaries, nil
}

func (rc *ResultsCollector) WatchCommandResultSummaries(options ListResultSummariesOptions) (<-chan WatchCommandResultSummaryEvent, context.CancelFunc, error) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()

	watch, stop := newResultWatch[WatchCommandResultSummaryEvent](rc)
	w := &commandResultWatchEntry{options: options, resultWatch: watch}
	for _, se := range rc.commandResultSummaries {
		if FilterProject(se.summary.ProjectKey, options.ProjectFilter) {
			w.enqueue(WatchCommandResultSummaryEvent{Summary: se.summary})
		}
	}
	rc.commandResultWatches = append(rc.commandResultWatches, w)
	return w.ch, removeWatch(rc, &rc.commandResultWatches, w, stop), nil
}

func (rc *ResultsCollector) GetCommandResult(options GetCommandResultOptions) (*result.CommandResult, error) {
	rc.mutex.Lock()
	se, ok := rc.commandResultSummaries[options.Id]
	rc.mutex.Unlock()
	if !ok {
		return nil, nil
	}
	return se.store.GetCommandResult(options)
}

func (rc *ResultsCollector) ListValidateResultSummaries(options ListResultSummariesOptions) ([]result.ValidateResultSummary, error) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()
	summaries := make([]result.ValidateResultSummary, 0, len(rc.validateResultSummaries))
	for _, x := range rc.validateResultSummaries {
		if !FilterProject(x.summary.ProjectKey, options.ProjectFilter) {
			continue
		}
		summaries = append(summaries, *x.summary)
	}
	sort.Slice(summaries, func(i, j int) bool {
		return lessValidateSummary(&summaries[i], &summaries[j])
	})
	return summaries, nil
}

func (rc *ResultsCollector) WatchValidateResultSummaries(options ListResultSummariesOptions) (<-chan WatchValidateResultSummaryEvent, context.CancelFunc, error) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()

	watch, stop := newResultWatch[WatchValidateResultSummaryEvent](rc)
	w := &validateResultWatchEntry{options: options, resultWatch: watch}
	for _, se := range rc.validateResultSummaries {
		if FilterProject(se.summary.ProjectKey, options.ProjectFilter) {
			w.enqueue(WatchValidateResultSummaryEvent{Summary: se.summary})
		}
	}
	rc.validateResultWatches = append(rc.validateResultWatches, w)
	return w.ch, removeWatch(rc, &rc.validateResultWatches, w, stop), nil
}

func (rc *ResultsCollector) GetValidateResult(options GetValidateResultOptions) (*result.ValidateResult, error) {
	rc.mutex.Lock()
	se, ok := rc.validateResultSummaries[options.Id]
	rc.mutex.Unlock()
	if !ok {
		return nil, nil
	}
	return se.store.GetValidateResult(options)
}

func (rc *ResultsCollector) ListKluctlDeployments() ([]WatchKluctlDeploymentEvent, error) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()
	ret := make([]WatchKluctlDeploymentEvent, 0, len(rc.kluctlDeployments))
	for _, x := range rc.kluctlDeployments {
		ret = append(ret, x.event)
	}
	return ret, nil
}

func (rc *ResultsCollector) WatchKluctlDeployments() (<-chan WatchKluctlDeploymentEvent, context.CancelFunc, error) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()

	w, stop := newResultWatch[WatchKluctlDeploymentEvent](rc)
	for _, e := range rc.kluctlDeployments {
		w.enqueue(e.event)
	}
	rc.kluctlDeploymentWatches = append(rc.kluctlDeploymentWatches, w)
	return w.ch, removeWatch(rc, &rc.kluctlDeploymentWatches, w, stop), nil
}

func (rc *ResultsCollector) GetKluctlDeployment(clusterId string, name string, namespace string) (*kluctlv1.KluctlDeployment, error) {
	rc.mutex.Lock()
	defer rc.mutex.Unlock()

	for _, kd := range rc.kluctlDeployments {
		if kd.event.ClusterId == clusterId && kd.event.Deployment.Name == name && kd.event.Deployment.Namespace == namespace {
			return kd.event.Deployment, nil
		}
	}
	return nil, nil
}
