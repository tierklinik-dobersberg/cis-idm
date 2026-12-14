package repo

import (
	"context"
	"fmt"
)

// TokenRoleStore is the subset of Queries required by GetEffectiveTokenRoles.
type TokenRoleStore interface {
	GetRolesForToken(ctx context.Context, tokenID string) ([]Role, error)
	GetRolesForUser(ctx context.Context, userID string) ([]Role, error)
}

// GetEffectiveTokenRoles returns the roles that an API token actually grants.
//
// An API token stores the roles that have been selected when the token was
// created. Since roles may be removed from the user afterwards, a token must
// never grant more than the user currently has, so only roles assigned to the
// token AND currently assigned to the user are returned.
func GetEffectiveTokenRoles(ctx context.Context, ds TokenRoleStore, tokenID, userID string) ([]Role, error) {
	tokenRoles, err := ds.GetRolesForToken(ctx, tokenID)
	if err != nil {
		return nil, fmt.Errorf("failed to get token roles: %w", err)
	}

	userRoles, err := ds.GetRolesForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user roles: %w", err)
	}

	return IntersectRoles(tokenRoles, userRoles), nil
}

// IntersectRoles returns all roles of tokenRoles that are also part of
// userRoles, keeping the order of tokenRoles.
func IntersectRoles(tokenRoles, userRoles []Role) []Role {
	userRoleIDs := make(map[string]struct{}, len(userRoles))
	for _, r := range userRoles {
		userRoleIDs[r.ID] = struct{}{}
	}

	result := make([]Role, 0, len(tokenRoles))
	for _, r := range tokenRoles {
		if _, ok := userRoleIDs[r.ID]; ok {
			result = append(result, r)
		}
	}

	return result
}
