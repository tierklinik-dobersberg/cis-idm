package logging

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"":        slog.LevelInfo,
		"trace":   slog.LevelDebug,
		"debug":   slog.LevelDebug,
		"DEBUG":   slog.LevelDebug,
		" info ":  slog.LevelInfo,
		"warn":    slog.LevelWarn,
		"warning": slog.LevelWarn,
		"error":   slog.LevelError,
		"fatal":   slog.LevelError,
		"panic":   slog.LevelError,
	}

	for in, expected := range cases {
		lvl, err := ParseLevel(in)
		require.NoError(t, err, in)
		require.Equal(t, expected, lvl, in)
	}

	_, err := ParseLevel("verbose")
	require.Error(t, err)
}

func TestNewRespectsLevel(t *testing.T) {
	var buf bytes.Buffer

	l := New(&buf, slog.LevelDebug)
	l.Debug("debug message")
	require.Contains(t, buf.String(), "debug message")

	buf.Reset()

	l = New(&buf, slog.LevelWarn)
	l.Info("info message")
	l.Warn("warn message")
	require.NotContains(t, buf.String(), "info message")
	require.Contains(t, buf.String(), "warn message")
}
