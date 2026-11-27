package editor

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
)

// --- 1. Grouped "/" Slash Command Menu ---

// SlashCommandItem defines a single entry in the grouped "/" slash command menu.
type SlashCommandItem struct {
	ID          string
	Group       string
	Label       string
	Description string
	Shortcut    string
	Keywords    []string
	Icon        *ui.SVG
	TemplateID  string // non-empty for dynamic template snippet items
}

type slashMenuState struct {
	open        bool
	blockID     string
	startRune   int
	endRune     int
	query       string
	selectedIdx int
}

var baseSlashCommands = []SlashCommandItem{
	// Group 1: 基础块
	{ID: "paragraph", Group: "基础块", Label: "正文段落", Description: "普通文本块", Shortcut: "/p", Keywords: []string{"p", "text", "paragraph", "zw", "dl", "正文", "段落"}, Icon: lucide.FileText()},
	{ID: "h1", Group: "基础块", Label: "标题 1", Description: "大号一级标题", Shortcut: "# ", Keywords: []string{"h1", "heading1", "bt1", "bt", "标题"}, Icon: lucide.Heading1()},
	{ID: "h2", Group: "基础块", Label: "标题 2", Description: "二级章节标题", Shortcut: "## ", Keywords: []string{"h2", "heading2", "bt2", "bt", "标题"}, Icon: lucide.Heading2()},
	{ID: "h3", Group: "基础块", Label: "标题 3", Description: "三级小节标题", Shortcut: "### ", Keywords: []string{"h3", "heading3", "bt3", "bt", "标题"}, Icon: lucide.Heading3()},
	{ID: "h4", Group: "基础块", Label: "标题 4", Description: "四级精细标题", Shortcut: "#### ", Keywords: []string{"h4", "heading4", "bt4", "bt", "标题"}, Icon: lucide.Heading4()},
	{ID: "bulletList", Group: "基础块", Label: "无序列表", Description: "项目符号列表", Shortcut: "- ", Keywords: []string{"ul", "bullet", "list", "wxlb", "lb", "无序", "列表"}, Icon: lucide.List()},
	{ID: "orderedList", Group: "基础块", Label: "有序列表", Description: "数字编号列表", Shortcut: "1. ", Keywords: []string{"ol", "ordered", "number", "yxlb", "lb", "有序", "列表"}, Icon: lucide.List()},
	{ID: "taskList", Group: "基础块", Label: "待办列表", Description: "可勾选任务清单", Shortcut: "[] ", Keywords: []string{"todo", "task", "check", "db", "rw", "待办", "任务"}, Icon: lucide.ListTodo()},
	{ID: "blockquote", Group: "基础块", Label: "引用块", Description: "静谧左竖线引文", Shortcut: "> ", Keywords: []string{"quote", "blockquote", "yy", "引用"}, Icon: lucide.Quote()},
	{ID: "callout", Group: "基础块", Label: "提示块 Callout", Description: "四态信息/提示/注意/随记卡片", Shortcut: "/callout", Keywords: []string{"callout", "alert", "info", "tip", "warn", "ts", "提示", "高亮框"}, Icon: lucide.Sparkles()},
	{ID: "table", Group: "基础块", Label: "表格", Description: "可增删行列的 3×3 表格", Shortcut: "/table", Keywords: []string{"table", "grid", "bg", "表格"}, Icon: lucide.Table()},
	{ID: "horizontalRule", Group: "基础块", Label: "分割线", Description: "极细水平分隔线", Shortcut: "---", Keywords: []string{"hr", "divider", "line", "fgx", "分割线"}, Icon: lucide.Minus()},

	// Group 2: 折叠标题
	{ID: "toggleH1", Group: "折叠标题", Label: "折叠标题 1", Description: "可折叠一级标题块", Shortcut: "># ", Keywords: []string{"th1", "toggle1", "zd1", "zd", "zdbt", "折叠", "折叠标题"}, Icon: lucide.ChevronRight()},
	{ID: "toggleH2", Group: "折叠标题", Label: "折叠标题 2", Description: "可折叠二级标题块", Shortcut: ">## ", Keywords: []string{"th2", "toggle2", "zd2", "zd", "zdbt", "折叠", "折叠标题"}, Icon: lucide.ChevronRight()},
	{ID: "toggleH3", Group: "折叠标题", Label: "折叠标题 3", Description: "可折叠三级标题块", Shortcut: ">### ", Keywords: []string{"th3", "toggle3", "zd3", "zd", "zdbt", "折叠", "折叠标题"}, Icon: lucide.ChevronRight()},
	{ID: "toggleH4", Group: "折叠标题", Label: "折叠标题 4", Description: "可折叠四级标题块", Shortcut: ">#### ", Keywords: []string{"th4", "toggle4", "zd4", "zd", "zdbt", "折叠", "折叠标题"}, Icon: lucide.ChevronRight()},
	{ID: "toggleBlock", Group: "折叠标题", Label: "折叠块", Description: "任意内容折叠收起区", Shortcut: "/toggle", Keywords: []string{"toggle", "collapse", "zdk", "zd", "折叠块"}, Icon: lucide.ChevronRight()},

	// Group 3: 多栏布局
	{ID: "columns2", Group: "多栏布局", Label: "双栏布局", Description: "左右 2 栏自由调宽排版", Shortcut: "/2col", Keywords: []string{"2col", "col2", "columns", "ml", "fl", "sl", "两栏", "双栏", "多栏", "分栏"}, Icon: lucide.Columns2()},
	{ID: "columns3", Group: "多栏布局", Label: "三栏布局", Description: "并排 3 栏自由调宽排版", Shortcut: "/3col", Keywords: []string{"3col", "col3", "columns", "ml", "fl", "sanlan", "三栏", "多栏", "分栏"}, Icon: lucide.Columns3()},
	{ID: "columns4", Group: "多栏布局", Label: "四栏布局", Description: "并排 4 栏自由调宽排版", Shortcut: "/4col", Keywords: []string{"4col", "col4", "columns", "ml", "fl", "silan", "四栏", "多栏", "分栏"}, Icon: lucide.Columns4()},

	// Group 4: 媒体与公式
	{ID: "codeBlock", Group: "媒体与公式", Label: "代码块", Description: "30+ 语言语法高亮代码区", Shortcut: "```", Keywords: []string{"code", "codeblock", "dm", "dmk", "代码", "代码块"}, Icon: lucide.Code()},
	{ID: "blockMath", Group: "媒体与公式", Label: "块级公式", Description: "LaTeX 居中数学公式", Shortcut: "$$", Keywords: []string{"math", "latex", "formula", "gs", "sx", "公式", "数学"}, Icon: lucide.Sigma()},
	{ID: "inlineMath", Group: "媒体与公式", Label: "行内公式", Description: "段内嵌入式 LaTeX 公式", Shortcut: "$...$", Keywords: []string{"imath", "inlinemath", "math", "hngs", "gs", "行内公式"}, Icon: lucide.Sigma()},
	{ID: "mermaid", Group: "媒体与公式", Label: "Mermaid 图表", Description: "流程图/时序图/状态图/类图", Shortcut: "/mermaid", Keywords: []string{"mermaid", "mmd", "diagram", "chart", "lct", "tb", "图表", "流程图"}, Icon: lucide.Sparkles()},
	{ID: "whiteboard", Group: "媒体与公式", Label: "嵌入白板", Description: "新建并嵌入原生无限白板", Shortcut: "/wb", Keywords: []string{"wb", "whiteboard", "canvas", "bb", "hb", "白板", "画板"}, Icon: lucide.PenTool()},
}

