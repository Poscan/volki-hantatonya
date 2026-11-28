// Package logger — настройка zerolog.
package logger

import (
	"io"
	"os"
	"time"

	"github.com/rs/zerolog"
)

// Config — уровень и формат логов.
type Config struct {
	// Level — trace / debug / info / warn / error
	Level string `yaml:"level"`
	// Format — console (человекочитаемый) или json
	Format string `yaml:"format"`
}

// New — логгер сервиса name.
func New(cfg Config, name string) *zerolog.Logger {
	level, err := zerolog.ParseLevel(cfg.Level)
	if err != nil || cfg.Level == "" {
		level = zerolog.InfoLevel
	}

	var out io.Writer = os.Stdout
	if cfg.Format == "console" {
		out = zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: time.TimeOnly}
	}

	l := zerolog.New(out).
		Level(level).
		With().
		Timestamp().
		Str("service", name).
		Logger()

	return &l
}
