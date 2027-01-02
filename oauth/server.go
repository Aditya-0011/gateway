package oauth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"gateway/db"
	"gateway/schema"

	"buf.build/go/protovalidate"
	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/gofiber/fiber/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	ResourceMetadataPath = "/.well-known/oauth-protected-resource"
	ServerMetadataPath   = "/.well-known/oauth-authorization-server"
	AuthorizePath        = "/oauth/authorize"
	TokenPath            = "/oauth/token"
	RegisterPath         = "/oauth/register"
	RevokePath           = "/oauth/revoke"

	offlineAccess   = "offline_access"
	maxStateLength  = 4096
	maxRegisterBody = 64 << 10
	callTimeout     = 9500 * time.Millisecond
)

var (
	challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

	grantTypes    = []string{"authorization_code", "refresh_token"}
	responseTypes = []string{"code"}
	authMethods   = []string{"none", "client_secret_post", "client_secret_basic"}
)

type Resource struct {
	App    string
	Name   string
	URL    string
	Scopes []string
	Usable func(schema.Identity) bool
}

type Config struct {
	Issuer     string
	ConsoleURL string
	Resources  []Resource
}

type Server struct {
	cfg       Config
	store     *db.Store
	auth      auth.AuthServiceClient
	validator protovalidate.Validator
	http      *http.Client
}

func New(cfg Config, store *db.Store, client auth.AuthServiceClient, validator protovalidate.Validator) *Server {
	return &Server{cfg: cfg, store: store, auth: client, validator: validator, http: newMetadataClient()}
}

func (s *Server) resource(app string) Resource {
	for _, res := range s.cfg.Resources {
		if res.App == app {
			return res
		}
	}
	panic("oauth: unknown resource " + app)
}

func splitURL(raw string) (origin, path string) {
	u, err := url.Parse(raw)
	if err != nil {
		return raw, ""
	}
	return u.Scheme + "://" + u.Host, u.EscapedPath()
}

func ResourceMetadataPathFor(resourceURL string) string {
	_, path := splitURL(resourceURL)
	return ResourceMetadataPath + path
}

func (s *Server) ResourceMetadataURL(app string) string {
	res := s.resource(app)
	origin, _ := splitURL(res.URL)
	return origin + ResourceMetadataPathFor(res.URL)
}

func (s *Server) ResourceMetadata(app string) fiber.Handler {
	res := s.resource(app)
	return func(c fiber.Ctx) error {
		return publicJSON(c, map[string]any{
			"resource":                 res.URL,
			"resource_name":            res.Name,
			"authorization_servers":    []string{s.cfg.Issuer},
			"scopes_supported":         res.Scopes,
			"bearer_methods_supported": []string{"header"},
		})
	}
}

func (s *Server) scopes() []string {
	var all []string
	for _, res := range s.cfg.Resources {
		all = append(all, res.Scopes...)
	}
	return all
}

func (s *Server) resources() string {
	urls := make([]string, 0, len(s.cfg.Resources))
	for _, res := range s.cfg.Resources {
		urls = append(urls, res.URL)
	}
	return strings.Join(urls, " or ")
}

func (s *Server) ServerMetadata(c fiber.Ctx) error {
	return publicJSON(c, map[string]any{
		"issuer":                                         s.cfg.Issuer,
		"authorization_endpoint":                         s.cfg.Issuer + AuthorizePath,
		"token_endpoint":                                 s.cfg.Issuer + TokenPath,
		"registration_endpoint":                          s.cfg.Issuer + RegisterPath,
		"revocation_endpoint":                            s.cfg.Issuer + RevokePath,
		"scopes_supported":                               append(s.scopes(), offlineAccess),
		"response_types_supported":                       responseTypes,
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          grantTypes,
		"token_endpoint_auth_methods_supported":          authMethods,
		"revocation_endpoint_auth_methods_supported":     authMethods,
		"code_challenge_methods_supported":               []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
		"client_id_metadata_document_supported":          true,
	})
}

func publicJSON(c fiber.Ctx, body any) error {
	c.Set(fiber.HeaderCacheControl, "public, max-age=300")
	return c.JSON(body)
}

type registration struct {
	Name         string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
	AuthMethod   string   `json:"token_endpoint_auth_method"`
	GrantTypes   []string `json:"grant_types"`
}