// FilterSlashCommands returns slash commands across all 5 groups matching query
// (supports Chinese, English, and Pinyin initial keywords).
func FilterSlashCommands(query string, templates []contracts.TemplateSummary) []SlashCommandItem {
	q := strings.ToLower(strings.TrimSpace(query))
	all := make([]SlashCommandItem, 0, len(baseSlashCommands)+len(templates))
	all = append(all, baseSlashCommands...)
	for _, tpl := range templates {
		all = append(all, SlashCommandItem{
			ID:          "tpl:" + tpl.ID,
			Group:       "模板片段",
			Label:       tpl.Name,
			Description: tpl.Description,
			Shortcut:    "/mb",
			Keywords:    []string{"mb", "tpl", "template", "snippet", "模板", "片段", strings.ToLower(tpl.Name), strings.ToLower(tpl.Description)},
			Icon:        lucide.Sparkles(),
			TemplateID:  tpl.ID,
		})
	}
	if q == "" {
		return all
	}
	out := make([]SlashCommandItem, 0, 12)
	for _, item := range all {
		if matchSlashItem(item, q) {
			out = append(out, item)
		}
	}
	return out
}

func matchSlashItem(item SlashCommandItem, q string) bool {
	if strings.Contains(strings.ToLower(item.Label), q) ||
		strings.Contains(strings.ToLower(item.Description), q) ||
		strings.Contains(strings.ToLower(item.Group), q) ||
		strings.Contains(strings.ToLower(item.Shortcut), q) {
		return true
	}
	for _, kw := range item.Keywords {
		if strings.Contains(strings.ToLower(kw), q) {
			return true
		}
	}
	return false
}

// --- 2. NoteLink ("[[" / "@" + "[[note#heading") Filtering ---

type noteLinkMenuState struct {
	open             bool
	blockID          string
	trigger          MenuTriggerKind
	startRune        int
	endRune          int
	query            string
	notePart         string
	headingPart      string
	hasHeading       bool
	selectedIdx      int
	cachedHeadingFor string
	cachedHeadings   []tiptap.HeadingItem
}

// FilterLinkableNotes sorts and filters candidate notes for [[wikilink]] and @mention menus:
//   - same folder as currentFolderID is prioritized first
//   - exact/prefix title matches outrank substring/fuzzy matches
//   - more recently updated notes break ties
func FilterLinkableNotes(notes []contracts.LinkableNote, currentFolderID *string, query string) []contracts.LinkableNote {
	q := strings.ToLower(strings.TrimSpace(query))
	curFolder := ""
	if currentFolderID != nil {
		curFolder = *currentFolderID
	}

	type scored struct {
		note  contracts.LinkableNote
		score int
		same  bool
	}
	var list []scored
	for _, n := range notes {
		titleLow := strings.ToLower(n.Title)
		folderLow := strings.ToLower(n.FolderPath)
		same := curFolder != "" && n.FolderID != nil && *n.FolderID == curFolder
		score := 0
		if q == "" {
			score = 10
		} else {
			switch {
			case titleLow == q:
				score = 100
			case strings.HasPrefix(titleLow, q):
				score = 80
			case strings.Contains(titleLow, q):
				score = 60
			case strings.Contains(folderLow, q):
				score = 40
			case fuzzySubsequence(titleLow, q):
				score = 25
			default:
				continue
			}
		}
		if same {
			score += 30
		}
		list = append(list, scored{note: n, score: score, same: same})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		if list[i].same != list[j].same {
			return list[i].same
		}
		return list[i].note.UpdatedAt > list[j].note.UpdatedAt
	})
	out := make([]contracts.LinkableNote, len(list))
	for i, s := range list {
		out[i] = s.note
	}
	return out
}

// FilterHeadings filters secondary heading completion items after '#' in [[note#heading.
func FilterHeadings(headings []tiptap.HeadingItem, query string) []tiptap.HeadingItem {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return headings
	}
	var out []tiptap.HeadingItem
	for _, h := range headings {
		low := strings.ToLower(h.Text)
		if strings.Contains(low, q) || fuzzySubsequence(low, q) {
			out = append(out, h)
		}
	}
	return out
}

func fuzzySubsequence(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	nr := []rune(needle)
	ni := 0
	for _, r := range haystack {
		if r == nr[ni] {
			ni++
			if ni == len(nr) {
				return true
			}
		}
	}
	return false
}

// --- Trigger Integration & Execution ---

