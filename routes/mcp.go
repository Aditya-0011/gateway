package routes

import (
	"time"

	"gateway/db"
	"gateway/mcpserver"
	"gateway/middlewares"
	"gateway/oauth"
	"gateway/schema"

	"github.com/gofiber/fiber/v3"
)

type mcpMount struct {
	dev   bool
	authn *middlewares.Authenticator
	authz *oauth.Server
	limit fiber.Handler
	seen  map[string]bool
}

func newMCPMount(dev bool, store *db.Store, authn *middlewares.Authenticator, authz *oauth.Server) *mcpMount {
	return &mcpMount{
		dev:   dev,
		authn: authn,
		authz: authz,
		limit: middlewares.RateLimit{
			Name:    "mcp",
			Limit:   120,
			Window:  time.Minute,
			Message: "Too many requests, try again in a minute",
		}.Handler(store),
		seen: map[string]bool{},
	}
}

func mcpResources(dev bool, url func(lane string) string) []oauth.Resource {
	resources := make([]oauth.Resource, 0, len(mcpserver.Apps))
	for _, app := range mcpserver.Apps {
		resources = append(resources, oauth.Resource{
			App:    app.Name,
			Name:   app.Title,
			URL:    url(app.Lane) + app.Path(dev),
			Scopes: app.ScopeNames(),
			Usable: app.Usable,
		})
	}
	return resources
}

func (m *mcpMount) once(lane, path string) bool {
	key := path
	if !m.dev {
		key = lane + path
	}
	if m.seen[key] {
		return false
	}
	m.seen[key] = true
	return true
}

func (m *mcpMount) serve(r fiber.Router, app mcpserver.App, handlers ...fiber.Handler) {
	path := app.Path(m.dev)
	metadataURL := m.authz.ResourceMetadataURL(app.Name)

	auth := chain{m.limit, m.authn.AccessToken(metadataURL), middlewares.RequireScope(metadataURL, app.ScopeNames()), middlewares.RequireProject(app.Project)}
	if app.Permission != "" {
		auth = auth.then(middlewares.RequirePermission(app.Permission))
	}
	endpoint := auth.then(handlers...)
	get(r, path, endpoint)
	post(r, path, endpoint)

	resourcePaths := []string{oauth.ResourceMetadataPath + path}
	serverPaths := []string{oauth.ServerMetadataPath + path}
	if path == mcpserver.Path {
		resourcePaths = append(resourcePaths, oauth.ResourceMetadataPath)
		serverPaths = append(serverPaths, oauth.ServerMetadataPath)
	}
	for _, p := range resourcePaths {
		if m.once(app.Lane, p) {
			get(r, p, chain{m.authz.ResourceMetadata(app.Name)})
		}
	}
	for _, p := range serverPaths {
		if m.once(app.Lane, p) {
			get(r, p, chain{m.authz.ServerMetadata})
		}
	}
}

func usableScopes[M interface{ GetScopes() []string }]() fiber.Handler {
	return func(c fiber.Ctx) error {
		if !mcpserver.ScopesUsable(c.Locals("auth").(*schema.AuthInfo).Identity, c.Locals("req").(M).GetScopes()) {
			return fiber.NewError(fiber.StatusForbidden, "Your account can't use some of those permissions")
		}
		return c.Next()
	}
}

func requireMCP(c fiber.Ctx) error {
	info, ok := c.Locals("auth").(*schema.AuthInfo)
	if !ok || len(mcpserver.Usable(info.Identity)) == 0 {
		return fiber.NewError(fiber.StatusForbidden, "No access to MCP")
	}
	return c.Next()
}

type mcpScopeInfo struct {
	mcpserver.Scope
	Available bool   `json:"available"`
	Missing   string `json:"missing,omitempty"`
}

type mcpAppInfo struct {
	Name    string         `json:"name"`
	Title   string         `json:"title"`
	Subject string         `json:"subject"`
	Notice  string         `json:"notice,omitempty"`
	URL     string         `json:"url"`
	Folders bool           `json:"folders"`
	Scopes  []mcpScopeInfo `json:"scopes"`
}

func mcpApps(dev bool, url func(lane string) string) fiber.Handler {
	return func(c fiber.Ctx) error {
		identity := c.Locals("auth").(*schema.AuthInfo).Identity
		apps := []mcpAppInfo{}
		for _, app := range mcpserver.Apps {
			if !app.Usable(identity) {
				continue
			}
			info := mcpAppInfo{Name: app.Name, Title: app.Title, Subject: app.Subject, Notice: app.Notice, URL: url(app.Lane) + app.Path(dev), Folders: app.Folders}
			for _, scope := range app.Scopes {
				entry := mcpScopeInfo{Scope: scope, Available: scope.Permission == "" || identity.HasPermission(scope.Permission)}
				if !entry.Available {
					entry.Missing = scope.Missing
				}
				info.Scopes = append(info.Scopes, entry)
			}
			apps = append(apps, info)
		}
		return c.JSON(map[string]any{"apps": apps})
	}
}
