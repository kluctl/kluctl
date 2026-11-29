package status

import (
	"io"
	"runtime"
	"strings"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

var inlineText = strings.NewReplacer("\r", "", "\t", "    ")

type liveLine struct{ prefix, message string }
type liveFrame []liveLine
type recordsFlushed chan struct{}

type inlineProgram struct {
	*tea.Program
	done chan struct{}
}

func startInlineProgram(out io.Writer, color bool, frame liveFrame) *inlineProgram {
	m := &inlineView{
		frame: frame, spinner: spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		width: 80, height: 24,
	}
	if f, ok := out.(term.File); ok {
		if w, h, err := term.GetSize(f.Fd()); err == nil && w > 0 && h > 0 {
			m.width, m.height = w, h
		}
		if runtime.GOOS == "windows" {
			// Bubble Tea listens for SIGWINCH on Unix. On Windows, poll while
			// animating so resizing also works without an input reader.
			m.console = f
		}
	}
	profile := colorprofile.NoTTY
	if color {
		profile = colorprofile.ANSI
	}
	p := &inlineProgram{
		Program: tea.NewProgram(m,
			tea.WithOutput(out), tea.WithInput(nil), tea.WithoutSignalHandler(),
			tea.WithColorProfile(profile), tea.WithWindowSize(m.width, m.height),
		),
		done: make(chan struct{}),
	}
	go func() {
		defer close(p.done)
		_, _ = p.Run()
	}()
	if !p.flushRecords() {
		// The program failed to initialize; permanent records can still go
		// straight to the writer.
		return nil
	}
	return p
}

func (p *inlineProgram) flushRecords() bool {
	// Println is handled in the event loop before it accepts the next message.
	// Wait until all earlier log records have actually reached the writer.
	ack := make(recordsFlushed)
	p.Send(ack)
	select {
	case <-ack:
		return true
	case <-p.done:
		return false
	}
}

func (p *inlineProgram) stop() {
	// Queue an empty final view so Quit removes transient status lines, and
	// wait for all of Bubble Tea's terminal writes before handing it back.
	p.Send(liveFrame(nil))
	p.Send(tea.Quit())
	<-p.done
}

type inlineView struct {
	frame         liveFrame
	spinner       spinner.Model
	width, height int
	console       term.File
}

func (m *inlineView) Init() tea.Cmd { return m.spinner.Tick }

func (m *inlineView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case liveFrame:
		m.frame = msg
	case recordsFlushed:
		close(msg)
	case spinner.TickMsg:
		var next tea.Cmd
		m.spinner, next = m.spinner.Update(msg)
		if m.console != nil {
			if w, h, err := term.GetSize(m.console.Fd()); err == nil && w > 0 && h > 0 && (w != m.width || h != m.height) {
				return m, tea.Batch(next, func() tea.Msg { return tea.WindowSizeMsg{Width: w, Height: h} })
			}
		}
		return m, next
	}
	return m, nil
}

func (m *inlineView) View() tea.View {
	var rows []string
	if m.width > 1 && m.height > 1 {
		spin := m.spinner.View()
		for _, line := range m.frame {
			prefix := line.prefix
			if prefix == "" {
				prefix = spin
			}
			text := inlineText.Replace(prefix + " " + line.message)
			rows = append(rows, strings.Split(ansi.HardwrapWc(text, m.width, true), "\n")...)
		}
		// Keep the latest tasks (including prompts) visible on short terminals.
		rows = rows[max(0, len(rows)-(m.height-1)):]
	}
	view := tea.NewView(strings.Join(rows, "\n"))
	if len(rows) > 0 {
		view.Content += "\n" // Reserve a row below the status block for the cursor.
	}
	view.DisableBracketedPasteMode = true
	// Keep the cursor visible: this renderer must not take over signal handling
	// or leave the shell with a hidden cursor if the command is interrupted.
	view.Cursor = tea.NewCursor(0, len(rows))
	return view
}
