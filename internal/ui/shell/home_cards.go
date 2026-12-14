package shell

import (
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/renderers"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/ui/whiteboard"
)

// --- Miniature Note Preview AST (TipTap ContentJSON -> Mote Card Blocks) ---

type miniBlockKind uint8

const (
	miniHeading miniBlockKind = iota
	miniParagraph
	miniBullet
	miniOrdered
	miniTask
	miniQuote
	miniCallout
	miniCode
	miniMermaid
	miniTable
	miniImage
	miniDivider
	miniMath
	miniWhiteboard
	miniAttachment
	miniCollection
	miniHTML
)

type miniMarkBits uint8

const (
	miniMarkBold miniMarkBits = 1 << iota
	miniMarkItalic
	miniMarkStrike
	miniMarkUnderline
	miniMarkCode
	miniMarkLink
	miniMarkNoteLink
)

type miniInlineSeg struct {
	Text        string // plain text when !IsMath; trimmed LaTeX when IsMath
	IsMath      bool
	Marks       miniMarkBits
	TextColor   string
	HighlightBg string
}

type miniBlock struct {
	Kind       miniBlockKind
	Level      int
	Text       string
	Inlines    []miniInlineSeg // populated when the block contains inline math or rich inline marks
	Variant    string
	Checked    bool
	BlobHash   string
	HTMLHash   [32]byte
	TableRows  int
	TableCols  int
	TableCells [][]string
}

type notePreviewEntry struct {
	UpdatedAt     int64
	CoverBlobHash string
	Blocks        []miniBlock
}

type homePreviewLRUItem struct {
	key   string
	bytes int64
}

type homePreviewFailEntry struct {
	updatedAt int64
	retryAt   time.Time
}

type wbThumbEntry struct {
	UpdatedAt int64
	RawSVG    string
}

func (hs *homeViewState) folderFx(id string) *folderSpringFx {
	if hs.folderSprings == nil {
		hs.folderSprings = make(map[string]*folderSpringFx)
	}
	fx, ok := hs.folderSprings[id]
	if !ok {
		fx = newFolderSpringFx()
		hs.folderSprings[id] = fx
	}
	return fx
}

// --- 3A. 5:6 Live Miniature Content Preview Note Card ---

func (a *App) renderHomeNoteCard(c *ui.Context, doc state.DocItem, cardW, cardH float32) {
	hs := a.homeState()
	itemKey := doc.ManualOrderKey()
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	title := doc.DisplayTitle()

	preview := a.getOrLoadHomeNotePreview(doc.ID, doc.UpdatedAt)

	cardR := design.SurfaceRadiusCard()
	card := ui.Box(c.Key("home-note-card-"+doc.ID)).
		Role(ui.RoleListItem).
		Label(title).
		Width(cardW).
		Height(cardH).
		Clip().
		TransformOrigin(0.5, 0.5).
		Cursor(ui.CursorPointer).
		Transition(design.WithMotion(c, design.TransitionCardHover()))

	hovered := card.Hovered()
	menuOpen := hs.cardMenuOpen && hs.cardMenuKey == itemKey
	if hovered {
		hs.hoveredCardKey = itemKey
	} else if hs.hoveredCardKey == itemKey {
		hs.hoveredCardKey = ""
	}

	kbFocused := hs.kbNavActive && hs.kbFocusKey == itemKey
	if kbFocused && hs.kbScrollToFocus {
		design.ScrollMenuRowIntoView(c, card, true)
		hs.kbScrollToFocus = false
	}
	design.ApplyGlassCardState(c, card, cardR, selected || kbFocused, hovered || menuOpen)
	liftTarget := float32(0)
	if !selected && (hovered || menuOpen) {
		liftTarget = -2.5
	}
	liftY := liftTarget
	if !c.Preferences().ReduceMotion && !c.Instant() {
		liftY = card.AnimateTo("card-lift", liftTarget, design.AnimCardLift)
	}
	if liftY != 0 {
		card.Translate(0, liftY)
	}

	if !batchMode {
		card.Drag(state.DragNotePayload{
			NoteID:     doc.ID,
			Title:      title,
			FolderPath: doc.FolderPath,
			Excerpt:    doc.Excerpt,
		})
	}

	var actionClicked bool

	card.Children(func() {
		design.InRaised(func() {
			ui.Column(c.Key("home-note-page-"+doc.ID)).
				Fill().
				Padding(14, 15, 8, 15).
				Gap(5).
				Clip().
				Children(func() {
					// Bold document title; glides right smoothly past checkbox in batch mode,
					// and reserves constant right padding outside batch mode so hover "…" never overlaps titles (0pt jitter).
					titleRow := ui.Row(c.Key("home-note-title-" + doc.ID)).FillWidth().AlignItems(ui.Start).Shrink(0)
					targetLeftPad := float32(0)
					targetRightPad := float32(22)
					if batchMode {
						targetLeftPad = 24
						targetRightPad = 0
					}
					batchLeftPad, batchRightPad := targetLeftPad, targetRightPad
					if !c.Preferences().ReduceMotion && !c.Instant() {
						batchLeftPad = max(0, titleRow.AnimateTo("batch-pad", targetLeftPad, design.AnimLayout))
						batchRightPad = max(0, titleRow.AnimateTo("batch-pad-r", targetRightPad, design.AnimLayout))
					}
					titleRow.Padding(0, batchRightPad, 0, batchLeftPad)
					titleRow.Children(func() {
						ui.Text(c, truncateRunes(title, 36)).
							MaxLines(2).
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(13.5).
							FontWeight(600).
							FixedLineHeight(18).
							TextColor(design.ColorForeground())
					})

					// Miniature content body box: fade sits STRICTLY inside this box above the
					// dedicated footer strip so bottom rounded corners & metadata NEVER collide.
					bodyBox := ui.Column(c.Key("home-note-body-" + doc.ID)).
						FillWidth().
						Grow(1).
						Shrink(1).
						MinHeight(0).
						Gap(4).
						Clip()
					bodyBox.Children(func() {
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
							a.renderMiniImageThumb(c, "note-cov-"+doc.ID, coverHash, 54)
						}

						if preview != nil && len(preview.Blocks) > 0 {
							a.renderMiniNoteBlocks(c, "note-blk-"+doc.ID, preview.Blocks, 9, false)
						} else {
							lines := splitHomeExcerptLines(doc.Excerpt, 8)
							if len(lines) == 0 {
								ui.Text(c, "Empty note").
									Font(theme.UIFamily()).
									FontSize(9).
									FixedLineHeight(13).
									TextColor(design.ColorPlaceholder())
							} else {
								for idx, ln := range lines {
									_, segs := parseMiniPlainWithInlineMath(ln, 76)
									a.renderMiniTextBlock(c, fmt.Sprintf("note-ex-%s-%d", doc.ID, idx), ln, segs, miniTextOpts{
										fontSize:   9,
										lineHeight: 13.5,
										maxLines:   2,
										color:      design.ColorMutedForeground(),
									})
								}
							}
						}
					})

					// Dedicated non-overlapping footer strip: subtle clickable #tag chips (when tagged) or
					// hover timestamp (when untagged), with favorite star pinned bottom-right (0pt shift).
					ui.Row(c.Key("home-note-footer-" + doc.ID)).
						FillWidth().
						Height(18).
						Shrink(0).
						Gap(6).
						AlignItems(ui.Center).
						Children(func() {
							if a.CurrentTarget().Kind == state.NavTag && strings.TrimSpace(doc.FolderPath) != "" {
								ui.Row(c.Key("home-note-folder-" + doc.ID)).
									Gap(3).
									AlignItems(ui.Center).
									Shrink(1).
									MinWidth(0).
									Children(func() {
										design.Icon(c, "folder", 10.5, design.ColorMutedForeground())
										ui.Text(c, truncateRunes(doc.FolderPath, 24)).
											SingleLine().
											Shrink(1).
											Font(theme.UIFamily()).
											FontSize(10).
											FixedLineHeight(14).
											TextColor(design.ColorMutedForeground())
									})
							} else if len(doc.Tags) > 0 {
								a.renderCompactTagPills(c, "home-card-"+doc.ID, doc.Tags, 2, func(tg string) {
									actionClicked = true
									a.OpenTag(tg)
								})
							} else if (hovered || menuOpen) && doc.UpdatedAt > 0 {
								ui.Text(c, "Edited "+formatRelativeTime(doc.UpdatedAt)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(10).
									FixedLineHeight(14).
									TextColor(design.ColorPlaceholder())
							}
							ui.Spacer(c)
							if doc.Pinned {
								renderHomeFavoriteStarBadge(c, "home-note-fav-"+doc.ID)
							}
						})
				})

			if batchMode {
				ui.Box(c.Key("home-note-chk-wrap-" + doc.ID)).
					Absolute().
					Top(16).
					Left(14).
					ZIndex(5).
					Transition(design.WithMotion(c, design.TransitionOpacity())).
					Children(func() {
						design.Checkbox(c, selected,
							design.WithCheckboxID("home-chk-"+itemKey),
							design.WithCheckboxOnClick(func() {
								actionClicked = true
								hs.toggleSelected(itemKey)
							}),
						)
					})
			} else if hovered || menuOpen {
				a.renderCardCornerMoreButton(c, "home-note-more-"+doc.ID, menuOpen, func(rect ui.Rect) {
					actionClicked = true
					a.openHomeDocMenu(doc, rect)
				})
			}
		})
	})

	if !batchMode && card.RightClicked() {
		actionClicked = true
		a.openHomeDocMenu(doc, card.Bounds())
	}

	if !actionClicked && card.Clicked() {
		if batchMode {
			hs.toggleSelected(itemKey)
		} else if isSplitModifierClick(c, card) {
			a.OpenSplitNote(doc.ID)
		} else {
			a.OpenNote(doc.ID)
		}
	}
}

// --- 3B. 5:6 Live Miniature Whiteboard Preview Card ---

