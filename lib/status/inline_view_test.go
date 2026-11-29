package status

import (
	"strings"
	"sync"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestInlineViewWrapsUnicodeAndKeepsPromptVisible(t *testing.T) {
	model := &inlineView{
		frame:   liveFrame{{message: "older task"}, {prefix: "?", message: "漢字界?"}},
		spinner: spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		width:   20, height: 4,
	}
	before := model.View()
	require.Contains(t, before.Content, "older task\n? 漢字界?\n")

	model.Update(tea.WindowSizeMsg{Width: 6, Height: 3})
	view := model.View()
	require.Equal(t, "? 漢字\n界?\n", view.Content)
	require.Equal(t, 2, view.Cursor.Y)
	require.False(t, view.AltScreen)
	require.True(t, view.DisableBracketedPasteMode)
	for row := range strings.SplitSeq(view.Content, "\n") {
		require.LessOrEqual(t, ansi.StringWidth(row), 6)
	}
}

type lockedOutput struct {
	mu   sync.Mutex
	text strings.Builder
}

func (w *lockedOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.text.Write(p)
}

func (w *lockedOutput) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.text.String()
}

func TestInlineStatusFlushDeliversPendingRecords(t *testing.T) {
	var out lockedOutput
	s := NewMultiLineStatusHandler(t.Context(), &out, false, false)
	t.Cleanup(s.Stop)
	require.Empty(t, out.String(), "an idle handler should not touch the terminal")

	active := s.StartStatus(LevelProgress, 0, "remaining task")
	completed := s.StartStatus(LevelProgress, 0, "task done")
	completed.End(EndSuccess)
	completed.End(EndError) // A deferred failure must not emit a second result.
	s.Message(LevelWarning, "permanent warning")
	s.Flush()

	text := ansi.Strip(out.String())
	require.Contains(t, text, "✓ task done\r\n")
	require.Contains(t, text, "⚠ permanent warning\r\n")
	require.NotContains(t, text, "✗ task done")
	s.Stop()
	active.End(EndSuccess)
	require.NotContains(t, ansi.Strip(out.String()), "✓ remaining task")
}
