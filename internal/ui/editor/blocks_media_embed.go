package editor

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

// --- Horizontal Rule (design.Separator) ---

func (e *BlockEditor) renderHorizontalRule(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	hr := ui.Box(c.Key("hr-" + blk.ID)).PaddingY(10)
	if !props.ReadOnly {
		hr.Cursor(ui.CursorPointer)
	}
	hr.Children(func() {
		design.Separator(c)
	})
}

// --- Shared Block State Card, Corner Action Pill & Lightbox Helpers ---

type blockStateCardOpts struct {
	key        string
	radius     float32
	bg         ui.Color
	border     ui.Color
	dashed     bool
	height     float32
	minWidth   float32
	padV       float32
	padH       float32
	gap        float32
	justify    ui.Align
	fillWidth  bool
	hoverTint  bool
	pointerCur bool
}

func renderBlockStateCard(c *ui.Context, o blockStateCardOpts) ui.Element {
	if o.radius <= 0 {
		o.radius = design.SurfaceRadiusBlock()
	}
	if o.bg == (ui.Color{}) {
		o.bg = design.ColorSurfaceSubtle()
	}
	if o.border == (ui.Color{}) {
		if o.dashed {
			o.border = design.ColorBorder()
		} else {
			o.border = design.ColorSurfaceRim()
		}
	}
	if o.justify == 0 {
		o.justify = ui.Center
	}
	el := ui.Row(c.Key(o.key)).
		Background(o.bg).
		Border(1, o.border).
		Radius(o.radius).
		Justify(o.justify).
		AlignItems(ui.Center).
		Gap(o.gap).
		Padding(o.padV, o.padH).
		Transition(design.WithMotion(c, design.TransitionColors()))
	if o.dashed {
		el.BorderStyle(ui.BorderDashed)
	}
	if o.fillWidth {
		el.FillWidth()
	}
	if o.height > 0 {
		el.Height(o.height)
	}
	if o.minWidth > 0 {
		el.MinWidth(o.minWidth)
	}
	if o.pointerCur {
		el.Cursor(ui.CursorPointer)
	}
	if o.hoverTint && el.Hovered() {
		el.Background(design.ColorWashHover())
	}
	return el
}

func renderBlockCornerPill(c *ui.Context, key string, visible bool, renderBtns func(btnR float32)) {
	renderBlockCornerPillAt(c, key, visible, false, renderBtns)
}

func renderBlockCornerPillAt(c *ui.Context, key string, visible, alignLeft bool, renderBtns func(btnR float32)) {
	pillR := design.SurfaceRadiusPopover()
	btnR := design.InnerRadius(pillR, 3)
	op := float32(0)
	if visible {
		op = 1
	}
	bar := ui.Row(c.Key(key)).
		Absolute().
		Top(8)
	if alignLeft {
		bar.Left(8)
	} else {
		bar.Right(8)
	}
	bar.ZIndex(10).
		Padding(3).
		Gap(2).
		AlignItems(ui.Center).
		IgnoreInput(!visible).
		AccessHidden(!visible)
	curOp := op
	if !c.Preferences().ReduceMotion && !c.Instant() {
		curOp = bar.AnimateTo("pill-op", op, design.AnimMicro)
	}
	bar.Opacity(curOp)
	if curOp <= 0.01 && !visible {
		return
	}
	design.ApplyLiquidGlass(c, bar, design.GlassPopover, pillR)
	bar.Children(func() {
		design.InRaised(func() {
			renderBtns(btnR)
		})
	})
}

type blockLightboxOpts struct {
	prefix       string
	title        string
	leadingIcon  string
	closeLabel   string
	width        float32
	maxWidth     float32
	onClose      func()
	extraActions func(c *ui.Context)
	body         func(c *ui.Context, winW, winH float32)
}

func (e *BlockEditor) renderBlockLightbox(c *ui.Context, o blockLightboxOpts) {
	ui.Overlay(c, func() {
		winW, winH := c.Size()
		if winW <= 0 {
			winW = 1040
		}
		if winH <= 0 {
			winH = 740
		}
		closeLabel := o.closeLabel
		if closeLabel == "" {
			closeLabel = "Close"
		}
		stage := design.Scrim(c, o.prefix+"-lightbox-stage", o.onClose, func(c *ui.Context) {
			if c.Shortcut(0, ui.KeyEscape) && !c.FocusTakesText() {
				o.onClose()
				return
			}
			card := ui.Column(c.Key(o.prefix + "-lightbox-card")).Clip()
			if o.width > 0 {
				card.Width(o.width)
			}
			if o.maxWidth > 0 {
				card.MaxWidth(o.maxWidth)
			}
			design.ApplyLiquidGlass(c, card, design.GlassSheet, design.SurfaceRadiusSheet)
			card.OnClick(func() {})
			card.Children(func() {
				design.InRaised(func() {
					ui.Row(c.Key(o.prefix+"-lightbox-header")).
						FillWidth().
						Height(44).
						Padding(0, 14).
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						Gap(8).
						BorderWidth(0, 0, 1, 0).
						BorderColor(design.ColorSurfaceRim()).
						Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).MinWidth(0).Children(func() {
								if o.leadingIcon != "" {
									design.Icon(c, o.leadingIcon, 15, design.ColorMutedForeground())
								}
								ui.Text(c, o.title).
									SingleLine().
									Grow(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(design.TextSM).
									FontWeight(600).
									TextColor(design.ColorForeground())
							})
							ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
								if o.extraActions != nil {
									o.extraActions(c)
								}
								design.GhostButton(o.prefix + "-lightbox-close").
									Size(design.ButtonXs).
									Icon("x").
									Tooltip("Close (Esc)").
									OnClick(o.onClose).
									Render(c).
									Label(closeLabel)
							})
						})
					if o.body != nil {
						o.body(c, winW, winH)
					}
				})
			})
			e.trackOverlay(card)
		})
		if stage.OverlayShortcut(0, ui.KeyEscape) {
			o.onClose()
		}
		e.trackOverlay(stage)
	})
}

// --- Table Block (implemented in table.go) ---

// --- Image Block (Pure MyGo ui.Image + Lightbox + Calm Caption + Interactive Picker / Error State) ---

const imageLoadFailTimeout = 1500 * time.Millisecond

func (e *BlockEditor) imageBlockMaxWidth(props contracts.BlockEditorProps, containerW float32) float32 {
	limit := float32(0)
	if e.curPaperInnerW > 0 {
		limit = e.curPaperInnerW
	}
	if containerW > 0 && (limit <= 0 || containerW < limit) {
		limit = containerW
	}
	if limit > 0 {
		return max(float32(60), limit)
	}
	if props.PaperWidth > 0 {
		return float32(max(240, props.PaperWidth-48))
	}
	return 680
}

