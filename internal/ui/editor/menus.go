package editor

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/tiptap"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

// --- 1. Structured Grouped "/" Slash Command Menu ---

// SlashCommandItem defines a single entry in the structured grouped "/" slash command menu.
type SlashCommandItem struct {
	ID          string
	Group       string
	Label       string
	Description string
	Shortcut    string
	Keywords    []string
	IconName    string
	IconHue     string // optional theme.TextColor hue name (empty -> ColorForeground)
	TemplateID  string // non-empty for dynamic template snippet items
}

type slashMenuState struct {
	open             bool
	blockID          string
	startRune        int
	endRune          int
	query            string
	selectedIdx      int
	lastHoveredRow   int // 0 = none, idx+1 = row idx (Radix-style pointer-vs-keyboard priority)
	scrollToSelected bool
	fromHandle       bool
	handleAnchorRect ui.Rect
}

var baseSlashCommands = []SlashCommandItem{
	// Group 1: Basic
	{ID: "paragraph", Group: "Basic", Label: "Text", Shortcut: "/p", Keywords: []string{"p", "text", "paragraph", "zw", "dl", "zhengwen", "wenben", "duanluo", "正文", "文本", "段落"}, IconName: "type", IconHue: "blue"},
	{ID: "h1", Group: "Basic", Label: "Heading 1", Shortcut: "#", Keywords: []string{"#", "h1", "heading1", "bt1", "yjbt", "biaoti", "biaoti1", "yijibiaoti", "标题1", "一级标题", "大标题"}, IconName: "heading-1", IconHue: "blue"},
	{ID: "h2", Group: "Basic", Label: "Heading 2", Shortcut: "##", Keywords: []string{"##", "h2", "heading2", "bt2", "ejbt", "biaoti2", "erjibiaoti", "标题2", "二级标题", "中标题"}, IconName: "heading-2", IconHue: "blue"},
	{ID: "h3", Group: "Basic", Label: "Heading 3", Shortcut: "###", Keywords: []string{"###", "h3", "heading3", "bt3", "sjbt", "biaoti3", "sanjibiaoti", "标题3", "三级标题", "小标题"}, IconName: "heading-3", IconHue: "blue"},
	{ID: "toggleH1", Group: "Basic", Label: "Toggle heading 1", Description: "Collapsible section", Shortcut: ">#", Keywords: []string{">#", "toggleh1", "toggle heading 1", "zdbt1", "zhediebiaoti1", "折叠标题1", "折叠一级标题"}, IconName: "heading-1", IconHue: "blue"},
	{ID: "toggleH2", Group: "Basic", Label: "Toggle heading 2", Description: "Collapsible section", Shortcut: ">##", Keywords: []string{">##", "toggleh2", "toggle heading 2", "zdbt2", "zhediebiaoti2", "折叠标题2", "折叠二级标题"}, IconName: "heading-2", IconHue: "blue"},
	{ID: "toggleH3", Group: "Basic", Label: "Toggle heading 3", Description: "Collapsible section", Shortcut: ">###", Keywords: []string{">###", "toggleh3", "toggle heading 3", "zdbt3", "zhediebiaoti3", "折叠标题3", "折叠三级标题"}, IconName: "heading-3", IconHue: "blue"},

	// Group 2: Lists & Quotes
	{ID: "taskList", Group: "Lists & Quotes", Label: "To-do list", Shortcut: "[]", Keywords: []string{"[]", "todo", "to-do", "task", "check", "rw", "daiban", "renwu", "qingdan", "待办", "任务", "清单"}, IconName: "todo", IconHue: "purple"},
	{ID: "bulletList", Group: "Lists & Quotes", Label: "Bulleted list", Shortcut: "-", Keywords: []string{"-", "ul", "bullet", "list", "wxlb", "lb", "wuxu", "liebiao", "wuxuliebiao", "无序", "列表"}, IconName: "list", IconHue: "purple"},
	{ID: "orderedList", Group: "Lists & Quotes", Label: "Numbered list", Shortcut: "1.", Keywords: []string{"1.", "ol", "ordered", "number", "numbered", "yxlb", "lb", "youxu", "bianhao", "youxuliebiao", "有序", "编号", "列表"}, IconName: "list-ordered", IconHue: "purple"},
	{ID: "toggleBlock", Group: "Lists & Quotes", Label: "Toggle list", Description: "Collapsible nested items", Shortcut: "/toggle", Keywords: []string{"toggle", "togglelist", "collapse", "zdlb", "zdk", "zd", "zhedie", "zhedieliebiao", "zhediekuai", "折叠", "折叠列表", "折叠块", "展开", "收起"}, IconName: "chevron-right", IconHue: "purple"},
	{ID: "blockquote", Group: "Lists & Quotes", Label: "Quote", Shortcut: ">", Keywords: []string{">", "\"", "quote", "blockquote", "yy", "yinyong", "yinwen", "引用", "引文", "摘录"}, IconName: "quote", IconHue: "blue"},
	{ID: "callout", Group: "Lists & Quotes", Label: "Callout", Description: "Highlighted note box", Shortcut: "/callout", Keywords: []string{"callout", "alert", "info", "tip", "warn", "ts", "glk", "tishi", "tishikuang", "gaoliang", "提示", "提示框", "高亮块"}, IconName: "callout", IconHue: "orange"},
	{ID: "horizontalRule", Group: "Lists & Quotes", Label: "Divider", Shortcut: "---", Keywords: []string{"---", "hr", "divider", "line", "fgx", "fengexian", "分隔线", "分割线"}, IconName: "divider", IconHue: "orange"},

	// Group 3: Layout & Data
	{ID: "columns2", Group: "Layout & Data", Label: "Two columns", Shortcut: "/2col", Keywords: []string{"2col", "col2", "columns", "two", "ml", "fl", "sl", "lianglan", "shuanglan", "fenlan", "duolan", "两栏", "双栏", "分栏", "多栏"}, IconName: "columns-2", IconHue: "purple"},
	{ID: "columns3", Group: "Layout & Data", Label: "Three columns", Shortcut: "/3col", Keywords: []string{"3col", "col3", "columns", "three", "ml", "fl", "sanlan", "fenlan", "duolan", "三栏", "分栏", "多栏"}, IconName: "columns-3", IconHue: "purple"},
	{ID: "table", Group: "Layout & Data", Label: "Table", Shortcut: "/table", Keywords: []string{"table", "grid", "bg", "biaoge", "shuju", "表格", "数据"}, IconName: "table", IconHue: "blue"},
	{ID: "collection", Group: "Layout & Data", Label: "Collection", Description: "Embed a live Collection view", Shortcut: "/col", Keywords: []string{"col", "collection", "db", "database", "jh", "sjk", "jihe", "shujuku", "集合", "数据库", "内嵌视图"}, IconName: "layers", IconHue: "blue"},
	{ID: "embed", Group: "Layout & Data", Label: "Embed note", Description: "Transclude a note or section", Shortcut: "/embed", Keywords: []string{"embed", "transclude", "include", "note", "section", "引用", "嵌入", "块引用", "笔记引用", "qr", "yy"}, IconName: "quote", IconHue: "blue"},

	// Group 4: Diagrams & Media
	{ID: "codeBlock", Group: "Diagrams & Media", Label: "Code block", Description: "Syntax-highlighted snippet", Shortcut: "```", Keywords: []string{"```", "code", "codeblock", "dm", "dmk", "daima", "daimakuai", "代码", "代码块"}, IconName: "braces", IconHue: "green"},
	{ID: "whiteboard", Group: "Diagrams & Media", Label: "Canvas", Description: "Infinite vector canvas", Shortcut: "/canvas", Keywords: []string{"canvas", "board", "wb", "whiteboard", "bb", "hb", "baiban", "huaban", "huabu", "白板", "画板", "画布"}, IconName: "board", IconHue: "green"},
	{ID: "blockMath", Group: "Diagrams & Media", Label: "Equation", Description: "Formatted math expression", Shortcut: "$$", Keywords: []string{"$$", "math", "latex", "formula", "equation", "gs", "sx", "gongshi", "shuxue", "公式", "数学", "数学公式"}, IconName: "sigma", IconHue: ""},
	{ID: "mermaid", Group: "Diagrams & Media", Label: "Mermaid diagram", Description: "Flowchart, sequence, or state", Shortcut: "/mermaid", Keywords: []string{"mermaid", "mmd", "diagram", "chart", "lct", "tb", "liuchengtu", "tubiao", "图表", "流程图", "时序图", "架构图"}, IconName: "list-tree", IconHue: "green"},
	{ID: "image", Group: "Diagrams & Media", Label: "Image", Shortcut: "/img", Keywords: []string{"img", "image", "pic", "photo", "tp", "tupian", "chatu", "图片", "插图"}, IconName: "image", IconHue: "yellow"},
	{ID: "attachment", Group: "Diagrams & Media", Label: "File / Attachment", Shortcut: "/file", Keywords: []string{"file", "attach", "attachment", "pdf", "doc", "fj", "wj", "fujian", "wenjian", "附件", "文件"}, IconName: "paperclip", IconHue: "blue"},

	// Group 5: Page
	{ID: "tag", Group: "Page", Label: "Add tag", Description: "Edit page #tags", Shortcut: "/tag", Keywords: []string{"tag", "tags", "label", "bq", "biaoqian", "标签"}, IconName: "hash", IconHue: "purple"},
}

// FilterSlashCommands returns slash commands across all structured groups matching query
// across English title, subtitle, alias, Chinese/pinyin keywords, and markdown trigger.
// Templates live exclusively inside Collections (see #40), so legacy global templates are omitted from "/".
func FilterSlashCommands(query string, _ []contracts.TemplateSummary) []SlashCommandItem {
	q := strings.ToLower(strings.TrimSpace(query))
	all := make([]SlashCommandItem, 0, len(baseSlashCommands))
	all = append(all, baseSlashCommands...)
	if q == "" {
		return all
	}
	type rankedItem struct {
		item SlashCommandItem
		rank int
		idx  int
	}
	var ranked []rankedItem
	for i, item := range all {
		if r, ok := rankSlashItem(item, q); ok {
			ranked = append(ranked, rankedItem{item: item, rank: r, idx: i})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].rank != ranked[j].rank {
			return ranked[i].rank < ranked[j].rank
		}
		return ranked[i].idx < ranked[j].idx
	})
	out := make([]SlashCommandItem, len(ranked))
	for i, r := range ranked {
		out[i] = r.item
	}
	return out
}

func rankSlashItem(item SlashCommandItem, q string) (int, bool) {
	labelLow := strings.ToLower(item.Label)
	descLow := strings.ToLower(item.Description)
	shortRaw := strings.ToLower(item.Shortcut)
	shortLow := strings.TrimPrefix(shortRaw, "/")
	groupLow := strings.ToLower(item.Group)

	if labelLow == q || shortRaw == q || shortLow == q {
		return 0, true
	}
	for _, kw := range item.Keywords {
		if strings.ToLower(kw) == q {
			return 0, true
		}
	}
	if strings.HasPrefix(labelLow, q) || strings.HasPrefix(shortRaw, q) || strings.HasPrefix(shortLow, q) {
		return 1, true
	}
	for _, kw := range item.Keywords {
		if strings.HasPrefix(strings.ToLower(kw), q) {
			return 1, true
		}
	}
	if strings.Contains(labelLow, q) || strings.Contains(descLow, q) || strings.Contains(shortRaw, q) {
		return 2, true
	}
	for _, kw := range item.Keywords {
		if strings.Contains(strings.ToLower(kw), q) {
			return 2, true
		}
	}
	if strings.Contains(groupLow, q) {
		return 3, true
	}
	if fuzzySubsequence(labelLow, q) || fuzzySubsequence(descLow, q) {
		return 4, true
	}
	for _, kw := range item.Keywords {
		if fuzzySubsequence(strings.ToLower(kw), q) {
			return 4, true
		}
	}
	return 99, false
}

// --- 2. NoteLink ("[[" / "@" + "[[note#heading") Filtering ---

type noteLinkMenuState struct {
	open                bool
	blockID             string
	trigger             MenuTriggerKind
	startRune           int
	endRune             int
	query               string
	notePart            string
	headingPart         string
	hasHeading          bool
	selectedIdx         int
	lastHoveredRow      int // 0 = none, idx+1 = row idx (Radix-style pointer-vs-keyboard priority)
	scrollToSelected    bool
	lockedHeadingNoteID string
	cachedHeadingFor    string
	cachedHeadingAt     time.Time
	cachedHeadingDocVer uint64
	cachedHeadings      []tiptap.HeadingItem
}

// FilterLinkableNotes sorts and filters candidate notes for [[wikilink]] and @mention menus.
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
		e.linkMenu.lastHoveredRow = 0
		e.linkMenu.scrollToSelected = false
		if !e.slashMenu.open || e.slashMenu.blockID != blk.ID || e.slashMenu.query != tm.Query {
			e.slashMenu.selectedIdx = 0
			e.slashMenu.lastHoveredRow = 0
			e.slashMenu.scrollToSelected = true
		}
		e.slashMenu.open = true
		e.slashMenu.blockID = blk.ID
		e.slashMenu.startRune = tm.StartRune
		e.slashMenu.endRune = tm.EndRune
		e.slashMenu.query = tm.Query
		e.slashMenu.fromHandle = false
	case TriggerWikilink, TriggerMention:
		e.slashMenu.open = false
		e.slashMenu.lastHoveredRow = 0
		e.slashMenu.scrollToSelected = false
		wasOpenSame := e.linkMenu.open && e.linkMenu.blockID == blk.ID
		wasHeading := e.linkMenu.hasHeading
		if !wasOpenSame {
			e.linkMenu.lockedHeadingNoteID = ""
			e.linkMenu.cachedHeadingFor = ""
			e.linkMenu.cachedHeadings = nil
		}
		if wasOpenSame && !wasHeading && tm.HasHeading {
			e.captureHighlightedHeadingNote()
		}
		if !tm.HasHeading && e.linkMenu.notePart != tm.NotePart {
			e.linkMenu.lockedHeadingNoteID = ""
		}
		if !wasOpenSame || e.linkMenu.query != tm.Query {
			e.linkMenu.selectedIdx = 0
			e.linkMenu.lastHoveredRow = 0
			e.linkMenu.scrollToSelected = true
			dateCount := 0
			if tm.Kind == TriggerMention && !tm.HasHeading {
				dateCount = len(filterMentionDateItems(tm.NotePart, strings.HasPrefix(e.noteID, "tpl:"), e.now()))
			}
			if dateCount == 0 && !tm.HasHeading && strings.TrimSpace(tm.NotePart) != "" && e.deps.OnCreateAndLink != nil && e.deps.ListLinkableNotes != nil {
				matched := FilterLinkableNotes(e.deps.ListLinkableNotes(), e.currentNoteFolderID(), tm.NotePart)
				if len(matched) > 0 && !hasStrongWikilinkMatch(matched, tm.NotePart) {
					// Don't let weak fuzzy-subsequence matches hijack pressing Enter to create a new note.
					e.linkMenu.selectedIdx = len(matched)
				}
			}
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
		if !tm.HasHeading {
			e.captureHighlightedHeadingNote()
		}
	default:
		// Keep "+" handle slash menu open while the user types a contiguous single-token filter query.
		if e.slashMenu.open && e.slashMenu.fromHandle && e.slashMenu.blockID == blk.ID {
			runes := []rune(plain)
			if caret >= e.slashMenu.startRune && caret <= len(runes) {
				typed := string(runes[e.slashMenu.startRune:caret])
				hasSpace := false
				for _, r := range typed {
					if unicode.IsSpace(r) {
						hasSpace = true
						break
					}
				}
				if !hasSpace && (typed != "" || len(runes) == e.slashMenu.startRune) {
					if e.slashMenu.query != typed {
						e.slashMenu.selectedIdx = 0
						e.slashMenu.lastHoveredRow = 0
						e.slashMenu.scrollToSelected = true
					}
					e.slashMenu.endRune = caret
					e.slashMenu.query = typed
					return
				}
			}
		}
		e.closeInlineMenus()
	}
}

func (e *BlockEditor) closeInlineMenus() {
	e.slashMenu.open = false
	e.slashMenu.fromHandle = false
	e.slashMenu.lastHoveredRow = 0
	e.slashMenu.scrollToSelected = false
	e.linkMenu.open = false
	e.linkMenu.lastHoveredRow = 0
	e.linkMenu.scrollToSelected = false
	e.linkMenu.lockedHeadingNoteID = ""
	e.linkMenu.cachedHeadingFor = ""
	e.linkMenu.cachedHeadings = nil
}

