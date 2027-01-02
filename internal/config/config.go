package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	grpcx "github.com/Aditya-0011/infra-common/grpcx/go"
)

var devOrigins = []string{
	"http://localhost:5173", "http://127.0.0.1:5173",
	"http://localhost:5174", "http://127.0.0.1:5174",
	"http://localhost:5175", "http://127.0.0.1:5175",
}

type Config struct {
	Dev            bool
	BindAddr       string
	Port           string
	Domain         string
	APIDomain      string
	ConsoleURL     string
	AllowedOrigins []string
	RedisURL       string

	AuthService    grpcx.ClientConfig
	ManagerService grpcx.ClientConfig
	WalletService  grpcx.ClientConfig
	ToolsService   grpcx.ClientConfig
}

func Load() (Config, error) {
	var errs []error

	cfg := Config{
		Dev:      os.Getenv("DEVELOPMENT") == "true",
		BindAddr: os.Getenv("BIND_ADDR"),
		Port:     envOr("PORT", "3000"),
		Domain:   strings.TrimPrefix(strings.TrimSpace(os.Getenv("DOMAIN")), "."),
		RedisURL: os.Getenv("REDIS_URL"),
	}

	if cfg.BindAddr == "" && !cfg.Dev {
		cfg.BindAddr = "127.0.0.1"
	}
	if cfg.RedisURL == "" {
		errs = append(errs, errors.New("REDIS_URL is not set"))
	}
	if cfg.Domain == "" && !cfg.Dev {
		errs = append(errs, errors.New("DOMAIN is not set"))
	}
	cfg.APIDomain = strings.TrimPrefix(strings.TrimSpace(os.Getenv("API_DOMAIN")), ".")
	if cfg.APIDomain == "" && cfg.Domain != "" {
		cfg.APIDomain = "api." + cfg.Domain
	}

	cfg.ConsoleURL = strings.TrimSuffix(strings.TrimSpace(os.Getenv("CONSOLE_URL")), "/")
	if cfg.ConsoleURL == "" {
		if cfg.Dev {
			cfg.ConsoleURL = devOrigins[0]
		} else {
			cfg.ConsoleURL = "https://console." + cfg.Domain
		}
	}
	if !cfg.Dev && !strings.HasPrefix(cfg.ConsoleURL, "https://") {
		errs = append(errs, errors.New("CONSOLE_URL must use https"))
	}

	cfg.AllowedOrigins = splitList(os.Getenv("CORS_ALLOWED_ORIGINS"))
	if len(cfg.AllowedOrigins) == 0 {
		if cfg.Dev {
			cfg.AllowedOrigins = devOrigins
		} else {
			errs = append(errs, errors.New("CORS_ALLOWED_ORIGINS is not set"))
		}
	}
	for _, o := range cfg.AllowedOrigins {
		if !cfg.Dev && !strings.HasPrefix(o, "https://") {
			errs = append(errs, fmt.Errorf("CORS origin %q must use https", o))
		}
	}

	token, err := grpcx.TokenFromEnv()
	if err != nil {
		errs = append(errs, err)
	}
	ca := os.Getenv("INTERNAL_TLS_CA")
	serverName := os.Getenv("INTERNAL_TLS_SERVER_NAME")

	service := func(env string) grpcx.ClientConfig {
		addr := os.Getenv(env)
		if addr == "" {
			errs = append(errs, fmt.Errorf("%s is not set", env))
		}
		return grpcx.ClientConfig{Addr: addr, AuthToken: token, TLSCAFile: ca, TLSServerName: serverName}
	}
	cfg.AuthService = service("AUTH_SERVICE_ADDR")
	cfg.ManagerService = service("MANAGER_SERVICE_ADDR")
	cfg.WalletService = service("WALLET_SERVICE_ADDR")
	cfg.ToolsService = service("TOOLS_SERVICE_ADDR")

	return cfg, errors.Join(errs...)
}

func (c Config) Host(service string) string {
	return service + "." + c.APIDomain
}

func (c Config) URL(service string) string {
	if c.Dev {
		return "http://localhost:" + c.Port
	}
	return "https://" + c.Host(service)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func splitList(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