func (e *BlockEditor) renderImageBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	sha := strings.TrimSpace(blk.AttrString("sha256"))
	caption := blk.AttrString("caption")
	w := float32(blk.AttrInt("width", 0))
	h := float32(blk.AttrInt("height", 0))
	isSelected := e.selectedBlockID == blk.ID
	isMultiSel := e.selectedBlockIDs[blk.ID]
	blockMenuOpen := e.blockMenuID == blk.ID
	imgRad := design.SurfaceRadiusBlock()

	imgCol := ui.Column(c.Key("img-blk-col-"+blk.ID)).Gap(4).AlignItems(ui.Center).Padding(4, 0, 2, 0)
	imgHovered := imgCol.Hovered() || imgCol.FocusWithin()
	parentListLen := 0
	if e.renderingParent != nil {
		parentListLen = len(e.renderingParent.Children)
	}
	cmtDec := e.computeBlockCommentDecoration(blk, e.renderingParent, parentListLen, imgHovered, props)
	paintImgOverlay := func(target ui.Element) {
		selTarget := float32(0)
		if isMultiSel {
			selTarget = 1
		}
		selAlpha := selTarget
		if !c.Preferences().ReduceMotion && !c.Instant() {
			selAlpha = target.AnimateTo("sel-alpha", selTarget, design.AnimMicro)
		}
		paintCombinedBlockOverlay(target, imgRad, selAlpha, isSelected, blockMenuOpen, cmtDec)
	}

	imgCol.Children(func() {
		var bmp *ui.Bitmap
		if sha != "" && e.deps.GetBlobBitmap != nil {
			bmp = e.deps.GetBlobBitmap(sha, 1600)
		}
		if bmp != nil {
			delete(e.imageLoadStarted, sha)
			bw, bh := bmp.Size()
			dispW := w
			dispH := h
			if dispW <= 0 && bw > 0 {
				dispW = float32(bw)
			}
			if dispH <= 0 && bh > 0 {
				dispH = float32(bh)
			}
			maxW := e.imageBlockMaxWidth(props, imgCol.Bounds().W)
			if dispW > maxW && dispW > 0 {
				ratio := maxW / dispW
				dispW *= ratio
				dispH *= ratio
			}
			if props.ReadOnly {
				imgWrap := ui.ButtonBase(c.Key("img-btn-"+blk.ID)).
					Radius(imgRad).
					Border(1, design.ColorSurfaceRim()).
					Clip().
					FocusRing(false).
					Cursor(ui.CursorPointer)
				paintImgOverlay(imgWrap)
				imgWrap.Children(func() {
					imgEl := ui.Image(c, bmp).Fit(ui.Contain)
					if dispW > 0 {
						imgEl.Width(dispW)
					}
					if dispH > 0 {
						imgEl.Height(dispH)
					}
					showImgPill := imgHovered
					renderBlockCornerPill(c, "img-hdr-"+blk.ID, showImgPill, func(btnR float32) {
						design.GhostButton("img-expand-" + blk.ID).
							Size(design.ButtonXs).
							Radius(btnR).
							Icon("maximize").
							Tooltip("Expand image").
							KeepFocus().
							OnClick(func() {
								if !showImgPill {
									return
								}
								e.lightboxImageSHA = sha
								e.lightboxImageCaption = caption
								e.invalidate()
							}).
							Render(c).
							Label("Expand image")
					})
				})
				if imgWrap.Clicked() {
					e.lightboxImageSHA = sha
					e.lightboxImageCaption = caption
				}
			} else {
				imgWrap := ui.Box(c.Key("img-btn-"+blk.ID)).
					Radius(imgRad).
					Border(1, design.ColorSurfaceRim()).
					Clip().
					Cursor(ui.CursorPointer)
				paintImgOverlay(imgWrap)
				imgWrap.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
						if ev.Clicks >= 2 {
							e.lightboxImageSHA = sha
							e.lightboxImageCaption = caption
							e.invalidate()
							return true
						}
						e.selectBlock(blk.ID)
						return false
					}
					return false
				})
				imgWrap.Children(func() {
					imgEl := ui.Image(c, bmp).Fit(ui.Contain)
					if dispW > 0 {
						imgEl.Width(dispW)
					}
					if dispH > 0 {
						imgEl.Height(dispH)
					}
					showImgPill := imgHovered || isSelected
					effImgW := imgWrap.Bounds().W
					if effImgW <= 0 {
						effImgW = dispW
					}
					compactImgPill := effImgW > 0 && effImgW < 110
					renderBlockCornerPill(c, "img-hdr-"+blk.ID, showImgPill, func(btnR float32) {
						design.GhostButton("img-expand-" + blk.ID).
							Size(design.ButtonXs).
							Radius(btnR).
							Icon("maximize").
							Tooltip("Expand image (double-click)").
							KeepFocus().
							OnClick(func() {
								if !showImgPill {
									return
								}
								e.lightboxImageSHA = sha
								e.lightboxImageCaption = caption
								e.lightboxImageFailedNotified = ""
								e.invalidate()
							}).
							Render(c).
							Label("Expand image")
						if !compactImgPill {
							design.GhostButton("img-replace-pop-" + blk.ID).
								Size(design.ButtonXs).
								Radius(btnR).
								Icon("image").
								Tooltip("Replace image").
								KeepFocus().
								OnClick(func() {
									if !showImgPill {
										return
									}
									e.pickImageForBlock(blk.ID, props)
								}).
								Render(c).
								Label("Replace image")
							design.GhostButton("img-del-pop-" + blk.ID).
								Size(design.ButtonXs).
								Radius(btnR).
								Icon("trash-2").
								Tooltip("Delete image").
								KeepFocus().
								OnClick(func() {
									if !showImgPill {
										return
									}
									e.selectedBlockID = blk.ID
									e.deleteSelectedBlock(props)
								}).
								Render(c).
								Label("Delete image")
						}
					})
				})
			}

			// Calm caption: reserve compact fixed 20pt slot (0pt hover shift); give input full available width
			// so long captions never clip at 180pt. Esc reverts pre-edit caption (UX #7).
			if props.ReadOnly {
				if strings.TrimSpace(caption) != "" {
					ui.Text(c, caption).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						TextAlign(ui.Center).
						MaxWidth(maxW)
				} else if dispH > 0 {
					e.setTopBlockKnownHeight(blk.ID, dispH+8+visualBreathingPadV(blk.Type, 0, props.Compact))
				}
			} else {
				showCaption := strings.TrimSpace(caption) != "" || imgHovered || isSelected || e.focusedCaptionBlockID == blk.ID
				capSlot := ui.Box(c.Key("img-cap-slot-" + blk.ID)).Height(20).Center()
				if maxW > 0 {
					capSlot.Width(maxW)
				} else {
					capSlot.FillWidth()
				}
				capSlot.Children(func() {
					if !showCaption {
						return
					}
					revertCaption := func() {
						if e.captionOrigBlockID == blk.ID {
							changed := blk.AttrString("caption") != e.captionOrigText
							if changed {
								if w := e.ensureBlockWritable(blk.ID); w != nil {
									w.SetAttr("caption", e.captionOrigText)
								} else {
									blk.SetAttr("caption", e.captionOrigText)
								}
							}
							cKey := "imgcap:" + blk.ID
							e.history.DropUndoWithCoalesceKey(cKey)
							e.history.BreakCoalescing()
							if changed {
								if e.find.open {
									e.recomputeFindMatches()
								}
								e.emitChange(props)
							}
						}
						e.captionOrigBlockID = ""
						e.captionOrigText = ""
						e.selectBlock(blk.ID)
					}
					capVal := caption
					capIn := ui.TextInputBase(c.Key("img-cap-"+blk.ID), &capVal).
						Label("Image caption").
						FillWidth().
						TextAlign(ui.Center).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						Placeholder("Write a caption…").
						PlaceholderColor(design.ColorPlaceholder()).
						CaretColor(theme.Caret()).
						SelectionColor(theme.Selection()).
						FocusRing(false).
						Padding(1, 6).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								revertCaption()
								return true
							}
							if (k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0) || (k.Key == ui.KeyUp && k.Mods == 0) {
								e.captionOrigBlockID = ""
								e.captionOrigText = ""
								e.selectBlock(blk.ID)
								return true
							}
							if k.Key == ui.KeyDown && k.Mods == 0 {
								e.captionOrigBlockID = ""
								e.captionOrigText = ""
								return e.navigateFromSelectedBlock(blk, ui.KeyDown, props)
							}
							return false
						})
					if capIn.Focused() && e.requestSelectFocusID == "" {
						if e.captionOrigBlockID != blk.ID {
							e.history.BreakCoalescing()
							e.captionOrigBlockID = blk.ID
							e.captionOrigText = caption
						}
						if e.selectedBlockID != "" {
							e.selectedBlockID = ""
						}
						e.dismissedSelectedBlockID = ""
						e.lastSelectedFocusedID = ""
						e.focusedCaptionBlockID = blk.ID
						e.anyEditorFocused = true
					}
					if capIn.Shortcut(0, ui.KeyEscape) {
						revertCaption()
					}
					if capIn.Changed() {
						nextCap := capVal
						e.mutateBlockCoalesced(props, blk.ID, "imgcap:"+blk.ID, true, true, func(w *BlockNode) bool {
							w.SetAttr("caption", nextCap)
							return true
						})
					}
				})
				if dispH > 0 {
					e.setTopBlockKnownHeight(blk.ID, dispH+32+visualBreathingPadV(blk.Type, 0, props.Compact))
				}
			}
			return
		}

		// Empty image placeholder (/image without clipboard image): clickable whole card on 1× click, never a dead end!
		if sha == "" {
			e.setTopBlockKnownHeight(blk.ID, 112+6+visualBreathingPadV(blk.Type, 0, props.Compact))
			card := renderBlockStateCard(c, blockStateCardOpts{
				key:        "img-empty-" + blk.ID,
				radius:     imgRad,
				dashed:     true,
				fillWidth:  true,
				height:     112,
				padH:       16,
				gap:        10,
				hoverTint:  !props.ReadOnly,
				pointerCur: !props.ReadOnly,
			})
			paintImgOverlay(card)
			if !props.ReadOnly {
				card.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
						e.selectBlock(blk.ID)
						if e.onPickImageFile != nil {
							e.pickImageForBlock(blk.ID, props)
							return true
						}
						return false
					}
					return false
				})
			}
			card.Children(func() {
				if props.ReadOnly {
					design.Icon(c, "image", 18, design.ColorMutedForeground())
					ui.Text(c, "Empty image").Font(theme.UIFamily()).FontSize(design.TextCompact).TextColor(design.ColorMutedForeground())
					return
				}
				design.OutlineButton("img-pick-" + blk.ID).
					Size(design.ButtonSm).
					Icon("upload").
					Label("Choose image…").
					KeepFocus().
					OnClick(func() {
						e.pickImageForBlock(blk.ID, props)
					}).
					Render(c)
				ui.Text(c, "or paste / drop here").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground())
			})
			return
		}

		// Non-empty sha with bmp == nil: distinguish brief async decode from load failure / missing blob.
		loadFailed := e.deps.GetBlobBitmap == nil
		if !loadFailed && e.onCheckBlobFailed != nil && e.onCheckBlobFailed(sha) {
			loadFailed = true
		}
		if !loadFailed {
			if e.imageLoadStarted == nil {
				e.imageLoadStarted = make(map[string]time.Time)
			}
			started, seen := e.imageLoadStarted[sha]
			if !seen {
				started = e.now()
				e.imageLoadStarted[sha] = started
			}
			elapsed := e.now().Sub(started)
			if elapsed >= imageLoadFailTimeout {
				loadFailed = true
			} else {
				c.After(imageLoadFailTimeout - elapsed)
			}
		}

		if loadFailed {
			e.setTopBlockKnownHeight(blk.ID, 96+6+visualBreathingPadV(blk.Type, 0, props.Compact))
			errCard := renderBlockStateCard(c, blockStateCardOpts{
				key:       "img-err-" + blk.ID,
				radius:    imgRad,
				border:    design.Alpha(design.ColorDestructive(), 0.35),
				fillWidth: true,
				height:    96,
				padV:      12,
				padH:      16,
				gap:       12,
				justify:   ui.SpaceBetween,
			})
			paintImgOverlay(errCard)
			errCard.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Grow(1).MinWidth(0).Children(func() {
					design.Icon(c, "image-off", 18, design.ColorDestructive())
					ui.Column(c).Gap(2).MinWidth(0).Children(func() {
						ui.Text(c, "Image unavailable").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextCompact).
							FontWeight(600).
							TextColor(design.ColorForeground())
						ui.Text(c, "The image file is missing or could not be loaded.").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(design.TextXXS).
							TextColor(design.ColorMutedForeground())
					})
				})
				if !props.ReadOnly {
					design.InRaised(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
							design.OutlineButton("img-replace-" + blk.ID).
								Size(design.ButtonXs).
								Label("Replace").
								KeepFocus().
								OnClick(func() {
									e.pickImageForBlock(blk.ID, props)
								}).
								Render(c)
							design.GhostButton("img-remove-" + blk.ID).
								Size(design.ButtonXs).
								Icon("trash-2").
								Label("Delete").
								KeepFocus().
								OnClick(func() {
									e.selectedBlockID = blk.ID
									e.deleteSelectedBlock(props)
								}).
								Render(c)
						})
					})
				}
			})
			return
		}

		loadingEl := renderBlockStateCard(c, blockStateCardOpts{
			key:       "img-loading-" + blk.ID,
			radius:    imgRad,
			border:    design.ColorSurfaceRim(),
			fillWidth: !(w > 0 && h > 0),
			gap:       8,
		})
		paintImgOverlay(loadingEl)
		showLoadingLabel := true
		maxW := e.imageBlockMaxWidth(props, imgCol.Bounds().W)
		phOuterH := float32(120)
		if w > 0 && h > 0 {
			dispW, dispH := w, h
			if dispW > maxW {
				ratio := maxW / dispW
				dispW *= ratio
				dispH *= ratio
			}
			// Match loaded imgWrap's 1pt border around imgEl(dispW, dispH) under border-box sizing.
			phOuterH = dispH + 2
			loadingEl.Width(dispW + 2).Height(phOuterH)
			showLoadingLabel = dispW >= 160 && dispH >= 48
		} else {
			loadingEl.Height(phOuterH).PaddingX(16)
		}
		loadingEl.Children(func() {
			if !showLoadingLabel {
				return
			}
			design.Icon(c, "image", 18, design.ColorMutedForeground())
			ui.Text(c, "Loading image…").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
		})
		if props.ReadOnly {
			if strings.TrimSpace(caption) != "" {
				ui.Text(c, caption).
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.ColorMutedForeground()).
					TextAlign(ui.Center).
					MaxWidth(maxW)
			} else {
				e.setTopBlockKnownHeight(blk.ID, phOuterH+6+visualBreathingPadV(blk.Type, 0, props.Compact))
			}
		} else {
			capSlot := ui.Box(c.Key("img-cap-slot-" + blk.ID)).Height(20)
			if maxW > 0 {
				capSlot.Width(maxW)
			} else {
				capSlot.FillWidth()
			}
			e.setTopBlockKnownHeight(blk.ID, phOuterH+30+visualBreathingPadV(blk.Type, 0, props.Compact))
		}
	})
}