func (a *App) renderHomeWhiteboardCard(c *ui.Context, doc state.DocItem, cardW, cardH float32) {
	hs := a.homeState()
	itemKey := doc.ManualOrderKey()
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	title := doc.DisplayTitle()
	dark := theme.Dark()
	thumbSVG := a.resolveHomeWhiteboardThumbSVG(doc, dark)

	card := ui.Box(c.Key("home-wb-card-"+doc.ID)).
		Role(ui.RoleListItem).
		Label(title).
		Width(cardW).
		Height(cardH).
		Clip().
		TransformOrigin(0.5, 0.5).
		Cursor(ui.CursorPointer).
		Transition(design.WithMotion(c, design.TransitionCardHover()))

	hovered := card.Hovered()
	menuOpen := hs.cardMenuOpen && hs.cardMenuKey == itemKey
	if hovered {
		hs.hoveredCardKey = itemKey
	} else if hs.hoveredCardKey == itemKey {
		hs.hoveredCardKey = ""
	}

	kbFocused := hs.kbNavActive && hs.kbFocusKey == itemKey
	if kbFocused && hs.kbScrollToFocus {
		design.ScrollMenuRowIntoView(c, card, true)
		hs.kbScrollToFocus = false
	}
	design.ApplyGlassCardState(c, card, design.SurfaceRadiusCard(), selected || kbFocused, hovered || menuOpen)
	liftTarget := float32(0)
	if !selected && (hovered || menuOpen) {
		liftTarget = -2.5
	}
	liftY := liftTarget
	if !c.Preferences().ReduceMotion && !c.Instant() {
		liftY = card.AnimateTo("card-lift", liftTarget, design.AnimCardLift)
	}
	if liftY != 0 {
		card.Translate(0, liftY)
	}

	if !batchMode {
		card.Drag(state.DragWhiteboardPayload{
			WhiteboardID: doc.ID,
			Title:        title,
			FolderPath:   doc.FolderPath,
		})
	}

	var actionClicked bool
	cropCol := design.Alpha(design.ColorMutedForeground(), 0.45)

	card.Children(func() {
		design.InRaised(func() {
			ui.Column(c.Key("home-wb-page-"+doc.ID)).
				Fill().
				Padding(13, 13, 8, 13).
				Gap(6).
				Children(func() {
					hdr := ui.Row(c.Key("home-wb-hdr-" + doc.ID)).FillWidth().Gap(6).AlignItems(ui.Center).Shrink(0)
					targetLeftPad := float32(0)
					targetRightPad := float32(22)
					if batchMode {
						targetLeftPad = 24
						targetRightPad = 0
					}
					batchLeftPad, batchRightPad := targetLeftPad, targetRightPad
					if !c.Preferences().ReduceMotion && !c.Instant() {
						batchLeftPad = max(0, hdr.AnimateTo("batch-pad", targetLeftPad, design.AnimLayout))
						batchRightPad = max(0, hdr.AnimateTo("batch-pad-r", targetRightPad, design.AnimLayout))
					}
					hdr.Padding(0, batchRightPad, 0, batchLeftPad)
					hdr.Children(func() {
						ui.Text(c, title).
							SingleLine().
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(13.5).
							FontWeight(600).
							FixedLineHeight(18).
							TextColor(design.ColorForeground())
						design.Icon(c, "board", 13, design.ColorMutedForeground())
					})

					// Studio artboard preview frame with compact crop padding for fuller thumbnail framing.
					stage := ui.Box(c).
						FillWidth().
						Grow(1).
						Shrink(1).
						MinHeight(0).
						Radius(design.InnerRadius(design.SurfaceRadiusCard(), 6)).
						Background(design.ColorSurfaceSubtle()).
						Padding(3).
						Center().
						Clip()
					stage.DrawOver(func(p *ui.Painter, r ui.Rect) {
						const tick float32 = 5
						const pad float32 = 4
						// Top-left crop mark
						p.Fill(ui.Rect{X: r.X + pad, Y: r.Y + pad, W: tick, H: 1}, cropCol, 0)
						p.Fill(ui.Rect{X: r.X + pad, Y: r.Y + pad, W: 1, H: tick}, cropCol, 0)
						// Top-right crop mark
						p.Fill(ui.Rect{X: r.X + r.W - pad - tick, Y: r.Y + pad, W: tick, H: 1}, cropCol, 0)
						p.Fill(ui.Rect{X: r.X + r.W - pad - 1, Y: r.Y + pad, W: 1, H: tick}, cropCol, 0)
						// Bottom-left crop mark
						p.Fill(ui.Rect{X: r.X + pad, Y: r.Y + r.H - pad - 1, W: tick, H: 1}, cropCol, 0)
						p.Fill(ui.Rect{X: r.X + pad, Y: r.Y + r.H - pad - tick, W: 1, H: tick}, cropCol, 0)
						// Bottom-right crop mark
						p.Fill(ui.Rect{X: r.X + r.W - pad - tick, Y: r.Y + r.H - pad - 1, W: tick, H: 1}, cropCol, 0)
						p.Fill(ui.Rect{X: r.X + r.W - pad - 1, Y: r.Y + r.H - pad - tick, W: 1, H: tick}, cropCol, 0)
					})
					stage.Children(func() {
						if thumbSVG != nil {
							ui.Image(c, thumbSVG).Fill().Fit(ui.Contain)
						} else if !hs.isWhiteboardThumbLoading(doc.ID) {
							ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Box(c).Size(68, 46).
									Radius(design.G.MenuRowR).
									Border(0.75, design.ColorBorder()).
									Center().
									Children(func() {
										design.Icon(c, "board", 18, design.ColorMutedForeground())
									})
								ui.Text(c, "Empty canvas").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(9.5).
									TextColor(design.ColorPlaceholder())
							})
						}
					})

					// Dedicated non-overlapping footer strip with 0pt-stable favorite star badge.
					ui.Row(c.Key("home-wb-footer-" + doc.ID)).
						FillWidth().
						Height(18).
						Shrink(0).
						AlignItems(ui.Center).
						Children(func() {
							if (hovered || menuOpen) && doc.UpdatedAt > 0 {
								ui.Text(c, "Edited "+formatRelativeTime(doc.UpdatedAt)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(10).
									FixedLineHeight(14).
									TextColor(design.ColorPlaceholder())
							}
							ui.Spacer(c)
							if doc.Pinned {
								renderHomeFavoriteStarBadge(c, "home-wb-fav-"+doc.ID)
							}
						})
				})

			if batchMode {
				ui.Box(c.Key("home-wb-chk-wrap-" + doc.ID)).
					Absolute().
					Top(16).
					Left(14).
					ZIndex(5).
					Transition(design.WithMotion(c, design.TransitionOpacity())).
					Children(func() {
						design.Checkbox(c, selected,
							design.WithCheckboxID("home-chk-"+itemKey),
							design.WithCheckboxOnClick(func() {
								actionClicked = true
								hs.toggleSelected(itemKey)
							}),
						)
					})
			} else if hovered || menuOpen {
				a.renderCardCornerMoreButton(c, "home-wb-more-"+doc.ID, menuOpen, func(rect ui.Rect) {
					actionClicked = true
					a.openHomeDocMenu(doc, rect)
				})
			}
		})
	})

	if !batchMode && card.RightClicked() {
		actionClicked = true
		a.openHomeDocMenu(doc, card.Bounds())
	}

	if !actionClicked && card.Clicked() {
		if batchMode {
			hs.toggleSelected(itemKey)
		} else if isSplitModifierClick(c, card) {
			a.OpenSplitWhiteboard(doc.ID)
		} else {
			a.OpenWhiteboard(doc.ID)
		}
	}
}

// --- 3C. 5:6 Layered Ledger Collection Card (Distinct signature from Folder / Note / Whiteboard) ---

