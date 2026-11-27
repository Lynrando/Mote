package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

const (
	homePreviewCacheCapacity = 128
	homePreviewMaxBlocks     = 10
)

type miniBlockKind uint8

const (
	miniHeading miniBlockKind = iota
	miniParagraph
	miniBullet
	miniTask
	miniQuote
	miniCallout
	miniCode
	miniTable
	miniImage
	miniDivider
	miniMath
	miniWhiteboard
)

type miniBlock struct {
	Kind       miniBlockKind
	Level      int
	Text       string
	Variant    string
	Checked    bool
	BlobHash   string
	TableRows  int
	TableCols  int
	TableCells [][]string
}

type notePreviewEntry struct {
	UpdatedAt     int64
	CoverBlobHash string
	Blocks        []miniBlock
}

// getOrLoadNotePreview looks up a cached parsed preview for (noteID, updatedAt).
// On cache miss it schedules a lightweight background NoteOps().GetNote fetch and
// returns nil immediately so the first frame renders smoothly from Excerpt.
func (a *App) getOrLoadNotePreview(noteID string, updatedAt int64) *notePreviewEntry {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return nil
	}
	hs := a.homeUI()

	hs.previewMu.Lock()
	if entry, ok := hs.previewCache[id]; ok && entry != nil && entry.UpdatedAt == updatedAt {
		hs.touchPreviewLRULocked(id)
		hs.previewMu.Unlock()
		return entry
	}
	if loadingVer, loading := hs.previewLoading[id]; loading && loadingVer == updatedAt {
		// Still fetching the latest version; return stale entry if available for smooth visual continuity.
		stale := hs.previewCache[id]
		hs.previewMu.Unlock()
		return stale
	}
	stale := hs.previewCache[id]
	ops := a.st.NoteOps()
	if ops == nil {
		hs.previewMu.Unlock()
		return stale
	}
	hs.previewLoading[id] = updatedAt
	hs.previewMu.Unlock()

	go func() {
		detail, err := ops.GetNote(context.Background(), id)
		var parsed *notePreviewEntry
		if err == nil && detail != nil {
			blocks, cover := parseNotePreviewBlocks(detail.ContentJSON, homePreviewMaxBlocks)
			if cover == "" {
				cover = strings.TrimSpace(detail.CoverBlobHash)
			}
			parsed = &notePreviewEntry{
				UpdatedAt:     updatedAt,
				CoverBlobHash: cover,
				Blocks:        blocks,
			}
		}

		hs.previewMu.Lock()
		if hs.previewLoading[id] == updatedAt {
			delete(hs.previewLoading, id)
		}
		if parsed != nil {
			hs.putPreviewLRULocked(id, parsed)
		}
		hs.previewMu.Unlock()

		if parsed != nil && a.st != nil {
			a.st.Invalidate()
		}
	}()

	return stale
}

// preloadHomePreviewSync synchronously parses and caches a note's ContentJSON preview.
// Primarily used by deterministic headless tests to verify upgraded miniature rendering.
func (a *App) preloadHomePreviewSync(noteID string) *notePreviewEntry {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return nil
	}
	detail, err := ops.GetNote(context.Background(), noteID)
	if err != nil || detail == nil {
		return nil
	}
	blocks, cover := parseNotePreviewBlocks(detail.ContentJSON, homePreviewMaxBlocks)
	if cover == "" {
		cover = strings.TrimSpace(detail.CoverBlobHash)
	}
	entry := &notePreviewEntry{
		UpdatedAt:     detail.UpdatedAt,
		CoverBlobHash: cover,
		Blocks:        blocks,
	}
	hs := a.homeUI()
	hs.previewMu.Lock()
	hs.putPreviewLRULocked(noteID, entry)
	hs.previewMu.Unlock()
	return entry
}

func (hs *homeUIState) touchPreviewLRULocked(noteID string) {
	for i, k := range hs.previewLRUOrder {
		if k == noteID {
			if i == len(hs.previewLRUOrder)-1 {
				return
			}
			hs.previewLRUOrder = append(hs.previewLRUOrder[:i], hs.previewLRUOrder[i+1:]...)
			hs.previewLRUOrder = append(hs.previewLRUOrder, noteID)
			return
		}
	}
	hs.previewLRUOrder = append(hs.previewLRUOrder, noteID)
}

func (hs *homeUIState) putPreviewLRULocked(noteID string, entry *notePreviewEntry) {
	if hs.previewCache == nil {
		hs.previewCache = make(map[string]*notePreviewEntry, homePreviewCacheCapacity)
	}
	capLimit := hs.previewCacheCap
	if capLimit <= 0 {
		capLimit = homePreviewCacheCapacity
	}
	hs.previewCache[noteID] = entry
	hs.touchPreviewLRULocked(noteID)
	for len(hs.previewLRUOrder) > capLimit {
		evict := hs.previewLRUOrder[0]
		hs.previewLRUOrder = hs.previewLRUOrder[1:]
		delete(hs.previewCache, evict)
	}
}

// --- Lightweight Tiptap ContentJSON -> Miniature Preview Blocks Parser ---

type rawPMNode struct {
	Type    string          `json:"type"`
	Text    string          `json:"text,omitempty"`
	Attrs   map[string]any  `json:"attrs,omitempty"`
	Content []rawPMNode     `json:"content,omitempty"`
	Raw     json.RawMessage `json:"-"`
}

func parseNotePreviewBlocks(rawJSON json.RawMessage, limit int) ([]miniBlock, string) {
	if len(rawJSON) == 0 || limit <= 0 {
		return nil, ""
	}
	var root rawPMNode
	if err := json.Unmarshal(rawJSON, &root); err != nil {
		return nil, ""
	}
	blocks := make([]miniBlock, 0, min(limit, 8))
	var firstImageHash string
	collectMiniBlocks(root.Content, &blocks, &firstImageHash, limit)
	return blocks, firstImageHash
}