func (e *BlockEditor) renderImageLightboxOverlay(c *ui.Context) {
	if e.lightboxImageSHA == "" || e.deps.GetBlobBitmap == nil {
		return
	}
	sha := e.lightboxImageSHA
	bmp := e.deps.GetBlobBitmap(sha, 2400)
	if bmp == nil {
		bmp = e.deps.GetBlobBitmap(sha, 1600)
	}
	blobFailed := bmp == nil && e.onCheckBlobFailed != nil && e.onCheckBlobFailed(sha)
	if blobFailed && e.lightboxImageFailedNotified != sha {
		e.lightboxImageFailedNotified = sha
		e.notifyToast("error", "Failed to load image", "The image file could not be loaded.")
	}
	title := strings.TrimSpace(e.lightboxImageCaption)
	if title == "" {
		title = "Image preview"
	}
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 960
	}
	e.renderBlockLightbox(c, blockLightboxOpts{
		prefix:      "img",
		title:       title,
		leadingIcon: "image",
		closeLabel:  "Close",
		maxWidth:    max(320, winW-80),
		onClose: func() {
			e.lightboxImageSHA = ""
			e.lightboxImageCaption = ""
			e.lightboxImageFailedNotified = ""
			if e.selectedBlockID != "" {
				e.requestSelectFocusID = e.selectedBlockID
			}
			e.invalidate()
		},
		body: func(c *ui.Context, ww, wh float32) {
			ui.Box(c).Padding(12).Center().Children(func() {
				if bmp != nil {
					ui.Image(c, bmp).Fit(ui.Contain).MaxWidth(max(280, ww-120)).MaxHeight(max(220, wh-168))
				} else if blobFailed {
					ui.Column(c.Key("img-lightbox-error")).
						Width(min(float32(420), max(260, ww-160))).
						Height(200).
						Center().
						Gap(10).
						Children(func() {
							design.Icon(c, "image-off", 22, design.ColorMutedForeground())
							ui.Text(c, "Failed to load image").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorForeground())
							design.OutlineButton("img-lightbox-retry").
								Size(design.ButtonSm).
								Icon("rotate-cw").
								Label("Retry").
								OnClick(func() {
									delete(e.imageLoadStarted, sha)
									e.lightboxImageFailedNotified = ""
									if e.deps.GetBlobBitmap != nil {
										_ = e.deps.GetBlobBitmap(sha, 2400)
									}
									e.invalidate()
								}).
								Render(c)
						})
				} else {
					ui.Row(c.Key("img-lightbox-loading")).
						Width(min(float32(420), max(260, ww-160))).
						Height(200).
						Center().
						Gap(8).
						Children(func() {
							design.Icon(c, "image", 18, design.ColorMutedForeground())
							ui.Text(c, "Loading image…").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorMutedForeground())
						})
				}
			})
		},
	})
}

// --- Attachment Block ---

func (e *BlockEditor) inspectAttachmentCached(sha, mimeType, filename string, sizeBytes int64) AttachmentMeta {
	normSHA := strings.ToLower(strings.TrimSpace(sha))
	normMime := strings.ToLower(strings.TrimSpace(mimeType))
	cleanName := strings.TrimSpace(filename)
	kind := classifyAttachmentKind(mimeType, filename, nil)
	if normSHA == "" {
		return AttachmentMeta{Kind: kind}
	}
	key := attachmentMetaCacheKey{
		sha256:    normSHA,
		mimeType:  normMime,
		filename:  cleanName,
		sizeBytes: sizeBytes,
	}
	if e.attachmentCache != nil {
		if cached, ok := e.attachmentCache.Get(key); ok {
			return cached
		}
	}

	fallback := AttachmentMeta{Kind: kind}
	needInspect := e.deps.GetBlobBytes != nil && (kind != AttachmentKindGeneric || normMime == "" || normMime == "application/octet-stream")
	if !needInspect {
		if e.attachmentCache != nil {
			e.attachmentCache.Set(key, fallback)
		}
		return fallback
	}

	e.attachmentMetaMu.Lock()
	if e.attachmentCache == nil {
		e.attachmentCache = newBoundedFIFOCache[attachmentMetaCacheKey, AttachmentMeta](256)
	}
	if e.attachmentInflight == nil {
		e.attachmentInflight = make(map[string]bool)
	}
	if cached, ok := e.attachmentCache.Get(key); ok {
		e.attachmentMetaMu.Unlock()
		return cached
	}
	inflightKey := fmt.Sprintf("%s\x00%s\x00%s\x00%d", normSHA, normMime, cleanName, sizeBytes)
	if !e.attachmentInflight[inflightKey] {
		e.attachmentInflight[inflightKey] = true
		getBytes := e.deps.GetBlobBytes
		go func() {
			head := getBytes(normSHA, maxInspectBlobBytes)
			resolved := fallback
			if len(head) > 0 {
				resolved = InspectAttachmentBytes(mimeType, filename, head)
				// If head was a truncated prefix of a CBR MP3, refine duration using full file sizeBytes.
				if resolved.Kind == AttachmentKindAudio && resolved.cbrBitrateBps > 0 && sizeBytes > int64(len(head)) {
					audioBytes := sizeBytes - int64(resolved.audioDataOff)
					if audioBytes > 0 {
						resolved.DurationSec = float64(audioBytes*8) / float64(resolved.cbrBitrateBps)
						resolved.DurationLabel = FormatAudioDuration(resolved.DurationSec)
					}
				}
			}
			e.attachmentMetaMu.Lock()
			delete(e.attachmentInflight, inflightKey)
			e.attachmentCache.Set(key, resolved)
			e.attachmentMetaMu.Unlock()
			e.invalidate()
		}()
	}
	e.attachmentMetaMu.Unlock()
	return fallback
}

func (e *BlockEditor) openPDFAttachment(sha, filename, mimeType string, pageCount int) bool {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return false
	}
	name := strings.TrimSpace(filename)
	if name == "" {
		name = "PDF document"
	}
	if e.deps.RenderPDFView != nil {
		if e.deps.OnPreviewPDF != nil && !e.deps.OnPreviewPDF(sha, name, pageCount) {
			if e.onOpenAttachment != nil {
				e.openAttachment(sha, name, mimeType, AttachmentActionOpen)
				return true
			}
			return false
		}
		e.lightboxPDFSHA = sha
		e.lightboxPDFFilename = name
		e.lightboxPDFMimeType = mimeType
		e.lightboxPDFPages = pageCount
		e.invalidate()
		return true
	}
	if e.deps.OnPreviewPDF != nil && e.deps.OnPreviewPDF(sha, name, pageCount) {
		return true
	}
	if e.onOpenAttachment != nil {
		e.openAttachment(sha, name, mimeType, AttachmentActionOpen)
		return true
	}
	return false
}

func (e *BlockEditor) toggleAudioAttachment(sha, filename, mimeType string) bool {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return false
	}
	if e.deps.OnToggleAudio != nil && e.deps.OnToggleAudio(sha, filename) {
		return true
	}
	if e.onOpenAttachment != nil {
		e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
		return true
	}
	return false
}

func (e *BlockEditor) activateAttachmentBlock(blk *BlockNode) bool {
	if blk == nil {
		return false
	}
	sha := strings.TrimSpace(blk.AttrString("sha256"))
	if sha == "" {
		return false
	}
	filename := strings.TrimSpace(blk.AttrString("filename"))
	if filename == "" {
		filename = "Attachment"
	}
	mimeType := strings.TrimSpace(blk.AttrString("mimeType"))
	sizeBytes := blk.AttrInt64("sizeBytes", 0)
	meta := e.inspectAttachmentCached(sha, mimeType, filename, sizeBytes)
	switch meta.Kind {
	case AttachmentKindPDF:
		return e.openPDFAttachment(sha, filename, mimeType, meta.PageCount)
	case AttachmentKindAudio:
		return e.toggleAudioAttachment(sha, filename, mimeType)
	default:
		if e.onOpenAttachment != nil {
			e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
			return true
		}
		return false
	}
}

func (e *BlockEditor) renderPDFLightboxOverlay(c *ui.Context) {
	if e.lightboxPDFSHA == "" {
		return
	}
	sha := e.lightboxPDFSHA
	name := strings.TrimSpace(e.lightboxPDFFilename)
	if name == "" {
		name = "PDF preview"
	}
	mimeType := e.lightboxPDFMimeType
	meta := e.inspectAttachmentCached(sha, mimeType, name, 0)
	pages := max(e.lightboxPDFPages, meta.PageCount)
	title := name
	if pages == 1 {
		title = name + " · 1 page"
	} else if pages > 1 {
		title = fmt.Sprintf("%s · %d pages", name, pages)
	}

	winW, _ := c.Size()
	if winW <= 0 {
		winW = 1040
	}
	closePDFLightbox := func() {
		e.lightboxPDFSHA = ""
		e.lightboxPDFFilename = ""
		e.lightboxPDFMimeType = ""
		e.lightboxPDFPages = 0
		if e.deps.OnClosePDFView != nil {
			e.deps.OnClosePDFView()
		}
		if e.selectedBlockID != "" {
			e.requestSelectFocusID = e.selectedBlockID
		}
		e.invalidate()
	}

	e.renderBlockLightbox(c, blockLightboxOpts{
		prefix:      "pdf",
		title:       title,
		leadingIcon: "file-text",
		closeLabel:  "Close",
		width:       max(520, min(1160, winW-80)),
		onClose:     closePDFLightbox,
		extraActions: func(c *ui.Context) {
			if e.onOpenAttachment != nil {
				design.GhostButton("pdf-lightbox-open-ext").
					Size(design.ButtonXs).
					Icon("external-link").
					Tooltip("Open externally").
					OnClick(func() {
						e.openAttachment(sha, name, mimeType, AttachmentActionOpen)
					}).
					Render(c).
					Label("Open externally")
				design.GhostButton("pdf-lightbox-reveal").
					Size(design.ButtonXs).
					Icon("folder-open").
					Tooltip("Reveal in Finder").
					OnClick(func() {
						e.openAttachment(sha, name, mimeType, AttachmentActionReveal)
					}).
					Render(c).
					Label("Reveal")
			}
		},
		body: func(c *ui.Context, _, wh float32) {
			pdfH := max(360, min(780, wh-132))
			ui.Box(c.Key("pdf-lightbox-body")).
				FillWidth().
				Height(pdfH).
				Background(design.ColorBackground()).
				Clip().
				Children(func() {
					rendered := e.deps.RenderPDFView != nil && e.deps.RenderPDFView(c, sha)
					if !rendered {
						ui.Column(c.Key("pdf-lightbox-fallback")).Fill().Center().Gap(10).Children(func() {
							design.Icon(c, "file-text", 22, design.ColorMutedForeground())
							ui.Text(c, "PDF preview unavailable").
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								TextColor(design.ColorMutedForeground())
							if e.onOpenAttachment != nil {
								design.OutlineButton("pdf-lightbox-fallback-open").
									Size(design.ButtonSm).
									Icon("external-link").
									Label("Open externally").
									OnClick(func() {
										e.openAttachment(sha, name, mimeType, AttachmentActionOpen)
									}).
									Render(c)
							}
						})
					}
				})
		},
	})
}

