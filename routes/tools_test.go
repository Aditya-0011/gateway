package routes

import (
	"context"
	"math/rand/v2"
	"net/http/httptest"
	"strings"
	"testing"

	"gateway/db"
	"gateway/grpc/clients"
	"gateway/internal/config"

	"github.com/Aditya-0011/common/contracts/go/auth"
	"github.com/Aditya-0011/common/contracts/go/tools"
	"github.com/gofiber/fiber/v3"
	"google.golang.org/grpc"
)

const toolsOrigin = "https://tools.example.com"

type identityAuth struct {
	auth.AuthServiceClient
	identities map[int32]*auth.Identity
}

func (f identityAuth) GetIdentity(_ context.Context, in *auth.UserRequest, _ ...grpc.CallOption) (*auth.Identity, error) {
	return f.identities[in.GetUserId()], nil
}

type fakeFolio struct {
	tools.FolioServiceClient
}

func (fakeFolio) ListNotes(context.Context, *tools.SimpleRequest, ...grpc.CallOption) (*tools.ListNotesResponse, error) {
	return &tools.ListNotesResponse{}, nil
}

func (fakeFolio) SaveNote(_ context.Context, in *tools.SaveNoteRequest, _ ...grpc.CallOption) (*tools.NoteSummary, error) {
	return &tools.NoteSummary{Id: in.GetId(), Version: in.GetVersion() + 1}, nil
}

func (fakeFolio) GetNoteQuota(_ context.Context, in *tools.TargetQuotaRequest, _ ...grpc.CallOption) (*tools.NoteQuota, error) {
	return &tools.NoteQuota{MaxNotes: 500}, nil
}

func (fakeFolio) SetNoteQuota(_ context.Context, in *tools.SetNoteQuotaRequest, _ ...grpc.CallOption) (*tools.NoteQuota, error) {
	return &tools.NoteQuota{MaxNotes: in.GetMaxNotes(), MaxBytes: in.GetMaxBytes()}, nil
}

type fakeStencil struct {
	tools.StencilServiceClient
}

func (fakeStencil) ListPatterns(context.Context, *tools.SimpleRequest, ...grpc.CallOption) (*tools.ListPatternsResponse, error) {
	return &tools.ListPatternsResponse{}, nil
}

type toolsApp struct {
	app     *fiber.App
	cookies map[string]string
}

func newToolsApp(t *testing.T) *toolsApp {
	t.Helper()
	store := testStore(t)
	base := int32(1_000_000 + rand.IntN(1_000_000_000))
	users := map[string]*auth.Identity{
		"admin":   {UserId: base, Role: auth.Role_ROLE_ADMIN},
		"folio":   {UserId: base + 1, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}, Permissions: []string{"tools.folio"}},
		"stencil": {UserId: base + 2, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}, Permissions: []string{"tools.stencil"}},
		"none":    {UserId: base + 3, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}},
		"stale":   {UserId: base + 4, Role: auth.Role_ROLE_TENANT, Projects: []string{"manager"}, Permissions: []string{"tools.folio"}},
	}

	identities := map[int32]*auth.Identity{}
	a := &toolsApp{app: fiber.New(), cookies: map[string]string{}}
	for name, id := range users {
		identities[id.GetUserId()] = id
		value, _, err := store.CreateSession(context.Background(), int(id.GetUserId()), db.SessionMeta{IP: "127.0.0.1"})
		if err != nil {
			t.Fatal(err)
		}
		a.cookies[name] = value
	}

	cfg := config.Config{APIDomain: "api.example.com", AllowedOrigins: []string{toolsOrigin}}
	cl := &clients.Clients{Auth: identityAuth{identities: identities}, ToolsFolio: fakeFolio{}, ToolsStencil: fakeStencil{}}
	if err := Setup(a.app, cfg, store, cl); err != nil {
		t.Fatal(err)
	}
	return a
}

func (a *toolsApp) do(t *testing.T, user, method, host, path, body string) int {
	t.Helper()
	var req = httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	}
	req.Header.Set(fiber.HeaderOrigin, toolsOrigin)
	if user != "" {
		req.Header.Set(fiber.HeaderCookie, "__Secure-session="+a.cookies[user])
	}
	res, err := a.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode
}

func TestToolsRoutes(t *testing.T) {
	a := newToolsApp(t)
	const host = "tools.api.example.com"
	save := `{"id":1,"editor_id":"019ac0de-4a7d-7f53-9a51-0f3c7d2e8b11","version":1,"content":"# hi"}`
	saveV4 := `{"id":1,"editor_id":"6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11","version":1,"content":"# hi"}`
	quota := `{"target_user_id":5}`
	setQuota := `{"target_user_id":5,"max_notes":10,"max_bytes":1048576}`

	tests := []struct {
		name   string
		user   string
		method string
		host   string
		path   string
		body   string
		want   int
	}{
		{"folio list with permission", "folio", fiber.MethodGet, host, "/folio/list", "", fiber.StatusOK},
		{"folio save with permission", "folio", fiber.MethodPost, host, "/folio/save", save, fiber.StatusOK},
		{"folio save rejects non-v7 editor id", "folio", fiber.MethodPost, host, "/folio/save", saveV4, fiber.StatusBadRequest},
		{"folio list without permission", "stencil", fiber.MethodGet, host, "/folio/list", "", fiber.StatusForbidden},
		{"folio list with no tool permission", "none", fiber.MethodGet, host, "/folio/list", "", fiber.StatusForbidden},
		{"permission without project access", "stale", fiber.MethodGet, host, "/folio/list", "", fiber.StatusForbidden},
		{"folio list as admin", "admin", fiber.MethodGet, host, "/folio/list", "", fiber.StatusOK},
		{"folio list unauthenticated", "", fiber.MethodGet, host, "/folio/list", "", fiber.StatusUnauthorized},
		{"stencil list with permission", "stencil", fiber.MethodGet, host, "/stencil/list", "", fiber.StatusOK},
		{"stencil list without permission", "folio", fiber.MethodGet, host, "/stencil/list", "", fiber.StatusForbidden},
		{"quota as admin", "admin", fiber.MethodQuery, host, "/admin/folio/quota", quota, fiber.StatusOK},
		{"quota edit as admin", "admin", fiber.MethodPost, host, "/admin/folio/quota/edit", setQuota, fiber.StatusOK},
		{"quota as tenant", "folio", fiber.MethodQuery, host, "/admin/folio/quota", quota, fiber.StatusForbidden},
		{"quota edit as tenant", "folio", fiber.MethodPost, host, "/admin/folio/quota/edit", setQuota, fiber.StatusForbidden},
		{"folio route on manager host", "folio", fiber.MethodGet, "manager.api.example.com", "/folio/list", "", fiber.StatusNotFound},
		{"folio route on auth host", "admin", fiber.MethodGet, "auth.api.example.com", "/folio/list", "", fiber.StatusNotFound},
		{"wallet route on tools host", "admin", fiber.MethodGet, host, "/user/summary", "", fiber.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := a.do(t, tt.user, tt.method, tt.host, tt.path, tt.body); got != tt.want {
				t.Fatalf("status = %d, want %d", got, tt.want)
			}
		})
	}
}
