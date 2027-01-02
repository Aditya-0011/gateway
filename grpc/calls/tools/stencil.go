package calls

import (
	"context"

	rpc "gateway/grpc/calls"

	"github.com/Aditya-0011/infra-common/contracts/go/tools"
	"github.com/gofiber/fiber/v3"
)

type StencilCallsParams struct {
	client tools.StencilServiceClient
}

func StencilCalls(client tools.StencilServiceClient) *StencilCallsParams {
	return &StencilCallsParams{client: client}
}

func (h *StencilCallsParams) ListPatterns(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SimpleRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.ListPatternsResponse, error) {
		return h.client.ListPatterns(ctx, req)
	})
}

func (h *StencilCallsParams) SavePattern(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SavePatternRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.Pattern, error) {
		return h.client.SavePattern(ctx, req)
	})
}

func (h *StencilCallsParams) DeletePattern(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.DeleteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.DeletePattern(ctx, req)
	})
}
