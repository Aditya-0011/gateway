package mcpserver

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	grpcx "github.com/Aditya-0011/infra-common/grpcx/go"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var errInternal = errors.New("something went wrong on the server")

type userError struct{ message string }

func (e userError) Error() string { return e.message }

func unavailable(app App) error {
	return userError{app.Title + " is unavailable right now, try again shortly"}
}

func toolError(ctx context.Context, app App, tool string, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[userError](err); ok {
		return err
	}

	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return unavailable(app)
	}

	st := status.Convert(err)
	switch st.Code() {
	case codes.InvalidArgument, codes.NotFound, codes.AlreadyExists, codes.Aborted, codes.FailedPrecondition, codes.OutOfRange:
		return errors.New(st.Message())
	case codes.ResourceExhausted:
		if !strings.Contains(st.Message(), "larger than max") {
			return errors.New(st.Message())
		}
	case codes.PermissionDenied:
		if !grpcx.IsServiceCredentialsError(err) {
			return errors.New(st.Message())
		}
	case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled:
		return unavailable(app)
	}
	slog.LogAttrs(ctx, slog.LevelError, "mcp tool failed", slog.String("app", app.Name), slog.String("tool", tool), slog.Any("error", err))
	return errInternal
}
