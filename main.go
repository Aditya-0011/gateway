package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"gateway/db"
	"gateway/grpc/clients"
	"gateway/internal/config"
	"gateway/internal/metrics"
	"gateway/middlewares"
	"gateway/routes"

	"github.com/bytedance/sonic"
	"github.com/gofiber/fiber/v3"
	recoverer "github.com/gofiber/fiber/v3/middleware/recover"
)

const (
	startupTimeout  = 10 * time.Second
	shutdownTimeout = 10 * time.Second
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if err := run(); err != nil {
		slog.Error("gateway failed", slog.Any("error", err))
		os.Exit(1)
	}
}

func run() error {
	slog.Info("runtime config",
		slog.Int("GOMAXPROCS", runtime.GOMAXPROCS(0)),
		slog.Int64("GOMEMLIMIT_MiB", debug.SetMemoryLimit(-1)/1024/1024),
	)

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	metricsAddr, err := metrics.AddrFromEnv()
	if err != nil {
		return err
	}

	startCtx, cancel := context.WithTimeout(context.Background(), startupTimeout)
	defer cancel()

	store, err := db.Connect(startCtx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer store.Close()
	slog.Info("connected to redis")

	serviceClients, err := clients.New(cfg)
	if err != nil {
		return err
	}
	defer serviceClients.Close()

	stopMetrics, err := metrics.Start(metricsAddr)
	if err != nil {
		return err
	}
	defer stopMetrics()

	app := fiber.New(fiberConfig(cfg))

	app.Use(metrics.Middleware(routes.Lanes(cfg)))
	app.Use(recoverer.New(recoverer.Config{
		EnableStackTrace: true,
		StackTraceHandler: func(c fiber.Ctx, r any) {
			slog.LogAttrs(c.Context(), slog.LevelError, "recovered panic",
				slog.Any("panic", r), slog.String("path", c.Path()), slog.String("stack", string(debug.Stack())))
		},
		PanicHandler: func(fiber.Ctx, any) error { return fiber.ErrInternalServerError },
	}))
	app.Get("/healthz", routes.Health(store))
	app.Use(middlewares.Logger())
	app.Use(middlewares.SecurityHeaders())
	app.Use(routes.CORS(cfg, store, serviceClients.Auth))
	app.Use(routes.GlobalLimiter(store))

	if err := routes.Setup(app, cfg, store, serviceClients); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	listenErr := make(chan error, 1)
	go func() {
		listenErr <- app.Listen(net.JoinHostPort(cfg.BindAddr, cfg.Port), fiber.ListenConfig{DisableStartupMessage: true})
	}()
	slog.Info("gateway listening", slog.String("addr", cfg.BindAddr), slog.String("port", cfg.Port))

	select {
	case <-ctx.Done():
		slog.Info("shutdown signal received")
	case err := <-listenErr:
		return err
	}

	if err := app.ShutdownWithTimeout(shutdownTimeout); err != nil {
		slog.Warn("shutdown did not complete cleanly", slog.Any("error", err))
	}
	return nil
}

func fiberConfig(cfg config.Config) fiber.Config {
	fc := fiber.Config{
		AppName:           "Gateway",
		JSONEncoder:       sonic.Marshal,
		JSONDecoder:       sonic.Unmarshal,
		ReduceMemoryUsage: true,
		BodyLimit:         5 << 19,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	if !cfg.Dev {
		fc.ProxyHeader = fiber.HeaderXForwardedFor
		fc.TrustProxy = true
		fc.EnableIPValidation = true
		fc.TrustProxyConfig = fiber.TrustProxyConfig{Loopback: true}
	}
	return fc
}
