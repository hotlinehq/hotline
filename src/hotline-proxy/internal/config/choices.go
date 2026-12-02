package config

import (
	"slices"
	"strings"

	"hotline-proxy/internal/tracectx"
	"hotline-proxy/internal/vault"
)

// A choice is a setting with a fixed set of values, the first being the
// default when the config leaves it out. The loader refuses any other
// value. Choices says where the config writes each one, so the feature
// tests can check that some scenario uses every value (Peter, 2026-12-02,
// docs/decisions/setting-values.md).
type choice struct {
	key    string
	values []string
}

// The choices, each a function since the linter allows no global
// variables.
func compressionChoice() choice { return choice{"compression", []string{"gzip", "none"}} }

func h2cChoice() choice { return choice{"h2c", []string{"false", "true"}} }

func temporalityChoice() choice { return choice{"temporality", []string{"cumulative", "delta"}} }

func contentChoice() choice { return choice{"content", []string{"records", "full"}} }

func colorChoice() choice { return choice{"color", []string{"auto", "always", "never"}} }

func protocolChoice() choice { return choice{"protocol", []string{"http", "tcp"}} }

func tlsModeChoice() choice { return choice{"mode", []string{"serve", "sign"}} }

func traceFormatChoice() choice { return choice{"traceFormat", tracectx.Formats()} }

// Choices are the settings with a fixed set of values: by the place the
// config writes each, the values it allows. A place is written as YAML
// keys joined by dots, "[]" after a key for each item of its list, and "*"
// for each entry of a map.
func Choices() map[string][]string {
	return map[string][]string{
		"exporters[].otlp.compression": compressionChoice().values,
		"exporters[].otlp.h2c":         h2cChoice().values,
		"exporters[].file.compression": compressionChoice().values,
		"exporters[].console.color":    colorChoice().values,
		"telemetry.otlp.compression":   compressionChoice().values,
		"telemetry.otlp.h2c":           h2cChoice().values,
		"telemetry.otlp.temporality":   temporalityChoice().values,
		"integrations[].content":       contentChoice().values,
		"integrations[].traceFormat":   traceFormatChoice().values,
		"ledger.signing.hourlyKeyType": vault.HourlyKeyTypes(),
		"listeners.*.protocol":         protocolChoice().values,
		"listeners.*.tls.mode":         tlsModeChoice().values,
		"admin.tls.mode":               tlsModeChoice().values,
		"apis.*.checks[]":              checkNames(),
	}
}

// choose is value, or the default when the config left it out. Any value
// the choice does not allow is a problem, and gives the default.
func (l *loader) choose(label string, c choice, value string) string {
	if value == "" {
		return c.values[0]
	}
	if !slices.Contains(c.values, value) {
		l.problem("%s: %s must be %s", label, c.key, joinWords(c.values, "or"))
		return c.values[0]
	}
	return value
}

// joinWords lists words as a sentence does: "a, b or c".
func joinWords(words []string, last string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + last + " " + words[len(words)-1]
}
