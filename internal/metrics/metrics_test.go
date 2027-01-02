package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
)

const authHost = "auth.api.example.com"

func testApp() *fiber.App {
	app := fiber.New()
	app.Use(Middleware(map[string]string{authHost: "auth"}))
	auth := app.Domain(authHost)
	auth.Get("/user/:id", func(c fiber.Ctx) error { return c.SendString(c.Params("id")) })
	auth.Post("/conflict", func(fiber.Ctx) error { return fiber.NewError(fiber.StatusConflict, "changed elsewhere") })
	app.Use(func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNotFound) })
	return app
}

func send(t *testing.T, app *fiber.App, method, host, path string) int {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Host = host
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode
}

func TestMiddlewareLabelsByRoutePattern(t *testing.T) {
	app := testApp()

	ok := requests.WithLabelValues("auth", "/user/:id", "GET", "2xx")
	conflict := requests.WithLabelValues("auth", "/conflict", "POST", "4xx")
	missing := requests.WithLabelValues("other", unmatched, "GET", "4xx")
	okBefore, conflictBefore, missingBefore := testutil.ToFloat64(ok), testutil.ToFloat64(conflict), testutil.ToFloat64(missing)

	for _, id := range []string{"42", "43"} {
		if code := send(t, app, fiber.MethodGet, authHost, "/user/"+id); code != fiber.StatusOK {
			t.Fatalf("status = %d", code)
		}
	}
	if code := send(t, app, fiber.MethodPost, strings.ToUpper(authHost), "/conflict"); code != fiber.StatusConflict {
		t.Fatalf("status = %d", code)
	}
	if code := send(t, app, fiber.MethodGet, "elsewhere.example.com", "/user/44"); code != fiber.StatusNotFound {
		t.Fatalf("status = %d", code)
	}

	if got := testutil.ToFloat64(ok) - okBefore; got != 2 {
		t.Fatalf("2xx count = %v, want 2", got)
	}
	if got := testutil.ToFloat64(conflict) - conflictBefore; got != 1 {
		t.Fatalf("4xx count = %v, want 1", got)
	}
	if got := testutil.ToFloat64(missing) - missingBefore; got != 1 {
		t.Fatalf("unmatched count = %v, want 1", got)
	}

	families, err := Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var observed uint64
	for _, f := range families {
		for _, m := range f.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "route" && strings.Contains(l.GetValue(), "42") {
					t.Fatalf("%s carries the raw path %q", f.GetName(), l.GetValue())
				}
			}
			if f.GetName() == "gateway_http_request_duration_seconds" && hasLabels(m.GetLabel(), "auth", "/user/:id") {
				observed += m.GetHistogram().GetSampleCount()
			}
		}
	}
	if observed < 2 {
		t.Fatalf("histogram samples for /user/:id = %d, want at least 2", observed)
	}
}

func TestMetricsNotServedByApp(t *testing.T) {
	app := testApp()
	if code := send(t, app, fiber.MethodGet, authHost, "/metrics"); code != fiber.StatusNotFound {
		t.Fatalf("app /metrics status = %d, want 404", code)
	}

	RateLimited("global")
	RedisError()
	rec := httptest.NewRecorder()
	NewServer("127.0.0.1:0").Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics status = %d", rec.Code)
	}
	for _, name := range []string{
		"gateway_http_requests_total", "gateway_http_request_duration_seconds_bucket",
		"gateway_rate_limited_total", "gateway_redis_errors_total", "go_goroutines", "process_cpu_seconds_total",
	} {
		if !strings.Contains(rec.Body.String(), name) {
			t.Fatalf("metrics output is missing %s", name)
		}
	}
}

func TestStatusClass(t *testing.T) {
	for code, want := range map[int]string{200: "2xx", 204: "2xx", 302: "3xx", 404: "4xx", 413: "4xx", 429: "4xx", 503: "5xx"} {
		if got := statusClass(code); got != want {
			t.Fatalf("statusClass(%d) = %q, want %q", code, got, want)
		}
	}
}

func hasLabels(labels []*dto.LabelPair, host, route string) bool {
	var h, r bool
	for _, l := range labels {
		h = h || (l.GetName() == "host" && l.GetValue() == host)
		r = r || (l.GetName() == "route" && l.GetValue() == route)
	}
	return h && r
}

func TestVersionEndpoint(t *testing.T) {
	for want, set := range map[string]string{"dev": "", "abc123": "abc123"} {
		t.Setenv("APP_VERSION", set)
		rec := httptest.NewRecorder()
		NewServer("127.0.0.1:0").Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/version", nil))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != `{"version":"`+want+`"}` {
			t.Fatalf("got %d %s, want version %s", rec.Code, got, want)
		}
	}
}
