package middlewares

import (
	"log/slog"
	"slices"
	"strings"

	"gateway/schema"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/gofiber/fiber/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const bearerScheme = "Bearer "

func (a *Authenticator) AccessToken(resourceMetadata string) fiber.Handler {
	challenge := `Bearer resource_metadata="` + resourceMetadata + `"`
	invalid := func(c fiber.Ctx, reason string) error {
		c.Set(fiber.HeaderWWWAuthenticate, challenge+reason)
		return fiber.NewError(fiber.StatusUnauthorized, "Invalid or expired access token")
	}

	return func(c fiber.Ctx) error {
		if origin := c.Get(fiber.HeaderOrigin); origin != "" && !slices.Contains(a.origins, origin) {
			return fiber.NewError(fiber.StatusForbidden, "Origin not allowed")
		}

		header := c.Get(fiber.HeaderAuthorization)
		if len(header) <= len(bearerScheme) || !strings.EqualFold(header[:len(bearerScheme)], bearerScheme) {
			return invalid(c, "")
		}

		res, err := a.auth.ValidateAccessToken(c.Context(), &auth.ValidateAccessTokenRequest{Token: strings.TrimSpace(header[len(bearerScheme):])})
		if err != nil {
			if code := status.Code(err); code == codes.NotFound || code == codes.InvalidArgument {
				return invalid(c, `, error="invalid_token"`)
			}
			slog.LogAttrs(c.Context(), slog.LevelError, "validating access token", slog.Any("error", err))
			return fiber.NewError(fiber.StatusServiceUnavailable, "Auth service unavailable")
		}

		c.Locals("auth", &schema.AuthInfo{
			Identity: schema.IdentityFrom(res.GetIdentity()),
			AccessToken: &schema.AccessToken{
				ID:      int(res.GetTokenId()),
				Name:    res.GetName(),
				Scopes:  res.GetScopes(),
				Folders: res.GetFolders(),
			},
		})
		return c.Next()
	}
}

func RequireScope(resourceMetadata string, scopes []string) fiber.Handler {
	challenge := `Bearer error="insufficient_scope", scope="` + scopes[0] + `", resource_metadata="` + resourceMetadata + `"`
	return func(c fiber.Ctx) error {
		info, ok := authInfo(c)
		if !ok || info.AccessToken == nil || !slices.ContainsFunc(info.AccessToken.Scopes, func(s string) bool { return slices.Contains(scopes, s) }) {
			c.Set(fiber.HeaderWWWAuthenticate, challenge)
			return fiber.NewError(fiber.StatusForbidden, "This token has no permissions for this server")
		}
		return c.Next()
	}
}
