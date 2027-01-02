package oauth

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"

	"gateway/db"
	rpc "gateway/grpc/calls"
	"gateway/schema"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/gofiber/fiber/v3"
)

type consentRequest struct {
	Request       string   `json:"request"`
	Name          string   `json:"name"`
	Scopes        []string `json:"scopes"`
	Folders       []string `json:"folders"`
	ExpiresInDays int32    `json:"expires_in_days"`
}

type consentDetails struct {
	App          string   `json:"app"`
	AppTitle     string   `json:"app_title"`
	Name         string   `json:"name"`
	ClientHost   string   `json:"client_host,omitempty"`
	RedirectKind string   `json:"redirect_kind"`
	RedirectTo   string   `json:"redirect_to"`
	Scopes       []string `json:"scopes"`
}

type consentResult struct {
	RedirectURL string `json:"redirect_url"`
}

func (s *Server) load(c fiber.Ctx) (consentRequest, authorization, error) {
	var (
		body    consentRequest
		request authorization
	)
	if err := c.Bind().JSON(&body); err != nil || body.Request == "" {
		return body, request, fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}
	err := s.store.GetAuthorization(c.Context(), body.Request, &request)
	if errors.Is(err, db.ErrNotFound) {
		return body, request, fiber.NewError(fiber.StatusNotFound, "This connection request has expired or was already answered. Start again from the app.")
	}
	if err != nil {
		slog.LogAttrs(c.Context(), slog.LevelError, "reading authorization request", slog.Any("error", err))
		return body, request, fiber.NewError(fiber.StatusServiceUnavailable, "Service unavailable")
	}
	return body, request, nil
}

func (s *Server) ConsentDetails(c fiber.Ctx) error {
	_, request, err := s.load(c)
	if err != nil {
		return err
	}
	resource := s.requestResource(request)
	details := consentDetails{App: resource.App, AppTitle: resource.Name, Name: request.Client.Name, Scopes: request.Scopes}
	details.RedirectKind, details.RedirectTo = describeRedirect(request.RedirectURI)
	if isMetadataID(request.Client.ID) {
		if u, err := url.Parse(request.Client.ID); err == nil {
			details.ClientHost = u.Host
		}
	}
	return c.JSON(details)
}

func (s *Server) Approve(c fiber.Ctx) error {
	body, request, err := s.load(c)
	if err != nil {
		return err
	}
	info := c.Locals("auth").(*schema.AuthInfo)
	resource := s.requestResource(request)
	if !resource.Usable(info.Identity) {
		return fiber.NewError(fiber.StatusForbidden, "Your account can't use "+resource.Name)
	}
	if !subset(body.Scopes, resource.Scopes) {
		return fiber.NewError(fiber.StatusBadRequest, "Those permissions don't belong to "+resource.Name)
	}
	in := &auth.AuthorizeOAuthClientRequest{
		UserId:        int32(info.UserID),
		ClientId:      request.Client.ID,
		Name:          cleanName(body.Name),
		RedirectUri:   request.RedirectURI,
		CodeChallenge: request.Challenge,
		ExpiresInDays: body.ExpiresInDays,
		Scopes:        body.Scopes,
		Folders:       body.Folders,
	}
	if err := s.validator.Validate(in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	res, err := rpc.Call(c, func(ctx context.Context) (*auth.AuthorizeOAuthClientResponse, error) {
		return s.auth.AuthorizeOAuthClient(ctx, in)
	})
	if err != nil {
		return err
	}
	return s.finish(c, body.Request, request, url.Values{"code": {res.GetCode()}})
}

func (s *Server) Deny(c fiber.Ctx) error {
	body, request, err := s.load(c)
	if err != nil {
		return err
	}
	return s.finish(c, body.Request, request, url.Values{"error": {"access_denied"}, "error_description": {"The user declined"}})
}

func (s *Server) finish(c fiber.Ctx, id string, request authorization, params url.Values) error {
	if err := s.store.DeleteAuthorization(c.Context(), id); err != nil {
		slog.LogAttrs(c.Context(), slog.LevelWarn, "deleting authorization request", slog.Any("error", err))
	}
	target, err := s.answer(request, params)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(consentResult{RedirectURL: target})
}

func (s *Server) requestResource(request authorization) Resource {
	for _, res := range s.cfg.Resources {
		if res.App == request.Resource {
			return res
		}
	}
	return s.cfg.Resources[0]
}

func subset(scopes, allowed []string) bool {
	return !slices.ContainsFunc(scopes, func(scope string) bool { return !slices.Contains(allowed, scope) })
}
