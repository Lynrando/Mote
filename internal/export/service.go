package export

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/blob"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// Service coordinates standalone HTML and pure-Go PDF note exports backed by noteops and blob storage.
type Service struct {
	ops     *noteops.Service
	blobSvc *blob.Service
}

// NewService constructs an export.Service wired to ops and optional blobSvc.
func NewService(ops *noteops.Service, blobSvc *blob.Service) *Service {
	return &Service{
		ops:     ops,
		blobSvc: blobSvc,
	}
}

// ExportNote resolves idOrPrefix and exports the note as standalone HTML or PDF ("html" or "pdf").
func (s *Service) ExportNote(
	ctx context.Context,
	idOrPrefix, format, theme string,
) (noteID string, filename string, mimeType string, data []byte, err error) {
	if s == nil {
		return "", "", "", nil, fmt.Errorf("note service unavailable")
	}
	return ExportServiceNote(ctx, s.ops, s.blobSvc, idOrPrefix, format, theme)
}

// ResolveEmbed resolves a moteEmbed transclusion target using the underlying noteops.Service,
// enforcing non-hidden visibility by default.
func (s *Service) ResolveEmbed(ctx context.Context, target, heading, blockID string) (*EmbedContent, bool) {
	if s == nil || s.ops == nil {
		return nil, false
	}
	return BuildNoteOpsEmbedResolver(s.ops, false)(ctx, target, heading, blockID)
}

// ExportServiceNote resolves idOrPrefix (UUID, short prefix, or title) via noteops.Service and
// renders the note into standalone HTML or pure-Go PDF with embedded local vault blobs and transclusions.
func ExportServiceNote(
	ctx context.Context,
	ops *noteops.Service,
	blobSvc *blob.Service,
	idOrPrefix, format, theme string,
) (noteID string, filename string, mimeType string, data []byte, err error) {
	if ops == nil {
		return "", "", "", nil, fmt.Errorf("note service unavailable")
	}
	normFormat, err := NormalizeFormat(format)
	if err != nil {
		return "", "", "", nil, &noteops.BadRequestError{Code: "invalid_format", Message: err.Error()}
	}
	normTheme, err := NormalizeTheme(theme)
	if err != nil {
		return "", "", "", nil, &noteops.BadRequestError{Code: "invalid_theme", Message: err.Error()}
	}
	if strings.TrimSpace(idOrPrefix) == "" {
		return "", "", "", nil, &noteops.BadRequestError{Message: "note id is required"}
	}

	detail, err := ops.GetNoteByRefOrTitle(ctx, idOrPrefix)
	if err != nil {
		return "", "", "", nil, err
	}
	if blobSvc == nil {
		blobSvc = ops.BlobService()
	}

	note := model.Note{
		ID:            detail.ID,
		FolderID:      detail.FolderID,
		DatabaseID:    detail.DatabaseID,
		Title:         detail.Title,
		ContentJSON:   detail.ContentJSON,
		PlainText:     detail.PlainText,
		Excerpt:       detail.Excerpt,
		CoverBlobHash: detail.CoverBlobHash,
		Pinned:        model.FlexBool(detail.Pinned),
		CreatedAt:     detail.CreatedAt,
		UpdatedAt:     detail.UpdatedAt,
		HiddenAt:      detail.HiddenAt,
		DeletedAt:     detail.DeletedAt,
	}

	sourceHidden := detail.EffectiveHidden || detail.Hidden || detail.HiddenAt != nil

	opts := Options{
		Theme:        normTheme,
		Tags:         detail.Tags,
		FolderPath:   detail.FolderPath,
		DatabaseName: detail.DatabaseName,
		ResolveEmbed: BuildNoteOpsEmbedResolver(ops, sourceHidden),
	}

	if len(detail.Properties) > 0 {
		keys := make([]string, 0, len(detail.Properties))
		for k := range detail.Properties {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := detail.Properties[k]
			if v == nil {
				continue
			}
			var valStr string
			switch typed := v.(type) {
			case []string:
				valStr = strings.Join(typed, ", ")
			case []any:
				parts := make([]string, 0, len(typed))
				for _, item := range typed {
					parts = append(parts, fmt.Sprint(item))
				}
				valStr = strings.Join(parts, ", ")
			default:
				valStr = fmt.Sprint(v)
			}
			if strings.TrimSpace(valStr) != "" {
				opts.Properties = append(opts.Properties, PropertyItem{Name: k, Value: valStr})
			}
		}
	}

	if blobSvc != nil {
		opts.BlobLoader = func(bCtx context.Context, sha string) (*BlobData, error) {
			meta, mErr := blobSvc.GetMetadata(bCtx, sha)
			if mErr != nil || meta == nil {
				return nil, mErr
			}
			rc, _, oErr := blobSvc.Open(bCtx, meta)
			if oErr != nil {
				return nil, oErr
			}
			defer rc.Close()
			raw, rErr := io.ReadAll(io.LimitReader(rc, 64<<20))
			if rErr != nil {
				return nil, rErr
			}
			return &BlobData{
				SHA256:   meta.SHA256,
				MimeType: meta.MimeType,
				Data:     raw,
			}, nil
		}
	}

	opts.WhiteboardSVGLoader = func(wCtx context.Context, wbID string) (string, string) {
		wb, wErr := ops.GetWhiteboard(wCtx, wbID)
		if wErr != nil || wb == nil || wb.DeletedAt != nil {
			return "", ""
		}
		if !sourceHidden && (wb.EffectiveHidden || wb.Hidden || wb.HiddenAt != nil) {
			return "", ""
		}
		return wb.Title, wb.ThumbnailSVG
	}

	short := detail.ShortID
	if short == "" && len(detail.ID) >= 8 {
		short = detail.ID[:8]
	}
	fallbackStem := "note-" + short

	switch normFormat {
	case FormatPDF:
		data, err = ExportNotePDF(ctx, note, opts)
		if err != nil {
			return "", "", "", nil, err
		}
		return note.ID, SafeExportFilename(note.Title, fallbackStem, "pdf"), "application/pdf", data, nil
	default:
		data, err = ExportNoteHTML(ctx, note, opts)
		if err != nil {
			return "", "", "", nil, err
		}
		return note.ID, SafeExportFilename(note.Title, fallbackStem, "html"), "text/html; charset=utf-8", data, nil
	}
}

