package middlewares

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

func TestLoggerRecordsHandlerErrorStatus(t *testing.T) {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	app := fiber.New()
	app.Use(Logger())
	app.Get("/conflict", func(c fiber.Ctx) error {
		return fiber.NewError(fiber.StatusConflict, "changed elsewhere")
	})
	app.Get("/boom", func(c fiber.Ctx) error {
		return errors.New("boom")
	})

	for path, want := range map[string]string{
		"/conflict": `"status":409`,
		"/boom":     `"status":500`,
	} {
		buf.Reset()
		if _, err := app.Test(httptest.NewRequest(fiber.MethodGet, path, nil)); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("%s: log %q does not contain %s", path, buf.String(), want)
		}
	}
}