func (e *BlockEditor) renderAttachmentBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	sha := strings.TrimSpace(blk.AttrString("sha256"))
	attRad := design.SurfaceRadiusBlock()

	// Empty attachment placeholder (/attachment without file): calm interactive dashed card, never "Untitled attachment / 0 B".
	if sha == "" {
		emptyCard := renderBlockStateCard(c, blockStateCardOpts{
			key:        "att-empty-" + blk.ID,
			radius:     attRad,
			dashed:     true,
			fillWidth:  true,
			height:     64,
			padH:       16,
			gap:        10,
			hoverTint:  !props.ReadOnly,
			pointerCur: !props.ReadOnly,
		})
		if !props.ReadOnly {
			emptyCard.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
					e.selectBlock(blk.ID)
					if e.onPickAttachmentFile != nil {
						e.pickAttachmentForBlock(blk.ID, props)
						return true
					}
					return false
				}
				return false
			})
		}
		emptyCard.Children(func() {
			if props.ReadOnly {
				design.Icon(c, "paperclip", 16, design.ColorMutedForeground())
				ui.Text(c, "Empty attachment").Font(theme.UIFamily()).FontSize(design.TextCompact).TextColor(design.ColorMutedForeground())
				return
			}
			design.OutlineButton("att-pick-" + blk.ID).
				Size(design.ButtonSm).
				Icon("paperclip").
				Label("Attach a file…").
				KeepFocus().
				OnClick(func() {
					e.pickAttachmentForBlock(blk.ID, props)
				}).
				Render(c)
			ui.Text(c, "or drop file here").
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(design.TextXS).
				TextColor(design.ColorMutedForeground())
		})
		return
	}

	filename := strings.TrimSpace(blk.AttrString("filename"))
	if filename == "" {
		filename = "Attachment"
	}
	sizeBytes := blk.AttrInt64("sizeBytes", 0)
	mimeType := strings.TrimSpace(blk.AttrString("mimeType"))
	canOpen := e.onOpenAttachment != nil
	hasInAppPDF := e.deps.RenderPDFView != nil || e.deps.OnPreviewPDF != nil
	hasInAppAudio := e.deps.OnToggleAudio != nil
	isSelected := e.selectedBlockID == blk.ID
	meta := e.inspectAttachmentCached(sha, mimeType, filename, sizeBytes)
	isActivePDF := meta.Kind == AttachmentKindPDF && sha != "" &&
		((e.deps.IsPDFPreviewActive != nil && e.deps.IsPDFPreviewActive(sha)) ||
			(e.lightboxPDFSHA != "" && strings.EqualFold(e.lightboxPDFSHA, sha)))

	cardBg := design.ColorSurfaceSubtle()
	cardBorder := design.ColorSurfaceRim()
	if isActivePDF {
		cardBg = design.Alpha(design.ColorBrandAccent(), 0.055)
		cardBorder = design.Alpha(design.ColorBrandAccent(), 0.34)
	}
	card := ui.Row(c.Key("att-card-"+blk.ID)).
		FillWidth().
		Background(cardBg).
		Border(1, cardBorder).
		Radius(attRad).
		Padding(10, 12).
		Gap(10).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Transition(design.WithMotion(c, design.TransitionColors()))
	cardHovered := card.Hovered() || card.FocusWithin()
	if cardHovered {
		if isActivePDF {
			card.Background(design.Alpha(design.ColorBrandAccent(), 0.085))
		} else {
			card.Background(design.ColorWashHover())
		}
	}
	showActions := cardHovered || isSelected

	iconBadgeRad := design.InnerRadius(attRad, 10)
	card.Children(func() {
		mainArea := ui.Row(c.Key("att-open-area-" + blk.ID)).
			Grow(1).MinWidth(0).
			AlignItems(ui.Center).
			Gap(10)
		canInteractMain := canOpen || !props.ReadOnly ||
			(meta.Kind == AttachmentKindPDF && hasInAppPDF) ||
			(meta.Kind == AttachmentKindAudio && hasInAppAudio)
		if canInteractMain {
			mainArea.Cursor(ui.CursorPointer)
		}
		mainArea.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
				if meta.Kind == AttachmentKindPDF && hasInAppPDF {
					if !props.ReadOnly {
						e.selectBlock(blk.ID)
					}
					return e.openPDFAttachment(sha, filename, mimeType, meta.PageCount)
				}
				if props.ReadOnly {
					if meta.Kind == AttachmentKindPDF {
						return e.openPDFAttachment(sha, filename, mimeType, meta.PageCount)
					}
					if meta.Kind == AttachmentKindAudio && (hasInAppAudio || canOpen) {
						return e.toggleAudioAttachment(sha, filename, mimeType)
					}
					if canOpen {
						e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
						return true
					}
					return false
				}
				if ev.Clicks >= 2 {
					if meta.Kind == AttachmentKindPDF {
						return e.openPDFAttachment(sha, filename, mimeType, meta.PageCount)
					}
					if meta.Kind == AttachmentKindAudio && (hasInAppAudio || canOpen) {
						return e.toggleAudioAttachment(sha, filename, mimeType)
					}
					if canOpen {
						e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
						return true
					}
				}
				e.selectBlock(blk.ID)
				return false
			}
			return false
		})
		mainArea.Children(func() {
			switch meta.Kind {
			case AttachmentKindAudio:
				var audState contracts.InlineAudioState
				if e.deps.GetAudioState != nil {
					audState = e.deps.GetAudioState(sha)
				}
				canPlayAudio := hasInAppAudio || canOpen
				playLabel := "Play audio"
				if audState.Playing {
					playLabel = "Pause audio"
				}
				playBtn := ui.ButtonBase(c.Key("att-play-"+blk.ID)).
					Size(34, 34).
					Radius(iconBadgeRad).
					Background(design.ColorSurfaceCard()).
					Border(1, design.ColorSurfaceRim()).
					Center().
					Shrink(0).
					FocusRing(false).
					KeepFocus().
					Label(playLabel)
				if canPlayAudio {
					playBtn.Cursor(ui.CursorPointer)
					if playBtn.Hovered() || audState.Playing {
						playBtn.Background(design.ColorBrandAccentSoft())
					}
					playBtn.OnClick(func() {
						e.toggleAudioAttachment(sha, filename, mimeType)
					})
				}
				playBtn.Children(func() {
					if audState.Playing {
						design.Icon(c, "pause", 14, design.ColorBrandAccent())
					} else if canPlayAudio {
						design.Icon(c, "play", 14, design.ColorBrandAccent())
					} else {
						design.Icon(c, "file-audio", 15, design.ColorMutedForeground())
					}
				})

				totalSec := meta.DurationSec
				if audState.DurationSec > 0 {
					totalSec = audState.DurationSec
				}
				totalLabel := meta.DurationLabel
				if audState.DurationSec > 0 {
					totalLabel = FormatAudioDuration(audState.DurationSec)
				}
				progress := audState.Progress
				if progress <= 0 && totalSec > 0 && audState.CurrentSec > 0 {
					progress = float32(audState.CurrentSec / totalSec)
				}
				if progress < 0 {
					progress = 0
				} else if progress > 1 {
					progress = 1
				}
				hasPlaybackPos := audState.Playing || audState.CurrentSec > 0 || progress > 0
				timeText := totalLabel
				if hasPlaybackPos {
					curLabel := FormatAudioClock(audState.CurrentSec)
					if totalLabel != "" {
						timeText = curLabel + " / " + totalLabel
					} else if totalSec > 0 {
						timeText = curLabel + " / " + FormatAudioClock(totalSec)
					} else {
						timeText = curLabel
					}
				}

				ui.Column(c).Gap(5).Grow(1).MinWidth(0).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, filename).
							Grow(1).MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(design.TextCompact).
							FontWeight(500).
							TextColor(design.ColorForeground()).
							SingleLine()
						if timeText != "" {
							ui.Row(c.Key("att-dur-"+blk.ID)).
								AlignItems(ui.Center).
								Shrink(0).
								Background(design.ColorSurfaceCard()).
								Border(0.5, design.ColorSurfaceRim()).
								Radius(iconBadgeRad).
								Padding(1, 6).
								Children(func() {
									ui.Text(c, timeText).
										Font(theme.MonoFamily()).
										FontSize(design.TextXXS).
										TextColor(design.ColorMutedForeground()).
										SingleLine()
								})
						}
						var audioSub []string
						audioSub = append(audioSub, "Audio")
						if sizeBytes > 0 {
							audioSub = append(audioSub, formatBytes(sizeBytes))
						}
						ui.Text(c, strings.Join(audioSub, " · ")).
							Shrink(0).
							Font(theme.UIFamily()).
							FontSize(design.TextXXS).
							TextColor(design.ColorMutedForeground()).
							SingleLine()
					})

					waveBox := ui.Box(c.Key("att-wave-" + blk.ID)).
						FillWidth().
						Height(20)
					waveWidth := waveBox.Bounds().W
					if e.deps.OnSeekAudio != nil {
						waveBox.Label("Seek audio").Cursor(ui.CursorPointer)
						waveBox.HandleInput(func(ev ui.InputEvent) bool {
							if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
								if waveWidth > 0 {
									ratio := float64(ev.X / waveWidth)
									if ratio < 0 {
										ratio = 0
									} else if ratio > 1 {
										ratio = 1
									}
									e.deps.OnSeekAudio(sha, ratio)
								}
								return true
							}
							return false
						})
					}
					waveBox.Draw(func(pt *ui.Painter, r ui.Rect) {
						waveWidth = r.W
						if r.W <= 0 || r.H <= 0 {
							return
						}
						playedCol := design.ColorBrandAccent()
						if !meta.HasWaveform {
							trackH := float32(4.0)
							ty := r.Y + (r.H-trackH)*0.5
							trackRad := trackH * 0.5
							pt.Fill(ui.Rect{X: r.X, Y: ty, W: r.W, H: trackH}, design.Alpha(design.ColorMutedForeground(), 0.22), trackRad)
							if progress > 0 {
								pw := max(trackH, r.W*progress)
								if pw > r.W {
									pw = r.W
								}
								pt.Fill(ui.Rect{X: r.X, Y: ty, W: pw, H: trackH}, playedCol, trackRad)
							}
							return
						}

						const n = AttachmentWaveformBars
						bars := meta.Waveform
						barW := min(float32(4.0), max(float32(1.5), (r.W-float32(n-1)*2.0)/float32(n)))
						gap := float32(0)
						if n > 1 && r.W > barW*float32(n) {
							gap = (r.W - barW*float32(n)) / float32(n-1)
						}
						unplayedCol := design.Alpha(playedCol, 0.56)
						if hasPlaybackPos {
							unplayedCol = design.Alpha(playedCol, 0.26)
						} else if cardHovered || isSelected {
							unplayedCol = design.Alpha(playedCol, 0.78)
						}
						playX := r.X + r.W*progress
						rad := min(barW*0.5, 2.0)
						for i := 0; i < n; i++ {
							amp := bars[i]
							if amp < minWaveformBarHeight {
								amp = minWaveformBarHeight
							}
							if amp > maxWaveformBarHeight {
								amp = maxWaveformBarHeight
							}
							bh := max(float32(3.0), amp*r.H)
							bx := r.X + float32(i)*(barW+gap)
							if bx+barW > r.X+r.W+0.5 {
								break
							}
							by := r.Y + (r.H-bh)*0.5
							barRect := ui.Rect{X: bx, Y: by, W: barW, H: bh}
							if progress <= 0 || playX <= bx {
								pt.Fill(barRect, unplayedCol, rad)
							} else if playX >= bx+barW {
								pt.Fill(barRect, playedCol, rad)
							} else {
								pt.Fill(barRect, unplayedCol, rad)
								pt.Clip(ui.Rect{X: bx, Y: by, W: playX - bx, H: bh}, 0, func() {
									pt.Fill(barRect, playedCol, rad)
								})
							}
						}
					})
				})

			case AttachmentKindPDF:
				pdfBadgeBg := design.ColorSurfaceCard()
				pdfBadgeBorder := design.ColorSurfaceRim()
				pdfIconCol := themeHueOrText("orange")
				if isActivePDF {
					pdfBadgeBg = design.ColorBrandAccentSoft()
					pdfBadgeBorder = design.Alpha(design.ColorBrandAccent(), 0.24)
					pdfIconCol = design.ColorBrandAccent()
				}
				ui.Box(c).Size(34, 34).Radius(iconBadgeRad).
					Background(pdfBadgeBg).
					Border(1, pdfBadgeBorder).
					Center().
					Shrink(0).
					Children(func() {
						design.Icon(c, "file-text", 16, pdfIconCol)
					})
				ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, filename).
						Font(theme.UIFamily()).
						FontSize(design.TextCompact).
						FontWeight(500).
						TextColor(design.ColorForeground()).
						SingleLine()
					baseNoExt := strings.TrimSuffix(filename, filepath.Ext(filename))
					if meta.PDFTitle != "" && !strings.EqualFold(meta.PDFTitle, filename) && !strings.EqualFold(meta.PDFTitle, baseNoExt) {
						ui.Text(c, meta.PDFTitle).
							Font(theme.UIFamily()).
							FontSize(design.TextXXS).
							TextColor(design.ColorMutedForeground()).
							SingleLine()
					}
					var subParts []string
					if meta.PageCount > 0 {
						subParts = append(subParts, "PDF")
						if meta.PageCount == 1 {
							subParts = append(subParts, "1 page")
						} else {
							subParts = append(subParts, fmt.Sprintf("%d pages", meta.PageCount))
						}
						if sizeBytes > 0 {
							subParts = append(subParts, formatBytes(sizeBytes))
						}
					} else {
						if sizeBytes > 0 {
							subParts = append(subParts, formatBytes(sizeBytes))
						}
						subParts = append(subParts, "PDF")
					}
					ui.Text(c, strings.Join(subParts, " · ")).
						Font(theme.UIFamily()).
						FontSize(design.TextXXS).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				})

			default:
				ui.Box(c).Size(32, 32).Radius(iconBadgeRad).
					Background(design.ColorSurfaceCard()).
					Border(1, design.ColorSurfaceRim()).
					Center().
					Shrink(0).
					Children(func() {
						design.Icon(c, "paperclip", 15, design.ColorMutedForeground())
					})
				ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, filename).Font(theme.UIFamily()).FontSize(design.TextCompact).FontWeight(500).TextColor(design.ColorForeground()).SingleLine()
					var subParts []string
					if sizeBytes > 0 {
						subParts = append(subParts, formatBytes(sizeBytes))
					}
					if typeLabel := friendlyFileType(mimeType, filename); typeLabel != "" {
						subParts = append(subParts, typeLabel)
					}
					if len(subParts) > 0 {
						ui.Text(c, strings.Join(subParts, " · ")).Font(theme.UIFamily()).FontSize(design.TextXXS).TextColor(design.ColorMutedForeground()).SingleLine()
					}
				})
			}
		})

		// PDF cards expose a calm permanent 1-click Preview (in-app) or Open (external) button (0pt reflow).
		isPDFPreviewAction := meta.Kind == AttachmentKindPDF && hasInAppPDF
		isDirectPDFOpen := meta.Kind == AttachmentKindPDF && !hasInAppPDF && canOpen
		isAudioExternalBtn := meta.Kind == AttachmentKindAudio && hasInAppAudio && canOpen
		if isPDFPreviewAction {
			design.InRaised(func() {
				design.GhostButton("att-pdf-preview-" + blk.ID).
					Size(design.ButtonXs).
					Icon("eye").
					Label("Preview").
					Tooltip("Preview PDF").
					Selected(isActivePDF).
					KeepFocus().
					OnClick(func() {
						e.openPDFAttachment(sha, filename, mimeType, meta.PageCount)
					}).
					Render(c)
			})
		} else if isDirectPDFOpen {
			design.InRaised(func() {
				design.GhostButton("att-pdf-open-" + blk.ID).
					Size(design.ButtonXs).
					Icon("external-link").
					Label("Open").
					Tooltip("Open PDF").
					KeepFocus().
					OnClick(func() {
						e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
					}).
					Render(c)
			})
		} else if isAudioExternalBtn {
			design.InRaised(func() {
				design.GhostButton("att-audio-open-ext-" + blk.ID).
					Size(design.ButtonXs).
					Icon("external-link").
					Tooltip("Open externally").
					KeepFocus().
					OnClick(func() {
						e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
					}).
					Render(c).
					Label("Open externally")
			})
		}

		// Reserve right-side action buttons up front (0pt reflow); reveal progressively on hover/select/focus.
		actionOp := float32(0)
		if showActions {
			actionOp = 1
		}
		actionsRow := ui.Row(c.Key("att-actions-" + blk.ID)).
			Gap(2).
			AlignItems(ui.Center).
			Shrink(0).
			IgnoreInput(!showActions)
		design.AnimateOpacity(c, actionsRow, actionOp).Children(func() {
			design.InRaised(func() {
				if canOpen {
					if isPDFPreviewAction {
						design.GhostButton("att-pdf-open-ext-" + blk.ID).
							Size(design.ButtonXs).
							Icon("external-link").
							Tooltip("Open externally").
							KeepFocus().
							OnClick(func() {
								if !showActions {
									return
								}
								e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
							}).
							Render(c).
							Label("Open externally")
					} else if !isDirectPDFOpen && !isAudioExternalBtn {
						design.GhostButton("att-open-" + blk.ID).
							Size(design.ButtonXs).
							Icon("external-link").
							Label("Open").
							Tooltip("Open attachment").
							KeepFocus().
							OnClick(func() {
								if !showActions {
									return
								}
								e.openAttachment(sha, filename, mimeType, AttachmentActionOpen)
							}).
							Render(c)
					}
					design.GhostButton("att-reveal-" + blk.ID).
						Size(design.ButtonXs).
						Icon("folder-open").
						Label("Reveal").
						Tooltip("Reveal in Finder").
						KeepFocus().
						OnClick(func() {
							if !showActions {
								return
							}
							e.openAttachment(sha, filename, mimeType, AttachmentActionReveal)
						}).
						Render(c)
				}
				if !props.ReadOnly && props.Compact {
					design.GhostButton("att-del-" + blk.ID).
						Size(design.ButtonXs).
						Icon("trash-2").
						Tooltip("Delete attachment").
						KeepFocus().
						OnClick(func() {
							if !showActions {
								return
							}
							e.selectedBlockID = blk.ID
							e.deleteSelectedBlock(props)
						}).
						Render(c).
						Label("Delete attachment")
				}
			})
		})
	})
}