func (e *BlockEditor) updateInlineMenuTrigger(blk *BlockNode, st *blockRichState) {
	a, caret := st.doc.Selection()
	if a != caret {
		e.closeInlineMenus()
		return
	}
	plain := st.doc.Text().String()
	tm := DetectInlineTrigger(plain, caret)
	switch tm.Kind {
	case TriggerSlash:
		e.linkMenu.open = false
		if !e.slashMenu.open || e.slashMenu.blockID != blk.ID || e.slashMenu.query != tm.Query {
			e.slashMenu.selectedIdx = 0
		}
		e.slashMenu.open = true
		e.slashMenu.blockID = blk.ID
		e.slashMenu.startRune = tm.StartRune
		e.slashMenu.endRune = tm.EndRune
		e.slashMenu.query = tm.Query
	case TriggerWikilink, TriggerMention:
		e.slashMenu.open = false
		if !e.linkMenu.open || e.linkMenu.blockID != blk.ID || e.linkMenu.query != tm.Query {
			e.linkMenu.selectedIdx = 0
		}
		e.linkMenu.open = true
		e.linkMenu.blockID = blk.ID
		e.linkMenu.trigger = tm.Kind
		e.linkMenu.startRune = tm.StartRune
		e.linkMenu.endRune = tm.EndRune
		e.linkMenu.query = tm.Query
		e.linkMenu.notePart = tm.NotePart
		e.linkMenu.headingPart = tm.HeadingPart
		e.linkMenu.hasHeading = tm.HasHeading
	default:
		e.closeInlineMenus()
	}
}

func (e *BlockEditor) closeInlineMenus() {
	e.slashMenu.open = false
	e.linkMenu.open = false
}

func (e *BlockEditor) templatesList(props contracts.BlockEditorProps) []contracts.TemplateSummary {
	if len(props.Templates) > 0 {
		return props.Templates
	}
	if e.deps.Templates != nil {
		return e.deps.Templates()
	}
	return nil
}

func (e *BlockEditor) handleSlashMenuKey(key ui.Key, props contracts.BlockEditorProps, p theme.Palette) bool {
	items := FilterSlashCommands(e.slashMenu.query, e.templatesList(props))
	switch key {
	case ui.KeyEscape:
		e.slashMenu.open = false
		return true
	case ui.KeyDown:
		if len(items) > 0 {
			e.slashMenu.selectedIdx = (e.slashMenu.selectedIdx + 1) % len(items)
		}
		return true
	case ui.KeyUp:
		if len(items) > 0 {
			e.slashMenu.selectedIdx = (e.slashMenu.selectedIdx - 1 + len(items)) % len(items)
		}
		return true
	case ui.KeyEnter, ui.KeyTab:
		if len(items) > 0 {
			idx := clampInt(e.slashMenu.selectedIdx, 0, len(items)-1)
			e.executeSlashCommand(items[idx], props, p)
		} else {
			e.slashMenu.open = false
		}
		return true
	}
	return false
}

// executeSlashCommand strips the "/query" token from the active block and applies cmd.
func (e *BlockEditor) executeSlashCommand(cmd SlashCommandItem, props contracts.BlockEditorProps, p theme.Palette) {
	blkID := e.slashMenu.blockID
	startRune := e.slashMenu.startRune
	endRune := e.slashMenu.endRune
	e.slashMenu.open = false

	loc, ok := e.doc.FindBlock(blkID)
	if !ok {
		return
	}
	blk := loc.Block

	// Remove "/query" trigger text from the block first.
	removeTrigger := func() {
		if st, exists := e.richStates[blk.ID]; exists {
			st.doc.Edit(func(ed *richtext.Edit) {
				ed.ReplaceString(startRune, endRune, "", richtext.Attributes{})
				ed.Select(startRune, startRune)
			})
			blk.Inlines = RichTextToInlines(st.doc.Text(), p, st.reg)
			st.syncedVer = st.doc.Version()
		}
	}

	// Inline math inserts at caret within the current block.
	if cmd.ID == "inlineMath" {
		e.mutateStructural(props, func() bool {
			removeTrigger()
			if st, exists := e.richStates[blk.ID]; exists {
				key := st.reg.nextKey("im_")
				im := InlineNode{Type: "inlineMath", Attrs: map[string]any{"latex": "x^2"}}
				st.reg.inlineMaths[key] = im
				att := makeInlineMathAttachment(key, "x^2", p)
				st.doc.Edit(func(ed *richtext.Edit) {
					ed.ReplaceString(startRune, startRune, string(richtext.ObjectReplacement), richtext.Attributes{
						Link:       inlineMathScheme + key,
						Attachment: att,
					})
					ed.Select(startRune+1, startRune+1)
				})
				blk.Inlines = RichTextToInlines(st.doc.Text(), p, st.reg)
				st.syncedVer = st.doc.Version()
				e.openInlineMathPopover(blk.ID, key, "x^2")
			}
			return true
		})
		return
	}

	// Embedded whiteboard creation via deps.OnCreateWhiteboard.
	if cmd.ID == "whiteboard" {
		wbID, wbTitle := "wb_local", "未命名白板"
		if e.deps.OnCreateWhiteboard != nil {
			id, title, err := e.deps.OnCreateWhiteboard()
			if err != nil {
				return
			}
			wbID, wbTitle = id, title
		}
		e.mutateStructural(props, func() bool {
			removeTrigger()
			wb := NewWhiteboardBlock(wbID, wbTitle, 340)
			if strings.TrimSpace(InlinesPlainText(blk.Inlines)) == "" {
				e.doc.ReplaceBlock(blk.ID, wb, NewParagraphBlock(""))
			} else {
				e.doc.InsertBlockAfter(blk.ID, wb)
			}
			delete(e.richStates, blk.ID)
			return true
		})
		return
	}

	// Template snippet insertion via deps.OnInsertTemplate + tiptap.ApplyTemplateVariables.
	if cmd.TemplateID != "" {
		if e.deps.OnInsertTemplate == nil {
			return
		}
		rawTpl, err := e.deps.OnInsertTemplate(cmd.TemplateID)
		if err != nil || len(rawTpl) == 0 {
			return
		}
		if applied, err := tiptap.ApplyTemplateVariables(rawTpl, time.Now()); err == nil {
			rawTpl = json.RawMessage(applied)
		}
		tplDoc := DecodeDocument(rawTpl)
		if len(tplDoc.Blocks) == 0 {
			return
		}
		e.mutateStructural(props, func() bool {
			removeTrigger()
			if strings.TrimSpace(InlinesPlainText(blk.Inlines)) == "" {
				e.doc.ReplaceBlock(blk.ID, tplDoc.Blocks...)
				delete(e.richStates, blk.ID)
			} else {
				prevID := blk.ID
				for _, tb := range tplDoc.Blocks {
					e.doc.InsertBlockAfter(prevID, tb)
					prevID = tb.ID
				}
			}
			e.requestFocusBlockID = tplDoc.Blocks[0].ID
			return true
		})
		return
	}

	// Standard block conversion / insertion.
	e.mutateStructural(props, func() bool {
		removeTrigger()
		nextID, converted := e.doc.ConvertBlock(blk.ID, cmd.ID)
		if converted {
			delete(e.richStates, blk.ID)
			if cmd.ID == "horizontalRule" {
				after := NewParagraphBlock("")
				e.doc.InsertBlockAfter(nextID, after)
				e.focusedBlockID = after.ID
				e.requestFocusBlockID = after.ID
			} else if cmd.ID == "blockMath" {
				e.mathEditBlockID = nextID
				e.mathEditLatex = `E = mc^2`
			} else {
				if targetLoc, found := e.doc.FindBlock(nextID); found && isInlineBearingBlock(targetLoc.Block.Type) {
					e.rebuildRichStateFromAST(targetLoc.Block, p, startRune)
				}
				e.focusedBlockID = nextID
				e.requestFocusBlockID = nextID
			}
		}
		return converted
	})
}