func (e *BlockEditor) handleSlashMenuKey(key ui.Key, props contracts.BlockEditorProps) bool {
	return e.handleSlashMenuKeyWithContext(nil, key, props)
}

func isWorkspaceOnlySlashCommand(id string) bool {
	switch id {
	case "collection", "whiteboard", "tag":
		return true
	default:
		return false
	}
}

func (e *BlockEditor) filteredSlashCommands(props contracts.BlockEditorProps) []SlashCommandItem {
	items := FilterSlashCommands(e.slashMenu.query, nil)
	var loc *BlockLocation
	if e.doc != nil && e.slashMenu.blockID != "" {
		if found, ok := e.doc.FindBlock(e.slashMenu.blockID); ok {
			loc = found
		}
	}
	if !props.DisableWorkspaceEmbeds && loc == nil {
		return items
	}
	out := make([]SlashCommandItem, 0, len(items))
	for _, it := range items {
		if props.DisableWorkspaceEmbeds && isWorkspaceOnlySlashCommand(it.ID) {
			continue
		}
		if loc != nil && !canNestTargetKindInLocation(loc, it.ID) {
			continue
		}
		out = append(out, it)
	}
	return out
}

func (e *BlockEditor) resolveSlashInsertTarget(blk *BlockNode) (target *BlockNode, replaceEmpty bool) {
	if blk == nil {
		return nil, false
	}
	if curLoc, found := e.doc.FindBlock(blk.ID); found && curLoc.Parent != nil {
		if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") &&
			(curLoc.Parent.Type == "toggleHeading" || curLoc.Parent.Type == "toggleBlock") {
			toggle := curLoc.Parent
			summaryEmpty := strings.TrimSpace(InlinesPlainText(blk.Inlines)) == ""
			bodyEmpty := true
			if _, body := toggle.ToggleParts(); body != nil {
				for _, ch := range body.Children {
					if ch != nil && !ch.IsEmptyParagraph() {
						bodyEmpty = false
						break
					}
				}
			}
			return toggle, summaryEmpty && bodyEmpty
		}
		if curLoc.Parent.Type == "listItem" || curLoc.Parent.Type == "taskItem" {
			if nextID, did := e.doc.ConvertBlock(blk.ID, "paragraph"); did {
				if uLoc, okU := e.doc.FindBlock(nextID); okU {
					t := uLoc.Block
					return t, strings.TrimSpace(InlinesPlainText(t.Inlines)) == ""
				}
			}
		}
	}
	return blk, strings.TrimSpace(InlinesPlainText(blk.Inlines)) == ""
}

func (e *BlockEditor) handleSlashMenuKeyWithContext(c *ui.Context, key ui.Key, props contracts.BlockEditorProps) bool {
	items := e.filteredSlashCommands(props)
	switch key {
	case ui.KeyEscape:
		e.slashMenu.open = false
		e.slashMenu.fromHandle = false
		e.slashMenu.scrollToSelected = false
		return true
	case ui.KeyDown:
		if len(items) > 0 {
			e.slashMenu.selectedIdx = (e.slashMenu.selectedIdx + 1) % len(items)
			e.slashMenu.scrollToSelected = true
		}
		return true
	case ui.KeyUp:
		if len(items) > 0 {
			e.slashMenu.selectedIdx = (e.slashMenu.selectedIdx - 1 + len(items)) % len(items)
			e.slashMenu.scrollToSelected = true
		}
		return true
	case ui.KeyEnter, ui.KeyTab:
		if len(items) > 0 {
			idx := clampInt(e.slashMenu.selectedIdx, 0, len(items)-1)
			e.executeSlashCommand(c, items[idx], props)
		} else {
			e.slashMenu.open = false
		}
		return true
	}
	return false
}