// --- Seamless Transparent Embedded Whiteboard Block + Lightbox Preview ---

func isHeavyEmbedBlockType(t string) bool {
	return t == "htmlBlock" || t == "moteWhiteboard" || t == "moteCollection"
}

func visualBreathingPadV(blkType string, depth int, compact bool) float32 {
	if compact || !isVisualBreathingBlock(blkType) {
		return 0
	}
	if depth == 0 {
		return 12
	}
	return 8
}

// embedOffscreenInnerHeight returns the inner body height (excluding renderBlockItem's vertical
// breathing padding) to reserve while a heavy embed is gated offscreen, guaranteeing 0.0pt drift
// and preventing padding feedback loops across both top-level and nested (depth > 0) blocks.
func (e *BlockEditor) embedOffscreenInnerHeight(blk *BlockNode, depth int, props contracts.BlockEditorProps, fallbackH float32) float32 {
	if blk != nil {
		if h, ok := e.embedInnerHeights[blk.ID]; ok && h > 0 {
			return h
		}
		if depth == 0 {
			if th, ok := e.topBlockHeights[blk.ID]; ok && th > 0 {
				padV := visualBreathingPadV(blk.Type, depth, props.Compact)
				if inner := th - padV; inner > 0 {
					return inner
				}
			}
		}
	}
	return fallbackH
}

