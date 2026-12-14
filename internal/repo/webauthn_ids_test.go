package repo

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAssignMissingWebauthnCredIDs(t *testing.T) {
	ctx := context.Background()

	db, err := sql.Open("sqlite3_extended", "file::memory:?cache=shared&_test="+t.Name())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)

	_, err = Migrate(ctx, db)
	require.NoError(t, err)

	ds := New(db)

	_, err = ds.CreateUser(ctx, CreateUserParams{ID: "user-1", Username: "alice"})
	require.NoError(t, err)

	add := func(id string) error {
		return ds.AddWebauthnCred(ctx, AddWebauthnCredParams{ID: id, UserID: "user-1", Cred: "{}"})
	}

	// the bug: only a single credential without id can be stored.
	require.NoError(t, add(""))
	require.Error(t, add(""), "the id is the primary key")

	require.NoError(t, add("existing-id"))

	n, err := ds.AssignMissingWebauthnCredIDs(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)

	creds, err := ds.GetWebauthnCreds(ctx, "user-1")
	require.NoError(t, err)
	require.Len(t, creds, 2)

	ids := []string{creds[0].ID, creds[1].ID}
	require.Contains(t, ids, "existing-id")
	for _, id := range ids {
		require.NotEmpty(t, id)
	}

	// running it again does not change anything.
	n, err = ds.AssignMissingWebauthnCredIDs(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 0, n)

	// the repaired credential can now be removed.
	for _, id := range ids {
		if id != "existing-id" {
			rows, err := ds.RemoveWebauthnCred(ctx, RemoveWebauthnCredParams{UserID: "user-1", ID: id})
			require.NoError(t, err)
			require.EqualValues(t, 1, rows)
		}
	}
}