func (s *Server) Register(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	var req registration
	if len(c.Body()) > maxRegisterBody || json.Unmarshal(c.Body(), &req) != nil {
		return fail(c, fiber.StatusBadRequest, "invalid_client_metadata", "The body must be a JSON client metadata document")
	}
	if !validRedirectURIs(req.RedirectURIs) {
		return fail(c, fiber.StatusBadRequest, "invalid_redirect_uri", "redirect_uris must hold 1 to 20 https, loopback http or app-specific URIs")
	}
	if len(req.GrantTypes) > 0 && !slices.Contains(req.GrantTypes, grantTypes[0]) {
		return fail(c, fiber.StatusBadRequest, "invalid_client_metadata", "Only the authorization_code grant is supported")
	}
	method := req.AuthMethod
	if method == "" {
		method = "client_secret_basic"
	}
	if !slices.Contains(authMethods, method) {
		return fail(c, fiber.StatusBadRequest, "invalid_client_metadata", "Unsupported token_endpoint_auth_method")
	}
	slices.Sort(req.RedirectURIs)
	uris := slices.Compact(req.RedirectURIs)

	in := &auth.RegisterOAuthClientRequest{Name: cleanName(req.Name), RedirectUris: uris, Confidential: method != "none"}
	if err := s.validator.Validate(in); err != nil {
		return fail(c, fiber.StatusBadRequest, "invalid_client_metadata", "Invalid client metadata")
	}
	res, err := s.auth.RegisterOAuthClient(c.Context(), in)
	if err != nil {
		return s.failCall(c, err)
	}

	body := map[string]any{
		"client_id":                  res.GetClientId(),
		"client_id_issued_at":        res.GetCreatedAt().GetSeconds(),
		"client_name":                in.GetName(),
		"redirect_uris":              uris,
		"grant_types":                grantTypes,
		"response_types":             responseTypes,
		"token_endpoint_auth_method": method,
	}
	if in.GetConfidential() {
		body["client_secret"] = res.GetClientSecret()
		body["client_secret_expires_at"] = 0
	}
	return c.Status(fiber.StatusCreated).JSON(body)
}

type authorization struct {
	Client      client   `json:"client"`
	RedirectURI string   `json:"redirect_uri"`
	State       string   `json:"state"`
	Challenge   string   `json:"challenge"`
	Resource    string   `json:"resource"`
	Scopes      []string `json:"scopes"`
}

func (s *Server) Authorize(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	app, err := s.lookup(c.Context(), strings.Clone(c.Query("client_id")))
	switch {
	case errors.Is(err, errUnknownClient):
		return fiber.NewError(fiber.StatusBadRequest, "This app isn't registered here. Remove the connection in the app and add it again.")
	case errors.Is(err, errBadMetadata):
		return fiber.NewError(fiber.StatusBadRequest, "The app's details couldn't be loaded, so it can't be connected.")
	case err != nil:
		slog.LogAttrs(c.Context(), slog.LevelError, "loading oauth client", slog.Any("error", err))
		return fiber.NewError(fiber.StatusServiceUnavailable, "Auth service unavailable")
	}

	redirectURI := strings.Clone(c.Query("redirect_uri"))
	if redirectURI == "" && len(app.RedirectURIs) == 1 {
		redirectURI = app.RedirectURIs[0]
	}
	if !matchRedirectURI(app.RedirectURIs, redirectURI) {
		return fiber.NewError(fiber.StatusBadRequest, "The app asked to return to an address it didn't register.")
	}

	request := authorization{
		Client:      client{ID: app.ID, Name: app.Name},
		RedirectURI: redirectURI,
		State:       strings.Clone(c.Query("state")),
		Challenge:   strings.Clone(c.Query("code_challenge")),
	}
	requested := strings.Fields(strings.Clone(c.Query("scope")))
	resource, found := s.match(c.Query("resource"), requested)
	request.Resource = resource.App
	request.Scopes = knownScopes(resource, requested)
	reject := func(code, description string) error {
		if len(request.State) > maxStateLength {
			request.State = ""
		}
		target, err := s.answer(request, url.Values{"error": {code}, "error_description": {description}})
		if err != nil {
			return err
		}
		return c.Redirect().Status(fiber.StatusFound).To(target)
	}
	switch {
	case len(request.State) > maxStateLength:
		return reject("invalid_request", "state is too long")
	case c.Query("response_type") != "code":
		return reject("unsupported_response_type", "response_type must be code")
	case c.Query("code_challenge_method") != "S256" || !challengePattern.MatchString(request.Challenge):
		return reject("invalid_request", "PKCE with code_challenge_method S256 is required")
	case !found:
		return reject("invalid_target", "resource must be "+s.resources())
	}

	id, err := s.store.SaveAuthorization(c.Context(), request)
	if err != nil {
		slog.LogAttrs(c.Context(), slog.LevelError, "saving authorization request", slog.Any("error", err))
		return reject("temporarily_unavailable", "Try again in a moment")
	}
	return c.Redirect().Status(fiber.StatusFound).To(s.cfg.ConsoleURL + "/connect?request=" + url.QueryEscape(id))
}

func (s *Server) answer(request authorization, params url.Values) (string, error) {
	if request.State != "" {
		params.Set("state", request.State)
	}
	params.Set("iss", s.cfg.Issuer)
	return withQuery(request.RedirectURI, params)
}