func (a *App) renderHomeCollectionCard(c *ui.Context, snap state.WorkspaceSnapshot, db model.Database, cardW, cardH float32) {
	hs := a.homeState()
	itemKey := "col:" + db.ID
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	cardR := design.SurfaceRadiusCard()
	title := strings.TrimSpace(db.Name)
	if title == "" {
		title = "Untitled"
	}
	hasFolder := db.FolderID != nil && strings.TrimSpace(*db.FolderID) != ""
	idx := a.workspaceIdx(snap)
	idx.ensureCollectionIndex(snap)
	dbNotes := idx.rowsByDB[db.ID]

	outer := ui.Box(c.Key("home-col-wrap-"+db.ID)).
		Role(ui.RoleListItem).
		Label(title).
		Width(cardW).
		Height(cardH).
		Padding(7, 0, 0, 0).
		Cursor(ui.CursorPointer)

	hovered := outer.Hovered()
	menuOpen := a.rowMenuKind == rowMenuCollection && a.rowMenuID == db.ID
	if hovered {
		hs.hoveredCardKey = itemKey
	} else if hs.hoveredCardKey == itemKey {
		hs.hoveredCardKey = ""
	}

	// Paint offset translucent lavender-glass stacked sheet strictly BEHIND card.
	backTarget := float32(1)
	if hovered || selected {
		backTarget = 0
	}
	backY := backTarget
	if !c.Preferences().ReduceMotion && !c.Instant() {
		backY = outer.AnimateTo("back-y", backTarget, design.AnimMicro)
	}
	backFill := theme.RGBF(164, 146, 228, 0.28)
	backStroke := theme.RGBF(124, 104, 198, 0.20)
	if theme.Dark() {
		backFill = theme.RGBF(114, 92, 184, 0.30)
		backStroke = design.Alpha(theme.Hex(0xc4b5fd), 0.22)
	}
	outer.Draw(func(p *ui.Painter, r ui.Rect) {
		sheetR := max(8, cardR-3)
		sheetRect := ui.Rect{
			X: r.X + 12,
			Y: r.Y + backY,
			W: max(16, r.W-24),
			H: 36,
		}
		p.Fill(sheetRect, backFill, sheetR)
		p.Stroke(sheetRect, backStroke, sheetR, 0.75)
	})

	// Resolve live schema Select & Date properties for 3-column miniature table preview (matching prototype!).
	dbProps := idx.propsByDB[db.ID]
	var selProp *model.PropertyDefinition
	var selMeta parsedPropMeta
	var dateProp *model.PropertyDefinition
	for i := range dbProps {
		if selProp == nil && dbProps[i].Type == "select" {
			selProp = &dbProps[i]
			selMeta = idx.propMeta[selProp.ID]
		} else if dateProp == nil && dbProps[i].Type == "date" {
			dateProp = &dbProps[i]
		}
	}

	inlineColRename := (a.inlineRenameFromHome || !a.isSidebarVisible(a.st.Prefs())) &&
		a.inlineRenameKind == rowMenuCollection && a.inlineRenameID == db.ID
	if !batchMode && !inlineColRename {
		outer.Drag(state.DragCollectionPayload{DatabaseID: db.ID, Name: title})
	}

	var actionClicked bool

	outer.Children(func() {
		card := ui.Box(c.Key("home-col-card-"+db.ID)).
			Fill().
			Clip().
			TransformOrigin(0.5, 0.5).
			Transition(design.WithMotion(c, design.TransitionCardHover()))
		kbFocused := hs.kbNavActive && hs.kbFocusKey == itemKey
		if kbFocused && hs.kbScrollToFocus {
			design.ScrollMenuRowIntoView(c, outer, true)
			hs.kbScrollToFocus = false
		}
		design.ApplyGlassCardState(c, card, cardR, selected || kbFocused, hovered || menuOpen)
		liftTarget := float32(0)
		if !selected && (hovered || menuOpen) {
			liftTarget = -2.5
		}
		liftY := liftTarget
		if !c.Preferences().ReduceMotion && !c.Instant() {
			liftY = card.AnimateTo("card-lift", liftTarget, design.AnimCardLift)
		}
		if liftY != 0 {
			card.Translate(0, liftY)
		}

		card.Children(func() {
			design.InRaised(func() {
				ui.Column(c).Fill().Children(func() {
					// Header band with accented layers badge + Collection title + fixed-width right record count
					// aligned flush with the 12pt table right edge at rest, crossfading in place with hover "…"
					// so hovering produces strictly 0pt horizontal title shift.
					hdrLeftTarget := float32(14)
					hdrRightTarget := float32(12)
					if batchMode {
						hdrLeftTarget = 36
					}
					colHdrRow := ui.Row(c.Key("home-col-hdr-" + db.ID)).FillWidth()
					hdrLeftPad := hdrLeftTarget
					if !c.Preferences().ReduceMotion && !c.Instant() {
						hdrLeftPad = max(0, colHdrRow.AnimateTo("pad-l", hdrLeftTarget, design.AnimLayout))
					}
					layersFg := design.ColorBrandAccent()
					if theme.Dark() {
						layersFg = theme.Hex(0x93c5fd)
					}
					colHdrRow.
						Padding(10, hdrRightTarget, 10, hdrLeftPad).
						Gap(8).
						AlignItems(ui.Center).
						Background(design.ColorSurfaceSubtle()).
						BorderWidth(0, 0, 0.5, 0).
						BorderColor(design.ColorSurfaceRim()).
						Shrink(0).
						Children(func() {
							ui.Row(c).Size(20, 20).Radius(6).Center().Shrink(0).
								Background(design.ColorBrandAccentSoft()).
								Children(func() {
									design.Icon(c, "layers", 12.5, layersFg)
								})
							if inlineColRename {
								actionClicked = true
								a.renderSidebarInlineRenameInput(c, "home-crename-"+db.ID)
							} else {
								ui.Text(c, truncateRunes(title, 48)).
									SingleLine().
									Grow(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(13.5).
									FontWeight(600).
									FixedLineHeight(18).
									TextColor(design.ColorForeground())
								countSlot := ui.Row(c.Key("home-col-count-" + db.ID)).
									Width(24).
									Height(20).
									Shrink(0).
									Justify(ui.End).
									AlignItems(ui.Center)
								countTarget := float32(1)
								if !batchMode && (hovered || menuOpen) {
									countTarget = 0
								}
								countOp := countTarget
								if !c.Preferences().ReduceMotion && !c.Instant() {
									countOp = max(0, min(1, countSlot.AnimateTo("count-op", countTarget, design.AnimCardLift)))
								}
								if countOp < 0.999 {
									countSlot.Opacity(countOp)
								}
								countSlot.Children(func() {
									ui.Text(c, fmt.Sprintf("%d", len(dbNotes))).
										SingleLine().
										Shrink(0).
										Font(theme.UIFamily()).
										FontSize(11).
										TextColor(design.ColorMutedForeground())
								})
							}
						})

					// Miniature 3-column schema table preview (Name | Select status dot+label | Date/Updated)
					ui.Column(c).FillWidth().Grow(1).Shrink(1).MinHeight(0).Padding(8, 12, 8, 12).Gap(3).Clip().Children(func() {
						ui.Row(c).FillWidth().Gap(4).Padding(0, 0, 4, 0).BorderWidth(0, 0, 0.5, 0).BorderColor(design.ColorSurfaceRim()).Children(func() {
							ui.Text(c, "Name").SingleLine().Grow(1).MinWidth(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
							if selProp != nil {
								ui.Text(c, truncateRunes(selProp.Name, 10)).SingleLine().Width(46).Shrink(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
							}
							rightHdr := "Updated"
							if dateProp != nil {
								rightHdr = truncateRunes(dateProp.Name, 16)
							}
							ui.Text(c, rightHdr).SingleLine().Shrink(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
						})
						if len(dbNotes) == 0 {
							ui.Box(c).FillWidth().Padding(10, 0).Children(func() {
								ui.Text(c, "No records yet").
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(9).
									FixedLineHeight(13).
									TextColor(design.ColorPlaceholder())
							})
						} else {
							limit := min(len(dbNotes), 5)
							for i := 0; i < limit; i++ {
								n := dbNotes[i]
								rowDec := idx.decodedCells[n.ID]
								rowTitle := strings.TrimSpace(n.Title)
								if rowTitle == "" {
									rowTitle = "Untitled"
								}
								ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Padding(3.5, 0).
									BorderWidth(0, 0, 0.5, 0).BorderColor(design.ColorSurfaceRim()).
									Children(func() {
										ui.Text(c, truncateRunes(rowTitle, 64)).
											SingleLine().
											Grow(1).
											MinWidth(0).
											Font(theme.UIFamily()).
											FontSize(8.5).
											FontWeight(500).
											TextColor(design.ColorForeground())

										if selProp != nil {
											lbl, colName := selMeta.resolveDisplay(rowDec[selProp.ID].Text)
											ui.Row(c).Width(46).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
												if strings.TrimSpace(lbl) != "" {
													_, _, dot := design.SemanticTagColors(colName)
													ui.Box(c).Size(5, 5).Radius(3).Shrink(0).Background(dot)
													ui.Text(c, truncateRunes(lbl, 12)).SingleLine().Shrink(1).MinWidth(0).Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorMutedForeground())
												} else {
													ui.Text(c, "—").SingleLine().Font(theme.UIFamily()).FontSize(8).TextColor(design.ColorPlaceholder())
												}
											})
										}

										rightTxt := ""
										if dateProp != nil {
											rightTxt = rowDec[dateProp.ID].Text
											if strings.TrimSpace(rightTxt) == "" {
												rightTxt = "—"
											}
										} else if n.UpdatedAt > 0 {
											rightTxt = formatRelativeTime(n.UpdatedAt)
										}
										if rightTxt != "" {
											ui.Text(c, truncateRunes(rightTxt, 10)).
												SingleLine().
												Shrink(0).
												Font(theme.UIFamily()).
												FontSize(8).
												TextColor(design.ColorPlaceholder())
										}
									})
							}
						}
					})
				})

				if batchMode {
					ui.Box(c.Key("home-col-chk-wrap-" + db.ID)).
						Absolute().
						Top(12).
						Left(12).
						ZIndex(5).
						Transition(design.WithMotion(c, design.TransitionOpacity())).
						Children(func() {
							design.Checkbox(c, selected,
								design.WithCheckboxID("home-chk-"+itemKey),
								design.WithCheckboxOnClick(func() {
									actionClicked = true
									hs.toggleSelected(itemKey)
								}),
							).Label("Select " + title)
						})
				} else if hovered || menuOpen {
					a.renderCardCornerMoreButton(c, "home-col-more-"+db.ID, menuOpen, func(rect ui.Rect) {
						actionClicked = true
						hs.closeMenus()
						a.openSidebarRowMenuWithSource(rowMenuCollection, db.ID, title, false, hasFolder, rect, true)
					})
				}
			})
		})
	})

	if !batchMode && outer.RightClicked() {
		actionClicked = true
		hs.closeMenus()
		a.openSidebarRowMenuWithSource(rowMenuCollection, db.ID, title, false, hasFolder, outer.Bounds(), true)
	}

	if !actionClicked && outer.Clicked() {
		if batchMode {
			hs.toggleSelected(itemKey)
		} else if isSplitModifierClick(c, outer) {
			a.OpenSplitCollection(db.ID)
		} else {
			a.OpenCollection(db.ID)
		}
	}
}

func (a *App) renderCardCornerMoreButton(c *ui.Context, id string, open bool, onOpen func(ui.Rect)) {
	bg := theme.RGBF(255, 255, 255, 0.88)
	borderCol := theme.RGBF(15, 23, 42, 0.10)
	shadowCol := theme.RGBF(15, 23, 42, 0.08)
	if theme.Dark() {
		bg = theme.RGBF(30, 42, 66, 0.86)
		borderCol = theme.RGBF(226, 232, 240, 0.14)
		shadowCol = theme.RGBF(0, 0, 0, 0.28)
	}
	pill := ui.Box(c.Key(id+"-pill")).
		Absolute().
		Top(8).
		Right(8).
		ZIndex(6).
		Radius(design.RadiusPill).
		Background(bg).
		Border(0.75, borderCol).
		Shadow(0, 1, 3, 0, shadowCol).
		Transition(design.WithMotion(c, design.TransitionOpacity()))

	pill.Children(func() {
		design.InRaised(func() {
			var btn ui.Element
			btn = design.GhostButton(id).
				Size(design.ButtonXs).
				Radius(design.RadiusPill).
				Icon("ellipsis").
				Selected(open).
				Tooltip("More actions").
				OnClick(func() {
					onOpen(btn.Bounds())
				}).
				Render(c).
				Label("More actions")
		})
	})
}

// --- 8. Miniature Note Content Preview Loader, Parser & Renderer ---

func (a *App) getOrLoadHomeNotePreview(noteID string, updatedAt int64) *notePreviewEntry {
	id := strings.TrimSpace(noteID)
	if id == "" {
		return nil
	}
	hs := a.homeState()

	hs.previewMu.Lock()
	if entry, ok := hs.previewCache[id]; ok && entry != nil && entry.UpdatedAt == updatedAt {
		hs.touchPreviewLRULocked(id)
		hs.previewMu.Unlock()
		return entry
	}
	if loadingVer, loading := hs.previewLoading[id]; loading && loadingVer == updatedAt {
		stale := hs.previewCache[id]
		hs.previewMu.Unlock()
		return stale
	}
	if hs.isPreviewInBackoffLocked(id, updatedAt, hs.now()) {
		stale := hs.previewCache[id]
		hs.previewMu.Unlock()
		return stale
	}
	stale := hs.previewCache[id]
	var ops *noteops.Service
	if a.st != nil {
		ops = a.st.NoteOps()
	}
	if ops == nil {
		hs.previewMu.Unlock()
		return stale
	}
	if hs.previewLoading == nil {
		hs.previewLoading = make(map[string]int64)
	}
	if hs.previewSem == nil {
		hs.previewSem = make(chan struct{}, homePreviewConcurrency)
	}
	hs.previewLoading[id] = updatedAt
	sem := hs.previewSem
	gen := hs.previewGen
	hs.previewMu.Unlock()

	go func() {
		if sem != nil {
			sem <- struct{}{}
			defer func() { <-sem }()
		}
		hs.previewMu.Lock()
		staleGen := hs.previewGen != gen
		hs.previewMu.Unlock()
		if staleGen {
			return
		}
		detail, err := ops.GetNote(context.Background(), id)
		var parsed *notePreviewEntry
		if err == nil && detail != nil {
			blocks, cover := parseHomeNotePreviewBlocks(detail.ContentJSON, homePreviewMaxBlocks)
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
		if hs.previewGen != gen {
			hs.previewMu.Unlock()
			return
		}
		if hs.previewLoading[id] == updatedAt {
			delete(hs.previewLoading, id)
		}
		if parsed != nil {
			hs.putPreviewLRULocked(id, parsed)
		} else {
			hs.recordPreviewFailureLocked(id, updatedAt, hs.now())
		}
		hs.previewMu.Unlock()

		if parsed != nil && a.st != nil {
			a.st.InvalidateCoalesced(state.InvalidateMain, "")
		}
	}()

	return stale
}

// preloadHomePreviewSync synchronously parses and caches a note's ContentJSON preview
// for deterministic headless rendering and tests.
func (a *App) preloadHomePreviewSync(noteID string) *notePreviewEntry {
	ops := a.st.NoteOps()
	if ops == nil || strings.TrimSpace(noteID) == "" {
		return nil
	}
	detail, err := ops.GetNote(context.Background(), noteID)
	if err != nil || detail == nil {
		return nil
	}
	blocks, cover := parseHomeNotePreviewBlocks(detail.ContentJSON, homePreviewMaxBlocks)
	if cover == "" {
		cover = strings.TrimSpace(detail.CoverBlobHash)
	}
	entry := &notePreviewEntry{
		UpdatedAt:     detail.UpdatedAt,
		CoverBlobHash: cover,
		Blocks:        blocks,
	}
	hs := a.homeState()
	hs.previewMu.Lock()
	hs.putPreviewLRULocked(noteID, entry)
	hs.previewMu.Unlock()
	return entry
}

func estimateNotePreviewBytes(noteID string, entry *notePreviewEntry) int64 {
	total := int64(len(noteID)) + 128
	if entry == nil {
		return total
	}
	total += int64(len(entry.CoverBlobHash))
	for i := range entry.Blocks {
		b := &entry.Blocks[i]
		total += 120 + int64(len(b.Text)) + int64(len(b.Variant)) + int64(len(b.BlobHash))
		for j := range b.Inlines {
			seg := &b.Inlines[j]
			total += 64 + int64(len(seg.Text)) + int64(len(seg.TextColor)) + int64(len(seg.HighlightBg))
		}
		for r := range b.TableCells {
			row := b.TableCells[r]
			total += 24 + int64(len(row))*16
			for _, cell := range row {
				total += int64(len(cell))
			}
		}
	}
	return total
}

func (hs *homeViewState) isPreviewInBackoffLocked(noteID string, updatedAt int64, now time.Time) bool {
	if len(hs.previewFailed) == 0 {
		return false
	}
	fe, ok := hs.previewFailed[noteID]
	if !ok {
		return false
	}
	if fe.updatedAt != updatedAt || !now.Before(fe.retryAt) {
		delete(hs.previewFailed, noteID)
		return false
	}
	return true
}

func (hs *homeViewState) recordPreviewFailureLocked(noteID string, updatedAt int64, now time.Time) {
	if hs.previewFailed == nil {
		hs.previewFailed = make(map[string]homePreviewFailEntry)
	}
	if len(hs.previewFailed) >= homePreviewFailPruneCap {
		for k, fe := range hs.previewFailed {
			if !now.Before(fe.retryAt) {
				delete(hs.previewFailed, k)
			}
		}
		if len(hs.previewFailed) >= homePreviewFailPruneCap*2 {
			clear(hs.previewFailed)
		}
	}
	hs.previewFailed[noteID] = homePreviewFailEntry{
		updatedAt: updatedAt,
		retryAt:   now.Add(homePreviewFailBackoff),
	}
}

func (hs *homeViewState) ensurePreviewLRULocked() {
	if hs.previewCache == nil {
		hs.previewCache = make(map[string]*notePreviewEntry, homePreviewCacheCap)
	}
	if hs.previewLRU == nil {
		hs.previewLRU = list.New()
	}
	if hs.previewLRUIdx == nil {
		hs.previewLRUIdx = make(map[string]*list.Element, homePreviewCacheCap)
	}
}

func (hs *homeViewState) evictPreviewLRULocked() {
	if hs.previewLRU == nil {
		return
	}
	for hs.previewLRU.Len() > homePreviewCacheCap || (hs.previewBytes > homePreviewCacheMaxBytes && hs.previewLRU.Len() > 1) {
		front := hs.previewLRU.Front()
		if front == nil {
			break
		}
		item := hs.previewLRU.Remove(front).(homePreviewLRUItem)
		delete(hs.previewLRUIdx, item.key)
		delete(hs.previewCache, item.key)
		hs.previewBytes -= item.bytes
	}
	if hs.previewBytes < 0 {
		hs.previewBytes = 0
	}
}

func (hs *homeViewState) touchPreviewLRULocked(noteID string) {
	if hs.previewLRU != nil {
		if el, ok := hs.previewLRUIdx[noteID]; ok {
			hs.previewLRU.MoveToBack(el)
			return
		}
	}
	// Entries injected directly into hs.previewCache (e.g. unit tests) join the LRU cleanly on hit.
	if entry, ok := hs.previewCache[noteID]; ok {
		hs.ensurePreviewLRULocked()
		sz := estimateNotePreviewBytes(noteID, entry)
		el := hs.previewLRU.PushBack(homePreviewLRUItem{key: noteID, bytes: sz})
		hs.previewLRUIdx[noteID] = el
		hs.previewBytes += sz
		hs.evictPreviewLRULocked()
	}
}

func (hs *homeViewState) putPreviewLRULocked(noteID string, entry *notePreviewEntry) {
	hs.ensurePreviewLRULocked()
	sz := estimateNotePreviewBytes(noteID, entry)
	hs.previewCache[noteID] = entry
	delete(hs.previewFailed, noteID)
	if el, ok := hs.previewLRUIdx[noteID]; ok {
		prev := el.Value.(homePreviewLRUItem)
		hs.previewBytes -= prev.bytes
		el.Value = homePreviewLRUItem{key: noteID, bytes: sz}
		hs.previewBytes += sz
		hs.previewLRU.MoveToBack(el)
	} else {
		el := hs.previewLRU.PushBack(homePreviewLRUItem{key: noteID, bytes: sz})
		hs.previewLRUIdx[noteID] = el
		hs.previewBytes += sz
	}
	hs.evictPreviewLRULocked()
}

type rawPreviewMark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

type rawPreviewNode struct {
	Type    string           `json:"type"`
	Text    string           `json:"text,omitempty"`
	Attrs   map[string]any   `json:"attrs,omitempty"`
	Marks   []rawPreviewMark `json:"marks,omitempty"`
	Content []rawPreviewNode `json:"content,omitempty"`
}

func parseHomeNotePreviewBlocks(rawJSON json.RawMessage, limit int) ([]miniBlock, string) {
	if len(rawJSON) == 0 || limit <= 0 {
		return nil, ""
	}
	var root rawPreviewNode
	if err := json.Unmarshal(rawJSON, &root); err != nil {
		return nil, ""
	}
	blocks := make([]miniBlock, 0, min(limit, 8))
	var firstImage string
	collectHomeMiniBlocks(root.Content, &blocks, &firstImage, limit)
	return blocks, firstImage
}

func collectHomeMiniBlocks(nodes []rawPreviewNode, out *[]miniBlock, firstImg *string, limit int) {
	for _, n := range nodes {
		if len(*out) >= limit {
			return
		}
		switch n.Type {
		case "heading":
			txt, segs := extractMiniInlineContent(n, 44, "")
			if txt == "" {
				continue
			}
			lvl := miniIntAttr(n.Attrs, "level", 2)
			*out = append(*out, miniBlock{Kind: miniHeading, Level: lvl, Text: txt, Inlines: segs})

		case "toggleHeading", "toggleBlock":
			var sumText string
			var sumSegs []miniInlineSeg
			for _, ch := range n.Content {
				if ch.Type == "toggleHeadingSummary" || ch.Type == "toggleBlockSummary" {
					sumText, sumSegs = extractMiniInlineContent(ch, 40, "▸ ")
				}
			}
			if sumText == "" {
				sumText, sumSegs = extractMiniInlineContent(n, 40, "▸ ")
			}
			if sumText != "" {
				lvl := miniIntAttr(n.Attrs, "level", 3)
				*out = append(*out, miniBlock{Kind: miniHeading, Level: lvl, Text: sumText, Inlines: sumSegs})
			}
			for _, ch := range n.Content {
				if len(*out) >= limit {
					return
				}
				if ch.Type == "toggleHeadingContent" || ch.Type == "toggleBlockContent" {
					collectHomeMiniBlocks(ch.Content, out, firstImg, limit)
				}
			}

		case "paragraph":
			rawPlain := extractMiniInlineText(n)
			if rawPlain == "" {
				continue
			}
			if strings.HasPrefix(rawPlain, "$$") && strings.HasSuffix(rawPlain, "$$") && len(rawPlain) > 4 {
				inner := strings.TrimSpace(rawPlain[2 : len(rawPlain)-2])
				if inner != "" {
					*out = append(*out, miniBlock{Kind: miniMath, Text: inner})
					continue
				}
			}
			txt, segs := extractMiniInlineContent(n, 96, "")
			if txt == "" {
				continue
			}
			*out = append(*out, miniBlock{Kind: miniParagraph, Text: txt, Inlines: segs})

		case "bulletList":
			for idx, li := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt, segs := extractMiniInlineContent(li, 54, "")
				if txt == "" {
					continue
				}
				*out = append(*out, miniBlock{Kind: miniBullet, Text: txt, Inlines: segs})
			}

		case "orderedList":
			start := miniIntAttr(n.Attrs, "start", 1)
			for idx, li := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt, segs := extractMiniInlineContent(li, 54, "")
				if txt == "" {
					continue
				}
				*out = append(*out, miniBlock{
					Kind:    miniOrdered,
					Variant: fmt.Sprintf("%d.", start+idx),
					Text:    txt,
					Inlines: segs,
				})
			}

		case "taskList":
			for idx, ti := range n.Content {
				if len(*out) >= limit || idx >= 3 {
					break
				}
				txt, segs := extractMiniInlineContent(ti, 50, "")
				if txt == "" {
					continue
				}
				checked, _ := ti.Attrs["checked"].(bool)
				*out = append(*out, miniBlock{Kind: miniTask, Checked: checked, Text: txt, Inlines: segs})
			}

		case "blockquote":
			txt, segs := extractMiniInlineContent(n, 74, "")
			if txt == "" {
				continue
			}
			*out = append(*out, miniBlock{Kind: miniQuote, Text: txt, Inlines: segs})

		case "callout":
			txt, segs := extractMiniInlineContent(n, 64, "")
			variant, _ := n.Attrs["variant"].(string)
			if strings.TrimSpace(variant) == "" {
				variant = "info"
			}
			if txt == "" {
				txt = "Note"
			}
			*out = append(*out, miniBlock{Kind: miniCallout, Variant: variant, Text: txt, Inlines: segs})

		case "codeBlock":
			lang, _ := n.Attrs["language"].(string)
			normLang := tiptap.NormalizeCodeLanguage(lang)
			codeTxt := extractMiniCodeText(n)
			if normLang == "mermaid" && strings.TrimSpace(codeTxt) != "" {
				*out = append(*out, miniBlock{Kind: miniMermaid, Text: strings.TrimSpace(codeTxt)})
				continue
			}
			lines := splitHomeExcerptLines(codeTxt, 2)
			preview := strings.Join(lines, "\n")
			if preview == "" {
				preview = formatEmptyCodePreviewLabel(normLang, lang)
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
				for cIdx := 0; cIdx < maxC; cIdx++ {
					rowTexts = append(rowTexts, truncateRunes(extractMiniInlineText(rowNode.Content[cIdx]), 10))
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
				*out = append(*out, miniBlock{Kind: miniMath, Text: latex})
			}

		case "moteWhiteboard":
			wbTitle, _ := n.Attrs["title"].(string)
			if strings.TrimSpace(wbTitle) == "" {
				wbTitle = "Embedded Canvas"
			}
			*out = append(*out, miniBlock{Kind: miniWhiteboard, Text: truncateRunes(wbTitle, 28)})

		case "moteAttachment":
			name, _ := n.Attrs["name"].(string)
			if strings.TrimSpace(name) == "" {
				name, _ = n.Attrs["filename"].(string)
			}
			if strings.TrimSpace(name) == "" {
				name = "Attachment"
			}
			*out = append(*out, miniBlock{Kind: miniAttachment, Text: truncateRunes(strings.TrimSpace(name), 32)})

		case "moteCollection":
			colTitle, _ := n.Attrs["title"].(string)
			if strings.TrimSpace(colTitle) == "" {
				colTitle = "Collection"
			}
			*out = append(*out, miniBlock{Kind: miniCollection, Text: truncateRunes(strings.TrimSpace(colTitle), 28)})

		case "htmlBlock":
			rawHTML, _ := n.Attrs["html"].(string)
			if strings.TrimSpace(rawHTML) == "" {
				continue
			}
			stateJSON, _ := n.Attrs["state"].(string)
			sum := tiptap.SummarizeHTMLBlock(rawHTML)
			mb := miniBlock{
				Kind:     miniHTML,
				HTMLHash: tiptap.HTMLBlockContentHash(rawHTML, stateJSON),
			}
			if sum.Title != "" {
				mb.Text = truncateRunes(sum.Title, 44)
			} else if len(sum.Lines) > 0 {
				mb.Text = truncateRunes(sum.Lines[0], 48)
			} else if sum.HasSVG {
				mb.Text = "SVG Diagram"
			} else if sum.HasCanvas {
				mb.Text = "Interactive Chart"
			} else if sum.HasTable {
				mb.Text = "HTML Table"
			} else {
				mb.Text = "HTML Block"
			}
			if sum.Title != "" && len(sum.Lines) > 0 {
				mb.Variant = truncateRunes(sum.Lines[0], 64)
			} else if len(sum.Lines) > 1 {
				mb.Variant = truncateRunes(sum.Lines[1], 64)
			}
			if sum.HasTable && len(sum.TableRows) > 0 {
				maxRows := min(len(sum.TableRows), 3)
				maxCols := 0
				cells := make([][]string, 0, maxRows)
				for _, r := range sum.TableRows[:maxRows] {
					cols := min(len(r), 4)
					if cols > maxCols {
						maxCols = cols
					}
					rowOut := make([]string, cols)
					for ci := 0; ci < cols; ci++ {
						rowOut[ci] = truncateRunes(strings.TrimSpace(r[ci]), 16)
					}
					cells = append(cells, rowOut)
				}
				if maxCols > 0 {
					mb.TableRows = len(cells)
					mb.TableCols = maxCols
					mb.TableCells = cells
				}
			}
			*out = append(*out, mb)

		case "columnList":
			for _, col := range n.Content {
				if len(*out) >= limit {
					return
				}
				collectHomeMiniBlocks(col.Content, out, firstImg, limit)
			}

		default:
			if len(n.Content) > 0 {
				collectHomeMiniBlocks(n.Content, out, firstImg, limit)
			}
		}
	}
}

func extractMiniInlineText(n rawPreviewNode) string {
	var b strings.Builder
	var walk func(node rawPreviewNode)
	walk = func(node rawPreviewNode) {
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

func extractMiniCodeText(n rawPreviewNode) string {
	var b strings.Builder
	var walk func(node rawPreviewNode)
	walk = func(node rawPreviewNode) {
		if node.Type == "text" {
			b.WriteString(node.Text)
			return
		}
		if node.Type == "hardBreak" {
			b.WriteByte('\n')
			return
		}
		for _, ch := range node.Content {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}

func parseMiniRawMarks(marks []rawPreviewMark) (miniMarkBits, string, string) {
	var bits miniMarkBits
	var textCol, hlBg string
	for _, m := range marks {
		switch m.Type {
		case "bold":
			bits |= miniMarkBold
		case "italic":
			bits |= miniMarkItalic
		case "strike":
			bits |= miniMarkStrike
		case "underline":
			bits |= miniMarkUnderline
		case "code":
			bits |= miniMarkCode
		case "link":
			bits |= miniMarkLink
		case "textStyle":
			if c, _ := m.Attrs["color"].(string); strings.TrimSpace(c) != "" {
				textCol = strings.TrimSpace(c)
			}
		case "highlight":
			if c, _ := m.Attrs["color"].(string); strings.TrimSpace(c) != "" {
				hlBg = strings.TrimSpace(c)
			} else {
				hlBg = "light-yellow"
			}
		}
	}
	return bits, textCol, hlBg
}

func miniSegStyleEqual(a, b miniInlineSeg) bool {
	return a.IsMath == b.IsMath && a.Marks == b.Marks && a.TextColor == b.TextColor && a.HighlightBg == b.HighlightBg
}

// extractMiniInlineContent extracts both a clean fallback string and structured text/inline-math/marks
// segments for miniature note previews. Returns nil segs when the node contains neither inline math
// nor rich marks so unstyled blocks stay on the fast plain ui.Text path.
func extractMiniInlineContent(n rawPreviewNode, maxRunes int, prefix string) (string, []miniInlineSeg) {
	var raw []miniInlineSeg
	appendSeg := func(seg miniInlineSeg) {
		if seg.Text == "" {
			return
		}
		if !seg.IsMath && len(raw) > 0 && !raw[len(raw)-1].IsMath && miniSegStyleEqual(raw[len(raw)-1], seg) {
			raw[len(raw)-1].Text += seg.Text
			return
		}
		raw = append(raw, seg)
	}
	appendMath := func(latex string) {
		latex = strings.TrimSpace(latex)
		if latex == "" {
			return
		}
		raw = append(raw, miniInlineSeg{Text: latex, IsMath: true})
	}

	var walk func(node rawPreviewNode)
	walk = func(node rawPreviewNode) {
		switch node.Type {
		case "text":
			bits, tc, hl := parseMiniRawMarks(node.Marks)
			if bits&miniMarkCode != 0 {
				// Inline code stays literal (never scan $...$ inside inline code).
				appendSeg(miniInlineSeg{Text: node.Text, Marks: bits, TextColor: tc, HighlightBg: hl})
				return
			}
			for _, seg := range scanMiniInlineDollarMath(node.Text) {
				if seg.IsMath {
					appendMath(seg.Text)
				} else {
					appendSeg(miniInlineSeg{Text: seg.Text, Marks: bits, TextColor: tc, HighlightBg: hl})
				}
			}
		case "hardBreak":
			appendSeg(miniInlineSeg{Text: " "})
		case "inlineMath":
			if latex, _ := node.Attrs["latex"].(string); strings.TrimSpace(latex) != "" {
				appendMath(latex)
			}
		case "noteLink":
			lbl, _ := node.Attrs["label"].(string)
			if strings.TrimSpace(lbl) == "" {
				lbl, _ = node.Attrs["rawTarget"].(string)
			}
			if strings.TrimSpace(lbl) != "" {
				appendSeg(miniInlineSeg{Text: strings.TrimSpace(lbl), Marks: miniMarkNoteLink})
			}
		default:
			for i, ch := range node.Content {
				if i > 0 && (ch.Type == "paragraph" || ch.Type == "heading") && len(raw) > 0 {
					appendSeg(miniInlineSeg{Text: " "})
				}
				walk(ch)
			}
		}
	}
	walk(n)

	return finalizeMiniInlineSegments(raw, maxRunes, prefix)
}

func parseMiniPlainWithInlineMath(s string, maxRunes int) (string, []miniInlineSeg) {
	return finalizeMiniInlineSegments(scanMiniInlineDollarMath(s), maxRunes, "")
}

func finalizeMiniInlineSegments(raw []miniInlineSeg, maxRunes int, prefix string) (string, []miniInlineSeg) {
	// Normalize whitespace inside plain segments while preserving boundary spacing around math and marks.
	norm := make([]miniInlineSeg, 0, len(raw))
	hasRich := false
	for _, seg := range raw {
		if seg.IsMath {
			if seg.Text != "" {
				hasRich = true
				norm = append(norm, seg)
			}
			continue
		}
		if seg.Marks != 0 || seg.TextColor != "" || seg.HighlightBg != "" {
			hasRich = true
		}
		collapsed := collapseMiniWhitespace(seg.Text)
		if collapsed == "" {
			continue
		}
		seg.Text = collapsed
		if len(norm) > 0 && !norm[len(norm)-1].IsMath {
			prev := norm[len(norm)-1].Text
			if strings.HasSuffix(prev, " ") && strings.HasPrefix(seg.Text, " ") {
				seg.Text = seg.Text[1:]
				if seg.Text == "" {
					continue
				}
			}
			if miniSegStyleEqual(norm[len(norm)-1], seg) {
				norm[len(norm)-1].Text += seg.Text
				continue
			}
		}
		norm = append(norm, seg)
	}
	// Trim outer leading/trailing spaces.
	for len(norm) > 0 && !norm[0].IsMath {
		norm[0].Text = strings.TrimLeft(norm[0].Text, " ")
		if norm[0].Text == "" {
			norm = norm[1:]
		} else {
			break
		}
	}
	for len(norm) > 0 && !norm[len(norm)-1].IsMath {
		norm[len(norm)-1].Text = strings.TrimRight(norm[len(norm)-1].Text, " ")
		if norm[len(norm)-1].Text == "" {
			norm = norm[:len(norm)-1]
		} else {
			break
		}
	}
	if len(norm) == 0 {
		return "", nil
	}

	var plain strings.Builder
	for _, seg := range norm {
		plain.WriteString(seg.Text)
	}
	plainStr := strings.TrimSpace(plain.String())
	if plainStr == "" {
		return "", nil
	}
	if !hasRich {
		if prefix != "" {
			return prefix + truncateRunes(plainStr, maxRunes), nil
		}
		return truncateRunes(plainStr, maxRunes), nil
	}

	// Truncate structured segments cleanly without ever slicing inside a LaTeX expression.
	var out []miniInlineSeg
	if prefix != "" {
		out = append(out, miniInlineSeg{Text: prefix})
	}
	rem := maxRunes
	truncated := false
	for _, seg := range norm {
		if rem <= 0 {
			truncated = true
			break
		}
		if seg.IsMath {
			out = append(out, seg)
			cost := max(2, min(10, utf8.RuneCountInString(seg.Text)/2))
			rem -= cost
			continue
		}
		rs := []rune(seg.Text)
		if len(rs) <= rem {
			out = append(out, seg)
			rem -= len(rs)
		} else {
			cut := strings.TrimRight(string(rs[:rem]), " ")
			if cut != "" {
				cp := seg
				cp.Text = cut + "…"
				out = append(out, cp)
			} else {
				out = append(out, miniInlineSeg{Text: "…"})
			}
			truncated = true
			rem = 0
			break
		}
	}
	if truncated && len(out) > 0 && out[len(out)-1].IsMath {
		out = append(out, miniInlineSeg{Text: "…"})
	}
	if prefix != "" {
		return prefix + truncateRunes(plainStr, maxRunes), out
	}
	return truncateRunes(plainStr, maxRunes), out
}

func collapseMiniWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		lastSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// scanMiniInlineDollarMath splits raw text nodes containing unparsed inline $...$ formulas
// (including "$K $" with a trailing space) while rejecting currency ($100, $100-$200, $5 and $10)
// and shell variables ($HOME/$USER).
func scanMiniInlineDollarMath(s string) []miniInlineSeg {
	if !strings.ContainsRune(s, '$') {
		if s == "" {
			return nil
		}
		return []miniInlineSeg{{Text: s}}
	}
	var out []miniInlineSeg
	var plain strings.Builder
	flushPlain := func() {
		if plain.Len() > 0 {
			out = append(out, miniInlineSeg{Text: plain.String()})
			plain.Reset()
		}
	}
	isASCIIAlnum := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
	}
	isPureCurrency := func(str string) bool {
		if str == "" {
			return false
		}
		hasDigit := false
		for i := 0; i < len(str); i++ {
			ch := str[i]
			if ch >= '0' && ch <= '9' {
				hasDigit = true
			} else if ch != '.' && ch != ',' {
				return false
			}
		}
		return hasDigit
	}

	n := len(s)
	for i := 0; i < n; {
		if s[i] == '$' && (i == 0 || (s[i-1] != '\\' && !isASCIIAlnum(s[i-1]))) &&
			i+1 < n && s[i+1] != '$' {
			closeIdx := -1
			for j := i + 1; j < n; j++ {
				if s[j] == '\n' || s[j] == '\r' {
					break
				}
				if s[j] == '\\' {
					j++
					continue
				}
				if s[j] == '$' {
					if j > i+1 && !(j+1 < n && (s[j+1] == '$' || isASCIIAlnum(s[j+1]) || s[j+1] == '{')) {
						closeIdx = j
					}
					break
				}
			}
			if closeIdx > i+1 {
				rawInner := s[i+1 : closeIdx]
				trimmed := strings.TrimSpace(rawInner)
				hasEdgeSpace := rawInner[0] == ' ' || rawInner[0] == '\t' || rawInner[len(rawInner)-1] == ' ' || rawInner[len(rawInner)-1] == '\t'
				valid := trimmed != "" && !isPureCurrency(trimmed)
				if valid && hasEdgeSpace {
					if trimmed[0] >= '0' && trimmed[0] <= '9' && strings.ContainsAny(trimmed, " \t") {
						valid = false
					} else if strings.ContainsAny(trimmed, " \t") && !strings.ContainsAny(trimmed, `\^_=<>+-*/{}`) {
						valid = false
					}
				}
				if valid {
					flushPlain()
					out = append(out, miniInlineSeg{Text: trimmed, IsMath: true})
					i = closeIdx + 1
					continue
				}
			}
		}
		plain.WriteByte(s[i])
		i++
	}
	flushPlain()
	return out
}

func miniIntAttr(attrs map[string]any, key string, fallback int) int {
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

func splitHomeExcerptLines(raw string, maxLines int) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || maxLines <= 0 {
		return nil
	}
	parts := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	out := make([]string, 0, min(len(parts), maxLines))
	for _, p := range parts {
		ln := strings.TrimSpace(p)
		if ln == "" {
			continue
		}
		out = append(out, truncateRunes(ln, 76))
		if len(out) >= maxLines {
			break
		}
	}
	return out
}

func calloutHueForVariant(variant string) string {
	switch strings.ToLower(strings.TrimSpace(variant)) {
	case "warn", "warning", "amber", "yellow":
		return "orange"
	case "tip", "success", "green":
		return "green"
	case "danger", "error", "red":
		return "red"
	case "purple", "quote":
		return "purple"
	case "neutral", "gray":
		return "gray"
	default:
		return "blue"
	}
}

type miniTextOpts struct {
	fontSize   float32
	lineHeight float32
	fontWeight int
	maxLines   int
	grow       bool
	compact    bool
	color      ui.Color
}

type miniMathObj struct {
	box    *renderers.MathBox
	scale  float32
	ascent float32
	padX   float32
}

func resolveMiniTextColor(spec string) (ui.Color, bool) {
	low := strings.ToLower(strings.TrimSpace(spec))
	if low == "" {
		return ui.Color{}, false
	}
	if col, ok := theme.TextColor(low); ok {
		return col, true
	}
	for _, fc := range theme.FontColors {
		if fc.Name == "" {
			continue
		}
		if strings.EqualFold(fmt.Sprintf("#%06x", fc.Hex), low) {
			if col, ok := theme.TextColor(fc.Name); ok {
				return col, true
			}
		}
	}
	if col, ok := parseMiniHexColor(low); ok {
		return theme.Lift(col, 4.5), true
	}
	return ui.Color{}, false
}

func resolveMiniHighlightColor(spec string) ui.Color {
	low := strings.ToLower(strings.TrimSpace(spec))
	if col, ok := theme.BgColor(low); ok {
		return col
	}
	if col, ok := parseMiniHexColor(low); ok {
		if !theme.Dark() {
			return col
		}
		return theme.Mark(col)
	}
	if col, ok := theme.BgColor("light-yellow"); ok {
		return col
	}
	return theme.Selection()
}

func parseMiniHexColor(s string) (ui.Color, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(h) != 3 && len(h) != 6 {
		return ui.Color{}, false
	}
	var vals [6]uint8
	for i := 0; i < len(h); i++ {
		ch := h[i]
		switch {
		case '0' <= ch && ch <= '9':
			vals[i] = ch - '0'
		case 'a' <= ch && ch <= 'f':
			vals[i] = ch - 'a' + 10
		case 'A' <= ch && ch <= 'F':
			vals[i] = ch - 'A' + 10
		default:
			return ui.Color{}, false
		}
	}
	if len(h) == 3 {
		return ui.Color{R: vals[0] * 17, G: vals[1] * 17, B: vals[2] * 17, A: 255}, true
	}
	return ui.Color{R: vals[0]<<4 | vals[1], G: vals[2]<<4 | vals[3], B: vals[4]<<4 | vals[5], A: 255}, true
}

func (a *App) renderMiniTextBlock(c *ui.Context, key, plain string, inlines []miniInlineSeg, opts miniTextOpts) {
	if len(inlines) == 0 {
		kc := c
		if key != "" {
			kc = c.Key(key)
		}
		t := ui.Text(kc, plain)
		if opts.maxLines == 1 {
			t.SingleLine()
		} else if opts.maxLines > 1 {
			t.MaxLines(opts.maxLines)
		}
		if opts.grow {
			t.Grow(1).MinWidth(0)
		} else {
			t.Shrink(0)
		}
		t.Font(theme.UIFamily()).FontSize(opts.fontSize)
		if opts.fontWeight > 0 {
			t.FontWeight(opts.fontWeight)
		}
		if opts.lineHeight > 0 {
			t.FixedLineHeight(opts.lineHeight)
		}
		t.TextColor(opts.color)
		return
	}

	spans := make([]ui.Span, 0, len(inlines))
	mathObjs := make(map[int]miniMathObj, 4)
	runeOff := 0
	maxObjW := float32(170)
	if opts.compact {
		maxObjW = 105
	}
	mathFontSize := opts.fontSize * 1.06
	for _, seg := range inlines {
		if !seg.IsMath {
			if seg.Text == "" {
				continue
			}
			sp := ui.Span{Text: seg.Text}
			if seg.Marks&miniMarkBold != 0 {
				sp.Weight = 600
				if seg.TextColor == "" && seg.Marks&(miniMarkLink|miniMarkNoteLink|miniMarkCode) == 0 {
					sp.Color = design.Alpha(design.ColorForeground(), 0.90)
				}
			}
			if seg.Marks&miniMarkItalic != 0 {
				sp.Italic = true
			}
			if seg.Marks&miniMarkStrike != 0 {
				sp.Strikethrough = true
			}
			if seg.Marks&miniMarkUnderline != 0 {
				sp.Underline = true
			}
			if seg.Marks&miniMarkCode != 0 {
				sp.Font = theme.MonoFamily()
				sp.Size = max(7.5, opts.fontSize-0.5)
				sp.Color = theme.CodeText()
				sp.Background = theme.CodeBg()
				sp.Radius = 2.5
				sp.PaddingX = 2.5
			}
			if seg.Marks&miniMarkLink != 0 {
				sp.Color = design.ColorBrandAccent()
				sp.Underline = true
			}
			if seg.Marks&miniMarkNoteLink != 0 {
				sp.Color = design.ColorBrandAccent()
				sp.Background = design.Alpha(design.ColorBrandAccent(), 0.08)
				sp.Radius = 2.5
				sp.PaddingX = 2
			}
			if seg.TextColor != "" {
				if col, ok := resolveMiniTextColor(seg.TextColor); ok {
					sp.Color = col
				}
			}
			if seg.HighlightBg != "" {
				sp.Background = resolveMiniHighlightColor(seg.HighlightBg)
				sp.Radius = 2
				sp.PaddingX = 1.5
			}
			spans = append(spans, sp)
			runeOff += utf8.RuneCountInString(seg.Text)
			continue
		}
		box := a.renderer.LayoutMathCached(seg.Text, mathFontSize, false)
		if box == nil || box.Width <= 0 {
			continue
		}
		const padX float32 = 1.5
		scale := float32(1)
		if box.Width > maxObjW-2*padX {
			scale = max(0.55, (maxObjW-2*padX)/box.Width)
		}
		objW := max(float32(5), min(maxObjW, box.Width*scale+2*padX))
		objH := max(opts.fontSize*0.72, box.Ascent*scale+0.5)
		objD := max(float32(1.5), box.Descent*scale+0.5)
		mathObjs[runeOff] = miniMathObj{
			box:    box,
			scale:  scale,
			ascent: objH,
			padX:   padX,
		}
		spans = append(spans, ui.Span{
			Text:          "\uFFFC",
			ObjectWidth:   objW,
			ObjectHeight:  objH,
			ObjectDescent: objD,
		})
		runeOff++
	}
	if len(spans) == 0 {
		return
	}

	kc := c
	if key != "" {
		kc = c.Key(key)
	}
	rt := ui.RichText(kc, spans...)
	if opts.maxLines == 1 {
		rt.SingleLine()
	} else if opts.maxLines > 1 {
		rt.MaxLines(opts.maxLines)
	}
	if opts.grow {
		rt.Grow(1).MinWidth(0)
	} else {
		rt.Shrink(0)
	}
	rt.Font(theme.UIFamily()).FontSize(opts.fontSize)
	if opts.fontWeight > 0 {
		rt.FontWeight(opts.fontWeight)
	}
	if opts.lineHeight > 0 && opts.fontSize > 0 {
		rt.LineHeight(opts.lineHeight / opts.fontSize)
	}
	ink := opts.color
	rt.TextColor(ink)
	if len(mathObjs) > 0 {
		rt.DrawObjects(func(p *ui.Painter, at int, r ui.Rect) {
			obj, ok := mathObjs[at]
			if !ok || obj.box == nil {
				return
			}
			drawX := r.X + obj.padX
			baselineY := r.Y + obj.ascent
			p.Clip(r, 0, func() {
				if obj.scale != 1 {
					p.Transform(ui.Scaling(obj.scale, obj.scale), drawX, baselineY, func() {
						renderers.PaintMathBox(p, obj.box, drawX, baselineY, ink)
					})
				} else {
					renderers.PaintMathBox(p, obj.box, drawX, baselineY, ink)
				}
			})
		})
	}
}

func (a *App) renderMiniMathBlock(c *ui.Context, key, latex string, compact bool) {
	baseFontSize := float32(11.5)
	padX, padY := float32(8), float32(5)
	minH, maxH := float32(22), float32(46)
	estW := float32(220)
	if compact {
		baseFontSize = 9.5
		padX, padY = 5, 3
		minH, maxH = 17, 30
		estW = 130
	}

	box := a.renderer.LayoutMathCached(latex, baseFontSize, true)
	frame := ui.Box(c.Key(key)).
		FillWidth().
		Shrink(0).
		Radius(4).
		Background(design.Alpha(design.ColorMuted(), 0.55)).
		Clip()

	frameW := frame.Bounds().W
	if frameW <= 0 {
		frameW = estW
	}
	estAvailW := max(float32(24), frameW-2*padX)
	estScale := float32(1)
	if box != nil && box.Width > estAvailW && box.Width > 0 {
		estScale = max(0.45, estAvailW/box.Width)
	}
	frameH := minH
	if box != nil {
		frameH = clampF32(box.Height()*estScale+2*padY, minH, maxH)
	}
	frame.Height(frameH)

	ink := design.ColorForeground()
	frame.Draw(func(p *ui.Painter, r ui.Rect) {
		if box == nil || r.W <= 2 || r.H <= 2 {
			return
		}
		availW := max(float32(1), r.W-2*padX)
		availH := max(float32(1), r.H-2*padY)
		scale := float32(1)
		if box.Width > availW && box.Width > 0 {
			scale = min(scale, availW/box.Width)
		}
		if box.Height() > availH && box.Height() > 0 {
			scale = min(scale, availH/box.Height())
		}
		if scale < 0.42 {
			scale = 0.42
		}
		drawW := box.Width * scale
		drawH := box.Height() * scale
		drawX := r.X + padX + max(float32(0), (availW-drawW)/2)
		baselineY := r.Y + padY + (availH-drawH)/2 + box.Ascent*scale
		p.Clip(r, 4, func() {
			if scale != 1 {
				p.Transform(ui.Scaling(scale, scale), drawX, baselineY, func() {
					renderers.PaintMathBox(p, box, drawX, baselineY, ink)
				})
			} else {
				renderers.PaintMathBox(p, box, drawX, baselineY, ink)
			}
		})
	})
}

func (a *App) renderMiniNoteBlocks(
	c *ui.Context,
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
			a.renderMiniTextBlock(c, k, b.Text, b.Inlines, miniTextOpts{
				fontSize:   fs,
				lineHeight: fs * 1.35,
				fontWeight: 600,
				maxLines:   1,
				compact:    compact,
				color:      design.Alpha(design.ColorForeground(), 0.92),
			})
			shown++

		case miniParagraph:
			txt := b.Text
			if compact && len(b.Inlines) == 0 {
				txt = truncateRunes(txt, 72)
			}
			a.renderMiniTextBlock(c, k, txt, b.Inlines, miniTextOpts{
				fontSize:   bodySize,
				lineHeight: bodySize * 1.48,
				maxLines:   2,
				compact:    compact,
				color:      design.ColorMutedForeground(),
			})
			shown++

		case miniBullet:
			ui.Row(c.Key(k)).FillWidth().Shrink(0).Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(3, 3).Radius(1.5).Background(theme.TextPlaceholder()).Shrink(0)
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.4,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      design.ColorMutedForeground(),
				})
			})
			shown++

		case miniOrdered:
			ui.Row(c.Key(k)).FillWidth().Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, b.Variant).
					SingleLine().
					Shrink(0).
					Font(theme.UIFamily()).
					FontSize(bodySize - 0.5).
					FixedLineHeight((bodySize - 0.5) * 1.4).
					TextColor(design.ColorPlaceholder())
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.4,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      design.ColorMutedForeground(),
				})
			})
			shown++

		case miniTask:
			ui.Row(c.Key(k)).FillWidth().Shrink(0).Gap(5).AlignItems(ui.Center).Children(func() {
				box := ui.Box(c).Size(8, 8).Radius(2).Center().Shrink(0)
				if b.Checked {
					box.Background(design.ColorBrandAccent()).Children(func() {
						design.Icon(c, "todo-check", 6, design.ColorBrandAccentForeground())
					})
				} else {
					box.Border(0.75, theme.TodoBox())
				}
				txtCol := design.ColorMutedForeground()
				if b.Checked {
					txtCol = theme.TodoDone()
				}
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.4,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      txtCol,
				})
			})
			shown++

		case miniQuote:
			ui.Row(c.Key(k)).FillWidth().Shrink(0).Gap(6).AlignItems(ui.Stretch).Padding(1, 0).Children(func() {
				ui.Box(c).Width(2).Radius(1).Background(theme.QuoteBar()).Shrink(0)
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.4,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      design.ColorMutedForeground(),
				})
			})
			shown++

		case miniCallout:
			hue := calloutHueForVariant(b.Variant)
			bg, okBg := theme.CalloutBg("light-" + hue)
			if !okBg {
				bg = design.ColorMuted()
			}
			borderCol, okBd := theme.CalloutBorder(hue)
			if !okBd {
				borderCol = design.ColorBorder()
			}
			accentCol, okAc := theme.CalloutBorderSwatch(hue)
			if !okAc {
				accentCol = design.ColorBrandAccent()
			}
			ui.Row(c.Key(k)).FillWidth().Shrink(0).Padding(4, 6).Gap(5).Radius(5).
				Background(bg).Border(0.5, borderCol).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(2.5, 10).Radius(1.25).Background(accentCol).Shrink(0)
				a.renderMiniTextBlock(c, "", b.Text, b.Inlines, miniTextOpts{
					fontSize:   bodySize - 0.5,
					lineHeight: (bodySize - 0.5) * 1.35,
					maxLines:   1,
					grow:       true,
					compact:    compact,
					color:      design.ColorForeground(),
				})
			})
			shown++

		case miniCode:
			ui.Column(c.Key(k)).FillWidth().Shrink(0).Padding(4, 6).Radius(5).
				Background(theme.CodeBg()).Border(0.5, theme.CodeBorder()).Children(func() {
				ui.Text(c, b.Text).
					MaxLines(2).
					Font(theme.MonoFamily()).
					FontSize(8).
					FixedLineHeight(11).
					TextColor(theme.CodeText())
			})
			shown++

		case miniMermaid:
			layout := a.renderer.LayoutMermaidCached(b.Text)
			if layout == nil || layout.Diagram.Error != "" || layout.Width <= 0 || layout.Height <= 0 {
				lines := splitHomeExcerptLines(b.Text, 2)
				ui.Column(c.Key(k)).FillWidth().Shrink(0).Padding(4, 6).Radius(5).
					Background(theme.CodeBg()).Border(0.5, theme.CodeBorder()).Children(func() {
					ui.Text(c, truncateRunes(strings.Join(lines, "\n"), 64)).
						MaxLines(2).
						Font(theme.MonoFamily()).
						FontSize(8).
						FixedLineHeight(11).
						TextColor(theme.CodeText())
				})
				shown++
				continue
			}
			diagH := float32(52)
			pad := float32(5)
			if compact {
				diagH = 34
				pad = 3
			}
			dark := theme.Dark()
			ui.Box(c.Key(k)).FillWidth().Height(diagH).Shrink(0).Radius(5).
				Background(design.Alpha(design.ColorMuted(), 0.45)).
				Border(0.5, design.ColorBorder()).
				Clip().
				Draw(func(p *ui.Painter, r ui.Rect) {
					availW := max(1, r.W-2*pad)
					availH := max(1, r.H-2*pad)
					scale := min(availW/layout.Width, availH/layout.Height)
					if scale > 1 {
						scale = 1
					}
					dw := layout.Width * scale
					dh := layout.Height * scale
					dst := ui.Rect{
						X: r.X + pad + (availW-dw)/2,
						Y: r.Y + pad + (availH-dh)/2,
						W: dw,
						H: dh,
					}
					p.Clip(r, 5, func() {
						renderers.PaintMermaidLayout(p, dst, dark, layout)
					})
				})
			shown++

		case miniTable:
			rows := max(b.TableRows, 2)
			cols := max(b.TableCols, 2)
			rowUnit := float32(12)
			if compact {
				rows = min(rows, 2)
				rowUnit = 10
			}
			tableH := float32(rows)*rowUnit + 2
			cells := b.TableCells
			hdrFill := theme.TableHeader()
			ruleCol := theme.TableLine()
			hdrInk := design.ColorForeground()
			cellInk := design.ColorMutedForeground()
			ui.Box(c.Key(k)).FillWidth().Height(tableH).Shrink(0).Radius(4).Clip().
				Draw(func(p *ui.Painter, r ui.Rect) {
					rowH := r.H / float32(rows)
					colW := r.W / float32(cols)
					p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: rowH}, hdrFill, 0)
					p.Stroke(r, ruleCol, 4, 0.75)
					for ri := 1; ri < rows; ri++ {
						y := r.Y + float32(ri)*rowH
						p.Line(r.X, y, r.X+r.W, y, 0.5, ruleCol)
					}
					for ci := 1; ci < cols; ci++ {
						x := r.X + float32(ci)*colW
						p.Line(x, r.Y, x, r.Y+r.H, 0.5, ruleCol)
					}
					for ri := 0; ri < rows && ri < len(cells); ri++ {
						for ci := 0; ci < cols && ci < len(cells[ri]); ci++ {
							val := strings.TrimSpace(cells[ri][ci])
							if val == "" {
								continue
							}
							col := cellInk
							if ri == 0 {
								col = hdrInk
							}
							p.Text(r.X+float32(ci)*colW+4, r.Y+float32(ri)*rowH+1.5, val, 7.2, col)
						}
					}
				})
			shown++

		case miniImage:
			imgH := float32(54)
			if compact {
				imgH = 30
			}
			a.renderMiniImageThumb(c, k, b.BlobHash, imgH)
			shown++

		case miniMath:
			a.renderMiniMathBlock(c, k, b.Text, compact)
			shown++

		case miniWhiteboard:
			ui.Row(c.Key(k)).FillWidth().Shrink(0).Padding(4, 6).Gap(4).Radius(5).
				Background(design.ColorMuted()).Border(0.5, design.ColorBorder()).AlignItems(ui.Center).Children(func() {
				design.Icon(c, "board", 9.5, design.ColorMutedForeground())
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(8.5).
					TextColor(design.ColorMutedForeground())
			})
			shown++

		case miniAttachment:
			ui.Row(c.Key(k)).FillWidth().Shrink(0).Padding(3, 6).Gap(4).Radius(4).
				Background(design.ColorMuted()).Border(0.5, design.ColorBorder()).AlignItems(ui.Center).Children(func() {
				design.Icon(c, "paperclip", 9, design.ColorMutedForeground())
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(8.5).
					TextColor(design.ColorMutedForeground())
			})
			shown++

		case miniCollection:
			ui.Row(c.Key(k)).FillWidth().Shrink(0).Padding(3.5, 6).Gap(4).Radius(5).
				Background(design.Alpha(design.ColorBrandAccent(), 0.08)).
				Border(0.5, design.Alpha(design.ColorBrandAccent(), 0.22)).
				AlignItems(ui.Center).Children(func() {
				design.Icon(c, "layers", 9, design.ColorBrandAccent())
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(8.5).
					FontWeight(500).
					TextColor(design.ColorForeground())
			})
			shown++

		case miniHTML:
			a.renderMiniHTMLBlock(c, k, b, compact)
			shown++

		case miniDivider:
			ui.Box(c.Key(k)).FillWidth().Height(0.5).Shrink(0).Margin(2, 0).Background(theme.LineDivider())
			shown++
		}
	}
}

