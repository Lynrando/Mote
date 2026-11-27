package shell

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

const (
	sidebarMinWidth float32 = 180
	sidebarMaxWidth float32 = 340
)

func strPtr(s string) *string { return &s }

func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func ptrEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func clampSidebarWidth(w float32) float32 {
	if w <= 0 {
		return 240
	}
	if w < sidebarMinWidth {
		return sidebarMinWidth
	}
	if w > sidebarMaxWidth {
		return sidebarMaxWidth
	}
	return w
}

func truncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	rs := []rune(strings.TrimSpace(s))
	if len(rs) <= maxLen {
		return string(rs)
	}
	if maxLen <= 1 {
		return "…"
	}
	return string(rs[:maxLen-1]) + "…"
}

func noteDisplayTitle(title, excerpt string) string {
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	if ex := strings.TrimSpace(excerpt); ex != "" {
		for _, line := range strings.Split(strings.ReplaceAll(ex, "\r\n", "\n"), "\n") {
			if l := strings.TrimSpace(line); l != "" {
				return truncateRunes(l, 48)
			}
		}
	}
	return "无标题"
}

func whiteboardDisplayTitle(title string) string {
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	return "未命名白板"
}

func formatRelativeTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	t := time.UnixMilli(ms)
	diff := time.Since(t)
	if diff < 0 {
		diff = 0
	}
	switch {
	case diff < time.Minute:
		return "刚刚"
	case diff < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(diff.Minutes()))
	case diff < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(diff.Hours()))
	case diff < 7*24*time.Hour:
		return fmt.Sprintf("%d 天前", int(diff.Hours()/24))
	default:
		return t.Format("2006/01/02")
	}
}

func formatDateTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04")
}

// folderTreeNode models one hierarchical folder in the Quiet sidebar tree.
type folderTreeNode struct {
	Info     noteops.FolderInfo
	Children []*folderTreeNode
	Notes    []noteops.NoteSummary
	Boards   []model.WhiteboardSummary
}

type workspaceTree struct {
	RootFolders []*folderTreeNode
	RootNotes   []noteops.NoteSummary
	RootBoards  []model.WhiteboardSummary
	ByID        map[string]*folderTreeNode
}

func buildWorkspaceTree(
	folders []noteops.FolderInfo,
	notes []noteops.NoteSummary,
	boards []model.WhiteboardSummary,
) workspaceTree {
	byID := make(map[string]*folderTreeNode, len(folders))
	for _, f := range folders {
		if f.DeletedAt != nil {
			continue
		}
		byID[f.ID] = &folderTreeNode{Info: f}
	}

	var roots []*folderTreeNode
	for _, f := range folders {
		if f.DeletedAt != nil {
			continue
		}
		node := byID[f.ID]
		if f.ParentID != nil && *f.ParentID != "" {
			if parent, ok := byID[*f.ParentID]; ok {
				parent.Children = append(parent.Children, node)
				continue
			}
		}
		roots = append(roots, node)
	}

	var rootNotes []noteops.NoteSummary
	for _, n := range notes {
		if n.DeletedAt != nil || n.DatabaseID != nil {
			continue
		}
		if n.FolderID != nil && *n.FolderID != "" {
			if node, ok := byID[*n.FolderID]; ok {
				node.Notes = append(node.Notes, n)
				continue
			}
		}
		rootNotes = append(rootNotes, n)
	}

	var rootBoards []model.WhiteboardSummary
	for _, wb := range boards {
		if wb.DeletedAt != nil || wb.IsEmbedded {
			continue
		}
		if wb.FolderID != nil && *wb.FolderID != "" {
			if node, ok := byID[*wb.FolderID]; ok {
				node.Boards = append(node.Boards, wb)
				continue
			}
		}
		rootBoards = append(rootBoards, wb)
	}

	sortFolders := func(list []*folderTreeNode) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Info.SortOrder != list[j].Info.SortOrder {
				return list[i].Info.SortOrder < list[j].Info.SortOrder
			}
			return strings.ToLower(list[i].Info.Name) < strings.ToLower(list[j].Info.Name)
		})
	}
	sortNotes := func(list []noteops.NoteSummary) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Pinned != list[j].Pinned {
				return list[i].Pinned
			}
			if list[i].UpdatedAt != list[j].UpdatedAt {
				return list[i].UpdatedAt > list[j].UpdatedAt
			}
			return list[i].ID < list[j].ID
		})
	}
	sortBoards := func(list []model.WhiteboardSummary) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Pinned != list[j].Pinned {
				return list[i].Pinned
			}
			if list[i].UpdatedAt != list[j].UpdatedAt {
				return list[i].UpdatedAt > list[j].UpdatedAt
			}
			return list[i].ID < list[j].ID
		})
	}

	sortFolders(roots)
	sortNotes(rootNotes)
	sortBoards(rootBoards)
	for _, node := range byID {
		sortFolders(node.Children)
		sortNotes(node.Notes)
		sortBoards(node.Boards)
	}

	return workspaceTree{
		RootFolders: roots,
		RootNotes:   rootNotes,
		RootBoards:  rootBoards,
		ByID:        byID,
	}
}

