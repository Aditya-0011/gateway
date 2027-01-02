package routes

import (
	"context"
	"io"
	"math/rand/v2"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"gateway/db"
	"gateway/grpc/clients"
	"gateway/internal/config"
	"gateway/schema"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/Aditya-0011/infra-common/contracts/go/manager"
	"github.com/Aditya-0011/infra-common/contracts/go/tools"
	"github.com/Aditya-0011/infra-common/contracts/go/wallet"
	"github.com/bytedance/sonic"
	"github.com/gofiber/fiber/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const consoleOrigin = "https://console.example.com"

type recorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *recorder) add(call string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
}

func (r *recorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	calls := r.calls
	r.calls = nil
	return calls
}

type purgeAuth struct {
	identityAuth
	rec   *recorder
	mu    sync.Mutex
	users map[int32]*auth.User
}

func (f *purgeAuth) ListUsers(context.Context, *auth.UserRequest, ...grpc.CallOption) (*auth.UsersResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	res := &auth.UsersResponse{}
	for _, u := range f.users {
		res.Users = append(res.Users, u)
	}
	return res, nil
}

func (f *purgeAuth) SetUserStatus(_ context.Context, in *auth.SetUserStatusRequest, _ ...grpc.CallOption) (*auth.SimpleResponse, error) {
	f.rec.add("disable")
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[in.GetTargetUserId()]
	switch {
	case !ok:
		return nil, status.Error(codes.NotFound, "User not found")
	case u.GetRole() == auth.Role_ROLE_ADMIN:
		return nil, status.Error(codes.InvalidArgument, "This action is not allowed on the administrator account")
	}
	u.Status = in.GetStatus()
	return &auth.SimpleResponse{Message: "User disabled"}, nil
}

func (f *purgeAuth) DeleteUser(_ context.Context, in *auth.TargetUserRequest, _ ...grpc.CallOption) (*auth.SimpleResponse, error) {
	f.rec.add("delete")
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.users[in.GetTargetUserId()]; !ok {
		return nil, status.Error(codes.NotFound, "User not found")
	}
	delete(f.users, in.GetTargetUserId())
	return &auth.SimpleResponse{Message: "User deleted"}, nil
}

func (f *purgeAuth) user(id int32) *auth.User {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.users[id]
}

type dataState struct {
	name    string
	rec     *recorder
	mu      sync.Mutex
	fail    bool
	ids     []int32
	targets []int32
}

func (d *dataState) setFail(fail bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fail = fail
}

func (d *dataState) purge(target int32) error {
	d.rec.add("purge:" + d.name)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail {
		return status.Error(codes.Internal, "Internal server error")
	}
	d.targets = append(d.targets, target)
	return nil
}

func (d *dataState) list() ([]int32, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail {
		return nil, status.Error(codes.Unavailable, "connection refused")
	}
	return slices.Clone(d.ids), nil
}

type fakeManagerData struct {
	manager.UserDataServiceClient
	*dataState
}

func (f fakeManagerData) PurgeUser(_ context.Context, in *manager.PurgeUserRequest, _ ...grpc.CallOption) (*manager.SimpleResponse, error) {
	return &manager.SimpleResponse{}, f.purge(in.GetTargetUserId())
}

func (f fakeManagerData) ListUserIds(context.Context, *manager.ListUserIdsRequest, ...grpc.CallOption) (*manager.UserIdsResponse, error) {
	ids, err := f.list()
	return &manager.UserIdsResponse{UserIds: ids}, err
}

type fakeWalletData struct {
	wallet.UserDataServiceClient
	*dataState
}

func (f fakeWalletData) PurgeUser(_ context.Context, in *wallet.PurgeUserRequest, _ ...grpc.CallOption) (*wallet.SimpleResponse, error) {
	return &wallet.SimpleResponse{}, f.purge(in.GetTargetUserId())
}

