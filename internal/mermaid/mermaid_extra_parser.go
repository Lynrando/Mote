package mermaid

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// --- 5. Entity-Relationship (erDiagram) AST & Parser ---

// ERAttribute represents a single typed column/attribute inside an ER entity table.
type ERAttribute struct {
	Type    string
	Name    string
	Keys    []string // e.g. ["PK"], ["FK"], ["PK", "FK"], ["UK"]
	Comment string
}

func parseERDiagram(lines []string) *MermaidDiagram {
	gb := newGraphBuilder(MermaidER, DirTD)

	ensureEntity := func(raw string) *MermaidNode {
		id, label := parseEREntityToken(raw)
		if id == "" {
			return nil
		}
		explicitLabel := label != "" && label != id
		if label == "" {
			label = id
		}
		return gb.ensureNode(id, label, ShapeEREntity, explicitLabel || true)
	}

	var activeEntity *MermaidNode
	var lastEntity *MermaidNode

	processAttrBlock := func(ent *MermaidNode, chunk string) {
		if ent == nil {
			return
		}
		for _, stmt := range splitUnquoted(chunk, ';') {
			stmt = strings.TrimSpace(stmt)
			if stmt == "" {
				continue
			}
			if attr, ok := parseERAttributeLine(stmt); ok {
				ent.ERAttrs = append(ent.ERAttrs, attr)
			}
		}
	}

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Inside an active entity block `{ ... }`
		if activeEntity != nil {
			if closeIdx := indexByteUnquoted(line, '}'); closeIdx >= 0 {
				before := strings.TrimSpace(line[:closeIdx])
				if before != "" {
					processAttrBlock(activeEntity, before)
				}
				activeEntity = nil
				after := strings.TrimSpace(line[closeIdx+1:])
				if after == "" {
					continue
				}
				line = after
			} else {
				processAttrBlock(activeEntity, line)
				continue
			}
		}

		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "direction "):
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				gb.diag.Direction = parseMermaidDirection(fields[1])
			}
			continue
		case strings.HasPrefix(lower, "title "):
			gb.diag.Title = cleanMermaidLabel(line[len("title "):])
			continue
		case strings.HasPrefix(lower, "acctitle"), strings.HasPrefix(lower, "accdescr"),
			strings.HasPrefix(lower, "style "), strings.HasPrefix(lower, "classdef "),
			strings.HasPrefix(lower, "class "):
			continue
		}

		// 1. Relationship statement (checked before `{` because crow's-foot operators contain `{` and `}`).
		if edge, ok := parseERRelation(line, ensureEntity); ok {
			gb.diag.Edges = append(gb.diag.Edges, edge)
			continue
		}

		// 2. Entity block declaration: `ENTITY { ... }` or `ENTITY["Alias"] { ...` or `{` following standalone entity.
		if openIdx := indexByteUnquoted(line, '{'); openIdx >= 0 {
			head := strings.TrimSpace(line[:openIdx])
			rest := strings.TrimSpace(line[openIdx+1:])
			var ent *MermaidNode
			if head == "" {
				ent = lastEntity
			} else {
				ent = ensureEntity(head)
			}
			if ent == nil {
				continue
			}
			lastEntity = ent
			if closeIdx := indexByteUnquoted(rest, '}'); closeIdx >= 0 {
				processAttrBlock(ent, rest[:closeIdx])
				activeEntity = nil
			} else {
				if rest != "" {
					processAttrBlock(ent, rest)
				}
				activeEntity = ent
			}
			continue
		}

		// 3. Standalone entity declaration (e.g. `CUSTOMER` or `CUSTOMER["Customer Account"]`).
		if !strings.ContainsAny(line, ":;") {
			if ent := ensureEntity(line); ent != nil {
				lastEntity = ent
			}
		}
	}

	if len(gb.diag.Nodes) == 0 {
		gb.diag.Error = "No entities or relationships found in ER diagram"
	}
	return gb.diag
}

