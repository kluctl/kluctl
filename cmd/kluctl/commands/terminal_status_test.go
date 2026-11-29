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

	_, err = io.WriteString(tty, "previous output\n")
	require.NoError(t, err)
	ctx, logger := initStatusHandlerAndPrompts(t.Context(), tty, false, false)
	handler := status.FromContext(ctx)
	t.Cleanup(handler.Stop)
	ctx = WithStdStreams(ctx, tty, tty)

	a := status.Start(ctx, "task A working")
	b := status.Start(ctx, "task B working")
	logger.Warn("registry warning\nadditional details")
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
	require.True(t, strings.HasPrefix(visible, "previous output\nWARN  registry warning\nadditional details\n"), visible)
	require.Contains(t, ansi.Strip(raw), "task A working")
	require.Contains(t, ansi.Strip(raw), "task B working")
	require.NotContains(t, visible, "working")
	for _, completed := range []string{"✓ task A done", "✓ task B done"} {
		require.Equal(t, 1, strings.Count(visible, completed), visible)
		require.Less(t, strings.Index(visible, completed), strings.Index(visible, "Diff for object"), visible)
	}
	require.Contains(t, visible, "data.config\n    -old\n    +new")
}
