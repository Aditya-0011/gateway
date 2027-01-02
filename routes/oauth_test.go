package routes

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"gateway/db"
	"gateway/grpc/clients"
	"gateway/internal/config"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/Aditya-0011/infra-common/contracts/go/tools"
	"github.com/gofiber/fiber/v3"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	metadataID    = "https://client.example/oauth/metadata.json"
	testVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	testChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

type oauthAuth struct {
	*tokenAuth
	identity *auth.Identity
	clients  map[string]*auth.RegisterOAuthClientRequest
	secrets  map[string]string
	codes    map[string]*auth.AuthorizeOAuthClientRequest
	refresh  map[string]*auth.AuthorizeOAuthClientRequest
	next     int
}

func (f *oauthAuth) id(prefix string) string {
	f.next++
	return fmt.Sprintf("%s%d", prefix, f.next)
}

func (f *oauthAuth) GetIdentity(context.Context, *auth.UserRequest, ...grpc.CallOption) (*auth.Identity, error) {
	return f.identity, nil
}

func (f *oauthAuth) RegisterOAuthClient(_ context.Context, in *auth.RegisterOAuthClientRequest, _ ...grpc.CallOption) (*auth.RegisterOAuthClientResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	res := &auth.RegisterOAuthClientResponse{ClientId: f.id("client_")}
	if in.GetConfidential() {
		res.ClientSecret = "s3cret+/="
		f.secrets[res.ClientId] = res.ClientSecret
	}
	f.clients[res.ClientId] = in
	return res, nil
}

func (f *oauthAuth) GetOAuthClient(_ context.Context, in *auth.GetOAuthClientRequest, _ ...grpc.CallOption) (*auth.OAuthClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, ok := f.clients[in.GetClientId()]; ok {
		return &auth.OAuthClient{ClientId: in.GetClientId(), Name: c.GetName(), RedirectUris: c.GetRedirectUris()}, nil
	}
	return nil, status.Error(codes.Unauthenticated, "unknown")
}

func (f *oauthAuth) AuthorizeOAuthClient(_ context.Context, in *auth.AuthorizeOAuthClientRequest, _ ...grpc.CallOption) (*auth.AuthorizeOAuthClientResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	code := f.id("code_")
	f.codes[code] = in
	return &auth.AuthorizeOAuthClientResponse{Code: code}, nil
}

func (f *oauthAuth) issue(grant *auth.AuthorizeOAuthClientRequest) *auth.OAuthTokensResponse {
	access, refresh := f.id("access_"), f.id("refresh_")
	f.refresh[refresh] = grant
	f.tokens[access] = &auth.AccessTokenIdentity{Identity: f.identity, TokenId: 1, Scopes: grant.GetScopes(), Folders: grant.GetFolders()}
	return &auth.OAuthTokensResponse{AccessToken: access, RefreshToken: refresh, ExpiresIn: 3600, Scopes: grant.GetScopes()}
}

func (f *oauthAuth) ExchangeOAuthCode(_ context.Context, in *auth.ExchangeOAuthCodeRequest, _ ...grpc.CallOption) (*auth.OAuthTokensResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.secrets[in.GetClientId()] != in.GetClientSecret() {
		return nil, status.Error(codes.Unauthenticated, "bad secret")
	}
	grant, ok := f.codes[in.GetCode()]
	sum := sha256.Sum256([]byte(in.GetCodeVerifier()))
	if !ok || grant.GetClientId() != in.GetClientId() || grant.GetCodeChallenge() != base64.RawURLEncoding.EncodeToString(sum[:]) || grant.GetRedirectUri() != in.GetRedirectUri() {
		return nil, status.Error(codes.NotFound, "bad grant")
	}
	delete(f.codes, in.GetCode())
	return f.issue(grant), nil
}

func (f *oauthAuth) RefreshOAuthToken(_ context.Context, in *auth.RefreshOAuthTokenRequest, _ ...grpc.CallOption) (*auth.OAuthTokensResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	grant, ok := f.refresh[in.GetRefreshToken()]
	if !ok {
		return nil, status.Error(codes.NotFound, "bad grant")
	}
	delete(f.refresh, in.GetRefreshToken())
	return f.issue(grant), nil
}

func (f *oauthAuth) RevokeOAuthToken(_ context.Context, in *auth.RevokeOAuthTokenRequest, _ ...grpc.CallOption) (*auth.SimpleResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.tokens, in.GetToken())
	return &auth.SimpleResponse{}, nil
}

type oauthApp struct {
	base   string
	store  *db.Store
	auth   *oauthAuth
	cookie string
	client *http.Client
}

