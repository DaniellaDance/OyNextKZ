// Package auth implements tenant-scoped bearer-token authentication and role
// checks used by the HTTP API.
package auth

import (
	"strings"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

// Principal is the authenticated caller.
type Principal struct {
	Key         string `json:"-"`
	TenantID    string `json:"tenant_id"`
	Role        string `json:"role"`
	Description string `json:"description,omitempty"`
}

// Lookup resolves an API key against the state.
func Lookup(st *model.State, key string) (Principal, bool) {
	if key == "" {
		return Principal{}, false
	}
	t, ok := st.Tokens[key]
	if !ok {
		return Principal{}, false
	}
	return Principal{Key: t.Key, TenantID: t.TenantID, Role: t.Role, Description: t.Description}, true
}

// Has reports whether the principal's role is allowed. The platform role is
// always allowed; every other role must be listed explicitly.
func (p Principal) Has(roles ...string) bool {
	if p.Role == model.RolePlatform {
		return true
	}
	for _, r := range roles {
		if p.Role == r {
			return true
		}
	}
	return false
}

// CanAccessTenant enforces tenant isolation.
func (p Principal) CanAccessTenant(tenantID string) bool {
	if p.Role == model.RolePlatform {
		return true
	}
	return p.TenantID == tenantID && tenantID != ""
}

// Bearer extracts the API key from Authorization or X-API-Key headers.
func Bearer(authorizationHeader, apiKeyHeader string) string {
	if v := strings.TrimSpace(authorizationHeader); v != "" {
		if len(v) > 7 && strings.EqualFold(v[:7], "bearer ") {
			return strings.TrimSpace(v[7:])
		}
		return v
	}
	return strings.TrimSpace(apiKeyHeader)
}

// ValidRole reports whether a role name is known.
func ValidRole(role string) bool {
	switch role {
	case model.RoleIngest, model.RoleReader, model.RoleEditor, model.RoleAnalyst,
		model.RoleAdmin, model.RolePlatform:
		return true
	}
	return false
}
