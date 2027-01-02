package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"gateway/db"
	"gateway/grpc/clients"
	"gateway/internal/config"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/Aditya-0011/infra-common/contracts/go/tools"
	"github.com/gofiber/fiber/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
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
	return &tools.NoteSummary{Id: in.GetId(), Version: in.GetVersion() + 1, Encrypted: in.GetEncrypted(), Title: fmt.Sprintf("history=%t source=%q", in.GetHistory(), in.GetSource())}, nil
}

func (fakeFolio) SearchNotes(_ context.Context, in *tools.SearchNotesRequest, _ ...grpc.CallOption) (*tools.SearchNotesResponse, error) {
	body, err := protojson.Marshal(in)
	return &tools.SearchNotesResponse{Matches: []*tools.NoteMatch{{Snippet: string(body)}}}, err
}

func (fakeFolio) ListNoteVersions(_ context.Context, in *tools.ListNoteVersionsRequest, _ ...grpc.CallOption) (*tools.ListNoteVersionsResponse, error) {
	return &tools.ListNoteVersionsResponse{Versions: []*tools.NoteVersion{{Id: in.GetId(), Size: in.GetUserId()}}}, nil
}

func (fakeFolio) GetNoteVersion(_ context.Context, in *tools.GetNoteVersionRequest, _ ...grpc.CallOption) (*tools.GetNoteVersionResponse, error) {
	return &tools.GetNoteVersionResponse{Summary: &tools.NoteVersion{Id: in.GetVersionId(), Size: in.GetUserId()}}, nil
}

func (fakeFolio) RestoreNoteVersion(_ context.Context, in *tools.RestoreNoteVersionRequest, _ ...grpc.CallOption) (*tools.NoteSummary, error) {
	return &tools.NoteSummary{Id: in.GetId(), Version: in.GetVersion() + 1, Size: in.GetUserId()}, nil
}

func (fakeFolio) CreateNote(_ context.Context, in *tools.CreateNoteRequest, _ ...grpc.CallOption) (*tools.NoteSummary, error) {
	return &tools.NoteSummary{Id: 1, Title: in.GetTitle(), Encrypted: in.GetEncrypted()}, nil
}

func (fakeFolio) GetNoteVault(_ context.Context, in *tools.SimpleRequest, _ ...grpc.CallOption) (*tools.GetNoteVaultResponse, error) {
	if in.GetUserId()%2 == 0 {
		return &tools.GetNoteVaultResponse{}, nil
	}
	return &tools.GetNoteVaultResponse{Vault: &tools.NoteVault{KdfSalt: "salt", KdfIterations: 600000, WrappedKey: "key", RecoverySalt: "rsalt", RecoveryIterations: 100000, RecoveryWrappedKey: "rkey", Version: 3}}, nil
}

func (fakeFolio) SetupNoteVault(_ context.Context, in *tools.SetupNoteVaultRequest, _ ...grpc.CallOption) (*tools.SimpleResponse, error) {
	return echo(in)
}

func (fakeFolio) UpdateNoteVault(_ context.Context, in *tools.UpdateNoteVaultRequest, _ ...grpc.CallOption) (*tools.SimpleResponse, error) {
	return echo(in)
}

func (fakeFolio) ResetNoteVault(_ context.Context, in *tools.SimpleRequest, _ ...grpc.CallOption) (*tools.SimpleResponse, error) {
	return echo(in)
}

func echo(in proto.Message) (*tools.SimpleResponse, error) {
	body, err := protojson.Marshal(in)
	if err != nil {
		return nil, err
	}
	return &tools.SimpleResponse{Message: string(body)}, nil
}

func (fakeFolio) GetNoteQuota(_ context.Context, in *tools.TargetQuotaRequest, _ ...grpc.CallOption) (*tools.NoteQuota, error) {
	return &tools.NoteQuota{MaxNotes: 500}, nil
}

func (fakeFolio) SetNoteQuota(_ context.Context, in *tools.SetNoteQuotaRequest, _ ...grpc.CallOption) (*tools.NoteQuota, error) {
	return &tools.NoteQuota{MaxNotes: in.GetMaxNotes(), MaxBytes: in.GetMaxBytes()}, nil
}

