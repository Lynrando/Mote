package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/editor"
	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/nativeui/whiteboard"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (a *App) buildWhiteboardDeps() contracts.WhiteboardDeps {
	return contracts.WhiteboardDeps{
		LoadWhiteboard: func(wbID string) (*model.Whiteboard, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return nil, fmt.Errorf("noteops unavailable")
			}
			return ops.GetWhiteboard(context.Background(), wbID)
		},
		SaveWhiteboard: func(wbID string, payload contracts.WhiteboardSavePayload) (*model.Whiteboard, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return nil, fmt.Errorf("noteops unavailable")
			}
			in := noteops.UpdateWhiteboardInput{
				Title: payload.Title,
			}
			if len(payload.SceneJSON) > 0 {
				raw := append(json.RawMessage(nil), payload.SceneJSON...)
				in.SceneJSON = &raw
			}
			if payload.ThumbnailSVG != "" {
				svg := payload.ThumbnailSVG
				in.ThumbnailSVG = &svg
			}
			updated, err := ops.UpdateWhiteboard(context.Background(), wbID, in)
			if err == nil {
				a.st.RefreshAsync()
			}
			return updated, err
		},
		ListNotes: func() []noteops.NoteSummary {
			return a.st.Snapshot().Notes
		},
		ListFolders: func() []noteops.FolderInfo {
			return a.st.Snapshot().Folders
		},
		FetchNoteJSON: func(noteID string) (string, json.RawMessage, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return "", nil, fmt.Errorf("noteops unavailable")
			}
			detail, err := ops.GetNote(context.Background(), noteID)
			if err != nil {
				return "", nil, err
			}
			return detail.Title, detail.ContentJSON, nil
		},
		SaveNoteJSON: func(noteID string, contentJSON json.RawMessage) error {
			ops := a.st.NoteOps()
			if ops == nil {
				return fmt.Errorf("noteops unavailable")
			}
			raw := append(json.RawMessage(nil), contentJSON...)
			_, err := ops.UpdateNote(context.Background(), noteID, noteops.UpdateNoteInput{
				ContentJSON: &raw,
			})
			if err == nil {
				a.st.RefreshAsync()
			}
			return err
		},
		CreateNoteForAttach: func(title string, folderID *string) (*noteops.NoteSummary, error) {
			ops := a.st.NoteOps()
			if ops == nil {
				return nil, fmt.Errorf("noteops unavailable")
			}
			created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
				Title:    strings.TrimSpace(title),
				FolderID: folderID,
			})
			if err != nil {
				return nil, err
			}
			_ = a.st.Refresh(context.Background())
			sum := created.NoteSummary
			return &sum, nil
		},
		OpenNote: func(noteID string) {
			a.NavigateTo(state.NavTarget{Kind: state.NavNote, ID: noteID})
		},
		UploadBlob: func(filename, mimeType string, data []byte) (*contracts.UploadedBlob, error) {
			return a.uploadBlob(filename, mimeType, data)
		},
		GetBlobBitmap: a.st.GetBlobBitmap,
		RenderEmbeddedNoteEditor: func(c *ui.Context, params contracts.EmbeddedNoteEditorParams) {
			a.renderWhiteboardExpandedNoteEditor(c, params)
		},
		Invalidate: a.st.Invalidate,
	}
}

func (a *App) renderWhiteboardExpandedNoteEditor(c *ui.Context, params contracts.EmbeddedNoteEditorParams) {
	ed, ok := a.wbNoteEditors[params.NoteID]
	if !ok || ed == nil {
		ed = editor.New(a.buildEditorDeps())
		a.wbNoteEditors[params.NoteID] = ed
	}
	prefs := a.st.Prefs()
	ed.Render(c, contracts.BlockEditorProps{
		NoteID:          params.NoteID,
		InitialJSON:     params.InitialJSON,
		ExternalJSON:    params.ExternalJSON,
		ExternalVersion: params.ExternalVersion,
		Compact:         true,
		ReadOnly:        params.ReadOnly,
		ShowTOC:         false,
		Placeholder:     "在白板卡片内直接书写…",
		Typography:      prefs.Typography,
		Renderer:        a.renderer,
		OnChange:        params.OnChange,
	})
}