func collectMiniBlocks(nodes []rawPMNode, out *[]miniBlock, firstImg *string, limit int) {
	for _, n := range nodes {
		if len(*out) >= limit {
			return
		}
		switch n.Type {
		case "heading":
			txt := extractInlinePreviewText(n)
			if txt == "" {
				continue
			}
			lvl := intAttr(n.Attrs, "level", 2)
			*out = append(*out, miniBlock{Kind: miniHeading, Level: lvl, Text: truncateRunes(txt, 44)})
		case "toggleHeading", "toggleBlock":
			var sumText string
			for _, ch := range n.Content {
				if ch.Type == "toggleHeadingSummary" || ch.Type == "toggleBlockSummary" {
					sumText = extractInlinePreviewText(ch)
				}
			}
			if sumText == "" {
				sumText = extractInlinePreviewText(n)
			}
			if sumText != "" {
				lvl := intAttr(n.Attrs, "level", 3)
				*out = append(*out, miniBlock{Kind: miniHeading, Level: lvl, Text: "▸ " + truncateRunes(sumText, 40)})
			}
			for _, ch := range n.Content {
				if len(*out) >= limit {
					return
				}
				if ch.Type == "toggleHeadingContent" || ch.Type == "toggleBlockContent" {
					collectMiniBlocks(ch.Content, out, firstImg, limit)
				}
			}
		case "paragraph":
			txt := extractInlinePreviewText(n)
			if txt == "" {
				continue
			}
			*out = append(*out, miniBlock{Kind: miniParagraph, Text: truncateRunes(txt, 96)})
		case "bulletList", "orderedList":
			for idx, li := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt := extractInlinePreviewText(li)
				if txt == "" {
					continue
				}
				prefix := ""
				if n.Type == "orderedList" {
					prefix = fmt.Sprintf("%d. ", idx+1)
				}
				*out = append(*out, miniBlock{Kind: miniBullet, Text: prefix + truncateRunes(txt, 54)})
			}
		case "taskList":
			for idx, ti := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt := extractInlinePreviewText(ti)
				if txt == "" {
					continue
				}
				checked, _ := ti.Attrs["checked"].(bool)
				*out = append(*out, miniBlock{Kind: miniTask, Checked: checked, Text: truncateRunes(txt, 50)})
			}
		case "blockquote":
			txt := extractInlinePreviewText(n)
			if txt == "" {
				continue
			}
			*out = append(*out, miniBlock{Kind: miniQuote, Text: truncateRunes(txt, 74)})
		case "callout":
			txt := extractInlinePreviewText(n)
			variant, _ := n.Attrs["variant"].(string)
			if strings.TrimSpace(variant) == "" {
				variant = "info"
			}
			if txt == "" {
				txt = "提示"
			}
			*out = append(*out, miniBlock{Kind: miniCallout, Variant: variant, Text: truncateRunes(txt, 64)})
		case "codeBlock":
			lang, _ := n.Attrs["language"].(string)
			codeTxt := extractInlinePreviewText(n)
			lines := splitExcerptLines(codeTxt, 2)
			preview := strings.Join(lines, "\n")
			if preview == "" {
				preview = "// " + strings.TrimSpace(lang)
			}
			*out = append(*out, miniBlock{Kind: miniCode, Variant: strings.TrimSpace(lang), Text: truncateRunes(preview, 72)})
		case "table":
			rows := min(len(n.Content), 3)
			if rows == 0 {
				continue
			}
			cols := 0
			cells := make([][]string, 0, rows)
			for r := 0; r < rows; r++ {
				rowNode := n.Content[r]
				if len(rowNode.Content) > cols {
					cols = len(rowNode.Content)
				}
				maxC := min(len(rowNode.Content), 3)
				rowTexts := make([]string, 0, maxC)
				for c := 0; c < maxC; c++ {
					rowTexts = append(rowTexts, truncateRunes(extractInlinePreviewText(rowNode.Content[c]), 10))
				}
				cells = append(cells, rowTexts)
			}
			if cols < 2 {
				cols = 2
			}
			if cols > 3 {
				cols = 3
			}
			*out = append(*out, miniBlock{
				Kind:       miniTable,
				TableRows:  max(rows, 2),
				TableCols:  cols,
				TableCells: cells,
			})
		case "moteImage":
			sha, _ := n.Attrs["sha256"].(string)
			sha = strings.TrimSpace(sha)
			if sha != "" {
				if *firstImg == "" {
					*firstImg = sha
				}
				*out = append(*out, miniBlock{Kind: miniImage, BlobHash: sha})
			}
		case "horizontalRule":
			*out = append(*out, miniBlock{Kind: miniDivider})
		case "blockMath":
			latex, _ := n.Attrs["latex"].(string)
			latex = strings.TrimSpace(latex)
			if latex != "" {
				*out = append(*out, miniBlock{Kind: miniMath, Text: truncateRunes(latex, 36)})
			}
		case "moteWhiteboard":
			wbTitle, _ := n.Attrs["title"].(string)
			if strings.TrimSpace(wbTitle) == "" {
				wbTitle = "内嵌白板"
			}
			*out = append(*out, miniBlock{Kind: miniWhiteboard, Text: truncateRunes(wbTitle, 28)})
		case "columnList":
			for _, col := range n.Content {
				if len(*out) >= limit {
					return
				}
				collectMiniBlocks(col.Content, out, firstImg, limit)
			}
		default:
			if len(n.Content) > 0 {
				collectMiniBlocks(n.Content, out, firstImg, limit)
			}
		}
	}
}

func extractInlinePreviewText(n rawPMNode) string {
	var b strings.Builder
	var walk func(node rawPMNode)
	walk = func(node rawPMNode) {
		switch node.Type {
		case "text":
			b.WriteString(node.Text)
		case "hardBreak":
			b.WriteByte(' ')
		case "inlineMath":
			if latex, _ := node.Attrs["latex"].(string); strings.TrimSpace(latex) != "" {
				b.WriteString(strings.TrimSpace(latex))
			}
		case "noteLink":
			lbl, _ := node.Attrs["label"].(string)
			if strings.TrimSpace(lbl) == "" {
				lbl, _ = node.Attrs["rawTarget"].(string)
			}
			if strings.TrimSpace(lbl) != "" {
				b.WriteString(strings.TrimSpace(lbl))
			}
		default:
			for i, ch := range node.Content {
				if i > 0 && (ch.Type == "paragraph" || ch.Type == "heading") && b.Len() > 0 {
					b.WriteByte(' ')
				}
				walk(ch)
			}
		}
	}
	walk(n)
	return strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
}

func intAttr(attrs map[string]any, key string, fallback int) int {
	if attrs == nil {
		return fallback
	}
	switch v := attrs[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return fallback
	}
}

func clampF32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// --- Frosted Pocket Folder GPU Vector Paths ---

// buildFolderBackPath builds the macOS-style folder back plate silhouette with a soft
// rounded top-left tab ear transitioning smoothly down to the right shoulder.
func buildFolderBackPath(r ui.Rect) *ui.Path {
	x, y, w, h := r.X, r.Y, r.W, r.H
	rad := clampF32(float32(theme.RadiusFolder), 6, min(w/4, h/4))
	tabH := clampF32(h*0.052, 10, 14)
	tabEndX := x + w*0.36
	slopeW := clampF32(w*0.11, 18, 28)
	topRightY := y + tabH

	p := new(ui.Path)
	p.MoveTo(x, y+rad)
	p.QuadTo(x, y, x+rad, y)
	p.LineTo(tabEndX, y)
	p.CubeTo(
		tabEndX+slopeW*0.50, y,
		tabEndX+slopeW*0.50, topRightY,
		tabEndX+slopeW, topRightY,
	)
	p.LineTo(x+w-rad, topRightY)
	p.QuadTo(x+w, topRightY, x+w, topRightY+rad)
	p.LineTo(x+w, y+h-rad)
	p.QuadTo(x+w, y+h, x+w-rad, y+h)
	p.LineTo(x+rad, y+h)
	p.QuadTo(x, y+h, x, y+h-rad)
	p.Close()
	return p
}

// buildFolderFrontPocketPath builds the semi-translucent frosted front pocket flap with
// a smooth rounded left-side folded-ear notch transitioning gently into the right lip.
func buildFolderFrontPocketPath(r ui.Rect) *ui.Path {
	x, y, w, h := r.X, r.Y, r.W, r.H
	radBottom := clampF32(float32(theme.RadiusFolder), 6, min(w/4, h/4))
	radTop := clampF32(12, 6, min(w/5, h/5))
	yHigh := y + h*0.43
	stepH := clampF32(h*0.048, 10, 14)
	yLow := yHigh + stepH
	earEndX := x + w*0.34
	curveW := clampF32(w*0.12, 20, 30)

	p := new(ui.Path)
	p.MoveTo(x, yHigh+radTop)
	p.QuadTo(x, yHigh, x+radTop, yHigh)
	p.LineTo(earEndX, yHigh)
	p.CubeTo(
		earEndX+curveW*0.52, yHigh,
		earEndX+curveW*0.48, yLow,
		earEndX+curveW, yLow,
	)
	p.LineTo(x+w-radTop, yLow)
	p.QuadTo(x+w, yLow, x+w, yLow+radTop)
	p.LineTo(x+w, y+h-radBottom)
	p.QuadTo(x+w, y+h, x+w-radBottom, y+h)
	p.LineTo(x+radBottom, y+h)
	p.QuadTo(x, y+h, x, y+h-radBottom)
	p.Close()
	return p
}

// buildFolderPocketLipPath traces only the upper curved rim of the frosted pocket flap
// so we can apply a subtle specular light-catching highlight along the folded edge.
func buildFolderPocketLipPath(r ui.Rect) *ui.Path {
	x, y, w, h := r.X, r.Y, r.W, r.H
	radTop := clampF32(12, 6, min(w/5, h/5))
	yHigh := y + h*0.43 + 0.75
	stepH := clampF32(h*0.048, 10, 14)
	yLow := yHigh + stepH
	earEndX := x + w*0.34
	curveW := clampF32(w*0.12, 20, 30)

	p := new(ui.Path)
	p.MoveTo(x+1, yHigh+radTop)
	p.QuadTo(x+1, yHigh, x+radTop, yHigh)
	p.LineTo(earEndX, yHigh)
	p.CubeTo(
		earEndX+curveW*0.52, yHigh,
		earEndX+curveW*0.48, yLow,
		earEndX+curveW, yLow,
	)
	p.LineTo(x+w-radTop, yLow)
	p.QuadTo(x+w-1, yLow, x+w-1, yLow+radTop)
	return p
}

