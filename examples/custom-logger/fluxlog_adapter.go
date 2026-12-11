package main

import (
	"fmt"
	"time"

	"github.com/majiddarvishan/fluxlog"
	"github.com/majiddarvishan/neta-go/v2"
	"github.com/rs/zerolog"
)

// fluxlogAdapter lets a *fluxlog.Logger serve as a neta.Logger.
//
// neta calls Logger methods with a constant message and alternating
// key/value pairs (the log/slog convention). fluxlog exposes zerolog-style
// chained events instead, so the adapter turns each pair into a typed
// zerolog field. The same pattern works for zap, zerolog, logrus, etc.
type fluxlogAdapter struct {
	logger *fluxlog.Logger
}

// Compile-time check that the adapter satisfies the library interface.
var _ neta.Logger = fluxlogAdapter{}

func newFluxlogAdapter(logger *fluxlog.Logger) fluxlogAdapter {
	return fluxlogAdapter{logger: logger}
}

func (a fluxlogAdapter) Debug(msg string, args ...any) { emit(a.logger.Debug(), msg, args) }
func (a fluxlogAdapter) Info(msg string, args ...any)  { emit(a.logger.Info(), msg, args) }
func (a fluxlogAdapter) Warn(msg string, args ...any)  { emit(a.logger.Warn(), msg, args) }
func (a fluxlogAdapter) Error(msg string, args ...any) { emit(a.logger.Error(), msg, args) }

// emit adds the key/value pairs to event and writes it. A nil event means the
// level is disabled in fluxlog; zerolog events are nil-safe, but returning
// early also skips the field conversion work.
func emit(event *zerolog.Event, msg string, args []any) {
	if event == nil {
		return
	}
	for i := 0; i < len(args); i += 2 {
		if i+1 == len(args) {
			// Odd argument count: keep the value, like log/slog does.
			event = event.Interface("!BADKEY", args[i])
			break
		}
		key := fmt.Sprint(args[i])
		switch value := args[i+1].(type) {
		case string:
			event = event.Str(key, value)
		case error:
			event = event.AnErr(key, value)
		case time.Duration:
			event = event.Str(key, value.String())
		case bool:
			event = event.Bool(key, value)
		case int:
			event = event.Int(key, value)
		case uint64:
			event = event.Uint64(key, value)
		case fmt.Stringer:
			event = event.Stringer(key, value)
		default:
			event = event.Interface(key, value)
		}
	}
	event.Msg(msg)
}