func (e *BlockEditor) currentNoteFolderID() *string {
	if e.noteID == "" || e.deps.ListLinkableNotes == nil {
		return nil
	}
	for _, n := range e.deps.ListLinkableNotes() {
		if n.ID == e.noteID {
			return n.FolderID
		}
	}
	return nil
}

func (e *BlockEditor) findLinkableNoteByID(id string) (contracts.LinkableNote, bool) {
	if id == "" || e.deps.ListLinkableNotes == nil {
		return contracts.LinkableNote{}, false
	}
	for _, n := range e.deps.ListLinkableNotes() {
		if n.ID == id {
			return n, true
		}
	}
	return contracts.LinkableNote{}, false
}

func (e *BlockEditor) resolveHeadingTargetNote() (contracts.LinkableNote, bool) {
	if e.deps.ListLinkableNotes == nil {
		return contracts.LinkableNote{}, false
	}
	notes := FilterLinkableNotes(e.deps.ListLinkableNotes(), e.currentNoteFolderID(), e.linkMenu.notePart)
	if len(notes) == 0 {
		return contracts.LinkableNote{}, false
	}
	return notes[0], true
}

func (e *BlockEditor) headingsForNote(noteID string) []tiptap.HeadingItem {
	if noteID == "" {
		return nil
	}
	if e.linkMenu.cachedHeadingFor == noteID {
		return e.linkMenu.cachedHeadings
	}
	var items []tiptap.HeadingItem
	if e.deps.FetchHeadings != nil {
		items = e.deps.FetchHeadings(noteID)
	}
	e.linkMenu.cachedHeadingFor = noteID
	e.linkMenu.cachedHeadings = items
	return items
}

func (e *BlockEditor) handleNoteLinkMenuKey(key ui.Key, props contracts.BlockEditorProps, p theme.Palette) bool {
	if e.linkMenu.hasHeading {
		note, ok := e.resolveHeadingTargetNote()
		var headings []tiptap.HeadingItem
		if ok {
			headings = FilterHeadings(e.headingsForNote(note.ID), e.linkMenu.headingPart)
		}
		switch key {
		case ui.KeyEscape:
			e.linkMenu.open = false
			return true
		case ui.KeyDown:
			if len(headings) > 0 {
				e.linkMenu.selectedIdx = (e.linkMenu.selectedIdx + 1) % len(headings)
			}
			return true
		case ui.KeyUp:
			if len(headings) > 0 {
				e.linkMenu.selectedIdx = (e.linkMenu.selectedIdx - 1 + len(headings)) % len(headings)
			}
			return true
		case ui.KeyEnter, ui.KeyTab:
			if ok && len(headings) > 0 {
				idx := clampInt(e.linkMenu.selectedIdx, 0, len(headings)-1)
				e.insertNoteLinkFromMenu(note.ID, note.Title, headings[idx].Text, props, p)
			} else if ok {
				e.insertNoteLinkFromMenu(note.ID, note.Title, e.linkMenu.headingPart, props, p)
			} else {
				e.linkMenu.open = false
			}
			return true
		}
		return false
	}

	var notes []contracts.LinkableNote
	if e.deps.ListLinkableNotes != nil {
		notes = FilterLinkableNotes(e.deps.ListLinkableNotes(), e.currentNoteFolderID(), e.linkMenu.notePart)
	}
	canCreate := strings.TrimSpace(e.linkMenu.notePart) != "" && e.deps.OnCreateAndLink != nil
	total := len(notes)
	if canCreate {
		total++
	}
	switch key {
	case ui.KeyEscape:
		e.linkMenu.open = false
		return true
	case ui.KeyDown:
		if total > 0 {
			e.linkMenu.selectedIdx = (e.linkMenu.selectedIdx + 1) % total
		}
		return true
	case ui.KeyUp:
		if total > 0 {
			e.linkMenu.selectedIdx = (e.linkMenu.selectedIdx - 1 + total) % total
		}
		return true
	case ui.KeyEnter, ui.KeyTab:
		if total == 0 {
			e.linkMenu.open = false
			return true
		}
		idx := clampInt(e.linkMenu.selectedIdx, 0, total-1)
		if idx < len(notes) {
			n := notes[idx]
			e.insertNoteLinkFromMenu(n.ID, n.Title, "", props, p)
		} else if canCreate {
			e.createAndInsertNoteLink(strings.TrimSpace(e.linkMenu.notePart), props, p)
		}
		return true
	}
	return false
}

func (e *BlockEditor) createAndInsertNoteLink(title string, props contracts.BlockEditorProps, p theme.Palette) {
	if e.deps.OnCreateAndLink == nil || title == "" {
		e.linkMenu.open = false
		return
	}
	id, createdTitle, err := e.deps.OnCreateAndLink(title)
	if err != nil {
		e.linkMenu.open = false
		return
	}
	if strings.TrimSpace(createdTitle) == "" {
		createdTitle = title
	}
	e.insertNoteLinkFromMenu(id, createdTitle, "", props, p)
}