// executeSlashCommand strips the "/query" token from the active block and applies cmd.
func (e *BlockEditor) executeSlashCommand(c *ui.Context, cmd SlashCommandItem, props contracts.BlockEditorProps) {
	blkID := e.slashMenu.blockID
	startRune := e.slashMenu.startRune
	endRune := e.slashMenu.endRune
	fromHandle := e.slashMenu.fromHandle
	e.slashMenu.open = false
	e.slashMenu.fromHandle = false
	e.selectedBlockID = ""
	e.requestSelectFocusID = ""
	e.dismissedSelectedBlockID = ""
	clear(e.selectedBlockIDs)

	loc, ok := e.doc.FindBlock(blkID)
	if !ok {
		return
	}
	if props.DisableWorkspaceEmbeds && isWorkspaceOnlySlashCommand(cmd.ID) {
		return
	}
	if !canNestTargetKindInLocation(loc, cmd.ID) {
		return
	}
	blk := loc.Block

	removeTrigger := func() {
		if endRune <= startRune {
			return
		}
		if st, exists := e.richStates[blk.ID]; exists {
			textLen := st.doc.Text().Len()
			s := clampInt(startRune, 0, textLen)
			en := clampInt(endRune, s, textLen)
			st.doc.Edit(func(ed *richtext.Edit) {
				ed.ReplaceString(s, en, "", richtext.Attributes{})
				ed.Select(s, s)
			})
			blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
			st.syncedVer = st.doc.Version()
		}
	}

	// Trigger inline page tag editor via "/tag"
	if cmd.ID == "tag" {
		e.mutateStructural(props, func() bool {
			removeTrigger()
			return true
		})
		if e.deps.OnEditTags != nil {
			e.deps.OnEditTags()
		}
		return
	}

	// Block Transclusion insertion via "/embed"
	if cmd.ID == "embed" {
		anchor := e.caretAnchorRect(48, 100)
		if fromHandle && (e.slashMenu.handleAnchorRect.W > 0 || e.slashMenu.handleAnchorRect.H > 0) {
			anchor = e.slashMenu.handleAnchorRect
		}
		e.embedPicker = embedPickerState{
			open:        true,
			blockID:     blkID,
			startRune:   startRune,
			endRune:     endRune,
			fromHandle:  fromHandle,
			anchorRect:  anchor,
			focusSearch: true,
		}
		e.invalidate()
		return
	}

	// Embedded Collection View insertion via deps.ListCollections / deps.OnCreateCollection.
	if cmd.ID == "collection" {
		if e.deps.ListCollections != nil {
			cols := e.deps.ListCollections()
			if len(cols) > 1 || (len(cols) == 1 && e.deps.OnCreateCollection != nil) {
				anchor := e.caretAnchorRect(48, 100)
				if fromHandle && (e.slashMenu.handleAnchorRect.W > 0 || e.slashMenu.handleAnchorRect.H > 0) {
					anchor = e.slashMenu.handleAnchorRect
				}
				e.collectionPicker = collectionPickerState{
					open:        true,
					blockID:     blkID,
					startRune:   startRune,
					endRune:     endRune,
					fromHandle:  fromHandle,
					anchorRect:  anchor,
					focusSearch: true,
				}
				e.invalidate()
				return
			}
			if len(cols) == 1 {
				e.insertCollectionBlockAt(blkID, startRune, endRune, fromHandle, cols[0].ID, cols[0].Name, props)
				return
			}
		}
		dbID, dbTitle := "", "Untitled"
		if e.deps.OnCreateCollection != nil {
			id, title, err := e.deps.OnCreateCollection()
			if err != nil {
				e.notifyToast("error", "Failed to create collection", err.Error())
				e.invalidate()
				return
			}
			if id == "" {
				return
			}
			dbID, dbTitle = id, title
		} else {
			dbID = "col_local"
		}
		e.insertCollectionBlockAt(blkID, startRune, endRune, fromHandle, dbID, dbTitle, props)
		return
	}

	// Embedded whiteboard creation via deps.OnCreateWhiteboard.
	if cmd.ID == "whiteboard" {
		wbID, wbTitle := "wb_local", "Untitled"
		if e.deps.OnCreateWhiteboard != nil {
			id, title, err := e.deps.OnCreateWhiteboard()
			if err != nil {
				e.notifyToast("error", "Failed to create canvas", err.Error())
				e.invalidate()
				return
			}
			if id == "" {
				return
			}
			wbID, wbTitle = id, title
		}
		var selectInsertedID string
		e.mutateStructural(props, func() bool {
			removeTrigger()
			target, replaceEmpty := e.resolveSlashInsertTarget(blk)
			wb := NewWhiteboardBlock(wbID, wbTitle, 340)
			if replaceEmpty {
				after := NewParagraphBlock("")
				e.doc.ReplaceBlock(target.ID, wb, after)
				e.rebuildRichStateFromAST(after, 0)
				e.focusedBlockID = after.ID
				e.requestFocusBlockID = after.ID
				delete(e.richStates, blk.ID)
				delete(e.richStates, target.ID)
			} else {
				e.doc.InsertBlockAfter(target.ID, wb)
				selectInsertedID = wb.ID
			}
			return true
		})
		if selectInsertedID != "" {
			e.selectBlock(selectInsertedID)
		}
		return
	}

	// File attachment insertion: insert interactive placeholder card and trigger host file picker if wired.
	if cmd.ID == "attachment" {
		attBlk := NewAttachmentBlock("", "", 0, "")
		var selectInsertedID string
		e.mutateStructural(props, func() bool {
			removeTrigger()
			target, replaceEmpty := e.resolveSlashInsertTarget(blk)
			if replaceEmpty {
				after := NewParagraphBlock("")
				e.doc.ReplaceBlock(target.ID, attBlk, after)
				e.rebuildRichStateFromAST(after, 0)
				e.focusedBlockID = after.ID
				e.requestFocusBlockID = after.ID
				delete(e.richStates, blk.ID)
				delete(e.richStates, target.ID)
			} else {
				e.doc.InsertBlockAfter(target.ID, attBlk)
				selectInsertedID = attBlk.ID
			}
			return true
		})
		if selectInsertedID != "" {
			e.selectBlock(selectInsertedID)
		}
		if e.onPickAttachmentFile != nil {
			e.pickAttachmentForBlock(attBlk.ID, props)
		}
		return
	}

	// Image insertion: upload PNG from clipboard if available, else insert interactive picker block
	// and invoke host image file picker when wired.
	if cmd.ID == "image" {
		var imgBlk *BlockNode
		fromClipboard := false
		if c != nil && e.deps.OnUploadBlob != nil {
			data := c.Services().ReadClipboardData(transfer.PNG)
			if pngBytes, err := data.Read(transfer.PNG); err == nil && len(pngBytes) > 0 {
				uploaded, upErr := e.deps.OnUploadBlob("slash-image.png", "image/png", pngBytes)
				if upErr != nil {
					e.notifyToast("error", "Failed to upload image", upErr.Error())
				} else if uploaded != nil {
					imgBlk = NewImageBlock(uploaded.SHA256, uploaded.Width, uploaded.Height, "")
					fromClipboard = true
				}
			}
		}
		if imgBlk == nil {
			imgBlk = NewImageBlock("", nil, nil, "")
		}
		var selectInsertedID string
		e.mutateStructural(props, func() bool {
			removeTrigger()
			target, replaceEmpty := e.resolveSlashInsertTarget(blk)
			if replaceEmpty {
				after := NewParagraphBlock("")
				e.doc.ReplaceBlock(target.ID, imgBlk, after)
				e.rebuildRichStateFromAST(after, 0)
				e.focusedBlockID = after.ID
				e.requestFocusBlockID = after.ID
				delete(e.richStates, blk.ID)
				delete(e.richStates, target.ID)
			} else {
				e.doc.InsertBlockAfter(target.ID, imgBlk)
				selectInsertedID = imgBlk.ID
			}
			return true
		})
		if selectInsertedID != "" {
			e.selectBlock(selectInsertedID)
		}
		if !fromClipboard && e.onPickImageFile != nil {
			e.pickImageForBlock(imgBlk.ID, props)
		}
		return
	}

	// Standard block conversion / insertion.
	e.mutateStructural(props, func() bool {
		removeTrigger()
		nextID, converted := e.doc.ConvertBlock(blk.ID, cmd.ID)
		if converted {
			delete(e.richStates, blk.ID)
			switch cmd.ID {
			case "horizontalRule":
				after := NewParagraphBlock("")
				e.doc.InsertBlockAfter(nextID, after)
				e.rebuildRichStateFromAST(after, 0)
				e.focusedBlockID = after.ID
				e.requestFocusBlockID = after.ID
			case "blockMath":
				e.focusedBlockID = ""
				e.requestFocusBlockID = ""
				if targetLoc, found := e.doc.FindBlock(nextID); found {
					e.beginBlockMathEdit(targetLoc.Block, e.focusedAnchorBounds)
				} else {
					e.mathEditBlockID = nextID
					e.mathEditLatex = ""
					e.mathEditOrigLatex = ""
					e.mathEditHadLiveMut = false
					e.mathEditFocusInput = true
					e.mathEditAnchorRect = e.focusedAnchorBounds
				}
			default:
				if targetLoc, found := e.doc.FindBlock(nextID); found {
					if cmd.ID == "mermaid" && targetLoc.Block.Type == "codeBlock" {
						cs := e.getOrSyncCodeState(targetLoc.Block, props.ReadOnly)
						cs.mermaidMode = 0
					} else if targetLoc.Block.Type == "codeBlock" {
						targetLoc.Block.SetAttr("language", e.preferredCodeLanguage())
						e.getOrSyncCodeState(targetLoc.Block, props.ReadOnly)
					} else if isInlineBearingBlock(targetLoc.Block.Type) {
						e.rebuildRichStateFromAST(targetLoc.Block, startRune)
					}
					if tbl, rI, cI, inT := EnclosingTableCell(targetLoc); inT {
						e.focusedTableID = tbl.ID
						e.focusedTableRow = rI
						e.focusedTableCol = cI
					}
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

func (e *BlockEditor) captureHighlightedHeadingNote() {
	if e.deps.ListLinkableNotes == nil {
		e.linkMenu.lockedHeadingNoteID = ""
		return
	}
	dateCount := 0
	if e.linkMenu.trigger == TriggerMention {
		isTpl := strings.HasPrefix(e.lastProps.NoteID, "tpl:") || strings.HasPrefix(e.noteID, "tpl:")
		dateCount = len(filterMentionDateItems(e.linkMenu.notePart, isTpl, e.now()))
	}
	notes := FilterLinkableNotes(e.deps.ListLinkableNotes(), e.currentNoteFolderID(), e.linkMenu.notePart)
	noteIdx := e.linkMenu.selectedIdx - dateCount
	if noteIdx >= 0 && noteIdx < len(notes) {
		e.linkMenu.lockedHeadingNoteID = notes[noteIdx].ID
		return
	}
	e.linkMenu.lockedHeadingNoteID = ""
}

func (e *BlockEditor) resolveHeadingTargetNote() (contracts.LinkableNote, bool) {
	if e.deps.ListLinkableNotes == nil {
		return contracts.LinkableNote{}, false
	}
	notes := FilterLinkableNotes(e.deps.ListLinkableNotes(), e.currentNoteFolderID(), e.linkMenu.notePart)
	if len(notes) == 0 {
		return contracts.LinkableNote{}, false
	}
	if locked := e.linkMenu.lockedHeadingNoteID; locked != "" {
		for _, n := range notes {
			if n.ID == locked {
				return n, true
			}
		}
	}
	return notes[0], true
}

func (e *BlockEditor) headingsForNote(noteID string) []tiptap.HeadingItem {
	if noteID == "" {
		return nil
	}
	now := e.now()
	sameSelfVer := noteID != e.noteID || e.linkMenu.cachedHeadingDocVer == e.headingVersion
	if e.linkMenu.cachedHeadingFor == noteID && sameSelfVer && now.Sub(e.linkMenu.cachedHeadingAt) < 2*time.Second {
		return e.linkMenu.cachedHeadings
	}
	var items []tiptap.HeadingItem
	if e.deps.FetchHeadings != nil {
		items = e.deps.FetchHeadings(noteID)
	}
	e.linkMenu.cachedHeadingFor = noteID
	e.linkMenu.cachedHeadingAt = now
	e.linkMenu.cachedHeadingDocVer = e.headingVersion
	e.linkMenu.cachedHeadings = items
	return items
}

func (e *BlockEditor) handleNoteLinkMenuKey(key ui.Key, props contracts.BlockEditorProps) bool {
	if e.linkMenu.hasHeading {
		note, ok := e.resolveHeadingTargetNote()
		var headings []tiptap.HeadingItem
		if ok {
			headings = FilterHeadings(e.headingsForNote(note.ID), e.linkMenu.headingPart)
		}
		switch key {
		case ui.KeyEscape:
			e.closeInlineMenus()
			return true
		case ui.KeyDown:
			if len(headings) > 0 {
				e.linkMenu.selectedIdx = (e.linkMenu.selectedIdx + 1) % len(headings)
				e.linkMenu.scrollToSelected = true
			}
			return true
		case ui.KeyUp:
			if len(headings) > 0 {
				e.linkMenu.selectedIdx = (e.linkMenu.selectedIdx - 1 + len(headings)) % len(headings)
				e.linkMenu.scrollToSelected = true
			}
			return true
		case ui.KeyEnter, ui.KeyTab:
			if ok && len(headings) > 0 {
				idx := clampInt(e.linkMenu.selectedIdx, 0, len(headings)-1)
				e.insertNoteLinkFromMenu(note.ID, note.Title, headings[idx].Text, props)
			} else if !ok {
				e.closeInlineMenus()
			}
			// Refuse to insert a broken heading link when "No matching headings" is shown.
			return true
		}
		return false
	}

	var dateItems []mentionDateItem
	if e.linkMenu.trigger == TriggerMention {
		isTpl := strings.HasPrefix(props.NoteID, "tpl:") || strings.HasPrefix(e.noteID, "tpl:")
		dateItems = filterMentionDateItems(e.linkMenu.notePart, isTpl, e.now())
	}

	var notes []contracts.LinkableNote
	if e.deps.ListLinkableNotes != nil {
		notes = FilterLinkableNotes(e.deps.ListLinkableNotes(), e.currentNoteFolderID(), e.linkMenu.notePart)
	}
	canCreate := strings.TrimSpace(e.linkMenu.notePart) != "" && e.deps.OnCreateAndLink != nil
	total := len(dateItems) + len(notes)
	if canCreate {
		total++
	}
	switch key {
	case ui.KeyEscape:
		e.linkMenu.open = false
		e.linkMenu.scrollToSelected = false
		return true
	case ui.KeyDown:
		if total > 0 {
			e.linkMenu.selectedIdx = (e.linkMenu.selectedIdx + 1) % total
			e.linkMenu.scrollToSelected = true
			e.captureHighlightedHeadingNote()
		}
		return true
	case ui.KeyUp:
		if total > 0 {
			e.linkMenu.selectedIdx = (e.linkMenu.selectedIdx - 1 + total) % total
			e.linkMenu.scrollToSelected = true
			e.captureHighlightedHeadingNote()
		}
		return true
	case ui.KeyEnter, ui.KeyTab:
		if total == 0 {
			e.linkMenu.open = false
			return true
		}
		idx := clampInt(e.linkMenu.selectedIdx, 0, total-1)
		if idx < len(dateItems) {
			e.insertMentionTextFromMenu(dateItems[idx].insertText, props)
		} else if idx < len(dateItems)+len(notes) {
			n := notes[idx-len(dateItems)]
			e.insertNoteLinkFromMenu(n.ID, n.Title, "", props)
		} else if canCreate {
			e.createAndInsertNoteLink(strings.TrimSpace(e.linkMenu.notePart), props)
		}
		return true
	}
	return false
}

type mentionDateItem struct {
	key        string
	icon       string
	label      string
	desc       string
	preview    string
	insertText string
	keywords   []string
}

func filterMentionDateItems(query string, isTemplateDoc bool, now time.Time) []mentionDateItem {
	weekdays := [...]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	todayStr := now.Format("2006-01-02")
	tomorrowStr := now.AddDate(0, 0, 1).Format("2006-01-02")
	yesterdayStr := now.AddDate(0, 0, -1).Format("2006-01-02")
	timeStr := now.Format("15:04")
	nowStr := now.Format("2006-01-02 15:04")
	weekdayStr := weekdays[now.Weekday()]

	var all []mentionDateItem
	if isTemplateDoc {
		all = []mentionDateItem{
			{key: "md-today", icon: "calendar", label: "@Today", desc: "Date when created", preview: todayStr, insertText: "@Today", keywords: []string{"today", "date", "jt", "jintian", "riqi", "今天", "日期"}},
			{key: "md-now", icon: "timer", label: "@Now", desc: "Date & time when created", preview: nowStr, insertText: "@Now", keywords: []string{"now", "datetime", "xz", "xianzai", "dangqian", "现在", "当前"}},
			{key: "md-time", icon: "clock", label: "@Time", desc: "Time when created", preview: timeStr, insertText: "@Time", keywords: []string{"time", "sj", "shijian", "时间"}},
			{key: "md-weekday", icon: "calendar", label: "@Weekday", desc: "Weekday when created", preview: weekdayStr, insertText: "@Weekday", keywords: []string{"weekday", "day", "xq", "xingqi", "zhouji", "星期", "周几"}},
			{key: "md-tomorrow", icon: "calendar", label: "@Tomorrow", desc: "Next day when created", preview: tomorrowStr, insertText: "@Tomorrow", keywords: []string{"tomorrow", "mt", "mingtian", "明天"}},
		}
	} else {
		all = []mentionDateItem{
			{key: "md-today", icon: "calendar", label: "@Today", desc: "Today", preview: todayStr, insertText: todayStr, keywords: []string{"today", "date", "jt", "jintian", "riqi", "今天", "日期"}},
			{key: "md-now", icon: "timer", label: "@Now", desc: "Current date & time", preview: nowStr, insertText: nowStr, keywords: []string{"now", "datetime", "xz", "xianzai", "dangqian", "现在", "当前"}},
			{key: "md-tomorrow", icon: "calendar", label: "@Tomorrow", desc: "Tomorrow", preview: tomorrowStr, insertText: tomorrowStr, keywords: []string{"tomorrow", "mt", "mingtian", "明天"}},
			{key: "md-yesterday", icon: "calendar", label: "@Yesterday", desc: "Yesterday", preview: yesterdayStr, insertText: yesterdayStr, keywords: []string{"yesterday", "zt", "zuotian", "昨天"}},
		}
	}

	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		if isTemplateDoc {
			return all
		}
		return all[:2] // @Today and @Now on bare "@" in regular notes
	}
	var out []mentionDateItem
	for _, it := range all {
		matched := false
		for _, kw := range it.keywords {
			if strings.HasPrefix(kw, q) || strings.Contains(kw, q) {
				matched = true
				break
			}
		}
		if matched {
			out = append(out, it)
		}
	}
	return out
}

func (e *BlockEditor) insertMentionTextFromMenu(inserted string, props contracts.BlockEditorProps) {
	blkID := e.linkMenu.blockID
	startRune := e.linkMenu.startRune
	endRune := e.linkMenu.endRune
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
		textLen := st.doc.Text().Len()
		s := clampInt(startRune, 0, textLen)
		en := clampInt(endRune, s, textLen)
		st.doc.Edit(func(ed *richtext.Edit) {
			ed.ReplaceString(s, en, inserted, richtext.Attributes{})
			after := s + utf8.RuneCountInString(inserted)
			ed.Select(after, after)
		})
		st.doc.SetTypingAttributes(richtext.Attributes{})
		blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
		st.syncedVer = st.doc.Version()
		e.focusedBlockID = blk.ID
		e.requestFocusBlockID = blk.ID
		return true
	})
}

func hasStrongWikilinkMatch(notes []contracts.LinkableNote, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, n := range notes {
		titleLow := strings.ToLower(n.Title)
		folderLow := strings.ToLower(n.FolderPath)
		if titleLow == q || strings.HasPrefix(titleLow, q) || strings.Contains(titleLow, q) || strings.Contains(folderLow, q) {
			return true
		}
	}
	return false
}

func (e *BlockEditor) tryConvertClosedWikilink(
	blk *BlockNode,
	st *blockRichState,
	before *DocumentAST,
	anchor, caret int,
	wl closedWikilinkMatch,
	props contracts.BlockEditorProps,
) bool {
	if props.ReadOnly || blk == nil || st == nil {
		return false
	}
	targetID := ""
	resolvedTitle := wl.target
	if e.deps.ListLinkableNotes != nil {
		qLow := strings.ToLower(strings.TrimSpace(wl.target))
		curFolder := ""
		if cf := e.currentNoteFolderID(); cf != nil {
			curFolder = *cf
		}
		var best *contracts.LinkableNote
		for _, n := range e.deps.ListLinkableNotes() {
			if strings.ToLower(strings.TrimSpace(n.Title)) == qLow {
				cp := n
				if best == nil || (curFolder != "" && cp.FolderID != nil && *cp.FolderID == curFolder) {
					best = &cp
				}
			}
		}
		if best != nil {
			targetID = best.ID
			resolvedTitle = best.Title
		}
	}
	if targetID == "" && wl.heading == "" && e.deps.OnCreateAndLink != nil {
		id, createdTitle, err := e.deps.OnCreateAndLink(wl.target)
		if err != nil {
			e.notifyToast("error", "Failed to create note", err.Error())
		} else if id != "" {
			targetID = id
			if strings.TrimSpace(createdTitle) != "" {
				resolvedTitle = createdTitle
			}
		}
	}
	if targetID == "" {
		return false
	}

	displayLabel := resolvedTitle
	if wl.alias != "" {
		displayLabel = wl.alias
	}
	e.history.PushOwned(before, blk.ID, anchor, caret, "type:"+blk.ID, e.now())
	beforeAuto := e.snapshotBeforeArbitraryMutation()
	e.history.PushOwned(beforeAuto, blk.ID, caret, caret, "", e.now())

	attrs := map[string]any{
		"targetId": targetID,
		"label":    displayLabel,
		"heading":  wl.heading,
		"trigger":  "wikilink",
	}
	nlNode := InlineNode{Type: "noteLink", Attrs: attrs}
	key := st.reg.nextKey("nl_")
	st.reg.setNoteLink(key, nlNode)
	displayText := noteLinkDisplayLabel(attrs)
	tag := noteLinkTagRes + key

	textLen := st.doc.Text().Len()
	s := clampInt(wl.startRune, 0, textLen)
	en := clampInt(wl.endRune, s, textLen)
	st.doc.Edit(func(ed *richtext.Edit) {
		ed.ReplaceString(s, en, displayText, richtext.Attributes{
			Tag:  tag,
			Link: noteLinkScheme + key,
		})
		after := s + utf8.RuneCountInString(displayText)
		ed.Select(after, after)
	})
	st.doc.SetTypingAttributes(richtext.Attributes{})
	blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
	st.syncedVer = st.doc.Version()
	e.closeInlineMenus()
	e.emitChange(props)
	e.invalidate()
	return true
}

func (e *BlockEditor) createAndInsertNoteLink(title string, props contracts.BlockEditorProps) {
	if e.deps.OnCreateAndLink == nil || title == "" {
		e.linkMenu.open = false
		return
	}
	id, createdTitle, err := e.deps.OnCreateAndLink(title)
	if err != nil {
		e.linkMenu.open = false
		e.notifyToast("error", "Failed to create note", err.Error())
		e.invalidate()
		return
	}
	if strings.TrimSpace(createdTitle) == "" {
		createdTitle = title
	}
	e.insertNoteLinkFromMenu(id, createdTitle, "", props)
}

func (e *BlockEditor) insertNoteLinkFromMenu(targetID, label, heading string, props contracts.BlockEditorProps) {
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
		st.reg.setNoteLink(key, nlNode)
		displayText := noteLinkDisplayLabel(attrs)
		tag := noteLinkTagUnres + key
		if targetID != "" {
			tag = noteLinkTagRes + key
		}
		textLen := st.doc.Text().Len()
		s := clampInt(startRune, 0, textLen)
		en := clampInt(endRune, s, textLen)
		st.doc.Edit(func(ed *richtext.Edit) {
			ed.ReplaceString(s, en, displayText, richtext.Attributes{
				Tag:  tag,
				Link: noteLinkScheme + key,
			})
			after := s + utf8.RuneCountInString(displayText)
			ed.ReplaceString(after, after, " ", richtext.Attributes{})
			ed.Select(after+1, after+1)
		})
		blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
		st.syncedVer = st.doc.Version()
		e.focusedBlockID = blk.ID
		e.requestFocusBlockID = blk.ID
		return true
	})
}

func (e *BlockEditor) caretAnchorRect(fallbackX, fallbackY float32) ui.Rect {
	b := e.focusedAnchorBounds
	if b.W > 0 || b.H > 0 {
		h := e.focusedCaretRect.H
		if h <= 0 {
			h = 22
		}
		return ui.Rect{
			X: b.X + e.focusedCaretRect.X,
			Y: b.Y + e.focusedCaretRect.Y,
			W: max(1, e.focusedCaretRect.W),
			H: h,
		}
	}
	return ui.Rect{X: fallbackX, Y: fallbackY, W: 1, H: 22}
}

// --- 3. Structured Grouped Slash Command Menu Renderer ---

const (
	slashMenuW    float32 = 304
	slashMenuMaxH float32 = 420
	slashMenuRowH float32 = 36
)

func estimateSlashMenuHeight(items []SlashCommandItem) float32 {
	if len(items) == 0 {
		return 2*design.MenuPad + design.MenuRowH
	}
	h := 2 * design.MenuPad
	lastGroup := ""
	for _, it := range items {
		if it.Group != lastGroup {
			if lastGroup != "" {
				h += design.MenuSepH
			}
			lastGroup = it.Group
			h += design.MenuLabelH
		}
		h += slashMenuRowH
	}
	return h
}

func (e *BlockEditor) renderSlashMenuOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if !e.slashMenu.open || props.ReadOnly {
		return
	}
	items := e.filteredSlashCommands(props)
	anchor := e.caretAnchorRect(48, 100)
	if e.slashMenu.fromHandle && (e.slashMenu.handleAnchorRect.W > 0 || e.slashMenu.handleAnchorRect.H > 0) {
		anchor = e.slashMenu.handleAnchorRect
	}

	ui.Overlay(c, func() {
		estH := estimateSlashMenuHeight(items)
		left, top, fitH, _ := e.placePopover(c, anchor, design.AlignStart, slashMenuW, estH, slashMenuMaxH)
		g := design.GeoOf()
		scrollTrailPad := float32(0)
		if estH > fitH {
			// Reserve a dedicated right lane (10pt + MenuPad 4pt = 14pt from popover edge) so the
			// 7pt scrollbar thumb never overlaps row highlight pills or crowds shortcut hints.
			scrollTrailPad = max(design.ScrollRoomFor(g.MenuPad), design.ScrollBarW)
		}

		tileBg := design.ColorBackground()
		if theme.Dark() {
			tileBg = design.ColorField()
		}

		pop := design.NewPopover("slash-menu").
			Menu().
			Width(slashMenuW).
			Fit(fitH).
			OnClickOutside(func() {
				e.slashMenu.open = false
				e.slashMenu.fromHandle = false
				e.invalidate()
			}).
			Render(c, func(c *ui.Context) {
				if len(items) == 0 {
					ui.Row(c).
						Height(design.MenuRowH).
						Padding(0, 12).
						AlignItems(ui.Center).
						Children(func() {
							ui.Text(c, "No matching commands").
								Font(theme.UIFamily()).
								FontSize(design.TextXS).
								TextColor(design.ColorMutedForeground())
						})
					return
				}

				rowsCol := ui.Column(c.Key("slash-menu-rows"))
				if scrollTrailPad > 0 {
					rowsCol.Padding(0, scrollTrailPad, 0, 0)
				}
				rowsCol.Children(func() {
					type slashRowRef struct {
						idx  int
						item SlashCommandItem
						el   ui.Element
					}
					rows := make([]slashRowRef, 0, len(items))
					hoveredRow := 0 // 0 = none, idx+1 = row idx

					// Pass 1: mount rows in exact layout order and detect hovered row before painting.
					lastGroup := ""
					for idx, item := range items {
						if item.Group != lastGroup {
							if lastGroup != "" {
								design.MenuSeparator(c)
							}
							lastGroup = item.Group
							design.MenuLabel(c, item.Group)
						}

						row := ui.ButtonBase(c.Key("slash-"+item.ID)).
							Margin(0, g.MenuPad).
							Height(slashMenuRowH).
							Padding(0, 8).
							Gap(10).
							Radius(8).
							AlignItems(ui.Center).
							Justify(ui.Start).
							Shrink(0).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Label(item.Label).
							KeepFocus()
						if row.Hovered() {
							hoveredRow = idx + 1
						}
						rows = append(rows, slashRowRef{idx: idx, item: item, el: row})
					}

					// Radix-style single-lit-row priority: moving pointer onto a row transfers selection;
					// keyboard Up/Down wins while pointer remains stationary over another row.
					if hoveredRow != e.slashMenu.lastHoveredRow {
						e.slashMenu.lastHoveredRow = hoveredRow
						if hoveredRow > 0 {
							e.slashMenu.selectedIdx = hoveredRow - 1
							e.slashMenu.scrollToSelected = false
						}
					}
					activeIdx := clampInt(e.slashMenu.selectedIdx, 0, len(items)-1)
					e.slashMenu.selectedIdx = activeIdx

					// Pass 2: highlight strictly the single active row and populate children.
					for _, r := range rows {
						chosen := r.item
						lit := r.idx == activeIdx
						fg := design.ColorForeground()
						if lit {
							r.el.Background(design.ColorAccent())
							fg = design.ColorAccentForeground()
							if e.slashMenu.scrollToSelected {
								r.el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
								e.slashMenu.scrollToSelected = false
							}
						}

						iconCol := design.ColorForeground()
						if chosen.IconHue != "" {
							iconCol = themeHueOrText(chosen.IconHue)
						}

						r.el.Children(func() {
							// Left: compact 26x26 rounded square icon preview tile
							isToggleHeading := chosen.ID == "toggleH1" || chosen.ID == "toggleH2" || chosen.ID == "toggleH3"
							ui.Box(c).
								Size(26, 26).
								Radius(6).
								Background(tileBg).
								Border(1, design.ColorBorder()).
								Center().
								Shrink(0).
								Children(func() {
									if isToggleHeading {
										ui.Row(c).AlignItems(ui.Center).Gap(0).Children(func() {
											design.Icon(c, "chevron-right", 8, design.ColorMutedForeground())
											design.Icon(c, chosen.IconName, 12, iconCol)
										})
									} else {
										design.Icon(c, chosen.IconName, 14, iconCol)
									}
								})

							// Middle: Title (13pt medium) + optional concise subtitle (11pt muted)
							ui.Column(c).Grow(1).MinWidth(0).Gap(0).Justify(ui.Center).Children(func() {
								ui.Text(c, chosen.Label).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(13).
									FontWeight(500).
									FixedLineHeight(16).
									TextColor(fg)
								if chosen.Description != "" {
									ui.Text(c, chosen.Description).
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(11).
										FixedLineHeight(13).
										TextColor(design.ColorMutedForeground())
								}
							})

							// Right: subtle shortcut hint (Markdown trigger or /slash alias)
							if chosen.Shortcut != "" {
								ui.Text(c, chosen.Shortcut).
									SingleLine().
									Shrink(0).
									Font(theme.MonoFamily()).
									FontSize(11).
									TextColor(design.ColorMutedForeground())
							}
						})

						if r.el.Clicked() {
							e.executeSlashCommand(c, chosen, props)
						}
					}
				})
			})
		pop.Absolute().Left(left).Top(top).KeepFocus()
		e.trackOverlay(pop)
	})
}

