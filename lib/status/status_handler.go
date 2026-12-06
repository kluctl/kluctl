package status

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/charmbracelet/x/ansi"
)

type MultiLineStatusHandler struct {
	out         io.Writer
	enableColor bool
	trace       atomic.Bool

	// Serialize state changes, permanent records and writes to the same terminal.
	mu      sync.Mutex
	active  []*statusLine
	live    *inlineProgram
	stopped bool
}

type statusLine struct {
	sh *MultiLineStatusHandler
	liveLine
	finished bool
}

func NewMultiLineStatusHandler(_ context.Context, out io.Writer, enableColor bool, trace bool) *MultiLineStatusHandler {
	sh := &MultiLineStatusHandler{out: out, enableColor: enableColor}
	sh.SetTrace(trace)
	return sh
}

func (s *MultiLineStatusHandler) IsTraceEnabled() bool {
	return s.trace.Load()
}

func (s *MultiLineStatusHandler) SetTrace(trace bool) {
	s.trace.Store(trace)
}

// Flush waits for pending permanent records. The inline view is redrawn by
// Bubble Tea; use WriteTerminal to write on the same terminal while it is active.
func (s *MultiLineStatusHandler) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live != nil && !s.live.flushRecords() {
		s.live = nil
	}
}

func (s *MultiLineStatusHandler) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	s.active = nil
	s.stopLiveView()
}

func (s *MultiLineStatusHandler) StartStatus(level Level, _ int, message string) StatusLine {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return NoopStatusLine{}
	}
	sl := &statusLine{sh: s, liveLine: liveLine{message: ansi.Strip(message)}}
	if level != LevelProgress {
		sl.prefix = s.levelPrefix(level)
	}
	s.active = append(s.active, sl)
	s.refreshLiveView()
	return sl
}

// WriteTerminal temporarily hands over the terminal for a line-oriented write,
// such as command results on stdout. The live view must not redraw over it.
func (s *MultiLineStatusHandler) WriteTerminal(w io.Writer, p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live != nil {
		s.stopLiveView()
		defer s.refreshLiveView()
	}
	return w.Write(p)
}

func (s *MultiLineStatusHandler) refreshLiveView() {
	if len(s.active) == 0 {
		s.stopLiveView()
		return
	}
	// The model owns the snapshot and never calls back into the handler.
	frame := make(liveFrame, len(s.active))
	for i, line := range s.active {
		frame[i] = line.liveLine
	}
	if s.live != nil {
		s.live.Send(frame)
	} else {
		s.live = startInlineProgram(s.out, s.enableColor, frame)
	}
}

func (s *MultiLineStatusHandler) stopLiveView() {
	if s.live != nil {
		s.live.stop()
		s.live = nil
	}
}

func (s *MultiLineStatusHandler) withColor(c ansi.BasicColor, text string) string {
	if !s.enableColor {
		return text
	}
	return ansi.NewStyle().ForegroundColor(c).Styled(text)
}

func (s *MultiLineStatusHandler) levelPrefix(level Level) string {
	switch level {
	case LevelTrace, LevelInfo:
		return s.withColor(ansi.Green, "ⓘ")
	case LevelWarning:
		return s.withColor(ansi.Yellow, "⚠")
	case LevelError:
		return s.withColor(ansi.Red, "✗")
	case LevelPrompt:
		return s.withColor(ansi.Yellow, "?")
	default:
		return s.withColor(ansi.Yellow, "¿")
	}
}

func (s *MultiLineStatusHandler) Message(level Level, message string) {
	if level == LevelTrace && !s.IsTraceEnabled() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.printRecord(s.levelPrefix(level) + " " + ansi.Strip(message))
}

// Write prints a formatted log record above the live statuses. Each write is
// a complete record, which may contain multiple lines.
func (s *MultiLineStatusHandler) Write(p []byte) (int, error) {
	if len(p) != 0 {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.printRecord(strings.TrimSuffix(string(p), "\n"))
	}
	return len(p), nil
}

func (s *MultiLineStatusHandler) printRecord(message string) {
	if s.live != nil {
		select {
		case <-s.live.done:
			s.live = nil
		default:
			s.live.Println(inlineText.Replace(message))
			return
		}
	}
	_, _ = fmt.Fprintln(s.out, message)
}

func (s *MultiLineStatusHandler) MessageFallback(level Level, message string) {
	// no fallback needed
}

// The live view shows spinners, not numeric progress bars.
func (sl *statusLine) SetTotal(int) {}
func (sl *statusLine) Increment()   {}

func (sl *statusLine) Update(message string) {
	s := sl.sh
	s.mu.Lock()
	defer s.mu.Unlock()
	if !sl.finished && !s.stopped {
		if message := ansi.Strip(message); message != sl.message {
			sl.message = message
			s.refreshLiveView()
		}
	}
}

func (sl *statusLine) End(result EndResult) {
	s := sl.sh
	s.mu.Lock()
	defer s.mu.Unlock()
	if sl.finished || s.stopped {
		return
	}
	var prefix string
	switch result {
	case EndSuccess:
		prefix = s.withColor(ansi.Green, "✓")
	case EndWarning:
		prefix = s.withColor(ansi.Yellow, "⚠")
	case EndError:
		prefix = s.withColor(ansi.Red, "✗")
	default:
		return
	}
	sl.finished = true
	s.active = slices.DeleteFunc(s.active, func(line *statusLine) bool { return line == sl })
	s.refreshLiveView()
	s.printRecord(prefix + " " + sl.message)
}
