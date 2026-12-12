package common

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/majiddarvishan/fluxlog"
	"github.com/majiddarvishan/goconfig"
	"github.com/majiddarvishan/neta-go"
	"github.com/rs/zerolog"
)

// LoggerConfig is the "logger" config section.
type LoggerConfig struct {
	Kind    string // fluxlog, slog or none
	Level   string // debug, info, warn, error
	Format  string // console or json
	File    string // optional log file (fluxlog only)
	Library bool   // also hand the logger to neta-go
}

// ReadLoggerConfig reads the "logger" section; missing values get defaults.
func ReadLoggerConfig(n *goconfig.Node) LoggerConfig {
	return LoggerConfig{
		Kind:    Str(n, "kind", "fluxlog"),
		Level:   Str(n, "level", "info"),
		Format:  Str(n, "format", "console"),
		File:    Str(n, "file", ""),
		Library: Bool(n, "library", true),
	}
}

// Logger is what the programs log through. It is the neta.Logger interface,
// so the same value can be handed to the library.
type Logger = neta.Logger

type discard struct{}

func (discard) Debug(string, ...any) {}
func (discard) Info(string, ...any)  {}
func (discard) Warn(string, ...any)  {}
func (discard) Error(string, ...any) {}

// BuildLogger builds the application logger and a close function. The second
// result is the logger for neta-go: nil (library default: silent) unless
// cfg.Library is set.
func BuildLogger(cfg LoggerConfig, service string) (app Logger, library neta.Logger, closeFn func(), err error) {
	switch cfg.Kind {
	case "none":
		return discard{}, nil, func() {}, nil
	case "slog":
		var level slog.Level
		if err := level.UnmarshalText([]byte(cfg.Level)); err != nil {
			return nil, nil, nil, fmt.Errorf("logger.level: %w", err)
		}
		options := &slog.HandlerOptions{Level: level}
		var handler slog.Handler = slog.NewTextHandler(os.Stdout, options)
		if cfg.Format == "json" {
			handler = slog.NewJSONHandler(os.Stdout, options)
		}
		logger := slog.New(handler).With("service", service)
		return logger, libraryLogger(cfg, logger), func() {}, nil
	case "fluxlog":
		config := fluxlog.DefaultConfig()
		config.Service = service
		config.Level = fluxlog.Level(cfg.Level)
		if cfg.Format == "json" {
			config.Console.Format = fluxlog.JSONFormat
		}
		if cfg.File != "" {
			config.File = &fluxlog.FileConfig{Path: cfg.File, Format: fluxlog.JSONFormat, MaxSizeMB: 100, MaxBackups: 3}
		}
		logger, err := fluxlog.New(config)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("fluxlog: %w", err)
		}
		adapter := fluxlogAdapter{logger: logger}
		return adapter, libraryLogger(cfg, adapter), func() { _ = logger.Close() }, nil
	default:
		return nil, nil, nil, fmt.Errorf("logger.kind %q: want fluxlog, slog or none", cfg.Kind)
	}
}

func libraryLogger(cfg LoggerConfig, l neta.Logger) neta.Logger {
	if !cfg.Library {
		return nil
	}
	return l
}

// fluxlogAdapter lets a *fluxlog.Logger serve as a neta.Logger: neta passes a
// constant message plus alternating key/value pairs (the log/slog convention).
type fluxlogAdapter struct{ logger *fluxlog.Logger }

var _ neta.Logger = fluxlogAdapter{}

func (a fluxlogAdapter) Debug(msg string, args ...any) { emit(a.logger.Debug(), msg, args) }
func (a fluxlogAdapter) Info(msg string, args ...any)  { emit(a.logger.Info(), msg, args) }
func (a fluxlogAdapter) Warn(msg string, args ...any)  { emit(a.logger.Warn(), msg, args) }
func (a fluxlogAdapter) Error(msg string, args ...any) { emit(a.logger.Error(), msg, args) }

func emit(event *zerolog.Event, msg string, args []any) {
	if event == nil { // level disabled: skip the field work
		return
	}
	for i := 0; i < len(args); i += 2 {
		if i+1 == len(args) {
			event = event.Interface("!BADKEY", args[i])
			break
		}
		key := fmt.Sprint(args[i])
		switch v := args[i+1].(type) {
		case string:
			event = event.Str(key, v)
		case error:
			event = event.AnErr(key, v)
		case time.Duration:
			event = event.Str(key, v.String())
		case int:
			event = event.Int(key, v)
		case uint64:
			event = event.Uint64(key, v)
		case float64:
			event = event.Float64(key, v)
		case bool:
			event = event.Bool(key, v)
		case fmt.Stringer:
			event = event.Stringer(key, v)
		default:
			event = event.Interface(key, v)
		}
	}
	event.Msg(msg)
}

// Output is where console command results go (stdout).
var Output io.Writer = os.Stdout