func parseEREntityToken(raw string) (id, label string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	// Pattern: ID["Display Name"] or ID[Display Name]
	if bIdx := indexByteUnquoted(raw, '['); bIdx > 0 && strings.HasSuffix(raw, "]") {
		id = cleanERIdentifier(raw[:bIdx])
		label = cleanMermaidLabel(raw[bIdx+1 : len(raw)-1])
		if label == "" {
			label = id
		}
		return id, label
	}
	// Pattern: "Display Entity"
	if len(raw) >= 2 && ((raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'')) {
		unq := strings.TrimSpace(raw[1 : len(raw)-1])
		return unq, unq
	}
	// Single clean identifier token (no spaces unless quoted).
	id = cleanERIdentifier(raw)
	if strings.ContainsAny(id, " \t") {
		return "", ""
	}
	return id, id
}

func cleanERIdentifier(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func parseERAttributeLine(line string) (ERAttribute, bool) {
	line = strings.TrimSpace(line)
	if line == "" || line == "{" || line == "}" {
		return ERAttribute{}, false
	}

	// Tokenize preserving quoted strings and parenthesized types like decimal(10, 2).
	tokens, quoted := tokenizeERAttr(line)
	if len(tokens) == 0 {
		return ERAttribute{}, false
	}

	var attr ERAttribute
	// Trailing quoted token (after type + name) is the attribute comment.
	endIdx := len(tokens)
	if endIdx >= 3 && quoted[endIdx-1] {
		attr.Comment = cleanMermaidLabel(tokens[endIdx-1])
		endIdx--
	}

	attr.Type = tokens[0]
	if endIdx == 1 {
		// Partial live-typing row with only 1 token so far.
		return attr, true
	}
	attr.Name = strings.TrimLeft(tokens[1], "*~")

	// Remaining tokens are keys (PK, FK, UK, comma- or space-separated) or trailing unquoted comment fallback.
	for i := 2; i < endIdx; i++ {
		if quoted[i] {
			if attr.Comment == "" {
				attr.Comment = cleanMermaidLabel(tokens[i])
			}
			continue
		}
		for _, part := range strings.Split(tokens[i], ",") {
			k := strings.ToUpper(strings.TrimSpace(part))
			switch k {
			case "PK", "FK", "UK":
				if !containsStr(attr.Keys, k) {
					attr.Keys = append(attr.Keys, k)
				}
			}
		}
	}
	return attr, true
}

func tokenizeERAttr(s string) (tokens []string, isQuoted []bool) {
	n := len(s)
	i := 0
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		if s[i] == '"' || s[i] == '\'' {
			q := s[i]
			start := i
			i++
			for i < n && s[i] != q {
				i++
			}
			if i < n {
				i++
			}
			tokens = append(tokens, s[start:i])
			isQuoted = append(isQuoted, true)
			continue
		}
		start := i
		parenDepth := 0
		for i < n {
			ch := s[i]
			if ch == '(' {
				parenDepth++
			} else if ch == ')' && parenDepth > 0 {
				parenDepth--
			} else if parenDepth == 0 && (ch == ' ' || ch == '\t' || ch == '"' || ch == '\'') {
				break
			}
			i++
		}
		tok := strings.TrimSpace(s[start:i])
		if tok != "" {
			tokens = append(tokens, tok)
			isQuoted = append(isQuoted, false)
		}
	}
	return tokens, isQuoted
}

type erMarkerTok struct {
	tok    string
	marker MermaidMarker
}

var erSideMarkers = []erMarkerTok{
	{"||", MarkerERExactlyOne},
	{"|o", MarkerERZeroOrOne},
	{"o|", MarkerERZeroOrOne},
	{"}|", MarkerEROneOrMore},
	{"|{", MarkerEROneOrMore},
	{"}o", MarkerERZeroOrMore},
	{"o{", MarkerERZeroOrMore},
}

var erConnectorLines = []struct {
	tok  string
	line MermaidEdgeLine
}{
	{"--", EdgeLineSolid},
	{"..", EdgeLineDotted},
	{"-.", EdgeLineDotted},
	{".-", EdgeLineDotted},
}