func (e *BlockEditor) insertNoteLinkFromMenu(targetID, label, heading string, props contracts.BlockEditorProps, p theme.Palette) {
	blkID := e.linkMenu.blockID
	startRune := e.linkMenu.startRune
	endRune := e.linkMenu.endRune
	trigStr := "wikilink"
	if e.linkMenu.trigger == TriggerMention {
		trigStr = "mention"
	}
	e.linkMenu.open = false

	loc, ok := e.doc.FindBlock(blkID)
	if !ok {
		return
	}
	blk := loc.Block
	st, exists := e.richStates[blk.ID]
	if !exists {
		return
	}

	e.mutateStructural(props, func() bool {
		attrs := map[string]any{
			"targetId": targetID,
			"label":    label,
			"heading":  heading,
			"trigger":  trigStr,
		}
		if targetID == "" {
			attrs["targetId"] = nil
		}
		nlNode := InlineNode{Type: "noteLink", Attrs: attrs}
		key := st.reg.nextKey("nl_")
		st.reg.noteLinks[key] = nlNode
		displayText := noteLinkDisplayLabel(attrs)
		tag := noteLinkTagUnres + key
		if targetID != "" {
			tag = noteLinkTagRes + key
		}
		st.doc.Edit(func(ed *richtext.Edit) {
			ed.ReplaceString(startRune, endRune, displayText, richtext.Attributes{
				Tag:  tag,
				Link: noteLinkScheme + key,
			})
			after := startRune + utf8.RuneCountInString(displayText)
			ed.ReplaceString(after, after, " ", richtext.Attributes{})
			ed.Select(after+1, after+1)
		})
		blk.Inlines = RichTextToInlines(st.doc.Text(), p, st.reg)
		st.syncedVer = st.doc.Version()
		e.focusedBlockID = blk.ID
		e.requestFocusBlockID = blk.ID
		return true
	})
}

// --- Overlay Renderers (SlashMenu, NoteLinkMenu, BubbleMenu, InlineMath Popover) ---

func (e *BlockEditor) renderSlashMenuOverlay(c *ui.Context, props contracts.BlockEditorProps, p theme.Palette) {
	if !e.slashMenu.open || props.ReadOnly {
		return
	}
	items := FilterSlashCommands(e.slashMenu.query, e.templatesList(props))
	ui.Overlay(c, func() {
		ax, ay := e.overlayAnchorPoint(c, 24, 100, 272, 340)
		panel := ui.Column(c).
			Absolute().
			Left(ax).
			Top(ay).
			Width(272).
			MaxHeight(340).
			Background(p.BgElevated).
			Border(0.5, p.Border).
			Radius(10).
			Padding(6).
			Shadow(0, 10, 28, 0, ui.RGBA(0, 0, 0, 0.14)).
			KeepFocus()
		panel.Children(func() {
			if len(items) == 0 {
				ui.Text(c, "无匹配的命令或模板").FontSize(12).TextColor(p.TextTertiary).Padding(10, 12)
				return
			}
			sc := ui.Scroll(c).MaxHeight(324)
			sc.Children(func() {
				col := ui.Column(c).Gap(2)
				col.Children(func() {
					lastGroup := ""
					for idx, item := range items {
						if item.Group != lastGroup {
							lastGroup = item.Group
							ui.Text(c, item.Group).
								FontSize(10.5).FontWeight(600).TextColor(p.TextTertiary).
								Padding(6, 8, 2, 8)
						}
						selected := idx == e.slashMenu.selectedIdx
						row := ui.ButtonBase(c.Key("slash-"+item.ID)).
							WidthPercent(100).
							Padding(6, 8).Radius(6).Gap(8).
							AlignItems(ui.Center).Justify(ui.SpaceBetween).
							Cursor(ui.CursorPointer).
							KeepFocus()
						if selected {
							row.Background(p.PrimarySoft)
						} else if row.Hovered() {
							row.Background(p.BgHover)
						}
						row.Children(func() {
							left := ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).MinWidth(0)
							left.Children(func() {
								ui.Box(c).Size(24, 24).Radius(5).Background(p.BgSubtle).Border(0.5, p.BorderSubtle).
									Justify(ui.Center).AlignItems(ui.Center).Shrink(0).Children(func() {
									if item.Icon != nil {
										ui.Icon(c, item.Icon).Size(13, 13).TextColor(p.TextSecondary)
									}
								})
								txtCol := ui.Column(c).Gap(1).Grow(1).MinWidth(0)
								txtCol.Children(func() {
									ui.Text(c, item.Label).FontSize(12.5).FontWeight(500).TextColor(p.Text).SingleLine()
									if item.Description != "" {
										ui.Text(c, item.Description).FontSize(11).TextColor(p.TextTertiary).SingleLine()
									}
								})
							})
							if item.Shortcut != "" {
								ui.Text(c, item.Shortcut).Font("monospace").FontSize(10.5).TextColor(p.TextTertiary).SingleLine()
							}
						})
						if row.Clicked() {
							chosen := item
							e.executeSlashCommand(chosen, props, p)
						}
					}
				})
			})
		})
	})
}

