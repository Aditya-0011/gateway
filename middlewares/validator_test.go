package middlewares

import (
	"net/http/httptest"
	"strings"
	"testing"

	"gateway/schema"

	"buf.build/go/protovalidate"
	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/Aditya-0011/infra-common/contracts/go/tools"
	"github.com/gofiber/fiber/v3"
)

func TestValidateOverwritesUserID(t *testing.T) {
	v, err := protovalidate.New()
	if err != nil {
		t.Fatal(err)
	}

	app := fiber.New()
	var got int32
	app.Post("/", func(c fiber.Ctx) error {
		c.Locals("auth", &schema.AuthInfo{UserID: 7, SessionID: "sid"})
		return c.Next()
	}, Validate[*auth.UserRequest](v), func(c fiber.Ctx) error {
		got = c.Locals("req").(*auth.UserRequest).GetUserId()
		return c.SendStatus(fiber.StatusNoContent)
	})

	req := httptest.NewRequest(fiber.MethodPost, "/", strings.NewReader(`{"user_id": 99}`))
	req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != fiber.StatusNoContent {
		t.Fatalf("status = %d, want 204", res.StatusCode)
	}
	if got != 7 {
		t.Fatalf("user_id = %d, want 7 from the authenticated caller", got)
	}
}

func TestValidateRejectsNonJSONBody(t *testing.T) {
	v, err := protovalidate.New()
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Post("/", Validate[*auth.UserRequest](v), func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) })

	req := httptest.NewRequest(fiber.MethodPost, "/", strings.NewReader(`{"user_id": 1}`))
	req.Header.Set(fiber.HeaderContentType, fiber.MIMETextPlain)
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != fiber.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415", res.StatusCode)
	}
}

func TestValidateKeepsVerbatimFields(t *testing.T) {
	v, err := protovalidate.New()
	if err != nil {
		t.Fatal(err)
	}

	app := fiber.New()
	var note *tools.CreateNoteRequest
	var pattern *tools.SavePatternRequest
	withUser := func(c fiber.Ctx) error {
		c.Locals("auth", &schema.AuthInfo{UserID: 7, SessionID: "sid"})
		return c.Next()
	}
	app.Post("/note", withUser, Validate[*tools.CreateNoteRequest](v), func(c fiber.Ctx) error {
		note = c.Locals("req").(*tools.CreateNoteRequest)
		return c.SendStatus(fiber.StatusNoContent)
	})
	app.Post("/pattern", withUser, Validate[*tools.SavePatternRequest](v), func(c fiber.Ctx) error {
		pattern = c.Locals("req").(*tools.SavePatternRequest)
		return c.SendStatus(fiber.StatusNoContent)
	})

	send := func(path, body string) {
		t.Helper()
		req := httptest.NewRequest(fiber.MethodPost, path, strings.NewReader(body))
		req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusNoContent {
			t.Fatalf("%s: status = %d, want 204", path, res.StatusCode)
		}
	}

	send("/note", `{"folder":" work ","title":"  Plan  ","content":"  # Plan\n\n    code block\n"}`)
	if note.GetContent() != "  # Plan\n\n    code block\n" {
		t.Fatalf("content = %q, want it unchanged", note.GetContent())
	}
	if note.GetTitle() != "Plan" || note.GetFolder() != "work" {
		t.Fatalf("title = %q, folder = %q, want trimmed", note.GetTitle(), note.GetFolder())
	}

	send("/pattern", `{"title":" Rows ","pattern":"  $0\t$1  \n","delimiter":" "}`)
	if pattern.GetPattern() != "  $0\t$1  \n" || pattern.GetDelimiter() != " " {
		t.Fatalf("pattern = %q, delimiter = %q, want them unchanged", pattern.GetPattern(), pattern.GetDelimiter())
	}
	if pattern.GetTitle() != "Rows" {
		t.Fatalf("title = %q, want trimmed", pattern.GetTitle())
	}
}