func parseERRelation(line string, ensureEntity func(string) *MermaidNode) (MermaidEdge, bool) {
	// Search outside quotes for any `<leftMarker><-- or ..><rightMarker>` operator.
	inQuote := byte(0)
	bracketDepth := 0
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == '[' {
			bracketDepth++
			continue
		}
		if ch == ']' && bracketDepth > 0 {
			bracketDepth--
			continue
		}
		if bracketDepth > 0 {
			continue
		}

		rem := line[i:]
		for _, lm := range erSideMarkers {
			if !strings.HasPrefix(rem, lm.tok) {
				continue
			}
			afterL := rem[len(lm.tok):]
			for _, cl := range erConnectorLines {
				if !strings.HasPrefix(afterL, cl.tok) {
					continue
				}
				afterLine := afterL[len(cl.tok):]
				for _, rm := range erSideMarkers {
					if !strings.HasPrefix(afterLine, rm.tok) {
						continue
					}
					opLen := len(lm.tok) + len(cl.tok) + len(rm.tok)
					lhs := strings.TrimSpace(line[:i])
					rhsAndLabel := strings.TrimSpace(line[i+opLen:])
					if lhs == "" || rhsAndLabel == "" {
						continue
					}
					rhs := rhsAndLabel
					label := ""
					if colonIdx := indexByteUnquotedAndUnbracketed(rhsAndLabel, ':'); colonIdx >= 0 {
						rhs = strings.TrimSpace(rhsAndLabel[:colonIdx])
						label = cleanMermaidLabel(rhsAndLabel[colonIdx+1:])
					}
					if rhs == "" {
						continue
					}
					fromNode := ensureEntity(lhs)
					toNode := ensureEntity(rhs)
					if fromNode == nil || toNode == nil {
						continue
					}
					return MermaidEdge{
						From:        fromNode.ID,
						To:          toNode.ID,
						Label:       label,
						Line:        cl.line,
						StartMarker: lm.marker,
						EndMarker:   rm.marker,
					}, true
				}
			}
		}
	}
	return MermaidEdge{}, false
}

// --- 6. Mindmap AST & Parser ---

// MindmapNode represents a tree node in an indentation-structured Mermaid mindmap.
type MindmapNode struct {
	ID       string
	Label    string
	Shape    MermaidNodeShape
	Depth    int
	Children []*MindmapNode
}

func parseMindmap(indentedLines []string) *MermaidDiagram {
	diag := &MermaidDiagram{Kind: MermaidMindmap}

	type stackItem struct {
		indent int
		node   *MindmapNode
	}
	var stack []stackItem
	seq := 0

	for _, raw := range indentedLines {
		indent := measureLineIndent(raw)
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		// Skip Mermaid mindmap icon/class decorator lines (`::icon(...)`, `:::className`) and accessibility directives.
		if strings.HasPrefix(lower, "::icon(") || strings.HasPrefix(trimmed, ":::") ||
			strings.HasPrefix(lower, "acctitle") || strings.HasPrefix(lower, "accdescr") {
			continue
		}

		// Strip inline trailing `:::className` modifier if present.
		if idx := strings.Index(trimmed, ":::"); idx > 0 {
			trimmed = strings.TrimSpace(trimmed[:idx])
		}
		if trimmed == "" {
			continue
		}

		seq++
		id, label, shape := parseMindmapNodeSpec(trimmed, seq)
		node := &MindmapNode{
			ID:    id,
			Label: label,
			Shape: shape,
		}

		if len(stack) == 0 {
			node.Depth = 0
			diag.MindmapRoot = node
			stack = append(stack, stackItem{indent: indent, node: node})
			continue
		}

		// Pop until parent has strictly smaller indent; keep root on stack so accidental
		// sibling lines at root indentation attach gracefully during live typing.
		for len(stack) > 1 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		parent := stack[len(stack)-1].node
		node.Depth = parent.Depth + 1
		parent.Children = append(parent.Children, node)
		stack = append(stack, stackItem{indent: indent, node: node})
	}

	if diag.MindmapRoot == nil {
		diag.Error = "No nodes found in mindmap"
	}
	return diag
}