func (e *BlockEditor) renderNoteLinkMenuOverlay(c *ui.Context, props contracts.BlockEditorProps, p theme.Palette) {
	if !e.linkMenu.open || props.ReadOnly {
		return
	}
	ui.Overlay(c, func() {
		ax, ay := e.overlayAnchorPoint(c, 24, 100, 296, 310)
		panel := ui.Column(c).
			Absolute().
			Left(ax).
			Top(ay).
			Width(296).
			MaxHeight(310).
			Background(p.BgElevated).
			Border(0.5, p.Border).
			Radius(10).
			Padding(6).
			Shadow(0, 10, 28, 0, ui.RGBA(0, 0, 0, 0.14)).
			KeepFocus()

		panel.Children(func() {
			if e.linkMenu.hasHeading {
				note, ok := e.resolveHeadingTargetNote()
				ui.Text(c, "跳转到标题").FontSize(10.5).FontWeight(600).TextColor(p.TextTertiary).Padding(4, 8)
				if !ok {
					ui.Text(c, "未找到匹配笔记").FontSize(12).TextColor(p.TextTertiary).Padding(8)
					return
				}
				headings := FilterHeadings(e.headingsForNote(note.ID), e.linkMenu.headingPart)
				if len(headings) == 0 {
					ui.Text(c, "该笔记暂无匹配标题").FontSize(12).TextColor(p.TextTertiary).Padding(8)
					return
				}
				sc := ui.Scroll(c).MaxHeight(260)
				sc.Children(func() {
					col := ui.Column(c).Gap(2)
					col.Children(func() {
						for idx, h := range headings {
							selected := idx == e.linkMenu.selectedIdx
							row := ui.ButtonBase(c.Key("nl-head-"+itoa(idx))).
								WidthPercent(100).
								Padding(6, 8).Radius(6).Gap(6).
								Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).
								KeepFocus()
							if selected {
								row.Background(p.PrimarySoft)
							} else if row.Hovered() {
								row.Background(p.BgHover)
							}
							row.Children(func() {
								prefix := "H" + itoa(h.Level)
								if h.Kind == "toggleHeading" {
									prefix = "▸ H" + itoa(h.Level)
								}
								ui.Text(c, prefix).Font("monospace").FontSize(10.5).TextColor(p.TextTertiary).MinWidth(26)
								ui.Text(c, h.Text).FontSize(12.5).TextColor(p.Text).SingleLine()
							})
							if row.Clicked() {
								headingText := h.Text
								e.insertNoteLinkFromMenu(note.ID, note.Title, headingText, props, p)
							}
						}
					})
				})
				return
			}

			// Primary note picker mode
			var notes []contracts.LinkableNote
			if e.deps.ListLinkableNotes != nil {
				notes = FilterLinkableNotes(e.deps.ListLinkableNotes(), e.currentNoteFolderID(), e.linkMenu.notePart)
			}
			ui.Text(c, "引用笔记（输入 # 选择标题）").FontSize(10.5).FontWeight(600).TextColor(p.TextTertiary).Padding(4, 8)
			sc := ui.Scroll(c).MaxHeight(260)
			sc.Children(func() {
				col := ui.Column(c).Gap(2)
				col.Children(func() {
					for idx, n := range notes {
						selected := idx == e.linkMenu.selectedIdx
						row := ui.ButtonBase(c.Key("nl-note-"+n.ID)).
							WidthPercent(100).
							Padding(6, 8).Radius(6).Gap(8).
							Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).
							KeepFocus()
						if selected {
							row.Background(p.PrimarySoft)
						} else if row.Hovered() {
							row.Background(p.BgHover)
						}
						row.Children(func() {
							ui.Icon(c, lucide.FileText()).Size(13, 13).TextColor(p.TextSecondary)
							meta := ui.Column(c).Gap(1).Grow(1).MinWidth(0)
							meta.Children(func() {
								title := n.Title
								if strings.TrimSpace(title) == "" {
									title = "无标题笔记"
								}
								ui.Text(c, title).FontSize(12.5).FontWeight(500).TextColor(p.Text).SingleLine()
								if n.FolderPath != "" {
									ui.Text(c, n.FolderPath).FontSize(10.5).TextColor(p.TextTertiary).SingleLine()
								}
							})
						})
						if row.Clicked() {
							chosen := n
							e.insertNoteLinkFromMenu(chosen.ID, chosen.Title, "", props, p)
						}
					}
					if q := strings.TrimSpace(e.linkMenu.notePart); q != "" && e.deps.OnCreateAndLink != nil {
						createIdx := len(notes)
						row := ui.ButtonBase(c.Key("nl-create")).
							WidthPercent(100).
							Padding(6, 8).Radius(6).Gap(6).
							Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).
							KeepFocus()
						if e.linkMenu.selectedIdx == createIdx {
							row.Background(p.PrimarySoft)
						} else if row.Hovered() {
							row.Background(p.BgHover)
						}
						row.Children(func() {
							ui.Icon(c, lucide.Plus()).Size(13, 13).TextColor(p.Primary)
							ui.Text(c, "创建并链接 \""+q+"\"").FontSize(12.5).FontWeight(500).TextColor(p.Primary).SingleLine()
						})
						if row.Clicked() {
							e.createAndInsertNoteLink(q, props, p)
						}
					} else if len(notes) == 0 {
						ui.Text(c, "暂无可链接笔记").FontSize(12).TextColor(p.TextTertiary).Padding(8)
					}
				})
			})
		})
	})
}