func (f fakeWalletData) ListUserIds(context.Context, *wallet.ListUserIdsRequest, ...grpc.CallOption) (*wallet.UserIdsResponse, error) {
	ids, err := f.list()
	return &wallet.UserIdsResponse{UserIds: ids}, err
}

type fakeToolsData struct {
	tools.UserDataServiceClient
	*dataState
}

func (f fakeToolsData) PurgeUser(_ context.Context, in *tools.PurgeUserRequest, _ ...grpc.CallOption) (*tools.SimpleResponse, error) {
	return &tools.SimpleResponse{}, f.purge(in.GetTargetUserId())
}

func (f fakeToolsData) ListUserIds(context.Context, *tools.ListUserIdsRequest, ...grpc.CallOption) (*tools.UserIdsResponse, error) {
	ids, err := f.list()
	return &tools.UserIdsResponse{UserIds: ids}, err
}

type purgeApp struct {
	app     *fiber.App
	cookies map[string]string
	ids     map[string]int32
	rec     *recorder
	auth    *purgeAuth
	data    map[string]*dataState
}

func newPurgeApp(t *testing.T) *purgeApp {
	t.Helper()
	store := testStore(t)
	base := int32(1_000_000 + rand.IntN(1_000_000_000))
	rec := &recorder{}
	a := &purgeApp{
		app:     fiber.New(),
		cookies: map[string]string{},
		ids:     map[string]int32{},
		rec:     rec,
		data:    map[string]*dataState{},
	}

	accounts := map[string]auth.Role{
		"admin":  auth.Role_ROLE_ADMIN,
		"tenant": auth.Role_ROLE_TENANT,
		"victim": auth.Role_ROLE_TENANT,
		"other":  auth.Role_ROLE_ADMIN,
	}
	a.auth = &purgeAuth{identityAuth: identityAuth{identities: map[int32]*auth.Identity{}}, rec: rec, users: map[int32]*auth.User{}}
	next := base
	for _, name := range []string{"admin", "tenant", "victim", "other"} {
		id := next
		next++
		a.ids[name] = id
		a.auth.identities[id] = &auth.Identity{UserId: id, Role: accounts[name]}
		a.auth.users[id] = &auth.User{Id: id, Role: accounts[name], Status: auth.UserStatus_USER_STATUS_ACTIVE}
		value, _, err := store.CreateSession(context.Background(), int(id), db.SessionMeta{IP: "127.0.0.1"})
		if err != nil {
			t.Fatal(err)
		}
		a.cookies[name] = value
	}

	for _, name := range []string{"manager", "wallet", "tools"} {
		a.data[name] = &dataState{name: name, rec: rec}
	}
	cfg := config.Config{APIDomain: "api.example.com", AllowedOrigins: []string{consoleOrigin}}
	cl := &clients.Clients{
		Auth:        a.auth,
		ManagerData: fakeManagerData{dataState: a.data["manager"]},
		WalletData:  fakeWalletData{dataState: a.data["wallet"]},
		ToolsData:   fakeToolsData{dataState: a.data["tools"]},
	}
	if err := Setup(a.app, cfg, store, cl); err != nil {
		t.Fatal(err)
	}
	return a
}

func (a *purgeApp) do(t *testing.T, user, method, path, body string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(method, "http://auth.api.example.com"+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	}
	req.Header.Set(fiber.HeaderOrigin, consoleOrigin)
	req.Header.Set(fiber.HeaderCookie, "__Secure-session="+a.cookies[user])
	res, err := a.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, data
}

func (a *purgeApp) deleteUser(t *testing.T, user string, target int32) (int, []byte) {
	t.Helper()
	return a.do(t, user, fiber.MethodPost, "/admin/users/delete", `{"target_user_id":`+strconv.Itoa(int(target))+`}`)
}