func measureLineIndent(s string) int {
	cols := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			cols++
		} else if s[i] == '\t' {
			cols += 4
		} else {
			break
		}
	}
	return cols
}

func parseMindmapNodeSpec(s string, seq int) (id, label string, shape MermaidNodeShape) {
	defaultID := fmt.Sprintf("mm_%d", seq)
	s = strings.TrimSpace(s)

	type wrapper struct {
		open, close string
		shape       MermaidNodeShape
	}
	// Longest delimiters first so `((...))` wins over `(...)`, `{{...}}` easily matches, and `))...((` matches cloud.
	wrappers := []wrapper{
		{"))", "((", ShapeCloud},
		{"((", "))", ShapeCircle},
		{"{{", "}}", ShapeHexagon},
		{"([", "])", ShapeStadium},
		{"(-", "-)", ShapeStadium},
		{"[", "]", ShapeRect},
		{"(", ")", ShapeRound},
		{")", "(", ShapeCloud},
	}

	// Case 1: entire line is wrapped in shape delimiters, e.g. `((Central))`, `))Cloud((`, `[Square]`.
	for _, w := range wrappers {
		if strings.HasPrefix(s, w.open) && strings.HasSuffix(s, w.close) && len(s) > len(w.open)+len(w.close) {
			inner := s[len(w.open) : len(s)-len(w.close)]
			if isBalancedMindmapInner(inner, w.open, w.close) {
				lbl := cleanMermaidLabel(inner)
				if lbl == "" {
					lbl = defaultID
				}
				return defaultID, lbl, w.shape
			}
		}
	}

	// Case 2: optional identifier prefix (no whitespace!) immediately followed by shape wrapper, e.g. `root((Central Idea))`.
	idEnd := 0
	for idEnd < len(s) {
		r := rune(s[idEnd])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || s[idEnd] == '_' || s[idEnd] == '-' {
			idEnd++
		} else {
			break
		}
	}
	if idEnd > 0 && idEnd < len(s) {
		candID := s[:idEnd]
		rest := s[idEnd:]
		for _, w := range wrappers {
			if strings.HasPrefix(rest, w.open) && strings.HasSuffix(rest, w.close) && len(rest) > len(w.open)+len(w.close) {
				inner := rest[len(w.open) : len(rest)-len(w.close)]
				if isBalancedMindmapInner(inner, w.open, w.close) {
					lbl := cleanMermaidLabel(inner)
					if lbl == "" {
						lbl = candID
					}
					return candID, lbl, w.shape
				}
			}
		}
	}

	// Case 3: plain text label (or quoted `"Plain text"`).
	lbl := cleanMermaidLabel(s)
	if lbl == "" {
		lbl = s
	}
	return defaultID, lbl, ShapePlain
}

func isBalancedMindmapInner(inner, open, close string) bool {
	// Ensure `((A)) + ((B))` isn't falsely treated as a single `(( ... ))` wrapper.
	if open == close {
		return !strings.Contains(inner, close)
	}
	// Asymmetric delimiters like `))` / `((`: ensure close doesn't prematurely close the outer wrapper.
	if open == "))" || open == ")" {
		return !strings.Contains(inner, close)
	}
	idx := findClosingDelim(open+inner+close, len(open), open, close)
	return idx == len(open)+len(inner)
}

// --- 7. Gantt Chart AST & Parser ---

// GanttStatus classifies a Gantt task's visual status.
type GanttStatus uint8

const (
	GanttStatusNormal GanttStatus = iota
	GanttStatusDone
	GanttStatusActive
	GanttStatusCrit
)

// GanttSection groups consecutive Gantt tasks under a named section header.
type GanttSection struct {
	Name string
}

