package db

import (
	"context"
	"strconv"
	"time"
)

const rateLimitPrefix = "ratelimit:"

type RateLimitResult struct {
	Allowed    bool
	Remaining  int
	RetryAfter time.Duration
}

func (s *Store) Allow(ctx context.Context, bucket string, limit int, window time.Duration) (RateLimitResult, error) {
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()

	now := time.Now()
	windowMs := window.Milliseconds()
	index := now.UnixMilli() / windowMs
	elapsed := now.UnixMilli() - index*windowMs

	tag := rateLimitPrefix + "{" + bucket + "}:"
	keys := []string{tag + strconv.FormatInt(index, 10), tag + strconv.FormatInt(index-1, 10)}

	res, err := slidingWindowScript.Run(ctx, s.client, keys, limit, windowMs, elapsed).Int64Slice()
	if err != nil {
		return RateLimitResult{}, err
	}

	result := RateLimitResult{Allowed: res[0] == 1, Remaining: int(res[1])}
	if !result.Allowed {
		result.RetryAfter = time.Duration(windowMs-elapsed) * time.Millisecond
	}
	return result, nil
}
