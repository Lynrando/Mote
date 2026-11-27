package shell

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/nav"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/state"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

func (a *App) renderTrashView(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	ui.Scroll(c).Key("trash-scroll").Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 32, 48, 32).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(920).Gap(18).Children(func() {
				ui.Column(c).Gap(3).Children(func() {
					ui.Text(c, "回收站").FontSize(26).FontWeight(600).TextColor(pal.Text)
					ui.Text(c, "已软删除的笔记、目录与白板可随时一键还原，或永久清理释放空间。").
						FontSize(12.5).TextColor(pal.TextTertiary)
				})

				nav.Tabs(c.Key("trash-tabs"), &a.trashTab, nav.TabsProps{
					Variant: nav.TabsRounded,
					Items: []nav.TabItem{
						{Label: fmt.Sprintf("笔记 (%d)", len(snap.DeletedNotes)), Icon: lucide.FileText()},
						{Label: fmt.Sprintf("目录 (%d)", len(snap.DeletedFolders)), Icon: lucide.Folder()},
						{Label: fmt.Sprintf("白板 (%d)", len(snap.DeletedWhiteboards)), Icon: lucide.Frame()},
					},
				}, func(tab int) {
					ui.Column(c).FillWidth().Padding(14, 0, 0, 0).Gap(8).Children(func() {
						switch tab {
						case 0:
							a.renderTrashNotes(c, pal, snap)
						case 1:
							a.renderTrashFolders(c, pal, snap)
						default:
							a.renderTrashWhiteboards(c, pal, snap)
						}
					})
				})
			})
		})
	})
}

func (a *App) renderTrashNotes(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	if len(snap.DeletedNotes) == 0 {
		display.Empty(c.Key("trash-notes-empty"), display.EmptyProps{
			Icon:        lucide.Trash2(),
			Title:       "没有已删除的笔记",
			Description: "删除的笔记会保留在此处，随时可以还原。",
		})
		return
	}
	for _, n := range snap.DeletedNotes {
		item := n
		var delAt int64
		if item.DeletedAt != nil {
			delAt = *item.DeletedAt
		}
		a.renderTrashRow(
			c, pal,
			"trash-note-"+item.ID,
			lucide.FileText(),
			noteDisplayTitle(item.Title, item.Excerpt),
			"删除于 "+formatDateTime(delAt),
			func() { a.restoreNoteFromTrash(item.ID) },
			func() { a.permanentlyDeleteNote(item.ID) },
		)
	}
}

func (a *App) renderTrashFolders(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	if len(snap.DeletedFolders) == 0 {
		display.Empty(c.Key("trash-folders-empty"), display.EmptyProps{
			Icon:        lucide.Folder(),
			Title:       "没有已删除的目录",
			Description: "删除目录不会连带删除其中笔记，可随时还原目录结构。",
		})
		return
	}
	for _, f := range snap.DeletedFolders {
		item := f
		var delAt int64
		if item.DeletedAt != nil {
			delAt = *item.DeletedAt
		}
		a.renderTrashRow(
			c, pal,
			"trash-folder-"+item.ID,
			lucide.Folder(),
			item.Name,
			"删除于 "+formatDateTime(delAt),
			func() { a.restoreFolderFromTrash(item.ID) },
			func() { a.permanentlyDeleteFolder(item.ID) },
		)
	}
}

func (a *App) renderTrashWhiteboards(c *ui.Context, pal theme.Palette, snap state.WorkspaceSnapshot) {
	if len(snap.DeletedWhiteboards) == 0 {
		display.Empty(c.Key("trash-wbs-empty"), display.EmptyProps{
			Icon:        lucide.Frame(),
			Title:       "没有已删除的白板",
			Description: "移入回收站的白板会保留在此处。",
		})
		return
	}
	for _, wb := range snap.DeletedWhiteboards {
		item := wb
		var delAt int64
		if item.DeletedAt != nil {
			delAt = *item.DeletedAt
		}
		a.renderTrashRow(
			c, pal,
			"trash-wb-"+item.ID,
			lucide.Frame(),
			whiteboardDisplayTitle(item.Title),
			fmt.Sprintf("%d 元素 · 删除于 %s", item.ElementCount, formatDateTime(delAt)),
			func() { a.restoreWhiteboardFromTrash(item.ID) },
			func() { a.permanentlyDeleteWhiteboard(item.ID) },
		)
	}
}

func (a *App) renderTrashRow(
	c *ui.Context,
	pal theme.Palette,
	key string,
	icon *ui.SVG,
	title string,
	subtitle string,
	onRestore func(),
	onDeleteForever func(),
) {
	ui.Row(c).Key(key).
		FillWidth().
		Padding(10, 14).
		Radius(10).
		Gap(10).
		AlignItems(ui.Center).
		Background(pal.BgContainer).
		Border(0.5, pal.Border).
		Children(func() {
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).TextColor(pal.TextTertiary)
			ui.Column(c).Grow(1).Shrink(1).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(pal.Text).SingleLine()
				ui.Text(c, subtitle).FontSize(11.5).TextColor(pal.TextTertiary).SingleLine()
			})
			if action.Button(c.Key(key+"-restore"), "还原", action.ButtonProps{
				Variant: action.Default,
				Size:    lobetheme.Small,
			}).Clicked() && onRestore != nil {
				onRestore()
			}
			if action.ActionIcon(c.Key(key+"-perm"), lucide.Trash2(), action.ActionIconProps{
				Size:   lobetheme.Small,
				Danger: true,
				Title:  "永久删除",
			}).Clicked() && onDeleteForever != nil {
				onDeleteForever()
			}
		})
}

func (a *App) restoreNoteFromTrash(id string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.RestoreNote(context.Background(), id); err != nil {
		a.pushToast(feedback.ToastProps{Title: "还原笔记失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "已还原笔记", Type: feedback.ToastSuccess})
}

func (a *App) permanentlyDeleteNote(id string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteNote(context.Background(), id, true); err != nil {
		a.pushToast(feedback.ToastProps{Title: "永久删除失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "已永久删除笔记", Type: feedback.ToastInfo})
}

func (a *App) restoreFolderFromTrash(id string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.RestoreFolder(context.Background(), id); err != nil {
		a.pushToast(feedback.ToastProps{Title: "还原目录失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "已还原目录", Type: feedback.ToastSuccess})
}

func (a *App) permanentlyDeleteFolder(id string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteFolder(context.Background(), id, true); err != nil {
		a.pushToast(feedback.ToastProps{Title: "永久删除目录失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "已永久删除目录", Type: feedback.ToastInfo})
}

func (a *App) restoreWhiteboardFromTrash(id string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.RestoreWhiteboard(context.Background(), id); err != nil {
		a.pushToast(feedback.ToastProps{Title: "还原白板失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "已还原白板", Type: feedback.ToastSuccess})
}

func (a *App) permanentlyDeleteWhiteboard(id string) {
	ops := a.st.NoteOps()
	if ops == nil {
		return
	}
	if _, err := ops.DeleteWhiteboard(context.Background(), id, true); err != nil {
		a.pushToast(feedback.ToastProps{Title: "永久删除白板失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	_ = a.st.Refresh(context.Background())
	a.pushToast(feedback.ToastProps{Title: "已永久删除白板", Type: feedback.ToastInfo})
}