func assertDeleteOrder(t *testing.T, calls []string, wantDelete bool) {
	t.Helper()
	want := 5
	if !wantDelete {
		want = 4
	}
	if len(calls) != want || calls[0] != "disable" {
		t.Fatalf("calls = %v, want disable, three purges%s", calls, map[bool]string{true: ", delete", false: ""}[wantDelete])
	}
	purges := slices.Clone(calls[1:4])
	slices.Sort(purges)
	if !slices.Equal(purges, []string{"purge:manager", "purge:tools", "purge:wallet"}) {
		t.Fatalf("purges = %v", calls[1:4])
	}
	if wantDelete && calls[4] != "delete" {
		t.Fatalf("last call = %q, want delete", calls[4])
	}
}

func TestDeleteUserPurgesEveryService(t *testing.T) {
	a := newPurgeApp(t)
	victim := a.ids["victim"]

	code, body := a.deleteUser(t, "admin", victim)
	if code != fiber.StatusOK {
		t.Fatalf("status = %d, body %s", code, body)
	}
	assertDeleteOrder(t, a.rec.take(), true)
	if a.auth.user(victim) != nil {
		t.Fatal("user still exists in auth")
	}
	for name, d := range a.data {
		if !slices.Equal(d.targets, []int32{victim}) {
			t.Fatalf("%s purged %v, want [%d]", name, d.targets, victim)
		}
	}
}

func TestDeleteUserPartialFailureThenRetry(t *testing.T) {
	a := newPurgeApp(t)
	victim := a.ids["victim"]
	a.data["wallet"].setFail(true)

	code, body := a.deleteUser(t, "admin", victim)
	if code != fiber.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body %s", code, body)
	}
	var res schema.PurgeFailedResponse
	if err := sonic.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Failed, []string{"wallet"}) || !strings.Contains(res.Message, "Wallet") {
		t.Fatalf("response = %+v", res)
	}
	assertDeleteOrder(t, a.rec.take(), false)
	u := a.auth.user(victim)
	if u == nil || u.GetStatus() != auth.UserStatus_USER_STATUS_DISABLED {
		t.Fatalf("user after failure = %v, want disabled and present", u)
	}

	a.data["wallet"].setFail(false)
	if code, body := a.deleteUser(t, "admin", victim); code != fiber.StatusOK {
		t.Fatalf("retry status = %d, body %s", code, body)
	}
	assertDeleteOrder(t, a.rec.take(), true)
	if a.auth.user(victim) != nil {
		t.Fatal("user still exists after retry")
	}
}

func TestDeleteUserAlreadyGoneFromAuth(t *testing.T) {
	a := newPurgeApp(t)
	const gone = 424242

	if code, body := a.deleteUser(t, "admin", gone); code != fiber.StatusOK {
		t.Fatalf("status = %d, body %s", code, body)
	}
	assertDeleteOrder(t, a.rec.take(), false)
	for name, d := range a.data {
		if !slices.Equal(d.targets, []int32{gone}) {
			t.Fatalf("%s purged %v, want [%d]", name, d.targets, gone)
		}
	}
}

func TestDeleteUserRefusesAdmins(t *testing.T) {
	a := newPurgeApp(t)

	if code, _ := a.deleteUser(t, "admin", a.ids["admin"]); code != fiber.StatusBadRequest {
		t.Fatalf("self delete status = %d, want 400", code)
	}
	if calls := a.rec.take(); len(calls) != 0 {
		t.Fatalf("self delete made calls %v", calls)
	}

	if code, _ := a.deleteUser(t, "admin", a.ids["other"]); code != fiber.StatusBadRequest {
		t.Fatalf("admin target status = %d, want 400", code)
	}
	if calls := a.rec.take(); !slices.Equal(calls, []string{"disable"}) {
		t.Fatalf("admin target calls = %v, want only disable", calls)
	}
	if a.auth.user(a.ids["other"]) == nil {
		t.Fatal("admin account was deleted")
	}
}

