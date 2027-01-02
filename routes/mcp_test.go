package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"gateway/grpc/clients"
	"gateway/internal/config"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/Aditya-0011/infra-common/contracts/go/tools"
	"github.com/gofiber/fiber/v3"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type tokenAuth struct {
	auth.AuthServiceClient
	mu     sync.Mutex
	tokens map[string]*auth.AccessTokenIdentity
}

func (f *tokenAuth) ValidateAccessToken(_ context.Context, in *auth.ValidateAccessTokenRequest, _ ...grpc.CallOption) (*auth.AccessTokenIdentity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, ok := f.tokens[in.GetToken()]; ok {
		return id, nil
	}
	return nil, status.Error(codes.NotFound, "Invalid or expired access token")
}

type memoryFolio struct {
	tools.FolioServiceClient
	mu    sync.Mutex
	owner int32
	notes map[int32]*tools.Note
	locks map[int32]*tools.NoteLock
	saves []*tools.SaveNoteRequest
	finds []*tools.SearchNotesRequest
}

func (f *memoryFolio) SearchNotes(_ context.Context, in *tools.SearchNotesRequest, _ ...grpc.CallOption) (*tools.SearchNotesResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finds = append(f.finds, in)
	res := &tools.SearchNotesResponse{}
	for _, id := range slices.Sorted(maps.Keys(f.notes)) {
		res.Matches = append(res.Matches, &tools.NoteMatch{Note: f.notes[id].GetSummary(), Snippet: "one \x02two\x03"})
	}
	return res, nil
}

func (f *memoryFolio) note(user, id int32) (*tools.Note, error) {
	n, ok := f.notes[id]
	if !ok || user != f.owner {
		return nil, status.Error(codes.NotFound, "Note not found")
	}
	return n, nil
}

func (f *memoryFolio) ListNotes(_ context.Context, in *tools.SimpleRequest, _ ...grpc.CallOption) (*tools.ListNotesResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	res := &tools.ListNotesResponse{}
	if in.GetUserId() == f.owner {
		for _, n := range f.notes {
			res.Notes = append(res.Notes, n.GetSummary())
		}
	}
	return res, nil
}

func (f *memoryFolio) GetNote(_ context.Context, in *tools.GetNoteRequest, _ ...grpc.CallOption) (*tools.Note, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.note(in.GetUserId(), in.GetId())
}

func (f *memoryFolio) CreateNote(_ context.Context, in *tools.CreateNoteRequest, _ ...grpc.CallOption) (*tools.NoteSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := int32(100 + len(f.notes))
	f.notes[id] = newNote(id, in.GetFolder(), in.GetTitle(), in.GetContent(), in.GetEncrypted())
	return f.notes[id].GetSummary(), nil
}

func (f *memoryFolio) LockNote(_ context.Context, in *tools.LockNoteRequest, _ ...grpc.CallOption) (*tools.LockNoteResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.note(in.GetUserId(), in.GetId())
	if err != nil {
		return nil, err
	}
	if holder := f.locks[in.GetId()]; holder != nil && !in.GetTakeOver() {
		return &tools.LockNoteResponse{Lock: holder, Version: n.GetSummary().GetVersion()}, nil
	}
	f.locks[in.GetId()] = &tools.NoteLock{EditorId: in.GetEditorId(), EditorLabel: in.GetEditorLabel()}
	return &tools.LockNoteResponse{Acquired: true, Version: n.GetSummary().GetVersion()}, nil
}

func (f *memoryFolio) ReleaseNote(_ context.Context, in *tools.ReleaseNoteRequest, _ ...grpc.CallOption) (*tools.SimpleResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.locks[in.GetId()].GetEditorId() == in.GetEditorId() {
		delete(f.locks, in.GetId())
	}
	return &tools.SimpleResponse{}, nil
}

func (f *memoryFolio) SaveNote(_ context.Context, in *tools.SaveNoteRequest, _ ...grpc.CallOption) (*tools.NoteSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.note(in.GetUserId(), in.GetId())
	if err != nil {
		return nil, err
	}
	if f.locks[in.GetId()].GetEditorId() != in.GetEditorId() || n.GetSummary().GetVersion() != in.GetVersion() {
		return nil, status.Error(codes.Aborted, "This note was changed elsewhere.")
	}
	f.saves = append(f.saves, in)
	n.Content = in.GetContent()
	n.Summary.Version++
	return n.GetSummary(), nil
}