// folderPeekDoc picks the representative child document (note or whiteboard) inside node
// (falling back to descendant folders) to peek out from inside the frosted folder pocket.
func folderPeekDoc(node *folderTreeNode) (state.DocItem, bool) {
	if node == nil {
		return state.DocItem{}, false
	}
	if len(node.Notes) > 0 {
		n := node.Notes[0]
		return state.DocItem{
			Kind:          state.DocKindNote,
			ID:            n.ID,
			Title:         n.Title,
			FolderID:      n.FolderID,
			FolderPath:    n.FolderPath,
			Excerpt:       n.Excerpt,
			CoverBlobHash: n.CoverBlobHash,
			Pinned:        n.Pinned,
			CreatedAt:     n.CreatedAt,
			UpdatedAt:     n.UpdatedAt,
		}, true
	}
	if len(node.Boards) > 0 {
		wb := node.Boards[0]
		return state.DocItem{
			Kind:         state.DocKindWhiteboard,
			ID:           wb.ID,
			Title:        wb.Title,
			FolderID:     wb.FolderID,
			Pinned:       wb.Pinned,
			ThumbnailSVG: wb.ThumbnailSVG,
			ElementCount: wb.ElementCount,
			CreatedAt:    wb.CreatedAt,
			UpdatedAt:    wb.UpdatedAt,
		}, true
	}
	for _, ch := range node.Children {
		if doc, ok := folderPeekDoc(ch); ok {
			return doc, true
		}
	}
	return state.DocItem{}, false
}

// renderFrostedPocketFolderCard renders a Quiet.md macOS-style frosted pocket folder card
// using custom GPU ui.Path layers:
//  1. Back plate with top-left folder ear (pal.FolderBack)
//  2. Peeking miniature sheet of the folder's first real note or whiteboard
//  3. Translucent frosted front pocket flap with smooth left ear notch (pal.FolderFront + pal.FolderBorder),
//     quietly showing the folder name and FolderItemCount ("N 项") in the bottom-left.
func (a *App) renderFrostedPocketFolderCard(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	node *folderTreeNode,
	cardW, cardH float32,
) {
	f := node.Info
	hs := a.homeUI()
	itemKey := state.FolderManualOrderKey(f.ID)
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	totalItems := state.FolderItemCount(snap, f.ID)
	peekDoc, hasPeek := folderPeekDoc(node)

	// Nested native drop containers (notes, whiteboards, folders)
	noteDrop := ui.Box(c).Key("home-fpocket-"+f.ID).
		Width(cardW).
		Height(cardH)

	dropOver := false
	if payload, ok := ui.DragOver[state.DragNotePayload](noteDrop); ok && payload.NoteID != "" {
		dropOver = true
	}
	if payload, ok := ui.Drop[state.DragNotePayload](noteDrop); ok && payload.NoteID != "" {
		id := f.ID
		a.moveNoteToFolder(payload.NoteID, &id)
	}

	noteDrop.Children(func() {
		wbDrop := ui.Box(c).Key("home-fpocket-wb-" + f.ID).Fill()
		if payload, ok := ui.DragOver[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
			dropOver = true
		}
		if payload, ok := ui.Drop[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
			id := f.ID
			a.moveWhiteboardToFolder(payload.WhiteboardID, &id)
		}

		wbDrop.Children(func() {
			folderDrop := ui.Box(c).Key("home-fpocket-fld-" + f.ID).Fill()
			if payload, ok := ui.DragOver[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" && payload.FolderID != f.ID {
				dropOver = true
			}
			if payload, ok := ui.Drop[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" && payload.FolderID != f.ID {
				id := f.ID
				a.moveFolderToParent(payload.FolderID, &id)
			}

			folderDrop.Children(func() {
				card := ui.Box(c).Key("home-fpocket-card-" + f.ID).
					Fill().
					Cursor(ui.CursorPointer)

				if !batchMode {
					card.Drag(state.DragFolderPayload{FolderID: f.ID, Name: f.Name})
				}

				hovered := card.Hovered()
				menuOpen := hs.openCardMenuKey == itemKey
				var actionClicked bool

				// Layer 1: GPU-drawn rounded folder back plate with top-left tab ear
				backColor := pal.FolderBack
				if dropOver {
					backColor = pal.PrimarySoft
				} else if hovered {
					if pal.Dark {
						backColor = ui.Hex("#353539")
					} else {
						backColor = ui.Hex("#dfe2e7")
					}
				}
				backBorder := pal.FolderBorder
				var backStrokeW float32 = theme.BorderHairline
				if dropOver || selected {
					backBorder = pal.Primary
					backStrokeW = 1.5
				}

				card.Draw(func(p *ui.Painter, r ui.Rect) {
					backPath := buildFolderBackPath(r)
					// Soft grounded shadow under folder silhouette
					shadowRect := ui.Rect{X: r.X + 2, Y: r.Y + 14, W: r.W - 4, H: r.H - 14}
					if pal.Dark {
						p.Shadow(shadowRect, float32(theme.RadiusFolder), 0, 5, 16, -2, ui.RGBA(0, 0, 0, 0.34))
					} else {
						p.Shadow(shadowRect, float32(theme.RadiusFolder), 0, 4, 14, -2, ui.RGBA(15, 23, 42, 0.06))
					}
					p.FillPath(backPath, backColor)
					p.StrokePath(backPath, backStrokeW, backBorder)
				})

				card.Children(func() {
					// Layer 2: Peeking real miniature document sheet(s) tucked inside the pocket
					if totalItems >= 2 {
						// Subtle secondary sheet peeking slightly behind the primary sheet for layered paper depth
						rearBg := ui.Hex("#f3f4f6")
						if pal.Dark {
							rearBg = ui.Hex("#212124")
						}
						ui.Box(c).Key("fpocket-rear-"+f.ID).
							Absolute().
							Top(18).
							Left(20).
							Right(20).
							Bottom(38).
							ZIndex(1).
							Radius(9).
							Background(rearBg).
							Border(theme.BorderHairline, pal.RingHairline).
							IgnoreInput(true)
					}

					sheetBg := pal.BgPaper
					if pal.Dark {
						sheetBg = ui.Hex("#252528")
					}
					peekSheet := ui.Box(c).Key("fpocket-peek-"+f.ID).
						Absolute().
						Top(24).
						Left(12).
						Right(12).
						Bottom(24).
						ZIndex(2).
						Radius(10).
						Background(sheetBg).
						Border(theme.BorderHairline, pal.RingHairline).
						Clip().
						IgnoreInput(true)

					if pal.Dark {
						peekSheet.Shadow(0, 2, 10, -2, ui.RGBA(0, 0, 0, 0.32))
					} else {
						peekSheet.Shadow(0, 2, 8, -2, ui.RGBA(15, 23, 42, 0.08))
					}

					peekSheet.Children(func() {
						if hasPeek {
							a.renderFolderPeekContent(c, pal, peekDoc)
						} else {
							// Serene minimal blank page inside empty folder
							ui.Column(c).Fill().Padding(11, 11).Gap(6).Children(func() {
								ui.Box(c).WidthPercent(48).Height(5).Radius(2.5).Background(pal.BgHover)
								ui.Box(c).WidthPercent(76).Height(3.5).Radius(2).Background(pal.BgHover.Alpha(0.65))
								ui.Box(c).WidthPercent(62).Height(3.5).Radius(2).Background(pal.BgHover.Alpha(0.5))
							})
						}
					})

					// Layer 3: Translucent frosted front pocket flap with smooth left ear notch + bottom-left title & count
					frontLayer := ui.Box(c).Key("fpocket-front-"+f.ID).
						Absolute().
						Left(0).
						Top(0).
						Right(0).
						Bottom(0).
						ZIndex(3).
						Column().
						Justify(ui.End).
						Padding(0, 14, 14, 14).
						Gap(2).
						IgnoreInput(true)

					frontFill := pal.FolderFront
					if hovered && !dropOver {
						if pal.Dark {
							frontFill = ui.RGBA(70, 70, 75, 0.85)
						} else {
							frontFill = ui.RGBA(248, 249, 251, 0.91)
						}
					}
					frontBorder := pal.FolderBorder
					var frontStrokeW float32 = theme.BorderHairline
					if dropOver || selected {
						frontBorder = pal.Primary
						frontStrokeW = 1.5
					}

					frontLayer.Draw(func(p *ui.Painter, r ui.Rect) {
						pocketPath := buildFolderFrontPocketPath(r)
						lipPath := buildFolderPocketLipPath(r)

						// Soft lift shadow separating frosted pocket from peeking sheet behind it
						creaseY := r.Y + r.H*0.46
						creaseRect := ui.Rect{X: r.X + 4, Y: creaseY, W: r.W - 8, H: r.H - (creaseY - r.Y)}
						if pal.Dark {
							p.Shadow(creaseRect, float32(theme.RadiusFolder), 0, -3, 12, -2, ui.RGBA(0, 0, 0, 0.28))
						} else {
							p.Shadow(creaseRect, float32(theme.RadiusFolder), 0, -2, 10, -2, ui.RGBA(15, 23, 42, 0.065))
						}

						// Semi-translucent frosted pocket body
						p.FillPath(pocketPath, frontFill)

						// Subtle vertical frosted-glass sheen gradient
						if pal.Dark {
							p.FillPathGradient(pocketPath, ui.LinearGradient{
								From:  ui.RGBA(255, 255, 255, 0.08),
								To:    ui.RGBA(0, 0, 0, 0.08),
								Angle: 180,
							})
						} else {
							p.FillPathGradient(pocketPath, ui.LinearGradient{
								From:  ui.RGBA(255, 255, 255, 0.36),
								To:    ui.RGBA(226, 230, 236, 0.14),
								Angle: 180,
							})
						}

						// Crisp specular highlight along top curved pocket fold
						lipHighlight := ui.RGBA(255, 255, 255, 0.62)
						if pal.Dark {
							lipHighlight = ui.RGBA(255, 255, 255, 0.14)
						}
						p.StrokePath(lipPath, 1.0, lipHighlight)

						// 0.5px quiet outer pocket border
						p.StrokePath(pocketPath, frontStrokeW, frontBorder)
					})

					frontLayer.Children(func() {
						ui.Text(c, f.Name).
							FontSize(13.5).
							FontWeight(600).
							TextColor(pal.Text).
							SingleLine()
						ui.Text(c, fmt.Sprintf("%d 项", totalItems)).
							FontSize(11.5).
							TextColor(pal.TextSecondary).
							SingleLine()
					})

					// Layer 4: Batch selection badge (top-left) OR hover "…" action menu (top-right)
					if batchMode {
						a.renderHomeSelectionBadge(c, pal, "fpocket-sel-"+f.ID, selected)
					} else if hovered || menuOpen {
						folderMenuItems := buildHomeFolderMenuItems()
						if chosen, interacted := a.renderCardHoverMoreMenu(
							c, pal,
							"home-folder-more-"+f.ID,
							itemKey,
							folderMenuItems,
						); interacted || chosen != "" {
							actionClicked = true
							if chosen != "" {
								a.handleHomeFolderMenuChoice(chosen, f)
							}
						}
					}
				})

				// Right-click context menu on folder card
				if !batchMode {
					if chosen := overlay.ContextMenu(c.Key("home-fpocket-ctx-"+f.ID), card, overlay.DropdownMenuProps{
						Items: buildHomeFolderMenuItems(),
					}); chosen != "" {
						actionClicked = true
						a.handleHomeFolderMenuChoice(chosen, f)
					}
				}

				if !actionClicked && card.Clicked() {
					if batchMode {
						hs.toggleSelected(itemKey)
					} else {
						a.selectedFolderID = f.ID
						a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: f.ID})
					}
				}
			})
		})
	})
}