func (s *Server) match(raw string, requested []string) (Resource, bool) {
	if raw == "" {
		for _, res := range s.cfg.Resources {
			if slices.ContainsFunc(requested, func(scope string) bool { return slices.Contains(res.Scopes, scope) }) {
				return res, true
			}
		}
		return s.cfg.Resources[0], true
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return Resource{}, false
	}
	origin := strings.ToLower(u.Scheme + "://" + strings.TrimSuffix(strings.ToLower(u.Host), ":443"))
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	for _, exact := range []bool{true, false} {
		for _, res := range s.cfg.Resources {
			resOrigin, resPath := splitURL(res.URL)
			if origin == strings.ToLower(resOrigin) && ((exact && path == resPath) || (!exact && path == "")) {
				return res, true
			}
		}
	}
	return Resource{}, false
}

func knownScopes(res Resource, requested []string) []string {
	scopes := []string{}
	for _, scope := range res.Scopes {
		if slices.Contains(requested, scope) {
			scopes = append(scopes, scope)
		}
	}
	return scopes
}

func (s *Server) Token(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	id, secret := credentials(c)
	if _, ok := s.match(c.FormValue("resource"), nil); !ok {
		return fail(c, fiber.StatusBadRequest, "invalid_target", "resource must be "+s.resources())
	}

	var (
		res *auth.OAuthTokensResponse
		err error
	)
	switch c.FormValue("grant_type") {
	case "authorization_code":
		in := &auth.ExchangeOAuthCodeRequest{
			Code:         strings.Clone(c.FormValue("code")),
			ClientId:     id,
			ClientSecret: secret,
			RedirectUri:  strings.Clone(c.FormValue("redirect_uri")),
			CodeVerifier: strings.Clone(c.FormValue("code_verifier")),
		}
		if s.validator.Validate(in) != nil {
			return fail(c, fiber.StatusBadRequest, "invalid_request", "code, client_id and code_verifier are required")
		}
		res, err = s.auth.ExchangeOAuthCode(c.Context(), in)
	case "refresh_token":
		in := &auth.RefreshOAuthTokenRequest{RefreshToken: strings.Clone(c.FormValue("refresh_token")), ClientId: id, ClientSecret: secret}
		if s.validator.Validate(in) != nil {
			return fail(c, fiber.StatusBadRequest, "invalid_request", "refresh_token and client_id are required")
		}
		res, err = s.auth.RefreshOAuthToken(c.Context(), in)
	default:
		return fail(c, fiber.StatusBadRequest, "unsupported_grant_type", "Use authorization_code or refresh_token")
	}
	if err != nil {
		return s.failCall(c, err)
	}
	return c.JSON(map[string]any{
		"access_token":  res.GetAccessToken(),
		"token_type":    "Bearer",
		"expires_in":    res.GetExpiresIn(),
		"refresh_token": res.GetRefreshToken(),
		"scope":         strings.Join(res.GetScopes(), " "),
	})
}

func (s *Server) Revoke(c fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	id, secret := credentials(c)
	in := &auth.RevokeOAuthTokenRequest{Token: strings.Clone(c.FormValue("token")), ClientId: id, ClientSecret: secret}
	if s.validator.Validate(in) != nil {
		return fail(c, fiber.StatusBadRequest, "invalid_request", "token and client_id are required")
	}
	if _, err := s.auth.RevokeOAuthToken(c.Context(), in); err != nil {
		return s.failCall(c, err)
	}
	return c.Status(fiber.StatusOK).Send(nil)
}

func credentials(c fiber.Ctx) (id, secret string) {
	scheme, encoded, _ := strings.Cut(c.Get(fiber.HeaderAuthorization), " ")
	if strings.EqualFold(scheme, "Basic") {
		if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded)); err == nil {
			user, password, _ := strings.Cut(string(raw), ":")
			return unescape(user), unescape(password)
		}
	}
	return strings.Clone(c.FormValue("client_id")), strings.Clone(c.FormValue("client_secret"))
}

func unescape(value string) string {
	if decoded, err := url.QueryUnescape(value); err == nil {
		return decoded
	}
	return value
}

func (s *Server) failCall(c fiber.Ctx, err error) error {
	switch status.Code(err) {
	case codes.NotFound:
		return fail(c, fiber.StatusBadRequest, "invalid_grant", "The code or refresh token is invalid, expired or already used")
	case codes.Unauthenticated:
		if c.Get(fiber.HeaderAuthorization) != "" {
			c.Set(fiber.HeaderWWWAuthenticate, "Basic")
		}
		return fail(c, fiber.StatusUnauthorized, "invalid_client", "Unknown client or wrong client secret")
	default:
		slog.LogAttrs(c.Context(), slog.LevelError, "oauth call failed", slog.Any("error", err))
		return fail(c, fiber.StatusServiceUnavailable, "temporarily_unavailable", "Try again in a moment")
	}
}

func fail(c fiber.Ctx, code int, name, description string) error {
	return c.Status(code).JSON(map[string]string{"error": name, "error_description": description})
}
