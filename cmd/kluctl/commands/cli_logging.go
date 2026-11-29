package commands

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	charmlog "charm.land/log/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/go-logr/logr"
	containerlogs "github.com/google/go-containerregistry/pkg/logs"
	"github.com/kluctl/kluctl/lib/status"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
)

func newCLILogger(out io.Writer, color, debug bool) *charmlog.Logger {
	level := charmlog.InfoLevel
	if debug {
		level = charmlog.DebugLevel
	}
	logger := charmlog.NewWithOptions(out, charmlog.Options{Level: level})
	profile := colorprofile.NoTTY
	if color {
		profile = colorprofile.ANSI
	}
	logger.SetColorProfile(profile)
	return logger
}

func redirectLogsAndStderr(logger *charmlog.Logger) (func(), error) {
	stop, err := redirectStderr(func(line string) { logger.Print(ansi.Strip(line)) })
	if err != nil {
		return nil, err
	}

	log.SetFlags(0)
	log.SetOutput(logger.StandardLog(charmlog.StandardLogOptions{ForceLevel: charmlog.InfoLevel}).Writer())
	containerlogs.Warn.SetFlags(0)
	containerlogs.Warn.SetOutput(logger.StandardLog(charmlog.StandardLogOptions{ForceLevel: charmlog.WarnLevel}).Writer())

	sink := logr.FromSlogHandler(logger)
	klog.SetLoggerWithOptions(sink, klog.ContextualLogger(true), klog.WriteKlogBuffer(func(p []byte) {
		logKlogRecord(logger, string(p))
	}))
	ctrl.SetLogger(sink)
	return stop, nil
}

func logKlogRecord(logger *charmlog.Logger, record string) {
	// Keep the caller and timestamp in legacy klog records. The first byte of
	// their Lmmdd header carries the severity that logr cannot represent.
	level := charmlog.InfoLevel
	if len(record) > 5 && record[5] == ' ' {
		switch record[0] {
		case 'W':
			level = charmlog.WarnLevel
		case 'E', 'F':
			level = charmlog.ErrorLevel
		}
	}
	logger.Log(level, strings.TrimSuffix(record, "\n"))
}

func redirectStderr(logLine func(string)) (func(), error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("failed to redirect stderr: %w", err)
	}
	previous := os.Stderr
	os.Stderr = w
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer r.Close()
		_ = status.ReadLines(r, logLine)
	}()
	return func() {
		os.Stderr = previous
		_ = w.Close()
		// Usually EOF arrives right away. Don't hang on exit if a subprocess
		// still holds a copy of the pipe's write end.
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}, nil
}