// renderBubbleMenuOverlay shows the Quiet floating formatting bar when the focused rich-text block
// has a non-empty text selection: B / I / S / U / Code / Link + 9 TextColors + 6 HighlightColors.
func (e *BlockEditor) renderBubbleMenuOverlay(c *ui.Context, props contracts.BlockEditorProps, p theme.Palette) {
	if props.ReadOnly || e.focusedBlockID == "" || e.slashMenu.open || e.linkMenu.open {
		return
	}
	st, ok := e.richStates[e.focusedBlockID]
	if !ok {
		return
	}
	a, z := st.doc.Selection()
	if a == z && !e.linkInputOpen {
		e.bubbleColorOpen = false
		e.bubbleHighlightOpen = false
		return
	}
	loc, found := e.doc.FindBlock(e.focusedBlockID)
	if !found {
		return
	}
	blk := loc.Block
	fmtState := st.doc.Formatting()

	syncAfterFormat := func() {
		before := e.doc.Clone()
		blk.Inlines = RichTextToInlines(st.doc.Text(), p, st.reg)
		st.syncedVer = st.doc.Version()
		e.history.Push(before, blk.ID, a, z, "", e.now())
		e.emitChange(props)
	}

	ui.Overlay(c, func() {
		ax, topY := e.bubbleOverlayPoint(c, 48, 36, 290, 40)
		wrap := ui.Column(c).
			Absolute().
			Left(ax).
			Top(topY).
			Gap(4)
		wrap.Children(func() {
			bar := ui.Row(c).
				Background(p.BgElevated).
				Border(0.5, p.Border).
				Radius(8).
				Padding(4, 6).
				Gap(2).
				AlignItems(ui.Center).
				Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.12)).
				KeepFocus()

			bar.Children(func() {
				fmtBtn := func(label string, active bool, fn func()) {
					b := ui.ButtonBase(c).
						Height(26).MinWidth(26).Padding(0, 6).Radius(5).
						Justify(ui.Center).AlignItems(ui.Center).
						Cursor(ui.CursorPointer).KeepFocus()
					if active {
						b.Background(p.PrimarySoft)
					} else if b.Hovered() {
						b.Background(p.BgHover)
					}
					col := p.Text
					if active {
						col = p.Primary
					}
					b.Children(func() {
						ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(col).SingleLine()
					})
					if b.Clicked() {
						fn()
						syncAfterFormat()
					}
				}

				fmtBtn("B", fmtState.Bold == richtext.FormatOn, func() { st.doc.ToggleBold() })
				fmtBtn("I", fmtState.Italic == richtext.FormatOn, func() { st.doc.ToggleItalic() })
				fmtBtn("S", fmtState.Strikethrough == richtext.FormatOn, func() { st.doc.ToggleStrikethrough() })
				fmtBtn("U", fmtState.Underline == richtext.FormatOn, func() { st.doc.ToggleUnderline() })
				fmtBtn("</>", fmtState.Code == richtext.FormatOn, func() { st.doc.ToggleCode() })

				// Link toggle button
				linkBtn := ui.ButtonBase(c).
					Height(26).Padding(0, 6).Radius(5).
					Justify(ui.Center).AlignItems(ui.Center).
					Cursor(ui.CursorPointer).KeepFocus()
				if fmtState.Link != "" || e.linkInputOpen {
					linkBtn.Background(p.PrimarySoft)
				} else if linkBtn.Hovered() {
					linkBtn.Background(p.BgHover)
				}
				linkBtn.Children(func() {
					ui.Icon(c, lucide.Link()).Size(13, 13).TextColor(p.Text)
				})
				if linkBtn.Clicked() {
					e.linkInputOpen = !e.linkInputOpen
					e.linkInputBlockID = blk.ID
					e.linkInputText = fmtState.Link
					e.bubbleColorOpen = false
					e.bubbleHighlightOpen = false
				}

				ui.Box(c).Width(1).Height(16).Background(p.BorderSubtle).MarginX(3)

				// Text color A ▾ trigger (9 Quiet colors)
				colBtn := ui.ButtonBase(c).
					Height(26).Padding(0, 7).Radius(5).Gap(3).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).KeepFocus()
				if e.bubbleColorOpen {
					colBtn.Background(p.PrimarySoft)
				} else if colBtn.Hovered() {
					colBtn.Background(p.BgHover)
				}
				colBtn.Children(func() {
					tc := p.Text
					if fmtState.Attributes.Color.A > 0 {
						tc = fmtState.Attributes.Color
					}
					ui.Text(c, "A ▾").FontSize(12).FontWeight(600).TextColor(tc).SingleLine()
				})
				if colBtn.Clicked() {
					e.bubbleColorOpen = !e.bubbleColorOpen
					e.bubbleHighlightOpen = false
					e.linkInputOpen = false
				}

				// Highlight color trigger (6 Quiet soft highlights)
				hlBtn := ui.ButtonBase(c).
					Height(26).Padding(0, 7).Radius(5).Gap(3).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).KeepFocus()
				if e.bubbleHighlightOpen {
					hlBtn.Background(p.PrimarySoft)
				} else if hlBtn.Hovered() {
					hlBtn.Background(p.BgHover)
				}
				hlBtn.Children(func() {
					ui.Icon(c, lucide.Highlighter()).Size(13, 13).TextColor(p.Text)
				})
				if hlBtn.Clicked() {
					e.bubbleHighlightOpen = !e.bubbleHighlightOpen
					e.bubbleColorOpen = false
					e.linkInputOpen = false
				}
			})

			// 9-color Quiet Text Color swatch palette
			if e.bubbleColorOpen {
				pal := ui.Row(c).
					Background(p.BgElevated).Border(0.5, p.Border).Radius(8).
					Padding(6, 8).Gap(5).AlignItems(ui.Center).
					Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.12)).
					KeepFocus()
				pal.Children(func() {
					for _, sw := range p.TextColors {
						swatch := sw
						btn := ui.ButtonBase(c).
							Size(22, 22).Radius(5).Border(0.5, p.Border).
							Justify(ui.Center).AlignItems(ui.Center).
							Cursor(ui.CursorPointer).KeepFocus()
						if btn.Hovered() {
							btn.Background(p.BgHover)
						}
						btn.Children(func() {
							ui.Text(c, "A").FontSize(12).FontWeight(600).TextColor(swatch.Color)
						})
						if btn.Clicked() {
							st.doc.Format(func(at *richtext.Attributes) {
								if swatch.Hex == "" {
									at.Color = ui.Color{}
								} else {
									at.Color = swatch.Color
									st.reg.colorHex[swatch.Color] = swatch.Hex
								}
							})
							e.bubbleColorOpen = false
							syncAfterFormat()
						}
					}
				})
			}

			// 6-color Quiet Highlight swatch palette + clear
			if e.bubbleHighlightOpen {
				pal := ui.Row(c).
					Background(p.BgElevated).Border(0.5, p.Border).Radius(8).
					Padding(6, 8).Gap(5).AlignItems(ui.Center).
					Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.12)).
					KeepFocus()
				pal.Children(func() {
					clearBtn := ui.ButtonBase(c).
						Height(22).Padding(0, 6).Radius(5).Border(0.5, p.Border).
						Justify(ui.Center).AlignItems(ui.Center).
						Cursor(ui.CursorPointer).KeepFocus()
					clearBtn.Children(func() {
						ui.Text(c, "无").FontSize(11).TextColor(p.TextSecondary)
					})
					if clearBtn.Clicked() {
						st.doc.Format(func(at *richtext.Attributes) {
							at.Background = ui.Color{}
						})
						e.bubbleHighlightOpen = false
						syncAfterFormat()
					}
					for _, sw := range p.HighlightColors {
						swatch := sw
						btn := ui.ButtonBase(c).
							Size(22, 22).Radius(5).
							Background(swatch.Color).
							Border(0.5, p.Border).
							Cursor(ui.CursorPointer).KeepFocus()
						if btn.Clicked() {
							st.doc.Format(func(at *richtext.Attributes) {
								at.Background = swatch.Color
								st.reg.bgHex[swatch.Color] = swatch.Hex
							})
							e.bubbleHighlightOpen = false
							syncAfterFormat()
						}
					}
				})
			}

			// Inline Link URL editor
			if e.linkInputOpen && e.linkInputBlockID == blk.ID {
				linkBar := ui.Row(c).
					Background(p.BgElevated).Border(0.5, p.Border).Radius(8).
					Padding(6, 8).Gap(6).AlignItems(ui.Center).
					Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.12))
				linkBar.Children(func() {
					ui.TextInputBase(c, &e.linkInputText).
						Width(200).FontSize(12).TextColor(p.Text).
						Background(p.BgSubtle).Border(0.5, p.Border).Radius(5).Padding(4, 8).
						Placeholder("https://example.com").PlaceholderColor(p.TextTertiary)
					okBtn := action.Button(c, "应用", action.ButtonProps{Variant: action.Primary, Size: lobetheme.Small})
					if okBtn.Clicked() {
						st.doc.SetLink(strings.TrimSpace(e.linkInputText))
						e.linkInputOpen = false
						syncAfterFormat()
					}
					if fmtState.Link != "" {
						rmBtn := action.Button(c, "移除", action.ButtonProps{Variant: action.Text, Size: lobetheme.Small})
						if rmBtn.Clicked() {
							st.doc.SetLink("")
							e.linkInputOpen = false
							syncAfterFormat()
						}
					}
				})
			}
		})
	})
}