// BuildNoteOpsEmbedResolver creates a ResolveEmbed callback backed by ops.
// It resolves target notes by exact ID, ID-prefix, Folder/Title path, or case-insensitive title,
// enforces deleted & hidden visibility guards (hidden notes are blocked whenever allowHidden is false),
// and extracts matching heading sections or block IDs (including `#blk_...` when `^` was omitted).
func BuildNoteOpsEmbedResolver(
	ops *noteops.Service,
	allowHidden bool,
) func(ctx context.Context, target, heading, blockID string) (*EmbedContent, bool) {
	if ops == nil {
		return nil
	}

	type cachedNote struct {
		note  model.Note
		valid bool
	}
	noteCache := make(map[string]cachedNote)
	var (
		listedOnce    bool
		visibleSummaries []noteops.NoteSummary
	)

	isAllowedDetail := func(d *noteops.NoteDetail) bool {
		if d == nil || d.DeletedAt != nil {
			return false
		}
		if !allowHidden && (d.EffectiveHidden || d.Hidden || d.HiddenAt != nil) {
			return false
		}
		return true
	}

	isAllowedSummary := func(s noteops.NoteSummary) bool {
		if s.DeletedAt != nil {
			return false
		}
		if !allowHidden && (s.EffectiveHidden || s.Hidden || s.HiddenAt != nil) {
			return false
		}
		return true
	}

	detailToModel := func(d *noteops.NoteDetail) model.Note {
		return model.Note{
			ID:          d.ID,
			FolderID:    d.FolderID,
			DatabaseID:  d.DatabaseID,
			Title:       d.Title,
			ContentJSON: d.ContentJSON,
			PlainText:   d.PlainText,
			Excerpt:     d.Excerpt,
			HiddenAt:    d.HiddenAt,
			DeletedAt:   d.DeletedAt,
		}
	}

	lookupTargetNote := func(ctx context.Context, rawTarget string) (model.Note, bool) {
		ref := strings.TrimSpace(rawTarget)
		if strings.HasPrefix(strings.ToLower(ref), "mote://") {
			if dl, err := model.ParseDeepLink(ref); err == nil && dl.Kind == model.DeepLinkNote && strings.TrimSpace(dl.Ref) != "" {
				ref = strings.TrimSpace(dl.Ref)
			}
		}
		if ref == "" {
			return model.Note{}, false
		}

		cacheKey := strings.ToLower(ref)
		if c, ok := noteCache[cacheKey]; ok {
			return c.note, c.valid
		}

		// 1. Direct noteops lookup (exact UUID, unique ID-prefix, Folder/Title, or unique title).
		if d, err := ops.GetNoteByRefOrTitle(ctx, ref); err == nil && d != nil {
			if isAllowedDetail(d) {
				mn := detailToModel(d)
				noteCache[cacheKey] = cachedNote{note: mn, valid: true}
				return mn, true
			}
			// If the caller explicitly targeted this exact note ID and it is hidden/deleted, block immediately.
			if strings.EqualFold(d.ID, ref) {
				noteCache[cacheKey] = cachedNote{valid: false}
				return model.Note{}, false
			}
		}

		// 2. Fallback scan across allowed active notes (handles duplicate titles or hidden-vs-visible collisions).
		if !listedOnce {
			listedOnce = true
			vis := noteops.VisibilityExcludeHidden
			if allowHidden {
				vis = noteops.VisibilityAll
			}
			if res, lErr := ops.ListNotes(ctx, noteops.ListNotesInput{
				Scope:      "all",
				Visibility: vis,
			}); lErr == nil && res != nil {
				for _, item := range res.Notes {
					if isAllowedSummary(item) {
						visibleSummaries = append(visibleSummaries, item)
					}
				}
			}
		}

		lowerRef := strings.ToLower(ref)
		normPath := strings.ToLower(strings.Trim(ref, "/"))
		var matchedID string

		// 2a. Exact ID match.
		for _, item := range visibleSummaries {
			if strings.EqualFold(item.ID, ref) {
				matchedID = item.ID
				break
			}
		}
		// 2b. ID-prefix match.
		if matchedID == "" && len(ref) >= 4 && !strings.Contains(ref, "/") {
			for _, item := range visibleSummaries {
				if strings.HasPrefix(strings.ToLower(item.ID), lowerRef) {
					matchedID = item.ID
					break
				}
			}
		}
		// 2c. FolderPath/Title match.
		if matchedID == "" && strings.Contains(normPath, "/") {
			for _, item := range visibleSummaries {
				if item.FolderPath != "" && strings.ToLower(item.FolderPath+"/"+strings.TrimSpace(item.Title)) == normPath {
					matchedID = item.ID
					break
				}
			}
		}
		// 2d. Case-insensitive Title match.
		if matchedID == "" {
			for _, item := range visibleSummaries {
				if strings.EqualFold(strings.TrimSpace(item.Title), ref) {
					matchedID = item.ID
					break
				}
			}
		}

		if matchedID != "" {
			if d, err := ops.GetNoteSkipMarkdown(ctx, matchedID); err == nil && isAllowedDetail(d) {
				mn := detailToModel(d)
				noteCache[cacheKey] = cachedNote{note: mn, valid: true}
				return mn, true
			}
		}

		noteCache[cacheKey] = cachedNote{valid: false}
		return model.Note{}, false
	}

	return func(ctx context.Context, target, heading, blockID string) (*EmbedContent, bool) {
		target, heading, blockID = normalizeEmbedQuery(target, heading, blockID)
		targetNote, ok := lookupTargetNote(ctx, target)
		if !ok {
			return nil, false
		}
		return ExtractNoteEmbedContent(targetNote, heading, blockID)
	}
}