type randomIP struct{}

func (randomIP) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Forwarded-For", fmt.Sprintf("10.%d.%d.%d", rand.IntN(256), rand.IntN(256), rand.IntN(256)))
	return http.DefaultTransport.RoundTrip(r)
}

func newOAuthApp(t *testing.T) *oauthApp {
	t.Helper()
	store := testStore(t)
	owner := int32(1_000_000 + rand.IntN(1_000_000_000))
	fake := &oauthAuth{
		tokenAuth: &tokenAuth{tokens: map[string]*auth.AccessTokenIdentity{}},
		identity:  &auth.Identity{UserId: owner, Role: auth.Role_ROLE_TENANT, Projects: []string{"tools"}, Permissions: folioOnly},
		clients:   map[string]*auth.RegisterOAuthClientRequest{}, secrets: map[string]string{},
		codes: map[string]*auth.AuthorizeOAuthClientRequest{}, refresh: map[string]*auth.AuthorizeOAuthClientRequest{},
	}
	folio := &memoryFolio{owner: owner, locks: map[int32]*tools.NoteLock{}, notes: map[int32]*tools.Note{
		1: newNote(1, "AI", "Plan", "one", false), 2: newNote(2, "Private", "Diary", "dear diary", false),
	}}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	app := fiber.New(fiber.Config{ProxyHeader: fiber.HeaderXForwardedFor, TrustProxy: true, TrustProxyConfig: fiber.TrustProxyConfig{Loopback: true}})
	cfg := config.Config{Dev: true, Port: port, AllowedOrigins: []string{consoleOrigin}, ConsoleURL: consoleOrigin}
	if err := Setup(app, cfg, store, &clients.Clients{Auth: fake, ToolsFolio: folio, ToolsStencil: fakeStencil{}}); err != nil {
		t.Fatal(err)
	}
	go func() { _ = app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = app.Shutdown() })

	cookie, _, err := store.CreateSession(t.Context(), int(owner), db.SessionMeta{IP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	return &oauthApp{base: "http://localhost:" + port, store: store, auth: fake, cookie: cookie, client: &http.Client{
		Transport:     randomIP{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (a *oauthApp) do(t *testing.T, method, path, contentType, body string, headers map[string]string) (*http.Response, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, a.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := a.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		out = map[string]any{"text": string(raw)}
	}
	return res, out
}

func (a *oauthApp) console(t *testing.T, method, path string, body any) (*http.Response, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return a.do(t, method, path, "application/json", string(raw), map[string]string{"Cookie": "session=" + a.cookie, "Origin": consoleOrigin})
}

func (a *oauthApp) form(t *testing.T, path string, values url.Values, headers map[string]string) (*http.Response, map[string]any) {
	t.Helper()
	return a.do(t, http.MethodPost, path, "application/x-www-form-urlencoded", values.Encode(), headers)
}

func (a *oauthApp) start(t *testing.T, target string) string {
	t.Helper()
	res, out := a.do(t, http.MethodGet, strings.TrimPrefix(target, a.base), "", "", nil)
	location, err := url.Parse(res.Header.Get("Location"))
	if err != nil || res.StatusCode != http.StatusFound || !strings.HasPrefix(location.String(), consoleOrigin+"/connect?") {
		t.Fatalf("authorize: status %d, location %q, body %v", res.StatusCode, location, out)
	}
	return location.Query().Get("request")
}

func (a *oauthApp) approve(t *testing.T, request string) url.Values {
	t.Helper()
	res, out := a.console(t, http.MethodPost, "/connect/approve", map[string]any{
		"request": request, "name": "My app", "scopes": []string{"folio.read"}, "folders": []string{"AI"}, "expires_in_days": 30,
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("approve: %d %v", res.StatusCode, out)
	}
	target, err := url.Parse(out["redirect_url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	return target.Query()
}

func authorizeQuery(clientID, redirectURI string) url.Values {
	return url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI}, "state": {"a b&c"},
		"code_challenge": {testChallenge}, "code_challenge_method": {"S256"}, "scope": {"folio.read folio.edit offline_access openid"},
	}
}

func TestOAuthWithOfficialClient(t *testing.T) {
	for name, configure := range map[string]func(*oauthApp, *sdkauth.AuthorizationCodeHandlerConfig){
		"self-registered without a secret": func(_ *oauthApp, c *sdkauth.AuthorizationCodeHandlerConfig) {
			c.DynamicClientRegistrationConfig = &sdkauth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
				ClientName: "App", RedirectURIs: []string{"http://localhost:3118/callback"}, TokenEndpointAuthMethod: "none", GrantTypes: []string{"authorization_code", "refresh_token"}}}
		},
		"self-registered with a secret": func(_ *oauthApp, c *sdkauth.AuthorizationCodeHandlerConfig) {
			c.DynamicClientRegistrationConfig = &sdkauth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
				ClientName: "App", RedirectURIs: []string{"https://app.example/callback"}}}
		},
		"metadata document": func(a *oauthApp, c *sdkauth.AuthorizationCodeHandlerConfig) {
			if err := a.store.CacheClientMetadata(context.Background(), metadataID, map[string]any{
				"client_id": metadataID, "client_name": "App", "redirect_uris": []string{"http://localhost/callback"}}); err != nil {
				panic(err)
			}
			c.ClientIDMetadataDocumentConfig = &sdkauth.ClientIDMetadataDocumentConfig{URL: metadataID}
			c.RedirectURL = "http://localhost:3118/callback"
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newOAuthApp(t)
			cfg := &sdkauth.AuthorizationCodeHandlerConfig{
				RequestRefreshToken: true,
				Client:              a.client,
				AuthorizationCodeFetcher: func(_ context.Context, args *sdkauth.AuthorizationArgs) (*sdkauth.AuthorizationResult, error) {
					answer := a.approve(t, a.start(t, args.URL))
					if answer.Get("code") == "" {
						return nil, errors.New("no code")
					}
					return &sdkauth.AuthorizationResult{Code: answer.Get("code"), State: answer.Get("state"), Iss: answer.Get("iss")}, nil
				},
			}
			configure(a, cfg)
			handler, err := sdkauth.NewAuthorizationCodeHandler(cfg)
			if err != nil {
				t.Fatal(err)
			}
			cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{
				Endpoint: a.base + "/mcp", HTTPClient: a.client, OAuthHandler: handler, DisableStandaloneSSE: true, MaxRetries: -1,
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer cs.Close()
			listed, err := cs.ListTools(t.Context(), nil)
			if err != nil || len(listed.Tools) != 4 {
				t.Fatalf("tools: %v, err %v", listed, err)
			}
			wantOK(t, cs, "read_note", map[string]any{"id": 1})
			wantError(t, cs, "read_note", map[string]any{"id": 2}, "not found")
		})
	}
}

func TestOAuthDiscovery(t *testing.T) {
	a := newOAuthApp(t)
	res, _ := a.do(t, http.MethodPost, "/mcp", "application/json", "{}", nil)
	if want := `Bearer resource_metadata="` + a.base + `/.well-known/oauth-protected-resource/mcp"`; res.StatusCode != http.StatusUnauthorized || res.Header.Get("WWW-Authenticate") != want {
		t.Fatalf("challenge = %q, want %q", res.Header.Get("WWW-Authenticate"), want)
	}
	for _, suffix := range []string{"", "/mcp"} {
		if _, doc := a.do(t, http.MethodGet, "/.well-known/oauth-protected-resource"+suffix, "", "", nil); doc["resource"] != a.base+"/mcp" {
			t.Fatalf("resource metadata%s: %v", suffix, doc)
		}
		if _, doc := a.do(t, http.MethodGet, "/.well-known/oauth-authorization-server"+suffix, "", "", nil); doc["issuer"] != a.base || doc["client_id_metadata_document_supported"] != true {
			t.Fatalf("server metadata%s: %v", suffix, doc)
		}
	}
}

func TestOAuthRegistration(t *testing.T) {
	a := newOAuthApp(t)
	register := func(body string) (int, map[string]any) {
		res, out := a.do(t, http.MethodPost, "/oauth/register", "application/json", body, nil)
		return res.StatusCode, out
	}
	for body, want := range map[string]string{
		`{"redirect_uris":["javascript:alert(1)"]}`:    "invalid_redirect_uri",
		`{"redirect_uris":["http://evil.example/cb"]}`: "invalid_redirect_uri",
		`{}`:   "invalid_redirect_uri",
		`nope`: "invalid_client_metadata",
		`{"redirect_uris":["https://a.example/cb"],"token_endpoint_auth_method":"tls"}`:   "invalid_client_metadata",
		`{"redirect_uris":["https://a.example/cb"],"grant_types":["client_credentials"]}`: "invalid_client_metadata",
	} {
		if code, out := register(body); code != http.StatusBadRequest || out["error"] != want {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	code, out := register(`{"redirect_uris":["cursor://cb","cursor://cb"],"token_endpoint_auth_method":"none","unknown":{"x":1}}`)
	if code != http.StatusCreated || out["client_secret"] != nil || out["client_name"] != "MCP client" || len(out["redirect_uris"].([]any)) != 1 {
		t.Fatalf("public client: %d %v", code, out)
	}
}

func TestOAuthAuthorizeChecks(t *testing.T) {
	a := newOAuthApp(t)
	const redirectURI = "https://app.example/cb?keep=1"
	a.auth.clients["client_x"] = &auth.RegisterOAuthClientRequest{Name: "App", RedirectUris: []string{redirectURI}}

	for name, change := range map[string]func(url.Values){
		"unknown client":     func(q url.Values) { q.Set("client_id", "client_unknown") },
		"missing client":     func(q url.Values) { q.Del("client_id") },
		"bad metadata url":   func(q url.Values) { q.Set("client_id", "https://127.0.0.1/client.json") },
		"foreign redirect":   func(q url.Values) { q.Set("redirect_uri", "https://evil.example/cb") },
		"dangerous redirect": func(q url.Values) { q.Set("redirect_uri", "javascript:alert(1)") },
	} {
		q := authorizeQuery("client_x", redirectURI)
		change(q)
		if res, _ := a.do(t, http.MethodGet, "/oauth/authorize?"+q.Encode(), "", "", nil); res.StatusCode != http.StatusBadRequest || res.Header.Get("Location") != "" {
			t.Errorf("%s: status %d, location %q", name, res.StatusCode, res.Header.Get("Location"))
		}
	}

	for want, change := range map[string]func(url.Values){
		"unsupported_response_type": func(q url.Values) { q.Set("response_type", "token") },
		"invalid_request":           func(q url.Values) { q.Set("code_challenge_method", "plain") },
		"invalid_target":            func(q url.Values) { q.Set("resource", "https://other.example/mcp") },
	} {
		q := authorizeQuery("client_x", redirectURI)
		change(q)
		res, _ := a.do(t, http.MethodGet, "/oauth/authorize?"+q.Encode(), "", "", nil)
		location, _ := url.Parse(res.Header.Get("Location"))
		got := location.Query()
		if location.Host != "app.example" || got.Get("error") != want || got.Get("state") != "a b&c" || got.Get("iss") != a.base || got.Get("keep") != "1" {
			t.Errorf("%s: %q", want, location)
		}
	}

	for _, resource := range []string{"", a.base, a.base + "/", a.base + "/mcp", a.base + "/mcp/"} {
		q := authorizeQuery("client_x", redirectURI)
		q.Set("resource", resource)
		a.start(t, "/oauth/authorize?"+q.Encode())
	}
}

func TestOAuthConsent(t *testing.T) {
	a := newOAuthApp(t)
	a.auth.clients["client_x"] = &auth.RegisterOAuthClientRequest{Name: "App", RedirectUris: []string{"http://localhost/cb"}}
	begin := func() string {
		return a.start(t, "/oauth/authorize?"+authorizeQuery("client_x", "http://localhost:4000/cb").Encode())
	}

	request := begin()
	res, details := a.console(t, "QUERY", "/connect/details", map[string]any{"request": request})
	if res.StatusCode != http.StatusOK || details["name"] != "App" || details["redirect_kind"] != "local" || details["redirect_to"] != "localhost:4000" || len(details["scopes"].([]any)) != 2 {
		t.Fatalf("details: %d %v", res.StatusCode, details)
	}

	approval := `{"request":"` + request + `","name":"x","scopes":["folio.read"],"expires_in_days":30}`
	session := "session=" + a.cookie
	for name, tt := range map[string]struct {
		headers map[string]string
		want    int
	}{
		"no session":     {map[string]string{"Origin": consoleOrigin}, http.StatusUnauthorized},
		"foreign origin": {map[string]string{"Origin": "https://evil.example", "Cookie": session}, http.StatusForbidden},
		"no origin":      {map[string]string{"Cookie": session}, http.StatusForbidden},
		"access token":   {map[string]string{"Origin": consoleOrigin, "Authorization": "Bearer x"}, http.StatusUnauthorized},
	} {
		if res, _ := a.do(t, http.MethodPost, "/connect/approve", "application/json", approval, tt.headers); res.StatusCode != tt.want {
			t.Errorf("%s: %d, want %d", name, res.StatusCode, tt.want)
		}
	}
	for name, body := range map[string]map[string]any{
		"no scopes":     {"request": request, "name": "x", "expires_in_days": 30},
		"unknown scope": {"request": request, "name": "x", "scopes": []string{"admin"}, "expires_in_days": 30},
		"no expiry":     {"request": request, "name": "x", "scopes": []string{"folio.read"}},
	} {
		if res, _ := a.console(t, http.MethodPost, "/connect/approve", body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}

	if answer := a.approve(t, request); answer.Get("code") == "" || answer.Get("state") != "a b&c" || answer.Get("iss") != a.base {
		t.Fatalf("answer: %v", answer)
	}
	if res, _ := a.console(t, http.MethodPost, "/connect/approve", map[string]any{"request": request, "name": "x", "scopes": []string{"folio.read"}, "expires_in_days": 30}); res.StatusCode != http.StatusNotFound {
		t.Fatalf("a request was answered twice: %d", res.StatusCode)
	}

	_, denied := a.console(t, http.MethodPost, "/connect/deny", map[string]any{"request": begin()})
	if target, _ := url.Parse(denied["redirect_url"].(string)); target.Query().Get("error") != "access_denied" || target.Query().Get("code") != "" {
		t.Fatalf("denied: %v", denied)
	}
}

func TestOAuthTokenEndpoint(t *testing.T) {
	a := newOAuthApp(t)
	const redirectURI = "https://app.example/cb"
	_, client := a.do(t, http.MethodPost, "/oauth/register", "application/json", `{"redirect_uris":["`+redirectURI+`"]}`, nil)
	id, secret := client["client_id"].(string), client["client_secret"].(string)
	code := func() string {
		return a.approve(t, a.start(t, "/oauth/authorize?"+authorizeQuery(id, redirectURI).Encode())).Get("code")
	}
	basic := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(url.QueryEscape(id)+":"+url.QueryEscape(secret)))}
	exchange := func() url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "code": {code()}, "redirect_uri": {redirectURI}, "code_verifier": {testVerifier}}
	}

	res, tokens := a.form(t, "/oauth/token", exchange(), basic)
	if res.StatusCode != http.StatusOK || tokens["token_type"] != "Bearer" || tokens["scope"] != "folio.read" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("basic: %d %v", res.StatusCode, tokens)
	}
	posted := exchange()
	posted.Set("client_id", id)
	posted.Set("client_secret", secret)
	if res, out := a.form(t, "/oauth/token", posted, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %v", res.StatusCode, out)
	}

	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens["refresh_token"].(string)}}
	if res, out := a.form(t, "/oauth/token", refresh, basic); res.StatusCode != http.StatusOK || out["refresh_token"] == refresh.Get("refresh_token") {
		t.Fatalf("refresh: %d %v", res.StatusCode, out)
	}
	if res, out := a.form(t, "/oauth/token", refresh, basic); res.StatusCode != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("reused refresh token: %d %v", res.StatusCode, out)
	}

	wrong := exchange()
	wrong.Set("client_id", id)
	if res, out := a.form(t, "/oauth/token", wrong, nil); res.StatusCode != http.StatusUnauthorized || out["error"] != "invalid_client" {
		t.Fatalf("missing secret: %d %v", res.StatusCode, out)
	}
	if res, out := a.form(t, "/oauth/token", url.Values{"grant_type": {"password"}}, basic); res.StatusCode != http.StatusBadRequest || out["error"] != "unsupported_grant_type" {
		t.Fatalf("password grant: %d %v", res.StatusCode, out)
	}

	access := tokens["access_token"].(string)
	if res, _ := a.form(t, "/oauth/revoke", url.Values{"token": {access}}, basic); res.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d", res.StatusCode)
	}
	res, _ = a.do(t, http.MethodPost, "/mcp", "application/json", "{}", map[string]string{"Authorization": "Bearer " + access})
	if res.StatusCode != http.StatusUnauthorized || !strings.HasSuffix(res.Header.Get("WWW-Authenticate"), `, error="invalid_token"`) {
		t.Fatalf("after revoke: %d %q", res.StatusCode, res.Header.Get("WWW-Authenticate"))
	}
}

func TestOAuthNeedsFolioAccess(t *testing.T) {
	a := newOAuthApp(t)
	a.auth.identity.Permissions = []string{"tools.stencil"}
	a.auth.clients["client_x"] = &auth.RegisterOAuthClientRequest{Name: "App", RedirectUris: []string{"http://localhost/cb"}}
	request := a.start(t, "/oauth/authorize?"+authorizeQuery("client_x", "http://localhost/cb").Encode())
	res, _ := a.console(t, http.MethodPost, "/connect/approve", map[string]any{"request": request, "name": "x", "scopes": []string{"folio.read"}, "expires_in_days": 30})
	if res.StatusCode != http.StatusForbidden || len(a.auth.codes) != 0 {
		t.Fatalf("status %d, codes %d", res.StatusCode, len(a.auth.codes))
	}
}
