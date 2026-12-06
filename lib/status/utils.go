package status

import (
	"bufio"
	"errors"
	"io"
	"strings"
)

type LineRedirector struct {
	io.WriteCloser
	done chan struct{}
}

func (lr *LineRedirector) Done() <-chan struct{} {
	return lr.done
}

func NewLineRedirector(cb func(line string)) *LineRedirector {
	r, w := io.Pipe()
	done := make(chan struct{})

	go func() {
		defer close(done)
		defer r.Close()
		_ = ReadLines(r, cb)
	}()

	return &LineRedirector{w, done}
}

// ReadLines forwards non-empty lines, including carriage-return delimited
// progress updates and a final unterminated line, without a line length limit.
func ReadLines(r io.Reader, cb func(line string)) error {
	br := bufio.NewReader(carriageReturnReader{r})
	for {
		line, err := br.ReadString('\n')
		if line := strings.TrimSuffix(line, "\n"); line != "" {
			cb(line)
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type carriageReturnReader struct{ io.Reader }

func (r carriageReturnReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	for i := range p[:n] {
		if p[i] == '\r' {
			p[i] = '\n'
		}
	}
	return n, err
}
