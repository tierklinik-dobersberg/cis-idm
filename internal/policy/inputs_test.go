package policy

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tierklinik-dobersberg/cis-idm/internal/jwt"
	"github.com/tierklinik-dobersberg/cis-idm/internal/permission"
	"github.com/tierklinik-dobersberg/cis-idm/internal/repo"
)

func TestNewSubjectInputAPITokenRoles(t *testing.T) {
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

	for _, id := range []string{"role-a", "role-b", "role-c"} {
		_, err := ds.CreateRole(ctx, repo.CreateRoleParams{ID: id, Name: id})
		require.NoError(t, err)
		require.NoError(t, ds.AssignRoleToUser(ctx, repo.AssignRoleToUserParams{UserID: "user-1", RoleID: id}))
	}

	require.NoError(t, ds.CreateAPIToken(ctx, repo.CreateAPITokenParams{ID: "token-1", Token: "it.token-1", Name: "t", UserID: "user-1"}))
	for _, id := range []string{"role-a", "role-b"} {
		require.NoError(t, ds.AddRoleToToken(ctx, repo.AddRoleToTokenParams{TokenID: "token-1", RoleID: id}))
	}

	_, err = ds.UnassignRoleFromUser(ctx, repo.UnassignRoleFromUserParams{UserID: "user-1", RoleID: "role-b"})
	require.NoError(t, err)

	input, err := NewSubjectInput(ctx, ds, permission.NoTree{}, "user-1", jwt.LoginKindAPI, "token-1")
	require.NoError(t, err)

	ids := []string{}
	for _, r := range input.Roles {
		ids = append(ids, r.ID)
	}

	// role-c is not assigned to the token and role-b was removed from the user.
	require.Equal(t, []string{"role-a"}, ids)
}