// renderInlineMathPopoverOverlay displays a Quiet LaTeX editor popover when an inlineMath chip is clicked.
func (e *BlockEditor) renderInlineMathPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps, p theme.Palette) {
	if e.inlineMathEditBlockID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.inlineMathEditBlockID)
	if !ok {
		e.inlineMathEditBlockID = ""
		return
	}
	blk := loc.Block
	renderer := e.activeRenderer(props)

	ui.Overlay(c, func() {
		ax, ay := e.overlayAnchorPoint(c, 48, 120, 320, 156)
		panel := ui.Column(c).
			Absolute().
			Left(ax).
			Top(ay).
			Width(320).
			Padding(12).
			Gap(8).
			Radius(10).
			Background(p.BgElevated).
			Border(0.5, p.Border).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.14))
		panel.Children(func() {
			hdr := ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center)
			hdr.Children(func() {
				ui.Text(c, "编辑行内公式 (LaTeX)").FontSize(12).FontWeight(500).TextColor(p.TextSecondary)
				done := action.Button(c, "完成", action.ButtonProps{Variant: action.Primary, Size: lobetheme.Small})
				if done.Clicked() {
					e.inlineMathEditBlockID = ""
				}
			})
			inp := ui.TextInputBase(c, &e.inlineMathEditLatex).
				Font("monospace").FontSize(13).TextColor(p.Text).
				Background(p.BgCode).Border(0.5, p.BorderCode).
				Radius(6).Padding(6, 8).
				Placeholder(`\alpha + \beta`)
			if inp.Changed() {
				nextLatex := e.inlineMathEditLatex
				e.mutateCoalesced(props, "imath:"+blk.ID+":"+e.inlineMathEditKey, func() bool {
					if e.inlineMathEditIndex >= 0 && e.inlineMathEditIndex < len(blk.Inlines) && blk.Inlines[e.inlineMathEditIndex].Type == "inlineMath" {
						if blk.Inlines[e.inlineMathEditIndex].Attrs == nil {
							blk.Inlines[e.inlineMathEditIndex].Attrs = map[string]any{}
						}
						blk.Inlines[e.inlineMathEditIndex].Attrs["latex"] = nextLatex
					} else if st, exists := e.richStates[blk.ID]; exists && e.inlineMathEditKey != "" {
						if im, has := st.reg.inlineMaths[e.inlineMathEditKey]; has {
							if im.Attrs == nil {
								im.Attrs = map[string]any{}
							}
							im.Attrs["latex"] = nextLatex
							st.reg.inlineMaths[e.inlineMathEditKey] = im
							blk.Inlines = RichTextToInlines(st.doc.Text(), p, st.reg)
						}
					}
					e.rebuildRichStateFromAST(blk, p, -1)
					return true
				})
			}
			prev := ui.Row(c).Padding(6, 10).Radius(6).Background(p.BgPaper).Border(0.5, p.BorderSubtle).AlignItems(ui.Center)
			prev.Children(func() {
				renderer.RenderInlineMath(c, e.inlineMathEditLatex, 15, p.Dark)
			})
		})
	})
}

func (e *BlockEditor) overlayAnchorPoint(c *ui.Context, fallbackX, fallbackY, panelW, panelH float32) (float32, float32) {
	b := e.focusedAnchorBounds
	x := fallbackX
	y := fallbackY
	hasAnchor := b.W > 0 || b.H > 0
	if hasAnchor {
		x = b.X + e.focusedCaretRect.X
		y = b.Y + e.focusedCaretRect.Y + e.focusedCaretRect.H + 6
	}
	const margin = float32(12)
	winW, winH := c.Size()
	if winW > 0 && panelW > 0 {
		maxX := max(margin, winW-panelW-margin)
		if x > maxX {
			x = maxX
		}
	}
	if winH > 0 && panelH > 0 && y+panelH > winH-margin {
		if hasAnchor {
			if aboveY := b.Y + e.focusedCaretRect.Y - panelH - 6; aboveY >= margin {
				y = aboveY
			} else {
				y = max(margin, winH-panelH-margin)
			}
		} else {
			y = max(margin, winH-panelH-margin)
		}
	}
	if x < margin {
		x = margin
	}
	if y < margin {
		y = margin
	}
	return x, y
}

func (e *BlockEditor) bubbleOverlayPoint(c *ui.Context, fallbackX, fallbackY, panelW, panelH float32) (float32, float32) {
	b := e.focusedAnchorBounds
	x := fallbackX
	y := fallbackY
	const margin = float32(8)
	if b.W > 0 || b.H > 0 {
		x = b.X + e.focusedCaretRect.X
		y = b.Y + e.focusedCaretRect.Y - panelH - 6
		if y < margin {
			y = b.Y + e.focusedCaretRect.Y + e.focusedCaretRect.H + 6
		}
	}
	winW, winH := c.Size()
	if winW > 0 && panelW > 0 {
		maxX := max(margin, winW-panelW-margin)
		if x > maxX {
			x = maxX
		}
	}
	if winH > 0 && panelH > 0 {
		maxY := max(margin, winH-panelH-margin)
		if y > maxY {
			y = maxY
		}
	}
	if x < margin {
		x = margin
	}
	if y < margin {
		y = margin
	}
	return x, y
}