func (a *App) renderFolderPeekContent(c *ui.Context, pal theme.Palette, doc state.DocItem) {
	if doc.Kind == state.DocKindWhiteboard {
		thumbSVG := a.homeWhiteboardThumbSVG(doc.ID, doc.ThumbnailSVG, pal.Dark)
		ui.Box(c).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
			step := float32(12)
			dot := pal.WhiteboardDot.Alpha(0.65)
			for y := r.Y + 8; y < r.Y+r.H-4; y += step {
				for x := r.X + 8; x < r.X+r.W-4; x += step {
					p.Fill(ui.Rect{X: x, Y: y, W: 1.2, H: 1.2}, dot, 1)
				}
			}
		}).Children(func() {
			ui.Column(c).Fill().Padding(9, 10).Gap(4).Children(func() {
				ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.PenTool()).FontSize(9.5).TextColor(pal.TextTertiary)
					ui.Text(c, doc.DisplayTitle()).FontSize(10.5).FontWeight(600).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()
				})
				if thumbSVG != nil {
					ui.Box(c).FillWidth().Height(66).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Image(c, thumbSVG).Fill().Fit(ui.Contain)
					})
				}
			})
		})
		return
	}

	preview := a.getOrLoadNotePreview(doc.ID, doc.UpdatedAt)
	ui.Column(c).Fill().Padding(10, 11).Gap(3.5).Children(func() {
		ui.Text(c, doc.DisplayTitle()).
			FontSize(11).
			FontWeight(600).
			TextColor(pal.Text).
			SingleLine()

		if preview != nil && len(preview.Blocks) > 0 {
			a.renderMiniatureBlocks(c, pal, "peek-"+doc.ID, preview.Blocks, 4, true)
		} else {
			lines := splitExcerptLines(doc.Excerpt, 4)
			for idx, ln := range lines {
				ui.Text(c, ln).Key(fmt.Sprintf("peek-ex-%s-%d", doc.ID, idx)).
					FontSize(8.5).
					LineHeight(1.42).
					TextColor(pal.TextSecondary)
			}
		}
	})
}

// homeWhiteboardThumbSVG adapts Quiet.md light pastel fill tints for Dark cards before
// delegating to App.parsedWhiteboardThumbSVG so whiteboard thumbnails stay calm and balanced.
func (a *App) homeWhiteboardThumbSVG(wbID, rawSVG string, dark bool) *ui.SVG {
	src := rawSVG
	if dark && strings.TrimSpace(src) != "" {
		src = strings.NewReplacer(
			"#edf3ff", "#1e2c44",
			"#EDF3FF", "#1e2c44",
			"#eaf7f0", "#1c3328",
			"#EAF7F0", "#1c3328",
			"#fcf4e3", "#382f1e",
			"#FCF4E3", "#382f1e",
			"#fcecef", "#3a2229",
			"#FCECEF", "#3a2229",
			"#f3effd", "#2c233f",
			"#F3EFFD", "#2c233f",
		).Replace(src)
	}
	return a.parsedWhiteboardThumbSVG(wbID, src, dark)
}

