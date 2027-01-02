package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/Aditya-0011/infra-common/contracts/go/tools"
)

const (
	defaultListLimit = 100
	maxListLimit     = 500
	defaultReadLimit = 40_000
	maxReadLimit     = 100_000
	editorLabel      = "MCP"
	releaseTimeout   = 3 * time.Second
	lockWait         = 4 * time.Second
	lockRetry        = 40 * time.Millisecond
)

type noteInfo struct {
	ID        int32  `json:"id"`
	Title     string `json:"title"`
	Folder    string `json:"folder" jsonschema:"empty for the top level"`
	Version   int32  `json:"version"`
	Bytes     int32  `json:"bytes"`
	UpdatedAt string `json:"updated_at"`
	Published bool   `json:"published"`
}

func infoFrom(n *tools.NoteSummary) noteInfo {
	return noteInfo{
		ID:        n.GetId(),
		Title:     n.GetTitle(),
		Folder:    n.GetFolder(),
		Version:   n.GetVersion(),
		Bytes:     n.GetSize(),
		UpdatedAt: n.GetUpdatedAt().AsTime().Format(time.RFC3339),
		Published: n.GetPublished(),
	}
}

type listInput struct {
	Folder string `json:"folder,omitempty" jsonschema:"only notes in this folder and its subfolders"`
	Title  string `json:"title,omitempty" jsonschema:"only notes whose title contains this text, ignoring case"`
	Limit  int    `json:"limit,omitempty" jsonschema:"how many notes to return, 100 by default and 500 at most"`
	Offset int    `json:"offset,omitempty" jsonschema:"how many matching notes to skip"`
}

type listOutput struct {
	Total int        `json:"total" jsonschema:"matching notes, including any not returned"`
	Notes []noteInfo `json:"notes"`
}

func (s *folio) listNotes(ctx context.Context, in listInput) (listOutput, error) {
	res, err := s.client.ListNotes(ctx, &tools.SimpleRequest{UserId: s.userID})
	if err != nil {
		return listOutput{}, err
	}

	folder := cleanFolder(in.Folder)
	title := strings.ToLower(strings.TrimSpace(in.Title))
	matches := slices.DeleteFunc(s.visible(res.GetNotes()), func(n *tools.NoteSummary) bool {
		return (folder != "" && !within(n.GetFolder(), folder)) ||
			(title != "" && !strings.Contains(strings.ToLower(n.GetTitle()), title))
	})

	start := min(max(in.Offset, 0), len(matches))
	end := min(start+limitOr(in.Limit, defaultListLimit, maxListLimit), len(matches))
	out := listOutput{Total: len(matches), Notes: make([]noteInfo, 0, end-start)}
	for _, n := range matches[start:end] {
		out.Notes = append(out.Notes, infoFrom(n))
	}
	return out, nil
}

func (s *folio) visible(all []*tools.NoteSummary) []*tools.NoteSummary {
	notes := slices.DeleteFunc(slices.Clone(all), func(n *tools.NoteSummary) bool {
		return n.GetEncrypted() || !s.inScope(n.GetFolder())
	})
	slices.SortStableFunc(notes, func(a, b *tools.NoteSummary) int {
		return cmp.Or(b.GetUpdatedAt().AsTime().Compare(a.GetUpdatedAt().AsTime()), cmp.Compare(a.GetId(), b.GetId()))
	})
	return notes
}

type readInput struct {
	ID     int32 `json:"id" jsonschema:"the note's id"`
	Offset int   `json:"offset,omitempty" jsonschema:"character to start from, 0 by default"`
	Limit  int   `json:"limit,omitempty" jsonschema:"how many characters to return, 40000 by default and 100000 at most"`
}

type readOutput struct {
	Note       noteInfo `json:"note"`
	Content    string   `json:"content"`
	NextOffset int      `json:"next_offset,omitempty" jsonschema:"present when more content follows"`
}

func (s *folio) readNote(ctx context.Context, in readInput) (readOutput, error) {
	note, err := s.open(ctx, in.ID)
	if err != nil {
		return readOutput{}, err
	}
	content := []rune(note.GetContent())
	start := min(max(in.Offset, 0), len(content))
	end := min(start+limitOr(in.Limit, defaultReadLimit, maxReadLimit), len(content))
	out := readOutput{Note: infoFrom(note.GetSummary()), Content: string(content[start:end])}
	if end < len(content) {
		out.NextOffset = end
	}
	return out, nil
}

