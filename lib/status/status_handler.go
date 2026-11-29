package status

import (
	"context"
	"io"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
	"github.com/kluctl/kluctl/lib/status/multiline"
)

type MultiLineStatusHandler struct {
	enableColor bool
	trace       bool

	ml multiline.MultiLinePrinter
}

type statusLine struct {
	slh *MultiLineStatusHandler
	l   *multiline.Line

	current  int
	total    int
	message  string
	prefix   string
	finished bool

	mutex sync.Mutex
}

func NewMultiLineStatusHandler(_ context.Context, out io.Writer, enableColor bool, trace bool) *MultiLineStatusHandler {
	sh := &MultiLineStatusHandler{
		enableColor: enableColor,
		trace:       trace,
	}
	sh.ml.Start(out)
	return sh
}

func (s *MultiLineStatusHandler) IsTraceEnabled() bool {
	return s.trace
}

func (s *MultiLineStatusHandler) Flush() {
	s.ml.Flush()
}

func (s *MultiLineStatusHandler) SetTrace(trace bool) {
	s.trace = trace
}

func (s *MultiLineStatusHandler) Stop() {
	s.ml.Stop()
}

func (s *MultiLineStatusHandler) StartStatus(level Level, total int, message string) StatusLine {
	sl := &statusLine{
		slh:     s,
		total:   total,
		message: ansi.Strip(message),
	}
	if level != LevelProgress {
		sl.prefix = s.levelPrefix(level)
	}
	sl.l = s.ml.NewLine(sl.lineFunc)
	return sl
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
	if level == LevelTrace && !s.trace {
		return
	}
	s.print(s.levelPrefix(level) + " " + ansi.Strip(message))
}

// Write prints a formatted log record above the live statuses. Each write is
// a complete record, which may contain multiple lines.
func (s *MultiLineStatusHandler) Write(p []byte) (int, error) {
	if len(p) != 0 {
		s.print(strings.TrimSuffix(string(p), "\n"))
	}
	return len(p), nil
}

func (s *MultiLineStatusHandler) print(message string) {
	s.ml.NewTopLine(func() string { return message })
	s.Flush()
}

func (s *MultiLineStatusHandler) MessageFallback(level Level, message string) {
	// no fallback needed
}

func (sl *statusLine) lineFunc() string {
	sl.mutex.Lock()
	defer sl.mutex.Unlock()

	prefix := sl.prefix
	if prefix == "" {
		prefix = multiline.Spinner()
	}
	return prefix + " " + sl.message
}

func (sl *statusLine) SetTotal(total int) {
	sl.mutex.Lock()
	defer sl.mutex.Unlock()
	sl.total = total
}

func (sl *statusLine) Increment() {
	sl.mutex.Lock()
	defer sl.mutex.Unlock()
	if sl.current < sl.total {
		sl.current++
	}
}

func (sl *statusLine) Update(message string) {
	sl.mutex.Lock()
	defer sl.mutex.Unlock()
	if !sl.finished {
		sl.message = ansi.Strip(message)
	}
}

func (sl *statusLine) end(prefix string) {
	sl.mutex.Lock()
	if sl.finished {
		sl.mutex.Unlock()
		return
	}
	sl.finished = true
	sl.prefix = prefix
	sl.current = sl.total
	sl.mutex.Unlock()

	sl.l.Remove(true)
}

func (sl *statusLine) End(result EndResult) {
	switch result {
	case EndSuccess:
		sl.end(sl.slh.withColor(ansi.Green, "✓"))
	case EndWarning:
		sl.end(sl.slh.withColor(ansi.Yellow, "⚠"))
	case EndError:
		sl.end(sl.slh.withColor(ansi.Red, "✗"))
	}
}
