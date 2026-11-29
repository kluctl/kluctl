package multiline

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestFlushWrapsStatusAndKeepsPermanentLines(t *testing.T) {
	var out strings.Builder
	p := MultiLinePrinter{w: &out, size: func() (int, int) { return 6, 10 }}
	text := ansi.NewStyle().ForegroundColor(ansi.Green).Styled("漢字界🙂!")
	l := p.NewLine(func() string { return text })

	p.Flush()
	if got, want := ansi.Strip(out.String()), "漢字界\n🙂!\n"; got != want {
		t.Fatalf("first frame = %q, want %q", got, want)
	}

	out.Reset()
	p.Flush()
	if out.Len() != 0 {
		t.Fatalf("unchanged frame wrote %q", out.String())
	}

	p.NewTopLine(func() string { return "warning: a long permanent message" })
	p.Flush()
	clear := ansi.CursorPreviousLine(1) + ansi.EraseEntireLine
	if got := out.String(); !strings.HasPrefix(got, clear+clear+"warning: a long permanent message\n") {
		t.Fatalf("warning not printed above the live frame: %q", got)
	}

	out.Reset()
	l.Remove(true)
	p.Flush()
	if got, want := out.String(), clear+clear+text+"\n"; got != want {
		t.Fatalf("final frame = %q, want %q", got, want)
	}
}

func TestFlushAfterResize(t *testing.T) {
	var out strings.Builder
	width := 6
	p := MultiLinePrinter{w: &out, size: func() (int, int) { return width, 4 }}
	p.NewLine(func() string { return "abcdefghi" })
	p.NewLine(func() string { return "new task" })
	p.Flush()

	out.Reset()
	width = 4
	p.Flush()
	// A frame may only clear or fill the rows available above the cursor.
	clear := ansi.CursorPreviousLine(1) + ansi.EraseEntireLine
	if got, want := out.String(), strings.Repeat(clear, 3)+"i\nnew \ntask\n"; got != want {
		t.Fatalf("resized frame = %q, want %q", got, want)
	}
}

func TestStopErasesLiveFrameAndFlushesCompletedLines(t *testing.T) {
	var out strings.Builder
	var p MultiLinePrinter
	p.Start(&out)
	defer p.Stop()
	p.NewLine(func() string { return "in progress" })
	p.Flush()
	completed := p.NewLine(func() string { return "completed" })
	completed.Remove(true)
	p.Stop()

	clear := ansi.CursorPreviousLine(1) + ansi.EraseEntireLine
	got := out.String()
	if !strings.HasPrefix(got, "in progress\n") || !strings.Contains(got, clear) ||
		strings.Count(got, "completed\n") != 1 || strings.HasSuffix(got, "in progress\n") {
		t.Fatalf("did not clear the frame and flush completion on stop: %q", got)
	}
}