func (a *App) syncWhiteboardHeader(wbID string) {
	a.wbID = wbID
	if sum, ok := a.st.FindWhiteboard(wbID); ok {
		a.wbTitle = whiteboardDisplayTitle(sum.Title)
		a.wbPinned = sum.Pinned
		return
	}
	ops := a.st.NoteOps()
	if ops != nil {
		if wb, err := ops.GetWhiteboard(context.Background(), wbID); err == nil && wb != nil {
			a.wbTitle = whiteboardDisplayTitle(wb.Title)
			a.wbPinned = wb.Pinned
			return
		}
	}
	a.wbTitle = "未命名白板"
	a.wbPinned = false
}

// renderWhiteboardsGalleryView renders the Quiet.md gallery of all standalone whiteboards
// with cached Light/Dark-adaptive SVG thumbnails, element & note badges, inline rename, and actions.
func (a *App) renderWhiteboardsGalleryView(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	boards := standaloneWhiteboards(snap.Whiteboards)

	ui.Scroll(c).Key("wb-gallery-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 32, 48, 32).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(1080).Gap(20).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.End).Justify(ui.SpaceBetween).Gap(12).Children(func() {
					ui.Column(c).Gap(3).Children(func() {
						ui.Text(c, "白板").FontSize(26).FontWeight(600).TextColor(pal.Text)
						ui.Text(c, fmt.Sprintf("无限思维画布 · %d 个独立白板 · 支持从侧边栏直接拖入笔记与目录", len(boards))).
							FontSize(12.5).TextColor(pal.TextTertiary)
					})
					if action.Button(c.Key("wb-gal-new-btn"), "+ 新建白板", action.ButtonProps{
						Variant: action.Primary,
					}).Clicked() {
						a.createWhiteboardAndOpen(nil)
					}
				})

				if len(boards) == 0 {
					display.Empty(c.Key("wb-gal-empty"), display.EmptyProps{
						Icon:        lucide.Frame(),
						Title:       "还没有独立白板",
						Description: "创建无限白板整理架构图、便签，或直接把笔记卡片铺在画布上展开编辑。",
						Action: func() {
							if action.Button(c.Key("wb-gal-empty-new"), "+ 创建第一个白板", action.ButtonProps{
								Variant: action.Primary,
							}).Clicked() {
								a.createWhiteboardAndOpen(nil)
							}
						},
					})
					return
				}

				ui.Row(c).Key("wb-gal-grid").FillWidth().Gap(18).Wrap().AlignItems(ui.Start).Children(func() {
					// Inline "+ 新建白板" card
					newCard := ui.ButtonBase(c.Key("wb-gal-new-card")).
						Label("新建白板").
						Width(280).
						Height(228).
						Radius(12).
						Column().
						AlignItems(ui.Center).
						Justify(ui.Center).
						Gap(8).
						Background(pal.BgSubtle.Alpha(0.65)).
						Border(1, pal.BorderStrong).
						BorderStyle(ui.BorderDashed).
						Cursor(ui.CursorPointer)
					if newCard.Hovered() {
						newCard.Background(pal.PrimarySoft.Alpha(0.45)).Border(1, pal.Primary)
					}
					newCard.Children(func() {
						ui.Box(c).Size(38, 38).Radius(19).Background(pal.BgContainer).Border(0.5, pal.Border).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconMiddle}).TextColor(pal.Primary)
						})
						ui.Text(c, "新建白板").FontSize(13.5).FontWeight(500).TextColor(pal.TextSecondary)
					})
					if newCard.Clicked() {
						a.createWhiteboardAndOpen(nil)
					}

					for _, wb := range boards {
						a.renderWhiteboardGalleryCard(c, pal, wb)
					}
				})
			})
		})
	})
}