// GanttTask represents a scheduled horizontal bar or milestone on a Gantt timeline.
type GanttTask struct {
	ID        string
	Label     string
	Section   int // index into GanttSections (-1 if before any section)
	Start     time.Time
	End       time.Time
	Status    GanttStatus
	IsCrit    bool
	IsDone    bool
	IsActive  bool
	Milestone bool
}

func parseGantt(lines []string) *MermaidDiagram {
	diag := &MermaidDiagram{
		Kind:         MermaidGantt,
		GanttDateFmt: "YYYY-MM-DD",
		GanttAxisFmt: "%Y-%m-%d",
	}

	curSection := -1
	taskEndByID := make(map[string]time.Time)
	taskStartByID := make(map[string]time.Time)
	defaultEpoch := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	prevEnd := defaultEpoch
	hasPrevEnd := false
	autoSeq := 0

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)

		switch {
		case strings.HasPrefix(lower, "title "):
			diag.Title = cleanMermaidLabel(line[len("title "):])
			continue
		case strings.HasPrefix(lower, "title:"):
			diag.Title = cleanMermaidLabel(line[len("title:"):])
			continue
		case strings.HasPrefix(lower, "dateformat "):
			fmtStr := strings.TrimSpace(line[len("dateformat "):])
			if fmtStr != "" {
				diag.GanttDateFmt = fmtStr
			}
			continue
		case strings.HasPrefix(lower, "axisformat "):
			fmtStr := strings.TrimSpace(line[len("axisformat "):])
			if fmtStr != "" {
				diag.GanttAxisFmt = fmtStr
			}
			continue
		case strings.HasPrefix(lower, "section "):
			secName := cleanMermaidLabel(line[len("section "):])
			diag.GanttSections = append(diag.GanttSections, GanttSection{Name: secName})
			curSection = len(diag.GanttSections) - 1
			continue
		case lower == "section":
			diag.GanttSections = append(diag.GanttSections, GanttSection{Name: ""})
			curSection = len(diag.GanttSections) - 1
			continue
		case strings.HasPrefix(lower, "excludes "),
			strings.HasPrefix(lower, "includes "),
			strings.HasPrefix(lower, "todaymarker"),
			strings.HasPrefix(lower, "tickinterval "),
			strings.HasPrefix(lower, "weekday "),
			strings.HasPrefix(lower, "weekend "),
			lower == "inclusiveenddates",
			lower == "topaxis",
			strings.HasPrefix(lower, "acctitle"),
			strings.HasPrefix(lower, "accdescr"),
			strings.HasPrefix(lower, "click "):
			continue
		}

		// Task line: `Task Name : meta1, meta2, ...`
		colonIdx := strings.IndexByte(line, ':')
		if colonIdx <= 0 {
			continue
		}
		taskLabel := cleanMermaidLabel(line[:colonIdx])
		if taskLabel == "" {
			continue
		}
		metaRaw := strings.TrimSpace(line[colonIdx+1:])
		autoSeq++

		task := parseGanttTaskMeta(
			taskLabel,
			metaRaw,
			curSection,
			diag.GanttDateFmt,
			prevEnd,
			hasPrevEnd,
			defaultEpoch,
			autoSeq,
			taskStartByID,
			taskEndByID,
		)
		diag.GanttTasks = append(diag.GanttTasks, task)
		if task.ID != "" {
			taskStartByID[task.ID] = task.Start
			taskEndByID[task.ID] = task.End
		}
		prevEnd = task.End
		hasPrevEnd = true
	}

	if len(diag.GanttTasks) == 0 {
		diag.Error = "No tasks found in Gantt chart"
	}
	return diag
}