// --- 4. Wikilink ("[[") / "@mention" Completion Popover ---

type linkMenuEntry struct {
	key           string
	sectionHeader string
	icon          string
	leadingIcon   string
	leadingCol    ui.Color
	label         string
	description   string
	shortcut      string
	sepBefore     bool
	onClick       func()
}

func (e *BlockEditor) renderNoteLinkMenuOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if !e.linkMenu.open || props.ReadOnly {
		return
	}
	anchor := e.caretAnchorRect(48, 100)

	var (
		sectionTitle string
		emptyText    string
		entries      []linkMenuEntry
	)
	if e.linkMenu.hasHeading {
		sectionTitle = "Headings"
		note, ok := e.resolveHeadingTargetNote()
		if !ok {
			emptyText = "No matching notes"
		} else {
			headings := FilterHeadings(e.headingsForNote(note.ID), e.linkMenu.headingPart)
			if len(headings) == 0 {
				emptyText = "No matching headings"
			} else {
				for idx, h := range headings {
					headingText := h.Text
					hIcon := fmt.Sprintf("heading-%d", clampInt(h.Level, 1, 6))
					if h.Kind == "toggleHeading" {
						hIcon = "chevron-right"
					}
					entries = append(entries, linkMenuEntry{
						key:      "nl-head-" + itoa(idx),
						icon:     hIcon,
						label:    headingText,
						shortcut: fmt.Sprintf("H%d", h.Level),
						onClick: func() {
							e.insertNoteLinkFromMenu(note.ID, note.Title, headingText, props)
						},
					})
				}
			}
		}
	} else {
		sectionTitle = "Link to note"
		var dateItems []mentionDateItem
		if e.linkMenu.trigger == TriggerMention {
			isTpl := strings.HasPrefix(props.NoteID, "tpl:") || strings.HasPrefix(e.noteID, "tpl:")
			dateItems = filterMentionDateItems(e.linkMenu.notePart, isTpl, e.now())
		}
		if len(dateItems) > 0 {
			sectionTitle = "Date & time"
			for _, di := range dateItems {
				chosen := di
				entries = append(entries, linkMenuEntry{
					key:         chosen.key,
					leadingIcon: chosen.icon,
					leadingCol:  design.ColorBrandAccent(),
					label:       chosen.label,
					description: chosen.desc,
					shortcut:    chosen.preview,
					onClick: func() {
						e.insertMentionTextFromMenu(chosen.insertText, props)
					},
				})
			}
		}

		var notes []contracts.LinkableNote
		if e.deps.ListLinkableNotes != nil {
			notes = FilterLinkableNotes(e.deps.ListLinkableNotes(), e.currentNoteFolderID(), e.linkMenu.notePart)
		}
		for i, n := range notes {
			chosen := n
			title := chosen.Title
			if strings.TrimSpace(title) == "" {
				title = "Untitled"
			}
			ent := linkMenuEntry{
				key:         "nl-note-" + chosen.ID,
				leadingIcon: "doc-blue-lines",
				leadingCol:  theme.Link(),
				label:       title,
				description: chosen.FolderPath,
				onClick: func() {
					e.insertNoteLinkFromMenu(chosen.ID, chosen.Title, "", props)
				},
			}
			if i == 0 && len(dateItems) > 0 {
				ent.sepBefore = true
				ent.sectionHeader = "Link to note"
			}
			entries = append(entries, ent)
		}
		if q := strings.TrimSpace(e.linkMenu.notePart); q != "" && e.deps.OnCreateAndLink != nil {
			entries = append(entries, linkMenuEntry{
				key:         "nl-create",
				leadingIcon: "plus",
				leadingCol:  theme.Link(),
				label:       "Create \"" + q + "\"",
				sepBefore:   len(notes) > 0 || len(dateItems) > 0,
				onClick: func() {
					e.createAndInsertNoteLink(q, props)
				},
			})
		} else if len(notes) == 0 && len(dateItems) == 0 {
			emptyText = "No matching notes"
		}
	}

	g := design.GeoOf()
	estH := 2*design.MenuPad + design.MenuLabelH
	if len(entries) == 0 {
		estH += design.MenuRowH
	} else {
		for _, ent := range entries {
			if ent.sepBefore {
				estH += design.MenuSepH
			}
			if ent.description != "" {
				estH += design.MenuRowH + 16
			} else {
				estH += design.MenuRowH
			}
		}
	}

	ui.Overlay(c, func() {
		left, top, fitH, _ := e.placePopover(c, anchor, design.AlignStart, 304, estH, 320)
		scrollTrailPad := float32(0)
		if estH > fitH {
			scrollTrailPad = max(design.ScrollRoomFor(g.MenuPad), design.ScrollBarW)
		}

		pop := design.NewPopover("wikilink-menu").
			Menu().
			Width(304).
			Fit(fitH).
			OnClickOutside(func() {
				e.linkMenu.open = false
				e.invalidate()
			}).
			Render(c, func(c *ui.Context) {
				rowsCol := ui.Column(c.Key("wikilink-menu-rows"))
				if scrollTrailPad > 0 {
					rowsCol.Padding(0, scrollTrailPad, 0, 0)
				}
				rowsCol.Children(func() {
					design.MenuLabel(c, sectionTitle)
					if len(entries) == 0 {
						ui.Row(c).Height(design.MenuRowH).Padding(0, 12).AlignItems(ui.Center).Children(func() {
							ui.Text(c, emptyText).Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						})
						return
					}

					type linkRowRef struct {
						idx   int
						entry linkMenuEntry
						el    ui.Element
					}
					rows := make([]linkRowRef, 0, len(entries))
					hoveredRow := 0

					// Pass 1: mount rows and detect current hover before choosing single highlight.
					for idx, ent := range entries {
						if ent.sepBefore {
							design.MenuSeparator(c)
						}
						if ent.sectionHeader != "" {
							design.MenuLabel(c, ent.sectionHeader)
						}
						twoLines := ent.description != ""
						row := ui.ButtonBase(c.Key(ent.key)).
							Margin(0, g.MenuPad).
							AlignItems(ui.Center).
							Justify(ui.Start).
							Gap(g.MenuGap).
							Radius(g.MenuRowR).
							Shrink(0).
							FocusRing(false).
							Cursor(ui.CursorPointer).
							Label(ent.label).
							KeepFocus().
							Font(theme.UIFamily()).
							FontSize(g.Text).
							FixedLineHeight(design.TextSMLine)
						if twoLines {
							row.MinHeight(g.MenuRowH).Padding(6, g.MenuRowPx)
						} else {
							row.Height(g.MenuRowH).Padding(0, g.MenuRowPx)
						}
						if row.Hovered() {
							hoveredRow = idx + 1
						}
						rows = append(rows, linkRowRef{idx: idx, entry: ent, el: row})
					}

					if hoveredRow != e.linkMenu.lastHoveredRow {
						e.linkMenu.lastHoveredRow = hoveredRow
						if hoveredRow > 0 {
							e.linkMenu.selectedIdx = hoveredRow - 1
							e.linkMenu.scrollToSelected = false
						}
					}
					activeIdx := clampInt(e.linkMenu.selectedIdx, 0, len(entries)-1)
					e.linkMenu.selectedIdx = activeIdx

					// Pass 2: highlight strictly the single active row and populate children.
					for _, r := range rows {
						ent := r.entry
						lit := r.idx == activeIdx
						fg := design.ColorForeground()
						caption := design.ColorMutedForeground()
						if lit {
							r.el.Background(design.ColorAccent())
							fg = design.ColorAccentForeground()
							caption = fg
							if e.linkMenu.scrollToSelected {
								r.el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
								e.linkMenu.scrollToSelected = false
							}
						}
						r.el.TextColor(fg)
						if ent.onClick != nil {
							r.el.OnClick(ent.onClick)
						}
						r.el.Children(func() {
							if ent.icon != "" {
								design.Icon(c, ent.icon, 16, fg)
							}
							if ent.leadingIcon != "" {
								design.Icon(c, ent.leadingIcon, 15, ent.leadingCol)
							}
							if ent.description != "" {
								ui.Column(c).Grow(1).MinWidth(0).Children(func() {
									ui.Text(c, ent.label).
										SingleLine().
										Font(theme.UIFamily()).
										FontSize(g.Text).
										FixedLineHeight(design.TextSMLine).
										TextColor(fg)
									ui.Text(c, ent.description).
										MaxLines(2).
										Font(theme.UIFamily()).
										FontSize(g.TextXS).
										FixedLineHeight(design.TextXSLine).
										TextColor(caption)
								})
							} else {
								ui.Text(c, ent.label).
									SingleLine().
									Grow(1).
									MinWidth(0).
									Font(theme.UIFamily()).
									FontSize(g.Text).
									FixedLineHeight(design.TextSMLine).
									TextColor(fg)
							}
							if ent.shortcut != "" {
								ui.Text(c, ent.shortcut).
									SingleLine().
									Shrink(0).
									Font(theme.UIFamily()).
									FontSize(g.TextXS).
									FixedLineHeight(design.TextXSLine).
									LetterSpacing(g.TextXS * 0.1).
									TextColor(caption)
							}
						})
					}
				})
			})
		pop.Absolute().Left(left).Top(top).KeepFocus()
		e.trackOverlay(pop)
	})
}

// --- 4b. Inline Collection Picker Popover (/collection with multiple collections) ---

func (e *BlockEditor) insertCollectionBlockAt(
	blkID string,
	startRune, endRune int,
	fromHandle bool,
	dbID, dbTitle string,
	props contracts.BlockEditorProps,
) {
	loc, ok := e.doc.FindBlock(blkID)
	if !ok {
		return
	}
	blk := loc.Block
	var selectInsertedID string
	e.mutateStructural(props, func() bool {
		if endRune > startRune {
			if st, exists := e.richStates[blk.ID]; exists {
				textLen := st.doc.Text().Len()
				s := clampInt(startRune, 0, textLen)
				en := clampInt(endRune, s, textLen)
				st.doc.Edit(func(ed *richtext.Edit) {
					ed.ReplaceString(s, en, "", richtext.Attributes{})
					ed.Select(s, s)
				})
				blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
				st.syncedVer = st.doc.Version()
			}
		}
		target, replaceEmpty := e.resolveSlashInsertTarget(blk)
		cb := NewCollectionBlock(dbID, dbTitle)
		if replaceEmpty {
			after := NewParagraphBlock("")
			e.doc.ReplaceBlock(target.ID, cb, after)
			e.rebuildRichStateFromAST(after, 0)
			e.focusedBlockID = after.ID
			e.requestFocusBlockID = after.ID
			delete(e.richStates, blk.ID)
			delete(e.richStates, target.ID)
		} else {
			e.doc.InsertBlockAfter(target.ID, cb)
			selectInsertedID = cb.ID
		}
		return true
	})
	if selectInsertedID != "" {
		e.selectBlock(selectInsertedID)
	}
}

