package routes

import (
	"time"

	"gateway/db"
	"gateway/middlewares"
	"gateway/oauth"

	"github.com/gofiber/fiber/v3"
)

func oauthRoutes(r fiber.Router, store *db.Store, authz *oauth.Server) {
	registerLimit := middlewares.RateLimit{
		Name:    "oauth-register",
		Limit:   20,
		Window:  time.Hour,
		Message: "Too many registrations, try again later",
	}.Handler(store)
	authorizeLimit := middlewares.RateLimit{
		Name:    "oauth-authorize",
		Limit:   20,
		Window:  time.Minute,
		Message: "Too many requests, try again in a minute",
	}.Handler(store)

	for _, suffix := range []string{"", mcpPath} {
		get(r, oauth.ResourceMetadataPath+suffix, chain{authz.ResourceMetadata})
		get(r, oauth.ServerMetadataPath+suffix, chain{authz.ServerMetadata})
	}
	post(r, oauth.RegisterPath, chain{registerLimit, authz.Register})
	get(r, oauth.AuthorizePath, chain{authorizeLimit, authz.Authorize})
	post(r, oauth.TokenPath, chain{authz.Token})
	post(r, oauth.RevokePath, chain{authz.Revoke})
}