func folderBreadcrumbChain(folders []noteops.FolderInfo, folderID string) []noteops.FolderInfo {
	if strings.TrimSpace(folderID) == "" {
		return nil
	}
	byID := make(map[string]noteops.FolderInfo, len(folders))
	for _, f := range folders {
		byID[f.ID] = f
	}
	var rev []noteops.FolderInfo
	visited := make(map[string]bool)
	cur := folderID
	for cur != "" && !visited[cur] {
		visited[cur] = true
		f, ok := byID[cur]
		if !ok {
			break
		}
		rev = append(rev, f)
		if f.ParentID == nil {
			break
		}
		cur = *f.ParentID
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// acceleratorToDisplayHotkey converts MyGo global accelerator syntax (e.g. "Alt+Space", "CmdOrCtrl+Shift+N")
// into lobe-mygo display.Hotkey / field.HotkeyInput syntax (e.g. "alt+space", "mod+shift+n").
func acceleratorToDisplayHotkey(acc string) string {
	raw := strings.TrimSpace(acc)
	if raw == "" {
		return "alt+space"
	}
	parts := strings.Split(raw, "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.ToLower(strings.TrimSpace(p))
		if tok == "" {
			continue
		}
		switch tok {
		case "cmdorctrl", "commandorcontrol", "cmd", "command", "super", "meta":
			tok = "mod"
		case "option":
			tok = "alt"
		case "control":
			tok = "ctrl"
		}
		out = append(out, tok)
	}
	if len(out) == 0 {
		return "alt+space"
	}
	return strings.Join(out, "+")
}

// displayHotkeyToAccelerator converts lobe-mygo display.Hotkey syntax (e.g. "alt+space", "mod+shift+n")
// into MyGo global accelerator syntax (e.g. "Alt+Space", "CmdOrCtrl+Shift+N").
func displayHotkeyToAccelerator(keys string) string {
	raw := strings.TrimSpace(keys)
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.ToLower(strings.TrimSpace(p))
		if tok == "" {
			continue
		}
		switch tok {
		case "mod":
			out = append(out, "CmdOrCtrl")
		case "alt", "option":
			out = append(out, "Alt")
		case "ctrl", "control":
			out = append(out, "Ctrl")
		case "shift":
			out = append(out, "Shift")
		case "meta", "cmd", "command":
			out = append(out, "Cmd")
		case "space":
			out = append(out, "Space")
		case "enter", "return":
			out = append(out, "Enter")
		case "escape", "esc":
			out = append(out, "Escape")
		case "tab":
			out = append(out, "Tab")
		default:
			if len(tok) == 1 {
				out = append(out, strings.ToUpper(tok))
			} else {
				out = append(out, strings.ToUpper(tok[:1])+tok[1:])
			}
		}
	}
	return strings.Join(out, "+")
}

func defaultExportDir(dataDir string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dl := filepath.Join(home, "Downloads")
		if st, statErr := os.Stat(dl); statErr == nil && st.IsDir() {
			return dl
		}
	}
	if strings.TrimSpace(dataDir) != "" {
		dir := filepath.Join(dataDir, "exports")
		_ = os.MkdirAll(dir, 0o755)
		return dir
	}
	return os.TempDir()
}