func (e *BlockEditor) renderCollectionPickerOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if !e.collectionPicker.open || props.ReadOnly {
		return
	}
	if e.deps.ListCollections == nil {
		e.collectionPicker = collectionPickerState{}
		return
	}
	allCols := e.deps.ListCollections()
	canCreate := e.deps.OnCreateCollection != nil
	var filtered []contracts.CollectionSummary
	total := 0
	recomputeFiltered := func() {
		q := strings.ToLower(strings.TrimSpace(e.collectionPicker.query))
		filtered = filtered[:0]
		for _, col := range allCols {
			name := strings.TrimSpace(col.Name)
			if name == "" {
				name = "Untitled"
			}
			if q == "" || strings.Contains(strings.ToLower(name), q) {
				cp := col
				cp.Name = name
				filtered = append(filtered, cp)
			}
		}
		total = len(filtered)
		if canCreate {
			total++
		}
		if total > 0 {
			e.collectionPicker.selectedIdx = clampInt(e.collectionPicker.selectedIdx, 0, total-1)
		} else {
			e.collectionPicker.selectedIdx = 0
		}
	}
	recomputeFiltered()

	closePicker := func(restoreFocus bool) {
		blkID := e.collectionPicker.blockID
		e.collectionPicker = collectionPickerState{}
		if restoreFocus && blkID != "" {
			e.focusedBlockID = blkID
			e.requestFocusBlockID = blkID
		}
		e.invalidate()
	}

	applyCollection := func(st collectionPickerState, id, name string) {
		if st.replaceBlockID != "" {
			e.mutateStructural(props, func() bool {
				loc, ok := e.doc.FindBlock(st.replaceBlockID)
				if !ok || loc.Block == nil || loc.Block.Type != "moteCollection" {
					return false
				}
				loc.Block.SetAttr("databaseId", id)
				if strings.TrimSpace(name) != "" {
					loc.Block.SetAttr("title", strings.TrimSpace(name))
				}
				return true
			})
			e.selectBlock(st.replaceBlockID)
			return
		}
		e.insertCollectionBlockAt(st.blockID, st.startRune, st.endRune, st.fromHandle, id, name, props)
	}

	chooseIdx := func(idx int) {
		st := e.collectionPicker
		e.collectionPicker = collectionPickerState{}
		if idx >= 0 && idx < len(filtered) {
			chosen := filtered[idx]
			applyCollection(st, chosen.ID, chosen.Name)
			return
		}
		if canCreate && idx == len(filtered) {
			id, title, err := e.deps.OnCreateCollection()
			if err != nil {
				e.notifyToast("error", "Failed to create collection", err.Error())
			} else if id != "" {
				applyCollection(st, id, title)
				return
			}
		}
		if st.replaceBlockID != "" {
			e.selectBlock(st.replaceBlockID)
		} else if st.blockID != "" {
			e.focusedBlockID = st.blockID
			e.requestFocusBlockID = st.blockID
		}
		e.invalidate()
	}

	anchor := e.collectionPicker.anchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.caretAnchorRect(48, 100)
	}

	ui.Overlay(c, func() {
		const popW float32 = 288
		estH := float32(76 + max(1, total)*int(design.MenuRowH))
		left, top, fitH, _ := e.placePopover(c, anchor, design.AlignStart, popW, estH, 320)
		pop := design.NewPopover("collection-picker-popover").
			Menu().
			Width(popW).
			OnClickOutside(func() {
				closePicker(!e.anyEditorFocused && e.requestFocusBlockID == "")
			}).
			Render(c, func(c *ui.Context) {
				ui.Box(c).Padding(4, 6, 6, 6).Children(func() {
					var colPickIn ui.Element
					colPickField := design.NewField("col-picker-search").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("col-picker-search-input"), &e.collectionPicker.query).
								Grow(1).FillHeight().MinWidth(0).
								Font(theme.UIFamily()).FontSize(design.GeoOf().Text).
								TextColor(design.ColorForeground()).
								Placeholder("Choose a collection…").PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
								FocusRing(false).
								Label("Choose a collection…")
							colPickIn = in
							if e.collectionPicker.focusSearch {
								in.Focus()
								e.collectionPicker.focusSearch = false
							}
							if e.collectionPicker.query != "" {
								design.FieldClearButton(c, "col-picker-search-clear", "Clear", func() {
									e.collectionPicker.query = ""
									e.collectionPicker.selectedIdx = 0
									e.collectionPicker.lastHoveredRow = 0
									e.collectionPicker.scrollToSelected = true
									recomputeFiltered()
									in.Focus()
								})
							}
							if in.Changed() {
								e.collectionPicker.selectedIdx = 0
								e.collectionPicker.lastHoveredRow = 0
								e.collectionPicker.scrollToSelected = true
								recomputeFiltered()
							}
							if in.Shortcut(0, ui.KeyEscape) {
								closePicker(true)
							}
							if total > 0 && in.Shortcut(0, ui.KeyDown) {
								e.collectionPicker.selectedIdx = (e.collectionPicker.selectedIdx + 1) % total
								e.collectionPicker.scrollToSelected = true
								e.invalidate()
							}
							if total > 0 && in.Shortcut(0, ui.KeyUp) {
								e.collectionPicker.selectedIdx = (e.collectionPicker.selectedIdx - 1 + total) % total
								e.collectionPicker.scrollToSelected = true
								e.invalidate()
							}
							if in.Shortcut(0, ui.KeyEnter) || in.Submitted() {
								recomputeFiltered()
								if total > 0 {
									chooseIdx(e.collectionPicker.selectedIdx)
								}
							}
						})
					design.AttachFieldFocus(colPickField, colPickIn)
				})

				design.MenuLabel(c, "Embed collection")
				sc := ui.Scroll(c).MaxHeight(max(design.MenuRowHMin, fitH-72))
				design.ApplyScrollbar(sc, design.GeoOf().MenuR)
				sc.Children(func() {
					ui.Column(c).Children(func() {
						if total == 0 {
							ui.Row(c).Height(design.MenuRowH).Padding(0, 12).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "No matching collections").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
							})
							return
						}
						activeIdx := clampInt(e.collectionPicker.selectedIdx, 0, total-1)
						hoveredRow := 0
						for idx, col := range filtered {
							i := idx
							hint := ""
							if col.RecordCount == 1 {
								hint = "1 item"
							} else if col.RecordCount > 1 {
								hint = fmt.Sprintf("%d items", col.RecordCount)
							}
							el := design.NewMenuItem("col-pick-" + col.ID).
								Icon("layers").
								Label(col.Name).
								Shortcut(hint).
								Selected(i == activeIdx).
								KeepFocus().
								OnClick(func() {
									chooseIdx(i)
								}).
								Render(c)
							if i == activeIdx && e.collectionPicker.scrollToSelected {
								el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
								e.collectionPicker.scrollToSelected = false
							}
							if el.Hovered() {
								hoveredRow = i + 1
							}
						}
						if canCreate {
							if len(filtered) > 0 {
								design.MenuSeparator(c)
							}
							createIdx := len(filtered)
							el := design.NewMenuItem("col-pick-new").
								Icon("plus").
								Label("New collection").
								Selected(createIdx == activeIdx).
								KeepFocus().
								OnClick(func() {
									chooseIdx(createIdx)
								}).
								Render(c)
							if createIdx == activeIdx && e.collectionPicker.scrollToSelected {
								el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
								e.collectionPicker.scrollToSelected = false
							}
							if el.Hovered() {
								hoveredRow = createIdx + 1
							}
						}
						if hoveredRow != e.collectionPicker.lastHoveredRow {
							e.collectionPicker.lastHoveredRow = hoveredRow
							if hoveredRow > 0 {
								e.collectionPicker.selectedIdx = hoveredRow - 1
								e.collectionPicker.scrollToSelected = false
								e.invalidate()
							}
						}
					})
				})
			})
		pop.Absolute().Left(left).Top(top)
		e.trackOverlay(pop)
	})
}

// --- 4c. Inline Note Transclusion Picker Popover (/embed) ---

func parseEmbedTargetInput(raw string) (target, heading, blockID string) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "![[") && strings.HasSuffix(trimmed, "]]") {
		if t, h, b, ok := tiptap.ParseMoteEmbedSyntax(trimmed); ok {
			return t, h, b
		}
	}
	trimmed = strings.TrimPrefix(strings.TrimSuffix(trimmed, "]]"), "[[")
	if pipe := strings.IndexByte(trimmed, '|'); pipe >= 0 {
		trimmed = trimmed[:pipe]
	}
	if hash := strings.IndexByte(trimmed, '#'); hash >= 0 {
		target = strings.TrimSpace(trimmed[:hash])
		frag := strings.TrimSpace(trimmed[hash+1:])
		if strings.HasPrefix(frag, "^") {
			blockID = strings.TrimSpace(frag[1:])
		} else {
			heading = frag
		}
		return target, heading, blockID
	}
	return strings.TrimSpace(trimmed), "", ""
}

func (e *BlockEditor) insertEmbedBlockAt(
	blkID string,
	startRune, endRune int,
	target, heading, blockID string,
	props contracts.BlockEditorProps,
) {
	loc, ok := e.doc.FindBlock(blkID)
	if !ok {
		return
	}
	blk := loc.Block
	var selectInsertedID string
	e.mutateStructural(props, func() bool {
		if endRune > startRune {
			if st, exists := e.richStates[blk.ID]; exists {
				textLen := st.doc.Text().Len()
				s := clampInt(startRune, 0, textLen)
				en := clampInt(endRune, s, textLen)
				st.doc.Edit(func(ed *richtext.Edit) {
					ed.ReplaceString(s, en, "", richtext.Attributes{})
					ed.Select(s, s)
				})
				blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
				st.syncedVer = st.doc.Version()
			}
		}
		insTarget, replaceEmpty := e.resolveSlashInsertTarget(blk)
		emb := NewEmbedBlock(target, heading, blockID)
		if replaceEmpty {
			after := NewParagraphBlock("")
			e.doc.ReplaceBlock(insTarget.ID, emb, after)
			e.rebuildRichStateFromAST(after, 0)
			e.focusedBlockID = after.ID
			e.requestFocusBlockID = after.ID
			delete(e.richStates, blk.ID)
			delete(e.richStates, insTarget.ID)
		} else {
			e.doc.InsertBlockAfter(insTarget.ID, emb)
			selectInsertedID = emb.ID
		}
		return true
	})
	if selectInsertedID != "" {
		e.selectBlock(selectInsertedID)
	}
}

func (e *BlockEditor) renderEmbedPickerOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if !e.embedPicker.open || props.ReadOnly {
		return
	}
	var allNotes []contracts.LinkableNote
	if e.deps.ListLinkableNotes != nil {
		allNotes = e.deps.ListLinkableNotes()
	}

	type embedPickOption struct {
		key      string
		target   string
		heading  string
		blockID  string
		label    string
		shortcut string
		icon     string
	}
	var options []embedPickOption
	recomputeOptions := func() {
		options = options[:0]
		rawQ := strings.TrimSpace(e.embedPicker.query)
		noteQ, headQ, blkQ := parseEmbedTargetInput(rawQ)
		hasHash := strings.Contains(rawQ, "#")

		matched := FilterLinkableNotes(allNotes, e.currentNoteFolderID(), noteQ)
		if hasHash && len(matched) > 0 && blkQ == "" && e.deps.FetchHeadings != nil {
			topNote := matched[0]
			headings := FilterHeadings(e.headingsForNote(topNote.ID), headQ)
			for idx, h := range headings {
				options = append(options, embedPickOption{
					key:      fmt.Sprintf("emb-h-%s-%d", topNote.ID, idx),
					target:   topNote.Title,
					heading:  h.Text,
					label:    topNote.Title + "#" + h.Text,
					shortcut: fmt.Sprintf("H%d", h.Level),
					icon:     "quote",
				})
			}
		} else {
			for _, n := range matched {
				if n.ID == e.noteID && noteQ == "" {
					continue
				}
				title := strings.TrimSpace(n.Title)
				if title == "" {
					title = "Untitled"
				}
				options = append(options, embedPickOption{
					key:      "emb-n-" + n.ID,
					target:   title,
					heading:  headQ,
					blockID:  blkQ,
					label:    title,
					shortcut: n.FolderPath,
					icon:     "doc-blue-lines",
				})
			}
		}
		if noteQ != "" {
			exact := false
			for _, opt := range options {
				if strings.EqualFold(opt.target, noteQ) && strings.EqualFold(opt.heading, headQ) && opt.blockID == blkQ {
					exact = true
					break
				}
			}
			if !exact {
				lbl := noteQ
				if blkQ != "" {
					lbl += "#^" + blkQ
				} else if headQ != "" {
					lbl += "#" + headQ
				}
				options = append(options, embedPickOption{
					key:     "emb-custom",
					target:  noteQ,
					heading: headQ,
					blockID: blkQ,
					label:   "Embed " + lbl,
					icon:    "quote",
				})
			}
		}
		if len(options) > 0 {
			e.embedPicker.selectedIdx = clampInt(e.embedPicker.selectedIdx, 0, len(options)-1)
		} else {
			e.embedPicker.selectedIdx = 0
		}
	}
	recomputeOptions()

	closePicker := func(restoreFocus bool) {
		blkID := e.embedPicker.blockID
		replaceID := e.embedPicker.replaceBlockID
		e.embedPicker = embedPickerState{}
		if restoreFocus {
			if replaceID != "" {
				e.selectBlock(replaceID)
			} else if blkID != "" {
				e.focusedBlockID = blkID
				e.requestFocusBlockID = blkID
			}
		}
		e.invalidate()
	}

	chooseIdx := func(idx int) {
		if idx < 0 || idx >= len(options) {
			return
		}
		chosen := options[idx]
		st := e.embedPicker
		e.embedPicker = embedPickerState{}
		if st.replaceBlockID != "" {
			e.mutateStructural(props, func() bool {
				loc, ok := e.doc.FindBlock(st.replaceBlockID)
				if !ok || loc.Block == nil || loc.Block.Type != "moteEmbed" {
					return false
				}
				loc.Block.SetAttr("target", chosen.target)
				loc.Block.SetAttr("heading", chosen.heading)
				loc.Block.SetAttr("blockId", chosen.blockID)
				return true
			})
			e.selectBlock(st.replaceBlockID)
			return
		}
		e.insertEmbedBlockAt(st.blockID, st.startRune, st.endRune, chosen.target, chosen.heading, chosen.blockID, props)
	}

	anchor := e.embedPicker.anchorRect
	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.caretAnchorRect(48, 100)
	}

	ui.Overlay(c, func() {
		const popW float32 = 304
		estH := float32(76 + max(1, len(options))*int(design.MenuRowH))
		left, top, fitH, _ := e.placePopover(c, anchor, design.AlignStart, popW, estH, 320)
		pop := design.NewPopover("embed-picker-popover").
			Menu().
			Width(popW).
			OnClickOutside(func() {
				closePicker(!e.anyEditorFocused && e.requestFocusBlockID == "")
			}).
			Render(c, func(c *ui.Context) {
				ui.Box(c).Padding(4, 6, 6, 6).Children(func() {
					var embIn ui.Element
					embField := design.NewField("embed-picker-search").
						Size(design.FieldSm).
						LeadingIcon("search").
						PaddingRight(7).
						Render(c, func(c *ui.Context) {
							in := ui.TextInputBase(c.Key("embed-picker-search-input"), &e.embedPicker.query).
								Grow(1).FillHeight().MinWidth(0).
								Font(theme.UIFamily()).FontSize(design.GeoOf().Text).
								TextColor(design.ColorForeground()).
								Placeholder("Note or Note#Heading…").PlaceholderColor(design.ColorFieldPlaceholder()).
								CaretColor(theme.Caret()).SelectionColor(theme.Selection()).
								FocusRing(false).
								Label("Note or Note#Heading…")
							embIn = in
							if e.embedPicker.focusSearch {
								in.Focus()
								e.embedPicker.focusSearch = false
							}
							if e.embedPicker.query != "" {
								design.FieldClearButton(c, "embed-picker-search-clear", "Clear", func() {
									e.embedPicker.query = ""
									e.embedPicker.selectedIdx = 0
									e.embedPicker.lastHoveredRow = 0
									e.embedPicker.scrollToSelected = true
									recomputeOptions()
									in.Focus()
								})
							}
							if in.Changed() {
								e.embedPicker.selectedIdx = 0
								e.embedPicker.lastHoveredRow = 0
								e.embedPicker.scrollToSelected = true
								recomputeOptions()
							}
							if in.Shortcut(0, ui.KeyEscape) {
								closePicker(true)
							}
							if len(options) > 0 && in.Shortcut(0, ui.KeyDown) {
								e.embedPicker.selectedIdx = (e.embedPicker.selectedIdx + 1) % len(options)
								e.embedPicker.scrollToSelected = true
								e.invalidate()
							}
							if len(options) > 0 && in.Shortcut(0, ui.KeyUp) {
								e.embedPicker.selectedIdx = (e.embedPicker.selectedIdx - 1 + len(options)) % len(options)
								e.embedPicker.scrollToSelected = true
								e.invalidate()
							}
							if in.Shortcut(0, ui.KeyEnter) || in.Submitted() {
								recomputeOptions()
								if len(options) > 0 {
									chooseIdx(e.embedPicker.selectedIdx)
								}
							}
						})
					design.AttachFieldFocus(embField, embIn)
				})

				design.MenuLabel(c, "Embed note or section")
				sc := ui.Scroll(c).MaxHeight(max(design.MenuRowHMin, fitH-72))
				design.ApplyScrollbar(sc, design.GeoOf().MenuR)
				sc.Children(func() {
					ui.Column(c).Children(func() {
						if len(options) == 0 {
							ui.Row(c).Height(design.MenuRowH).Padding(0, 12).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Type a note title to embed…").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
							})
							return
						}
						activeIdx := clampInt(e.embedPicker.selectedIdx, 0, len(options)-1)
						hoveredRow := 0
						for idx, opt := range options {
							i := idx
							el := design.NewMenuItem(opt.key).
								Icon(opt.icon).
								Label(opt.label).
								Shortcut(opt.shortcut).
								Selected(i == activeIdx).
								KeepFocus().
								OnClick(func() {
									chooseIdx(i)
								}).
								Render(c)
							if i == activeIdx && e.embedPicker.scrollToSelected {
								el.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
								e.embedPicker.scrollToSelected = false
							}
							if el.Hovered() {
								hoveredRow = i + 1
							}
						}
						if hoveredRow != e.embedPicker.lastHoveredRow {
							e.embedPicker.lastHoveredRow = hoveredRow
							if hoveredRow > 0 {
								e.embedPicker.selectedIdx = hoveredRow - 1
								e.embedPicker.scrollToSelected = false
								e.invalidate()
							}
						}
					})
				})
			})
		pop.Absolute().Left(left).Top(top)
		e.trackOverlay(pop)
	})
}

// --- 5. Mote Mote-Parity Floating Selection Bubble Menu ---

func (e *BlockEditor) canConvertMermaidBlockToCanvas(blk *BlockNode, props contracts.BlockEditorProps) bool {
	if e == nil || props.ReadOnly || props.DisableWorkspaceEmbeds || blk == nil || e.deps.OnConvertMermaidToWhiteboard == nil {
		return false
	}
	return blk.Type == "codeBlock" && tiptap.NormalizeCodeLanguage(blk.AttrString("language")) == "mermaid"
}