func (f *memoryFolio) RenameNote(_ context.Context, in *tools.RenameNoteRequest, _ ...grpc.CallOption) (*tools.NoteSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.note(in.GetUserId(), in.GetId())
	if err != nil {
		return nil, err
	}
	n.Summary.Folder, n.Summary.Title = in.GetFolder(), in.GetTitle()
	return n.GetSummary(), nil
}

func (f *memoryFolio) PublishNote(_ context.Context, in *tools.PublishNoteRequest, _ ...grpc.CallOption) (*tools.PublishNoteResponse, error) {
	return &tools.PublishNoteResponse{Url: fmt.Sprintf("https://folio.example/%d", in.GetId())}, nil
}

func (f *memoryFolio) UnpublishNote(context.Context, *tools.UnpublishNoteRequest, ...grpc.CallOption) (*tools.SimpleResponse, error) {
	return &tools.SimpleResponse{Message: "Note unpublished successfully"}, nil
}

func newNote(id int32, folder, title, content string, encrypted bool) *tools.Note {
	return &tools.Note{
		Summary:   &tools.NoteSummary{Id: id, Folder: folder, Title: title, Version: 1, Encrypted: encrypted, UpdatedAt: timestamppb.Now()},
		Content:   content,
		Encrypted: encrypted,
	}
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	r.Header.Set("X-Forwarded-For", fmt.Sprintf("10.%d.%d.%d", rand.IntN(256), rand.IntN(256), rand.IntN(256)))
	return http.DefaultTransport.RoundTrip(r)
}

type mcpApp struct {
	url   string
	folio *memoryFolio
	auth  *tokenAuth
}

func newMCPApp(t *testing.T) *mcpApp {
	t.Helper()
	store := testStore(t)
	owner := int32(1_000_000 + rand.IntN(1_000_000_000))
	a := &mcpApp{
		folio: &memoryFolio{owner: owner, locks: map[int32]*tools.NoteLock{}, notes: map[int32]*tools.Note{
			1: newNote(1, "AI", "Plan", "one two two\n", false),
			2: newNote(2, "Private", "Diary", "dear diary", false),
			3: newNote(3, "AI", "Sealed", "fv1.secret", true),
			4: newNote(4, "AIRPORT", "Trip", "gate 4", false),
			5: newNote(5, "AI/Deep", "Nested", "héllo wörld", false),
		}},
		auth: &tokenAuth{tokens: map[string]*auth.AccessTokenIdentity{}},
	}
	app := fiber.New(fiber.Config{
		ProxyHeader: fiber.HeaderXForwardedFor, TrustProxy: true, TrustProxyConfig: fiber.TrustProxyConfig{Loopback: true},
	})
	cfg := config.Config{Dev: true, AllowedOrigins: []string{toolsOrigin}}
	if err := Setup(app, cfg, store, &clients.Clients{Auth: a.auth, ToolsFolio: a.folio, ToolsStencil: fakeStencil{}}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = app.Shutdown() })
	a.url = "http://" + ln.Addr().String() + "/mcp"
	return a
}

func (a *mcpApp) token(name string, permissions, scopes, folders []string) bearer {
	a.auth.mu.Lock()
	defer a.auth.mu.Unlock()
	a.auth.tokens[name] = &auth.AccessTokenIdentity{
		TokenId: 1, Name: "Name of " + name, Scopes: scopes, Folders: folders,
		Identity: &auth.Identity{UserId: a.folio.owner, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}, Permissions: permissions},
	}
	return bearer(name)
}

func (a *mcpApp) connect(t *testing.T, token bearer) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: a.url, HTTPClient: &http.Client{Transport: token}, DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (map[string]any, string) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, err.Error()
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		return nil, text
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	return out, ""
}

func wantError(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, want string) {
	t.Helper()
	if _, msg := callTool(t, cs, name, args); !strings.Contains(msg, want) || msg == "" {
		t.Errorf("%s%v: error %q, want it to contain %q", name, args, msg, want)
	}
}

func wantOK(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	out, msg := callTool(t, cs, name, args)
	if msg != "" {
		t.Fatalf("%s%v: %s", name, args, msg)
	}
	return out
}

var (
	folioOnly = []string{"tools.folio"}
	publisher = []string{"tools.folio", "tools.folio-publish"}
	allScopes = []string{"folio.read", "folio.create", "folio.edit", "folio.organise", "folio.publish"}
)

