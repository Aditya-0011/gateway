package mcpserver

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/Aditya-0011/common/contracts/go/grpcx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	errInternal    = errors.New("something went wrong on the server")
	errUnavailable = errors.New("Folio is unavailable right now, try again shortly")
	errNotFound    = errors.New("note not found")
	errEncrypted   = errors.New("this note is encrypted, so it isn't available here; it can only be opened in Folio")
	errFolder      = errors.New("this connection isn't allowed to use that folder")
)

type userError struct{ message string }

func (e userError) Error() string { return e.message }

func toolError(ctx context.Context, tool string, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[userError](err); ok {
		return err
	}
	for _, known := range []error{errNotFound, errEncrypted, errFolder} {
		if errors.Is(err, known) {
			return err
		}
	}

	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return errUnavailable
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
		return errUnavailable
	}
	slog.LogAttrs(ctx, slog.LevelError, "mcp tool failed", slog.String("tool", tool), slog.Any("error", err))
	return errInternal
}