func (e *BlockEditor) convertMermaidBlockToCanvas(blk *BlockNode, props contracts.BlockEditorProps) bool {
	if !e.canConvertMermaidBlockToCanvas(blk, props) {
		return false
	}
	e.flushPendingBlockText(blk)
	mermaidCode := blk.CodeText()
	wbID, title, err := e.deps.OnConvertMermaidToWhiteboard(mermaidCode)
	if err != nil {
		e.notifyToast("error", "Failed to convert to canvas", err.Error())
		e.invalidate()
		return false
	}
	wbID = strings.TrimSpace(wbID)
	title = strings.TrimSpace(title)
	if wbID == "" {
		return false
	}
	var newBlockID string
	changed := e.mutateStructural(props, func() bool {
		loc, ok := e.doc.FindBlock(blk.ID)
		if !ok || loc.Block == nil {
			return false
		}
		e.deleteSubtreeStates(loc.Block)
		wbBlk := &BlockNode{
			ID:   nextBlockID(),
			Type: "moteWhiteboard",
			Attrs: map[string]any{
				"id":           wbID,
				"whiteboardId": wbID,
				"title":        title,
				"height":       280,
			},
		}
		if !e.doc.ReplaceBlock(loc.Block.ID, wbBlk) {
			return false
		}
		newBlockID = wbBlk.ID
		return true
	})
	if changed && newBlockID != "" {
		e.selectBlock(newBlockID)
	}
	return changed
}

func blockTurnShortLabel(blk *BlockNode) string {
	if blk == nil {
		return "Text"
	}
	switch blk.Type {
	case "paragraph":
		return "Text"
	case "heading":
		return fmt.Sprintf("Heading %d", clampInt(blk.HeadingLevel(), 1, 6))
	case "toggleBlock":
		return "Toggle list"
	case "toggleHeading":
		return fmt.Sprintf("Toggle H%d", clampInt(blk.HeadingLevel(), 1, 6))
	case "taskList", "taskItem":
		return "To-do"
	case "bulletList":
		return "Bulleted list"
	case "orderedList":
		return "Numbered list"
	case "blockquote":
		return "Quote"
	case "callout":
		return "Callout"
	case "codeBlock":
		return "Code"
	case "columnList":
		return "Columns"
	default:
		return "Text"
	}
}

func resolveSelectionTurnTarget(loc *BlockLocation) (displayBlk *BlockNode, convertTargetID string) {
	if loc == nil || loc.Block == nil {
		return nil, ""
	}
	blk := loc.Block
	if (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") && loc.Parent != nil {
		return loc.Parent, loc.Parent.ID
	}
	if loc.Parent != nil && (loc.Parent.Type == "listItem" || loc.Parent.Type == "taskItem") && loc.Index == 0 {
		for i := len(loc.Ancestors) - 1; i >= 0; i-- {
			anc := loc.Ancestors[i]
			if anc.Type == "bulletList" || anc.Type == "orderedList" || anc.Type == "taskList" {
				return anc, loc.Parent.ID
			}
		}
		return loc.Parent, loc.Parent.ID
	}
	if loc.Parent != nil && (loc.Parent.Type == "blockquote" || loc.Parent.Type == "callout") &&
		loc.List != nil && len(*loc.List) == 1 {
		return loc.Parent, loc.Parent.ID
	}
	return blk, blk.ID
}

func looksLikeLinkURL(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(s, "http://") ||
		strings.HasPrefix(s, "https://") ||
		strings.HasPrefix(s, "mailto:") ||
		strings.HasPrefix(s, "mote://") ||
		strings.HasPrefix(s, "#")
}

func runeRangeToUTF16(s string, loRune, hiRune int) (startU16, endU16 int) {
	if loRune < 0 {
		loRune = 0
	}
	if hiRune < loRune {
		hiRune = loRune
	}
	runeIdx := 0
	u16Pos := 0
	foundLo := false
	for _, r := range s {
		if runeIdx == loRune {
			startU16 = u16Pos
			foundLo = true
		}
		if runeIdx == hiRune {
			endU16 = u16Pos
			return startU16, endU16
		}
		u16Pos += utf16.RuneLen(r)
		runeIdx++
	}
	if !foundLo {
		startU16 = u16Pos
	}
	endU16 = u16Pos
	return startU16, endU16
}

func (e *BlockEditor) blockSelectionFont(blk *BlockNode, loc *BlockLocation, props contracts.BlockEditorProps) ui.Font {
	metrics := contracts.DefaultTypographyMetrics()
	fontSize := metrics.BodySize
	fontWeight := 400
	lineHeight := metrics.LineHeight
	if blk != nil && blk.Type == "paragraph" && loc != nil {
		if _, _, _, inTbl := EnclosingTableCell(loc); inTbl {
			fontSize = max(13, metrics.BodySize-1)
			lineHeight = 1.45
			if loc.Parent != nil && loc.Parent.Type == "tableHeader" {
				fontWeight = 600
			}
			return ui.Font{Family: theme.UIFamily(), Size: fontSize, Weight: fontWeight, LineHeight: lineHeight}
		}
	}
	lvl := 0
	if blk != nil && blk.Type == "heading" {
		lvl = blk.HeadingLevel()
	} else if blk != nil && (blk.Type == "toggleHeadingSummary" || blk.Type == "toggleBlockSummary") &&
		loc != nil && loc.Parent != nil && loc.Parent.Type == "toggleHeading" {
		lvl = loc.Parent.HeadingLevel()
	}
	switch lvl {
	case 1:
		fontSize = metrics.H1Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.32
	case 2:
		fontSize = metrics.H2Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.35
	case 3:
		fontSize = metrics.H3Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.38
	case 4:
		fontSize = metrics.H4Size
		fontWeight = int(metrics.HeadingWeight)
		lineHeight = 1.4
	case 5, 6:
		hm := theme.HeadingMetrics(lvl)
		fontSize = hm.Size
		fontWeight = theme.HeadingWeight(lvl)
		lineHeight = 1.44
	}
	return ui.Font{Family: theme.UIFamily(), Size: fontSize, Weight: fontWeight, LineHeight: lineHeight}
}

type selectionAnchorCache struct {
	valid      bool
	blockID    string
	textVer    uint64
	selLo      int
	selHi      int
	widthBkt   int32
	fontSize   float32
	lineHeight float32
	fontWeight int
	fontFamily string
	hasRect    bool
	minY       float32
	maxY       float32
	centerX    float32
}

func (e *BlockEditor) selectionAnchorBounds(blk *BlockNode, loc *BlockLocation, st *blockRichState, props contracts.BlockEditorProps) (selTopY, selBottomY, selCenterX float32) {
	a, z := st.doc.Selection()
	lo, hi := min(a, z), max(a, z)
	b := e.focusedAnchorBounds
	if b.W > 16 && lo < hi {
		font := e.blockSelectionFont(blk, loc, props)
		textVer := st.doc.Version()
		wBkt := layoutWidthBucket(b.W)
		cache := &e.selAnchorCache
		if cache.valid &&
			cache.blockID == blk.ID &&
			cache.textVer == textVer &&
			cache.selLo == lo &&
			cache.selHi == hi &&
			cache.widthBkt == wBkt &&
			cache.fontSize == font.Size &&
			cache.lineHeight == font.LineHeight &&
			cache.fontWeight == font.Weight &&
			cache.fontFamily == font.Family {
			if cache.hasRect {
				return b.Y + cache.minY, b.Y + cache.maxY, b.X + cache.centerX
			}
		} else {
			*cache = selectionAnchorCache{
				valid:      true,
				blockID:    blk.ID,
				textVer:    textVer,
				selLo:      lo,
				selHi:      hi,
				widthBkt:   wBkt,
				fontSize:   font.Size,
				lineHeight: font.LineHeight,
				fontWeight: font.Weight,
				fontFamily: font.Family,
			}
			plain := st.doc.Text().String()
			if tl := ui.ShapeText(plain, font, richtextWrapWidth(b.W)); tl != nil {
				startU16, endU16 := runeRangeToUTF16(plain, lo, hi)
				rects := tl.SelectionRects(ui.TextInputRange{Start: startU16, End: endU16})
				if len(rects) > 0 {
					minX := rects[0].X
					maxX := rects[0].X + max(1, rects[0].W)
					minY := rects[0].Y
					maxY := rects[0].Y + max(18, rects[0].H)
					for _, r := range rects[1:] {
						if r.H <= 0 && r.W <= 0 {
							continue
						}
						if r.X < minX {
							minX = r.X
						}
						if r.X+r.W > maxX {
							maxX = r.X + r.W
						}
						if r.Y < minY {
							minY = r.Y
						}
						if r.Y+r.H > maxY {
							maxY = r.Y + r.H
						}
					}
					cache.hasRect = true
					cache.minY = minY
					cache.maxY = maxY
					cache.centerX = (minX + maxX) / 2
					return b.Y + minY, b.Y + maxY, b.X + cache.centerX
				}
			}
		}
	}
	ca := e.caretAnchorRect(64, 80)
	return ca.Y, ca.Y + max(20, ca.H), ca.X + max(1, ca.W)/2
}

