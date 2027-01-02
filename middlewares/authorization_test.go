package middlewares

import (
	"net/http/httptest"
	"testing"

	"gateway/schema"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/gofiber/fiber/v3"
)

func TestRequirePermission(t *testing.T) {
	tests := []struct {
		name string
		info *schema.AuthInfo
		want int
	}{
		{"granted", &schema.AuthInfo{Role: int(auth.Role_ROLE_TENANT), Permissions: []string{"tools.folio"}}, fiber.StatusNoContent},
		{"other permission", &schema.AuthInfo{Role: int(auth.Role_ROLE_TENANT), Permissions: []string{"tools.stencil"}}, fiber.StatusForbidden},
		{"project slug is not a permission", &schema.AuthInfo{Role: int(auth.Role_ROLE_TENANT), Projects: []string{"tools"}, Permissions: []string{"folio"}}, fiber.StatusForbidden},
		{"admin passes", &schema.AuthInfo{Role: int(auth.Role_ROLE_ADMIN)}, fiber.StatusNoContent},
		{"unauthenticated", nil, fiber.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := fiber.New()
			app.Get("/", func(c fiber.Ctx) error {
				if tt.info != nil {
					c.Locals("auth", tt.info)
				}
				return c.Next()
			}, RequirePermission("tools.folio"), func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) })

			res, err := app.Test(httptest.NewRequest(fiber.MethodGet, "/", nil))
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != tt.want {
				t.Fatalf("status = %d, want %d", res.StatusCode, tt.want)
			}
		})
	}
}