func TestMCPToolsFollowPermissions(t *testing.T) {
	a := newMCPApp(t)
	calls := map[string]map[string]any{
		"get_context":     {},
		"search_notes":    {"query": "one"},
		"list_notes":      {},
		"read_note":       {"id": 1},
		"create_note":     {"title": "New", "content": "x"},
		"append_to_note":  {"id": 1, "content": "x"},
		"replace_in_note": {"id": 1, "old_text": "one", "new_text": "1"},
		"rewrite_note":    {"id": 1, "version": 1, "content": "x"},
		"move_note":       {"id": 1, "title": "Moved"},
		"publish_note":    {"id": 1},
		"unpublish_note":  {"id": 1},
	}
	edit := []string{"append_to_note", "replace_in_note", "rewrite_note"}
	tests := []struct {
		name        string
		permissions []string
		scopes      []string
		want        []string
	}{
		{"read", folioOnly, []string{"folio.read"}, []string{"get_context", "list_notes", "read_note", "search_notes"}},
		{"create", folioOnly, []string{"folio.create"}, []string{"create_note"}},
		{"edit", folioOnly, []string{"folio.edit"}, edit},
		{"organise", folioOnly, []string{"folio.organise"}, []string{"move_note"}},
		{"publish", publisher, []string{"folio.publish"}, []string{"publish_note", "unpublish_note"}},
		{"publish without the account permission", folioOnly, []string{"folio.read", "folio.publish"}, []string{"get_context", "list_notes", "read_note", "search_notes"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs := a.connect(t, a.token("t-"+tt.name, tt.permissions, tt.scopes, nil))
			list, err := cs.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, tool := range list.Tools {
				got = append(got, tool.Name)
				if tool.Annotations == nil || tool.Annotations.ReadOnlyHint != slices.Contains([]string{"get_context", "list_notes", "read_note", "search_notes"}, tool.Name) {
					t.Errorf("%s has wrong annotations", tool.Name)
				}
			}
			slices.Sort(got)
			slices.Sort(tt.want)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("tools = %v, want %v", got, tt.want)
			}
			for name, args := range calls {
				if !slices.Contains(tt.want, name) {
					wantError(t, cs, name, args, "unknown tool")
				}
			}
		})
	}
}

func TestMCPFolderLimit(t *testing.T) {
	a := newMCPApp(t)
	cs := a.connect(t, a.token("limited", publisher, allScopes, []string{"AI"}))

	out := wantOK(t, cs, "list_notes", nil)
	var titles []string
	for _, n := range out["notes"].([]any) {
		titles = append(titles, n.(map[string]any)["title"].(string))
	}
	slices.Sort(titles)
	if !slices.Equal(titles, []string{"Nested", "Plan"}) {
		t.Fatalf("listed %v", titles)
	}
	for _, id := range []int{2, 4} {
		wantError(t, cs, "read_note", map[string]any{"id": id}, "note not found")
		wantError(t, cs, "append_to_note", map[string]any{"id": id, "content": "x"}, "note not found")
		wantError(t, cs, "move_note", map[string]any{"id": id, "folder": "AI"}, "note not found")
		wantError(t, cs, "publish_note", map[string]any{"id": id}, "note not found")
		wantError(t, cs, "unpublish_note", map[string]any{"id": id}, "note not found")
	}
	wantError(t, cs, "create_note", map[string]any{"title": "x", "content": "x"}, "isn't allowed")
	wantError(t, cs, "create_note", map[string]any{"title": "x", "folder": "AIRPORT", "content": "x"}, "isn't allowed")
	wantError(t, cs, "move_note", map[string]any{"id": 1, "folder": "Private"}, "isn't allowed")
	wantError(t, cs, "move_note", map[string]any{"id": 1, "folder": ""}, "isn't allowed")
	wantOK(t, cs, "create_note", map[string]any{"title": "x", "folder": "/AI/New/", "content": "x"})
	wantOK(t, cs, "move_note", map[string]any{"id": 1, "folder": "AI/Deep"})
}

func TestMCPEncryptedNotesAreOutOfReach(t *testing.T) {
	a := newMCPApp(t)
	cs := a.connect(t, a.token("all", publisher, allScopes, nil))
	out := wantOK(t, cs, "list_notes", nil)
	if out["total"].(float64) != 4 {
		t.Fatalf("total = %v, want the 4 plain notes", out["total"])
	}
	for name, args := range map[string]map[string]any{
		"read_note":       {"id": 3},
		"append_to_note":  {"id": 3, "content": "x"},
		"replace_in_note": {"id": 3, "old_text": "fv1", "new_text": "x"},
		"rewrite_note":    {"id": 3, "version": 1, "content": "x"},
		"move_note":       {"id": 3, "title": "x"},
		"publish_note":    {"id": 3},
		"unpublish_note":  {"id": 3},
	} {
		wantError(t, cs, name, args, "encrypted")
	}
	if n := a.folio.notes[3]; n.GetContent() != "fv1.secret" || n.GetSummary().GetTitle() != "Sealed" || len(a.folio.locks) != 0 {
		t.Fatalf("encrypted note was touched: %v", n)
	}
}