func normalizeEmbedQuery(target, heading, blockID string) (string, string, string) {
	target = strings.TrimSpace(target)
	heading = strings.TrimSpace(heading)
	blockID = strings.TrimSpace(blockID)

	if strings.HasPrefix(target, "![[") && strings.HasSuffix(target, "]]") {
		if t, h, b, ok := tiptap.ParseMoteEmbedSyntax(target); ok {
			target = t
			if heading == "" {
				heading = h
			}
			if blockID == "" {
				blockID = b
			}
		}
	}
	if heading == "" && blockID == "" {
		if hashIdx := strings.IndexByte(target, '#'); hashIdx >= 0 {
			frag := strings.TrimSpace(target[hashIdx+1:])
			target = strings.TrimSpace(target[:hashIdx])
			if strings.HasPrefix(frag, "^") {
				blockID = strings.TrimSpace(frag[1:])
			} else {
				heading = frag
			}
		}
	}
	heading = strings.TrimSpace(strings.TrimPrefix(heading, "#"))
	if blockID == "" && strings.HasPrefix(heading, "^") {
		blockID = strings.TrimSpace(heading[1:])
		heading = ""
	}
	blockID = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(blockID, "#"), "^"))
	return target, heading, blockID
}

// ExtractNoteEmbedContent extracts transcluded preview lines from note for a whole note,
// a matching `#Heading` section, or a matching `#^blockId` / `#blk_...` block (even if `^` was omitted).
func ExtractNoteEmbedContent(note model.Note, heading, blockID string) (*EmbedContent, bool) {
	_, heading, blockID = normalizeEmbedQuery("_", heading, blockID)
	doc := parseExportDoc(note)

	title := strings.TrimSpace(note.Title)
	if title == "" {
		title = "Untitled Note"
	}

	// 1. Explicit blockID match (`#^blk_...` or `attrs.blockId`).
	if blockID != "" {
		if lines, ok := findEmbedBlockByID(doc.Content, blockID); ok {
			return &EmbedContent{
				NoteID:  note.ID,
				Title:   title,
				BlockID: blockID,
				Lines:   lines,
				Excerpt: strings.Join(lines, "\n"),
			}, true
		}
		return nil, false
	}

	// 2. Heading section or `#blk_...` when `^` was omitted.
	if heading != "" {
		// Support `#blk_...` directly when `^` was omitted in `![[Note#blk_123]]`.
		if isBlockIDToken(heading) {
			if lines, ok := findEmbedBlockByID(doc.Content, heading); ok {
				return &EmbedContent{
					NoteID:  note.ID,
					Title:   title,
					BlockID: heading,
					Lines:   lines,
					Excerpt: strings.Join(lines, "\n"),
				}, true
			}
		}

		if matchedHeading, lines, ok := findEmbedHeadingSection(doc.Content, heading); ok {
			return &EmbedContent{
				NoteID:  note.ID,
				Title:   title,
				Heading: matchedHeading,
				Lines:   lines,
				Excerpt: strings.Join(lines, "\n"),
			}, true
		}

		// Fallback: also allow matching custom block IDs even if they don't start with `blk_`.
		if lines, ok := findEmbedBlockByID(doc.Content, heading); ok {
			return &EmbedContent{
				NoteID:  note.ID,
				Title:   title,
				BlockID: heading,
				Lines:   lines,
				Excerpt: strings.Join(lines, "\n"),
			}, true
		}

		return nil, false
	}

	// 3. Whole-note transclusion.
	var lines []string
	for idx, nd := range doc.Content {
		if idx == 0 && nd.Type == "heading" && strings.EqualFold(strings.TrimSpace(plainTextOfNode(nd)), title) && len(doc.Content) > 1 {
			continue
		}
		collectEmbedNodeLines(nd, &lines)
		if len(lines) >= 10 {
			lines = lines[:10]
			break
		}
	}
	if len(lines) == 0 && strings.TrimSpace(note.Excerpt) != "" {
		lines = []string{strings.TrimSpace(note.Excerpt)}
	}
	return &EmbedContent{
		NoteID:  note.ID,
		Title:   title,
		Lines:   lines,
		Excerpt: strings.Join(lines, "\n"),
	}, true
}