// renderNoteMiniatureCard renders a Quiet.md 5:6 miniature live preview paper card
// with zero bottom clutter (no tags, timestamp, path, or star badge) and a hover-only
// circular "…" menu button at top-right.
func (a *App) renderNoteMiniatureCard(
	c *ui.Context,
	pal theme.Palette,
	doc state.DocItem,
	cardW, cardH float32,
) {
	hs := a.homeUI()
	itemKey := doc.ManualOrderKey()
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	title := doc.DisplayTitle()

	preview := a.getOrLoadNotePreview(doc.ID, doc.UpdatedAt)

	card := ui.Box(c).Key("home-note-card-"+doc.ID).
		Width(cardW).
		Height(cardH).
		Radius(theme.RadiusFolder).
		Background(pal.BgCard).
		Border(theme.BorderHairline, pal.RingHairline).
		Clip().
		Cursor(ui.CursorPointer)

	hovered := card.Hovered()
	menuOpen := hs.openCardMenuKey == itemKey

	cardBg := pal.BgCard
	if hovered {
		cardBg = pal.BgCardHover
		card.Background(cardBg)
	}
	if selected {
		card.Border(1.5, pal.Primary)
	} else if hovered {
		card.Border(theme.BorderHairline, pal.BorderStrong)
	}
	pal.ApplyCardShadow(card)

	if !batchMode {
		card.Drag(state.DragNotePayload{
			NoteID:     doc.ID,
			Title:      title,
			FolderPath: doc.FolderPath,
			Excerpt:    doc.Excerpt,
		})
	}

	// Smooth bottom fade-out gradient so long miniature pages taper gently without harsh clipping.
	fadeBg := cardBg
	card.DrawOver(func(p *ui.Painter, r ui.Rect) {
		fadeH := float32(28)
		if r.H <= fadeH {
			return
		}
		fadeRect := ui.Rect{X: r.X + 0.5, Y: r.Y + r.H - fadeH, W: r.W - 1, H: fadeH}
		p.FillGradient(fadeRect, ui.LinearGradient{
			From:  fadeBg.Alpha(0),
			To:    fadeBg,
			Angle: 180,
		}, 0)
	})

	var actionClicked bool

	card.Children(func() {
		// Inner miniature typography page
		ui.Column(c).Key("home-note-page-"+doc.ID).
			Fill().
			Padding(15, 14, 14, 14).
			Gap(5).
			Clip().
			Children(func() {
				// Bold document title (14px); indent cleanly past top-left selection checkbox in batch mode
				titleRow := ui.Row(c).FillWidth().AlignItems(ui.Start)
				if batchMode {
					titleRow.Padding(0, 0, 0, 24)
				}
				titleRow.Children(func() {
					ui.Text(c, truncateRunes(title, 34)).
						FontSize(14).
						FontWeight(600).
						LineHeight(1.32).
						TextColor(pal.Text).
						Grow(1).
						Shrink(1)
				})

				// Optional cover / first image miniature thumbnail when not already shown inline by blocks
				coverHash := strings.TrimSpace(doc.CoverBlobHash)
				if preview != nil && strings.TrimSpace(preview.CoverBlobHash) != "" {
					coverHash = strings.TrimSpace(preview.CoverBlobHash)
				}
				blocksHaveImage := false
				if preview != nil {
					for _, b := range preview.Blocks {
						if b.Kind == miniImage {
							blocksHaveImage = true
							break
						}
					}
				}
				if coverHash != "" && !blocksHaveImage {
					a.renderMiniImageBox(c, pal, "note-cov-"+doc.ID, coverHash, 56)
				}

				// Upgraded structured ContentJSON miniature blocks or graceful first-frame Excerpt fallback
				if preview != nil && len(preview.Blocks) > 0 {
					a.renderMiniatureBlocks(c, pal, "note-blk-"+doc.ID, preview.Blocks, 8, false)
				} else {
					lines := splitExcerptLines(doc.Excerpt, 9)
					if len(lines) == 0 {
						ui.Text(c, "空白文档").
							FontSize(9.5).
							TextColor(pal.TextFaint)
					} else {
						for idx, ln := range lines {
							ui.Text(c, ln).Key(fmt.Sprintf("note-ex-%s-%d", doc.ID, idx)).
								FontSize(9.5).
								LineHeight(1.48).
								TextColor(pal.TextSecondary)
						}
					}
				}
			})

		// Top-left selection checkbox in batch mode, OR hover-only top-right circular "…" button
		if batchMode {
			a.renderHomeSelectionBadge(c, pal, "note-sel-"+doc.ID, selected)
		} else if hovered || menuOpen {
			docMenuItems := buildHomeDocMenuItems(doc)
			if chosen, interacted := a.renderCardHoverMoreMenu(
				c, pal,
				"home-note-more-"+doc.ID,
				itemKey,
				docMenuItems,
			); interacted || chosen != "" {
				actionClicked = true
				if chosen != "" {
					a.handleHomeDocMenuChoice(chosen, doc)
				}
			}
		}
	})

	// Right-click context menu on note card
	if !batchMode {
		if chosen := overlay.ContextMenu(c.Key("home-note-ctx-"+doc.ID), card, overlay.DropdownMenuProps{
			Items: buildHomeDocMenuItems(doc),
		}); chosen != "" {
			actionClicked = true
			a.handleHomeDocMenuChoice(chosen, doc)
		}
	}

	if !actionClicked && card.Clicked() {
		if batchMode {
			hs.toggleSelected(itemKey)
		} else {
			a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: doc.ID})
		}
	}
}

// renderWhiteboardMiniatureCard renders a Quiet.md 5:6 miniature whiteboard preview card
// with a subtle dot grid, centered Light/Dark-adaptive SVG vector thumbnail, clean top-left
// title + faint PenTool micro-icon, zero bottom metadata noise, and hover-only "…" menu.
func (a *App) renderWhiteboardMiniatureCard(
	c *ui.Context,
	pal theme.Palette,
	doc state.DocItem,
	cardW, cardH float32,
) {
	hs := a.homeUI()
	itemKey := doc.ManualOrderKey()
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	title := doc.DisplayTitle()
	thumbSVG := a.homeWhiteboardThumbSVG(doc.ID, doc.ThumbnailSVG, pal.Dark)

	card := ui.Box(c).Key("home-wb-mini-card-"+doc.ID).
		Width(cardW).
		Height(cardH).
		Radius(theme.RadiusFolder).
		Background(pal.BgCard).
		Border(theme.BorderHairline, pal.RingHairline).
		Clip().
		Cursor(ui.CursorPointer)

	hovered := card.Hovered()
	menuOpen := hs.openCardMenuKey == itemKey

	if hovered {
		card.Background(pal.BgCardHover)
	}
	if selected {
		card.Border(1.5, pal.Primary)
	} else if hovered {
		card.Border(theme.BorderHairline, pal.BorderStrong)
	}
	pal.ApplyCardShadow(card)

	if !batchMode {
		card.Drag(state.DragWhiteboardPayload{
			WhiteboardID: doc.ID,
			Title:        title,
			FolderPath:   doc.FolderPath,
		})
	}

	// Subtle dot-grid pattern across the miniature whiteboard paper
	card.Draw(func(p *ui.Painter, r ui.Rect) {
		step := float32(14)
		dot := pal.WhiteboardDot.Alpha(0.70)
		for y := r.Y + 12; y < r.Y+r.H-8; y += step {
			for x := r.X + 12; x < r.X+r.W-8; x += step {
				p.Fill(ui.Rect{X: x, Y: y, W: 1.25, H: 1.25}, dot, 1)
			}
		}
	})

	var actionClicked bool

	card.Children(func() {
		ui.Column(c).Key("home-wb-page-"+doc.ID).
			Fill().
			Padding(14, 14, 14, 14).
			Gap(8).
			Children(func() {
				// Top-left clean title with faint whiteboard micro-icon (indents past checkbox in batch mode)
				wbTitleRow := ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center)
				if batchMode {
					wbTitleRow.Padding(0, 0, 0, 24)
				}
				wbTitleRow.Children(func() {
					ui.Icon(c, lucide.PenTool()).FontSize(11.5).TextColor(pal.TextTertiary)
					ui.Text(c, title).
						FontSize(13.5).
						FontWeight(600).
						TextColor(pal.Text).
						Grow(1).
						Shrink(1).
						SingleLine()
				})

				// Centered Light/Dark-adaptive vector thumbnail preview
				ui.Box(c).FillWidth().Grow(1).Shrink(1).MinHeight(0).
					AlignItems(ui.Center).Justify(ui.Center).Clip().Children(func() {
					if thumbSVG != nil {
						ui.Image(c, thumbSVG).Fill().Fit(ui.Contain)
					} else {
						// Quiet geometric sketch hint for an empty whiteboard (no text clutter)
						ui.Box(c).Size(64, 44).Radius(8).
							Border(0.75, pal.Border).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Children(func() {
								ui.Icon(c, lucide.PenTool()).FontSize(16).TextColor(pal.TextFaint)
							})
					}
				})
			})

		if batchMode {
			a.renderHomeSelectionBadge(c, pal, "wb-sel-"+doc.ID, selected)
		} else if hovered || menuOpen {
			docMenuItems := buildHomeDocMenuItems(doc)
			if chosen, interacted := a.renderCardHoverMoreMenu(
				c, pal,
				"home-wb-more-"+doc.ID,
				itemKey,
				docMenuItems,
			); interacted || chosen != "" {
				actionClicked = true
				if chosen != "" {
					a.handleHomeDocMenuChoice(chosen, doc)
				}
			}
		}
	})

	if !batchMode {
		if chosen := overlay.ContextMenu(c.Key("home-wb-mini-ctx-"+doc.ID), card, overlay.DropdownMenuProps{
			Items: buildHomeDocMenuItems(doc),
		}); chosen != "" {
			actionClicked = true
			a.handleHomeDocMenuChoice(chosen, doc)
		}
	}

	if !actionClicked && card.Clicked() {
		if batchMode {
			hs.toggleSelected(itemKey)
		} else {
			a.syncWhiteboardHeader(doc.ID)
			a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: doc.ID})
		}
	}
}

