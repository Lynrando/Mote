package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/quietui/contracts"
	"github.com/Lynrando/Mote/internal/quietui/editor"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/quietui/whiteboard"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/theme"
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

			a.mu.Lock()
			a.wbSavingCount++
			a.mu.Unlock()
			defer func() {
				a.mu.Lock()
				if a.wbSavingCount > 0 {
					a.wbSavingCount--
				}
				a.mu.Unlock()
			}()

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
			a.OpenNote(noteID)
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

func (a *App) saveWhiteboardTitle(wbID, nextTitle string) {
	ops := a.st.NoteOps()
	if ops == nil || wbID == "" {
		return
	}
	clean := strings.TrimSpace(nextTitle)
	if clean == "" {
		clean = "未命名白板"
	}
	if sum, ok := a.st.FindWhiteboard(wbID); ok && strings.TrimSpace(sum.Title) == clean {
		return
	}
	if _, err := ops.UpdateWhiteboard(context.Background(), wbID, noteops.UpdateWhiteboardInput{Title: &clean}); err != nil {
		a.ToastError("更新白板标题失败", err.Error())
		return
	}
	if a.wbID == wbID {
		a.wbTitle = clean
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) exportWhiteboardSVG(h interface{ ExportSVG() string }, title string) {
	if h == nil {
		return
	}
	svg := h.ExportSVG()
	name := sanitizeFilename(title, "whiteboard") + ".svg"
	a.saveFileWithDialog(name, []byte(svg), "SVG Image", []string{"svg"})
}

func (a *App) exportWhiteboardPNG(h interface{ ExportPNG() ([]byte, error) }, title string) {
	if h == nil {
		return
	}
	pngBytes, err := h.ExportPNG()
	if err != nil {
		a.ToastError("导出 PNG 失败", err.Error())
		return
	}
	name := sanitizeFilename(title, "whiteboard") + ".png"
	a.saveFileWithDialog(name, pngBytes, "PNG Image", []string{"png"})
}

// renderWhiteboardView mounts internal/quietui/whiteboard full-bleed below the 48pt topbar.
func (a *App) renderWhiteboardView(c *ui.Context, _ state.WorkspaceSnapshot, wbID string) {
	if a.wbHandle == nil {
		a.wbHandle = whiteboard.New(a.buildWhiteboardDeps())
	}
	ui.Box(c).Key("quiet-wb-view-" + wbID).Fill().Children(func() {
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
	delete(a.embeddedWBs, a.wbModalID)
	a.wbModalOpen = false
	a.wbModalHandle = nil
	a.st.RefreshAsync()
	a.st.Invalidate()
}

func (a *App) renderWhiteboardEditorModal(c *ui.Context) {
	if !a.wbModalOpen || a.wbModalHandle == nil {
		return
	}
	ui.Overlay(c, func() {
		design.Scrim(c, "wb-modal-scrim", func() { a.closeWhiteboardModal() }, func(c *ui.Context) {
			panel := ui.Column(c).Key("wb-modal-panel").
				Fill().
				MaxWidth(1320).
				MaxHeight(840).
				Margin(24).
				Radius(design.G.DialogR).
				Background(design.ColorBackground()).
				Clip().
				OnClick(func() {})
			design.ApplyShadows(panel, design.ShadowDialog())

			panel.Children(func() {
				// Modal topbar
				ui.Row(c).Key("wb-modal-hdr").
					FillWidth().
					Height(HeaderH).
					Padding(0, 16).
					Gap(8).
					AlignItems(ui.Center).
					Background(design.ColorPopover()).
					BorderWidth(0, 0, 1, 0).
					BorderColor(design.ColorBorder()).
					Shrink(0).
					Children(func() {
						design.InRaised(func() {
							design.Icon(c, "board", 16, design.ColorForeground())
							ui.Text(c, a.wbModalTitle).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(design.TextSM).
								FontWeight(600).
								TextColor(design.ColorForeground())
							ui.Spacer(c)

							design.OutlineButton("wb-modal-attach").
								Size(design.ButtonSm).
								Icon("file-plus").
								Label("附加笔记").
								OnClick(func() { a.wbModalHandle.OpenNotePicker() }).
								Render(c)
							design.GhostButton("wb-modal-undo").
								Icon("undo-2").
								Tooltip("撤销").
								Disabled(!a.wbModalHandle.CanUndo()).
								OnClick(func() { a.wbModalHandle.Undo() }).
								Render(c)
							design.GhostButton("wb-modal-redo").
								Icon("redo-2").
								Tooltip("重做").
								Disabled(!a.wbModalHandle.CanRedo()).
								OnClick(func() { a.wbModalHandle.Redo() }).
								Render(c)
							design.OutlineButton("wb-modal-svg").
								Size(design.ButtonSm).
								Label("导出 SVG").
								OnClick(func() { a.exportWhiteboardSVG(a.wbModalHandle, a.wbModalTitle) }).
								Render(c)
							design.PrimaryButton("wb-modal-done").
								Size(design.ButtonSm).
								Label("完成").
								OnClick(func() { a.closeWhiteboardModal() }).
								Render(c)
						})
					})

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

// ParsedWhiteboardThumbSVG parses and caches a whiteboard thumbnail SVG (adapting strokes in dark mode).
// Exported for Wave 3B home_view.go document cards.
func (a *App) ParsedWhiteboardThumbSVG(wbID, rawSVG string, dark bool) *ui.SVG {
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
	)
	return r.Replace(svg)
}
