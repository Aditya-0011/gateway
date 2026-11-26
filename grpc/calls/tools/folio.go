package calls

import (
	"context"

	rpc "gateway/grpc/calls"

	"github.com/Aditya-0011/common/contracts/go/tools"
	"github.com/gofiber/fiber/v3"
)

type FolioCallsParams struct {
	client tools.FolioServiceClient
}

func FolioCalls(client tools.FolioServiceClient) *FolioCallsParams {
	return &FolioCallsParams{client: client}
}

func (h *FolioCallsParams) ListNotes(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SimpleRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.ListNotesResponse, error) {
		return h.client.ListNotes(ctx, req)
	})
}

func (h *FolioCallsParams) GetNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.GetNoteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.Note, error) {
		return h.client.GetNote(ctx, req)
	})
}

func (h *FolioCallsParams) CreateNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.CreateNoteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.NoteSummary, error) {
		return h.client.CreateNote(ctx, req)
	})
}

func (h *FolioCallsParams) SaveNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SaveNoteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.NoteSummary, error) {
		return h.client.SaveNote(ctx, req)
	})
}

func (h *FolioCallsParams) RenameNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.RenameNoteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.NoteSummary, error) {
		return h.client.RenameNote(ctx, req)
	})
}

func (h *FolioCallsParams) DeleteNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.DeleteNoteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.DeleteNote(ctx, req)
	})
}

func (h *FolioCallsParams) MoveFolder(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.MoveFolderRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.MoveFolder(ctx, req)
	})
}

func (h *FolioCallsParams) DeleteFolder(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.DeleteFolderRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.DeleteFolder(ctx, req)
	})
}

func (h *FolioCallsParams) LockNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.LockNoteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.LockNoteResponse, error) {
		return h.client.LockNote(ctx, req)
	})
}

func (h *FolioCallsParams) ReleaseNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.ReleaseNoteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.ReleaseNote(ctx, req)
	})
}

func (h *FolioCallsParams) GetNoteQuota(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.TargetQuotaRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.NoteQuota, error) {
		return h.client.GetNoteQuota(ctx, req)
	})
}

func (h *FolioCallsParams) SetNoteQuota(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SetNoteQuotaRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.NoteQuota, error) {
		return h.client.SetNoteQuota(ctx, req)
	})
}
