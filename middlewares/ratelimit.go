package middlewares

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"time"

	"gateway/db"
	"gateway/internal/metrics"

	"github.com/gofiber/fiber/v3"
)

type RateLimit struct {
	Name    string
	Limit   int
	Window  time.Duration
	Message string
	By      func(fiber.Ctx) string
	Skip    func(fiber.Ctx) bool
}

func (r RateLimit) Handler(store *db.Store) fiber.Handler {
	return func(c fiber.Ctx) error {
		if r.Skip != nil && r.Skip(c) {
			return c.Next()
		}
		subject := c.IP()
		if r.By != nil {
			subject = r.By(c)
		}
		if err := r.Check(c, store, subject); err != nil {
			return err
		}
		return c.Next()
	}
}

func (r RateLimit) Take(ctx context.Context, store *db.Store, subject string) error {
	res, err := store.Allow(ctx, r.Name+":"+subject, r.Limit, r.Window)
	if err != nil {
		slog.LogAttrs(ctx, slog.LevelError, "rate limiter unavailable", slog.Any("error", err))
		return errors.New("Service unavailable")
	}
	if !res.Allowed {
		metrics.RateLimited(r.Name)
		return errors.New(r.Message)
	}
	return nil
}

func (r RateLimit) Check(c fiber.Ctx, store *db.Store, subject string) error {
	res, err := store.Allow(c.Context(), r.Name+":"+subject, r.Limit, r.Window)
	if err != nil {
		slog.LogAttrs(c.Context(), slog.LevelError, "rate limiter unavailable", slog.Any("error", err))
		return fiber.NewError(fiber.StatusServiceUnavailable, "Service unavailable")
	}

	c.Set("X-RateLimit-Limit", strconv.Itoa(r.Limit))
	c.Set("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))

	if !res.Allowed {
		metrics.RateLimited(r.Name)
		c.Set(fiber.HeaderRetryAfter, strconv.Itoa(int(math.Ceil(res.RetryAfter.Seconds()))))
		return fiber.NewError(fiber.StatusTooManyRequests, r.Message)
	}
	return nil
}
