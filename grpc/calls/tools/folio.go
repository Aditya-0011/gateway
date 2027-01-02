package calls

import (
	"context"

	rpc "gateway/grpc/calls"

	"github.com/Aditya-0011/infra-common/contracts/go/tools"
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
	req.History, req.Source = false, ""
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

func (h *FolioCallsParams) SearchNotes(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SearchNotesRequest)
	req.Typing, req.Folders = true, nil
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SearchNotesResponse, error) {
		return h.client.SearchNotes(ctx, req)
	})
}

func (h *FolioCallsParams) ListNoteVersions(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.ListNoteVersionsRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.ListNoteVersionsResponse, error) {
		return h.client.ListNoteVersions(ctx, req)
	})
}

func (h *FolioCallsParams) GetNoteVersion(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.GetNoteVersionRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.GetNoteVersionResponse, error) {
		return h.client.GetNoteVersion(ctx, req)
	})
}

func (h *FolioCallsParams) RestoreNoteVersion(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.RestoreNoteVersionRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.NoteSummary, error) {
		return h.client.RestoreNoteVersion(ctx, req)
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

func (h *FolioCallsParams) GetNoteVault(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SimpleRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.GetNoteVaultResponse, error) {
		return h.client.GetNoteVault(ctx, req)
	})
}

func (h *FolioCallsParams) SetupNoteVault(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SetupNoteVaultRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.SetupNoteVault(ctx, req)
	})
}

func (h *FolioCallsParams) UpdateNoteVault(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.UpdateNoteVaultRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.UpdateNoteVault(ctx, req)
	})
}

func (h *FolioCallsParams) ResetNoteVault(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SimpleRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.ResetNoteVault(ctx, req)
	})
}

func (h *FolioCallsParams) PublishNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.PublishNoteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.PublishNoteResponse, error) {
		return h.client.PublishNote(ctx, req)
	})
}

func (h *FolioCallsParams) UnpublishNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.UnpublishNoteRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.UnpublishNote(ctx, req)
	})
}

func (h *FolioCallsParams) ListPublished(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SimpleRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.ListPublishedResponse, error) {
		return h.client.ListPublished(ctx, req)
	})
}

func (h *FolioCallsParams) AdminListPublished(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.TargetPublishedRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.ListPublishedResponse, error) {
		return h.client.AdminListPublished(ctx, req)
	})
}

func (h *FolioCallsParams) AdminListAllPublished(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.SimpleRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.ListAllPublishedResponse, error) {
		return h.client.AdminListAllPublished(ctx, req)
	})
}

func (h *FolioCallsParams) AdminUnpublishNote(c fiber.Ctx) error {
	req := c.Locals("req").(*tools.AdminUnpublishRequest)
	return rpc.CallWithJSON(c, func(ctx context.Context) (*tools.SimpleResponse, error) {
		return h.client.AdminUnpublishNote(ctx, req)
	})
}
