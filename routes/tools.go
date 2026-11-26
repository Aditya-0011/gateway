package routes

import (
	"time"

	"gateway/db"
	calls "gateway/grpc/calls/tools"
	"gateway/grpc/clients"
	"gateway/middlewares"

	"buf.build/go/protovalidate"
	"github.com/Aditya-0011/common/contracts/go/tools"
	"github.com/gofiber/fiber/v3"
)

const (
	folioPermission   = "tools.folio"
	stencilPermission = "tools.stencil"
)

func toolsRoutes(r fiber.Router, store *db.Store, cl *clients.Clients, authenticate, access fiber.Handler, v protovalidate.Validator) {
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
	stencilLimit := middlewares.RateLimit{
		Name:    "stencil",
		Limit:   60,
		Window:  time.Minute,
		Message: "Too many requests, try again in a minute",
		By:      ownerSubject,
	}.Handler(store)
	note := session.then(middlewares.RequirePermission(folioPermission), folioLimit)
	pattern := session.then(middlewares.RequirePermission(stencilPermission), stencilLimit)
	admin := session.then(middlewares.RequireAdmin())

	get(r, "/folio/list", note.then(middlewares.Validate[*tools.SimpleRequest](v), folio.ListNotes))
	query(r, "/folio/get", note.then(middlewares.Validate[*tools.GetNoteRequest](v), folio.GetNote))
	post(r, "/folio/add", note.then(middlewares.Validate[*tools.CreateNoteRequest](v), folio.CreateNote))
	post(r, "/folio/save", note.then(middlewares.Validate[*tools.SaveNoteRequest](v), folio.SaveNote))
	post(r, "/folio/rename", note.then(middlewares.Validate[*tools.RenameNoteRequest](v), folio.RenameNote))
	post(r, "/folio/delete", note.then(middlewares.Validate[*tools.DeleteNoteRequest](v), folio.DeleteNote))
	post(r, "/folio/folder/move", note.then(middlewares.Validate[*tools.MoveFolderRequest](v), folio.MoveFolder))
	post(r, "/folio/folder/delete", note.then(middlewares.Validate[*tools.DeleteFolderRequest](v), folio.DeleteFolder))
	post(r, "/folio/lock", note.then(middlewares.Validate[*tools.LockNoteRequest](v), folio.LockNote))
	post(r, "/folio/release", note.then(middlewares.Validate[*tools.ReleaseNoteRequest](v), folio.ReleaseNote))

	query(r, "/admin/folio/quota", admin.then(middlewares.Validate[*tools.TargetQuotaRequest](v), folio.GetNoteQuota))
	post(r, "/admin/folio/quota/edit", admin.then(middlewares.Validate[*tools.SetNoteQuotaRequest](v), folio.SetNoteQuota))

	get(r, "/stencil/list", pattern.then(middlewares.Validate[*tools.SimpleRequest](v), stencil.ListPatterns))
	post(r, "/stencil/save", pattern.then(middlewares.Validate[*tools.SavePatternRequest](v), stencil.SavePattern))
	post(r, "/stencil/delete", pattern.then(middlewares.Validate[*tools.DeleteRequest](v), stencil.DeletePattern))
}
