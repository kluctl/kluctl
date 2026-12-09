//go:build darwin || linux

package commands

import (
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
	"github.com/kluctl/kluctl/lib/status"
	"github.com/kluctl/kluctl/v2/cmd/kluctl/args"
	"github.com/stretchr/testify/require"
)

func TestTerminalStatusBeforeDiff(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	master, tty, err := pty.Open()
	require.NoError(t, err)
	t.Cleanup(func() { _ = master.Close() })
	t.Cleanup(func() { _ = tty.Close() })
	const width, height = 64, 24
	require.NoError(t, pty.Setsize(master, &pty.Winsize{Cols: width, Rows: height}))

	recording := make(chan string, 1)
	go func() {
		// Some Unix platforms report EIO from the master when the slave closes.
		out, _ := io.ReadAll(master)
		recording <- string(out)
	}()

	// Start the renderer at the bottom of a terminal with existing scrollback.
	_, err = io.WriteString(tty, strings.Repeat("existing shell output\n", height)+"previous output\n")
	require.NoError(t, err)
	ctx, logger := initStatusHandlerAndPrompts(t.Context(), tty, false, false)
	handler := status.FromContext(ctx)
	t.Cleanup(handler.Stop)
	ctx = WithStdStreams(ctx, tty, tty)

	a := status.Start(ctx, "task A working")
	b := status.Start(ctx, "task B working")
	logger.Warn("registry warning\nadditional details")
	status.Flush(ctx)
	_, err = getStdout(ctx).WriteString("stdout while both tasks are active\n")
	require.NoError(t, err)
	logger.Info("status resumed")

	var wg sync.WaitGroup
	wg.Go(func() {
		a.Update("task A done")
		a.Success()
	})
	wg.Go(func() {
		b.Update("task B done")
		b.Success()
	})
	wg.Wait()

	// An unfinished status should disappear on Stop, without affecting the
	// result written on the same terminal before Stop.
	status.Start(ctx, "unfinished task")
	require.NoError(t, outputCommandResult2(ctx, args.OutputFormatFlags{}, commandResultWithDiff("-old\n+new\n")))
	handler.Stop()
	require.NoError(t, tty.Close())
	var raw string
	select {
	case raw = <-recording:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out reading PTY output")
	}

	// Read the screen rather than checking specific escape sequences: a line
	// can be emitted in the stream and still be erased or overwritten later.
	emulator := vt.NewEmulator(width, height)
	t.Cleanup(func() { _ = emulator.Close() })
	_, err = io.WriteString(emulator, raw)
	require.NoError(t, err)
	visible := emulator.String()
	require.Contains(t, visible, "previous output\nWARN  registry warning\nadditional details\n"+
		"stdout while both tasks are active\nINFO  status resumed\n")
	require.GreaterOrEqual(t, strings.Count(ansi.Strip(raw), "task A working"), 2, "the active view should resume after stdout")
	require.GreaterOrEqual(t, strings.Count(ansi.Strip(raw), "task B working"), 2, "the active view should resume after stdout")
	require.NotContains(t, visible, "working")
	require.NotContains(t, visible, "unfinished task")
	require.NotContains(t, raw, ansi.SetModeAltScreenSaveCursor)
	require.NotContains(t, raw, ansi.SetModeBracketedPaste)
	for _, completed := range []string{"✓ task A done", "✓ task B done"} {
		require.Equal(t, 1, strings.Count(visible, completed), visible)
		require.Less(t, strings.Index(visible, completed), strings.Index(visible, "Diff for object"), visible)
	}
	require.Contains(t, visible, "data.config\n    -old\n    +new")
}