type createInput struct {
	Title   string `json:"title" jsonschema:"up to 120 characters, without slashes"`
	Folder  string `json:"folder,omitempty" jsonschema:"folder path such as Work/Ideas, empty for the top level"`
	Content string `json:"content" jsonschema:"the note's Markdown"`
}

func (s *folio) createNote(ctx context.Context, in createInput) (noteInfo, error) {
	folder := cleanFolder(in.Folder)
	if !s.inScope(folder) {
		return noteInfo{}, errFolder
	}
	if isStartHere(in.Title) {
		return noteInfo{}, errStartHere
	}
	res, err := s.client.CreateNote(ctx, &tools.CreateNoteRequest{
		UserId: s.userID, Folder: folder, Title: strings.TrimSpace(in.Title), Content: in.Content,
	})
	if err != nil {
		return noteInfo{}, err
	}
	return infoFrom(res), nil
}

type appendInput struct {
	ID      int32  `json:"id" jsonschema:"the note's id"`
	Content string `json:"content" jsonschema:"the Markdown to add"`
}

func (s *folio) appendNote(ctx context.Context, in appendInput) (noteInfo, error) {
	if strings.TrimSpace(in.Content) == "" {
		return noteInfo{}, userError{"content is empty"}
	}
	return s.edit(ctx, in.ID, func(note *tools.Note) (string, error) {
		existing := strings.TrimRight(note.GetContent(), "\r\n")
		if existing == "" {
			return in.Content, nil
		}
		return existing + "\n\n" + in.Content, nil
	})
}

type replaceInput struct {
	ID      int32  `json:"id" jsonschema:"the note's id"`
	OldText string `json:"old_text" jsonschema:"the exact text to replace; must occur exactly once"`
	NewText string `json:"new_text" jsonschema:"the text to put in its place"`
}

func (s *folio) replaceInNote(ctx context.Context, in replaceInput) (noteInfo, error) {
	if in.OldText == "" {
		return noteInfo{}, userError{"old_text is empty"}
	}
	return s.edit(ctx, in.ID, func(note *tools.Note) (string, error) {
		before, after, found := strings.Cut(note.GetContent(), in.OldText)
		if !found {
			return "", userError{"old_text doesn't occur in the note"}
		}
		if strings.Contains(note.GetContent()[len(before)+1:], in.OldText) {
			return "", userError{"old_text occurs more than once; include more of the surrounding text"}
		}
		return before + in.NewText + after, nil
	})
}

type rewriteInput struct {
	ID      int32  `json:"id" jsonschema:"the note's id"`
	Version int32  `json:"version" jsonschema:"the version read_note returned"`
	Content string `json:"content" jsonschema:"the note's new Markdown, in full"`
}

func (s *folio) rewriteNote(ctx context.Context, in rewriteInput) (noteInfo, error) {
	return s.edit(ctx, in.ID, func(note *tools.Note) (string, error) {
		if current := note.GetSummary().GetVersion(); current != in.Version {
			return "", userError{fmt.Sprintf("the note changed since you read it (now version %d); read it again first", current)}
		}
		return in.Content, nil
	})
}

type moveInput struct {
	ID     int32   `json:"id" jsonschema:"the note's id"`
	Title  *string `json:"title,omitempty" jsonschema:"new title; omit to keep the current one"`
	Folder *string `json:"folder,omitempty" jsonschema:"new folder path; omit to keep the current one, empty for the top level"`
}

func (s *folio) moveNote(ctx context.Context, in moveInput) (noteInfo, error) {
	if in.Title == nil && in.Folder == nil {
		return noteInfo{}, userError{"give a new title, a new folder, or both"}
	}
	note, err := s.open(ctx, in.ID)
	if err != nil {
		return noteInfo{}, err
	}
	req := &tools.RenameNoteRequest{
		UserId: s.userID, Id: in.ID, Folder: note.GetSummary().GetFolder(), Title: note.GetSummary().GetTitle(),
	}
	if in.Title != nil {
		req.Title = strings.TrimSpace(*in.Title)
	}
	if in.Folder != nil {
		req.Folder = cleanFolder(*in.Folder)
	}
	if !s.inScope(req.Folder) {
		return noteInfo{}, errFolder
	}
	if isStartHere(note.GetSummary().GetTitle()) || isStartHere(req.Title) {
		return noteInfo{}, errStartHere
	}
	res, err := s.client.RenameNote(ctx, req)
	if err != nil {
		return noteInfo{}, err
	}
	return infoFrom(res), nil
}

type noteID struct {
	ID int32 `json:"id" jsonschema:"the note's id"`
}

