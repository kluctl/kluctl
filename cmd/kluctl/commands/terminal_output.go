package commands

import (
	"io"
	"os"

	"github.com/charmbracelet/x/term"
)

func isTerminalOutput(w io.Writer) bool {
	f, ok := w.(interface{ Fd() uintptr })
	return ok && os.Getenv("TERM") != "dumb" && term.IsTerminal(f.Fd())
}

func colorEnabled(w io.Writer, noColor bool) bool {
	return !noColor && os.Getenv("NO_COLOR") == "" && isTerminalOutput(w)
}