func (fakeFolio) PublishNote(_ context.Context, in *tools.PublishNoteRequest, _ ...grpc.CallOption) (*tools.PublishNoteResponse, error) {
	id := "6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11"
	return &tools.PublishNoteResponse{PublicId: id, Url: "https://folio.adityapunmiya.com/" + id + "?user=" + strconv.Itoa(int(in.GetUserId())) + "&note=" + strconv.Itoa(int(in.GetId()))}, nil
}

func (fakeFolio) UnpublishNote(_ context.Context, in *tools.UnpublishNoteRequest, _ ...grpc.CallOption) (*tools.SimpleResponse, error) {
	return echo(in)
}

func (fakeFolio) ListPublished(_ context.Context, in *tools.SimpleRequest, _ ...grpc.CallOption) (*tools.ListPublishedResponse, error) {
	return &tools.ListPublishedResponse{PublishingEnabled: true, Notes: []*tools.PublishedNote{{
		Id: 3, PublicId: "6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11", Url: "https://folio.adityapunmiya.com/6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11",
		Title: "Plan", PublishedAt: timestamppb.New(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)),
	}}}, nil
}

func (fakeFolio) AdminListPublished(_ context.Context, in *tools.TargetPublishedRequest, _ ...grpc.CallOption) (*tools.ListPublishedResponse, error) {
	return &tools.ListPublishedResponse{}, nil
}

func (fakeFolio) AdminListAllPublished(_ context.Context, in *tools.SimpleRequest, _ ...grpc.CallOption) (*tools.ListAllPublishedResponse, error) {
	if in.GetUserId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "user_id not filled")
	}
	return &tools.ListAllPublishedResponse{PublishingEnabled: true, Notes: []*tools.PublishedNoteWithOwner{{
		UserId: 42, Id: 3, PublicId: "6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11", Url: "https://folio.adityapunmiya.com/6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11",
		Title: "Plan", Folder: "work", PublishedAt: timestamppb.New(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)), Outdated: true,
	}}}, nil
}

func (fakeFolio) AdminUnpublishNote(_ context.Context, in *tools.AdminUnpublishRequest, _ ...grpc.CallOption) (*tools.SimpleResponse, error) {
	return echo(in)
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
	base := int32(2 * (500_000 + rand.IntN(500_000_000)))
	users := map[string]*auth.Identity{
		"admin":       {UserId: base, Role: auth.Role_ROLE_ADMIN},
		"folio":       {UserId: base + 1, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}, Permissions: []string{"tools.folio"}},
		"publisher":   {UserId: base + 5, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}, Permissions: []string{"tools.folio", "tools.folio-publish"}},
		"publishonly": {UserId: base + 6, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}, Permissions: []string{"tools.folio-publish"}},
		"stencil":     {UserId: base + 2, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}, Permissions: []string{"tools.stencil"}},
		"none":        {UserId: base + 3, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}},
		"stale":       {UserId: base + 4, Role: auth.Role_ROLE_TENANT, Projects: []string{"manager"}, Permissions: []string{"tools.folio"}},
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
	status, _ := a.call(t, user, method, host, path, body)
	return status
}

func (a *toolsApp) call(t *testing.T, user, method, host, path, body string) (int, []byte) {
	t.Helper()
	res, out := a.raw(t, user, method, host, path, body)
	return res.StatusCode, out
}

