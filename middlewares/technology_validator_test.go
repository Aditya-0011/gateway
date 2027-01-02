package middlewares

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"gateway/schema"

	"buf.build/go/protovalidate"
	"github.com/Aditya-0011/infra-common/contracts/go/manager"
	"github.com/gofiber/fiber/v3"
)

func TestValidateTechnologyCategoryAndVisibility(t *testing.T) {
	v, err := protovalidate.New()
	if err != nil {
		t.Fatal(err)
	}

	app := fiber.New()
	var got *manager.TechnologyCreateRequest
	app.Post("/", func(c fiber.Ctx) error {
		c.Locals("auth", &schema.AuthInfo{UserID: 1, SessionID: "sid"})
		return c.Next()
	}, Validate[*manager.TechnologyCreateRequest](v), func(c fiber.Ctx) error {
		got = c.Locals("req").(*manager.TechnologyCreateRequest)
		return c.SendStatus(fiber.StatusNoContent)
	})

	tests := []struct {
		name   string
		fields string
		want   int
	}{
		{"apis academic", `"category": 8, "visibility": 2`, fiber.StatusNoContent},
		{"other hidden", `"category": 10, "visibility": 3`, fiber.StatusNoContent},
		{"enum names", `"category": "TECHNOLOGY_CATEGORY_CLOUD", "visibility": "TECHNOLOGY_VISIBILITY_SHOWN"`, fiber.StatusNoContent},
		{"legacy academics", `"category": 6, "visibility": 1`, fiber.StatusBadRequest},
		{"legacy none", `"category": 7, "visibility": 1`, fiber.StatusBadRequest},
		{"missing category", `"visibility": 1`, fiber.StatusBadRequest},
		{"missing visibility", `"category": 1`, fiber.StatusBadRequest},
		{"unknown visibility", `"category": 1, "visibility": 4`, fiber.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got = nil
			body := fmt.Sprintf(`{"name": "Go", "image_url": "https://example.com/go.svg", "fallback_image_url": "https://example.com/go.png", %s}`, tt.fields)
			req := httptest.NewRequest(fiber.MethodPost, "/", strings.NewReader(body))
			req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != tt.want {
				t.Fatalf("status = %d, want %d", res.StatusCode, tt.want)
			}
			if tt.want == fiber.StatusNoContent && (got.GetCategory() == 0 || got.GetVisibility() == 0) {
				t.Fatalf("decoded %v/%v", got.GetCategory(), got.GetVisibility())
			}
		})
	}
}
