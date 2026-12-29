package routes

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gateway/db"
	"gateway/grpc/clients"
	"gateway/internal/config"
	"gateway/internal/crypto"
	"gateway/mcpserver"
	"gateway/middlewares"
	"gateway/oauth"

	"buf.build/go/protovalidate"
	"github.com/gofiber/fiber/v3"
)

const healthTimeout = time.Second

var lanes = []string{"auth", "manager", "wallet", "tools"}

func Lanes(cfg config.Config) map[string]string {
	out := make(map[string]string, len(lanes))
	if cfg.Dev {
		return out
	}
	for _, lane := range lanes {
		out[strings.ToLower(cfg.Host(lane))] = lane
	}
	return out
}

func Setup(app *fiber.App, cfg config.Config, store *db.Store, cl *clients.Clients) error {
	validator, err := protovalidate.New()
	if err != nil {
		return fmt.Errorf("creating validator: %w", err)
	}

	cookie := middlewares.NewSessionCookie(cfg.APIDomain, !cfg.Dev)
	authn := middlewares.NewAuthenticator(store, cl.Auth, cookie, cfg.AllowedOrigins)

	authz := oauth.New(oauth.Config{
		Issuer:     cfg.URL("tools"),
		ConsoleURL: cfg.ConsoleURL,
		Resources:  mcpResources(cfg.Dev, cfg.URL),
	}, store, cl.Auth, validator)
	mcp := newMCPMount(cfg.Dev, store, authn, authz)

	host := func(service string) fiber.Router {
		if cfg.Dev {
			return app
		}
		return app.Domain(cfg.Host(service))
	}

	authRoutes(host("auth"), store, cl, cookie, authn, authz, credentialLimiter(store), validator)
	get(host("auth"), "/tokens/apps", chain{authn.Required(), middlewares.RequireSession(), requireMCP, mcpApps(cfg.Dev, cfg.URL)})
	managerRoutes(host("manager"), store, cl, authn.Required(), middlewares.RequireProject("manager"), validator)
	walletRoutes(host("wallet"), cl, authn.Required(), middlewares.RequireProject("wallet"), validator)
	toolsRoutes(host("tools"), store, cl, authn.Required(), middlewares.RequireProject("tools"), mcp, validator)

	oauthRoutes(host("tools"), store, authz)

	app.Use(unmatchedLimiter(store), notFoundHandler)
	return nil
}

func GlobalLimiter(store *db.Store) fiber.Handler {
	return middlewares.RateLimit{
		Name:    "global",
		Limit:   60,
		Window:  time.Minute,
		Message: "Too many requests",
		Skip: func(c fiber.Ctx) bool {
			return c.Get(middlewares.APIKeyHeader) != "" || mcpserver.IsPath(c.Path())
		},
	}.Handler(store)
}

func Health(store *db.Store) fiber.Handler {
	return func(c fiber.Ctx) error {
		if string(c.Request().URI().PathOriginal()) != "/healthz" {
			return c.Next()
		}
		ctx, cancel := context.WithTimeout(c.Context(), healthTimeout)
		defer cancel()
		if err := store.Ping(ctx); err != nil {
			return c.SendStatus(fiber.StatusServiceUnavailable)
		}
		return c.SendStatus(fiber.StatusOK)
	}
}

func accountLimiter[M interface{ GetEmail() string }](store *db.Store) fiber.Handler {
	return middlewares.RateLimit{
		Name:    "account",
		Limit:   10,
		Window:  15 * time.Minute,
		Message: "Too many attempts for this account, try again later",
		By: func(c fiber.Ctx) string {
			return crypto.HashSHA256(strings.ToLower(c.Locals("req").(M).GetEmail()))
		},
	}.Handler(store)
}

func credentialLimiter(store *db.Store) fiber.Handler {
	return middlewares.RateLimit{
		Name:    "credentials",
		Limit:   5,
		Window:  time.Minute,
		Message: "Too many attempts, try again in a minute",
	}.Handler(store)
}