func (a *toolsApp) raw(t *testing.T, user, method, host, path, body string) (*http.Response, []byte) {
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
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, out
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

func TestFolioVaultRoutes(t *testing.T) {
	a := newToolsApp(t)
	const host = "tools.api.example.com"
	salt, key := strings.Repeat("A", 22), strings.Repeat("k", 60)
	setup := `{"kdf_salt":"` + salt + `","kdf_iterations":600000,"wrapped_key":"` + key + `","recovery_salt":"` + salt + `","recovery_iterations":100000,"recovery_wrapped_key":"` + key + `"}`
	setupBadSalt := strings.Replace(setup, salt, "short", 1)
	setupLowIterations := strings.Replace(setup, "600000", "1000", 1)
	update := `{"version":2,"kdf_salt":"` + salt + `","kdf_iterations":700000,"wrapped_key":"` + key + `"}`
	updateRecovery := `{"version":2,"kdf_salt":"` + salt + `","kdf_iterations":700000,"wrapped_key":"` + key + `","recovery_salt":"` + salt + `","recovery_iterations":100000,"recovery_wrapped_key":"` + key + `"}`
	updateBadRecovery := `{"version":2,"kdf_salt":"` + salt + `","kdf_iterations":700000,"wrapped_key":"` + key + `","recovery_salt":"x"}`
	updateNoVersion := `{"kdf_salt":"` + salt + `","kdf_iterations":700000,"wrapped_key":"` + key + `"}`

	tests := []struct {
		name   string
		user   string
		method string
		host   string
		path   string
		body   string
		want   int
	}{
		{"get with permission", "folio", fiber.MethodGet, host, "/folio/vault", "", fiber.StatusOK},
		{"get without permission", "stencil", fiber.MethodGet, host, "/folio/vault", "", fiber.StatusForbidden},
		{"get with no tool permission", "none", fiber.MethodGet, host, "/folio/vault", "", fiber.StatusForbidden},
		{"get unauthenticated", "", fiber.MethodGet, host, "/folio/vault", "", fiber.StatusUnauthorized},
		{"get as admin", "admin", fiber.MethodGet, host, "/folio/vault", "", fiber.StatusOK},
		{"setup with permission", "folio", fiber.MethodPost, host, "/folio/vault/setup", setup, fiber.StatusOK},
		{"setup without permission", "stencil", fiber.MethodPost, host, "/folio/vault/setup", setup, fiber.StatusForbidden},
		{"setup without project access", "stale", fiber.MethodPost, host, "/folio/vault/setup", setup, fiber.StatusForbidden},
		{"setup unauthenticated", "", fiber.MethodPost, host, "/folio/vault/setup", setup, fiber.StatusUnauthorized},
		{"setup bad salt", "folio", fiber.MethodPost, host, "/folio/vault/setup", setupBadSalt, fiber.StatusBadRequest},
		{"setup low iterations", "folio", fiber.MethodPost, host, "/folio/vault/setup", setupLowIterations, fiber.StatusBadRequest},
		{"update with permission", "folio", fiber.MethodPost, host, "/folio/vault/update", update, fiber.StatusOK},
		{"update without permission", "stencil", fiber.MethodPost, host, "/folio/vault/update", update, fiber.StatusForbidden},
		{"update unauthenticated", "", fiber.MethodPost, host, "/folio/vault/update", update, fiber.StatusUnauthorized},
		{"update bad recovery", "folio", fiber.MethodPost, host, "/folio/vault/update", updateBadRecovery, fiber.StatusBadRequest},
		{"update without version", "folio", fiber.MethodPost, host, "/folio/vault/update", updateNoVersion, fiber.StatusBadRequest},
		{"reset with permission", "folio", fiber.MethodPost, host, "/folio/vault/reset", "{}", fiber.StatusOK},
		{"reset without body", "folio", fiber.MethodPost, host, "/folio/vault/reset", "", fiber.StatusOK},
		{"reset without permission", "stencil", fiber.MethodPost, host, "/folio/vault/reset", "{}", fiber.StatusForbidden},
		{"reset unauthenticated", "", fiber.MethodPost, host, "/folio/vault/reset", "{}", fiber.StatusUnauthorized},
		{"vault on manager host", "folio", fiber.MethodGet, "manager.api.example.com", "/folio/vault", "", fiber.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := a.do(t, tt.user, tt.method, tt.host, tt.path, tt.body); got != tt.want {
				t.Fatalf("status = %d, want %d", got, tt.want)
			}
		})
	}

	t.Run("get shapes", func(t *testing.T) {
		status, body := a.call(t, "folio", fiber.MethodGet, host, "/folio/vault", "")
		var got map[string]map[string]any
		if err := json.Unmarshal(body, &got); status != fiber.StatusOK || err != nil {
			t.Fatalf("status %d body %s err %v", status, body, err)
		}
		vault := got["vault"]
		if vault["kdf_salt"] != "salt" || vault["kdf_iterations"] != float64(600000) || vault["wrapped_key"] != "key" ||
			vault["recovery_salt"] != "rsalt" || vault["recovery_iterations"] != float64(100000) ||
			vault["recovery_wrapped_key"] != "rkey" || vault["version"] != float64(3) {
			t.Fatalf("vault body %s", body)
		}
		status, body = a.call(t, "admin", fiber.MethodGet, host, "/folio/vault", "")
		if status != fiber.StatusOK || string(body) != "{}" {
			t.Fatalf("no vault: status %d body %s", status, body)
		}
	})

	passthrough := []struct {
		name string
		path string
		body string
		into proto.Message
		want proto.Message
	}{
		{"setup", "/folio/vault/setup", setup, &tools.SetupNoteVaultRequest{}, &tools.SetupNoteVaultRequest{
			KdfSalt: salt, KdfIterations: 600000, WrappedKey: key, RecoverySalt: salt, RecoveryIterations: 100000, RecoveryWrappedKey: key,
		}},
		{"update keeps recovery unset", "/folio/vault/update", update, &tools.UpdateNoteVaultRequest{}, &tools.UpdateNoteVaultRequest{
			Version: 2, KdfSalt: salt, KdfIterations: 700000, WrappedKey: key,
		}},
		{"update with recovery", "/folio/vault/update", updateRecovery, &tools.UpdateNoteVaultRequest{}, &tools.UpdateNoteVaultRequest{
			Version: 2, KdfSalt: salt, KdfIterations: 700000, WrappedKey: key,
			RecoverySalt: proto.String(salt), RecoveryIterations: proto.Int32(100000), RecoveryWrappedKey: proto.String(key),
		}},
		{"reset", "/folio/vault/reset", "{}", &tools.SimpleRequest{}, &tools.SimpleRequest{}},
	}
	for _, tt := range passthrough {
		t.Run("passthrough "+tt.name, func(t *testing.T) {
			status, body := a.call(t, "folio", fiber.MethodPost, host, tt.path, tt.body)
			var res struct {
				Message string `json:"message"`
			}
			if err := json.Unmarshal(body, &res); status != fiber.StatusOK || err != nil {
				t.Fatalf("status %d body %s err %v", status, body, err)
			}
			if err := protojson.Unmarshal([]byte(res.Message), tt.into); err != nil {
				t.Fatal(err)
			}
			userID := tt.into.ProtoReflect().Descriptor().Fields().ByName("user_id")
			if got := tt.into.ProtoReflect().Get(userID).Int(); got <= 0 {
				t.Fatalf("user_id not filled: %d", got)
			}
			tt.want.ProtoReflect().Set(userID, tt.into.ProtoReflect().Get(userID))
			if !proto.Equal(tt.into, tt.want) {
				t.Fatalf("upstream got %v, want %v", tt.into, tt.want)
			}
		})
	}
}