func parseGanttTaskMeta(
	label, metaRaw string,
	section int,
	dateFmt string,
	prevEnd time.Time,
	hasPrevEnd bool,
	defaultEpoch time.Time,
	seq int,
	startByID, endByID map[string]time.Time,
) GanttTask {
	t := GanttTask{
		Label:   label,
		Section: section,
		Status:  GanttStatusNormal,
	}

	var rawParts []string
	if metaRaw != "" {
		for _, p := range strings.Split(metaRaw, ",") {
			if s := strings.TrimSpace(p); s != "" {
				rawParts = append(rawParts, s)
			}
		}
	}

	// 1. Consume leading status / milestone tags in any order.
	idx := 0
	for idx < len(rawParts) {
		tag := strings.ToLower(rawParts[idx])
		switch tag {
		case "done":
			t.IsDone = true
			idx++
		case "active":
			t.IsActive = true
			idx++
		case "crit":
			t.IsCrit = true
			idx++
		case "milestone":
			t.Milestone = true
			idx++
		default:
			goto doneTags
		}
	}
doneTags:
	// Priority of primary status color: crit > active > done > normal.
	switch {
	case t.IsCrit:
		t.Status = GanttStatusCrit
	case t.IsActive:
		t.Status = GanttStatusActive
	case t.IsDone:
		t.Status = GanttStatusDone
	default:
		t.Status = GanttStatusNormal
	}

	rem := rawParts[idx:]

	// 2. Optional task ID if first remaining token is not a date, duration, `after ...`, or `until ...`.
	if len(rem) > 0 && !isGanttTimeExpr(rem[0], dateFmt) {
		t.ID = rem[0]
		rem = rem[1:]
	}
	if t.ID == "" {
		t.ID = fmt.Sprintf("__task_%d", seq)
	}

	fallbackStart := defaultEpoch
	if hasPrevEnd {
		fallbackStart = prevEnd
	}

	resolveStart := func(tok string) (time.Time, bool) {
		lower := strings.ToLower(strings.TrimSpace(tok))
		if strings.HasPrefix(lower, "after ") {
			refIDs := strings.Fields(strings.TrimSpace(tok[len("after "):]))
			var best time.Time
			found := false
			for _, rid := range refIDs {
				if endT, ok := endByID[rid]; ok {
					if !found || endT.After(best) {
						best = endT
						found = true
					}
				}
			}
			if found {
				return best, true
			}
			return fallbackStart, true
		}
		if dt, ok := parseGanttDate(tok, dateFmt); ok {
			return dt, true
		}
		return time.Time{}, false
	}

	resolveEnd := func(start time.Time, tok string) (time.Time, bool) {
		lower := strings.ToLower(strings.TrimSpace(tok))
		if strings.HasPrefix(lower, "until ") {
			refIDs := strings.Fields(strings.TrimSpace(tok[len("until "):]))
			for _, rid := range refIDs {
				if st, ok := startByID[rid]; ok {
					return st, true
				}
			}
			return start.Add(24 * time.Hour), true
		}
		if dur, ok := parseGanttDuration(tok); ok {
			return start.Add(dur), true
		}
		if dt, ok := parseGanttDate(tok, dateFmt); ok {
			return dt, true
		}
		return time.Time{}, false
	}

	switch len(rem) {
	case 0:
		t.Start = fallbackStart
		if t.Milestone {
			t.End = t.Start
		} else {
			t.End = t.Start.Add(24 * time.Hour)
		}
	case 1:
		tok := rem[0]
		if dur, ok := parseGanttDuration(tok); ok {
			t.Start = fallbackStart
			if t.Milestone {
				t.End = t.Start
			} else {
				t.End = t.Start.Add(dur)
			}
		} else if st, ok := resolveStart(tok); ok {
			if t.Milestone {
				t.Start = st
				t.End = st
			} else if hasPrevEnd && !strings.HasPrefix(strings.ToLower(tok), "after ") && st.After(prevEnd) {
				t.Start = prevEnd
				t.End = st
			} else {
				t.Start = st
				t.End = st.Add(24 * time.Hour)
			}
		} else {
			t.Start = fallbackStart
			t.End = t.Start.Add(24 * time.Hour)
		}
	default:
		if st, ok := resolveStart(rem[0]); ok {
			t.Start = st
		} else {
			t.Start = fallbackStart
		}
		if et, ok := resolveEnd(t.Start, rem[1]); ok {
			t.End = et
		} else if t.Milestone {
			t.End = t.Start
		} else {
			t.End = t.Start.Add(24 * time.Hour)
		}
	}

	if t.Milestone {
		// Milestones sit at a single point in time (`Start`); if a non-zero duration was passed (e.g. `0d`), pin End = Start.
		t.End = t.Start
	} else if !t.End.After(t.Start) {
		t.End = t.Start.Add(24 * time.Hour)
	}
	return t
}

