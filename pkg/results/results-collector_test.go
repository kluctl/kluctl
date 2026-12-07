package results

import (
	"testing"
	"time"

	"github.com/kluctl/kluctl/v2/pkg/types/result"
	"github.com/stretchr/testify/require"
)

func TestResultsCollectorWatchDoesNotBlockOtherWatches(t *testing.T) {
	rc := NewResultsCollector(t.Context(), nil)
	for _, id := range []string{"first", "second"} {
		rc.handleCommandResultUpdate(nil, WatchCommandResultSummaryEvent{
			Summary: &result.CommandResultSummary{Id: id},
		})
	}
	commands, cancelCommands, err := rc.WatchCommandResultSummaries(ListResultSummariesOptions{})
	require.NoError(t, err)

	// Leave the second snapshot event unread while registering another watch
	// and publishing a live update. Neither should wait for commands to drain.
	first := receiveWatchEvent(t, commands)
	updated := make(chan error, 1)
	go func() {
		_, cancel, err := rc.WatchValidateResultSummaries(ListResultSummariesOptions{})
		if err == nil {
			defer cancel()
			rc.handleCommandResultUpdate(nil, WatchCommandResultSummaryEvent{Summary: first.Summary, Delete: true})
		}
		updated <- err
	}()
	require.NoError(t, receiveWatchEvent(t, updated))
	t.Cleanup(cancelCommands)

	second := receiveWatchEvent(t, commands)
	require.ElementsMatch(t, []string{"first", "second"}, []string{first.Summary.Id, second.Summary.Id})
	require.Equal(t, WatchCommandResultSummaryEvent{Summary: first.Summary, Delete: true}, receiveWatchEvent(t, commands))

	// Cancellation must also work if the consumer stops reading.
	rc.handleCommandResultUpdate(nil, WatchCommandResultSummaryEvent{Summary: second.Summary})
	cancelCommands()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-commands:
			if !ok {
				return
			}
			// An in-flight event can race with cancellation.
		case <-timeout:
			t.Fatal("command result watch did not stop")
		}
	}
}

func receiveWatchEvent[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case event, ok := <-ch:
		require.True(t, ok, "watch closed before delivering an event")
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for watch event")
		var zero T
		return zero
	}
}