// renderMiniatureBlocks renders up to maxBlocks lightweight scaled-down Quiet blocks
// inside a 5:6 note card or folder peeking sheet.
func (a *App) renderMiniatureBlocks(
	c *ui.Context,
	pal theme.Palette,
	keyPrefix string,
	blocks []miniBlock,
	maxBlocks int,
	compact bool,
) {
	bodySize := float32(9.5)
	headingSize := float32(10.5)
	if compact {
		bodySize = 8.5
		headingSize = 9.5
	}

	shown := 0
	for i, b := range blocks {
		if shown >= maxBlocks {
			break
		}
		k := fmt.Sprintf("%s-%d", keyPrefix, i)
		switch b.Kind {
		case miniHeading:
			fs := headingSize
			if b.Level >= 3 {
				fs = bodySize + 0.5
			}
			ui.Text(c, b.Text).Key(k).
				FontSize(fs).
				FontWeight(600).
				LineHeight(1.32).
				TextColor(pal.Text.Alpha(0.90)).
				SingleLine()
			shown++

		case miniParagraph:
			txt := b.Text
			if compact {
				txt = truncateRunes(txt, 82)
			}
			ui.Text(c, txt).Key(k).
				FontSize(bodySize).
				LineHeight(1.46).
				TextColor(pal.TextSecondary)
			shown++

		case miniBullet:
			ui.Row(c).Key(k).FillWidth().Gap(4.5).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(3, 3).Radius(1.5).Background(pal.TextTertiary).Shrink(0)
				ui.Text(c, b.Text).FontSize(bodySize - 0.5).LineHeight(1.38).TextColor(pal.TextSecondary).Grow(1).Shrink(1).SingleLine()
			})
			shown++

		case miniTask:
			ui.Row(c).Key(k).FillWidth().Gap(4.5).AlignItems(ui.Center).Children(func() {
				box := ui.Box(c).Size(7.5, 7.5).Radius(2).Shrink(0)
				if b.Checked {
					box.Background(pal.Primary)
				} else {
					box.Border(0.75, pal.TextTertiary)
				}
				txtColor := pal.TextSecondary
				if b.Checked {
					txtColor = pal.TextTertiary
				}
				ui.Text(c, b.Text).FontSize(bodySize - 0.5).LineHeight(1.38).TextColor(txtColor).Grow(1).Shrink(1).SingleLine()
			})
			shown++

		case miniQuote:
			ui.Row(c).Key(k).FillWidth().Gap(6).AlignItems(ui.Stretch).Padding(1, 0).Children(func() {
				ui.Box(c).Width(2).Radius(1).Background(pal.BorderStrong).Shrink(0)
				ui.Text(c, b.Text).FontSize(bodySize - 0.5).LineHeight(1.4).TextColor(pal.TextTertiary).Grow(1).Shrink(1).SingleLine()
			})
			shown++

		case miniCallout:
			tone := pal.CalloutTone(b.Variant)
			ui.Row(c).Key(k).FillWidth().Padding(4, 6).Gap(5).Radius(5).
				Background(tone.Bg).Border(theme.BorderHairline, tone.Border).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(2.5, 10).Radius(1.25).Background(tone.Accent).Shrink(0)
				ui.Text(c, b.Text).FontSize(bodySize - 0.5).LineHeight(1.35).TextColor(pal.TextSecondary).Grow(1).Shrink(1).SingleLine()
			})
			shown++

		case miniCode:
			ui.Column(c).Key(k).FillWidth().Padding(4, 6).Radius(5).
				Background(pal.BgCode).Border(theme.BorderHairline, pal.BorderCode).Children(func() {
				ui.Text(c, b.Text).FontSize(8).LineHeight(1.35).TextColor(pal.TextSecondary).SingleLine()
			})
			shown++

		case miniTable:
			if compact {
				continue
			}
			rows := max(b.TableRows, 2)
			cols := max(b.TableCols, 2)
			tableH := float32(rows)*12 + 2
			cells := b.TableCells
			ui.Box(c).Key(k).FillWidth().Height(tableH).Radius(4).Clip().
				Draw(func(p *ui.Painter, r ui.Rect) {
					rowH := r.H / float32(rows)
					colW := r.W / float32(cols)
					// Header tint
					p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: rowH}, pal.BgHover, 0)
					// Outer wireframe border
					p.Stroke(r, pal.Border, 4, theme.BorderHairline)
					// Horizontal rules
					for ri := 1; ri < rows; ri++ {
						y := r.Y + float32(ri)*rowH
						p.Line(r.X, y, r.X+r.W, y, theme.BorderHairline, pal.DividerHairline)
					}
					// Vertical rules
					for ci := 1; ci < cols; ci++ {
						x := r.X + float32(ci)*colW
						p.Line(x, r.Y, x, r.Y+r.H, theme.BorderHairline, pal.DividerHairline)
					}
					// Tiny preview text in cells
					for ri := 0; ri < rows && ri < len(cells); ri++ {
						for ci := 0; ci < cols && ci < len(cells[ri]); ci++ {
							val := strings.TrimSpace(cells[ri][ci])
							if val == "" {
								continue
							}
							col := pal.TextTertiary
							if ri == 0 {
								col = pal.TextSecondary
							}
							p.Text(r.X+float32(ci)*colW+4, r.Y+float32(ri)*rowH+2, val, 7.5, col)
						}
					}
				})
			shown++

		case miniImage:
			if compact {
				continue
			}
			a.renderMiniImageBox(c, pal, k, b.BlobHash, 54)
			shown++

		case miniMath:
			ui.Row(c).Key(k).FillWidth().Padding(3, 6).Radius(4).
				Background(pal.BgSubtle).Justify(ui.Center).Children(func() {
				ui.Text(c, b.Text).FontSize(8.5).TextColor(pal.TextSecondary).SingleLine()
			})
			shown++

		case miniWhiteboard:
			ui.Row(c).Key(k).FillWidth().Padding(4, 6).Gap(4).Radius(5).
				Background(pal.WhiteboardBg).Border(theme.BorderHairline, pal.RingHairline).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.PenTool()).FontSize(9).TextColor(pal.TextTertiary)
				ui.Text(c, b.Text).FontSize(8.5).TextColor(pal.TextSecondary).SingleLine()
			})
			shown++

		case miniDivider:
			ui.Box(c).Key(k).FillWidth().Height(theme.BorderHairline).MarginY(2).Background(pal.DividerHairline)
			shown++
		}
	}
}

func (a *App) renderMiniImageBox(c *ui.Context, pal theme.Palette, key, blobHash string, h float32) {
	bmp := a.st.GetBlobBitmap(blobHash, 320)
	box := ui.Box(c).Key(key).
		FillWidth().
		Height(h).
		Radius(6).
		Background(pal.BgSubtle).
		Border(theme.BorderHairline, pal.RingHairline).
		Clip()
	box.Children(func() {
		if bmp != nil {
			ui.Image(c, bmp).Fill().Fit(ui.Cover)
		} else {
			ui.Row(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Icon(c, lucide.FileText()).FontSize(12).TextColor(pal.TextFaint)
			})
		}
	})
}