func TestMCPEditing(t *testing.T) {
	a := newMCPApp(t)
	cs := a.connect(t, a.token("all", publisher, allScopes, nil))

	wantError(t, cs, "replace_in_note", map[string]any{"id": 1, "old_text": "two", "new_text": "2"}, "more than once")
	wantError(t, cs, "replace_in_note", map[string]any{"id": 1, "old_text": "nope", "new_text": "2"}, "doesn't occur")
	wantOK(t, cs, "replace_in_note", map[string]any{"id": 1, "old_text": "one two", "new_text": "1"})
	wantOK(t, cs, "append_to_note", map[string]any{"id": 1, "content": "end"})
	read := wantOK(t, cs, "read_note", map[string]any{"id": 1})
	if read["content"] != "1 two\n\nend" {
		t.Fatalf("content = %q", read["content"])
	}
	wantError(t, cs, "rewrite_note", map[string]any{"id": 1, "version": 1, "content": "x"}, "changed since")
	wantOK(t, cs, "rewrite_note", map[string]any{"id": 1, "version": 3, "content": "fresh"})
	if len(a.folio.locks) != 0 {
		t.Fatalf("locks left behind: %v", a.folio.locks)
	}

	a.folio.locks[1] = &tools.NoteLock{EditorId: "someone", EditorLabel: "Firefox on Linux"}
	wantError(t, cs, "append_to_note", map[string]any{"id": 1, "content": "x"}, "Firefox on Linux")
	if a.folio.notes[1].GetContent() != "fresh" || a.folio.locks[1].GetEditorId() != "someone" {
		t.Fatal("a note open elsewhere was changed or its lock was taken")
	}

	part := wantOK(t, cs, "read_note", map[string]any{"id": 5, "limit": 5})
	if part["content"] != "héllo" || part["next_offset"].(float64) != 5 {
		t.Fatalf("first part = %v", part)
	}
	part = wantOK(t, cs, "read_note", map[string]any{"id": 5, "offset": 5})
	if part["content"] != " wörld" || part["next_offset"] != nil {
		t.Fatalf("second part = %v", part)
	}
}

func TestMCPEditsKeepHistory(t *testing.T) {
	a := newMCPApp(t)
	cs := a.connect(t, a.token("claude", folioOnly, allScopes, nil))
	wantOK(t, cs, "append_to_note", map[string]any{"id": 1, "content": "end"})
	wantOK(t, cs, "replace_in_note", map[string]any{"id": 1, "old_text": "end", "new_text": "fin"})
	wantOK(t, cs, "rewrite_note", map[string]any{"id": 1, "version": 3, "content": "fresh"})
	if len(a.folio.saves) != 3 {
		t.Fatalf("%d saves, want 3", len(a.folio.saves))
	}
	for _, save := range a.folio.saves {
		if !save.GetHistory() || save.GetSource() != "Name of claude" {
			t.Fatalf("save history = %v, source = %q", save.GetHistory(), save.GetSource())
		}
	}
}

