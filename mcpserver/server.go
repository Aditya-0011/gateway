package mcpserver

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"gateway/schema"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const callTimeout = 9500 * time.Millisecond

type accessKey struct{}

type session struct {
	app    App
	info   *schema.AuthInfo
	userID int32
}

func (s *session) can(name string) bool {
	scope, ok := s.app.scope(name)
	if !ok || !slices.Contains(s.info.AccessToken.Scopes, name) {
		return false
	}
	return scope.Permission == "" || s.info.HasPermission(scope.Permission)
}

type toolset struct {
	app          App
	instructions func(*session) string
	register     func(*session, *mcp.Server)
}

func (t toolset) handler() fiber.Handler {
	schemas := mcp.NewSchemaCache()

	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		ctx, ok := adaptor.LocalContextFromHTTPRequest(r)
		if !ok {
			return nil
		}
		info, ok := ctx.Value(accessKey{}).(*schema.AuthInfo)
		if !ok || info.AccessToken == nil {
			return nil
		}
		s := &session{app: t.app, info: info, userID: int32(info.UserID)}
		srv := mcp.NewServer(
			&mcp.Implementation{Name: t.app.Name, Title: t.app.Title, Version: "1.0.0"},
			&mcp.ServerOptions{
				Instructions: t.instructions(s),
				SchemaCache:  schemas,
				Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
			},
		)
		t.register(s, srv)
		return srv
	}, &mcp.StreamableHTTPOptions{
		Stateless:                  true,
		JSONResponse:               true,
		DisableLocalhostProtection: true,
	})
	serve := adaptor.HTTPHandlerWithContext(handler)

	return func(c fiber.Ctx) error {
		info, _ := c.Locals("auth").(*schema.AuthInfo)
		c.SetContext(context.WithValue(c.Context(), accessKey{}, info))
		return serve(c)
	}
}

func readOnly() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
}

func write(destructive bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{DestructiveHint: new(destructive), OpenWorldHint: new(false)}
}

func add[In, Out any](s *session, srv *mcp.Server, name, title string, hints *mcp.ToolAnnotations, description string, call func(context.Context, In) (Out, error)) {
	hints.Title = title
	mcp.AddTool(srv, &mcp.Tool{Name: name, Title: title, Description: description, Annotations: hints},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
			ctx, cancel := context.WithTimeout(ctx, callTimeout)
			defer cancel()

			start := time.Now()
			out, err := call(ctx, in)
			err = toolError(ctx, s.app, name, err)

			level := slog.LevelInfo
			attrs := []slog.Attr{
				slog.String("app", s.app.Name),
				slog.String("tool", name),
				slog.Int("userId", s.info.UserID),
				slog.Int("tokenId", s.info.AccessToken.ID),
				slog.Duration("duration", time.Since(start)),
			}
			if err != nil {
				level = slog.LevelWarn
				attrs = append(attrs, slog.String("error", err.Error()))
			}
			slog.LogAttrs(ctx, level, "MCP tool call", attrs...)
			return nil, out, err
		})
}
