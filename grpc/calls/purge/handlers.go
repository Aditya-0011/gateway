package purge

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"gateway/db"
	rpc "gateway/grpc/calls"
	"gateway/schema"

	"github.com/Aditya-0011/infra-common/contracts/go/auth"
	"github.com/bytedance/sonic"
	"github.com/gofiber/fiber/v3"
)

const listFailedMessage = "Could not list this service's user data"

type Handlers struct {
	store    *db.Store
	auth     auth.AuthServiceClient
	services []Service
}

func New(store *db.Store, authClient auth.AuthServiceClient, services []Service) *Handlers {
	return &Handlers{store: store, auth: authClient, services: services}
}

func isNotFound(err error) bool {
	fiberErr, ok := errors.AsType[*fiber.Error](err)
	return ok && fiberErr.Code == fiber.StatusNotFound
}

func (h *Handlers) warn(c fiber.Ctx, action string, err error) {
	if err != nil {
		slog.LogAttrs(c.Context(), slog.LevelError, action, slog.Any("error", err))
	}
}

func (h *Handlers) DeleteUser(c fiber.Ctx) error {
	req := c.Locals("req").(*auth.TargetUserRequest)
	adminID, target := req.GetUserId(), req.GetTargetUserId()
	if target == adminID {
		return fiber.NewError(fiber.StatusBadRequest, "This action is not allowed on the administrator account")
	}

	exists := true
	if _, err := rpc.Call(c, func(ctx context.Context) (*auth.SimpleResponse, error) {
		return h.auth.SetUserStatus(ctx, &auth.SetUserStatusRequest{
			UserId:       adminID,
			TargetUserId: target,
			Status:       auth.UserStatus_USER_STATUS_DISABLED,
		})
	}); err != nil {
		if !isNotFound(err) {
			return err
		}
		exists = false
	}
	h.warn(c, "revoking sessions of user being deleted", h.store.RevokeUser(c.Context(), int(target)))

	if failed := h.purgeAll(c, adminID, target); len(failed) > 0 {
		names := make([]string, len(failed))
		labels := make([]string, len(failed))
		for i, s := range failed {
			names[i], labels[i] = s.Name, s.Label
		}
		return c.Status(fiber.StatusBadGateway).JSON(schema.PurgeFailedResponse{
			Message: "Could not delete the user's data in " + strings.Join(labels, ", ") + ". The user stays disabled; retry to finish.",
			Failed:  names,
		})
	}

	if exists {
		if _, err := rpc.Call(c, func(ctx context.Context) (*auth.SimpleResponse, error) {
			return h.auth.DeleteUser(ctx, req)
		}); err != nil && !isNotFound(err) {
			return err
		}
	}
	h.warn(c, "revoking sessions of deleted user", h.store.RevokeUser(c.Context(), int(target)))
	return c.JSON(schema.MessageResponse{Message: "User deleted"})
}

func (h *Handlers) purgeAll(c fiber.Ctx, adminID, target int32) []Service {
	errs := make([]error, len(h.services))
	var wg sync.WaitGroup
	for i, s := range h.services {
		ctx, cancel := context.WithTimeout(c.Context(), rpc.Timeout)
		wg.Go(func() {
			defer cancel()
			errs[i] = s.Purge(ctx, adminID, target)
		})
	}
	wg.Wait()

	var failed []Service
	for i, err := range errs {
		if err != nil {
			slog.LogAttrs(c.Context(), slog.LevelError, "purging user data",
				slog.String("service", h.services[i].Name), slog.Int("target_user_id", int(target)), slog.Any("error", err))
			failed = append(failed, h.services[i])
		}
	}
	return failed
}

func (h *Handlers) Orphans(c fiber.Ctx) error {
	req := c.Locals("req").(*auth.UserRequest)
	adminID := req.GetUserId()

	lists := make([][]int32, len(h.services))
	errs := make([]error, len(h.services))
	var wg sync.WaitGroup
	for i, s := range h.services {
		ctx, cancel := context.WithTimeout(c.Context(), rpc.Timeout)
		wg.Go(func() {
			defer cancel()
			lists[i], errs[i] = s.List(ctx, adminID)
		})
	}
	users, authErr := rpc.Call(c, func(ctx context.Context) (*auth.UsersResponse, error) {
		return h.auth.ListUsers(ctx, req)
	})
	wg.Wait()
	if authErr != nil {
		return authErr
	}

	known := make(map[int32]struct{}, len(users.GetUsers()))
	for _, u := range users.GetUsers() {
		known[u.GetId()] = struct{}{}
	}

	report := schema.OrphansResponse{Services: make([]schema.OrphanService, 0, len(h.services))}
	for i, s := range h.services {
		entry := schema.OrphanService{Service: s.Name, UserIDs: []int32{}}
		if errs[i] != nil {
			slog.LogAttrs(c.Context(), slog.LevelError, "listing user data",
				slog.String("service", s.Name), slog.Any("error", errs[i]))
			entry.Error = listFailedMessage
		} else {
			for _, id := range lists[i] {
				if _, ok := known[id]; !ok {
					entry.UserIDs = append(entry.UserIDs, id)
				}
			}
			slices.Sort(entry.UserIDs)
			entry.UserIDs = slices.Compact(entry.UserIDs)
		}
		report.Services = append(report.Services, entry)
	}
	return c.JSON(report)
}

func (h *Handlers) PurgeOrphan(c fiber.Ctx) error {
	if !strings.HasPrefix(c.Get(fiber.HeaderContentType), fiber.MIMEApplicationJSON) {
		return fiber.NewError(fiber.StatusUnsupportedMediaType, "Content-Type must be application/json")
	}
	var req schema.PurgeOrphanRequest
	if err := sonic.Unmarshal(c.Body(), &req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}
	idx := slices.IndexFunc(h.services, func(s Service) bool { return s.Name == strings.TrimSpace(req.Service) })
	if idx < 0 {
		return fiber.NewError(fiber.StatusBadRequest, "service: must be one of manager, wallet, tools")
	}
	if req.TargetUserID <= 0 {
		return fiber.NewError(fiber.StatusBadRequest, "target_user_id: value must be greater than 0")
	}
	svc := h.services[idx]
	adminID := int32(c.Locals("auth").(*schema.AuthInfo).UserID)

	users, err := rpc.Call(c, func(ctx context.Context) (*auth.UsersResponse, error) {
		return h.auth.ListUsers(ctx, &auth.UserRequest{UserId: adminID})
	})
	if err != nil {
		return err
	}
	if slices.ContainsFunc(users.GetUsers(), func(u *auth.User) bool { return u.GetId() == req.TargetUserID }) {
		return fiber.NewError(fiber.StatusConflict, "This user still exists. Delete the user instead.")
	}

	ctx, cancel := context.WithTimeout(c.Context(), rpc.Timeout)
	defer cancel()
	if err := svc.Purge(ctx, adminID, req.TargetUserID); err != nil {
		slog.LogAttrs(c.Context(), slog.LevelError, "purging orphaned data",
			slog.String("service", svc.Name), slog.Int("target_user_id", int(req.TargetUserID)), slog.Any("error", err))
		return rpc.HTTPError(c, err)
	}
	return c.JSON(schema.MessageResponse{Message: "Orphaned data purged"})
}
