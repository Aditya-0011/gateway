package schema

import (
	"slices"
	"testing"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
)

func TestAPIKeyIdentityFromKeepsOnlyManagerAccess(t *testing.T) {
	tests := []struct {
		name     string
		identity *auth.Identity
		manager  bool
	}{
		{"admin", &auth.Identity{UserId: 1, Email: "admin@example.com", Role: auth.Role_ROLE_ADMIN, Permissions: []string{"tools.folio"}}, true},
		{"tenant with manager", &auth.Identity{UserId: 2, Email: "t@example.com", Role: auth.Role_ROLE_TENANT, Projects: []string{"manager", "wallet", "tools"}, Permissions: []string{"tools.stencil"}}, true},
		{"tenant without manager", &auth.Identity{UserId: 3, Email: "w@example.com", Role: auth.Role_ROLE_TENANT, Projects: []string{"wallet"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := APIKeyIdentityFrom(tt.identity, nil)
			if got.UserID != int(tt.identity.GetUserId()) {
				t.Fatalf("user id = %d", got.UserID)
			}
			if got.Email != "" || len(got.Permissions) != 0 || got.MustChangePassword {
				t.Fatalf("identity carries more than needed: %+v", got.Identity)
			}
			if got.IsAdmin() {
				t.Fatal("api key identity must never be admin")
			}
			if got.CanAccess("manager") != tt.manager {
				t.Fatalf("manager access = %v, want %v", got.CanAccess("manager"), tt.manager)
			}
			if got.CanAccess("wallet") || got.CanAccess("tools") || got.HasPermission("tools.folio") {
				t.Fatal("api key identity reaches beyond manager")
			}
			if got.Origins == nil || !slices.Equal(got.Projects, map[bool][]string{true: {"manager"}, false: {}}[tt.manager]) {
				t.Fatalf("projects = %v origins = %v", got.Projects, got.Origins)
			}
		})
	}
}
