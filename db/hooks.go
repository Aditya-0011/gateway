package db

import (
	"context"
	"errors"

	"gateway/internal/metrics"

	driver "github.com/redis/go-redis/v9"
)

type errorHook struct{}

func (errorHook) DialHook(next driver.DialHook) driver.DialHook {
	return next
}

func (errorHook) ProcessHook(next driver.ProcessHook) driver.ProcessHook {
	return func(ctx context.Context, cmd driver.Cmder) error {
		err := next(ctx, cmd)
		if countable(err) {
			metrics.RedisError()
		}
		return err
	}
}

func (errorHook) ProcessPipelineHook(next driver.ProcessPipelineHook) driver.ProcessPipelineHook {
	return func(ctx context.Context, cmds []driver.Cmder) error {
		err := next(ctx, cmds)
		failed := countable(err)
		for _, cmd := range cmds {
			failed = failed || countable(cmd.Err())
		}
		if failed {
			metrics.RedisError()
		}
		return err
	}
}

func countable(err error) bool {
	return err != nil &&
		!errors.Is(err, driver.Nil) &&
		!errors.Is(err, context.Canceled) &&
		!driver.HasErrorPrefix(err, "NOSCRIPT")
}