// isHeavyEmbedNearViewport reports whether an expensive embed (htmlBlock WebView, embedded
// whiteboard, embedded collection) falls near the active scroll viewport. Even on <= 48-block
// notes where top-level prose stays unvirtualized, far off-screen embeds render an exact
// inner-height placeholder until scrolled closer so opening a document never spawns unseen
// WebViews or DB loads. Uses previous-frame layout bounds (when available) plus wide mount/unmount
// hysteresis so boundary jitter never flaps live <-> offscreen.
func (e *BlockEditor) isHeavyEmbedNearViewport(blk *BlockNode, props contracts.BlockEditorProps, estH float32) bool {
	if blk == nil || props.Compact || e.frameViewportH <= 0 || e.renderingTableID != "" || (e.renderingColList != nil && e.renderingColIdx < 0) {
		return true
	}
	if e.selectedBlockID == blk.ID || e.focusedBlockID == blk.ID || e.selectedBlockIDs[blk.ID] ||
		e.scrollTargetBlockID == blk.ID || e.scrollTargetSettleID == blk.ID || e.scrollNearestBlockID == blk.ID ||
		e.blockMenuID == blk.ID {
		return true
	}
	wasMounted := e.heavyEmbedMounted[blk.ID]
	if e.programmaticScrollActive && !wasMounted {
		// Defer spawning brand-new heavy embeds (WKWebView, embedded Collection, Whiteboard)
		// until programmatic jump glides settle at the destination viewport.
		return false
	}
	var topMargin, botMargin float32
	if wasMounted {
		// Generous unmount hysteresis deadband prevents flapping on micro-scrolls or height settles.
		topMargin = 560
		botMargin = 640
	} else if blk.Type == "htmlBlock" {
		// Keep htmlBlock mount margin tight enough that hidden off-screen WKWebViews don't
		// consume live pool slots far below the fold while still warming just before visibility.
		topMargin = 120
		botMargin = 160
	} else {
		topMargin = 240
		botMargin = 320
	}
	viewH := max(e.frameViewportH, 600)
	viewTop := e.scroll.Y - topMargin
	viewBot := e.scroll.Y + viewH + botMargin
	blockTop := e.frameEstY
	blockH := estH
	if e.curBlockBodyBounds.H > 0 && (e.outerContentOrigin.W > 0 || e.outerContentOrigin.H > 0) {
		// Convert previous-frame window coordinates to scroll-content Y so fast jumps/wheel ticks
		// take effect on the very same frame without header or estimate drift.
		blockTop = e.curBlockBodyBounds.Y - e.outerContentOrigin.Y
		blockH = e.curBlockBodyBounds.H
	}
	return blockTop+blockH >= viewTop && blockTop <= viewBot
}

func (e *BlockEditor) renderWhiteboardBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	wbID := strings.TrimSpace(blk.AttrString("whiteboardId"))
	if wbID == "" {
		wbID = strings.TrimSpace(blk.AttrString("id"))
	}
	title := blk.AttrString("title")
	height := float32(clampInt(blk.AttrInt("height", 280), 200, 420))
	if wbID != "" && e.previewWhiteboardID != wbID {
		phH := e.embedOffscreenInnerHeight(blk, depth, props, height)
		if !e.isHeavyEmbedNearViewport(blk, props, phH) {
			e.curBlockGatedOffscreen = true
			ui.Box(c.Key("wb-blk-offscreen-" + blk.ID)).FillWidth().Height(phH).Radius(design.SurfaceRadiusCard())
			return
		}
	}
	cardRad := design.SurfaceRadiusCard()

	summaryTitle := title
	hasSummary := false
	isEmptyCanvas := wbID == ""
	if wbID != "" && e.deps.GetWhiteboardSummary != nil {
		if sum, ok := e.deps.GetWhiteboardSummary(wbID); ok && sum != nil {
			hasSummary = true
			if strings.TrimSpace(sum.Title) != "" {
				summaryTitle = sum.Title
			}
			isEmptyCanvas = sum.ElementCount == 0
		}
	}
	previewUnavailable := wbID != "" && e.deps.RenderEmbeddedWhiteboard == nil && !hasSummary
	if strings.TrimSpace(summaryTitle) == "" {
		summaryTitle = "Untitled"
	}

	isSelected := e.selectedBlockID == blk.ID
	frame := ui.Box(c.Key("wb-blk-" + blk.ID)).
		FillWidth().
		Height(height).
		Radius(cardRad).
		Clip().
		Transition(design.WithMotion(c, design.TransitionColors()))
	hovered := frame.Hovered() || frame.FocusWithin()
	// Populated canvas stays borderless & transparent at rest (constant 1pt border for 0pt jitter).
	borderCol := ui.Color{}
	if hovered || isSelected {
		borderCol = design.ColorSurfaceRim()
	}
	frame.Border(1, borderCol)

	canEditCanvas := !props.ReadOnly && wbID != "" && e.deps.OnOpenWhiteboardModal != nil
	canCreateCanvas := !props.ReadOnly && wbID == "" && e.deps.OnCreateWhiteboard != nil

	frame.Children(func() {
		body := ui.Box(c.Key("wb-blk-body-" + blk.ID)).Fill().Justify(ui.Center).AlignItems(ui.Center)
		if canCreateCanvas || (canEditCanvas && isEmptyCanvas) || (props.ReadOnly && wbID != "" && !isEmptyCanvas && !previewUnavailable) {
			body.Cursor(ui.CursorPointer)
		}
		if wbID != "" || !props.ReadOnly {
			body.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
					// ReadOnly 1× click opens preview lightbox (consistent with moteImage).
					if props.ReadOnly {
						if wbID != "" && !isEmptyCanvas && !previewUnavailable {
							e.previewWhiteboardID = wbID
							e.previewWhiteboardTitle = summaryTitle
							e.invalidate()
							return true
						}
						return false
					}
					if canCreateCanvas {
						e.selectBlock(blk.ID)
						newID, newTitle, err := e.deps.OnCreateWhiteboard()
						if err != nil {
							e.notifyToast("error", "Failed to create canvas", err.Error())
							return true
						}
						if newID != "" {
							e.mutateStructural(props, func() bool {
								blk.SetAttr("whiteboardId", newID)
								if strings.TrimSpace(newTitle) != "" {
									blk.SetAttr("title", strings.TrimSpace(newTitle))
								}
								return true
							})
							if e.deps.OnOpenWhiteboardModal != nil {
								e.deps.OnOpenWhiteboardModal(newID)
							}
						}
						return true
					}
					// Empty canvas single-click OR any canvas double-click opens the Canvas editor in 1 step.
					if canEditCanvas && (isEmptyCanvas || ev.Clicks >= 2) {
						e.selectBlock(blk.ID)
						e.deps.OnOpenWhiteboardModal(wbID)
						return true
					}
					if wbID != "" && !isEmptyCanvas && !previewUnavailable && ev.Clicks >= 2 {
						e.previewWhiteboardID = wbID
						e.previewWhiteboardTitle = summaryTitle
						e.invalidate()
						return true
					}
					e.selectBlock(blk.ID)
					return false
				}
				return false
			})
		}
		if e.deps.RenderEmbeddedWhiteboard != nil && wbID != "" {
			body.Children(func() {
				e.deps.RenderEmbeddedWhiteboard(c, wbID, height)
			})
		} else if previewUnavailable {
			body.Children(func() {
				stCard := renderBlockStateCard(c, blockStateCardOpts{
					key:       "wb-unavail-" + blk.ID,
					radius:    cardRad,
					fillWidth: true,
					height:    height - 2,
					gap:       8,
				})
				stCard.Children(func() {
					ui.Column(c).Center().Gap(6).Children(func() {
						design.Icon(c, "board", 20, design.ColorMutedForeground())
						ui.Text(c, "Canvas preview unavailable").
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorMutedForeground())
					})
				})
			})
		} else {
			body.Children(func() {
				stCard := renderBlockStateCard(c, blockStateCardOpts{
					key:       "wb-empty-" + blk.ID,
					radius:    cardRad,
					dashed:    isEmptyCanvas,
					fillWidth: true,
					height:    height - 2,
					gap:       8,
					hoverTint: (canEditCanvas && isEmptyCanvas) || canCreateCanvas,
				})
				stCard.Children(func() {
					ui.Column(c).Center().Gap(6).Children(func() {
						design.Icon(c, "board", 20, design.ColorMutedForeground())
						emptyLabel := summaryTitle
						if wbID == "" || emptyLabel == "Untitled" || isEmptyCanvas {
							if canEditCanvas {
								emptyLabel = "Empty canvas · Click to edit"
							} else if canCreateCanvas {
								emptyLabel = "Empty canvas · Click to create"
							} else {
								emptyLabel = "Empty canvas"
							}
						}
						ui.Text(c, emptyLabel).
							Font(theme.UIFamily()).
							FontSize(design.TextXS).
							TextColor(design.ColorMutedForeground())
					})
				})
			})
		}

		// Unified floating corner pill in top-right (Edit primary; Preview for populated canvases).
		showPreviewBtn := !isEmptyCanvas && !previewUnavailable
		if wbID != "" && (canEditCanvas || showPreviewBtn) {
			showPill := e.previewWhiteboardID == "" && (hovered || isSelected)
			renderBlockCornerPill(c, "wb-hover-bar-"+blk.ID, showPill, func(btnR float32) {
				if showPreviewBtn {
					design.GhostButton("wb-preview-" + blk.ID).
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("eye").
						Tooltip("Preview canvas").
						KeepFocus().
						OnClick(func() {
							if !showPill {
								return
							}
							e.previewWhiteboardID = wbID
							e.previewWhiteboardTitle = summaryTitle
							e.invalidate()
						}).
						Render(c).
						Label("Preview canvas")
				}
				if canEditCanvas {
					design.GhostButton("wb-edit-" + blk.ID).
						Size(design.ButtonXs).
						Radius(btnR).
						Icon("pencil").
						Tooltip("Edit canvas").
						KeepFocus().
						OnClick(func() {
							if !showPill {
								return
							}
							e.deps.OnOpenWhiteboardModal(wbID)
						}).
						Render(c).
						Label("Edit canvas")
				}
			})
		}
	})
}

