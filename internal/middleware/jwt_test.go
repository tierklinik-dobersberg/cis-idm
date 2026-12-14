package middleware

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tierklinik-dobersberg/apis/pkg/log"
	"github.com/tierklinik-dobersberg/cis-idm/internal/config"
)

func serveWithLogger(t *testing.T, req *http.Request) (string, bool) {
	t.Helper()

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	req = req.WithContext(log.WithLogger(req.Context(), logger))

	cfg := config.Config{
		JWT: &config.JWT{Secret: "test-secret"},
	}

	called := false
	handler := NewJWTMiddleware(cfg, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}), nil)

	handler.ServeHTTP(httptest.NewRecorder(), req)

	return buf.String(), called
}

func TestJWTMiddlewareNoTokenIsNotAnError(t *testing.T) {
	out, called := serveWithLogger(t, httptest.NewRequest(http.MethodGet, "/", nil))

	require.True(t, called)
	require.NotContains(t, out, "level=ERROR")
	require.Contains(t, out, "no claims found, request is unauthenticated")
}

func TestJWTMiddlewareInvalidTokenIsLogged(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer not-a-valid-jwt")

	out, called := serveWithLogger(t, req)

	require.True(t, called)
	require.Contains(t, out, "level=ERROR")
	require.Contains(t, out, "failed to authenticate request")
}