func TestMCPSearch(t *testing.T) {
	a := newMCPApp(t)
	all := a.connect(t, a.token("all", folioOnly, allScopes, nil))
	limited := a.connect(t, a.token("limited", folioOnly, allScopes, []string{"AI/Deep", "Private"}))

	ids := func(out map[string]any) []int {
		var got []int
		for _, n := range out["notes"].([]any) {
			note := n.(map[string]any)
			if note["extract"] != "one two" {
				t.Fatalf("extract = %q", note["extract"])
			}
			got = append(got, int(note["id"].(float64)))
		}
		return got
	}
	for _, c := range []struct {
		name    string
		cs      *mcp.ClientSession
		folder  string
		folders []string
		want    []int
	}{
		{"no limits, encrypted note dropped", all, "", nil, []int{1, 2, 4, 5}},
		{"one folder", all, "/AI/", []string{"AI"}, []int{1, 2, 4, 5}},
		{"limited connection", limited, "", []string{"AI/Deep", "Private"}, []int{2, 5}},
		{"folder above an allowed one", limited, "AI", []string{"AI/Deep"}, []int{2, 5}},
		{"folder inside an allowed one", limited, "Private/Old", []string{"Private/Old"}, []int{2, 5}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := ids(wantOK(t, c.cs, "search_notes", map[string]any{"query": " two ", "folder": c.folder}))
			sent := a.folio.finds[len(a.folio.finds)-1]
			if !slices.Equal(got, c.want) || !slices.Equal(sent.GetFolders(), c.folders) || sent.GetTyping() || sent.GetQuery() != "two" {
				t.Fatalf("ids = %v, sent %v", got, sent)
			}
		})
	}

	before := len(a.folio.finds)
	if got := ids(wantOK(t, limited, "search_notes", map[string]any{"query": "two", "folder": "AIRPORT"})); len(got) != 0 {
		t.Fatalf("a folder outside the limit returned %v", got)
	}
	wantError(t, all, "search_notes", map[string]any{"query": " x "}, "2 to 200")
	wantError(t, all, "search_notes", map[string]any{"query": strings.Repeat("x", 201)}, "2 to 200")
	if len(a.folio.finds) != before {
		t.Fatal("a refused search still reached the service")
	}
}

func TestMCPStartHere(t *testing.T) {
	a := newMCPApp(t)
	a.folio.notes[10] = newNote(10, "", "Start Here", "be brief", false)
	a.folio.notes[11] = newNote(11, "AI", "start here", strings.Repeat("é", 20_001), false)
	a.folio.notes[12] = newNote(12, "AI/Deep", "Start Here", "too deep", false)
	a.folio.notes[13] = newNote(13, "Private", "Start Here", "fv1.secret", true)

	found := func(cs *mcp.ClientSession) (map[int]map[string]any, []int) {
		out := wantOK(t, cs, "get_context", nil)
		notes := map[int]map[string]any{}
		for _, n := range out["start_here"].([]any) {
			note := n.(map[string]any)
			notes[int(note["id"].(float64))] = note
		}
		var recent []int
		for _, n := range out["recent"].([]any) {
			recent = append(recent, int(n.(map[string]any)["id"].(float64)))
		}
		slices.Sort(recent)
		return notes, recent
	}

	all := a.connect(t, a.token("all", folioOnly, allScopes, nil))
	notes, recent := found(all)
	if len(notes) != 1 || notes[10]["content"] != "be brief" || notes[10]["more"] != nil || !slices.Equal(recent, []int{1, 2, 4, 5}) {
		t.Fatalf("context = %v, recent %v", notes, recent)
	}
	notes, recent = found(a.connect(t, a.token("limited", folioOnly, allScopes, []string{"AI", "Private"})))
	if len(notes) != 1 || notes[11]["more"] != true || len([]rune(notes[11]["content"].(string))) != 20_000 || !slices.Equal(recent, []int{1, 2, 5}) {
		t.Fatalf("limited context has %d notes, recent %v", len(notes), recent)
	}

	const refused = "written by the user"
	for _, id := range []int{10, 11, 12} {
		wantError(t, all, "append_to_note", map[string]any{"id": id, "content": "x"}, refused)
		wantError(t, all, "replace_in_note", map[string]any{"id": id, "old_text": "e", "new_text": "x"}, refused)
		wantError(t, all, "rewrite_note", map[string]any{"id": id, "version": 1, "content": "x"}, refused)
		wantError(t, all, "move_note", map[string]any{"id": id, "title": "Old"}, refused)
	}
	wantError(t, all, "move_note", map[string]any{"id": 1, "title": "START  here"}, refused)
	wantError(t, all, "create_note", map[string]any{"title": " Start Here ", "content": "x"}, refused)
	wantOK(t, all, "read_note", map[string]any{"id": 10})
	if len(a.folio.saves) != 0 || len(a.folio.locks) != 0 {
		t.Fatalf("saves %v, locks %v", a.folio.saves, a.folio.locks)
	}
}

func TestMCPParallelEditsAllLand(t *testing.T) {
	a := newMCPApp(t)
	cs := a.connect(t, a.token("all", publisher, allScopes, nil))
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if _, msg := callTool(t, cs, "append_to_note", map[string]any{"id": 1, "content": fmt.Sprintf("part-%d", i)}); msg != "" {
				t.Errorf("append %d: %s", i, msg)
			}
		})
	}
	wg.Wait()
	for i := range 8 {
		if !strings.Contains(a.folio.notes[1].GetContent(), fmt.Sprintf("part-%d", i)) {
			t.Errorf("part-%d is missing", i)
		}
	}
}

