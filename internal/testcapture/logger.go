package testcapture

import (
	"log"
	"log/slog"
)

// SaveLoggerState snapshots both defaults before a test changes either logger.
// Setting a custom slog default also replaces the standard writer and flags.
func SaveLoggerState() func() {
	logger, writer, flags := slog.Default(), log.Writer(), log.Flags()
	return func() {
		slog.SetDefault(logger)
		log.SetOutput(writer)
		log.SetFlags(flags)
	}
}