func isBlockIDToken(s string) bool {
	s = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "#"), "^")))
	return strings.HasPrefix(s, "blk_") && len(s) > 4
}

func embedHeadingSlug(s string) string {
	base := strings.ToLower(strings.TrimSpace(s))
	base = filenameSpacesRe.ReplaceAllString(base, "-")
	base = headingSlugStripRe.ReplaceAllString(base, "")
	return strings.Trim(base, "-")
}

func stripTrailingBlockAnchor(line, blockID string) string {
	trimmed := strings.TrimSpace(line)
	if blockID == "" || trimmed == "" {
		return trimmed
	}
	suffix := "^" + blockID
	if len(trimmed) >= len(suffix) && strings.EqualFold(trimmed[len(trimmed)-len(suffix):], suffix) {
		before := trimmed[:len(trimmed)-len(suffix)]
		if before == "" || before[len(before)-1] == ' ' || before[len(before)-1] == '\t' {
			return strings.TrimSpace(before)
		}
	}
	return trimmed
}

func hasTrailingBlockAnchor(text, blockID string) bool {
	trimmed := strings.TrimSpace(text)
	if blockID == "" || trimmed == "" {
		return false
	}
	for _, ln := range strings.Split(trimmed, "\n") {
		ln = strings.TrimSpace(ln)
		suffix := "^" + blockID
		if len(ln) >= len(suffix) && strings.EqualFold(ln[len(ln)-len(suffix):], suffix) {
			before := ln[:len(ln)-len(suffix)]
			if before == "" || before[len(before)-1] == ' ' || before[len(before)-1] == '\t' {
				return true
			}
		}
	}
	return false
}

