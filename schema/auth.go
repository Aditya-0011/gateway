package schema

import (
	"slices"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
)

type Identity struct {
	UserID             int      `json:"user_id"`
	Email              string   `json:"email"`
	Role               int      `json:"role"`
	MustChangePassword bool     `json:"must_change_password"`
	Projects           []string `json:"projects"`
	Permissions        []string `json:"permissions"`
}

func IdentityFrom(id *auth.Identity) Identity {
	projects := id.GetProjects()
	if projects == nil {
		projects = []string{}
	}
	permissions := id.GetPermissions()
	if permissions == nil {
		permissions = []string{}
	}
	return Identity{
		UserID:             int(id.GetUserId()),
		Email:              id.GetEmail(),
		Role:               int(id.GetRole()),
		MustChangePassword: id.GetMustChangePassword(),
		Projects:           projects,
		Permissions:        permissions,
	}
}

func (i Identity) IsAdmin() bool { return i.Role == int(auth.Role_ROLE_ADMIN) }

func (i Identity) CanAccess(project string) bool {
	return i.IsAdmin() || slices.Contains(i.Projects, project)
}

func (i Identity) HasPermission(permission string) bool {
	return i.IsAdmin() || slices.Contains(i.Permissions, permission)
}

type APIKeyIdentity struct {
	Identity
	Origins []string `json:"origins"`
}

const APIKeyProject = "manager"

func APIKeyIdentityFrom(id *auth.Identity, origins []string) APIKeyIdentity {
	if origins == nil {
		origins = []string{}
	}
	full := IdentityFrom(id)
	projects := []string{}
	if full.CanAccess(APIKeyProject) {
		projects = []string{APIKeyProject}
	}
	return APIKeyIdentity{
		Identity: Identity{
			UserID:      full.UserID,
			Role:        int(auth.Role_ROLE_TENANT),
			Projects:    projects,
			Permissions: []string{},
		},
		Origins: origins,
	}
}

type AccessToken struct {
	ID      int
	Name    string
	Scopes  []string
	Folders []string
}

type AuthInfo struct {
	Identity
	SessionID   string
	APIKey      bool
	KeyOrigins  []string
	AccessToken *AccessToken
}

func (a *AuthInfo) IsSession() bool { return a.SessionID != "" }

func (a *AuthInfo) IsServerKey() bool { return a.APIKey && len(a.KeyOrigins) == 0 }

type SessionResponse struct {
	Identity
	SessionID string   `json:"session_id"`
	MCPApps   []string `json:"mcp_apps"`
}

type SessionInfo struct {
	ID         string `json:"id"`
	Current    bool   `json:"current"`
	CreatedAt  string `json:"created_at"`
	LastSeenAt string `json:"last_seen_at"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
}

type SessionsResponse struct {
	Sessions []SessionInfo `json:"sessions"`
}

type RevokeSessionRequest struct {
	SessionID string `json:"session_id"`
}

type MessageResponse struct {
	Message string `json:"message"`
}