func TestMCPAuthentication(t *testing.T) {
	a := newMCPApp(t)
	good := a.token("good", folioOnly, allScopes, nil)
	a.token("nofolio", []string{"tools.stencil"}, allScopes, nil)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`

	tests := []struct {
		name    string
		method  string
		headers map[string]string
		want    int
	}{
		{"valid token", http.MethodPost, map[string]string{"Authorization": "Bearer " + string(good)}, http.StatusOK},
		{"no token", http.MethodPost, nil, http.StatusUnauthorized},
		{"unknown token", http.MethodPost, map[string]string{"Authorization": "Bearer nope"}, http.StatusUnauthorized},
		{"session cookie", http.MethodPost, map[string]string{"Cookie": "__Secure-session=1.abc"}, http.StatusUnauthorized},
		{"api key", http.MethodPost, map[string]string{"X-API-KEY": string(good)}, http.StatusUnauthorized},
		{"account without folio", http.MethodPost, map[string]string{"Authorization": "Bearer nofolio"}, http.StatusForbidden},
		{"foreign origin", http.MethodPost, map[string]string{"Authorization": "Bearer " + string(good), "Origin": "https://evil.example"}, http.StatusForbidden},
		{"get", http.MethodGet, map[string]string{"Authorization": "Bearer " + string(good)}, http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), tt.method, a.url, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			for k, v := range tt.headers {
				req.Header.Set(k, v)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != tt.want {
				t.Fatalf("status = %d, want %d", res.StatusCode, tt.want)
			}
			if tt.want == http.StatusUnauthorized && !strings.HasPrefix(res.Header.Get("WWW-Authenticate"), `Bearer resource_metadata="`) {
				t.Fatal("missing WWW-Authenticate header")
			}
		})
	}

	for _, path := range []string{"/folio/list", "/stencil/list", "/key", "/tokens", "/admin/users"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, strings.TrimSuffix(a.url, "/mcp")+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(func() *http.Request { req.Header.Set("Authorization", "Bearer "+string(good)); return req }())
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("token on %s: status %d, want 401", path, res.StatusCode)
		}
	}
}

func TestMCPAcceptsOlderProtocolVersions(t *testing.T) {
	a := newMCPApp(t)
	token := a.token("old", folioOnly, []string{"folio.read"}, nil)
	client := &http.Client{Transport: token}
	for _, version := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"} {
		t.Run(version, func(t *testing.T) {
			send := func(body string) string {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, a.url, strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")
				if !strings.Contains(body, "initialize") && version >= "2025-06-18" {
					req.Header.Set("MCP-Protocol-Version", version)
				}
				res, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				out, err := io.ReadAll(res.Body)
				if err != nil || res.StatusCode != http.StatusOK {
					t.Fatalf("status %d, body %s, err %v", res.StatusCode, out, err)
				}
				return string(out)
			}
			init := send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + version + `","capabilities":{},"clientInfo":{"name":"other-client","version":"1"}}}`)
			if !strings.Contains(init, `"protocolVersion":"`+version+`"`) {
				t.Fatalf("negotiated another version: %s", init)
			}
			if out := send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_note","arguments":{"id":1}}}`); !strings.Contains(out, "one two two") {
				t.Fatalf("tool call failed: %s", out)
			}
		})
	}
}

func TestMCPRevocationIsImmediate(t *testing.T) {
	a := newMCPApp(t)
	token := a.token("short", folioOnly, []string{"folio.read"}, nil)
	cs := a.connect(t, token)
	wantOK(t, cs, "list_notes", nil)

	a.token("short", folioOnly, []string{"folio.create"}, nil)
	wantError(t, cs, "list_notes", nil, "unknown tool")

	a.auth.mu.Lock()
	delete(a.auth.tokens, "short")
	a.auth.mu.Unlock()
	if _, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "create_note", Arguments: map[string]any{"title": "x", "content": "x"}}); err == nil {
		t.Fatal("a revoked token still works")
	}
}

func TestMCPPublishLimitIsShared(t *testing.T) {
	a := newMCPApp(t)
	cs := a.connect(t, a.token("all", publisher, allScopes, nil))
	for range 30 {
		wantOK(t, cs, "publish_note", map[string]any{"id": 1})
	}
	wantError(t, cs, "publish_note", map[string]any{"id": 1}, "Too many publish requests")
}