func (a *App) renderMiniImageThumb(c *ui.Context, key, blobHash string, h float32) {
	bmp := a.st.GetBlobBitmap(blobHash, 320)
	box := ui.Box(c.Key(key)).
		FillWidth().
		Height(h).
		Shrink(0).
		Radius(6).
		Background(design.ColorMuted()).
		Border(0.5, design.ColorBorder()).
		Clip()
	box.Children(func() {
		if bmp != nil {
			ui.Image(c, bmp).Fill().Fit(ui.Cover)
		} else {
			ui.Row(c).Fill().Center().Children(func() {
				design.Icon(c, "image", 13, design.ColorMutedForeground())
			})
		}
	})
}

func (a *App) renderMiniHTMLBlock(c *ui.Context, key string, b miniBlock, compact bool) {
	if bmp := a.lookupHTMLSnapshotBitmap(b.HTMLHash, theme.Dark()); bmp != nil {
		snapH := float32(68)
		pad := float32(3)
		if compact {
			snapH = 38
			pad = 2
		}
		ui.Box(c.Key(key)).
			FillWidth().
			Height(snapH).
			Shrink(0).
			Padding(pad).
			Radius(5).
			Background(design.ColorSurfaceCard()).
			Border(0.5, design.ColorBorder()).
			Clip().
			Center().
			Children(func() {
				ui.Image(c, bmp).Fill().Fit(ui.Contain)
			})
		return
	}

	// Native miniature card fallback when no Retina PNG snapshot has been captured yet
	// (never-opened notes, theme switch before revisit, or headless rendering).
	padV, padH := float32(4.5), float32(6)
	titleSize := float32(8.5)
	subSize := float32(7.8)
	if compact {
		padV, padH = 3, 5
		titleSize = 7.8
		subSize = 7.2
	}
	ui.Column(c.Key(key)).
		FillWidth().
		Shrink(0).
		Padding(padV, padH).
		Gap(2.5).
		Radius(5).
		Background(design.Alpha(design.ColorMuted(), 0.45)).
		Border(0.5, design.ColorBorder()).
		Clip().
		Children(func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				design.Icon(c, "code", 9, design.ColorBrandAccent())
				ui.Text(c, b.Text).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(titleSize).
					FontWeight(500).
					FixedLineHeight(titleSize * 1.35).
					TextColor(design.ColorForeground())
			})
			if len(b.TableCells) > 0 && b.TableCols > 0 && !compact {
				rows := min(len(b.TableCells), 2)
				cols := b.TableCols
				tableH := float32(rows)*10.5 + 2
				cells := b.TableCells
				hdrFill := theme.TableHeader()
				ruleCol := theme.TableLine()
				hdrInk := design.ColorForeground()
				cellInk := design.ColorMutedForeground()
				ui.Box(c).FillWidth().Height(tableH).Shrink(0).Radius(3).Clip().
					Draw(func(p *ui.Painter, r ui.Rect) {
						rowH := r.H / float32(rows)
						colW := r.W / float32(cols)
						p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: rowH}, hdrFill, 0)
						p.Stroke(r, ruleCol, 3, 0.5)
						for ri := 1; ri < rows; ri++ {
							y := r.Y + float32(ri)*rowH
							p.Line(r.X, y, r.X+r.W, y, 0.5, ruleCol)
						}
						for ci := 1; ci < cols; ci++ {
							x := r.X + float32(ci)*colW
							p.Line(x, r.Y, x, r.Y+r.H, 0.5, ruleCol)
						}
						for ri := 0; ri < rows; ri++ {
							for ci := 0; ci < cols && ci < len(cells[ri]); ci++ {
								val := strings.TrimSpace(cells[ri][ci])
								if val == "" {
									continue
								}
								col := cellInk
								if ri == 0 {
									col = hdrInk
								}
								p.Text(r.X+float32(ci)*colW+3, r.Y+float32(ri)*rowH+1.2, val, 6.8, col)
							}
						}
					})
			} else if strings.TrimSpace(b.Variant) != "" {
				ui.Text(c, b.Variant).
					MaxLines(1).
					Font(theme.UIFamily()).
					FontSize(subSize).
					FixedLineHeight(subSize * 1.35).
					TextColor(design.ColorMutedForeground())
			}
		})
}

