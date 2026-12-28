package logger

import (
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
)

var log *slog.Logger

func init() {
	initLogger()
}

func initLogger() {
	log = newLogger(os.Stderr, os.Getenv("DEBUG"))
}

func resolveLogLevel(debugEnv string) slog.Level {
	enabled, err := strconv.ParseBool(strings.TrimSpace(debugEnv))
	if err == nil && enabled {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

func newLogger(w io.Writer, debugEnv string) *slog.Logger {
	opts := &slog.HandlerOptions{
		Level: resolveLogLevel(debugEnv),
	}
	handler := slog.NewTextHandler(w, opts)
	return slog.New(handler)
}

// Info logs at info level.
func Info(msg string, args ...any) {
	log.Info(msg, args...)
}

// Error logs at error level.
func Error(msg string, args ...any) {
	log.Error(msg, args...)
}

// Debug logs at debug level.
func Debug(msg string, args ...any) {
	log.Debug(msg, args...)
}

// Warn logs at warn level.
func Warn(msg string, args ...any) {
	log.Warn(msg, args...)
}
