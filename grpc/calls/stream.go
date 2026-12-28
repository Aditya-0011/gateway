package calls

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"

	"github.com/gofiber/fiber/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const maxPendingBytes = 32 << 20

type dataChunk[T any] interface {
	*T
	GetData() []byte
}

func Stream[T any, P dataChunk[T]](c fiber.Ctx, open func(context.Context) (grpc.ServerStreamingClient[T], error)) (P, io.ReadCloser, error) {
	ctx, cancel := context.WithTimeout(c.Context(), Timeout)

	stream, err := open(ctx)
	if err != nil {
		cancel()
		return nil, nil, toHTTPError(c, err)
	}
	first, err := stream.Recv()
	if err != nil {
		cancel()
		if errors.Is(err, io.EOF) {
			err = status.Error(codes.Internal, "empty stream")
		}
		return nil, nil, toHTTPError(c, err)
	}

	body := newStreamBody(cancel)
	body.push(P(first).GetData())
	go func() {
		defer cancel()
		for {
			chunk, err := stream.Recv()
			if err != nil {
				body.finish(err)
				return
			}
			if !body.push(P(chunk).GetData()) {
				return
			}
		}
	}()
	return P(first), body, nil
}

type streamBody struct {
	cancel  context.CancelFunc
	mu      sync.Mutex
	ready   *sync.Cond
	chunks  [][]byte
	pending int
	err     error
}

func newStreamBody(cancel context.CancelFunc) *streamBody {
	b := &streamBody{cancel: cancel}
	b.ready = sync.NewCond(&b.mu)
	return b
}

func (b *streamBody) push(data []byte) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return false
	}
	if b.pending+len(data) > maxPendingBytes {
		b.fail(errors.New("client is reading too slowly"))
		return false
	}
	if len(data) > 0 {
		b.chunks = append(b.chunks, data)
		b.pending += len(data)
		b.ready.Signal()
	}
	return true
}

func (b *streamBody) finish(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err == nil {
		b.fail(err)
	}
}

func (b *streamBody) fail(err error) {
	if !errors.Is(err, io.EOF) {
		slog.Error("response stream interrupted", slog.Any("error", err))
	}
	b.err = err
	b.ready.Signal()
}

func (b *streamBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(b.chunks) == 0 && b.err == nil {
		b.ready.Wait()
	}
	if len(b.chunks) == 0 {
		return 0, b.err
	}
	n := copy(p, b.chunks[0])
	b.pending -= n
	if n == len(b.chunks[0]) {
		b.chunks[0] = nil
		b.chunks = b.chunks[1:]
	} else {
		b.chunks[0] = b.chunks[0][n:]
	}
	return n, nil
}

func (b *streamBody) Close() error {
	b.cancel()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.chunks = nil
	b.pending = 0
	if b.err == nil {
		b.err = io.ErrClosedPipe
		b.ready.Signal()
	}
	return nil
}