func (e *BlockEditor) renderWhiteboardLightboxOverlay(c *ui.Context) {
	if e.previewWhiteboardID == "" {
		return
	}
	wbID := e.previewWhiteboardID
	title := strings.TrimSpace(e.previewWhiteboardTitle)
	if title == "" {
		title = "Untitled"
	}
	winW, _ := c.Size()
	if winW <= 0 {
		winW = 1040
	}
	closeWBLightbox := func() {
		e.previewWhiteboardID = ""
		e.previewWhiteboardTitle = ""
		if e.selectedBlockID != "" {
			e.requestSelectFocusID = e.selectedBlockID
		}
		e.invalidate()
	}
	e.renderBlockLightbox(c, blockLightboxOpts{
		prefix:      "wb",
		title:       title,
		leadingIcon: "board",
		closeLabel:  "Close",
		width:       max(480, min(1160, winW-96)),
		onClose:     closeWBLightbox,
		extraActions: func(c *ui.Context) {
			if !e.lastProps.ReadOnly && e.deps.OnOpenWhiteboardModal != nil {
				design.GhostButton("wb-lightbox-edit").
					Size(design.ButtonXs).
					Icon("pencil").
					Tooltip("Edit canvas").
					OnClick(func() {
						target := wbID
						closeWBLightbox()
						e.deps.OnOpenWhiteboardModal(target)
					}).
					Render(c).
					Label("Edit canvas")
			}
		},
		body: func(c *ui.Context, _, wh float32) {
			canvasH := max(320, min(680, wh-168))
			ui.Box(c).FillWidth().Height(canvasH).Background(design.ColorBackground()).Center().Children(func() {
				if e.deps.RenderEmbeddedWhiteboard != nil {
					e.deps.RenderEmbeddedWhiteboard(c, wbID, canvasH)
				}
			})
		},
	})
}

// --- Embedded Collection View Block ---

func (e *BlockEditor) renderCollectionBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps, depth int) {
	dbID := strings.TrimSpace(blk.AttrString("databaseId"))
	title := strings.TrimSpace(blk.AttrString("title"))
	if title == "" {
		title = "Untitled"
	}
	if e.deps.RenderEmbeddedCollection != nil && dbID != "" {
		estH := e.embedOffscreenInnerHeight(blk, depth, props, 320)
		if !e.isHeavyEmbedNearViewport(blk, props, estH) {
			e.curBlockGatedOffscreen = true
			ui.Box(c.Key("col-blk-offscreen-" + blk.ID)).FillWidth().Height(estH).Radius(design.SurfaceRadiusCard())
			return
		}
		e.deps.RenderEmbeddedCollection(c, blk.ID, dbID, props.ReadOnly, props.Compact)
		return
	}
	bg := design.ColorSurfaceCard()
	hint := "Collection preview unavailable"
	if dbID == "" {
		bg = design.ColorSurfaceSubtle()
		hint = "No collection linked"
	}
	canLinkCol := dbID == "" && !props.ReadOnly && (e.deps.ListCollections != nil || e.deps.OnCreateCollection != nil)
	card := renderBlockStateCard(c, blockStateCardOpts{
		key:        "col-embed-fallback-" + blk.ID,
		radius:     design.SurfaceRadiusCard(),
		bg:         bg,
		dashed:     dbID == "",
		fillWidth:  true,
		padV:       14,
		padH:       16,
		gap:        10,
		justify:    ui.SpaceBetween,
		hoverTint:  canLinkCol,
		pointerCur: !props.ReadOnly,
	})
	var linkBtnRect ui.Rect
	triggerLinkCollection := func() {
		if e.deps.ListCollections != nil {
			cols := e.deps.ListCollections()
			if len(cols) > 0 || e.deps.OnCreateCollection == nil {
				e.blockMenuID = ""
				e.calloutMenuID = ""
				e.codeLangMenuID = ""
				e.closeTableMenu()
				anchor := linkBtnRect
				if anchor.W == 0 && anchor.H == 0 {
					anchor = card.Bounds()
				}
				e.collectionPicker = collectionPickerState{
					open:           true,
					blockID:        blk.ID,
					replaceBlockID: blk.ID,
					anchorRect:     anchor,
					focusSearch:    true,
				}
				e.invalidate()
				return
			}
		}
		if e.deps.OnCreateCollection != nil {
			id, newTitle, err := e.deps.OnCreateCollection()
			if err != nil {
				e.notifyToast("error", "Failed to create collection", err.Error())
				return
			}
			if id != "" {
				e.mutateStructural(props, func() bool {
					blk.SetAttr("databaseId", id)
					if strings.TrimSpace(newTitle) != "" {
						blk.SetAttr("title", strings.TrimSpace(newTitle))
					}
					return true
				})
			}
		}
	}
	if !props.ReadOnly {
		card.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
				e.selectBlock(blk.ID)
				return false
			}
			return false
		})
		if canLinkCol {
			card.OnClick(triggerLinkCollection)
		}
	}
	card.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Grow(1).MinWidth(0).Children(func() {
			design.Icon(c, "layers", 16, design.ColorBrandAccent())
			ui.Column(c).Gap(2).MinWidth(0).Children(func() {
				ui.Text(c, title).SingleLine().Font(theme.UIFamily()).FontSize(design.TextSM).FontWeight(600).TextColor(design.ColorForeground())
				ui.Text(c, hint).SingleLine().Font(theme.UIFamily()).FontSize(design.TextXXS).TextColor(design.ColorMutedForeground())
			})
		})
		if dbID == "" && !props.ReadOnly {
			design.InRaised(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					if e.deps.ListCollections != nil || e.deps.OnCreateCollection != nil {
						linkBtn := design.OutlineButton("col-embed-link-" + blk.ID).
							Size(design.ButtonXs).
							Icon("layers").
							Label("Link collection…").
							Tooltip("Link an existing or new collection").
							KeepFocus().
							OnClick(triggerLinkCollection).
							Render(c)
						linkBtnRect = linkBtn.Bounds()
					}
					design.GhostButton("col-embed-rm-" + blk.ID).
						Size(design.ButtonXs).
						Icon("trash-2").
						Label("Remove").
						Tooltip("Remove unlinked collection block").
						KeepFocus().
						OnClick(func() {
							e.selectedBlockID = blk.ID
							e.deleteSelectedBlock(props)
						}).
						Render(c)
				})
			})
		} else if e.deps.OnOpenCollection != nil && dbID != "" {
			design.InRaised(func() {
				design.GhostButton("col-embed-open-" + blk.ID).
					Size(design.ButtonXs).
					Icon("external-link").
					Tooltip("Open collection").
					OnClick(func() { e.deps.OnOpenCollection(dbID) }).
					Render(c).
					Label("Open collection")
			})
		}
	})
}

// friendlyFileType converts raw MIME types (and optional filename extensions) into concise
// user-facing labels so attachment cards never dump raw "application/..." strings.
func friendlyFileType(mimeType, filename string) string {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if semi := strings.IndexByte(m, ';'); semi >= 0 {
		m = strings.TrimSpace(m[:semi])
	}
	switch m {
	case "application/pdf":
		return "PDF"
	case "application/zip", "application/x-zip-compressed", "application/gzip", "application/x-gzip", "application/x-tar", "application/x-7z-compressed", "application/vnd.rar":
		return "ZIP"
	case "application/msword", "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "Word"
	case "application/vnd.ms-excel", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "Excel"
	case "application/vnd.ms-powerpoint", "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return "PowerPoint"
	case "text/markdown", "text/x-markdown":
		return "Markdown"
	case "text/plain":
		return "Text"
	case "text/csv":
		return "CSV"
	case "text/html":
		return "HTML"
	case "application/json", "text/json":
		return "JSON"
	case "application/xml", "text/xml":
		return "XML"
	case "application/octet-stream":
		if ext := friendlyExtLabel(filename); ext != "" {
			return ext
		}
		return "File"
	}
	switch {
	case strings.HasPrefix(m, "image/"):
		return "Image"
	case strings.HasPrefix(m, "audio/"):
		return "Audio"
	case strings.HasPrefix(m, "video/"):
		return "Video"
	case strings.HasPrefix(m, "text/"):
		return "Text"
	}
	if ext := friendlyExtLabel(filename); ext != "" {
		return ext
	}
	if m != "" {
		return "File"
	}
	return ""
}

func friendlyExtLabel(filename string) string {
	base := strings.TrimSpace(filename)
	dot := strings.LastIndexByte(base, '.')
	if dot < 0 || dot >= len(base)-1 {
		return ""
	}
	ext := strings.ToLower(base[dot+1:])
	switch ext {
	case "pdf":
		return "PDF"
	case "zip", "gz", "tar", "tgz", "7z", "rar":
		return "ZIP"
	case "doc", "docx":
		return "Word"
	case "xls", "xlsx":
		return "Excel"
	case "ppt", "pptx":
		return "PowerPoint"
	case "md", "markdown":
		return "Markdown"
	case "txt", "log":
		return "Text"
	case "csv":
		return "CSV"
	case "json":
		return "JSON"
	case "png", "jpg", "jpeg", "gif", "webp", "svg", "heic":
		return "Image"
	case "mp3", "wav", "m4a", "flac", "ogg":
		return "Audio"
	case "mp4", "mov", "webm", "mkv", "avi":
		return "Video"
	default:
		if len(ext) <= 5 {
			return strings.ToUpper(ext)
		}
		return ""
	}
}

// --- Block Transclusion (`![[Note#Heading]]` / `moteEmbed`) ---

func (e *BlockEditor) resolveTranscludedPreview(target, heading, blockID string) *contracts.TranscludedPreview {
	target = strings.TrimSpace(target)
	heading = strings.TrimSpace(heading)
	blockID = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(blockID), "^"))
	if target == "" {
		return &contracts.TranscludedPreview{Found: false}
	}
	if e.deps.FetchNotePreview != nil {
		if prev, _ := e.deps.FetchNotePreview(target, heading, blockID); prev != nil {
			return prev
		}
		if (heading != "" || blockID != "") && e.deps.ListLinkableNotes != nil {
			for _, n := range e.deps.ListLinkableNotes() {
				if n.ID == target || strings.EqualFold(strings.TrimSpace(n.Title), target) {
					return &contracts.TranscludedPreview{
						NoteID:     n.ID,
						Title:      n.Title,
						Heading:    heading,
						Found:      false,
						NoteExists: true,
					}
				}
			}
		}
		return &contracts.TranscludedPreview{
			Title:   target,
			Heading: heading,
			Found:   false,
		}
	}
	if e.deps.ListLinkableNotes != nil {
		for _, n := range e.deps.ListLinkableNotes() {
			if n.ID == target || strings.EqualFold(strings.TrimSpace(n.Title), target) {
				return &contracts.TranscludedPreview{
					NoteID:       n.ID,
					Title:        n.Title,
					Heading:      heading,
					PlainExcerpt: n.Excerpt,
					Found:        true,
					NoteExists:   true,
				}
			}
		}
	}
	return &contracts.TranscludedPreview{
		Title:   target,
		Heading: heading,
		Found:   false,
	}
}

