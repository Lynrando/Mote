package shell

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/quietui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

// renderHomeView is the clean extension hook for Wave 3B (`p2-home-dev`).
// It renders a functional Quiet.md Home / Folder document view using strictly
// internal/design + internal/theme so core shell tests and navigation work out of the box.
func (a *App) renderHomeView(c *ui.Context) {
	snap := a.st.Snapshot()
	prefs := a.st.Prefs()
	target := a.CurrentTarget()

	folderID := ""
	heading := "我的文档"
	if target.Kind == state.NavFolder && strings.TrimSpace(target.ID) != "" {
		folderID = target.ID
		if f, ok := a.st.FindFolder(folderID); ok {
			heading = f.Name
		}
	}

	tree := buildWorkspaceTree(snap.Folders, snap.Notes, snap.Whiteboards)
	allDocs := state.BuildUnifiedDocs(snap)
	sortMode := state.NormalizeHomeSortMode(prefs.HomeSortMode)

	var subFolders []*folderTreeNode
	if folderID == "" {
		subFolders = tree.RootFolders
	} else if node, ok := tree.ByID[folderID]; ok {
		subFolders = node.Children
	}
	docs := unifiedDocsInFolder(allDocs, folderID, sortMode, prefs.ManualOrder)
	var parentPtr *string
	if folderID != "" {
		fid := folderID
		parentPtr = &fid
	}

	sc := ui.Scroll(c).Key("quiet-home-scroll").Fill()
	design.ApplyScrollbar(sc, 0)
	sc.Children(func() {
		ui.Column(c).Key("quiet-home-outer").
			FillWidth().
			AlignItems(ui.Center).
			Padding(28, 32, 64, 32).
			Children(func() {
				ui.Column(c).Key("quiet-home-inner").
					FillWidth().
					MaxWidth(1040).
					Gap(20).
					Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
							ui.Column(c).Gap(4).Children(func() {
								ui.Text(c, heading).
									Font(theme.UIFamily()).
									FontSize(24).
									FontWeight(600).
									TextColor(design.ColorForeground())
								design.MutedLabel(c, fmt.Sprintf("%d 个文件夹 · %d 篇文档", len(subFolders), len(docs)))
							})
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								design.OutlineButton("home-new-wb").
									Size(design.ButtonSm).
									Icon("board").
									Label("新建白板").
									OnClick(func() { a.CreateWhiteboardAndOpen(parentPtr) }).
									Render(c)
								design.PrimaryButton("home-new-note").
									Size(design.ButtonSm).
									Icon("file-plus").
									Label("新建笔记").
									OnClick(func() { a.CreateNoteAndOpen(parentPtr) }).
									Render(c)
							})
						})

						if len(subFolders) == 0 && len(docs) == 0 {
							design.Card(c, "home-empty-card", func(c *ui.Context) {
								ui.Column(c).FillWidth().Padding(40, 24).Center().Gap(10).Children(func() {
									design.Icon(c, "doc", 28, design.ColorMutedForeground())
									ui.Text(c, "暂无文档").
										Font(theme.UIFamily()).
										FontSize(design.TextSM).
										FontWeight(500).
										TextColor(design.ColorForeground())
									design.MutedLabel(c, "新建笔记、白板或文件夹，开始沉淀你的知识库。")
								})
							}).FillWidth()
							return
						}

						if len(subFolders) > 0 {
							ui.Row(c).Key("home-folders-row").FillWidth().Gap(12).Wrap().Children(func() {
								for _, fn := range subFolders {
									f := fn.Info
									fid := f.ID
									card := design.Card(c, "home-folder-"+fid, func(c *ui.Context) {
										ui.Row(c).FillWidth().Padding(12, 14).Gap(10).AlignItems(ui.Center).Children(func() {
											design.Icon(c, "folder", 18, theme.IconColor())
											ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
												ui.Text(c, f.Name).
													SingleLine().
													Font(theme.UIFamily()).
													FontSize(design.TextSM).
													FontWeight(500).
													TextColor(design.ColorForeground())
												ui.Text(c, fmt.Sprintf("%d 项", state.FolderItemCount(snap, fid))).
													SingleLine().
													Font(theme.UIFamily()).
													FontSize(design.TextXS).
													TextColor(design.ColorMutedForeground())
											})
										})
									})
									card.Width(220).Cursor(ui.CursorPointer).OnClick(func() { a.OpenFolder(fid) })
								}
							})
						}

						if len(docs) > 0 {
							ui.Row(c).Key("home-docs-row").FillWidth().Gap(14).Wrap().Children(func() {
								for _, doc := range docs {
									d := doc
									card := design.Card(c, "home-doc-"+string(d.Kind)+"-"+d.ID, func(c *ui.Context) {
										ui.Column(c).FillWidth().Padding(14).Gap(8).Children(func() {
											ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
												design.Icon(c, docKindIconName(d.Kind), 16, theme.IconMuted())
												ui.Text(c, d.DisplayTitle()).
													SingleLine().
													Grow(1).
													MinWidth(0).
													Font(theme.UIFamily()).
													FontSize(design.TextSM).
													FontWeight(500).
													TextColor(design.ColorForeground())
												if d.Kind == state.DocKindWhiteboard {
													design.NewBadge("白板").Render(c)
												}
											})
											if ex := strings.TrimSpace(d.Excerpt); ex != "" {
												ui.Text(c, truncateRunes(ex, 64)).
													MaxLines(2).
													Font(theme.UIFamily()).
													FontSize(design.TextXS).
													FixedLineHeight(18).
													TextColor(design.ColorMutedForeground())
											}
											ui.Text(c, formatRelativeTime(d.UpdatedAt)).
												SingleLine().
												Font(theme.UIFamily()).
												FontSize(design.TextXS).
												TextColor(design.ColorMutedForeground())
										})
									})
									card.Width(220).Cursor(ui.CursorPointer).OnClick(func() {
										if d.Kind == state.DocKindWhiteboard {
											a.OpenWhiteboard(d.ID)
										} else {
											a.OpenNote(d.ID)
										}
									})
								}
							})
						}
					})
			})
	})
}
