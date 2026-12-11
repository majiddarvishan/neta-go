package neta

import (
	"log/slog"
	"reflect"
)

// Logger is the structured logging sink used by the library for connection
// lifecycle events. Each method receives a constant message and alternating
// key/value pairs (keys are strings), exactly like the methods of the same
// name on *slog.Logger, which satisfies Logger without an adapter.
//
// Any other logging library (zap, zerolog, fluxlog, ...) can be plugged in
// with a small adapter type implementing these four methods; see
// examples/custom-logger. Methods are called on library goroutines,
// possibly concurrently, and must not block.
//
// The library currently logs at Info, Warn and Error; Debug is reserved for
// future, more verbose events.
type Logger interface {
	Debug(msg string, args ...any)
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
	Error(msg string, args ...any)
}

// Compile-time proof that the standard library logger is accepted directly.
var _ Logger = (*slog.Logger)(nil)

// normalizeLogger maps both an untyped nil and a typed nil pointer (for
// example a nil *slog.Logger stored in a variable) to a nil Logger, so the
// library treats "no logger" uniformly and never calls a method on a nil
// receiver.
func normalizeLogger(logger Logger) Logger {
	if logger == nil {
		return nil
	}
	if value := reflect.ValueOf(logger); value.Kind() == reflect.Pointer && value.IsNil() {
		return nil
	}
	return logger
}