func (e *BlockEditor) openEmbedBlockTarget(blk *BlockNode, split bool) bool {
	if blk == nil {
		return false
	}
	target := strings.TrimSpace(blk.AttrString("target"))
	heading := strings.TrimSpace(blk.AttrString("heading"))
	blockID := strings.TrimSpace(blk.AttrString("blockId"))
	if target == "" {
		return false
	}
	prev := e.resolveTranscludedPreview(target, heading, blockID)
	if prev == nil {
		return false
	}
	noteID := strings.TrimSpace(prev.NoteID)
	noteExists := prev.NoteExists || noteID != ""
	if !prev.Found && !noteExists {
		return false
	}
	if e.deps.OnOpenNoteLink == nil && e.deps.OnOpenNoteLinkSplit == nil {
		return false
	}
	title := strings.TrimSpace(prev.Title)
	if title == "" {
		title = target
	}
	navHeading := ""
	if prev.Found {
		navHeading = strings.TrimSpace(prev.Heading)
		if navHeading == "" {
			navHeading = heading
		}
	}
	e.openNoteLinkTarget(noteID, title, navHeading, split)
	return true
}

func (e *BlockEditor) renderEmbedBlock(c *ui.Context, blk *BlockNode, props contracts.BlockEditorProps) {
	target := strings.TrimSpace(blk.AttrString("target"))
	heading := strings.TrimSpace(blk.AttrString("heading"))
	blockID := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(blk.AttrString("blockId")), "^"))

	if target == "" {
		canPick := !props.ReadOnly
		card := renderBlockStateCard(c, blockStateCardOpts{
			key:        "embed-unlinked-" + blk.ID,
			radius:     design.SurfaceRadiusBlock(),
			bg:         design.ColorSurfaceSubtle(),
			dashed:     true,
			fillWidth:  true,
			padV:       12,
			padH:       14,
			gap:        8,
			hoverTint:  canPick,
			pointerCur: canPick,
		})
		if canPick {
			card.OnClick(func() {
				e.selectBlock(blk.ID)
				e.embedPicker = embedPickerState{
					open:           true,
					blockID:        blk.ID,
					replaceBlockID: blk.ID,
					anchorRect:     card.Bounds(),
					focusSearch:    true,
				}
				e.invalidate()
			})
		}
		card.Children(func() {
			design.Icon(c, "quote", 14, design.ColorMutedForeground())
			label := "No note embedded"
			if canPick {
				label = "Select a note to embed…"
			}
			ui.Text(c, label).SingleLine().Font(theme.UIFamily()).FontSize(design.TextSM).TextColor(design.ColorMutedForeground())
		})
		return
	}

	prev := e.resolveTranscludedPreview(target, heading, blockID)
	dispTitle := strings.TrimSpace(prev.Title)
	if dispTitle == "" {
		dispTitle = target
	}
	dispHeading := strings.TrimSpace(prev.Heading)
	if dispHeading == "" {
		dispHeading = heading
	}
	fragBadge := ""
	if blockID != "" {
		fragBadge = "#^" + blockID
	} else if dispHeading != "" {
		fragBadge = "#" + dispHeading
	}

	rad := design.SurfaceRadiusBlock()
	innerBtnRad := design.InnerRadius(rad, 10)
	noteID := strings.TrimSpace(prev.NoteID)
	noteExists := prev.NoteExists || noteID != ""
	card := ui.Column(c.Key("embed-card-"+blk.ID)).
		FillWidth().
		Background(design.ColorSurfaceSubtle()).
		Border(1, design.ColorSurfaceRim()).
		Radius(rad).
		Padding(10, 14, 10, 16).
		Gap(6).
		Clip().
		Transition(design.WithMotion(c, design.TransitionColors()))

	accentCol := design.Alpha(theme.Link(), 0.55)
	if !prev.Found {
		accentCol = design.Alpha(design.ColorMutedForeground(), 0.35)
	}
	card.Draw(func(pt *ui.Painter, r ui.Rect) {
		barH := max(float32(12), r.H-16)
		pt.Fill(ui.Rect{X: r.X + 5, Y: r.Y + 8, W: 2.5, H: barH}, accentCol, 1.25)
	})

	if !props.ReadOnly {
		card.ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 && len(e.selectedBlockIDs) == 0 {
				e.selectedBlockID = blk.ID
			}
		})
	}

	card.Children(func() {
		canOpenTarget := (prev.Found || noteExists) && (e.deps.OnOpenNoteLink != nil || e.deps.OnOpenNoteLinkSplit != nil)
		hdr := ui.ButtonBase(c.Key("embed-hdr-"+blk.ID)).
			FillWidth().
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Gap(8).
			Radius(innerBtnRad).
			Padding(2, 4).
			FocusRing(false).
			KeepFocus().
			Label(dispTitle)
		if canOpenTarget {
			hdr.Cursor(ui.CursorPointer)
			if hdr.Hovered() {
				hdr.Background(design.ColorWashHover())
			}
			hdr.ObserveInput(func(ev ui.InputEvent) {
				if (ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputPointerUp) && ev.Button == 0 {
					if ev.Kind == ui.InputPointerDown {
						e.lastLinkClickMods = ev.Mods
					} else if ev.Mods != 0 {
						e.lastLinkClickMods = ev.Mods
					}
				}
			})
			hdr.OnClick(func() {
				splitOpen := e.lastLinkClickMods&(ui.Cmd|ui.Ctrl) != 0
				e.lastLinkClickMods = 0
				navHeading := ""
				if prev.Found {
					navHeading = dispHeading
				}
				e.openNoteLinkTarget(noteID, dispTitle, navHeading, splitOpen)
			})
		}
		hdrHovered := hdr.Hovered()
		hdr.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).MinWidth(0).Children(func() {
				leadCol := theme.Link()
				if !prev.Found {
					leadCol = design.ColorMutedForeground()
				}
				design.Icon(c, "quote", 13, leadCol)
				ui.Text(c, dispTitle).
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					FontWeight(600).
					TextColor(design.ColorForeground()).
					SingleLine()
				if fragBadge != "" {
					ui.Text(c, fragBadge).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(design.ColorMutedForeground()).
						SingleLine()
				}
			})
			extCol := design.Alpha(design.ColorMutedForeground(), 0.72)
			if hdrHovered && canOpenTarget {
				extCol = theme.Link()
			}
			design.Icon(c, "external-link", 13, extCol)
		})

		if !prev.Found {
			if noteExists {
				canOpenExisting := e.deps.OnOpenNoteLink != nil || e.deps.OnOpenNoteLinkSplit != nil
				missingMsg := "Section not found in " + dispTitle + " — click to open note"
				if !canOpenExisting {
					missingMsg = "Section not found in " + dispTitle
				}
				missBtn := ui.ButtonBase(c.Key("embed-missing-"+blk.ID)).
					FillWidth().
					AlignItems(ui.Center).
					Justify(ui.Start).
					Gap(6).
					Radius(innerBtnRad).
					Padding(3, 4).
					FocusRing(false).
					KeepFocus().
					Label(missingMsg)
				if canOpenExisting {
					missBtn.Cursor(ui.CursorPointer)
					if missBtn.Hovered() {
						missBtn.Background(design.ColorWashHover())
					}
					missBtn.ObserveInput(func(ev ui.InputEvent) {
						if (ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputPointerUp) && ev.Button == 0 {
							if ev.Kind == ui.InputPointerDown {
								e.lastLinkClickMods = ev.Mods
							} else if ev.Mods != 0 {
								e.lastLinkClickMods = ev.Mods
							}
						}
					})
					missBtn.OnClick(func() {
						splitOpen := e.lastLinkClickMods&(ui.Cmd|ui.Ctrl) != 0
						e.lastLinkClickMods = 0
						e.openNoteLinkTarget(noteID, dispTitle, "", splitOpen)
					})
				}
				missBtn.Children(func() {
					col := design.ColorMutedForeground()
					if canOpenExisting {
						col = theme.Link()
						design.Icon(c, "arrow-right", 12, col)
					}
					ui.Text(c, missingMsg).
						Font(theme.UIFamily()).
						FontSize(design.TextXS).
						TextColor(col).
						SingleLine()
				})
				return
			}

			canCreate := !props.ReadOnly && e.deps.OnCreateAndLink != nil
			missingMsg := "Referenced note not found — click to create"
			if !canCreate {
				missingMsg = "Referenced note not found"
			}
			missBtn := ui.ButtonBase(c.Key("embed-missing-"+blk.ID)).
				FillWidth().
				AlignItems(ui.Center).
				Justify(ui.Start).
				Gap(6).
				Radius(innerBtnRad).
				Padding(3, 4).
				FocusRing(false).
				KeepFocus().
				Label(missingMsg)
			if canCreate {
				missBtn.Cursor(ui.CursorPointer)
				if missBtn.Hovered() {
					missBtn.Background(design.ColorWashHover())
				}
				missBtn.OnClick(func() {
					id, createdTitle, err := e.deps.OnCreateAndLink(target)
					if err != nil {
						e.notifyToast("error", "Failed to create note", err.Error())
						return
					}
					nextTarget := strings.TrimSpace(createdTitle)
					if nextTarget != "" && nextTarget != target {
						e.mutateBlockSingle(props, blk.ID, false, false, func(w *BlockNode) bool {
							w.SetAttr("target", nextTarget)
							return true
						})
					} else {
						e.invalidate()
					}
					if id != "" && e.deps.OnOpenNoteLink != nil {
						openTitle := nextTarget
						if openTitle == "" {
							openTitle = target
						}
						e.deps.OnOpenNoteLink(id, openTitle, heading)
					}
				})
			}
			missBtn.Children(func() {
				if canCreate {
					design.Icon(c, "plus", 12, theme.Link())
				}
				col := design.ColorMutedForeground()
				if canCreate {
					col = theme.Link()
				}
				ui.Text(c, missingMsg).
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(col).
					SingleLine()
			})
			return
		}

		// Preview body lines
		var bodyLines []string
		for _, ln := range prev.Lines {
			if trimmed := strings.TrimSpace(ln); trimmed != "" {
				bodyLines = append(bodyLines, trimmed)
				if len(bodyLines) >= 6 {
					break
				}
			}
		}
		ui.Column(c).FillWidth().Padding(0, 4).Gap(3).Children(func() {
			if len(bodyLines) > 0 {
				for _, ln := range bodyLines {
					ui.Text(c, ln).
						Font(theme.UIFamily()).
						FontSize(design.TextSM).
						TextColor(design.ColorMutedForeground()).
						MaxLines(2)
				}
			} else if excerpt := strings.TrimSpace(prev.PlainExcerpt); excerpt != "" {
				ui.Text(c, excerpt).
					Font(theme.UIFamily()).
					FontSize(design.TextSM).
					TextColor(design.ColorMutedForeground()).
					MaxLines(4)
			} else {
				ui.Text(c, "Empty note").
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					TextColor(design.Alpha(design.ColorMutedForeground(), 0.72)).
					SingleLine()
			}
		})
	})
}