func findEmbedBlockByID(nodes []exportPMNode, wantID string) ([]string, bool) {
	cleanWant := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(wantID, "#"), "^"))
	if cleanWant == "" {
		return nil, false
	}
	for _, nd := range nodes {
		idAttr := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(attrString(nd.Attrs, "id"), "#"), "^"))
		blkAttr := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(attrString(nd.Attrs, "blockId"), "#"), "^"))
		txt := plainTextOfNode(nd)
		if (idAttr != "" && strings.EqualFold(idAttr, cleanWant)) ||
			(blkAttr != "" && strings.EqualFold(blkAttr, cleanWant)) ||
			(!isContainerBlockForAnchor(nd.Type) && hasTrailingBlockAnchor(txt, cleanWant)) {
			var lines []string
			collectEmbedNodeLines(nd, &lines)
			for i := range lines {
				lines[i] = stripTrailingBlockAnchor(lines[i], cleanWant)
			}
			var filtered []string
			for _, ln := range lines {
				if ln != "" {
					filtered = append(filtered, ln)
				}
			}
			if len(filtered) > 12 {
				filtered = filtered[:12]
			}
			return filtered, true
		}
		if len(nd.Content) > 0 {
			if lines, ok := findEmbedBlockByID(nd.Content, cleanWant); ok {
				return lines, true
			}
		}
	}
	return nil, false
}

func isContainerBlockForAnchor(nodeType string) bool {
	switch nodeType {
	case "doc", "bulletList", "orderedList", "taskList", "blockquote", "callout",
		"toggleHeading", "toggleBlock", "toggleHeadingContent", "toggleBlockContent",
		"columnList", "column", "table", "tableRow":
		return true
	default:
		return false
	}
}

func findEmbedHeadingSection(nodes []exportPMNode, wantHeading string) (string, []string, bool) {
	cleanWant := strings.TrimSpace(wantHeading)
	if cleanWant == "" {
		return "", nil, false
	}
	wantSlug := embedHeadingSlug(cleanWant)

	matchesTitle := func(candidate string) bool {
		c := strings.TrimSpace(candidate)
		if c == "" {
			return false
		}
		if strings.EqualFold(c, cleanWant) {
			return true
		}
		return wantSlug != "" && embedHeadingSlug(c) == wantSlug
	}

	inSection := false
	secLevel := 0
	matchedTitle := ""
	var lines []string

	for _, nd := range nodes {
		switch nd.Type {
		case "heading":
			lvl := clampIntVal(attrInt(nd.Attrs, "level", 1), 1, 6)
			txt := strings.TrimSpace(plainTextOfNode(nd))
			if !inSection {
				if matchesTitle(txt) {
					inSection = true
					secLevel = lvl
					matchedTitle = txt
				}
				continue
			}
			if lvl <= secLevel {
				return matchedTitle, lines, true
			}
			collectEmbedNodeLines(nd, &lines)

		case "toggleHeading", "toggleBlock":
			sumText, bodyNodes := splitToggleSummaryAndBody(nd)
			lvl := clampIntVal(attrInt(nd.Attrs, "level", 2), 1, 6)
			if !inSection {
				if matchesTitle(sumText) {
					for _, b := range bodyNodes {
						collectEmbedNodeLines(b, &lines)
						if len(lines) >= 12 {
							lines = lines[:12]
							break
						}
					}
					return strings.TrimSpace(sumText), lines, true
				}
				continue
			}
			if nd.Type == "toggleHeading" && lvl <= secLevel {
				return matchedTitle, lines, true
			}
			collectEmbedNodeLines(nd, &lines)

		default:
			if inSection {
				collectEmbedNodeLines(nd, &lines)
			}
		}

		if inSection && len(lines) >= 12 {
			lines = lines[:12]
			break
		}
	}

	if inSection {
		return matchedTitle, lines, true
	}

	// Check nested containers (e.g. columns) if not matched at top level.
	for _, nd := range nodes {
		if len(nd.Content) > 0 {
			if mTitle, subLines, ok := findEmbedHeadingSection(nd.Content, cleanWant); ok {
				return mTitle, subLines, true
			}
		}
	}
	return "", nil, false
}

