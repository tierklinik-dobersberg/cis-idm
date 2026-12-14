package webauthn

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	gowebauthn "github.com/go-webauthn/webauthn/webauthn"
	"github.com/stretchr/testify/require"
	"github.com/tierklinik-dobersberg/cis-idm/internal/app"
	"github.com/tierklinik-dobersberg/cis-idm/internal/cache"
	"github.com/tierklinik-dobersberg/cis-idm/internal/config"
	"github.com/tierklinik-dobersberg/cis-idm/internal/repo"
)

func TestBeginLoginHandlerUserLookup(t *testing.T) {
	ctx := context.Background()

	db, err := sql.Open("sqlite3_extended", "file::memory:?cache=shared&_test="+t.Name())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)

	_, err = repo.Migrate(ctx, db)
	require.NoError(t, err)

	ds := repo.New(db)

	_, err = ds.CreateUser(ctx, repo.CreateUserParams{ID: "user-1", Username: "alice", DisplayName: "Alice"})
	require.NoError(t, err)

	_, err = ds.CreateEMail(ctx, repo.CreateEMailParams{ID: "mail-1", UserID: "user-1", Address: "alice@example.com", Verified: true, IsPrimary: true})
	require.NoError(t, err)

	_, err = ds.CreateEMail(ctx, repo.CreateEMailParams{ID: "mail-2", UserID: "user-1", Address: "unverified@example.com"})
	require.NoError(t, err)

	cred, err := json.Marshal(gowebauthn.Credential{ID: []byte("credential-1"), PublicKey: []byte("key")})
	require.NoError(t, err)

	require.NoError(t, ds.AddWebauthnCred(ctx, repo.AddWebauthnCredParams{ID: "cred-1", UserID: "user-1", Cred: string(cred)}))

	secure := false
	sessionCache := cache.NewInMemoryCache()
	handler, err := New(&app.Providers{
		Datastore: ds,
		Cache:     sessionCache,
		Config: config.Config{
			Server:        &config.Server{Domain: "example.com", SecureCookie: &secure},
			UserInterface: &config.UserInterface{SiteName: "Example", PublicURL: "https://account.example.com"},
		},
	}, nil)
	require.NoError(t, err)

	status := func(userNameOrEmail string) int {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/login/begin/"+userNameOrEmail, nil))
		return rec.Code
	}

	require.Equal(t, http.StatusOK, status("alice"))
	require.Equal(t, http.StatusOK, status("alice@example.com"))
	require.Equal(t, http.StatusPreconditionFailed, status("unverified@example.com"))
	require.Equal(t, http.StatusNotFound, status("unknown"))
	require.Equal(t, http.StatusNotFound, status("unknown@example.com"))

	t.Run("sessions expire", func(t *testing.T) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/login/begin/alice", nil))
		require.Equal(t, http.StatusOK, rec.Code)

		// the browser is told about the timeout
		var options struct {
			PublicKey struct {
				Timeout int `json:"timeout"`
			} `json:"publicKey"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &options))
		require.Equal(t, int(loginTimeout.Milliseconds()), options.PublicKey.Timeout)

		// the cookie and the stored session expire
		cookies := rec.Result().Cookies()
		require.Len(t, cookies, 1)
		require.WithinDuration(t, time.Now().Add(loginTimeout), cookies[0].Expires, 5*time.Second)

		var session gowebauthn.SessionData
		require.NoError(t, sessionCache.GetKey(ctx, cookies[0].Value, &session))
		require.WithinDuration(t, time.Now().Add(loginTimeout), session.Expires, 5*time.Second)
	})
}
