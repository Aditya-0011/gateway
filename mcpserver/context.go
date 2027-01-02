package mcpserver

import (
	"context"
	"slices"
	"strings"

	"github.com/Aditya-0011/infra-common/contracts/go/tools"
)

const (
	startHereTitle = "Start Here"
	startHereLimit = 20_000
	recentLimit    = 10
	snippetMarks   = "\x02\x03"
)

func isStartHere(title string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(title), " "), startHereTitle)
}

type startHere struct {
	ID      int32  `json:"id"`
	Folder  string `json:"folder" jsonschema:"empty for the top level"`
	Content string `json:"content"`
	More    bool   `json:"more,omitempty" jsonschema:"true when the note is longer; use read_note for the rest"`
}

type contextOutput struct {
	StartHere []startHere `json:"start_here" jsonschema:"what the user wants you to know, empty if they haven't written it"`
	Recent    []noteInfo  `json:"recent" jsonschema:"most recently updated notes"`
}

func (s *folio) getContext(ctx context.Context, _ struct{}) (contextOutput, error) {
	res, err := s.client.ListNotes(ctx, &tools.SimpleRequest{UserId: s.userID})
	if err != nil {
		return contextOutput{}, err
	}
	notes := s.visible(res.GetNotes())

	folders := s.info.AccessToken.Folders
	if len(folders) == 0 {
		folders = []string{""}
	}

	out := contextOutput{StartHere: []startHere{}, Recent: make([]noteInfo, 0, recentLimit)}
	budget := startHereLimit
	for _, n := range notes {
		if !isStartHere(n.GetTitle()) {
			if len(out.Recent) < recentLimit {
				out.Recent = append(out.Recent, infoFrom(n))
			}
			continue
		}
		if budget == 0 || !slices.Contains(folders, n.GetFolder()) {
			continue
		}
		note, err := s.open(ctx, n.GetId())
		if err != nil {
			return contextOutput{}, err
		}
		content := []rune(note.GetContent())
		end := min(len(content), budget)
		budget -= end
		out.StartHere = append(out.StartHere, startHere{
			ID: n.GetId(), Folder: n.GetFolder(), Content: string(content[:end]), More: end < len(content),
		})
	}
	return out, nil
}

type searchInput struct {
	Query  string `json:"query" jsonschema:"words to look for, 2 to 200 characters"`
	Folder string `json:"folder,omitempty" jsonschema:"only notes in this folder and its subfolders"`
}

type searchMatch struct {
	noteInfo
	Extract string `json:"extract"`
}

type searchOutput struct {
	Notes []searchMatch `json:"notes"`
}

func (s *folio) searchNotes(ctx context.Context, in searchInput) (searchOutput, error) {
	query := strings.TrimSpace(in.Query)
	if n := len([]rune(query)); n < 2 || n > 200 {
		return searchOutput{}, userError{"query must be 2 to 200 characters"}
	}
	out := searchOutput{Notes: []searchMatch{}}
	folders, ok := s.searchFolders(cleanFolder(in.Folder))
	if !ok {
		return out, nil
	}
	res, err := s.client.SearchNotes(ctx, &tools.SearchNotesRequest{UserId: s.userID, Query: query, Folders: folders})
	if err != nil {
		return searchOutput{}, err
	}
	for _, m := range res.GetMatches() {
		if m.GetNote().GetEncrypted() || !s.inScope(m.GetNote().GetFolder()) {
			continue
		}
		out.Notes = append(out.Notes, searchMatch{noteInfo: infoFrom(m.GetNote()), Extract: strings.Map(dropMarks, m.GetSnippet())})
	}
	return out, nil
}

func (s *folio) searchFolders(folder string) ([]string, bool) {
	allowed := s.info.AccessToken.Folders
	if folder == "" {
		return allowed, true
	}
	if s.inScope(folder) {
		return []string{folder}, true
	}
	var inside []string
	for _, f := range allowed {
		if within(f, folder) {
			inside = append(inside, f)
		}
	}
	return inside, len(inside) > 0
}

func dropMarks(r rune) rune {
	if strings.ContainsRune(snippetMarks, r) {
		return -1
	}
	return r
}