func (a *App) renderWhiteboardGalleryCard(c *ui.Context, pal theme.Palette, wb model.WhiteboardSummary) {
	title := whiteboardDisplayTitle(wb.Title)
	card := ui.Box(c).Key("wb-card-"+wb.ID).
		Width(280).
		Height(228).
		Radius(12).
		Background(pal.BgContainer).
		Border(0.75, pal.Border).
		Clip().
		Column().
		Cursor(ui.CursorPointer)

	hovered := card.Hovered()
	if hovered {
		card.Border(1, pal.Primary.Alpha(0.55))
		if pal.Dark {
			card.Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.38))
		} else {
			card.Shadow(0, 6, 18, 0, ui.RGBA(15, 23, 42, 0.08))
		}
	}

	var actionClicked bool

	card.Children(func() {
		// Top 16:10 thumbnail preview surface
		thumbBox := ui.Box(c).FillWidth().Height(152).Background(pal.WhiteboardBg).
			BorderWidth(0, 0, 0.5, 0).BorderColor(pal.BorderSubtle).Clip()

		thumbSVG := a.parsedWhiteboardThumbSVG(wb.ID, wb.ThumbnailSVG, pal.Dark)
		thumbBox.Children(func() {
			if thumbSVG != nil {
				ui.Box(c).Fill().Padding(10).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Image(c, thumbSVG).Fill().Fit(ui.Contain)
				})
			} else {
				// Minimal quiet dot-grid placeholder for empty whiteboards
				ui.Box(c).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
					step := float32(18)
					for y := r.Y + 12; y < r.Y+r.H-6; y += step {
						for x := r.X + 12; x < r.X+r.W-6; x += step {
							p.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: 1.5}, pal.WhiteboardDot, 1)
						}
					}
				})
				ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
					AlignItems(ui.Center).Justify(ui.Center).Gap(4).IgnoreInput(true).Children(func() {
					display.Icon(c, lucide.Frame(), display.IconProps{Size: display.IconMiddle}).TextColor(pal.TextTertiary)
					ui.Text(c, "空白画布").FontSize(11.5).TextColor(pal.TextTertiary)
				})
			}
		})

		// Footer metadata + hover actions
		ui.Column(c).FillWidth().Grow(1).Padding(10, 12).Gap(5).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				if a.wbRenamingID == wb.ID {
					inp := ui.TextInputBase(c.Key("wb-card-rename-"+wb.ID), &a.wbRenamingText).
						Grow(1).
						Height(24).
						PaddingX(6).
						Radius(5).
						Background(pal.BgSubtle).
						Border(1, pal.Primary).
						FontSize(13).
						TextColor(pal.Text).
						FocusRing(false)
					actionClicked = true
					if inp.Shortcut(0, ui.KeyEscape) {
						a.wbRenamingID = ""
						a.wbRenamingText = ""
					} else if inp.Submitted() || inp.FocusLeft() {
						nextName := a.wbRenamingText
						a.wbRenamingID = ""
						a.wbRenamingText = ""
						a.saveWhiteboardTitle(wb.ID, nextName)
					}
				} else {
					ui.Text(c, title).FontSize(13.5).FontWeight(600).TextColor(pal.Text).Grow(1).Shrink(1).SingleLine()

					if hovered || wb.Pinned {
						pinBtn := action.ActionIcon(c.Key("wb-card-pin-"+wb.ID), lucide.Star(), action.ActionIconProps{
							Size:      lobetheme.Small,
							GlyphSize: 12,
							BlockSize: 20,
							Active:    wb.Pinned,
							Title:     "置顶白板",
						})
						if wb.Pinned {
							pinBtn.TextColor(pal.Warning)
						}
						if pinBtn.Clicked() {
							actionClicked = true
							a.toggleWhiteboardPin(wb.ID, wb.Pinned)
						}
					}
					if hovered {
						if action.ActionIcon(c.Key("wb-card-renbtn-"+wb.ID), lucide.Pencil(), action.ActionIconProps{
							Size:      lobetheme.Small,
							GlyphSize: 12,
							BlockSize: 20,
							Title:     "重命名",
						}).Clicked() {
							actionClicked = true
							a.wbRenamingID = wb.ID
							a.wbRenamingText = title
						}
						if action.ActionIcon(c.Key("wb-card-del-"+wb.ID), lucide.Trash2(), action.ActionIconProps{
							Size:      lobetheme.Small,
							GlyphSize: 12,
							BlockSize: 20,
							Danger:    true,
							Title:     "移入回收站",
						}).Clicked() {
							actionClicked = true
							a.deleteWhiteboardToTrash(wb.ID)
						}
					}
				}
			})

			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
				meta := fmt.Sprintf("%d 元素", wb.ElementCount)
				if len(wb.AttachedNoteIDs) > 0 {
					meta += fmt.Sprintf(" · %d 篇笔记", len(wb.AttachedNoteIDs))
				}
				ui.Text(c, meta).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
				ui.Text(c, formatRelativeTime(wb.UpdatedAt)).FontSize(11).TextColor(pal.TextTertiary).SingleLine()
			})
		})
	})

	if !actionClicked && card.Clicked() {
		a.syncWhiteboardHeader(wb.ID)
		a.NavigateTo(state.NavTarget{Kind: state.NavWhiteboard, ID: wb.ID})
	}
}

