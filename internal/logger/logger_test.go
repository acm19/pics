package logger

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
)

func TestResolveLogLevel(t *testing.T) {
	tests := []struct {
		name     string
		debugEnv string
		want     slog.Level
	}{
		{name: "empty defaults to info", debugEnv: "", want: slog.LevelInfo},
		{name: "false stays info", debugEnv: "false", want: slog.LevelInfo},
		{name: "zero stays info", debugEnv: "0", want: slog.LevelInfo},
		{name: "FALSE stays info", debugEnv: "FALSE", want: slog.LevelInfo},
		{name: "f stays info", debugEnv: "f", want: slog.LevelInfo},
		{name: "invalid value stays info", debugEnv: "yes", want: slog.LevelInfo},
		{name: "whitespace stays info", debugEnv: "   ", want: slog.LevelInfo},
		{name: "true enables debug", debugEnv: "true", want: slog.LevelDebug},
		{name: "one enables debug", debugEnv: "1", want: slog.LevelDebug},
		{name: "TRUE enables debug", debugEnv: "TRUE", want: slog.LevelDebug},
		{name: "t enables debug", debugEnv: "t", want: slog.LevelDebug},
		{name: "trimmed true enables debug", debugEnv: " true ", want: slog.LevelDebug},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveLogLevel(tt.debugEnv)
			if got != tt.want {
				t.Errorf("resolveLogLevel(%q) = %v, want %v", tt.debugEnv, got, tt.want)
			}
		})
	}
}

func TestNewLoggerFiltering(t *testing.T) {
	t.Run("debug disabled for DEBUG=false", func(t *testing.T) {
		var buf bytes.Buffer
		l := newLogger(&buf, "false")

		l.Debug("hidden debug message")
		l.Info("visible info message")
		l.Warn("visible warn message")
		l.Error("visible error message")

		out := buf.String()
		if strings.Contains(out, "hidden debug message") {
			t.Errorf("expected debug message to be suppressed, got: %s", out)
		}
		for _, expected := range []string{"visible info message", "visible warn message", "visible error message"} {
			if !strings.Contains(out, expected) {
				t.Errorf("expected output to contain %q, got: %s", expected, out)
			}
		}
	})

	t.Run("debug disabled for DEBUG=0", func(t *testing.T) {
		var buf bytes.Buffer
		l := newLogger(&buf, "0")

		l.Debug("hidden debug message")
		l.Info("visible info message")

		out := buf.String()
		if strings.Contains(out, "hidden debug message") {
			t.Errorf("expected debug message to be suppressed for DEBUG=0, got: %s", out)
		}
		if !strings.Contains(out, "visible info message") {
			t.Errorf("expected info message in output, got: %s", out)
		}
	})

	t.Run("debug enabled for DEBUG=true", func(t *testing.T) {
		var buf bytes.Buffer
		l := newLogger(&buf, "true")

		l.Debug("visible debug message", "key", "value")

		out := buf.String()
		if !strings.Contains(out, "visible debug message") {
			t.Errorf("expected debug message in output, got: %s", out)
		}
		if !strings.Contains(out, "key=value") {
			t.Errorf("expected structured field in output, got: %s", out)
		}
	})
}

func TestPackageLoggerWritesToStderr(t *testing.T) {
	origStderr := os.Stderr
	origStdout := os.Stdout
	origLog := log

	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create stderr pipe: %v", err)
	}
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create stdout pipe: %v", err)
	}

	os.Stderr = wErr
	os.Stdout = wOut
	t.Cleanup(func() {
		os.Stderr = origStderr
		os.Stdout = origStdout
		log = origLog
	})

	t.Setenv("DEBUG", "1")
	initLogger()

	Debug("debug stderr check")
	Info("info stderr check")
	Warn("warn stderr check")
	Error("error stderr check")

	if err := wErr.Close(); err != nil {
		t.Fatalf("failed to close stderr write pipe: %v", err)
	}
	if err := wOut.Close(); err != nil {
		t.Fatalf("failed to close stdout write pipe: %v", err)
	}

	stderrBytes, err := io.ReadAll(rErr)
	if err != nil {
		t.Fatalf("failed to read stderr pipe: %v", err)
	}
	stdoutBytes, err := io.ReadAll(rOut)
	if err != nil {
		t.Fatalf("failed to read stdout pipe: %v", err)
	}

	if len(stdoutBytes) != 0 {
		t.Errorf("expected no log output on stdout, got: %s", string(stdoutBytes))
	}

	stderrOut := string(stderrBytes)
	for _, msg := range []string{"debug stderr check", "info stderr check", "warn stderr check", "error stderr check"} {
		if !strings.Contains(stderrOut, msg) {
			t.Errorf("expected stderr output to contain %q, got: %s", msg, stderrOut)
		}
	}
}