func splitToggleSummaryAndBody(nd exportPMNode) (string, []exportPMNode) {
	var sumText string
	var body []exportPMNode
	if t := strings.TrimSpace(attrString(nd.Attrs, "title")); t != "" {
		sumText = t
	}
	for _, ch := range nd.Content {
		switch ch.Type {
		case "toggleHeadingSummary", "toggleBlockSummary":
			if sumText == "" {
				sumText = strings.TrimSpace(plainTextOfNode(ch))
			}
		case "toggleHeadingContent", "toggleBlockContent":
			body = append(body, ch.Content...)
		default:
			body = append(body, ch)
		}
	}
	return sumText, body
}

func collectEmbedNodeLines(nd exportPMNode, out *[]string) {
	switch nd.Type {
	case "bulletList":
		for _, item := range nd.Content {
			var sub []string
			for _, ch := range item.Content {
				collectEmbedNodeLines(ch, &sub)
			}
			for i, ln := range sub {
				if i == 0 {
					*out = append(*out, "• "+ln)
				} else {
					*out = append(*out, "  "+ln)
				}
			}
		}

	case "orderedList":
		start := attrInt(nd.Attrs, "start", 1)
		for idx, item := range nd.Content {
			var sub []string
			for _, ch := range item.Content {
				collectEmbedNodeLines(ch, &sub)
			}
			prefix := fmt.Sprintf("%d. ", start+idx)
			for i, ln := range sub {
				if i == 0 {
					*out = append(*out, prefix+ln)
				} else {
					*out = append(*out, "   "+ln)
				}
			}
		}

	case "taskList":
		for _, item := range nd.Content {
			box := "[ ] "
			if attrBool(item.Attrs, "checked", false) {
				box = "[x] "
			}
			var sub []string
			for _, ch := range item.Content {
				collectEmbedNodeLines(ch, &sub)
			}
			for i, ln := range sub {
				if i == 0 {
					*out = append(*out, box+ln)
				} else {
					*out = append(*out, "    "+ln)
				}
			}
		}

	case "blockquote", "callout", "columnList", "column":
		for _, ch := range nd.Content {
			collectEmbedNodeLines(ch, out)
		}

	case "toggleHeading", "toggleBlock":
		sumText, body := splitToggleSummaryAndBody(nd)
		if sumText != "" {
			*out = append(*out, "▾ "+sumText)
		}
		for _, ch := range body {
			collectEmbedNodeLines(ch, out)
		}

	case "table":
		for _, row := range nd.Content {
			var cells []string
			for _, cell := range row.Content {
				t := strings.TrimSpace(strings.ReplaceAll(plainTextOfNode(cell), "\n", " "))
				if t != "" {
					cells = append(cells, t)
				}
			}
			if len(cells) > 0 {
				*out = append(*out, strings.Join(cells, " | "))
			}
		}

	case "htmlBlock":
		rawHTML := tiptap.StripMoteHTMLDelimiters(attrString(nd.Attrs, "html"))
		if strings.TrimSpace(rawHTML) == "" {
			rawHTML = tiptap.StripMoteHTMLDelimiters(plainTextOfNode(nd))
		}
		for _, ln := range strings.Split(tiptap.ExtractHTMLPlainText(rawHTML), "\n") {
			if t := strings.TrimSpace(ln); t != "" {
				*out = append(*out, t)
			}
		}

	case "blockMath":
		if ltx := strings.TrimSpace(attrString(nd.Attrs, "latex")); ltx != "" {
			*out = append(*out, ltx)
		}

	case "moteEmbed":
		t, h, b := normalizeEmbedQuery(
			attrString(nd.Attrs, "target"),
			attrString(nd.Attrs, "heading"),
			attrString(nd.Attrs, "blockId"),
		)
		if t != "" {
			lbl := "![[" + t
			if b != "" {
				lbl += "#^" + b
			} else if h != "" {
				lbl += "#" + h
			}
			lbl += "]]"
			*out = append(*out, lbl)
		}

	default:
		for _, ln := range strings.Split(plainTextOfNode(nd), "\n") {
			if t := strings.TrimSpace(ln); t != "" {
				*out = append(*out, t)
			}
		}
	}
}