// --- 9. Live Whiteboard Thumbnail SVG Resolver & Dark-Mode Color Adapter ---

func (a *App) resolveHomeWhiteboardThumbSVG(doc state.DocItem, dark bool) *ui.SVG {
	rawSVG := strings.TrimSpace(doc.ThumbnailSVG)
	if rawSVG == "" {
		rawSVG = a.getOrGenerateHomeWhiteboardSVG(doc.ID, doc.UpdatedAt)
	}
	if rawSVG == "" {
		return nil
	}
	return a.ParsedWhiteboardThumbSVGVersioned(doc.ID, doc.UpdatedAt, rawSVG, dark, adaptHomeWhiteboardSVGForDark)
}

func (hs *homeViewState) isWhiteboardThumbLoading(wbID string) bool {
	if hs == nil || wbID == "" {
		return false
	}
	hs.wbSceneMu.Lock()
	_, loading := hs.wbThumbLoading[wbID]
	hs.wbSceneMu.Unlock()
	return loading
}

func (hs *homeViewState) touchWBThumbLRULocked(id string) {
	n := len(hs.wbThumbLRU)
	if n > 0 && hs.wbThumbLRU[n-1] == id {
		return
	}
	for i := n - 2; i >= 0; i-- {
		if hs.wbThumbLRU[i] == id {
			copy(hs.wbThumbLRU[i:], hs.wbThumbLRU[i+1:])
			hs.wbThumbLRU[n-1] = id
			return
		}
	}
	hs.wbThumbLRU = append(hs.wbThumbLRU, id)
}