func TestPurgeRoutesRequireAdmin(t *testing.T) {
	a := newPurgeApp(t)
	victim := strconv.Itoa(int(a.ids["victim"]))

	tests := []struct {
		name, method, path, body string
	}{
		{"delete", fiber.MethodPost, "/admin/users/delete", `{"target_user_id":` + victim + `}`},
		{"orphans", fiber.MethodGet, "/admin/orphans", ""},
		{"orphan purge", fiber.MethodPost, "/admin/orphans/purge", `{"service":"manager","target_user_id":5}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if code, _ := a.do(t, "tenant", tt.method, tt.path, tt.body); code != fiber.StatusForbidden {
				t.Fatalf("status = %d, want 403", code)
			}
		})
	}
	if calls := a.rec.take(); len(calls) != 0 {
		t.Fatalf("tenant requests made calls %v", calls)
	}
}

func TestOrphanReport(t *testing.T) {
	a := newPurgeApp(t)
	a.data["manager"].ids = []int32{a.ids["tenant"], 900, 5, 900, a.ids["victim"]}
	a.data["wallet"].setFail(true)
	a.data["tools"].ids = []int32{a.ids["admin"]}

	code, body := a.do(t, "admin", fiber.MethodGet, "/admin/orphans", "")
	if code != fiber.StatusOK {
		t.Fatalf("status = %d, body %s", code, body)
	}
	var res schema.OrphansResponse
	if err := sonic.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	want := []schema.OrphanService{
		{Service: "manager", UserIDs: []int32{5, 900}},
		{Service: "wallet", UserIDs: []int32{}, Error: "Could not list this service's user data"},
		{Service: "tools", UserIDs: []int32{}},
	}
	if len(res.Services) != len(want) {
		t.Fatalf("services = %+v", res.Services)
	}
	for i, s := range res.Services {
		if s.Service != want[i].Service || !slices.Equal(s.UserIDs, want[i].UserIDs) || s.Error != want[i].Error {
			t.Fatalf("service %d = %+v, want %+v", i, s, want[i])
		}
	}
	if !strings.Contains(string(body), `"user_ids":[]`) {
		t.Fatalf("empty lists must encode as [], body %s", body)
	}
}

func TestOrphanPurge(t *testing.T) {
	a := newPurgeApp(t)
	known := strconv.Itoa(int(a.ids["victim"]))

	tests := []struct {
		name string
		body string
		want int
	}{
		{"known user", `{"service":"wallet","target_user_id":` + known + `}`, fiber.StatusConflict},
		{"unknown service", `{"service":"auth","target_user_id":5}`, fiber.StatusBadRequest},
		{"zero id", `{"service":"wallet","target_user_id":0}`, fiber.StatusBadRequest},
		{"bad json", `{"service":`, fiber.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if code, body := a.do(t, "admin", fiber.MethodPost, "/admin/orphans/purge", tt.body); code != tt.want {
				t.Fatalf("status = %d, want %d, body %s", code, tt.want, body)
			}
		})
	}
	if calls := a.rec.take(); len(calls) != 0 {
		t.Fatalf("rejected purges made calls %v", calls)
	}

	code, body := a.do(t, "admin", fiber.MethodPost, "/admin/orphans/purge", `{"service":"wallet","target_user_id":5}`)
	if code != fiber.StatusOK {
		t.Fatalf("status = %d, body %s", code, body)
	}
	if calls := a.rec.take(); !slices.Equal(calls, []string{"purge:wallet"}) {
		t.Fatalf("calls = %v, want only purge:wallet", calls)
	}
	if got := a.data["wallet"].targets; !slices.Equal(got, []int32{5}) {
		t.Fatalf("wallet purged %v, want [5]", got)
	}

	a.data["tools"].setFail(true)
	if code, _ := a.do(t, "admin", fiber.MethodPost, "/admin/orphans/purge", `{"service":"tools","target_user_id":5}`); code != fiber.StatusInternalServerError {
		t.Fatalf("failing purge status = %d, want 500", code)
	}
}