// --- Shared Hover "…" Menu, Selection Checkbox, and List View Rows ---

func (a *App) renderHomeSelectionBadge(c *ui.Context, pal theme.Palette, key string, selected bool) {
	badge := ui.Box(c).Key(key).
		Absolute().
		Top(13).
		Left(12).
		ZIndex(5).
		Size(18, 18).
		Radius(5).
		AlignItems(ui.Center).
		Justify(ui.Center).
		IgnoreInput(true)

	if selected {
		badge.Background(pal.Primary).Border(1, pal.Primary)
		badge.Children(func() {
			ui.Icon(c, lucide.Check()).FontSize(12).TextColor(pal.PrimaryForeground)
		})
	} else {
		bg := pal.BgPaper.Alpha(0.92)
		if pal.Dark {
			bg = pal.BgElevated.Alpha(0.92)
		}
		badge.Background(bg).Border(1, pal.BorderStrong)
	}
}

func (a *App) renderCardHoverMoreMenu(
	c *ui.Context,
	pal theme.Palette,
	key string,
	itemKey string,
	items []overlay.MenuItem,
) (chosen string, interacted bool) {
	hs := a.homeUI()
	open := hs.openCardMenuKey == itemKey
	wasOpen := open
	var triggerHit bool

	ui.Box(c).Key(key+"-wrap").
		Absolute().
		Top(9).
		Right(9).
		ZIndex(6).
		Children(func() {
			chosen = overlay.DropdownMenu(c.Key(key), &open, overlay.DropdownMenuProps{
				Items: items,
			}, func(t ui.Element) {
				bg := pal.BgPaper.Alpha(0.92)
				if pal.Dark {
					bg = pal.BgElevated.Alpha(0.92)
				}
				t.Label("更多操作").
					Size(24, 24).
					Radius(12).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Background(bg).
					Border(theme.BorderHairline, pal.RingHairline).
					Cursor(ui.CursorPointer)
				if open || t.Hovered() {
					t.Background(pal.BgHover)
					if pal.Dark {
						t.Background(pal.BgPillActive)
					} else {
						t.Background(pal.BgPaper)
					}
					t.Border(theme.BorderHairline, pal.BorderStrong)
				}
				t.Children(func() {
					ui.Icon(c, lucide.Ellipsis()).FontSize(13).TextColor(pal.TextSecondary)
				})
				if t.Clicked() || t.Pressed() || t.Hovered() {
					triggerHit = true
				}
			})
		})

	if open {
		hs.openCardMenuKey = itemKey
	} else if wasOpen && hs.openCardMenuKey == itemKey {
		hs.openCardMenuKey = ""
	}
	interacted = triggerHit || open != wasOpen || chosen != ""
	return chosen, interacted
}

func buildHomeFolderMenuItems() []overlay.MenuItem {
	return []overlay.MenuItem{
		{Key: "rename", Label: "重命名", Icon: lucide.Pencil()},
		{Key: "new_note", Label: "新建子笔记", Icon: lucide.FilePlus()},
		{Key: "new_wb", Label: "新建子白板", Icon: lucide.PenTool()},
		{Divider: true},
		{Key: "delete", Label: "删除目录", Icon: lucide.Trash2(), Danger: true},
	}
}

func buildHomeDocMenuItems(doc state.DocItem) []overlay.MenuItem {
	pinLabel := "收藏"
	if doc.Pinned {
		pinLabel = "取消收藏"
	}
	return []overlay.MenuItem{
		{Key: "pin", Label: pinLabel, Icon: lucide.Star()},
		{Key: "rename", Label: "重命名", Icon: lucide.Pencil()},
		{Key: "move", Label: "移动到目录", Icon: lucide.FolderInput()},
		{Divider: true},
		{Key: "delete", Label: "移入回收站", Icon: lucide.Trash2(), Danger: true},
	}
}

func (a *App) handleHomeFolderMenuChoice(choice string, f noteops.FolderInfo) {
	switch choice {
	case "rename":
		a.openHomeRenameModal("folder", f.ID, f.Name)
	case "new_note":
		id := f.ID
		a.createNoteInFolderAndOpen(&id)
	case "new_wb":
		id := f.ID
		a.createWhiteboardInFolderAndOpen(&id)
	case "delete":
		a.homeDeleteFolderToTrash(f.ID)
	}
}

func (a *App) handleHomeDocMenuChoice(choice string, doc state.DocItem) {
	switch choice {
	case "pin":
		if doc.Kind == state.DocKindWhiteboard {
			a.toggleWhiteboardPin(doc.ID, doc.Pinned)
		} else {
			a.toggleNotePin(doc.ID, doc.Pinned)
		}
	case "rename":
		if doc.Kind == state.DocKindWhiteboard {
			a.openHomeRenameModal("wb", doc.ID, doc.DisplayTitle())
		} else {
			a.openHomeRenameModal("note", doc.ID, doc.DisplayTitle())
		}
	case "move":
		a.openMoveDocModal(doc.Kind, doc.ID)
	case "delete":
		a.homeDeleteDocToTrash(doc)
	}
}

// --- Clean macOS Finder / Quiet.md List View ---

func (a *App) renderHomeListView(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	items []homeGalleryItem,
) {
	var folders []homeGalleryItem
	var docs []homeGalleryItem
	for _, it := range items {
		if it.Kind == homeItemFolder {
			folders = append(folders, it)
		} else {
			docs = append(docs, it)
		}
	}

	ui.Column(c).Key("home-list-view").FillWidth().Gap(16).Children(func() {
		if len(folders) > 0 {
			ui.Column(c).Key("home-list-folders-group").FillWidth().Gap(6).Children(func() {
				if len(docs) > 0 {
					ui.Text(c, fmt.Sprintf("文件夹 · %d", len(folders))).
						FontSize(11.5).
						FontWeight(500).
						TextColor(pal.TextTertiary).
						Padding(0, 4)
				}
				panel := ui.Column(c).FillWidth().
					Radius(theme.RadiusCard).
					Background(pal.BgCard).
					Border(theme.BorderHairline, pal.RingHairline).
					Clip()
				panel.Children(func() {
					for i, it := range folders {
						if i > 0 {
							ui.Box(c).FillWidth().Height(theme.BorderHairline).Margin(0, 14).Background(pal.DividerHairline)
						}
						a.renderHomeListFolderRow(c, pal, snap, it.Folder)
					}
				})
			})
		}

		if len(docs) > 0 {
			ui.Column(c).Key("home-list-docs-group").FillWidth().Gap(6).Children(func() {
				if len(folders) > 0 {
					ui.Text(c, fmt.Sprintf("文档 · %d", len(docs))).
						FontSize(11.5).
						FontWeight(500).
						TextColor(pal.TextTertiary).
						Padding(0, 4)
				}
				panel := ui.Column(c).FillWidth().
					Radius(theme.RadiusCard).
					Background(pal.BgCard).
					Border(theme.BorderHairline, pal.RingHairline).
					Clip()
				panel.Children(func() {
					for i, it := range docs {
						if i > 0 {
							ui.Box(c).FillWidth().Height(theme.BorderHairline).Margin(0, 14).Background(pal.DividerHairline)
						}
						a.renderHomeListDocRow(c, pal, it.Doc)
					}
				})
			})
		}
	})
}