func (e *BlockEditor) renderSelectionToolbarOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if props.ReadOnly || e.focusedBlockID == "" || len(e.selectedBlockIDs) > 0 || e.slashMenu.open || e.linkMenu.open || e.inlineMathEditBlockID != "" || e.commentPop.mode != commentPopNone {
		return
	}
	st, ok := e.richStates[e.focusedBlockID]
	if !ok {
		return
	}
	a, z := st.doc.Selection()
	if a == z && e.toolbarDropdown != tbDropLink {
		e.toolbarDropdown = tbDropNone
		return
	}
	loc, found := e.doc.FindBlock(e.focusedBlockID)
	if !found {
		return
	}
	blk := loc.Block
	turnTarget, convertTargetID := resolveSelectionTurnTarget(loc)
	turnLabel := blockTurnShortLabel(turnTarget)
	fmtState := st.doc.Formatting()

	syncAfterFormat := func() {
		hadComment := blockHasAnyCommentMark(blk)
		before, w, delta := e.cowForkBlock(blk.ID)
		if w != nil {
			blk = w
		}
		if before == nil {
			before = e.snapshotBeforeArbitraryMutation()
		}
		blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
		st.syncedVer = st.doc.Version()
		delta += estimateBlockShallowBytes(blk)
		e.history.PushOwnedBytes(before, blk.ID, a, z, "", e.now(), delta)
		e.emitInlineTypingChange(blk, hadComment, props)
	}

	barEstW := max(float32(548), 486+float32(utf8.RuneCountInString(turnLabel))*6.5)
	selTopY, selBottomY, selCenterX := e.selectionAnchorBounds(blk, loc, st, props)

	ui.Overlay(c, func() {
		_, winH, minTop, availRight := e.popoverBounds(c, props)
		if !props.Compact && e.rootBounds.Y == 0 && props.Header == nil && !props.ShowTOC && !props.SidePeek {
			minTop = design.MenuEdge
		}
		left := selCenterX - barEstW/2
		if left+barEstW > availRight {
			left = availRight - barEstW
		}
		if left < design.MenuEdge {
			left = design.MenuEdge
		}
		top := selTopY - design.ToolbarH - 8
		if top < minTop {
			top = max(minTop, selBottomY+8)
		}
		if top+design.ToolbarH > winH-design.MenuEdge {
			top = max(minTop, winH-design.ToolbarH-design.MenuEdge)
		}

		btnR := design.InnerRadius(design.SurfaceRadiusPopover(), design.ToolbarPad)
		var turnBtn, linkBtn, colorBtn ui.Element
		tb := design.NewToolbar("selection-toolbar").Render(c, func(c *ui.Context) {
			// 1. Mote-parity Turn-into dropdown trigger showing current block label + chevron-down
			turnBtn = design.GhostButton("tb-turn").
				Size(design.ButtonSm).
				Radius(btnR).
				Label(turnLabel).
				IconEnd("chevron-down").
				Selected(e.toolbarDropdown == tbDropTurn).
				Tooltip("Turn into").
				KeepFocus().
				OnClick(func() {
					if e.toolbarDropdown == tbDropTurn {
						e.toolbarDropdown = tbDropNone
					} else {
						e.toolbarDropdown = tbDropTurn
						e.tbTurnIdx = 0
					}
					e.invalidate()
				}).
				Render(c)

			design.ButtonGroupSeparator(c)

			// 2. Seven inline formatting & equation/link Toggle buttons
			design.NewToggle("tb-bold").
				Icon("bold").
				Pressed(fmtState.Bold == richtext.FormatOn).
				Tooltip("Bold (⌘B)").
				KeepFocus().
				OnClick(func() {
					e.toolbarDropdown = tbDropNone
					st.doc.ToggleBold()
					syncAfterFormat()
				}).
				Render(c).Label("Bold")

			design.NewToggle("tb-italic").
				Icon("italic").
				Pressed(fmtState.Italic == richtext.FormatOn).
				Tooltip("Italic (⌘I)").
				KeepFocus().
				OnClick(func() {
					e.toolbarDropdown = tbDropNone
					st.doc.ToggleItalic()
					syncAfterFormat()
				}).
				Render(c).Label("Italic")

			design.NewToggle("tb-underline").
				Icon("underline").
				Pressed(fmtState.Underline == richtext.FormatOn).
				Tooltip("Underline (⌘U)").
				KeepFocus().
				OnClick(func() {
					e.toolbarDropdown = tbDropNone
					st.doc.ToggleUnderline()
					syncAfterFormat()
				}).
				Render(c).Label("Underline")

			design.NewToggle("tb-strike").
				Icon("strikethrough").
				Pressed(fmtState.Strikethrough == richtext.FormatOn).
				Tooltip("Strikethrough (⌘⇧S)").
				KeepFocus().
				OnClick(func() {
					e.toolbarDropdown = tbDropNone
					st.doc.ToggleStrikethrough()
					syncAfterFormat()
				}).
				Render(c).Label("Strikethrough")

			design.NewToggle("tb-code").
				Icon("code").
				Pressed(fmtState.Code == richtext.FormatOn).
				Tooltip("Inline code (⌘E)").
				KeepFocus().
				OnClick(func() {
					e.toolbarDropdown = tbDropNone
					st.doc.ToggleCode()
					syncAfterFormat()
				}).
				Render(c).Label("Inline code")

			design.NewToggle("tb-equation").
				Icon("sigma").
				Pressed(e.inlineMathEditBlockID == blk.ID).
				Tooltip("Create equation (⌘⇧E)").
				KeepFocus().
				OnClick(func() {
					e.toolbarDropdown = tbDropNone
					e.convertSelectionToInlineMath(blk, st, props)
				}).
				Render(c).Label("Inline equation")

			linkBtn = design.NewToggle("tb-link").
				Icon("link").
				Pressed(fmtState.Link != "" || e.toolbarDropdown == tbDropLink).
				Tooltip("Link (⌘K)").
				KeepFocus().
				OnClick(func() {
					if e.toolbarDropdown == tbDropLink {
						e.toolbarDropdown = tbDropNone
					} else {
						e.toolbarDropdown = tbDropLink
						e.linkInputBlock = blk.ID
						e.linkInputText = initialLinkInputText(st, fmtState.Link)
						e.linkInputFocus = true
						e.linkSelectedIdx = 0
						e.linkNoteNavigated = false
					}
					e.invalidate()
				}).
				Render(c)
			linkBtn.Label("Link")

			if !props.DisableComments {
				design.GhostButton("tb-comment").
					Size(design.ButtonSm).
					Radius(btnR).
					Icon("message-square").
					Label("Comment").
					Tooltip("Comment (⌘⇧M)").
					KeepFocus().
					OnClick(func() {
						e.toolbarDropdown = tbDropNone
						e.openInlineCommentComposer(blk, loc, st, props)
					}).
					Render(c)
			}

			design.ButtonGroupSeparator(c)

			// 3. Color swatch dropdown trigger
			curInk := design.ColorForeground()
			if fmtState.Attributes.Color.A > 0 {
				curInk = fmtState.Attributes.Color
			}
			curBg := fmtState.Attributes.Background
			colorBtn = design.GhostButton("tb-color").
				Size(design.ButtonSm).
				Radius(btnR).
				IconEnd("chevron-down").
				Selected(e.toolbarDropdown == tbDropColor).
				Tooltip("Text & background color").
				KeepFocus().
				Child(func(c *ui.Context) {
					chip := ui.Box(c).Size(18, 18).Radius(4).Center()
					if curBg.A > 0 {
						chip.Background(curBg)
					}
					chip.Children(func() {
						ui.Text(c, "A").Font(theme.UIFamily()).FontSize(13).FontWeight(600).TextColor(curInk).SingleLine()
					})
				}).
				OnClick(func() {
					if e.toolbarDropdown == tbDropColor {
						e.toolbarDropdown = tbDropNone
					} else {
						e.toolbarDropdown = tbDropColor
						e.tbColorIdx = 0
					}
					e.invalidate()
				}).
				Render(c)
			colorBtn.Label("Color")

			design.GhostButton("tb-clear-fmt").
				Size(design.ButtonSm).
				Radius(btnR).
				Icon("eraser").
				Tooltip("Clear formatting").
				KeepFocus().
				OnClick(func() {
					e.toolbarDropdown = tbDropNone
					st.doc.Format(func(at *richtext.Attributes) {
						at.Weight = 0
						at.Italic = false
						at.Underline = false
						at.Strikethrough = false
						at.Code = false
						at.Color = ui.Color{}
						at.Background = ui.Color{}
						if !strings.HasPrefix(at.Link, noteLinkScheme) && !strings.HasPrefix(at.Link, inlineMathScheme) {
							at.Link = ""
						}
					})
					syncAfterFormat()
				}).
				Render(c).
				Label("Clear formatting")
		})
		tb.Absolute().Left(left).Top(top).KeepFocus()
		e.trackOverlay(tb)
		tbAnchor := ui.Rect{X: left, Y: top, W: barEstW, H: design.ToolbarH}
		if b := tb.Bounds(); b.W > 0 {
			tbAnchor.W = b.W
		}
		buttonAnchor := func(btn ui.Element, fallbackOffX, fallbackW float32) ui.Rect {
			if b := btn.Bounds(); b.W > 0 && b.H > 0 {
				return ui.Rect{X: b.X, Y: top, W: b.W, H: design.ToolbarH}
			}
			return ui.Rect{X: left + fallbackOffX, Y: top, W: fallbackW, H: design.ToolbarH}
		}

		// Turn-into dropdown popover (filtered by container nesting rules, anchored to Turn button)
		if e.toolbarDropdown == tbDropTurn {
			allTurnItems := blockTurnIntoItems()
			turnItems := make([]blockTurnItem, 0, len(allTurnItems))
			for _, cv := range allTurnItems {
				if canNestTargetKindInLocation(loc, cv.Kind) {
					turnItems = append(turnItems, cv)
				}
			}
			turnAnchor := buttonAnchor(turnBtn, 4, 72)
			turnEstH := float32(len(turnItems))*design.MenuRowH + 2*design.GeoOf().MenuPad + 4
			turnLeft, turnTop, turnFitH, _ := e.placePopover(c, turnAnchor, design.AlignStart, design.MenuWSM, turnEstH, 540)
			if len(turnItems) > 0 {
				e.tbTurnIdx = clampInt(e.tbTurnIdx, 0, len(turnItems)-1)
			}
			applyTurnItem := func(kind string) {
				e.toolbarDropdown = tbDropNone
				before := e.snapshotBeforeArbitraryMutation()
				prevLang := ""
				if turnTarget != nil && turnTarget.Type == "codeBlock" {
					if nl := tiptap.NormalizeCodeLanguage(turnTarget.AttrString("language")); nl != "mermaid" {
						prevLang = nl
					}
				}
				nextID, ok := e.doc.ConvertBlock(convertTargetID, kind)
				if ok {
					delete(e.richStates, blk.ID)
					delete(e.richStates, nextID)
					if targetLoc, found := e.doc.FindBlock(nextID); found {
						if kind == "codeBlock" && targetLoc.Block.Type == "codeBlock" {
							if prevLang != "" {
								targetLoc.Block.SetAttr("language", prevLang)
							} else {
								targetLoc.Block.SetAttr("language", e.preferredCodeLanguage())
							}
						} else if isInlineBearingBlock(targetLoc.Block.Type) {
							stNext := e.getOrSyncRichState(targetLoc.Block)
							n := stNext.doc.Text().Len()
							stNext.doc.SetSelection(clampInt(a, 0, n), clampInt(z, 0, n))
						}
					}
					e.focusedBlockID = nextID
					e.requestFocusBlockID = nextID
					e.history.PushOwned(before, blk.ID, a, z, "", e.now())
					if e.find.open {
						e.recomputeFindMatches()
					}
					e.emitChange(props)
					e.invalidate()
				}
			}
			turnPop := design.NewPopover("tb-turn-menu").
				Menu().
				Width(design.MenuWSM).
				Fit(turnFitH).
				OnClickOutside(func() {
					e.toolbarDropdown = tbDropNone
				}).
				Render(c, func(c *ui.Context) {
					e.bindEditorMenuNav(c, design.MenuNav{
						Count:      len(turnItems),
						Index:      e.tbTurnIdx,
						KeepFocus:  true,
						ScrollAnim: true,
						OnIndex: func(next int) {
							e.tbTurnIdx = next
							e.invalidate()
						},
						OnSelect: func(idx int) {
							if idx >= 0 && idx < len(turnItems) {
								applyTurnItem(turnItems[idx].Kind)
							}
						},
						OnClose: func() {
							e.toolbarDropdown = tbDropNone
							e.invalidate()
						},
					})
					for idx, cv := range turnItems {
						rowIdx := idx
						kind := cv.Kind
						rowEl := design.NewMenuItem("tb-turn-" + kind).
							Icon(cv.Icon).
							Label(cv.Label).
							Checked(blockMatchesTurnKind(turnTarget, kind)).
							Selected(rowIdx == e.tbTurnIdx).
							KeepFocus().
							OnClick(func() {
								applyTurnItem(kind)
							}).
							Render(c)
						if rowIdx == e.tbTurnIdx && e.menuNavScrollPending {
							design.ScrollMenuRowIntoView(c, rowEl, true)
							e.menuNavScrollPending = false
						}
						if rowEl.Hovered() && e.tbTurnIdx != rowIdx {
							e.tbTurnIdx = rowIdx
						}
					}
				})
			turnPop.Absolute().Left(turnLeft).Top(turnTop).KeepFocus()
			e.trackOverlay(turnPop)
		}

		// Color swatch dropdown popover (anchored to Color trigger button)
		if e.toolbarDropdown == tbDropColor {
			const colorPopEstH float32 = 182
			colorAnchor := buttonAnchor(colorBtn, max(0, tbAnchor.W-46), 42)
			colLeft, colTop, colFitH, _ := e.placePopover(c, colorAnchor, design.AlignEnd, 240, colorPopEstH, 240)
			numFC := len(theme.FontColors)
			numBG := len(theme.BgColors)
			totalColorItems := numFC + numBG + 1
			e.tbColorIdx = clampInt(e.tbColorIdx, 0, totalColorItems-1)
			applyColorIdx := func(idx int) {
				if idx < numFC {
					swatch := theme.FontColors[idx]
					st.doc.Format(func(at *richtext.Attributes) {
						if swatch.Name == "" {
							at.Color = ui.Color{}
						} else if resolved, ok := theme.TextColor(swatch.Name); ok {
							at.Color = resolved
							st.reg.setColorSpec(resolved, fmt.Sprintf("#%06x", swatch.Hex))
						}
					})
				} else if idx < numFC+numBG {
					name := theme.BgColors[idx-numFC]
					st.doc.Format(func(at *richtext.Attributes) {
						if name == "" {
							at.Background = ui.Color{}
						} else if cBg, ok := theme.BgColor(name); ok {
							at.Background = cBg
							st.reg.setBgSpec(cBg, name)
						}
					})
				} else {
					st.doc.Format(func(at *richtext.Attributes) {
						at.Color = ui.Color{}
						at.Background = ui.Color{}
					})
				}
				e.toolbarDropdown = tbDropNone
				syncAfterFormat()
			}
			colBuilder := design.NewPopover("tb-color-menu").
				Width(240).
				OnClickOutside(func() {
					e.toolbarDropdown = tbDropNone
				})
			if colFitH > 0 && colFitH < colorPopEstH {
				colBuilder.Fit(colFitH)
			}
			colPop := colBuilder.
				Render(c, func(c *ui.Context) {
					e.bindEditorMenuNav(c, design.MenuNav{
						Count:     totalColorItems,
						Index:     e.tbColorIdx,
						KeepFocus: true,
						OnIndex: func(next int) {
							e.tbColorIdx = next
							e.invalidate()
						},
						OnSelect: func(idx int) {
							applyColorIdx(idx)
						},
						OnClose: func() {
							e.toolbarDropdown = tbDropNone
							e.invalidate()
						},
					})
					ui.Column(c).Padding(10, 12).Gap(8).Children(func() {
						ui.Text(c, "Text color").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
							for i, fc := range theme.FontColors {
								swatch := fc
								swatchLabel := friendlyColorName(swatch.Name, "Default")
								ink := design.ColorForeground()
								if swatch.Name != "" {
									if resolved, ok := theme.TextColor(swatch.Name); ok {
										ink = resolved
									}
								}
								sel := (swatch.Name == "" && fmtState.Attributes.Color.A == 0) ||
									(swatch.Name != "" && fmtState.Attributes.Color == ink) ||
									e.tbColorIdx == i
								design.Swatch(c, "tb-fc-"+itoa(i), design.ColorBackground(), 22, sel, func() {
									st.doc.Format(func(at *richtext.Attributes) {
										if swatch.Name == "" {
											at.Color = ui.Color{}
										} else {
											at.Color = ink
											st.reg.setColorSpec(ink, fmt.Sprintf("#%06x", swatch.Hex))
										}
									})
									e.toolbarDropdown = tbDropNone
									syncAfterFormat()
								}, func(c *ui.Context) {
									ui.Text(c, "A").Font(theme.UIFamily()).FontSize(12).FontWeight(600).TextColor(ink).SingleLine()
								}).Tooltip(swatchLabel).Label("Text color: " + swatchLabel).KeepFocus()
							}
						})

						ui.Text(c, "Background color").Font(theme.UIFamily()).FontSize(design.TextXS).TextColor(design.ColorMutedForeground())
						for rowIdx := 0; rowIdx < 2; rowIdx++ {
							ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
								for colIdx := 0; colIdx < 8; colIdx++ {
									i := rowIdx*8 + colIdx
									if i >= len(theme.BgColors) {
										break
									}
									name := theme.BgColors[i]
									bgLabel := friendlyColorName(name, "No background")
									var fill ui.Color
									if name == "" {
										fill = design.ColorBackground()
									} else if cBg, ok := theme.BgColor(name); ok {
										fill = cBg
									}
									sel := (name == "" && fmtState.Attributes.Background.A == 0) ||
										(name != "" && fmtState.Attributes.Background == fill) ||
										e.tbColorIdx == numFC+i
									var childFn func(*ui.Context)
									if name == "" {
										childFn = func(c *ui.Context) {
											design.Icon(c, "swatch-none", 14, design.ColorMutedForeground())
										}
									}
									design.Swatch(c, "tb-bg-"+itoa(i), fill, 22, sel, func() {
										st.doc.Format(func(at *richtext.Attributes) {
											if name == "" {
												at.Background = ui.Color{}
											} else {
												at.Background = fill
												st.reg.setBgSpec(fill, name)
											}
										})
										e.toolbarDropdown = tbDropNone
										syncAfterFormat()
									}, childFn).Tooltip(bgLabel).Label("Background color: " + bgLabel).KeepFocus()
								}
							})
						}

						design.OutlineButton("tb-color-reset").
							Size(design.ButtonXs).
							Label("Reset to default").
							KeepFocus().
							OnClick(func() {
								st.doc.Format(func(at *richtext.Attributes) {
									at.Color = ui.Color{}
									at.Background = ui.Color{}
								})
								e.toolbarDropdown = tbDropNone
								syncAfterFormat()
							}).
							Render(c).FillWidth()
					})
				})
			colPop.Absolute().Left(colLeft).Top(colTop).KeepFocus()
			e.trackOverlay(colPop)
		}

		// Unified URL + Internal Note Link Picker popover (anchored to Link trigger button)
		if e.toolbarDropdown == tbDropLink && e.linkInputBlock == blk.ID {
			linkAnchor := buttonAnchor(linkBtn, 276, 28)
			hasNonEmptySel := a != z
			isExistingNoteLink := strings.HasPrefix(fmtState.Link, noteLinkScheme)
			_ = hasNonEmptySel
			showReplaceSelHint := false
			var (
				allLinkable        []contracts.LinkableNote
				loadedLinkable     bool
				isURL              bool
				filteredNotes      []contracts.LinkableNote
				hasHighlightedNote bool
			)
			recomputeLinkMatches := func() {
				isURL = looksLikeLinkURL(e.linkInputText)
				filteredNotes = nil
				if !isURL && e.deps.ListLinkableNotes != nil {
					if !loadedLinkable {
						allLinkable = e.deps.ListLinkableNotes()
						loadedLinkable = true
					}
					filteredNotes = FilterLinkableNotes(allLinkable, e.currentNoteFolderID(), e.linkInputText)
				}
				hasHighlightedNote = !isURL && len(filteredNotes) > 0 && (strings.TrimSpace(e.linkInputText) != "" || e.linkNoteNavigated)
			}
			recomputeLinkMatches()
			calcLinkEstH := func() (totalH, chromeH float32) {
				chromeH = 48
				if fmtState.Link != "" {
					chromeH += design.MenuRowH + 9
				}
				totalH = chromeH
				if !isURL && e.deps.ListLinkableNotes != nil {
					chromeH += design.MenuLabelH + 9
					if showReplaceSelHint {
						chromeH += 16
					}
					totalH = chromeH
					if len(filteredNotes) == 0 {
						totalH += design.MenuRowH
					} else {
						totalH += min(float32(196), float32(len(filteredNotes))*design.MenuRowH)
					}
				}
				return totalH, chromeH
			}

			applyURL := func(raw string) {
				url := strings.TrimSpace(raw)
				if url == "" || !looksLikeLinkURL(url) {
					return
				}
				before := e.snapshotBeforeArbitraryMutation()
				lo, hi := min(a, z), max(a, z)
				if lo == hi {
					st.doc.Edit(func(ed *richtext.Edit) {
						ed.ReplaceString(lo, hi, url, richtext.Attributes{Link: url})
						end := lo + utf8.RuneCountInString(url)
						ed.Select(end, end)
					})
				} else {
					st.doc.SetLink(url)
				}
				blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
				st.syncedVer = st.doc.Version()
				e.history.PushOwned(before, blk.ID, a, z, "", e.now())
				e.toolbarDropdown = tbDropNone
				e.linkNoteNavigated = false
				e.focusedBlockID = blk.ID
				e.requestFocusBlockID = blk.ID
				e.emitChange(props)
				e.invalidate()
			}

			applyNoteLink := func(chosen contracts.LinkableNote) {
				before := e.snapshotBeforeArbitraryMutation()
				title := strings.TrimSpace(chosen.Title)
				if title == "" {
					title = "Untitled"
				}
				textLen := st.doc.Text().Len()
				lo := clampInt(min(a, z), 0, textLen)
				hi := clampInt(max(a, z), lo, textLen)
				// Preserve the user's selected anchor text when attaching an internal note link.
				label := title
				if lo < hi && !isExistingNoteLink {
					if selText := strings.TrimSpace(st.doc.Text().Slice(lo, hi).String()); selText != "" && !strings.ContainsRune(selText, richtext.ObjectReplacement) {
						label = selText
					}
				}
				attrs := map[string]any{
					"targetId": chosen.ID,
					"label":    label,
					"heading":  "",
					"trigger":  "wikilink",
				}
				if chosen.ID == "" {
					attrs["targetId"] = nil
				}
				nlNode := InlineNode{Type: "noteLink", Attrs: attrs}
				key := st.reg.nextKey("nl_")
				st.reg.setNoteLink(key, nlNode)
				displayText := noteLinkDisplayLabel(attrs)
				tag := noteLinkTagUnres + key
				if chosen.ID != "" {
					tag = noteLinkTagRes + key
				}
				st.doc.Edit(func(ed *richtext.Edit) {
					ed.ReplaceString(lo, hi, displayText, richtext.Attributes{
						Tag:  tag,
						Link: noteLinkScheme + key,
					})
					end := lo + utf8.RuneCountInString(displayText)
					ed.Select(end, end)
				})
				blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
				st.syncedVer = st.doc.Version()
				e.history.PushOwned(before, blk.ID, a, z, "", e.now())
				e.toolbarDropdown = tbDropNone
				e.linkNoteNavigated = false
				e.focusedBlockID = blk.ID
				e.requestFocusBlockID = blk.ID
				e.emitChange(props)
				e.invalidate()
			}

			removeLink := func() {
				before := e.snapshotBeforeArbitraryMutation()
				if strings.HasPrefix(fmtState.Link, noteLinkScheme) {
					st.doc.Format(func(at *richtext.Attributes) {
						at.Link = ""
						at.Tag = ""
					})
				} else {
					st.doc.SetLink("")
				}
				blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
				st.syncedVer = st.doc.Version()
				e.history.PushOwned(before, blk.ID, a, z, "", e.now())
				e.toolbarDropdown = tbDropNone
				e.linkNoteNavigated = false
				e.focusedBlockID = blk.ID
				e.requestFocusBlockID = blk.ID
				e.emitChange(props)
				e.invalidate()
			}

			submitLinkInput := func() {
				recomputeLinkMatches()
				trimmed := strings.TrimSpace(e.linkInputText)
				if trimmed == "" && !e.linkNoteNavigated {
					// Never silently delete an existing link on empty Enter/Apply —
					// removal requires the explicit "Remove link" button.
					if fmtState.Link == "" {
						e.toolbarDropdown = tbDropNone
						e.linkNoteNavigated = false
						e.requestFocusBlockID = blk.ID
						e.invalidate()
					}
					return
				}
				if looksLikeLinkURL(trimmed) {
					applyURL(trimmed)
					return
				}
				if hasHighlightedNote {
					idx := clampInt(e.linkSelectedIdx, 0, len(filteredNotes)-1)
					applyNoteLink(filteredNotes[idx])
					return
				}
				// Do not commit arbitrary non-URL plain text as a broken link target.
				if trimmed != "" {
					return
				}
				e.toolbarDropdown = tbDropNone
				e.linkNoteNavigated = false
				e.requestFocusBlockID = blk.ID
				e.invalidate()
			}

			linkPop := design.NewPopover("tb-link-menu").
				Width(320).
				OnClickOutside(func() {
					e.toolbarDropdown = tbDropNone
					e.linkNoteNavigated = false
					e.linkScrollToSelected = false
				}).
				Render(c, func(c *ui.Context) {
					ui.Column(c).Padding(4, 0).Children(func() {
						ui.Row(c).Padding(4, 8).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Grow(1).MinWidth(0).Children(func() {
								var linkIn ui.Element
								linkField := design.NewField("tb-link-url").
									Size(design.FieldSm).
									PaddingRight(7).
									Render(c, func(c *ui.Context) {
										inp := ui.TextInputBase(c.Key("tb-link-url:input"), &e.linkInputText).
											Grow(1).
											FillHeight().
											MinWidth(0).
											Font(theme.UIFamily()).
											FontSize(design.GeoOf().Text).
											TextColor(design.ColorForeground()).
											Placeholder("Paste link or search notes…").
											PlaceholderColor(design.ColorFieldPlaceholder()).
											CaretColor(theme.Caret()).
											SelectionColor(theme.Selection()).
											FocusRing(false).
											Label("Paste link or search notes…")
										linkIn = inp
										if e.linkInputFocus {
											inp.Focus()
											e.linkInputFocus = false
										}
										if e.linkInputText != "" {
											design.FieldClearButton(c, "tb-link-url-clear", "Clear", func() {
												e.linkInputText = ""
												e.linkSelectedIdx = 0
												e.linkNoteNavigated = false
												e.linkScrollToSelected = true
												recomputeLinkMatches()
												inp.Focus()
											})
										}
										if inp.Changed() {
											e.linkSelectedIdx = 0
											e.linkNoteNavigated = false
											e.linkScrollToSelected = true
											recomputeLinkMatches()
										}
										if inp.Shortcut(0, ui.KeyEscape) {
											e.toolbarDropdown = tbDropNone
											e.linkNoteNavigated = false
											e.linkScrollToSelected = false
											e.requestFocusBlockID = blk.ID
											e.invalidate()
										}
										if len(filteredNotes) > 0 && inp.Shortcut(0, ui.KeyDown) {
											if !hasHighlightedNote {
												e.linkSelectedIdx = 0
											} else {
												e.linkSelectedIdx = (e.linkSelectedIdx + 1) % len(filteredNotes)
											}
											e.linkNoteNavigated = true
											e.linkScrollToSelected = true
											e.invalidate()
										}
										if len(filteredNotes) > 0 && inp.Shortcut(0, ui.KeyUp) {
											if !hasHighlightedNote {
												e.linkSelectedIdx = len(filteredNotes) - 1
											} else {
												e.linkSelectedIdx = (e.linkSelectedIdx - 1 + len(filteredNotes)) % len(filteredNotes)
											}
											e.linkNoteNavigated = true
											e.linkScrollToSelected = true
											e.invalidate()
										}
										if inp.Submitted() {
											submitLinkInput()
										}
									})
								design.AttachFieldFocus(linkField, linkIn)
							})
							canApplyLink := isURL || hasHighlightedNote
							design.PrimaryButton("tb-link-ok").
								Size(design.ButtonSm).
								Label("Apply").
								Disabled(!canApplyLink).
								KeepFocus().
								OnClick(submitLinkInput).
								Render(c)
						})

						if fmtState.Link != "" {
							design.MenuSeparator(c)
							design.NewMenuItem("tb-link-rm").
								Icon("unlink").
								Label("Remove link").
								Destructive(true).
								KeepFocus().
								OnClick(removeLink).
								Render(c)
						}

						if !isURL && e.deps.ListLinkableNotes != nil {
							design.MenuSeparator(c)
							design.MenuLabel(c, "Link to note")
							if showReplaceSelHint {
								ui.Text(c, "Replaces selection with note title").
									SingleLine().
									Padding(0, 12, 3, 12).
									Font(theme.UIFamily()).
									FontSize(10.5).
									TextColor(design.ColorMutedForeground())
							}
							if len(filteredNotes) == 0 {
								ui.Row(c).Height(design.MenuRowH).Padding(0, 12).AlignItems(ui.Center).Children(func() {
									ui.Text(c, "No matching notes").
										Font(theme.UIFamily()).
										FontSize(design.TextXS).
										TextColor(design.ColorMutedForeground())
								})
							} else {
								activeIdx := clampInt(e.linkSelectedIdx, 0, len(filteredNotes)-1)
								curEstH, curChromeH := calcLinkEstH()
								_, _, curFitH, _ := e.placePopover(c, linkAnchor, design.AlignStart, 320, curEstH, 320)
								linkListMaxH := min(float32(196), max(float32(72), curFitH-curChromeH))
								sc := ui.Scroll(c).MaxHeight(linkListMaxH)
								design.ApplyScrollbar(sc, design.GeoOf().MenuR)
								sc.Children(func() {
									ui.Column(c).Children(func() {
										for idx, n := range filteredNotes {
											chosen := n
											title := strings.TrimSpace(chosen.Title)
											if title == "" {
												title = "Untitled"
											}
											item := design.NewMenuItem("tb-link-note-" + chosen.ID).
												Icon("doc-blue-lines").
												Label(title).
												Description(chosen.FolderPath).
												Selected(hasHighlightedNote && idx == activeIdx).
												KeepFocus().
												OnClick(func() {
													applyNoteLink(chosen)
												})
											rowEl := item.Render(c)
											if hasHighlightedNote && idx == activeIdx && e.linkScrollToSelected {
												rowEl.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest, Animation: &design.AnimSmoothScroll})
												e.linkScrollToSelected = false
											}
										}
									})
								})
							}
						}
					})
				})
			linkEstH, _ := calcLinkEstH()
			linkLeft, linkTop, linkFitH, _ := e.placePopover(c, linkAnchor, design.AlignStart, 320, linkEstH, 320)
			if linkFitH > 0 {
				linkPop.MaxHeight(linkFitH)
			}
			linkPop.Absolute().Left(linkLeft).Top(linkTop).KeepFocus()
			if linkPop.Shortcut(0, ui.KeyEscape) {
				e.toolbarDropdown = tbDropNone
				e.linkNoteNavigated = false
				e.linkScrollToSelected = false
				e.requestFocusBlockID = blk.ID
				e.invalidate()
			}
			e.trackOverlay(linkPop)
		}
	})
}