func (hs *homeViewState) putWBThumbLRULocked(id string, entry wbThumbEntry) {
	if hs.wbThumbRaw == nil {
		hs.wbThumbRaw = make(map[string]wbThumbEntry, wbThumbCacheCap)
	}
	hs.wbThumbRaw[id] = entry
	hs.touchWBThumbLRULocked(id)
	for len(hs.wbThumbLRU) > wbThumbCacheCap {
		evict := hs.wbThumbLRU[0]
		copy(hs.wbThumbLRU, hs.wbThumbLRU[1:])
		hs.wbThumbLRU[len(hs.wbThumbLRU)-1] = ""
		hs.wbThumbLRU = hs.wbThumbLRU[:len(hs.wbThumbLRU)-1]
		delete(hs.wbThumbRaw, evict)
	}
}

func (a *App) getOrGenerateHomeWhiteboardSVG(wbID string, updatedAt int64) string {
	id := strings.TrimSpace(wbID)
	if id == "" {
		return ""
	}
	hs := a.homeState()
	hs.wbSceneMu.Lock()
	if cached, ok := hs.wbThumbRaw[id]; ok && cached.UpdatedAt == updatedAt {
		hs.touchWBThumbLRULocked(id)
		hs.wbSceneMu.Unlock()
		return cached.RawSVG
	}
	if loadingVer, loading := hs.wbThumbLoading[id]; loading && loadingVer == updatedAt {
		stale := hs.wbThumbRaw[id].RawSVG
		hs.wbSceneMu.Unlock()
		return stale
	}
	stale := hs.wbThumbRaw[id].RawSVG
	var ops *noteops.Service
	if a.st != nil {
		ops = a.st.NoteOps()
	}
	if ops == nil {
		hs.wbSceneMu.Unlock()
		return stale
	}
	if hs.wbThumbLoading == nil {
		hs.wbThumbLoading = make(map[string]int64)
	}
	if hs.wbThumbSem == nil {
		hs.wbThumbSem = make(chan struct{}, homeWBThumbConcurrency)
	}
	hs.wbThumbLoading[id] = updatedAt
	sem := hs.wbThumbSem
	gen := hs.wbThumbGen
	hs.wbSceneMu.Unlock()

	go func() {
		if sem != nil {
			sem <- struct{}{}
			defer func() { <-sem }()
		}
		hs.wbSceneMu.Lock()
		staleGen := hs.wbThumbGen != gen
		hs.wbSceneMu.Unlock()
		if staleGen {
			return
		}
		svg := a.buildWhiteboardThumbnailSVGFromDB(id)
		hs.wbSceneMu.Lock()
		if hs.wbThumbGen != gen {
			hs.wbSceneMu.Unlock()
			return
		}
		if hs.wbThumbLoading[id] == updatedAt {
			delete(hs.wbThumbLoading, id)
		}
		hs.putWBThumbLRULocked(id, wbThumbEntry{UpdatedAt: updatedAt, RawSVG: svg})
		hs.wbSceneMu.Unlock()
		if a.st != nil {
			a.st.InvalidateCoalesced(state.InvalidateMain, "")
		}
	}()

	return stale
}

