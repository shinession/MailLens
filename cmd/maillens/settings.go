package main

import (
	"log/slog"
	"strings"

	"maillens/internal/config"
)

// unknownWhy is said with the keys of the config file that this version does not know (config.Config.Unknown).
const unknownWhy = "settings not known to this version, ignored (misspelt, or of a newer version)"

// unknownLine is the detail of the row of "maillens check" about those keys; "" when there are none. They do not make
// the check fail: the file of a newer version must still start this one.
func unknownLine(cfg *config.Config) string {
	if len(cfg.Unknown) == 0 {
		return ""
	}
	return unknownWhy + ": " + strings.Join(cfg.Unknown, ", ")
}

// checkConfig loads the configuration for "maillens check" and gives its rows: FAILED when it does not load, else ok
// with the file, and a WARN row with the keys this version does not know, which are a warning and not a failure.
func checkConfig(path string, row func(label, status, detail string)) (*config.Config, bool) {
	cfg, err := loadConfig(path)
	if err != nil {
		row("configuration", "FAILED", err.Error())
		return nil, false
	}
	row("configuration", "ok", cfg.Path)
	if line := unknownLine(cfg); line != "" {
		row("configuration", "WARN", line)
	}
	return cfg, true
}

// warnUnknown names those keys in a warning of the log of a command.
func warnUnknown(log *slog.Logger, cfg *config.Config) {
	if len(cfg.Unknown) > 0 {
		log.Warn(unknownWhy, "keys", strings.Join(cfg.Unknown, ", "), "file", cfg.Path)
	}
}
