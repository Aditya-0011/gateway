package mcpserver

import (
	"slices"

	"gateway/schema"
)

const (
	Path = "/mcp"

	FolioPermission        = "tools.folio"
	FolioPublishPermission = "tools.folio-publish"

	FolioRead     = "folio.read"
	FolioCreate   = "folio.create"
	FolioEdit     = "folio.edit"
	FolioOrganise = "folio.organise"
	FolioPublish  = "folio.publish"
)

type Scope struct {
	Name        string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description"`
	ByHand      bool   `json:"by_hand"`
	Permission  string `json:"-"`
	Missing     string `json:"-"`
}

type App struct {
	Name       string
	Title      string
	Subject    string
	Notice     string
	Lane       string
	Project    string
	Permission string
	DevPath    string
	Folders    bool
	Scopes     []Scope
}

var Folio = App{
	Name:       "folio",
	Title:      "Folio",
	Subject:    "your Folio notes",
	Notice:     "Encrypted notes are never available.",
	Lane:       "tools",
	Project:    "tools",
	Permission: FolioPermission,
	DevPath:    Path,
	Folders:    true,
	Scopes: []Scope{
		{Name: FolioRead, Label: "Read", Description: "List notes and read their content"},
		{Name: FolioCreate, Label: "Create", Description: "Add new notes"},
		{Name: FolioEdit, Label: "Edit", Description: "Append, replace a passage or rewrite a note"},
		{Name: FolioOrganise, Label: "Organise", Description: "Rename notes and move them between folders"},
		{Name: FolioPublish, Label: "Publish", Description: "Create and remove public links", ByHand: true, Permission: FolioPublishPermission, Missing: "Your account can't publish notes"},
	},
}

var Apps = []App{Folio}

func (a App) Path(dev bool) string {
	if dev {
		return a.DevPath
	}
	return Path
}

func (a App) Usable(id schema.Identity) bool {
	return id.CanAccess(a.Project) && (a.Permission == "" || id.HasPermission(a.Permission))
}

func (a App) ScopeNames() []string {
	names := make([]string, len(a.Scopes))
	for i, s := range a.Scopes {
		names[i] = s.Name
	}
	return names
}

func (a App) scope(name string) (Scope, bool) {
	i := slices.IndexFunc(a.Scopes, func(s Scope) bool { return s.Name == name })
	if i < 0 {
		return Scope{}, false
	}
	return a.Scopes[i], true
}

func Scopes() []string {
	var all []string
	for _, app := range Apps {
		all = append(all, app.ScopeNames()...)
	}
	return all
}

func IsPath(path string) bool {
	return path == Path || slices.ContainsFunc(Apps, func(a App) bool { return a.DevPath == path })
}

func Usable(id schema.Identity) []string {
	names := []string{}
	for _, app := range Apps {
		if app.Usable(id) {
			names = append(names, app.Name)
		}
	}
	return names
}

func ScopesUsable(id schema.Identity, scopes []string) bool {
	for _, scope := range scopes {
		if !slices.ContainsFunc(Apps, func(a App) bool { _, ok := a.scope(scope); return ok && a.Usable(id) }) {
			return false
		}
	}
	return true
}
