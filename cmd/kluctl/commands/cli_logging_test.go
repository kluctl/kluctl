package commands

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	charmlog "charm.land/log/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/go-logr/logr"
	"github.com/kluctl/kluctl/lib/status"
	"github.com/stretchr/testify/require"
)

func TestCLILoggerPlain(t *testing.T) {
	t.Setenv("CLICOLOR_FORCE", "1")
	var out bytes.Buffer
	logger := newCLILogger(&out, false, false)
	logger.Debug("hidden")
	logger.StandardLog(charmlog.StandardLogOptions{ForceLevel: charmlog.WarnLevel}).Print("registry warning")
	logr.FromSlogHandler(logger).Info("connected", "target", "test")
	logKlogRecord(logger, "E0102 12:34:56.000000     42 client.go:5] cannot connect\n")

	require.Equal(t, "WARN  registry warning\nINFO  connected target=test\n"+
		"ERROR E0102 12:34:56.000000     42 client.go:5] cannot connect\n", out.String())
}

func TestCLILoggerWritesAboveLiveStatus(t *testing.T) {
	var out bytes.Buffer
	live := status.NewMultiLineStatusHandler(t.Context(), &out, true, false)
	t.Cleanup(live.Stop)
	line := live.StartStatus(status.LevelPrompt, 1, "continue?")
	live.Flush()

	logger := newCLILogger(live, true, false)
	logger.Warn("registry warning\nmore details")
	line.End(status.EndSuccess)
	live.Stop()

	got := out.String()
	require.Contains(t, got, ansi.CursorPreviousLine(1)+ansi.EraseEntireLine)
	require.Contains(t, ansi.Strip(got), "WARN  registry warning\nmore details\n? continue?\n")
	require.Contains(t, ansi.Strip(got), "✓ continue?\n")
}

func TestCLIStatusRedirected(t *testing.T) {
	out, err := os.CreateTemp(t.TempDir(), "stderr")
	require.NoError(t, err)
	defer out.Close()
	ctx, _ := initStatusHandlerAndPrompts(t.Context(), out, true, false)
	defer status.FromContext(ctx).Stop()

	status.Start(ctx, "working")
	status.Trace(ctx, "details")
	status.Warning(ctx, "\x1b[31mwarning text\x1b[0m")
	status.Error(ctx, "failure")
	_, err = out.Seek(0, io.SeekStart)
	require.NoError(t, err)
	got, err := io.ReadAll(out)
	require.NoError(t, err)
	require.Equal(t, "working\nDEBUG details\nWARN  warning text\nERROR failure\n", string(got))
}

func TestRedirectStderrDrainsAtShutdown(t *testing.T) {
	var lines []string
	previous := os.Stderr
	stop, err := redirectStderr(func(line string) { lines = append(lines, line) })
	require.NoError(t, err)
	long := strings.Repeat("x", 128*1024)
	_, err = io.WriteString(os.Stderr, "progress\rupdated\r\n"+long+"\nfinal line")
	stop()
	require.NoError(t, err)
	require.Same(t, previous, os.Stderr)
	require.Equal(t, []string{"progress", "updated", long, "final line"}, lines)
}
