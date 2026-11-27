package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/editor"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// QuickNoteView renders the floating 640×800 Option+Space Quick Note native GPU window.
// Pressing Cmd+Enter or clicking "保存并新建" immediately saves to local SQLite and broadcasts
// via events.Broker so the main window updates live; pressing Esc closes/hides the window.
func (a *App) QuickNoteView(c *ui.Context) {
	prefs := a.st.Prefs()
	theme.Apply(c, prefs.ThemeMode)
	pal := theme.PaletteOf(c)

	a.drainToasts(c)

	if a.qnEditor == nil {
		a.qnEditor = editor.New(a.buildQuickNoteEditorDeps())
	}

	// Window-level shortcuts for Quick Note
	if c.Shortcut(ui.Cmd, ui.KeyEnter) {
		a.saveQuickNoteAndReset()
	}
	if c.Shortcut(0, ui.KeyEscape) {
		a.closeQuickNoteWindow()
	}

	c.Root().Background(pal.BgPaper)

	bar := c.TitleBar()
	padLeft := max(bar.Left+12, 76)
	barH := max(bar.Height, 42)

	ui.Column(c).Key("qn-root").Fill().Background(pal.BgPaper).Children(func() {
		// Frameless draggable topbar
		ui.Row(c).Key("qn-topbar").
			FillWidth().
			Height(barH).
			Padding(0, 14, 0, padLeft).
			Gap(8).
			AlignItems(ui.Center).
			BorderWidth(0, 0, 0.5, 0).
			BorderColor(pal.BorderSubtle).
			DragWindow().
			Children(func() {
				display.Icon(c, lucide.FilePlus(), display.IconProps{Size: display.IconSmall}).TextColor(pal.Primary)
				ui.Text(c, "Quick Note").FontSize(13.5).FontWeight(600).TextColor(pal.Text).SingleLine()
				ui.Spacer(c)
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					display.Hotkey(c, "mod+enter", display.HotkeyProps{Size: lobetheme.Small, Compact: true})
					ui.Text(c, "保存").FontSize(11).TextColor(pal.TextTertiary).SingleLine()
					display.Hotkey(c, "esc", display.HotkeyProps{Size: lobetheme.Small, Compact: true})
					ui.Text(c, "关闭").FontSize(11).TextColor(pal.TextTertiary).SingleLine()
				})
			})

		// Quiet paper title field
		ui.Column(c).Key("qn-title-wrap").FillWidth().Padding(16, 20, 8, 20).Gap(6).Children(func() {
			titleInp := ui.TextInputBase(c.Key(fmt.Sprintf("qn-title-%d", a.qnDraftSeq)), &a.qnTitle).
				FillWidth().
				FontSize(22).
				FontWeight(600).
				TextColor(pal.Text).
				Placeholder("快速记录想法（标题可选）…").
				PlaceholderColor(pal.TextFaint).
				FocusRing(false)
			if titleInp.Submitted() && a.qnEditor != nil {
				a.qnEditor.Focus()
			}
			ui.Box(c).FillWidth().Height(0.5).Background(pal.BorderSubtle)
		})

		// Compact native GPU block editor
		ui.Box(c).Key("qn-editor-wrap").FillWidth().Grow(1).Shrink(1).MinHeight(180).Padding(0, 12).Children(func() {
			a.qnEditor.Render(c, contracts.BlockEditorProps{
				NoteID:           fmt.Sprintf("quicknote-%d", a.qnDraftSeq),
				InitialJSON:      tiptap.EmptyDocBytes(),
				Compact:          true,
				ReadOnly:         false,
				ShowTOC:          false,
				Placeholder:      "直接输入内容，支持 Markdown 快捷键、/ 块菜单、#标签 与 [[双链]]…",
				Typography:       prefs.Typography,
				Renderer:         a.renderer,
				OnSubmitShortcut: func() { a.saveQuickNoteAndReset() },
				OnEscape:         func() { a.closeQuickNoteWindow() },
			})
		})

		// Bottom action bar: quick tags + Close + Save & New
		ui.Row(c).Key("qn-footer").
			FillWidth().
			Padding(10, 16).
			Gap(10).
			AlignItems(ui.Center).
			Background(pal.BgSubtle).
			BorderWidth(0.5, 0, 0, 0).
			BorderColor(pal.BorderSubtle).
			Children(func() {
				display.Icon(c, lucide.Hash(), display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
				ui.TextInputBase(c.Key("qn-tags-input"), &a.qnTagsText).
					Grow(1).
					Height(28).
					PaddingX(6).
					Radius(6).
					FontSize(12.5).
					TextColor(pal.Text).
					Placeholder("标签（逗号分隔，可选）").
					PlaceholderColor(pal.TextTertiary).
					FocusRing(false)

				if action.Button(c.Key("qn-close-btn"), "关闭", action.ButtonProps{
					Variant: action.Default,
					Size:    lobetheme.Small,
				}).Clicked() {
					a.closeQuickNoteWindow()
				}

				if action.Button(c.Key("qn-save-btn"), "保存并新建", action.ButtonProps{
					Variant: action.Primary,
					Size:    lobetheme.Small,
				}).Clicked() {
					a.saveQuickNoteAndReset()
				}
			})
	})

	feedback.ToastHost(c, feedback.ToastHostProps{Placement: feedback.ToastBottomRight})
}

func (a *App) closeQuickNoteWindow() {
	a.mu.Lock()
	fn := a.qnCloseFn
	a.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (a *App) saveQuickNoteAndReset() {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	var docJSON json.RawMessage
	if a.qnEditor != nil {
		a.qnEditor.Flush()
		docJSON = a.qnEditor.GetDocumentJSON()
	}
	if len(bytes.TrimSpace(docJSON)) == 0 {
		docJSON = tiptap.EmptyDocBytes()
	}

	title := strings.TrimSpace(a.qnTitle)
	plainText, _, _, _ := tiptap.ExtractProjection(docJSON)
	if title == "" && strings.TrimSpace(plainText) == "" {
		a.pushToast(feedback.ToastProps{Title: "请输入内容后再保存", Type: feedback.ToastWarning, Timeout: 2 * time.Second})
		return
	}

	var tags []string
	for _, raw := range strings.Split(a.qnTagsText, ",") {
		if t := strings.TrimSpace(strings.TrimPrefix(raw, "#")); t != "" {
			tags = append(tags, t)
		}
	}

	created, err := ops.CreateNote(context.Background(), noteops.CreateNoteInput{
		Title:       title,
		ContentJSON: docJSON,
		Tags:        tags,
	})
	if err != nil {
		a.pushToast(feedback.ToastProps{Title: "保存 Quick Note 失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}

	// Reset draft cleanly for the next rapid capture.
	a.qnTitle = ""
	a.qnTagsText = ""
	a.qnDraftSeq++
	if a.qnEditor != nil {
		a.qnEditor.SetDocument(fmt.Sprintf("quicknote-%d", a.qnDraftSeq), tiptap.EmptyDocBytes())
	}

	a.st.RefreshAsync()
	a.pushToast(feedback.ToastProps{
		Title:       "已保存到 Mote",
		Description: noteDisplayTitle(created.Title, created.Excerpt),
		Type:        feedback.ToastSuccess,
		Timeout:     2500 * time.Millisecond,
	})
}
