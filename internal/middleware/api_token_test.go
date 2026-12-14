package middleware

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tierklinik-dobersberg/cis-idm/internal/config"
	"github.com/tierklinik-dobersberg/cis-idm/internal/repo"
)

func newTestRepo(t *testing.T) *repo.Queries {
	t.Helper()

	db, err := sql.Open("sqlite3_extended", "file::memory:?cache=shared&_test="+t.Name())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	// keep a single connection so the in-memory database is not dropped.
	db.SetMaxOpenConns(1)

	_, err = repo.Migrate(context.Background(), db)
	require.NoError(t, err)

	return repo.New(db)
}

func TestAuthenticateRequestAPITokenExpiry(t *testing.T) {
	ctx := context.Background()
	ds := newTestRepo(t)

	_, err := ds.CreateUser(ctx, repo.CreateUserParams{
		ID:          "user-1",
		Username:    "alice",
		DisplayName: "Alice",
	})
	require.NoError(t, err)

	tokens := map[string]sql.NullTime{
		APITokenPrefix + "no-expiry": {},
		APITokenPrefix + "future":    {Valid: true, Time: time.Now().Add(time.Hour)},
		APITokenPrefix + "expired":   {Valid: true, Time: time.Now().Add(-time.Hour)},
	}

	for token, expiresAt := range tokens {
		require.NoError(t, ds.CreateAPIToken(ctx, repo.CreateAPITokenParams{
			ID:        token,
			Token:     token,
			Name:      token,
			UserID:    "user-1",
			ExpiresAt: expiresAt,
		}))
	}

	cfg := config.Config{JWT: &config.JWT{Secret: "test-secret"}}

	authenticate := func(token string) error {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req = req.WithContext(ContextWithToken(req.Context(), token))

		claims, err := AuthenticateRequest(cfg, ds, req)
		if err == nil {
			require.Equal(t, "user-1", claims.Subject)
		}

		return err
	}

	require.NoError(t, authenticate(APITokenPrefix+"no-expiry"))
	require.NoError(t, authenticate(APITokenPrefix+"future"))
	require.ErrorIs(t, authenticate(APITokenPrefix+"expired"), ErrTokenExpired)
	require.ErrorIs(t, authenticate(APITokenPrefix+"unknown"), ErrInvalidAPIToken)
}

func TestAuthenticateRequestAPITokenRoles(t *testing.T) {
	ctx := context.Background()
	ds := newTestRepo(t)

	_, err := ds.CreateUser(ctx, repo.CreateUserParams{ID: "user-1", Username: "alice", DisplayName: "Alice"})
	require.NoError(t, err)

	for _, id := range []string{"role-a", "role-b", "idm_superuser"} {
		_, err := ds.CreateRole(ctx, repo.CreateRoleParams{ID: id, Name: id})
		require.NoError(t, err)
		require.NoError(t, ds.AssignRoleToUser(ctx, repo.AssignRoleToUserParams{UserID: "user-1", RoleID: id}))
	}

	token := APITokenPrefix + "limited"
	require.NoError(t, ds.CreateAPIToken(ctx, repo.CreateAPITokenParams{ID: "token-1", Token: token, Name: "limited", UserID: "user-1"}))

	for _, id := range []string{"role-a", "role-b"} {
		require.NoError(t, ds.AddRoleToToken(ctx, repo.AddRoleToTokenParams{TokenID: "token-1", RoleID: id}))
	}

	cfg := config.Config{JWT: &config.JWT{Secret: "test-secret"}}

	roles := func() []string {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req = req.WithContext(ContextWithToken(req.Context(), token))

		claims, err := AuthenticateRequest(cfg, ds, req)
		require.NoError(t, err)

		return claims.AppMetadata.Authorization.Roles
	}

	// The user is a superuser but the token is limited to role-a and role-b.
	require.ElementsMatch(t, []string{"role-a", "role-b"}, roles())

	// Once role-b is removed from the user, the token must not grant it anymore.
	_, err = ds.UnassignRoleFromUser(ctx, repo.UnassignRoleFromUserParams{UserID: "user-1", RoleID: "role-b"})
	require.NoError(t, err)

	require.Equal(t, []string{"role-a"}, roles())
}