type publishOutput struct {
	URL string `json:"url" jsonschema:"the public link"`
}

func (s *folio) publishNote(ctx context.Context, in noteID) (publishOutput, error) {
	if _, err := s.open(ctx, in.ID); err != nil {
		return publishOutput{}, err
	}
	if err := s.cfg.AllowPublish(ctx, s.info.UserID); err != nil {
		return publishOutput{}, userError{err.Error()}
	}
	res, err := s.client.PublishNote(ctx, &tools.PublishNoteRequest{UserId: s.userID, Id: in.ID})
	if err != nil {
		return publishOutput{}, err
	}
	return publishOutput{URL: res.GetUrl()}, nil
}

type messageOutput struct {
	Message string `json:"message"`
}

func (s *folio) unpublishNote(ctx context.Context, in noteID) (messageOutput, error) {
	if _, err := s.open(ctx, in.ID); err != nil {
		return messageOutput{}, err
	}
	res, err := s.client.UnpublishNote(ctx, &tools.UnpublishNoteRequest{UserId: s.userID, Id: in.ID})
	if err != nil {
		return messageOutput{}, err
	}
	return messageOutput{Message: res.GetMessage()}, nil
}

func (s *folio) open(ctx context.Context, id int32) (*tools.Note, error) {
	if id <= 0 {
		return nil, errNotFound
	}
	note, err := s.client.GetNote(ctx, &tools.GetNoteRequest{UserId: s.userID, Id: id})
	if err != nil {
		return nil, err
	}
	if !s.inScope(note.GetSummary().GetFolder()) {
		return nil, errNotFound
	}
	if note.GetEncrypted() {
		return nil, errEncrypted
	}
	return note, nil
}

func (s *folio) edit(ctx context.Context, id int32, change func(*tools.Note) (string, error)) (noteInfo, error) {
	note, err := s.open(ctx, id)
	if err != nil {
		return noteInfo{}, err
	}
	if isStartHere(note.GetSummary().GetTitle()) {
		return noteInfo{}, errStartHere
	}

	editor := uuid.NewV7().String()
	lock, err := s.lock(ctx, id, editor)
	if err != nil {
		return noteInfo{}, err
	}
	defer s.release(ctx, id, editor)

	if lock.GetVersion() != note.GetSummary().GetVersion() {
		if note, err = s.open(ctx, id); err != nil {
			return noteInfo{}, err
		}
	}
	if isStartHere(note.GetSummary().GetTitle()) {
		return noteInfo{}, errStartHere
	}
	content, err := change(note)
	if err != nil {
		return noteInfo{}, err
	}
	res, err := s.client.SaveNote(ctx, &tools.SaveNoteRequest{
		UserId: s.userID, Id: id, EditorId: editor, Version: note.GetSummary().GetVersion(), Content: content,
		History: true, Source: cmp.Or(s.info.AccessToken.Name, editorLabel),
	})
	if err != nil {
		return noteInfo{}, err
	}
	return infoFrom(res), nil
}

func (s *folio) lock(ctx context.Context, id int32, editor string) (*tools.LockNoteResponse, error) {
	deadline := time.Now().Add(lockWait)
	for {
		lock, err := s.client.LockNote(ctx, &tools.LockNoteRequest{UserId: s.userID, Id: id, EditorId: editor, EditorLabel: editorLabel})
		if err != nil {
			return nil, err
		}
		if lock.GetAcquired() {
			return lock, nil
		}

		holder := lock.GetLock().GetEditorLabel()
		if holder != editorLabel {
			return nil, userError{fmt.Sprintf("the note is open for editing in %s; close it there first, or try again later", cmp.Or(holder, "another window"))}
		}
		if time.Now().After(deadline) {
			return nil, userError{"another MCP call is still editing this note; try again shortly"}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockRetry + rand.N(lockRetry)):
		}
	}
}

func (s *folio) release(ctx context.Context, id int32, editor string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	if _, err := s.client.ReleaseNote(ctx, &tools.ReleaseNoteRequest{UserId: s.userID, Id: id, EditorId: editor}); err != nil {
		slog.LogAttrs(ctx, slog.LevelWarn, "releasing note lock", slog.Int("noteId", int(id)), slog.Any("error", err))
	}
}

func cleanFolder(folder string) string {
	return strings.Trim(strings.TrimSpace(folder), "/")
}

func limitOr(value, fallback, most int) int {
	if value <= 0 {
		return fallback
	}
	return min(value, most)
}