func (a *App) renderHomeListFolderRow(
	c *ui.Context,
	pal theme.Palette,
	snap state.WorkspaceSnapshot,
	node *folderTreeNode,
) {
	f := node.Info
	hs := a.homeUI()
	itemKey := state.FolderManualOrderKey(f.ID)
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	totalItems := state.FolderItemCount(snap, f.ID)

	noteDrop := ui.Box(c).Key("home-lrow-f-" + f.ID).FillWidth()
	dropOver := false
	if p, ok := ui.DragOver[state.DragNotePayload](noteDrop); ok && p.NoteID != "" {
		dropOver = true
	}
	if p, ok := ui.Drop[state.DragNotePayload](noteDrop); ok && p.NoteID != "" {
		id := f.ID
		a.moveNoteToFolder(p.NoteID, &id)
	}

	noteDrop.Children(func() {
		wbDrop := ui.Box(c).Key("home-lrow-fw-" + f.ID).FillWidth()
		if p, ok := ui.DragOver[state.DragWhiteboardPayload](wbDrop); ok && p.WhiteboardID != "" {
			dropOver = true
		}
		if p, ok := ui.Drop[state.DragWhiteboardPayload](wbDrop); ok && p.WhiteboardID != "" {
			id := f.ID
			a.moveWhiteboardToFolder(p.WhiteboardID, &id)
		}

		wbDrop.Children(func() {
			row := ui.Row(c).Key("home-list-folder-"+f.ID).
				FillWidth().
				Height(44).
				Padding(0, 14).
				Gap(10).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)

			hovered := row.Hovered()
			menuOpen := hs.openCardMenuKey == itemKey

			switch {
			case dropOver:
				row.Background(pal.PrimarySoft)
			case selected:
				row.Background(pal.PrimarySoft.Alpha(0.75))
			case hovered:
				row.Background(pal.BgHover)
			}

			if !batchMode {
				row.Drag(state.DragFolderPayload{FolderID: f.ID, Name: f.Name})
			}

			var actionClicked bool

			row.Children(func() {
				if batchMode {
					a.renderHomeListCheckbox(c, pal, selected)
				}
				ui.Icon(c, lucide.Folder()).FontSize(15).TextColor(pal.TextSecondary)
				ui.Text(c, f.Name).
					FontSize(13.5).
					FontWeight(500).
					TextColor(pal.Text).
					Grow(1).
					Shrink(1).
					SingleLine()

				ui.Text(c, fmt.Sprintf("%d 项", totalItems)).
					FontSize(12).
					TextColor(pal.TextTertiary).
					SingleLine()

				if !batchMode {
					if hovered || menuOpen {
						if chosen, interacted := a.renderListRowMoreMenu(
							c, pal,
							"home-lrow-fmore-"+f.ID,
							itemKey,
							buildHomeFolderMenuItems(),
						); interacted || chosen != "" {
							actionClicked = true
							if chosen != "" {
								a.handleHomeFolderMenuChoice(chosen, f)
							}
						}
					} else {
						ui.Box(c).Size(24, 24).Shrink(0)
					}
				}
			})

			if !batchMode {
				if chosen := overlay.ContextMenu(c.Key("home-lrow-fctx-"+f.ID), row, overlay.DropdownMenuProps{
					Items: buildHomeFolderMenuItems(),
				}); chosen != "" {
					actionClicked = true
					a.handleHomeFolderMenuChoice(chosen, f)
				}
			}

			if !actionClicked && row.Clicked() {
				if batchMode {
					hs.toggleSelected(itemKey)
				} else {
					a.selectedFolderID = f.ID
					a.NavigateTo(state.NavTarget{Kind: state.NavFolder, ID: f.ID})
				}
			}
		})
	})
}

func (a *App) renderHomeListDocRow(
	c *ui.Context,
	pal theme.Palette,
	doc state.DocItem,
) {
	hs := a.homeUI()
	itemKey := doc.ManualOrderKey()
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	title := doc.DisplayTitle()

	row := ui.Row(c).Key("home-list-doc-"+string(doc.Kind)+"-"+doc.ID).
		FillWidth().
		Height(44).
		Padding(0, 14).
		Gap(10).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)

	hovered := row.Hovered()
	menuOpen := hs.openCardMenuKey == itemKey

	if selected {
		row.Background(pal.PrimarySoft.Alpha(0.75))
	} else if hovered {
		row.Background(pal.BgHover)
	}

	if !batchMode {
		if doc.Kind == state.DocKindWhiteboard {
			row.Drag(state.DragWhiteboardPayload{
				WhiteboardID: doc.ID,
				Title:        title,
				FolderPath:   doc.FolderPath,
			})
		} else {
			row.Drag(state.DragNotePayload{
				NoteID:     doc.ID,
				Title:      title,
				FolderPath: doc.FolderPath,
				Excerpt:    doc.Excerpt,
			})
		}
	}

	var actionClicked bool

	row.Children(func() {
		if batchMode {
			a.renderHomeListCheckbox(c, pal, selected)
		}
		ui.Icon(c, docKindIcon(doc.Kind)).FontSize(14.5).TextColor(pal.TextSecondary)

		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).
				FontSize(13.5).
				FontWeight(500).
				TextColor(pal.Text).
				Shrink(0).
				SingleLine()

			if doc.Kind == state.DocKindNote {
				if lines := splitExcerptLines(doc.Excerpt, 1); len(lines) > 0 {
					ui.Text(c, truncateRunes(lines[0], 48)).
						FontSize(12).
						TextColor(pal.TextTertiary).
						Grow(1).
						Shrink(1).
						SingleLine()
				}
			}
		})

		if ts := formatRelativeTime(doc.UpdatedAt); ts != "" {
			ui.Text(c, ts).
				FontSize(11.5).
				TextColor(pal.TextTertiary).
				Shrink(0).
				SingleLine()
		}

		if !batchMode {
			if hovered || menuOpen {
				if chosen, interacted := a.renderListRowMoreMenu(
					c, pal,
					"home-lrow-dmore-"+string(doc.Kind)+"-"+doc.ID,
					itemKey,
					buildHomeDocMenuItems(doc),
				); interacted || chosen != "" {
					actionClicked = true
					if chosen != "" {
						a.handleHomeDocMenuChoice(chosen, doc)
					}
				}
			} else {
				ui.Box(c).Size(24, 24).Shrink(0)
			}
		}
	})

	if !batchMode {
		if chosen := overlay.ContextMenu(c.Key("home-lrow-dctx-"+string(doc.Kind)+"-"+doc.ID), row, overlay.DropdownMenuProps{
			Items: buildHomeDocMenuItems(doc),
		}); chosen != "" {
			actionClicked = true
			a.handleHomeDocMenuChoice(chosen, doc)
		}
	}

	if !actionClicked && row.Clicked() {
		if batchMode {
			hs.toggleSelected(itemKey)
		} else if doc.Kind == state.DocKindWhiteboard {
			a.syncWhiteboardHeader(doc.ID)
			a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: doc.ID})
		} else {
			a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: doc.ID})
		}
	}
}

func (a *App) renderHomeListCheckbox(c *ui.Context, pal theme.Palette, selected bool) {
	box := ui.Box(c).
		Size(17, 17).
		Radius(4.5).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0)
	if selected {
		box.Background(pal.Primary).Border(1, pal.Primary)
		box.Children(func() {
			ui.Icon(c, lucide.Check()).FontSize(11).TextColor(pal.PrimaryForeground)
		})
	} else {
		box.Background(pal.BgPaper).Border(1, pal.BorderStrong)
	}
}

func (a *App) renderListRowMoreMenu(
	c *ui.Context,
	pal theme.Palette,
	key string,
	itemKey string,
	items []overlay.MenuItem,
) (chosen string, interacted bool) {
	hs := a.homeUI()
	open := hs.openCardMenuKey == itemKey
	wasOpen := open
	var triggerHit bool

	chosen = overlay.DropdownMenu(c.Key(key), &open, overlay.DropdownMenuProps{
		Items: items,
	}, func(t ui.Element) {
		t.Label("更多操作").
			Size(24, 24).
			Radius(6).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Cursor(ui.CursorPointer)
		if open || t.Hovered() {
			t.Background(pal.BgActive)
		}
		t.Children(func() {
			ui.Icon(c, lucide.Ellipsis()).FontSize(13.5).TextColor(pal.TextSecondary)
		})
		if t.Clicked() || t.Pressed() || t.Hovered() {
			triggerHit = true
		}
	})

	if open {
		hs.openCardMenuKey = itemKey
	} else if wasOpen && hs.openCardMenuKey == itemKey {
		hs.openCardMenuKey = ""
	}
	interacted = triggerHit || open != wasOpen || chosen != ""
	return chosen, interacted
}
