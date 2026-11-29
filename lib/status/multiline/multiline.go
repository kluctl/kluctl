package multiline

import (
	"io"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

type MultiLinePrinter struct {
	topLines []*Line
	lines    []*Line

	w         io.Writer
	size      func() (width, height int)
	prevFrame string
	prevWidth int
	stopped   bool

	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
	mutex    sync.Mutex
}

type LineFunc func() string

type Line struct {
	ml *MultiLinePrinter
	s  LineFunc
}

func (ml *MultiLinePrinter) Start(w io.Writer) {
	ml.w = w
	ml.size = func() (int, int) {
		if f, ok := w.(interface{ Fd() uintptr }); ok {
			if width, height, err := term.GetSize(f.Fd()); err == nil && width > 0 && height > 0 {
				return width, height
			}
		}
		return 80, 24
	}
	ml.stop = make(chan struct{})
	ml.done = make(chan struct{})

	go ml.loop()
}

func (ml *MultiLinePrinter) Stop() {
	ml.stopOnce.Do(func() { close(ml.stop) })
	<-ml.done
}

func (ml *MultiLinePrinter) loop() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	defer close(ml.done)

	for {
		select {
		case <-ticker.C:
			ml.Flush()
		case <-ml.stop:
			ml.mutex.Lock()
			ml.stopped = true
			ml.flush()
			ml.lines = nil
			ml.mutex.Unlock()
			return
		}
	}
}

func (ml *MultiLinePrinter) Flush() {
	ml.mutex.Lock()
	defer ml.mutex.Unlock()
	ml.flush()
}

var liveText = strings.NewReplacer("\r", "", "\t", "    ")

// flush redraws the live frame below any new permanent lines in one write.
// The caller must hold ml.mutex.
func (ml *MultiLinePrinter) flush() {
	if len(ml.topLines) == 0 && len(ml.lines) == 0 && ml.prevFrame == "" {
		return
	}

	width, height := ml.size()
	maxRows := height - 1 // One row is reserved for the cursor below the frame.
	frame := ""
	if !ml.stopped && len(ml.lines) > 0 && width > 1 && maxRows > 0 {
		var rows []string
		for _, l := range ml.lines {
			wrap := ansi.Hardwrap(liveText.Replace(l.s()), width, true)
			rows = append(rows, strings.Split(wrap, "\n")...)
		}
		// Keep the most recent tasks (including prompts) visible on small screens.
		frame = strings.Join(rows[max(0, len(rows)-maxRows):], "\n")
	}
	if len(ml.topLines) == 0 && frame == ml.prevFrame && width == ml.prevWidth {
		return
	}

	var out strings.Builder
	if ml.prevFrame != "" {
		prev := ml.prevFrame
		if width < ml.prevWidth {
			// The terminal may have reflowed the previous frame on resize.
			prev = ansi.Hardwrap(prev, width, true)
		}
		rows := min(maxRows, strings.Count(prev, "\n")+1)
		out.WriteString(strings.Repeat(ansi.CursorPreviousLine(1)+ansi.EraseEntireLine, rows))
	}
	for _, l := range ml.topLines {
		out.WriteString(l.s())
		out.WriteByte('\n')
	}
	ml.topLines = nil
	ml.prevFrame, ml.prevWidth = frame, width
	if frame != "" {
		out.WriteString(frame)
		out.WriteByte('\n')
	}
	if out.Len() != 0 {
		_, _ = io.WriteString(ml.w, out.String())
	}
}

func (ml *MultiLinePrinter) NewTopLine(s LineFunc) {
	ml.mutex.Lock()
	defer ml.mutex.Unlock()

	l := &Line{
		ml: ml,
		s:  s,
	}
	ml.topLines = append(ml.topLines, l)
}

func (ml *MultiLinePrinter) NewLine(s LineFunc) *Line {
	ml.mutex.Lock()
	defer ml.mutex.Unlock()

	l := &Line{
		ml: ml,
		s:  s,
	}
	ml.lines = append(ml.lines, l)

	return l
}

func (l *Line) Remove(pushToTop bool) {
	l.ml.mutex.Lock()
	defer l.ml.mutex.Unlock()

	for i, l2 := range l.ml.lines {
		if l2 == l {
			l.ml.lines = append(l.ml.lines[:i], l.ml.lines[i+1:]...)

			if pushToTop {
				l.ml.topLines = append(l.ml.topLines, l)
			}
			break
		}
	}
}
