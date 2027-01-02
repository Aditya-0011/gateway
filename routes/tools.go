package routes

import (
	"context"
	"time"

	"gateway/db"
	calls "gateway/grpc/calls/tools"
	"gateway/grpc/clients"
	"gateway/mcpserver"
	"gateway/middlewares"

	"buf.build/go/protovalidate"
	"github.com/Aditya-0011/infra-common/contracts/go/tools"
	"github.com/gofiber/fiber/v3"
)

const (
	folioPermission        = mcpserver.FolioPermission
	folioPublishPermission = mcpserver.FolioPublishPermission
	stencilPermission      = "tools.stencil"
)

func toolsRoutes(r fiber.Router, store *db.Store, cl *clients.Clients, authenticate, access fiber.Handler, mcp *mcpMount, v protovalidate.Validator) {
	folio := calls.FolioCalls(cl.ToolsFolio)
	stencil := calls.StencilCalls(cl.ToolsStencil)

	session := chain{authenticate, access, middlewares.RequireSession()}
	folioLimit := middlewares.RateLimit{
		Name:    "folio",
		Limit:   120,
		Window:  time.Minute,
		Message: "Too many requests, try again in a minute",
		By:      ownerSubject,
	}.Handler(store)
	publishRate := middlewares.RateLimit{
		Name:    "folio-publish",
		Limit:   30,
		Window:  time.Hour,
		Message: "Too many publish requests, try again later",
		By:      ownerSubject,
	}
	publishLimit := publishRate.Handler(store)
	stencilLimit := middlewares.RateLimit{
		Name:    "stencil",
		Limit:   60,
		Window:  time.Minute,
		Message: "Too many requests, try again in a minute",
		By:      ownerSubject,
	}.Handler(store)
	note := session.then(middlewares.RequirePermission(folioPermission), folioLimit)
	publisher := note.then(middlewares.RequirePermission(folioPublishPermission))
	pattern := session.then(middlewares.RequirePermission(stencilPermission), stencilLimit)
	admin := session.then(middlewares.RequireAdmin())

	get(r, "/folio/list", note.then(middlewares.Validate[*tools.SimpleRequest](v), folio.ListNotes))
	query(r, "/folio/get", note.then(middlewares.Validate[*tools.GetNoteRequest](v), folio.GetNote))
	post(r, "/folio/add", note.then(middlewares.Validate[*tools.CreateNoteRequest](v), folio.CreateNote))
	post(r, "/folio/save", note.then(middlewares.Validate[*tools.SaveNoteRequest](v), folio.SaveNote))
	post(r, "/folio/rename", note.then(middlewares.Validate[*tools.RenameNoteRequest](v), folio.RenameNote))
	post(r, "/folio/delete", note.then(middlewares.Validate[*tools.DeleteNoteRequest](v), folio.DeleteNote))
	query(r, "/folio/search", note.then(middlewares.Validate[*tools.SearchNotesRequest](v), folio.SearchNotes))
	query(r, "/folio/versions", note.then(middlewares.Validate[*tools.ListNoteVersionsRequest](v), folio.ListNoteVersions))
	query(r, "/folio/version", note.then(middlewares.Validate[*tools.GetNoteVersionRequest](v), folio.GetNoteVersion))
	post(r, "/folio/version/restore", note.then(middlewares.Validate[*tools.RestoreNoteVersionRequest](v), folio.RestoreNoteVersion))
	post(r, "/folio/folder/move", note.then(middlewares.Validate[*tools.MoveFolderRequest](v), folio.MoveFolder))
	post(r, "/folio/folder/delete", note.then(middlewares.Validate[*tools.DeleteFolderRequest](v), folio.DeleteFolder))
	post(r, "/folio/lock", note.then(middlewares.Validate[*tools.LockNoteRequest](v), folio.LockNote))
	post(r, "/folio/release", note.then(middlewares.Validate[*tools.ReleaseNoteRequest](v), folio.ReleaseNote))
	get(r, "/folio/vault", note.then(middlewares.Validate[*tools.SimpleRequest](v), folio.GetNoteVault))
	post(r, "/folio/vault/setup", note.then(middlewares.Validate[*tools.SetupNoteVaultRequest](v), folio.SetupNoteVault))
	post(r, "/folio/vault/update", note.then(middlewares.Validate[*tools.UpdateNoteVaultRequest](v), folio.UpdateNoteVault))
	post(r, "/folio/vault/reset", note.then(middlewares.Validate[*tools.SimpleRequest](v), folio.ResetNoteVault))
	post(r, "/folio/publish", publisher.then(publishLimit, middlewares.Validate[*tools.PublishNoteRequest](v), folio.PublishNote))
	post(r, "/folio/unpublish", publisher.then(middlewares.Validate[*tools.UnpublishNoteRequest](v), folio.UnpublishNote))
	get(r, "/folio/published", note.then(middlewares.Validate[*tools.SimpleRequest](v), folio.ListPublished))

	mcp.serve(r, mcpserver.Folio, folioLimit, mcpserver.FolioHandler(cl.ToolsFolio, mcpserver.Config{
		AllowPublish: func(ctx context.Context, userID int) error {
			return publishRate.Take(ctx, store, userSubject(userID))
		},
	}))

	query(r, "/admin/folio/quota", admin.then(middlewares.Validate[*tools.TargetQuotaRequest](v), folio.GetNoteQuota))
	post(r, "/admin/folio/quota/edit", admin.then(middlewares.Validate[*tools.SetNoteQuotaRequest](v), folio.SetNoteQuota))
	query(r, "/admin/folio/published", admin.then(middlewares.Validate[*tools.TargetPublishedRequest](v), folio.AdminListPublished))
	get(r, "/admin/folio/published/all", admin.then(middlewares.Validate[*tools.SimpleRequest](v), folio.AdminListAllPublished))
	post(r, "/admin/folio/unpublish", admin.then(middlewares.Validate[*tools.AdminUnpublishRequest](v), folio.AdminUnpublishNote))

	get(r, "/stencil/list", pattern.then(middlewares.Validate[*tools.SimpleRequest](v), stencil.ListPatterns))
	post(r, "/stencil/save", pattern.then(middlewares.Validate[*tools.SavePatternRequest](v), stencil.SavePattern))
	post(r, "/stencil/delete", pattern.then(middlewares.Validate[*tools.DeleteRequest](v), stencil.DeletePattern))
}
