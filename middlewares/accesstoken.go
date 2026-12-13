package middlewares

import (
	"log/slog"
	"slices"
	"strings"

	"gateway/schema"

	"github.com/Aditya-0011/common/contracts/go/auth"
	"github.com/gofiber/fiber/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const bearerScheme = "Bearer "

func (a *Authenticator) AccessToken() fiber.Handler {
	return func(c fiber.Ctx) error {
		if origin := c.Get(fiber.HeaderOrigin); origin != "" && !slices.Contains(a.origins, origin) {
			return fiber.NewError(fiber.StatusForbidden, "Origin not allowed")
		}

		header := c.Get(fiber.HeaderAuthorization)
		if len(header) <= len(bearerScheme) || !strings.EqualFold(header[:len(bearerScheme)], bearerScheme) {
			return invalidAccessToken(c)
		}

		res, err := a.auth.ValidateAccessToken(c.Context(), &auth.ValidateAccessTokenRequest{Token: strings.TrimSpace(header[len(bearerScheme):])})
		if err != nil {
			if code := status.Code(err); code == codes.NotFound || code == codes.InvalidArgument {
				return invalidAccessToken(c)
			}
			slog.LogAttrs(c.Context(), slog.LevelError, "validating access token", slog.Any("error", err))
			return fiber.NewError(fiber.StatusServiceUnavailable, "Auth service unavailable")
		}

		c.Locals("auth", &schema.AuthInfo{
			Identity: schema.IdentityFrom(res.GetIdentity()),
			AccessToken: &schema.AccessToken{
				ID:      int(res.GetTokenId()),
				Scopes:  res.GetScopes(),
				Folders: res.GetFolders(),
			},
		})
		return c.Next()
	}
}

func invalidAccessToken(c fiber.Ctx) error {
	c.Set(fiber.HeaderWWWAuthenticate, "Bearer")
	return fiber.NewError(fiber.StatusUnauthorized, "Invalid or expired access token")
}