// preloadHomeWhiteboardThumbSync synchronously computes and caches a whiteboard's
// SceneToThumbnailSVG for deterministic headless rendering and tests.
func (a *App) preloadHomeWhiteboardThumbSync(wbID string) string {
	id := strings.TrimSpace(wbID)
	if id == "" {
		return ""
	}
	var updatedAt int64
	if sum, ok := a.st.FindWhiteboard(id); ok {
		updatedAt = sum.UpdatedAt
	}
	svg := a.buildWhiteboardThumbnailSVGFromDB(id)
	hs := a.homeState()
	hs.wbSceneMu.Lock()
	hs.putWBThumbLRULocked(id, wbThumbEntry{UpdatedAt: updatedAt, RawSVG: svg})
	hs.wbSceneMu.Unlock()
	return svg
}

func (a *App) buildWhiteboardThumbnailSVGFromDB(wbID string) string {
	ops := a.st.NoteOps()
	if ops == nil {
		return ""
	}
	wb, err := ops.GetWhiteboard(context.Background(), wbID)
	if err != nil || wb == nil {
		return ""
	}
	if strings.TrimSpace(wb.ThumbnailSVG) != "" {
		return strings.TrimSpace(wb.ThumbnailSVG)
	}
	scene := whiteboard.ParseScene(wb.SceneJSON)
	if len(scene.Elements) == 0 {
		return ""
	}
	return whiteboard.SceneToThumbnailSVG(scene, a.sceneNoteSummaries(scene))
}

