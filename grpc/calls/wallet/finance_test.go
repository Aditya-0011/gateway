package calls

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/Aditya-0011/infra-common/contracts/go/wallet"
	"github.com/gofiber/fiber/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeFinance struct {
	wallet.FinanceServiceClient
	chunks []*wallet.ExportTransactionsChunk
	err    error
}

func (f fakeFinance) StreamTransactionsExport(ctx context.Context, _ *wallet.ExportTransactionsRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[wallet.ExportTransactionsChunk], error) {
	return &fakeStream{ctx: ctx, chunks: f.chunks, err: f.err}, nil
}

type fakeStream struct {
	grpc.ClientStream
	ctx    context.Context
	chunks []*wallet.ExportTransactionsChunk
	err    error
}

func (s *fakeStream) Recv() (*wallet.ExportTransactionsChunk, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.chunks) == 0 {
		return nil, s.err
	}
	next := s.chunks[0]
	s.chunks = s.chunks[1:]
	return next, nil
}

func export(t *testing.T, client fakeFinance) (*http.Response, []byte, error) {
	t.Helper()
	app := fiber.New()
	app.Get("/", func(c fiber.Ctx) error {
		c.Locals("req", &wallet.ExportTransactionsRequest{})
		return FinanceCalls(client).ExportTransactions(c)
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = app.Listener(listener, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = app.Shutdown() })

	httpClient := http.Client{Timeout: 5 * time.Second}
	res, err := httpClient.Get("http://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return res, body, err
}

func exportChunks() []*wallet.ExportTransactionsChunk {
	return []*wallet.ExportTransactionsChunk{
		{Data: bytes.Repeat([]byte("a"), 100_000), FileName: "export.xlsx", ContentType: "application/test"},
		{},
		{Data: bytes.Repeat([]byte("b"), 100_000)},
	}
}

func TestExportStreamsWholeFile(t *testing.T) {
	res, body, err := export(t, fakeFinance{chunks: exportChunks(), err: io.EOF})
	if err != nil {
		t.Fatal(err)
	}
	want := append(bytes.Repeat([]byte("a"), 100_000), bytes.Repeat([]byte("b"), 100_000)...)
	if res.StatusCode != http.StatusOK || !bytes.Equal(body, want) {
		t.Fatalf("status = %d, %d bytes, want 200 and %d bytes", res.StatusCode, len(body), len(want))
	}
	if got := res.Header.Get("Content-Disposition"); got != "attachment; filename=export.xlsx" {
		t.Fatalf("Content-Disposition = %q", got)
	}
	if got := res.Header.Get("Content-Type"); got != "application/test" {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestExportErrorBeforeFirstChunk(t *testing.T) {
	res, _, _ := export(t, fakeFinance{err: status.Error(codes.InvalidArgument, "bad range")})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", res.StatusCode)
	}
}

func TestExportErrorMidwayBreaksDownload(t *testing.T) {
	_, body, err := export(t, fakeFinance{chunks: exportChunks(), err: status.Error(codes.Internal, "boom")})
	if err == nil {
		t.Fatalf("read %d bytes without an error, want a broken download", len(body))
	}
}
