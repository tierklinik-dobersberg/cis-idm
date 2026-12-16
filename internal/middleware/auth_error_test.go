package middleware

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bufbuild/connect-go"
	"github.com/stretchr/testify/require"
	"github.com/tierklinik-dobersberg/cis-idm/internal/config"
	"github.com/tierklinik-dobersberg/cis-idm/internal/repo"
)

func TestUnauthenticatedErrorReportsReason(t *testing.T) {
	ctx := context.Background()
	ds := newTestRepo(t)

	_, err := ds.CreateUser(ctx, repo.CreateUserParams{
		ID:       "user-1",
		Username: "alice",
	})
	require.NoError(t, err)

	require.NoError(t, ds.CreateAPIToken(ctx, repo.CreateAPITokenParams{
		ID:        "expired",
		Token:     APITokenPrefix + "expired",
		Name:      "expired",
		UserID:    "user-1",
		ExpiresAt: sql.NullTime{Valid: true, Time: time.Now().Add(-time.Hour)},
	}))

	cfg := config.Config{JWT: &config.JWT{Secret: "test-secret"}}

	// errorFor sends a request through the JWT middleware and returns the
	// error a method that requires authentication would report.
	errorFor := func(authorization string) *connect.Error {
		var reported *connect.Error

		handler := NewJWTMiddleware(cfg, ds, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Nil(t, ClaimsFromContext(r.Context()))
			reported = unauthenticatedError(r.Context())
		}), nil)

		req := httptest.NewRequest(http.MethodPost, "/tkd.idm.v1.UserService/ListUsers", nil)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}

		handler.ServeHTTP(httptest.NewRecorder(), req)

		require.NotNil(t, reported)
		require.Equal(t, connect.CodeUnauthenticated, reported.Code())

		return reported
	}

	require.Equal(t, "no access token provided", errorFor("").Message())
	require.ErrorIs(t, errorFor("Bearer "+APITokenPrefix+"unknown"), ErrInvalidAPIToken)
	require.ErrorIs(t, errorFor("Bearer "+APITokenPrefix+"expired"), ErrTokenExpired)
	require.Equal(t, "invalid access token", errorFor("Bearer not-a-jwt").Message())
}
