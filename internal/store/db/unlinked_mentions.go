package db

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Lynrando/Mote/internal/model"
)

const unlinkedMentionContextMaxRunes = 120

// MentionMatchSpan describes one rune-indexed match of a target note title in source text.
type MentionMatchSpan struct {
	StartRune int
	EndRune   int
}

// IsWordBoundaryProtectedRune reports whether r is an ASCII/Latin/alphabetic non-CJK letter,
// digit, or underscore that requires a word boundary so short titles like "Go" do not match
// inside "Good" or "Golang", while CJK boundaries work naturally without spaces.
func IsWordBoundaryProtectedRune(r rune) bool {
	if r == '_' || unicode.IsDigit(r) {
		return true
	}
	if unicode.IsLetter(r) && !IsCJKRune(r) {
		return true
	}
	return false
}

// FindTitleMentionSpans returns all non-overlapping case-insensitive rune spans where targetTitle
// matches textRunes, respecting start/end word boundaries (including optional adjacent prevRune /
// nextRune outside textRunes, pass 0 when none).
func FindTitleMentionSpans(textRunes []rune, targetTitle string, prevAdjRune, nextAdjRune rune) []MentionMatchSpan {
	trimmed := strings.TrimSpace(targetTitle)
	titleRunes := []rune(trimmed)
	tLen := len(titleRunes)
	if tLen < 2 || len(textRunes) < tLen {
		return nil
	}

	lowerTitle := make([]rune, tLen)
	for i, r := range titleRunes {
		lowerTitle[i] = unicode.ToLower(r)
	}
	protectStart := IsWordBoundaryProtectedRune(titleRunes[0])
	protectEnd := IsWordBoundaryProtectedRune(titleRunes[tLen-1])

	var spans []MentionMatchSpan
	limit := len(textRunes) - tLen
	for i := 0; i <= limit; i++ {
		if unicode.ToLower(textRunes[i]) != lowerTitle[0] {
			continue
		}
		matched := true
		for k := 1; k < tLen; k++ {
			if unicode.ToLower(textRunes[i+k]) != lowerTitle[k] {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}

		if protectStart {
			var prev rune
			if i > 0 {
				prev = textRunes[i-1]
			} else {
				prev = prevAdjRune
			}
			if prev != 0 && IsWordBoundaryProtectedRune(prev) {
				continue
			}
		}

		end := i + tLen
		if protectEnd {
			var next rune
			if end < len(textRunes) {
				next = textRunes[end]
			} else {
				next = nextAdjRune
			}
			if next != 0 && IsWordBoundaryProtectedRune(next) {
				continue
			}
		}

		spans = append(spans, MentionMatchSpan{StartRune: i, EndRune: end})
		i = end - 1
	}
	return spans
}

// FindUnlinkedTitleMatches scans plainText for boundary-valid case-insensitive mentions of targetTitle
// and returns total match count, the exact matched substring of the first occurrence, and a clean
// ~120-character whitespace-collapsed context snippet around that first match.
func FindUnlinkedTitleMatches(plainText, targetTitle string) (count int, firstMatchedText string, contextSnippet string) {
	trimmedTitle := strings.TrimSpace(targetTitle)
	if utf8.RuneCountInString(trimmedTitle) < 2 || strings.TrimSpace(plainText) == "" {
		return 0, "", ""
	}
	textRunes := []rune(plainText)
	spans := FindTitleMentionSpans(textRunes, trimmedTitle, 0, 0)
	if len(spans) == 0 {
		return 0, "", ""
	}
	first := spans[0]
	firstMatchedText = string(textRunes[first.StartRune:first.EndRune])
	contextSnippet = buildMentionContextSnippet(textRunes, first.StartRune, first.EndRune, unlinkedMentionContextMaxRunes)
	return len(spans), firstMatchedText, contextSnippet
}

func buildMentionContextSnippet(textRunes []rune, matchStart, matchEnd, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = unlinkedMentionContextMaxRunes
	}
	// Collapse whitespace runs to single spaces while tracking the collapsed rune positions of [matchStart, matchEnd).
	collapsed := make([]rune, 0, min(len(textRunes), 512))
	inSpace := true
	cStart := -1
	cEnd := -1
	for idx, r := range textRunes {
		if idx == matchStart {
			cStart = len(collapsed)
		}
		if idx == matchEnd {
			cEnd = len(collapsed)
		}
		if unicode.IsSpace(r) {
			if !inSpace {
				collapsed = append(collapsed, ' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		collapsed = append(collapsed, r)
	}
	if matchEnd == len(textRunes) && cEnd < 0 {
		cEnd = len(collapsed)
	}
	// Trim trailing single space if present.
	if len(collapsed) > 0 && collapsed[len(collapsed)-1] == ' ' {
		collapsed = collapsed[:len(collapsed)-1]
		if cEnd > len(collapsed) {
			cEnd = len(collapsed)
		}
	}
	if cStart < 0 {
		cStart = 0
	}
	if cEnd < cStart {
		cEnd = min(len(collapsed), cStart+1)
	}

	if len(collapsed) <= maxRunes {
		return string(collapsed)
	}

	matchLen := cEnd - cStart
	if matchLen >= maxRunes-2 {
		end := min(len(collapsed), cStart+maxRunes-1)
		return string(collapsed[cStart:end]) + "…"
	}

	padBefore := (maxRunes - matchLen) / 2
	winStart := max(0, cStart-padBefore)
	winEnd := winStart + maxRunes
	if winEnd > len(collapsed) {
		winEnd = len(collapsed)
		winStart = max(0, winEnd-maxRunes)
	}

	prefix := ""
	suffix := ""
	if winStart > 0 {
		prefix = "…"
		winStart++
	}
	if winEnd < len(collapsed) {
		suffix = "…"
		winEnd--
	}
	if winStart >= winEnd {
		return string(collapsed[:maxRunes-1]) + "…"
	}
	snippet := strings.TrimSpace(string(collapsed[winStart:winEnd]))
	return prefix + snippet + suffix
}

// GetUnlinkedMentions returns active notes (excluding noteID itself and notes already linking to
// noteID in note_links) whose plain_text mentions noteID's trimmed Title (minimum 2 runes),
// respecting hiddenFilter ("all"/"", "exclude", or "only", including folder/database inheritance).
func (s *SQLStore) GetUnlinkedMentions(ctx context.Context, noteID string, hiddenFilter string) ([]model.UnlinkedMention, error) {
	q := s.readDB(ctx)
	target, err := getNote(ctx, q, strings.TrimSpace(noteID))
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, ErrNotFound
	}
	title := strings.TrimSpace(target.Title)
	if utf8.RuneCountInString(title) < 2 {
		return []model.UnlinkedMention{}, nil
	}

	normFilter := strings.ToLower(strings.TrimSpace(hiddenFilter))

	// Load folder & database hierarchy only when hiddenFilter is "exclude" or "only" so inherited
	// hidden status matches noteops.VisibilityFilter 100%.
	var (
		hiddenFolders map[string]bool
		hiddenDBs     map[string]bool
	)
	if normFilter == "exclude" || normFilter == "only" {
		folders, fErr := listFolders(ctx, q)
		if fErr != nil {
			return nil, fErr
		}
		dbs, dErr := listDatabases(ctx, q)
		if dErr != nil {
			return nil, dErr
		}
		hiddenFolders, hiddenDBs = computeSQLStoreEffectiveHidden(folders, dbs)
	}

	titleLower := strings.ToLower(title)
	var (
		sb   strings.Builder
		args []any
	)
	if utf8.RuneCountInString(titleLower) >= 3 && !hasCasedNonASCII(titleLower) && !strings.ContainsRune(titleLower, 0) {
		phrase := `"` + strings.ReplaceAll(titleLower, `"`, `""`) + `"`
		sb.WriteString(`
			SELECT n.id, n.folder_id, n.database_id, n.title, n.plain_text, n.updated_at, n.hidden_at
			FROM notes_fts
			INNER JOIN notes n ON n.fts_rowid = notes_fts.rowid
			WHERE notes_fts MATCH ?
			  AND n.id != ?
			  AND n.deleted_at IS NULL
			  AND NOT EXISTS (
			      SELECT 1 FROM note_links nl
			      WHERE nl.source_note_id = n.id AND nl.target_note_id = ?
			  )
			ORDER BY n.updated_at DESC, n.id DESC
		`)
		args = append(args, phrase, target.ID, target.ID)
	} else if !hasCasedNonASCII(titleLower) && !strings.ContainsRune(titleLower, 0) {
		sb.WriteString(`
			SELECT n.id, n.folder_id, n.database_id, n.title, n.plain_text, n.updated_at, n.hidden_at
			FROM notes n
			WHERE n.id != ?
			  AND n.deleted_at IS NULL
			  AND instr(lower(n.plain_text), ?) > 0
			  AND NOT EXISTS (
			      SELECT 1 FROM note_links nl
			      WHERE nl.source_note_id = n.id AND nl.target_note_id = ?
			  )
			ORDER BY n.updated_at DESC, n.id DESC
		`)
		args = append(args, target.ID, titleLower, target.ID)
	} else {
		sb.WriteString(`
			SELECT n.id, n.folder_id, n.database_id, n.title, n.plain_text, n.updated_at, n.hidden_at
			FROM notes n
			WHERE n.id != ?
			  AND n.deleted_at IS NULL
			  AND NOT EXISTS (
			      SELECT 1 FROM note_links nl
			      WHERE nl.source_note_id = n.id AND nl.target_note_id = ?
			  )
			ORDER BY n.updated_at DESC, n.id DESC
		`)
		args = append(args, target.ID, target.ID)
	}

	rows, err := q.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.UnlinkedMention, 0)
	for rows.Next() {
		var (
			id, srcTitle, pt string
			fNull, dNull     sql.NullString
			upd              int64
			hidNull          sql.NullInt64
		)
		if err := rows.Scan(&id, &fNull, &dNull, &srcTitle, &pt, &upd, &hidNull); err != nil {
			return nil, err
		}
		folderID := nullStrPtr(fNull)
		dbID := nullStrPtr(dNull)
		effHidden := hidNull.Valid
		if !effHidden && (normFilter == "exclude" || normFilter == "only") {
			if dbID != nil && *dbID != "" {
				effHidden = hiddenDBs[*dbID]
			} else if folderID != nil && *folderID != "" {
				effHidden = hiddenFolders[*folderID]
			}
		}
		if normFilter == "exclude" && effHidden {
			continue
		}
		if normFilter == "only" && !effHidden {
			continue
		}

		cnt, matchedText, snippet := FindUnlinkedTitleMatches(pt, title)
		if cnt == 0 {
			continue
		}
		out = append(out, model.UnlinkedMention{
			SourceNoteID: id,
			SourceTitle:  srcTitle,
			MatchedText:  matchedText,
			Context:      snippet,
			Count:        cnt,
			UpdatedAt:    upd,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].SourceNoteID > out[j].SourceNoteID
	})
	return out, nil
}

func computeSQLStoreEffectiveHidden(folders []model.Folder, dbs []model.Database) (map[string]bool, map[string]bool) {
	byID := make(map[string]model.Folder, len(folders))
	for _, f := range folders {
		byID[f.ID] = f
	}

	activeAncestor := func(id string) string {
		visited := make(map[string]bool, 8)
		cur := id
		for cur != "" && !visited[cur] {
			visited[cur] = true
			f, ok := byID[cur]
			if !ok {
				return ""
			}
			if f.DeletedAt == nil {
				return f.ID
			}
			if f.ParentID == nil {
				return ""
			}
			cur = *f.ParentID
		}
		return ""
	}

	hidFolders := make(map[string]bool, len(folders))
	var resolveFolder func(id string, depth int) bool
	resolveFolder = func(id string, depth int) bool {
		if v, ok := hidFolders[id]; ok {
			return v
		}
		f, ok := byID[id]
		if !ok || depth > 64 {
			return false
		}
		if f.DeletedAt == nil && f.HiddenAt != nil {
			hidFolders[id] = true
			return true
		}
		if f.ParentID != nil && *f.ParentID != "" {
			if anc := activeAncestor(*f.ParentID); anc != "" {
				v := resolveFolder(anc, depth+1)
				hidFolders[id] = v
				return v
			}
		}
		hidFolders[id] = false
		return false
	}
	for _, f := range folders {
		resolveFolder(f.ID, 0)
	}

	hidDBs := make(map[string]bool, len(dbs))
	for _, d := range dbs {
		h := d.HiddenAt != nil
		if !h && d.FolderID != nil && *d.FolderID != "" {
			if anc := activeAncestor(*d.FolderID); anc != "" {
				h = hidFolders[anc]
			}
		}
		hidDBs[d.ID] = h
	}
	return hidFolders, hidDBs
}
