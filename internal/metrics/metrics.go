package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	DefaultAddr     = "127.0.0.1:9300"
	unmatched       = "unmatched"
	otherLane       = "other"
	shutdownTimeout = 3 * time.Second
)

var latencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

var (
	Registry = prometheus.NewRegistry()

	requests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "gateway_http_requests_total",
		Help: "HTTP requests answered by the gateway, by service lane, route pattern, method and status class.",
	}, []string{"host", "route", "method", "status_class"})

	duration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "gateway_http_request_duration_seconds",
		Help:    "Time the gateway took to answer HTTP requests, by service lane and route pattern.",
		Buckets: latencyBuckets,
	}, []string{"host", "route"})

	rateLimited = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "gateway_rate_limited_total",
		Help: "Requests rejected by a rate limiter, by limiter name.",
	}, []string{"limiter"})

	redisErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "gateway_redis_errors_total",
		Help: "Redis operations that failed (misses excluded).",
	})
)

func init() {
	Registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		requests,
		duration,
		rateLimited,
		redisErrors,
	)
}

func RateLimited(limiter string) {
	rateLimited.WithLabelValues(limiter).Inc()
}

func RedisError() {
	redisErrors.Inc()
}

func Middleware(lanes map[string]string) fiber.Handler {
	return func(c fiber.Ctx) error {
		start := time.Now()
		route := unmatched
		if endpoint := c.Endpoint(); endpoint != nil {
			route = endpoint.Path
		}
		lane := laneFor(lanes, c.Hostname())
		method := methodLabel(c.Method())

		err := c.Next()

		code := c.Response().StatusCode()
		if err != nil {
			code = fiber.StatusInternalServerError
			if fiberErr, ok := errors.AsType[*fiber.Error](err); ok {
				code = fiberErr.Code
			}
		}

		duration.WithLabelValues(lane, route).Observe(time.Since(start).Seconds())
		requests.WithLabelValues(lane, route, method, statusClass(code)).Inc()
		return err
	}
}

func laneFor(lanes map[string]string, hostname string) string {
	if lane, ok := lanes[strings.ToLower(hostname)]; ok {
		return lane
	}
	return otherLane
}

func methodLabel(method string) string {
	switch method {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodPost, fiber.MethodPut, fiber.MethodPatch,
		fiber.MethodDelete, fiber.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

func statusClass(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 300:
		return "3xx"
	case code >= 200:
		return "2xx"
	default:
		return "1xx"
	}
}

func AddrFromEnv() (string, error) {
	addr := os.Getenv("METRICS_ADDR")
	if addr == "" {
		addr = DefaultAddr
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return "", fmt.Errorf("METRICS_ADDR %q must be host:port: %w", addr, err)
	}
	return addr, nil
}

func versionHandler(w http.ResponseWriter, _ *http.Request) {
	version := os.Getenv("APP_VERSION")
	if version == "" {
		version = "dev"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"version": version})
}

func NewServer(addr string) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(Registry, promhttp.HandlerOpts{MaxRequestsInFlight: 2}))
	mux.HandleFunc("GET /version", versionHandler)
	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
}

func Start(addr string) (func(), error) {
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", addr, err)
	}

	srv := NewServer(addr)
	go func() {
		slog.Info("metrics server listening", slog.String("address", lis.Addr().String()))
		if err := srv.Serve(lis); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("metrics server stopped unexpectedly", slog.Any("error", err))
		}
	}()

	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			slog.Warn("metrics server did not stop cleanly", slog.Any("error", err))
		}
	}, nil
}