// sceneNoteSummaries resolves only the live note summaries referenced by ElementNoteCard items
// in scene using O(1) AppState.FindNote lookups (lazily falling back to snap.HiddenNotes only
// when a referenced note is absent from the foreground index while hidden items are unlocked).
func (a *App) sceneNoteSummaries(scene whiteboard.Scene) map[string]noteops.NoteSummary {
	if a == nil || a.st == nil || len(scene.Elements) == 0 {
		return nil
	}
	var notesByID map[string]noteops.NoteSummary
	var hiddenChecked bool
	var hiddenByID map[string]noteops.NoteSummary
	for i := range scene.Elements {
		el := &scene.Elements[i]
		if el.Type != whiteboard.ElementNoteCard || el.NoteID == "" {
			continue
		}
		noteID := el.NoteID
		if notesByID != nil {
			if _, seen := notesByID[noteID]; seen {
				continue
			}
		}
		if n, ok := a.st.FindNote(noteID); ok {
			if notesByID == nil {
				notesByID = make(map[string]noteops.NoteSummary, 4)
			}
			notesByID[noteID] = n
			continue
		}
		if !hiddenChecked {
			hiddenChecked = true
			snap := a.st.Snapshot()
			if snap.IncludesHidden && len(snap.HiddenNotes) > 0 {
				hiddenByID = make(map[string]noteops.NoteSummary, len(snap.HiddenNotes))
				for _, hn := range snap.HiddenNotes {
					hiddenByID[hn.ID] = hn
				}
			}
		}
		if n, ok := hiddenByID[noteID]; ok {
			if notesByID == nil {
				notesByID = make(map[string]noteops.NoteSummary, 4)
			}
			notesByID[noteID] = n
		}
	}
	return notesByID
}

// adaptHomeWhiteboardSVGForDark remaps Mote Light whiteboard strokes, pastel fills,
// and sticky-note tones onto Dark-calibrated palette hues so SVG thumbnails read crisply in Dark mode.
func adaptHomeWhiteboardSVGForDark(svg string) string {
	return homeWhiteboardDarkReplacer.Replace(svg)
}

var homeWhiteboardDarkReplacer = strings.NewReplacer(
	// Ink & muted text
	"#0a0a0a", "#fafafa",
	"#0A0A0A", "#fafafa",
	"#171717", "#f5f5f5",
	"#1f2225", "#f5f5f5",
	"#1F2225", "#f5f5f5",
	"#737373", "#a1a1a1",
	"#64748b", "#94a3b8",
	"#64748B", "#94a3b8",
	// Borders
	"#e5e5e5", "#3a3a40",
	"#E5E5E5", "#3a3a40",
	"#dcdcdc", "#3f3f46",
	"#DCDCDC", "#3f3f46",
	// Accent strokes
	"#336df4", "#60a5fa",
	"#336DF4", "#60a5fa",
	"#10b981", "#34d399",
	"#10B981", "#34d399",
	"#d97706", "#fbbf24",
	"#D97706", "#fbbf24",
	"#e11d48", "#fb7185",
	"#E11D48", "#fb7185",
	"#7c3aed", "#a78bfa",
	"#7C3AED", "#a78bfa",
	// Calm pastel fills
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
	// Sticky note borders & text
	"#e8d896", "#5d502b",
	"#E8D896", "#5d502b",
	"#3f3415", "#f5e7b5",
	"#b2dfc6", "#315744",
	"#B2DFC6", "#315744",
	"#193b29", "#c5edd6",
	"#b5d4f5", "#314f73",
	"#B5D4F5", "#314f73",
	"#1a3454", "#c7e0fc",
	"#efc0c9", "#633743",
	"#EFC0C9", "#633743",
	"#4c1d28", "#f7cad3",
	"#dcd5c6", "#4e4941",
	"#DCD5C6", "#4e4941",
	"#332f28", "#e6dfd3",
)

func formatEmptyCodePreviewLabel(normLang, rawLang string) string {
	key := strings.ToLower(strings.TrimSpace(normLang))
	if key == "" {
		key = strings.ToLower(strings.TrimSpace(rawLang))
	}
	switch key {
	case "", "plain", "plaintext", "text", "txt":
		return "Empty code block"
	case "mermaid":
		return "Mermaid diagram"
	case "go", "golang":
		return "Go code"
	case "js", "javascript":
		return "JavaScript code"
	case "ts", "typescript":
		return "TypeScript code"
	case "jsx":
		return "JSX code"
	case "tsx":
		return "TSX code"
	case "py", "python":
		return "Python code"
	case "rs", "rust":
		return "Rust code"
	case "sql":
		return "SQL code"
	case "html":
		return "HTML code"
	case "css":
		return "CSS code"
	case "scss":
		return "SCSS code"
	case "json":
		return "JSON code"
	case "yaml", "yml":
		return "YAML code"
	case "toml":
		return "TOML code"
	case "xml":
		return "XML code"
	case "sh", "bash", "zsh", "shell":
		return "Shell code"
	case "c":
		return "C code"
	case "cpp", "c++":
		return "C++ code"
	case "csharp", "cs", "c#":
		return "C# code"
	case "md", "markdown":
		return "Markdown code"
	}
	for i, r := range key {
		return strings.ToUpper(string(r)) + key[i+len(string(r)):] + " code"
	}
	return "Empty code block"
}