func (a *App) parsedWhiteboardThumbSVG(wbID, rawSVG string, dark bool) *ui.SVG {
	trimmed := strings.TrimSpace(rawSVG)
	if trimmed == "" {
		return nil
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(trimmed))
	mode := "L"
	if dark {
		mode = "D"
	}
	key := fmt.Sprintf("%s:%s:%x", wbID, mode, h.Sum64())

	a.mu.Lock()
	if cached, ok := a.wbThumbCache[key]; ok {
		a.mu.Unlock()
		return cached
	}
	if a.wbThumbFailed[key] {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()

	src := trimmed
	if dark {
		src = adaptSVGForDarkSurface(src)
	}
	parsed, err := ui.ParseSVG([]byte(src))
	a.mu.Lock()
	if err != nil || parsed == nil {
		a.wbThumbFailed[key] = true
		a.mu.Unlock()
		return nil
	}
	if len(a.wbThumbCache) > 64 {
		clear(a.wbThumbCache)
	}
	a.wbThumbCache[key] = parsed
	a.mu.Unlock()
	return parsed
}

// adaptSVGForDarkSurface softly remaps Quiet light-paper strokes and fills stored inside
// thumbnail_svg so thumbnails stay legible and balanced on Dark surfaces.
func adaptSVGForDarkSurface(svg string) string {
	r := strings.NewReplacer(
		"#1f2329", "#ececed",
		"#1F2329", "#ececed",
		"#191919", "#e4e4e7",
		"#5c6370", "#a1a1aa",
		"#5C6370", "#a1a1aa",
		"#8c939f", "#71717a",
		"#ffffff", "#242426",
		"#FFFFFF", "#242426",
		"#f7f7f8", "#161617",
		"#f2f3f5", "#2a2b2f",
		"#fdf4cf", "#3c341d",
		"#FDF4CF", "#3c341d",
		"#dff5e8", "#1e362a",
		"#DFF5E8", "#1e362a",
		"#e1effd", "#1d2f45",
		"#E1EFFD", "#1d2f45",
		"#fce6ea", "#3e222a",
		"#FCE6EA", "#3e222a",
		"#f3efe6", "#312e29",
		"#F3EFE6", "#312e29",
		// Sticky note foreground text ink & borders (sun/mint/sky/rose/sand)
		"#3f3415", "#f5e7b5",
		"#3F3415", "#f5e7b5",
		"#e8d896", "#6b5c31",
		"#E8D896", "#6b5c31",
		"#193b29", "#c5edd6",
		"#193B29", "#c5edd6",
		"#b2dfc6", "#315744",
		"#B2DFC6", "#315744",
		"#1a3454", "#c7e0fc",
		"#1A3454", "#c7e0fc",
		"#b5d4f5", "#314f73",
		"#B5D4F5", "#314F73",
		"#4c1d28", "#f7cad3",
		"#4C1D28", "#f7cad3",
		"#efc0c9", "#633743",
		"#EFC0C9", "#633743",
		"#332f28", "#e6dfd3",
		"#332F28", "#e6dfd3",
		"#dcd5c6", "#4e4941",
		"#DCD5C6", "#4e4941",
	)
	return r.Replace(svg)
}

// renderWhiteboardWorkspaceView mounts the full-bleed native GPU infinite whiteboard canvas.
func (a *App) renderWhiteboardWorkspaceView(c *ui.Context, _ theme.Palette, _ state.WorkspaceSnapshot, wbID string) {
	if a.wbHandle == nil {
		a.wbHandle = whiteboard.New(a.buildWhiteboardDeps())
	}
	ui.Box(c).Key("wb-workspace-"+wbID).FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
		a.wbHandle.Render(c, contracts.WhiteboardProps{
			WhiteboardID: wbID,
			ReadOnly:     false,
			Embedded:     false,
			OnTitleChange: func(nextTitle string) {
				a.wbTitle = whiteboardDisplayTitle(nextTitle)
			},
		})
	})
}

// renderEmbeddedWhiteboardBlock renders an inline /白板 block preview inside a note's BlockEditor.
func (a *App) renderEmbeddedWhiteboardBlock(c *ui.Context, wbID string, height float32) {
	h, ok := a.embeddedWBs[wbID]
	if !ok || h == nil {
		h = whiteboard.New(a.buildWhiteboardDeps())
		a.embeddedWBs[wbID] = h
	}
	h.Render(c, contracts.WhiteboardProps{
		WhiteboardID: wbID,
		ReadOnly:     true,
		Embedded:     true,
		Height:       height,
		OnOpenModal: func(id string) {
			a.openWhiteboardModal(id)
		},
	})
}