func isGanttTimeExpr(tok, dateFmt string) bool {
	lower := strings.ToLower(strings.TrimSpace(tok))
	if strings.HasPrefix(lower, "after ") || strings.HasPrefix(lower, "until ") {
		return true
	}
	if _, ok := parseGanttDuration(tok); ok {
		return true
	}
	if _, ok := parseGanttDate(tok, dateFmt); ok {
		return true
	}
	return false
}

func parseGanttDate(tok, dateFmt string) (time.Time, bool) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return time.Time{}, false
	}
	// Unix epoch formats (`X` = seconds, `x` = milliseconds)
	if dateFmt == "X" {
		if sec, err := strconv.ParseInt(tok, 10, 64); err == nil {
			return time.Unix(sec, 0).UTC(), true
		}
	}
	if dateFmt == "x" {
		if ms, err := strconv.ParseInt(tok, 10, 64); err == nil {
			return time.UnixMilli(ms).UTC(), true
		}
	}

	goFmt := mermaidDateFormatToGo(dateFmt)
	if goFmt != "" {
		if t, err := time.Parse(goFmt, tok); err == nil {
			return t.UTC(), true
		}
	}
	// Common fallback ISO layouts so slightly mismatched inputs still render cleanly.
	fallbacks := []string{
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02",
		"2006/01/02",
		"02-01-2006",
		"01/02/2006",
		"2006-1-2",
	}
	for _, fb := range fallbacks {
		if t, err := time.Parse(fb, tok); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func mermaidDateFormatToGo(fmtStr string) string {
	fmtStr = strings.TrimSpace(fmtStr)
	if fmtStr == "" {
		return "2006-01-02"
	}
	// Replace longest tokens first.
	r := strings.NewReplacer(
		"YYYY", "2006",
		"YY", "06",
		"MMMM", "January",
		"MMM", "Jan",
		"MM", "01",
		"DD", "02",
		"HH", "15",
		"hh", "03",
		"mm", "04",
		"ss", "05",
		"M", "1",
		"D", "2",
	)
	return r.Replace(fmtStr)
}

// FormatGanttAxisTime formats a Gantt timeline tick according to axisFmt (or span-adaptive default).
func FormatGanttAxisTime(t time.Time, axisFmt string, totalSpan time.Duration) string {
	return formatGanttAxisTime(t, axisFmt, totalSpan)
}

func formatGanttAxisTime(t time.Time, axisFmt string, totalSpan time.Duration) string {
	axisFmt = strings.TrimSpace(axisFmt)
	if axisFmt == "" {
		if totalSpan <= 48*time.Hour {
			return t.Format("01-02 15:04")
		}
		return t.Format("2006-01-02")
	}
	r := strings.NewReplacer(
		"%Y", "2006",
		"%y", "06",
		"%B", "January",
		"%b", "Jan",
		"%m", "01",
		"%d", "02",
		"%e", "2",
		"%H", "15",
		"%I", "03",
		"%M", "04",
		"%S", "05",
		"%p", "PM",
	)
	goLayout := r.Replace(axisFmt)
	return t.Format(goLayout)
}

func parseGanttDuration(tok string) (time.Duration, bool) {
	tok = strings.TrimSpace(tok)
	if len(tok) < 2 {
		return 0, false
	}
	// Separate numeric prefix from unit suffix (`w`, `d`, `h`, `m`, `s`, `M`, `y`).
	numEnd := 0
	hasDot := false
	for numEnd < len(tok) {
		ch := tok[numEnd]
		if ch >= '0' && ch <= '9' {
			numEnd++
		} else if ch == '.' && !hasDot {
			hasDot = true
			numEnd++
		} else {
			break
		}
	}
	if numEnd == 0 || numEnd >= len(tok) {
		return 0, false
	}
	val, err := strconv.ParseFloat(tok[:numEnd], 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0, false
	}
	unit := strings.TrimSpace(tok[numEnd:])
	var mult time.Duration
	switch unit {
	case "y", "Y":
		mult = 365 * 24 * time.Hour
	case "M":
		mult = 30 * 24 * time.Hour
	case "w", "W":
		mult = 7 * 24 * time.Hour
	case "d", "D":
		mult = 24 * time.Hour
	case "h", "H":
		mult = time.Hour
	case "m":
		mult = time.Minute
	case "s", "S":
		mult = time.Second
	default:
		return 0, false
	}
	return time.Duration(val * float64(mult)), true
}

// --- 8. Pie Chart AST & Parser ---

// PieSlice represents a single positive data wedge in a Mermaid pie chart.
type PieSlice struct {
	Label string
	Value float64
}

func parsePie(header string, lines []string) *MermaidDiagram {
	diag := &MermaidDiagram{Kind: MermaidPie}

	// Inspect inline header options: `pie`, `pie showData`, `pie title ...`, `pie showData title ...`
	rest := strings.TrimSpace(header[len("pie"):])
	if rest != "" {
		lowerRest := strings.ToLower(rest)
		if strings.HasPrefix(lowerRest, "showdata") {
			diag.PieShowData = true
			rest = strings.TrimSpace(rest[len("showdata"):])
			lowerRest = strings.ToLower(rest)
		}
		if strings.HasPrefix(lowerRest, "title ") {
			diag.Title = cleanMermaidLabel(rest[len("title "):])
		} else if strings.HasPrefix(lowerRest, "title:") {
			diag.Title = cleanMermaidLabel(rest[len("title:"):])
		}
	}

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case lower == "showdata":
			diag.PieShowData = true
			continue
		case strings.HasPrefix(lower, "title "):
			diag.Title = cleanMermaidLabel(line[len("title "):])
			continue
		case strings.HasPrefix(lower, "title:"):
			diag.Title = cleanMermaidLabel(line[len("title:"):])
			continue
		case strings.HasPrefix(lower, "acctitle"), strings.HasPrefix(lower, "accdescr"):
			continue
		}

		// Slice entry: `"Label" : 42.5` (find `:` outside quotes so colons inside quoted labels work cleanly).
		colonIdx := indexByteUnquoted(line, ':')
		if colonIdx <= 0 {
			continue
		}
		lbl := cleanMermaidLabel(line[:colonIdx])
		valStr := strings.TrimSpace(line[colonIdx+1:])
		if lbl == "" || valStr == "" {
			continue
		}
		val, err := strconv.ParseFloat(valStr, 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
			continue
		}
		diag.PieSlices = append(diag.PieSlices, PieSlice{
			Label: lbl,
			Value: val,
		})
	}

	if len(diag.PieSlices) == 0 {
		diag.Error = "No positive data slices found in pie chart"
	}
	return diag
}

// --- Shared Unquoted Scanning Helpers ---

func indexByteUnquoted(s string, target byte) int {
	inQuote := byte(0)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == target {
			return i
		}
	}
	return -1
}

func indexByteUnquotedAndUnbracketed(s string, target byte) int {
	inQuote := byte(0)
	bracketDepth := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == '[' {
			bracketDepth++
			continue
		}
		if ch == ']' && bracketDepth > 0 {
			bracketDepth--
			continue
		}
		if bracketDepth == 0 && ch == target {
			return i
		}
	}
	return -1
}

func splitUnquoted(s string, sep byte) []string {
	var out []string
	inQuote := byte(0)
	start := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == sep {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}

func containsStr(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
