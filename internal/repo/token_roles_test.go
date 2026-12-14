package repo

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIntersectRoles(t *testing.T) {
	a, b, c := Role{ID: "a"}, Role{ID: "b"}, Role{ID: "c"}

	require.Equal(t, []Role{a, c}, IntersectRoles([]Role{a, b, c}, []Role{c, a}))
	require.Empty(t, IntersectRoles([]Role{a, b}, nil))
	require.Empty(t, IntersectRoles(nil, []Role{a, b}))
}

func TestGetEffectiveTokenRoles(t *testing.T) {
	ctx := context.Background()

	db, err := sql.Open("sqlite3_extended", "file::memory:?cache=shared&_test="+t.Name())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)

	_, err = Migrate(ctx, db)
	require.NoError(t, err)

	ds := New(db)

	_, err = ds.CreateUser(ctx, CreateUserParams{ID: "user-1", Username: "alice", DisplayName: "Alice"})
	require.NoError(t, err)

	for _, id := range []string{"role-a", "role-b", "role-c"} {
		_, err := ds.CreateRole(ctx, CreateRoleParams{ID: id, Name: id})
		require.NoError(t, err)
		require.NoError(t, ds.AssignRoleToUser(ctx, AssignRoleToUserParams{UserID: "user-1", RoleID: id}))
	}

	require.NoError(t, ds.CreateAPIToken(ctx, CreateAPITokenParams{ID: "token-1", Token: "it.token-1", Name: "t", UserID: "user-1"}))
	require.NoError(t, ds.CreateAPIToken(ctx, CreateAPITokenParams{ID: "token-2", Token: "it.token-2", Name: "t", UserID: "user-1"}))

	for _, id := range []string{"role-a", "role-b"} {
		require.NoError(t, ds.AddRoleToToken(ctx, AddRoleToTokenParams{TokenID: "token-1", RoleID: id}))
	}

	roleIDs := func(tokenID string) []string {
		roles, err := GetEffectiveTokenRoles(ctx, ds, tokenID, "user-1")
		require.NoError(t, err)

		ids := []string{}
		for _, r := range roles {
			ids = append(ids, r.ID)
		}
		return ids
	}

	// role-c is assigned to the user but not to the token.
	require.ElementsMatch(t, []string{"role-a", "role-b"}, roleIDs("token-1"))

	// a token without any roles does not grant any roles.
	require.Empty(t, roleIDs("token-2"))

	// removing a role from the user removes it from the token as well.
	_, err = ds.UnassignRoleFromUser(ctx, UnassignRoleFromUserParams{UserID: "user-1", RoleID: "role-b"})
	require.NoError(t, err)

	require.Equal(t, []string{"role-a"}, roleIDs("token-1"))
}