func (a *App) openWhiteboardModal(wbID string) {
	id := strings.TrimSpace(wbID)
	if id == "" {
		return
	}
	a.wbModalID = id
	a.wbModalTitle = "内嵌白板"
	if ops := a.st.NoteOps(); ops != nil {
		if wb, err := ops.GetWhiteboard(context.Background(), id); err == nil && wb != nil {
			a.wbModalTitle = whiteboardDisplayTitle(wb.Title)
		}
	}
	a.wbModalHandle = whiteboard.New(a.buildWhiteboardDeps())
	a.wbModalOpen = true
	a.st.Invalidate()
}

func (a *App) closeWhiteboardModal() {
	if !a.wbModalOpen {
		return
	}
	if a.wbModalHandle != nil {
		_ = a.wbModalHandle.FlushSave()
	}
	// Drop cached embedded preview handle so the inline block refreshes immediately from SQLite.
	delete(a.embeddedWBs, a.wbModalID)
	a.wbModalOpen = false
	a.wbModalHandle = nil
	a.st.RefreshAsync()
	a.st.Invalidate()
}

func (a *App) renderWhiteboardEditorModal(c *ui.Context, pal theme.Palette, _ state.WorkspaceSnapshot) {
	if !a.wbModalOpen || a.wbModalHandle == nil {
		return
	}
	ui.Overlay(c, func() {
		backdrop := ui.Box(c).Key("wb-modal-overlay").
			Fill().
			Padding(24).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Background(ui.RGBA(0, 0, 0, 0.45))

		if backdrop.Shortcut(0, ui.KeyEscape) {
			a.closeWhiteboardModal()
		}

		backdrop.Children(func() {
			panel := ui.Column(c).Key("wb-modal-panel").
				FillWidth().
				FillHeight().
				MaxWidth(1360).
				MaxHeight(860).
				Radius(14).
				Background(pal.BgPaper).
				Border(0.75, pal.BorderStrong).
				Clip()

			if pal.Dark {
				panel.Shadow(0, 16, 48, 0, ui.RGBA(0, 0, 0, 0.6))
			} else {
				panel.Shadow(0, 16, 48, 0, ui.RGBA(15, 23, 42, 0.22))
			}

			panel.Children(func() {
				// Modal topbar
				ui.Row(c).Key("wb-modal-hdr").
					FillWidth().
					Height(48).
					PaddingX(16).
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.BgContainer).
					BorderWidth(0, 0, 0.5, 0).
					BorderColor(pal.BorderSubtle).
					Children(func() {
						display.Icon(c, lucide.Frame(), display.IconProps{Size: display.IconSmall}).TextColor(pal.Primary)
						ui.Text(c, a.wbModalTitle).FontSize(14).FontWeight(600).TextColor(pal.Text).SingleLine()
						ui.Spacer(c)

						if action.Button(c.Key("wb-modal-attach"), "附加笔记", action.ButtonProps{
							Variant: action.Filled,
							Size:    lobetheme.Small,
						}).Clicked() {
							a.wbModalHandle.OpenNotePicker()
						}
						if action.ActionIcon(c.Key("wb-modal-undo"), lucide.Undo2(), action.ActionIconProps{
							Size:  lobetheme.Small,
							Title: "撤销",
						}).Clicked() {
							a.wbModalHandle.Undo()
						}
						if action.ActionIcon(c.Key("wb-modal-redo"), lucide.Redo2(), action.ActionIconProps{
							Size:  lobetheme.Small,
							Title: "重做",
						}).Clicked() {
							a.wbModalHandle.Redo()
						}
						if action.Button(c.Key("wb-modal-svg"), "导出 SVG", action.ButtonProps{
							Variant: action.Default,
							Size:    lobetheme.Small,
						}).Clicked() {
							a.exportWhiteboardSVG(a.wbModalHandle, a.wbModalTitle)
						}
						if action.Button(c.Key("wb-modal-png"), "导出 PNG", action.ButtonProps{
							Variant: action.Default,
							Size:    lobetheme.Small,
						}).Clicked() {
							a.exportWhiteboardPNG(a.wbModalHandle, a.wbModalTitle)
						}
						if action.Button(c.Key("wb-modal-done"), "完成", action.ButtonProps{
							Variant: action.Primary,
							Size:    lobetheme.Small,
						}).Clicked() {
							a.closeWhiteboardModal()
						}
					})

				// Full interactive GPU canvas
				ui.Box(c).FillWidth().Grow(1).Shrink(1).MinHeight(0).Children(func() {
					a.wbModalHandle.Render(c, contracts.WhiteboardProps{
						WhiteboardID: a.wbModalID,
						ReadOnly:     false,
						Embedded:     false,
					})
				})
			})
		})
	})
}