func sanitizeFilename(name, fallback string) string {
	clean := strings.TrimSpace(name)
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	clean = strings.TrimSpace(replacer.Replace(clean))
	if clean == "" {
		return fallback
	}
	return clean
}

func parsePropertyOptions(configJSON string) []noteops.PropertyOption {
	if strings.TrimSpace(configJSON) == "" {
		return nil
	}
	var cfg noteops.PropertyConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err == nil && len(cfg.Options) > 0 {
		out := make([]noteops.PropertyOption, 0, len(cfg.Options))
		for id, opt := range cfg.Options {
			if opt.ID == "" {
				opt.ID = id
			}
			out = append(out, opt)
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Order != out[j].Order {
				return out[i].Order < out[j].Order
			}
			return out[i].Label < out[j].Label
		})
		return out
	}
	var arr struct {
		Options []noteops.PropertyOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(configJSON), &arr); err == nil && len(arr.Options) > 0 {
		return arr.Options
	}
	return nil
}

func formatPropertyCellValue(def model.PropertyDefinition, val *model.NotePropertyValue) string {
	if val == nil || val.DeletedAt != nil {
		return "—"
	}
	raw := strings.TrimSpace(val.ValueJSON)
	if raw == "" || raw == "null" {
		return "—"
	}
	switch def.Type {
	case "checkbox":
		var b bool
		if json.Unmarshal([]byte(raw), &b) == nil {
			if b {
				return "已完成"
			}
			return "未完成"
		}
	case "select":
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			for _, opt := range parsePropertyOptions(def.ConfigJSON) {
				if opt.ID == s || opt.Label == s {
					if opt.Label != "" {
						return opt.Label
					}
					return opt.ID
				}
			}
			if s != "" {
				return s
			}
			return "—"
		}
	case "multi_select":
		var ids []string
		if json.Unmarshal([]byte(raw), &ids) == nil && len(ids) > 0 {
			opts := parsePropertyOptions(def.ConfigJSON)
			optMap := make(map[string]string, len(opts))
			for _, o := range opts {
				optMap[o.ID] = o.Label
			}
			labels := make([]string, 0, len(ids))
			for _, id := range ids {
				if l, ok := optMap[id]; ok && l != "" {
					labels = append(labels, l)
				} else {
					labels = append(labels, id)
				}
			}
			return strings.Join(labels, ", ")
		}
	case "number":
		var f float64
		if json.Unmarshal([]byte(raw), &f) == nil {
			if f == float64(int64(f)) {
				return fmt.Sprintf("%d", int64(f))
			}
			return fmt.Sprintf("%g", f)
		}
	default:
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			if strings.TrimSpace(s) == "" {
				return "—"
			}
			return s
		}
	}
	return raw
}

func splitExcerptLines(excerpt string, maxLines int) []string {
	clean := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(excerpt, "\r\n", "\n"), "\r", "\n"))
	if clean == "" {
		return nil
	}
	raw := strings.Split(clean, "\n")
	out := make([]string, 0, min(len(raw), maxLines))
	for _, line := range raw {
		l := strings.TrimSpace(line)
		if l == "" {
			continue
		}
		out = append(out, l)
		if len(out) >= maxLines {
			break
		}
	}
	return out
}

func standaloneWhiteboards(boards []model.WhiteboardSummary) []model.WhiteboardSummary {
	out := make([]model.WhiteboardSummary, 0, len(boards))
	for _, wb := range boards {
		if wb.DeletedAt == nil && !wb.IsEmbedded {
			out = append(out, wb)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}