func TestFolioEncryptedFlag(t *testing.T) {
	a := newToolsApp(t)
	const host = "tools.api.example.com"
	tests := []struct {
		name string
		path string
		body string
		want bool
	}{
		{"save encrypted", "/folio/save", `{"id":1,"editor_id":"019ac0de-4a7d-7f53-9a51-0f3c7d2e8b11","version":1,"content":"fv1.abc","encrypted":true}`, true},
		{"save plain", "/folio/save", `{"id":1,"editor_id":"019ac0de-4a7d-7f53-9a51-0f3c7d2e8b11","version":1,"content":"hi"}`, false},
		{"add encrypted", "/folio/add", `{"title":"Secret","content":"fv1.abc","encrypted":true}`, true},
		{"add plain", "/folio/add", `{"title":"Plain","encrypted":false}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := a.call(t, "folio", fiber.MethodPost, host, tt.path, tt.body)
			var res map[string]any
			if err := json.Unmarshal(body, &res); status != fiber.StatusOK || err != nil {
				t.Fatalf("status %d body %s err %v", status, body, err)
			}
			if res["encrypted"] != tt.want {
				t.Fatalf("encrypted = %v, want %v (%s)", res["encrypted"], tt.want, body)
			}
		})
	}
}

func TestBrowserSaveCannotSetHistory(t *testing.T) {
	a := newToolsApp(t)
	status, body := a.call(t, "folio", fiber.MethodPost, "tools.api.example.com", "/folio/save",
		`{"id":1,"editor_id":"019ac0de-4a7d-7f53-9a51-0f3c7d2e8b11","version":1,"content":"hi","history":true,"source":"Claude"}`)
	var res map[string]any
	if err := json.Unmarshal(body, &res); status != fiber.StatusOK || err != nil || res["title"] != `history=false source=""` {
		t.Fatalf("status %d body %s err %v", status, body, err)
	}
}

func TestFolioSearchAndHistoryRoutes(t *testing.T) {
	a := newToolsApp(t)
	const host = "tools.api.example.com"
	requests := []struct {
		method, path, body, bad string
	}{
		{fiber.MethodQuery, "/folio/search", `{"query":" cert ","typing":false,"folders":["Private"],"user_id":99}`, `{"query":" c "}`},
		{fiber.MethodQuery, "/folio/versions", `{"id":3}`, `{}`},
		{fiber.MethodQuery, "/folio/version", `{"id":3,"version_id":4}`, `{"id":3}`},
		{fiber.MethodPost, "/folio/version/restore", `{"id":3,"version_id":4,"version":2}`, `{"id":3,"version_id":4}`},
	}
	for _, r := range requests {
		t.Run(r.path, func(t *testing.T) {
			for user, want := range map[string]int{"folio": fiber.StatusOK, "admin": fiber.StatusOK, "stencil": fiber.StatusForbidden, "": fiber.StatusUnauthorized} {
				if got := a.do(t, user, r.method, host, r.path, r.body); got != want {
					t.Errorf("%q: status = %d, want %d", user, got, want)
				}
			}
			if got := a.do(t, "folio", r.method, host, r.path, r.bad); got != fiber.StatusBadRequest {
				t.Errorf("bad request: status = %d", got)
			}
		})
	}

	_, body := a.call(t, "folio", fiber.MethodQuery, host, "/folio/search", requests[0].body)
	var res struct {
		Matches []struct{ Snippet string }
	}
	if err := json.Unmarshal(body, &res); err != nil || len(res.Matches) != 1 {
		t.Fatalf("%s %v", body, err)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(res.Matches[0].Snippet), &sent); err != nil {
		t.Fatal(err)
	}
	if sent["query"] != "cert" || sent["typing"] != true || sent["folders"] != nil || sent["userId"] == float64(99) {
		t.Fatalf("sent %v", sent)
	}
}

func TestFolioPublishRoutes(t *testing.T) {
	a := newToolsApp(t)
	const host = "tools.api.example.com"
	note := `{"id":3}`
	target := `{"target_user_id":5}`
	targetNote := `{"target_user_id":5,"id":3}`

	tests := []struct {
		name   string
		user   string
		method string
		path   string
		body   string
		want   int
	}{
		{"publish with publish permission", "publisher", fiber.MethodPost, "/folio/publish", note, fiber.StatusOK},
		{"publish with folio only", "folio", fiber.MethodPost, "/folio/publish", note, fiber.StatusForbidden},
		{"publish with publish permission only", "publishonly", fiber.MethodPost, "/folio/publish", note, fiber.StatusForbidden},
		{"publish with stencil", "stencil", fiber.MethodPost, "/folio/publish", note, fiber.StatusForbidden},
		{"publish without project access", "stale", fiber.MethodPost, "/folio/publish", note, fiber.StatusForbidden},
		{"publish unauthenticated", "", fiber.MethodPost, "/folio/publish", note, fiber.StatusUnauthorized},
		{"publish as admin", "admin", fiber.MethodPost, "/folio/publish", note, fiber.StatusOK},
		{"publish without id", "publisher", fiber.MethodPost, "/folio/publish", "{}", fiber.StatusBadRequest},
		{"publish with GET", "publisher", fiber.MethodGet, "/folio/publish", "", fiber.StatusNotFound},
		{"unpublish with publish permission", "publisher", fiber.MethodPost, "/folio/unpublish", note, fiber.StatusOK},
		{"unpublish with folio only", "folio", fiber.MethodPost, "/folio/unpublish", note, fiber.StatusForbidden},
		{"unpublish with publish permission only", "publishonly", fiber.MethodPost, "/folio/unpublish", note, fiber.StatusForbidden},
		{"unpublish unauthenticated", "", fiber.MethodPost, "/folio/unpublish", note, fiber.StatusUnauthorized},
		{"unpublish without id", "publisher", fiber.MethodPost, "/folio/unpublish", `{"id":0}`, fiber.StatusBadRequest},
		{"list with folio only", "folio", fiber.MethodGet, "/folio/published", "", fiber.StatusOK},
		{"list with publish permission", "publisher", fiber.MethodGet, "/folio/published", "", fiber.StatusOK},
		{"list with publish permission only", "publishonly", fiber.MethodGet, "/folio/published", "", fiber.StatusForbidden},
		{"list with stencil", "stencil", fiber.MethodGet, "/folio/published", "", fiber.StatusForbidden},
		{"list unauthenticated", "", fiber.MethodGet, "/folio/published", "", fiber.StatusUnauthorized},
		{"list as admin", "admin", fiber.MethodGet, "/folio/published", "", fiber.StatusOK},
		{"admin list as admin", "admin", fiber.MethodQuery, "/admin/folio/published", target, fiber.StatusOK},
		{"admin list as publisher", "publisher", fiber.MethodQuery, "/admin/folio/published", target, fiber.StatusForbidden},
		{"admin list as folio", "folio", fiber.MethodQuery, "/admin/folio/published", target, fiber.StatusForbidden},
		{"admin list unauthenticated", "", fiber.MethodQuery, "/admin/folio/published", target, fiber.StatusUnauthorized},
		{"admin list without target", "admin", fiber.MethodQuery, "/admin/folio/published", "{}", fiber.StatusBadRequest},
		{"admin list all as admin", "admin", fiber.MethodGet, "/admin/folio/published/all", "", fiber.StatusOK},
		{"admin list all as publisher", "publisher", fiber.MethodGet, "/admin/folio/published/all", "", fiber.StatusForbidden},
		{"admin list all as folio", "folio", fiber.MethodGet, "/admin/folio/published/all", "", fiber.StatusForbidden},
		{"admin list all as stencil", "stencil", fiber.MethodGet, "/admin/folio/published/all", "", fiber.StatusForbidden},
		{"admin list all unauthenticated", "", fiber.MethodGet, "/admin/folio/published/all", "", fiber.StatusUnauthorized},
		{"admin list all with POST", "admin", fiber.MethodPost, "/admin/folio/published/all", "{}", fiber.StatusNotFound},
		{"admin unpublish as admin", "admin", fiber.MethodPost, "/admin/folio/unpublish", targetNote, fiber.StatusOK},
		{"admin unpublish as publisher", "publisher", fiber.MethodPost, "/admin/folio/unpublish", targetNote, fiber.StatusForbidden},
		{"admin unpublish as folio", "folio", fiber.MethodPost, "/admin/folio/unpublish", targetNote, fiber.StatusForbidden},
		{"admin unpublish without id", "admin", fiber.MethodPost, "/admin/folio/unpublish", target, fiber.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := a.do(t, tt.user, tt.method, host, tt.path, tt.body); got != tt.want {
				t.Fatalf("status = %d, want %d", got, tt.want)
			}
		})
	}
	if got := a.do(t, "publisher", fiber.MethodPost, "manager.api.example.com", "/folio/publish", note); got != fiber.StatusNotFound {
		t.Fatalf("publish on manager host: %d", got)
	}

	t.Run("publish shape", func(t *testing.T) {
		status, body := a.call(t, "publisher", fiber.MethodPost, host, "/folio/publish", note)
		var got map[string]any
		if err := json.Unmarshal(body, &got); status != fiber.StatusOK || err != nil {
			t.Fatalf("status %d body %s err %v", status, body, err)
		}
		id := "6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11"
		if len(got) != 2 || got["public_id"] != id || !strings.HasPrefix(got["url"].(string), "https://folio.adityapunmiya.com/"+id+"?user=") || !strings.HasSuffix(got["url"].(string), "&note=3") {
			t.Fatalf("body %s", body)
		}
	})

	t.Run("list shape", func(t *testing.T) {
		status, body := a.call(t, "folio", fiber.MethodGet, host, "/folio/published", "")
		want := `{"publishing_enabled":true,"notes":[{"id":3,"public_id":"6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11","url":"https://folio.adityapunmiya.com/6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11","title":"Plan","folder":"","published_at":"2026-12-01T10:00:00Z","outdated":false}]}`
		if status != fiber.StatusOK || !sameJSON(body, want) {
			t.Fatalf("status %d body %s", status, body)
		}
		status, body = a.call(t, "admin", fiber.MethodQuery, host, "/admin/folio/published", target)
		if status != fiber.StatusOK || !sameJSON(body, `{"publishing_enabled":false,"notes":[]}`) {
			t.Fatalf("admin list status %d body %s", status, body)
		}
		status, body = a.call(t, "admin", fiber.MethodGet, host, "/admin/folio/published/all", "")
		want = `{"publishing_enabled":true,"notes":[{"user_id":42,"id":3,"public_id":"6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11","url":"https://folio.adityapunmiya.com/6f1c2b9e-4a7d-4f53-9a51-0f3c7d2e8b11","title":"Plan","folder":"work","published_at":"2026-12-01T10:00:00Z","outdated":true}]}`
		if status != fiber.StatusOK || !sameJSON(body, want) {
			t.Fatalf("admin list all status %d body %s", status, body)
		}
	})

	t.Run("passthrough", func(t *testing.T) {
		status, body := a.call(t, "admin", fiber.MethodPost, host, "/admin/folio/unpublish", targetNote)
		var res struct {
			Message string `json:"message"`
		}
		if err := json.Unmarshal(body, &res); status != fiber.StatusOK || err != nil {
			t.Fatalf("status %d body %s err %v", status, body, err)
		}
		var got tools.AdminUnpublishRequest
		if err := protojson.Unmarshal([]byte(res.Message), &got); err != nil {
			t.Fatal(err)
		}
		if got.GetUserId() <= 0 || got.GetTargetUserId() != 5 || got.GetId() != 3 {
			t.Fatalf("upstream got %v", &got)
		}
	})
}

func TestFolioPublishLimit(t *testing.T) {
	a := newToolsApp(t)
	const host = "tools.api.example.com"
	for i := range 30 {
		res, body := a.raw(t, "publisher", fiber.MethodPost, host, "/folio/publish", `{"id":3}`)
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("publish %d: status %d body %s", i+1, res.StatusCode, body)
		}
		if i == 0 && res.Header.Get("X-RateLimit-Limit") != "30" {
			t.Fatalf("limit header %q", res.Header.Get("X-RateLimit-Limit"))
		}
	}
	res, body := a.raw(t, "publisher", fiber.MethodPost, host, "/folio/publish", `{"id":3}`)
	if res.StatusCode != fiber.StatusTooManyRequests || res.Header.Get(fiber.HeaderRetryAfter) == "" || string(body) != "Too many publish requests, try again later" {
		t.Fatalf("31st publish: status %d body %s", res.StatusCode, body)
	}
	if got := a.do(t, "publisher", fiber.MethodPost, host, "/folio/unpublish", `{"id":3}`); got != fiber.StatusOK {
		t.Fatalf("unpublish after the publish limit: %d", got)
	}
	if got := a.do(t, "publisher", fiber.MethodGet, host, "/folio/published", ""); got != fiber.StatusOK {
		t.Fatalf("list after the publish limit: %d", got)
	}
}

func sameJSON(got []byte, want string) bool {
	var g, w any
	if json.Unmarshal(got, &g) != nil || json.Unmarshal([]byte(want), &w) != nil {
		return false
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	return string(gb) == string(wb)
}
