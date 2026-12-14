package repo

import "context"

// AssignMissingWebauthnCredIDs assigns a new UUID to all WebAuthn credentials
// that have been stored with an empty id.
//
// Since the migration to sqlc, WebAuthn registration did not set the id of new
// credentials. The id is the primary key of webauthn_creds so only a single
// credential could be stored with an empty id and all further registrations
// failed. Such a credential also could not be removed since RemovePasskey
// requires an id.
//
// This is a data-only repair (no schema migration) so older versions keep
// working with the database. It's safe to run on every start.
func (q *Queries) AssignMissingWebauthnCredIDs(ctx context.Context) (int64, error) {
	res, err := q.db.ExecContext(ctx, `UPDATE webauthn_creds SET id = uuid() WHERE id = '' OR id IS NULL`)
	if err != nil {
		return 0, err
	}

	return res.RowsAffected()
}