// --- 6. Streamlined Inline Math Popover (structured compact LaTeX input + Done) ---

func (e *BlockEditor) applyInlineMathLatexDirect(blk *BlockNode, nextLatex string) bool {
	if blk == nil {
		return false
	}
	if st, exists := e.richStates[blk.ID]; exists && st != nil && st.reg != nil && e.inlineMathEditKey != "" {
		if im, has := st.reg.inlineMaths[e.inlineMathEditKey]; has {
			if im.Attrs == nil {
				im.Attrs = map[string]any{}
			}
			im.Attrs["latex"] = nextLatex
			st.reg.setInlineMath(e.inlineMathEditKey, im)
			if pos := findInlineMathRuneOffset(st, e.inlineMathEditKey); pos >= 0 {
				newAtt := makeInlineMathAttachmentWithReg(st.reg, e.inlineMathEditKey, nextLatex)
				st.doc.Edit(func(ed *richtext.Edit) {
					ed.Format(pos, pos+1, func(a *richtext.Attributes) {
						a.Attachment = newAtt
					})
				})
				blk.Inlines = RichTextToInlines(st.doc.Text(), st.reg)
				st.syncedVer = st.doc.Version()
				e.inlineMathEditIndex = findInlineMathASTIndex(blk, st, e.inlineMathEditKey)
				return true
			}
		}
	}
	if e.inlineMathEditIndex >= 0 && e.inlineMathEditIndex < len(blk.Inlines) && blk.Inlines[e.inlineMathEditIndex].Type == "inlineMath" {
		if blk.Inlines[e.inlineMathEditIndex].Attrs == nil {
			blk.Inlines[e.inlineMathEditIndex].Attrs = map[string]any{}
		}
		blk.Inlines[e.inlineMathEditIndex].Attrs["latex"] = nextLatex
		e.rebuildRichStateFromAST(blk, -1)
		if st, exists := e.richStates[blk.ID]; exists && st != nil && st.reg != nil {
			for k := range st.reg.inlineMaths {
				if findInlineMathASTIndex(blk, st, k) == e.inlineMathEditIndex {
					e.inlineMathEditKey = k
					break
				}
			}
		}
		return true
	}
	return false
}

func (e *BlockEditor) cancelInlineMathEdit(props contracts.BlockEditorProps) {
	blkID := e.inlineMathEditBlockID
	key := e.inlineMathEditKey
	orig := e.inlineMathOrigLatex
	hadLiveMut := e.inlineMathHadLiveMut
	if blkID != "" {
		if loc, ok := e.doc.FindBlock(blkID); ok && loc.Block != nil {
			if e.inlineMathEditLatex != orig || hadLiveMut {
				targetBlk := loc.Block
				if w := e.ensureBlockWritable(blkID); w != nil {
					targetBlk = w
				}
				if e.applyInlineMathLatexDirect(targetBlk, orig) {
					coalesceKey := "imath:" + blkID + ":" + key
					if hadLiveMut {
						e.history.DropUndoWithCoalesceKey(coalesceKey)
					}
					e.history.BreakCoalescing()
					if e.find.open {
						e.recomputeFindMatches()
					}
					e.emitChange(props)
				}
			}
			if st, exists := e.richStates[blkID]; exists && st != nil && e.inlineMathEditKey != "" {
				if pos := findInlineMathRuneOffset(st, e.inlineMathEditKey); pos >= 0 {
					after := min(pos+1, st.doc.Text().Len())
					st.doc.SetSelection(after, after)
				}
			}
			e.focusedBlockID = blkID
			e.requestFocusBlockID = blkID
		}
	}
	e.inlineMathEditBlockID = ""
	e.inlineMathEditKey = ""
	e.inlineMathEditLatex = ""
	e.inlineMathOrigLatex = ""
	e.inlineMathHadLiveMut = false
	e.inlineMathEditFocus = false
	e.inlineMathAnchorRect = ui.Rect{}
	e.invalidate()
}

func (e *BlockEditor) renderInlineMathPopoverOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if e.inlineMathEditBlockID == "" || props.ReadOnly {
		return
	}
	loc, ok := e.doc.FindBlock(e.inlineMathEditBlockID)
	if !ok {
		e.inlineMathEditBlockID = ""
		e.inlineMathEditKey = ""
		e.inlineMathOrigLatex = ""
		e.inlineMathHadLiveMut = false
		return
	}
	blk := loc.Block

	anchor := e.inlineMathAnchorRect
	if st, has := e.richStates[blk.ID]; has && st.reg != nil && e.inlineMathEditKey != "" {
		if r, okRect := st.reg.mathRects[e.inlineMathEditKey]; okRect && (r.W > 0 || r.H > 0) {
			anchor = r
			e.inlineMathAnchorRect = r
		}
	}
	if anchor.W == 0 && anchor.H == 0 {
		anchor = e.caretAnchorRect(64, 120)
	}

	commitInlineLatex := func(nextLatex string) {
		blkID := blk.ID
		if e.mutateBlockCoalesced(props, blkID, "imath:"+blkID+":"+e.inlineMathEditKey, true, true, func(w *BlockNode) bool {
			return e.applyInlineMathLatexDirect(w, nextLatex)
		}) {
			e.inlineMathHadLiveMut = true
		}
	}

	closePopover := func(focusAfter bool) {
		e.history.BreakCoalescing()
		if focusAfter {
			if st, exists := e.richStates[blk.ID]; exists && st != nil && e.inlineMathEditKey != "" {
				if pos := findInlineMathRuneOffset(st, e.inlineMathEditKey); pos >= 0 {
					after := min(pos+1, st.doc.Text().Len())
					st.doc.SetSelection(after, after)
				}
			}
			e.focusedBlockID = blk.ID
			e.requestFocusBlockID = blk.ID
		}
		e.inlineMathEditBlockID = ""
		e.inlineMathEditKey = ""
		e.inlineMathOrigLatex = ""
		e.inlineMathHadLiveMut = false
		e.inlineMathAnchorRect = ui.Rect{}
		e.invalidate()
	}

	const popW float32 = 360
	ui.Overlay(c, func() {
		left, top, _, _ := e.placePopover(c, anchor, design.AlignStart, popW, 66, 130)
		pop := design.NewPopover("inline-math-popover").
			Width(popW).
			OnClickOutside(func() {
				shouldRestore := !e.anyEditorFocused && e.requestFocusBlockID == ""
				closePopover(shouldRestore)
			}).
			Render(c, func(c *ui.Context) {
				ui.Column(c).Padding(10, 12, 7, 12).Gap(5).Children(func() {
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						inp := ui.TextInputBase(c.Key("imath-input-"+blk.ID+":input"), &e.inlineMathEditLatex).
							Grow(1).
							MinWidth(0).
							Font(theme.MonoFamily()).
							FontSize(13).
							TextColor(design.ColorForeground()).
							Placeholder(`E = mc^2`).
							PlaceholderColor(design.ColorPlaceholder()).
							CaretColor(theme.Caret()).
							SelectionColor(theme.Selection()).
							FocusRing(false).
							Label("Inline LaTeX equation")
						if e.inlineMathEditFocus {
							inp.Focus()
							e.inlineMathEditFocus = false
						}
						if inp.Changed() {
							commitInlineLatex(e.inlineMathEditLatex)
						}
						if inp.Submitted() || inp.Shortcut(ui.Cmd, ui.KeyEnter) {
							closePopover(true)
						}
						if inp.Shortcut(0, ui.KeyEscape) {
							e.cancelInlineMathEdit(props)
						}

						renderEquationDoneButton(c, "imath-done", func() {
							closePopover(true)
						})
					})
					ui.Text(c, "↵ done · Esc cancel").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(10.5).
						TextColor(design.ColorMutedForeground())
				})
			})
		pop.Absolute().Left(left).Top(top)
		if pop.Shortcut(0, ui.KeyEscape) {
			e.cancelInlineMathEdit(props)
		}
		e.trackOverlay(pop)
	})
}

// initialLinkInputText pre-populates the bubble link popover input for both external URLs
// and existing internal noteLink chips so editing never opens with a confusing blank field.
func initialLinkInputText(st *blockRichState, rawLink string) string {
	if rawLink == "" || strings.HasPrefix(rawLink, inlineMathScheme) {
		return ""
	}
	if strings.HasPrefix(rawLink, noteLinkScheme) {
		if st != nil && st.reg != nil {
			key := strings.TrimPrefix(rawLink, noteLinkScheme)
			if nl, ok := st.reg.noteLinks[key]; ok {
				return strings.TrimSpace(noteLinkDisplayLabel(nl.Attrs))
			}
		}
		return ""
	}
	return rawLink
}

// friendlyColorName turns internal palette swatch identifiers (e.g. "light-blue", "")
// into human-readable tooltip and accessibility labels.
func friendlyColorName(raw, emptyLabel string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return emptyLabel
	}
	parts := strings.Split(s, "-")
	for i, p := range parts {
		if p == "" {
			continue
		}
		if i == 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}
