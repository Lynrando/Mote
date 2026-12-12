package mermaid

import (
	"fmt"
	"strings"
)

// MermaidKind identifies the parsed Mermaid diagram family.
type MermaidKind uint8

const (
	MermaidUnknown MermaidKind = iota
	MermaidFlowchart
	MermaidSequence
	MermaidState
	MermaidClass
	MermaidER
	MermaidMindmap
	MermaidGantt
	MermaidPie
)

func (k MermaidKind) Label() string {
	switch k {
	case MermaidFlowchart:
		return "Flowchart"
	case MermaidSequence:
		return "Sequence Diagram"
	case MermaidState:
		return "State Diagram"
	case MermaidClass:
		return "Class Diagram"
	case MermaidER:
		return "ER Diagram"
	case MermaidMindmap:
		return "Mindmap"
	case MermaidGantt:
		return "Gantt Chart"
	case MermaidPie:
		return "Pie Chart"
	default:
		return "Mermaid"
	}
}

// MermaidDirection specifies graph flow orientation.
type MermaidDirection uint8

const (
	DirTD MermaidDirection = iota // Top to Bottom (TD / TB)
	DirLR                         // Left to Right
	DirRL                         // Right to Left
	DirBT                         // Bottom to Top
)

// MermaidNodeShape enumerates supported node visual geometries.
type MermaidNodeShape uint8

const (
	ShapeRect MermaidNodeShape = iota
	ShapeRound
	ShapeStadium
	ShapeDiamond
	ShapeCircle
	ShapeCylinder
	ShapeSubroutine
	ShapeHexagon
	ShapeStateStart
	ShapeStateEnd
	ShapeState
	ShapeClass
	ShapeEREntity
	ShapeCloud
	ShapePlain
)

// MermaidEdgeLine selects connector stroke style.
type MermaidEdgeLine uint8

const (
	EdgeLineSolid MermaidEdgeLine = iota
	EdgeLineDotted
	EdgeLineThick
)

// MermaidMarker selects connector endpoint symbol.
type MermaidMarker uint8

const (
	MarkerNone MermaidMarker = iota
	MarkerArrow
	MarkerOpenArrow
	MarkerHollowTriangle // Inheritance / realization
	MarkerFilledDiamond  // Composition
	MarkerHollowDiamond  // Aggregation
	MarkerCross          // Sequence -x
	MarkerCircle         // o--
	MarkerERExactlyOne   // ||
	MarkerERZeroOrOne    // |o or o|
	MarkerEROneOrMore    // }| or |{
	MarkerERZeroOrMore   // }o or o{
)

// MermaidNode represents a graph node (Flowchart / State / Class).
type MermaidNode struct {
	ID         string
	Label      string
	Shape      MermaidNodeShape
	SubgraphID string

	// Class diagram compartments
	Stereotype string
	Fields     []string
	Methods    []string

	// State diagram extra descriptions
	Details []string

	// ER diagram typed entity attributes
	ERAttrs []ERAttribute
}

// MermaidEdge represents a directed or undirected connector between two nodes.
type MermaidEdge struct {
	From        string
	To          string
	Label       string
	Line        MermaidEdgeLine
	StartMarker MermaidMarker
	EndMarker   MermaidMarker
	StartMult   string
	EndMult     string
}

// MermaidSubgraph groups a set of node IDs into a labeled frame.
type MermaidSubgraph struct {
	ID      string
	Title   string
	Parent  string
	NodeIDs []string
}

// SequenceParticipant represents a lifeline column in a Sequence diagram.
type SequenceParticipant struct {
	ID      string
	Label   string
	IsActor bool
}

// SequenceItemKind distinguishes sequence diagram timeline rows.
type SequenceItemKind uint8

const (
	SeqMessage SequenceItemKind = iota
	SeqNote
)

// SequenceNotePos selects where a sequence note is anchored.
type SequenceNotePos uint8

const (
	NoteRightOf SequenceNotePos = iota
	NoteLeftOf
	NoteOver
)

// SequenceItem is a chronological message or note event.
type SequenceItem struct {
	Kind       SequenceItemKind
	From       string
	To         string
	Label      string
	Line       MermaidEdgeLine
	EndMarker  MermaidMarker
	Activate   bool
	Deactivate bool

	// Note fields
	NotePos SequenceNotePos
	OverA   string
	OverB   string
}

// SequenceBlockDivider marks an else/and/option branch inside a frame block.
type SequenceBlockDivider struct {
	ItemIndex int
	Label     string
}

// SequenceBlock represents a loop/alt/opt/par frame spanning a range of items.
type SequenceBlock struct {
	Kind       string // loop, alt, opt, par, rect
	Label      string
	StartIndex int
	EndIndex   int // exclusive item index
	Dividers   []SequenceBlockDivider
	Depth      int
}

// MermaidDiagram is the complete parsed AST for all supported Mermaid types.
type MermaidDiagram struct {
	Kind      MermaidKind
	Direction MermaidDirection
	Title     string
	Error     string

	// Graph-like diagrams (Flowchart, State, Class, ER)
	Nodes     []*MermaidNode
	Edges     []MermaidEdge
	Subgraphs []*MermaidSubgraph

	// Sequence diagram
	Participants []*SequenceParticipant
	SeqItems     []SequenceItem
	SeqBlocks    []SequenceBlock

	// Mindmap diagram
	MindmapRoot *MindmapNode

	// Gantt diagram
	GanttSections []GanttSection
	GanttTasks    []GanttTask
	GanttDateFmt  string
	GanttAxisFmt  string

	// Pie diagram
	PieSlices   []PieSlice
	PieShowData bool
}

// ParseMermaid parses Mermaid source text into a structured MermaidDiagram.
// Empty or invalid syntax returns a diagram with Error populated and never panics.
func ParseMermaid(source string) *MermaidDiagram {
	indentedLines := preprocessMermaidIndentedLines(source)
	if len(indentedLines) == 0 {
		return &MermaidDiagram{
			Kind:  MermaidUnknown,
			Error: "Empty Mermaid diagram",
		}
	}

	header := strings.TrimSpace(indentedLines[0])
	indentedBody := indentedLines[1:]
	body := make([]string, 0, len(indentedBody))
	for _, ln := range indentedBody {
		if t := strings.TrimSpace(ln); t != "" {
			body = append(body, t)
		}
	}

	fields := strings.Fields(header)
	if len(fields) == 0 {
		return &MermaidDiagram{
			Kind:  MermaidUnknown,
			Error: "Empty Mermaid header",
		}
	}

	kw := strings.ToLower(fields[0])
	switch {
	case kw == "flowchart" || kw == "graph":
		dir := DirTD
		if len(fields) >= 2 {
			dir = parseMermaidDirection(fields[1])
		}
		return parseFlowchart(dir, body)
	case kw == "sequencediagram":
		return parseSequenceDiagram(body)
	case kw == "statediagram-v2" || kw == "statediagram":
		return parseStateDiagram(body)
	case kw == "classdiagram":
		return parseClassDiagram(body)
	case kw == "erdiagram":
		return parseERDiagram(body)
	case kw == "mindmap":
		return parseMindmap(indentedBody)
	case kw == "gantt":
		return parseGantt(body)
	case kw == "pie":
		return parsePie(header, body)
	default:
		return &MermaidDiagram{
			Kind:  MermaidUnknown,
			Error: fmt.Sprintf("Unsupported or invalid Mermaid diagram header: %q", header),
		}
	}
}

func parseMermaidDirection(tok string) MermaidDirection {
	switch strings.ToUpper(strings.TrimSpace(tok)) {
	case "LR":
		return DirLR
	case "RL":
		return DirRL
	case "BT":
		return DirBT
	default:
		return DirTD
	}
}

func preprocessMermaidIndentedLines(source string) []string {
	source = strings.ReplaceAll(source, "\r\n", "\n")
	source = strings.ReplaceAll(source, "\r", "\n")
	lines := strings.Split(source, "\n")

	// Strip optional YAML frontmatter delimited by --- ... ---
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i < len(lines) && strings.TrimSpace(lines[i]) == "---" {
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) != "---" {
			j++
		}
		if j < len(lines) {
			i = j + 1
		}
	}

	var out []string
	for ; i < len(lines); i++ {
		line := stripMermaidComment(lines[i])
		// Also skip %%{init: ...}%% directive lines cleanly when stripMermaidComment stripped them to empty.
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, strings.TrimRight(line, " \t"))
	}
	return out
}

func preprocessMermaidLines(source string) []string {
	indented := preprocessMermaidIndentedLines(source)
	out := make([]string, 0, len(indented))
	for _, ln := range indented {
		if t := strings.TrimSpace(ln); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func stripMermaidComment(line string) string {
	inQuote := false
	for i := 0; i < len(line); i++ {
		if line[i] == '"' {
			inQuote = !inQuote
		}
		if !inQuote && line[i] == '%' && i+1 < len(line) && line[i+1] == '%' {
			return line[:i]
		}
	}
	return line
}

func cleanMermaidLabel(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = s[1 : len(s)-1]
	}
	// Replace HTML breaks and escaped newlines with real newlines.
	replacer := strings.NewReplacer(
		"<br/>", "\n",
		"<br />", "\n",
		"<br>", "\n",
		"<BR/>", "\n",
		"<BR />", "\n",
		"<BR>", "\n",
		"\\n", "\n",
	)
	return strings.TrimSpace(replacer.Replace(s))
}

// --- 1. Flowchart / Graph Parser ---

type graphBuilder struct {
	diag      *MermaidDiagram
	nodeMap   map[string]*MermaidNode
	subStack  []*MermaidSubgraph
	subSeq    int
	hasShape  map[string]bool
	hasCustom map[string]bool
}

func newGraphBuilder(kind MermaidKind, dir MermaidDirection) *graphBuilder {
	return &graphBuilder{
		diag: &MermaidDiagram{
			Kind:      kind,
			Direction: dir,
		},
		nodeMap:   make(map[string]*MermaidNode),
		hasShape:  make(map[string]bool),
		hasCustom: make(map[string]bool),
	}
}

func (gb *graphBuilder) currentSubgraph() *MermaidSubgraph {
	if len(gb.subStack) == 0 {
		return nil
	}
	return gb.subStack[len(gb.subStack)-1]
}

func (gb *graphBuilder) ensureNode(id, label string, shape MermaidNodeShape, explicit bool) *MermaidNode {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	n, exists := gb.nodeMap[id]
	if !exists {
		lbl := label
		if lbl == "" {
			lbl = id
		}
		n = &MermaidNode{
			ID:    id,
			Label: lbl,
			Shape: shape,
		}
		gb.nodeMap[id] = n
		gb.diag.Nodes = append(gb.diag.Nodes, n)
		if explicit {
			gb.hasShape[id] = true
			if label != "" {
				gb.hasCustom[id] = true
			}
		}
	} else if explicit {
		if !gb.hasShape[id] || shape != ShapeRect {
			n.Shape = shape
			gb.hasShape[id] = true
		}
		if label != "" && (!gb.hasCustom[id] || label != id) {
			n.Label = label
			gb.hasCustom[id] = true
		}
	}
	if sg := gb.currentSubgraph(); sg != nil && (!exists || explicit) {
		if n.SubgraphID == "" {
			n.SubgraphID = sg.ID
		}
		if n.SubgraphID == sg.ID {
			// Add to subgraph node list if not already listed.
			found := false
			for _, nid := range sg.NodeIDs {
				if nid == n.ID {
					found = true
					break
				}
			}
			if !found {
				sg.NodeIDs = append(sg.NodeIDs, n.ID)
			}
		}
	}
	return n
}

func parseFlowchart(dir MermaidDirection, lines []string) *MermaidDiagram {
	gb := newGraphBuilder(MermaidFlowchart, dir)

	for _, rawLine := range lines {
		stmts := splitFlowchartStatements(rawLine)
		for _, stmt := range stmts {
			stmt = strings.TrimSpace(stmt)
			if stmt == "" {
				continue
			}
			lower := strings.ToLower(stmt)
			switch {
			case strings.HasPrefix(lower, "classdef "),
				strings.HasPrefix(lower, "class "),
				strings.HasPrefix(lower, "style "),
				strings.HasPrefix(lower, "linkstyle "),
				strings.HasPrefix(lower, "click "):
				continue
			case strings.HasPrefix(lower, "direction "):
				if len(gb.subStack) == 0 {
					fields := strings.Fields(stmt)
					if len(fields) >= 2 {
						gb.diag.Direction = parseMermaidDirection(fields[1])
					}
				}
				continue
			case lower == "end":
				if len(gb.subStack) > 0 {
					gb.subStack = gb.subStack[:len(gb.subStack)-1]
				}
				continue
			case strings.HasPrefix(lower, "subgraph ") || lower == "subgraph":
				gb.subSeq++
				rest := strings.TrimSpace(stmt[len("subgraph"):])
				sgID, sgTitle := parseSubgraphHeader(rest, gb.subSeq)
				parentID := ""
				if cur := gb.currentSubgraph(); cur != nil {
					parentID = cur.ID
				}
				sg := &MermaidSubgraph{ID: sgID, Title: sgTitle, Parent: parentID}
				gb.diag.Subgraphs = append(gb.diag.Subgraphs, sg)
				gb.subStack = append(gb.subStack, sg)
				continue
			}
			parseFlowchartChain(gb, stmt)
		}
	}

	if len(gb.diag.Nodes) == 0 {
		gb.diag.Error = "No nodes found in flowchart"
	}
	return gb.diag
}

func parseSubgraphHeader(rest string, seq int) (id, title string) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		id = fmt.Sprintf("subgraph_%d", seq)
		return id, id
	}
	// Pattern: id [Title]
	if idx := strings.IndexByte(rest, '['); idx > 0 && strings.HasSuffix(rest, "]") {
		id = strings.TrimSpace(rest[:idx])
		title = cleanMermaidLabel(rest[idx+1 : len(rest)-1])
		if title == "" {
			title = id
		}
		return id, title
	}
	title = cleanMermaidLabel(rest)
	id = fmt.Sprintf("subgraph_%d", seq)
	if !strings.ContainsAny(rest, " \t\"'[](){}") {
		id = rest
	}
	return id, title
}

func splitFlowchartStatements(line string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	bracketDepth := 0
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '"' {
			inQuote = !inQuote
		} else if !inQuote {
			switch ch {
			case '[', '(', '{':
				bracketDepth++
			case ']', ')', '}':
				if bracketDepth > 0 {
					bracketDepth--
				}
			case ';':
				if bracketDepth == 0 {
					if s := strings.TrimSpace(cur.String()); s != "" {
						out = append(out, s)
					}
					cur.Reset()
					continue
				}
			}
		}
		cur.WriteByte(ch)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

type flowEdgeSpec struct {
	line        MermaidEdgeLine
	startMarker MermaidMarker
	endMarker   MermaidMarker
	label       string
}

func parseFlowchartChain(gb *graphBuilder, stmt string) {
	pos := 0
	n := len(stmt)

	skipWS := func() {
		for pos < n && (stmt[pos] == ' ' || stmt[pos] == '\t') {
			pos++
		}
	}

	readNodeGroup := func() []*MermaidNode {
		var group []*MermaidNode
		for {
			skipWS()
			nd, ok := readFlowNode(gb, stmt, &pos)
			if !ok {
				break
			}
			if nd != nil {
				group = append(group, nd)
			}
			skipWS()
			if pos < n && stmt[pos] == '&' {
				pos++
				continue
			}
			break
		}
		return group
	}

	prevGroup := readNodeGroup()
	if len(prevGroup) == 0 {
		return
	}

	for {
		skipWS()
		if pos >= n {
			break
		}
		edge, ok := readFlowEdge(stmt, &pos)
		if !ok {
			break
		}
		nextGroup := readNodeGroup()
		if len(nextGroup) == 0 {
			break
		}
		for _, a := range prevGroup {
			for _, b := range nextGroup {
				gb.diag.Edges = append(gb.diag.Edges, MermaidEdge{
					From:        a.ID,
					To:          b.ID,
					Label:       cleanMermaidLabel(edge.label),
					Line:        edge.line,
					StartMarker: edge.startMarker,
					EndMarker:   edge.endMarker,
				})
			}
		}
		prevGroup = nextGroup
	}
}

func readFlowNode(gb *graphBuilder, s string, pos *int) (*MermaidNode, bool) {
	n := len(s)
	i := *pos
	for i < n && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i >= n {
		return nil, false
	}

	// Read node ID up to whitespace, shape opener, '&', or edge start.
	start := i
	for i < n {
		ch := s[i]
		if ch == ' ' || ch == '\t' || ch == '[' || ch == '(' || ch == '{' || ch == '&' || ch == ';' {
			break
		}
		// Stop before :::class suffix
		if ch == ':' && i+2 < n && s[i+1] == ':' && s[i+2] == ':' {
			break
		}
		// Stop before edge operator like -->, ---, -.->, ==>, <-->
		if isFlowEdgePrefix(s[i:]) && i > start {
			break
		}
		i++
	}
	id := strings.TrimSpace(s[start:i])
	if id == "" {
		return nil, false
	}

	shape := ShapeRect
	label := ""
	explicit := false

	// Check optional shape brackets immediately following ID.
	if i < n && (s[i] == '[' || s[i] == '(' || s[i] == '{') {
		if sh, lbl, nextIdx, ok := readFlowShape(s, i); ok {
			shape = sh
			label = lbl
			explicit = true
			i = nextIdx
		}
	}

	// Skip optional :::className attachment.
	if i+2 < n && s[i] == ':' && s[i+1] == ':' && s[i+2] == ':' {
		i += 3
		for i < n && s[i] != ' ' && s[i] != '\t' && s[i] != ';' && s[i] != '&' {
			i++
		}
	}

	*pos = i
	return gb.ensureNode(id, label, shape, explicit), true
}

func readFlowShape(s string, start int) (MermaidNodeShape, string, int, bool) {
	type pair struct {
		open, close string
		shape       MermaidNodeShape
	}
	// Longest delimiters first!
	pairs := []pair{
		{"([", "])", ShapeStadium},
		{"[(", ")]", ShapeCylinder},
		{"((", "))", ShapeCircle},
		{"[[", "]]", ShapeSubroutine},
		{"{{", "}}", ShapeHexagon},
		{"[", "]", ShapeRect},
		{"(", ")", ShapeRound},
		{"{", "}", ShapeDiamond},
	}
	rem := s[start:]
	for _, pr := range pairs {
		if !strings.HasPrefix(rem, pr.open) {
			continue
		}
		idx := findClosingDelim(s, start+len(pr.open), pr.open, pr.close)
		if idx < 0 {
			continue
		}
		lbl := cleanMermaidLabel(s[start+len(pr.open) : idx])
		return pr.shape, lbl, idx + len(pr.close), true
	}
	return ShapeRect, "", start, false
}

func findClosingDelim(s string, from int, open, close string) int {
	inQuote := false
	openCh := open[len(open)-1]
	closeCh := close[0]
	depth := 0
	for i := from; i < len(s); i++ {
		if s[i] == '"' {
			inQuote = !inQuote
			continue
		}
		if inQuote {
			continue
		}
		if strings.HasPrefix(s[i:], close) && depth == 0 {
			return i
		}
		if s[i] == openCh && openCh != closeCh {
			depth++
		} else if s[i] == closeCh && depth > 0 {
			depth--
		}
	}
	return -1
}

func isFlowEdgePrefix(rem string) bool {
	prefixes := []string{"<-->", "<-.->", "<==>", "-->", "---", "-.-", "-..", "==>", "===", "o--", "x--", "-- "}
	for _, p := range prefixes {
		if strings.HasPrefix(rem, p) {
			return true
		}
	}
	return false
}

func readFlowEdge(s string, pos *int) (flowEdgeSpec, bool) {
	i := *pos
	n := len(s)
	for i < n && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i >= n {
		return flowEdgeSpec{}, false
	}
	rem := s[i:]

	// 1. Inline-labeled edges:
	//    -- label -->  |  -- label ---  |  -. label .->  |  -. label .-  |  == label ==>  |  == label ===
	if spec, nextPos, ok := readInlineLabeledFlowEdge(s, i); ok {
		*pos = nextPos
		return spec, true
	}

	// 2. Direct edge operators (possibly followed by |label|).
	type opDef struct {
		tok         string
		line        MermaidEdgeLine
		startMarker MermaidMarker
		endMarker   MermaidMarker
	}
	ops := []opDef{
		{"<-.->", EdgeLineDotted, MarkerArrow, MarkerArrow},
		{"<--->", EdgeLineSolid, MarkerArrow, MarkerArrow},
		{"<-->", EdgeLineSolid, MarkerArrow, MarkerArrow},
		{"<===>", EdgeLineThick, MarkerArrow, MarkerArrow},
		{"<==>", EdgeLineThick, MarkerArrow, MarkerArrow},
		{"-..->", EdgeLineDotted, MarkerNone, MarkerArrow},
		{"-.->", EdgeLineDotted, MarkerNone, MarkerArrow},
		{"-..-", EdgeLineDotted, MarkerNone, MarkerNone},
		{"-.-", EdgeLineDotted, MarkerNone, MarkerNone},
		{"---->", EdgeLineSolid, MarkerNone, MarkerArrow},
		{"--->", EdgeLineSolid, MarkerNone, MarkerArrow},
		{"-->", EdgeLineSolid, MarkerNone, MarkerArrow},
		{"o-->", EdgeLineSolid, MarkerCircle, MarkerArrow},
		{"x-->", EdgeLineSolid, MarkerCross, MarkerArrow},
		{"--o", EdgeLineSolid, MarkerNone, MarkerCircle},
		{"--x", EdgeLineSolid, MarkerNone, MarkerCross},
		{"----", EdgeLineSolid, MarkerNone, MarkerNone},
		{"---", EdgeLineSolid, MarkerNone, MarkerNone},
		{"===>", EdgeLineThick, MarkerNone, MarkerArrow},
		{"==>", EdgeLineThick, MarkerNone, MarkerArrow},
		{"====", EdgeLineThick, MarkerNone, MarkerNone},
		{"===", EdgeLineThick, MarkerNone, MarkerNone},
	}

	for _, op := range ops {
		if strings.HasPrefix(rem, op.tok) {
			i += len(op.tok)
			label := ""
			// Optional pipe label: -->|Yes|
			j := i
			for j < n && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			if j < n && s[j] == '|' {
				endPipe := strings.IndexByte(s[j+1:], '|')
				if endPipe >= 0 {
					label = strings.TrimSpace(s[j+1 : j+1+endPipe])
					i = j + 1 + endPipe + 1
				}
			}
			*pos = i
			return flowEdgeSpec{
				line:        op.line,
				startMarker: op.startMarker,
				endMarker:   op.endMarker,
				label:       label,
			}, true
		}
	}
	return flowEdgeSpec{}, false
}

func readInlineLabeledFlowEdge(s string, start int) (flowEdgeSpec, int, bool) {
	type pattern struct {
		prefix    string
		endArrow  string
		endOpen   string
		line      MermaidEdgeLine
	}
	pats := []pattern{
		{"-. ", " .->", " .-", EdgeLineDotted},
		{"-.", ".->", ".-", EdgeLineDotted},
		{"== ", " ==>", " ===", EdgeLineThick},
		{"-- ", " -->", " ---", EdgeLineSolid},
	}
	rem := s[start:]
	for _, pat := range pats {
		if !strings.HasPrefix(rem, pat.prefix) {
			continue
		}
		after := rem[len(pat.prefix):]
		// Don't match simple -.-> or === or --- as inline labels.
		if pat.prefix == "-." && (strings.HasPrefix(after, "->") || strings.HasPrefix(after, "-")) {
			continue
		}
		idxArrow := strings.Index(after, pat.endArrow)
		idxOpen := strings.Index(after, pat.endOpen)
		if idxArrow >= 0 && (idxOpen < 0 || idxArrow <= idxOpen) {
			lbl := strings.TrimSpace(after[:idxArrow])
			next := start + len(pat.prefix) + idxArrow + len(pat.endArrow)
			return flowEdgeSpec{
				line:      pat.line,
				endMarker: MarkerArrow,
				label:     lbl,
			}, next, true
		}
		if idxOpen >= 0 {
			lbl := strings.TrimSpace(after[:idxOpen])
			next := start + len(pat.prefix) + idxOpen + len(pat.endOpen)
			return flowEdgeSpec{
				line:      pat.line,
				endMarker: MarkerNone,
				label:     lbl,
			}, next, true
		}
	}
	return flowEdgeSpec{}, start, false
}

// --- 2. Sequence Diagram Parser ---

func parseSequenceDiagram(lines []string) *MermaidDiagram {
	diag := &MermaidDiagram{Kind: MermaidSequence}
	partMap := make(map[string]*SequenceParticipant)
	autoNum := false
	msgSeq := 0

	ensurePart := func(id, label string, isActor bool, explicit bool) *SequenceParticipant {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil
		}
		p, ok := partMap[id]
		if !ok {
			lbl := label
			if lbl == "" {
				lbl = id
			}
			p = &SequenceParticipant{ID: id, Label: lbl, IsActor: isActor}
			partMap[id] = p
			diag.Participants = append(diag.Participants, p)
		} else if explicit {
			if label != "" {
				p.Label = label
			}
			if isActor {
				p.IsActor = true
			}
		}
		return p
	}

	var blockStack []int // indices into diag.SeqBlocks

	for _, line := range lines {
		lower := strings.ToLower(line)
		switch {
		case lower == "autonumber":
			autoNum = true
			continue
		case strings.HasPrefix(lower, "participant ") || strings.HasPrefix(lower, "actor "):
			isActor := strings.HasPrefix(lower, "actor ")
			rest := strings.TrimSpace(line[strings.IndexByte(line, ' ')+1:])
			id, alias := parseParticipantDecl(rest)
			ensurePart(id, alias, isActor, true)
			continue
		case strings.HasPrefix(lower, "activate ") || strings.HasPrefix(lower, "deactivate "):
			continue
		case strings.HasPrefix(lower, "note "):
			if item, ok := parseSequenceNote(line); ok {
				ensurePart(item.OverA, "", false, false)
				if item.OverB != "" {
					ensurePart(item.OverB, "", false, false)
				}
				diag.SeqItems = append(diag.SeqItems, item)
			}
			continue
		case strings.HasPrefix(lower, "loop ") || lower == "loop" ||
			strings.HasPrefix(lower, "alt ") || lower == "alt" ||
			strings.HasPrefix(lower, "opt ") || lower == "opt" ||
			strings.HasPrefix(lower, "par ") || lower == "par" ||
			strings.HasPrefix(lower, "critical ") || lower == "critical" ||
			strings.HasPrefix(lower, "rect "):
			parts := strings.SplitN(line, " ", 2)
			kind := strings.ToLower(parts[0])
			lbl := ""
			if len(parts) > 1 {
				lbl = strings.TrimSpace(parts[1])
			}
			blk := SequenceBlock{
				Kind:       kind,
				Label:      lbl,
				StartIndex: len(diag.SeqItems),
				EndIndex:   len(diag.SeqItems),
				Depth:      len(blockStack),
			}
			diag.SeqBlocks = append(diag.SeqBlocks, blk)
			blockStack = append(blockStack, len(diag.SeqBlocks)-1)
			continue
		case strings.HasPrefix(lower, "else") || strings.HasPrefix(lower, "and ") || strings.HasPrefix(lower, "option "):
			if len(blockStack) > 0 {
				top := &diag.SeqBlocks[blockStack[len(blockStack)-1]]
				parts := strings.SplitN(line, " ", 2)
				lbl := ""
				if len(parts) > 1 {
					lbl = strings.TrimSpace(parts[1])
				}
				top.Dividers = append(top.Dividers, SequenceBlockDivider{
					ItemIndex: len(diag.SeqItems),
					Label:     lbl,
				})
			}
			continue
		case lower == "end":
			if len(blockStack) > 0 {
				idx := blockStack[len(blockStack)-1]
				blockStack = blockStack[:len(blockStack)-1]
				diag.SeqBlocks[idx].EndIndex = len(diag.SeqItems)
			}
			continue
		}

		// Try parsing a sequence message arrow.
		if msg, ok := parseSequenceMessage(line); ok {
			ensurePart(msg.From, "", false, false)
			ensurePart(msg.To, "", false, false)
			if autoNum {
				msgSeq++
				if msg.Label != "" {
					msg.Label = fmt.Sprintf("%d. %s", msgSeq, msg.Label)
				} else {
					msg.Label = fmt.Sprintf("%d", msgSeq)
				}
			}
			diag.SeqItems = append(diag.SeqItems, msg)
		}
	}

	// Close any unclosed blocks gracefully.
	for _, idx := range blockStack {
		diag.SeqBlocks[idx].EndIndex = len(diag.SeqItems)
	}

	if len(diag.Participants) == 0 {
		diag.Error = "No participants or messages found in sequence diagram"
	}
	return diag
}

func parseParticipantDecl(rest string) (id, alias string) {
	// Match "ID as Label" case-insensitively on " as ".
	lower := strings.ToLower(rest)
	if idx := strings.Index(lower, " as "); idx > 0 {
		id = strings.TrimSpace(rest[:idx])
		alias = cleanMermaidLabel(rest[idx+4:])
		return id, alias
	}
	id = strings.TrimSpace(rest)
	return id, cleanMermaidLabel(id)
}

func parseSequenceNote(line string) (SequenceItem, bool) {
	colonIdx := strings.IndexByte(line, ':')
	if colonIdx < 0 {
		return SequenceItem{}, false
	}
	head := strings.TrimSpace(line[len("Note "):colonIdx])
	text := cleanMermaidLabel(line[colonIdx+1:])
	lowerHead := strings.ToLower(head)

	item := SequenceItem{Kind: SeqNote, Label: text}
	switch {
	case strings.HasPrefix(lowerHead, "left of "):
		item.NotePos = NoteLeftOf
		item.OverA = strings.TrimSpace(head[len("left of "):])
	case strings.HasPrefix(lowerHead, "right of "):
		item.NotePos = NoteRightOf
		item.OverA = strings.TrimSpace(head[len("right of "):])
	case strings.HasPrefix(lowerHead, "over "):
		item.NotePos = NoteOver
		targets := strings.Split(head[len("over "):], ",")
		item.OverA = strings.TrimSpace(targets[0])
		if len(targets) > 1 {
			item.OverB = strings.TrimSpace(targets[1])
		}
	default:
		return SequenceItem{}, false
	}
	if item.OverA == "" {
		return SequenceItem{}, false
	}
	return item, true
}

func parseSequenceMessage(line string) (SequenceItem, bool) {
	type arrowDef struct {
		tok    string
		line   MermaidEdgeLine
		marker MermaidMarker
	}
	// Longest tokens first so -->> matches before --> and ->> before ->.
	arrows := []arrowDef{
		{"-->>", EdgeLineDotted, MarkerArrow},
		{"->>", EdgeLineSolid, MarkerArrow},
		{"--x", EdgeLineDotted, MarkerCross},
		{"-x", EdgeLineSolid, MarkerCross},
		{"--)", EdgeLineDotted, MarkerOpenArrow},
		{"-)", EdgeLineSolid, MarkerOpenArrow},
		{"-->", EdgeLineDotted, MarkerOpenArrow},
		{"->", EdgeLineSolid, MarkerOpenArrow},
	}

	var lhs, rhs, label string
	var matched arrowDef
	found := false

	// Separate optional ": label" first only after arrow position.
	for _, a := range arrows {
		idx := strings.Index(line, a.tok)
		if idx <= 0 {
			continue
		}
		lhs = strings.TrimSpace(line[:idx])
		after := line[idx+len(a.tok):]
		if colon := strings.IndexByte(after, ':'); colon >= 0 {
			rhs = strings.TrimSpace(after[:colon])
			label = cleanMermaidLabel(after[colon+1:])
		} else {
			rhs = strings.TrimSpace(after)
		}
		matched = a
		found = true
		break
	}
	if !found || lhs == "" || rhs == "" {
		return SequenceItem{}, false
	}

	activate := false
	deactivate := false
	if strings.HasPrefix(rhs, "+") {
		activate = true
		rhs = strings.TrimSpace(rhs[1:])
	} else if strings.HasPrefix(rhs, "-") {
		deactivate = true
		rhs = strings.TrimSpace(rhs[1:])
	}
	if rhs == "" {
		return SequenceItem{}, false
	}

	return SequenceItem{
		Kind:       SeqMessage,
		From:       lhs,
		To:         rhs,
		Label:      label,
		Line:       matched.line,
		EndMarker:  matched.marker,
		Activate:   activate,
		Deactivate: deactivate,
	}, true
}

// --- 3. State Diagram Parser ---

func parseStateDiagram(lines []string) *MermaidDiagram {
	gb := newGraphBuilder(MermaidState, DirTD)

	resolveState := func(tok string, isSource bool) *MermaidNode {
		tok = strings.TrimSpace(tok)
		if tok == "[*]" {
			if isSource {
				return gb.ensureNode("__start__", "", ShapeStateStart, true)
			}
			return gb.ensureNode("__end__", "", ShapeStateEnd, true)
		}
		return gb.ensureNode(tok, tok, ShapeState, false)
	}

	for _, line := range lines {
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "direction "):
			if len(gb.subStack) == 0 {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					gb.diag.Direction = parseMermaidDirection(fields[1])
				}
			}
			continue
		case strings.HasPrefix(lower, "note ") || lower == "end note":
			continue
		case line == "}":
			if len(gb.subStack) > 0 {
				gb.subStack = gb.subStack[:len(gb.subStack)-1]
			}
			continue
		case strings.HasPrefix(lower, "state ") && strings.HasSuffix(line, "{"):
			gb.subSeq++
			header := strings.TrimSpace(line[len("state ") : len(line)-1])
			sgID, sgTitle := parseStateAlias(header)
			if sgID == "" {
				sgID = fmt.Sprintf("composite_%d", gb.subSeq)
			}
			parentID := ""
			if cur := gb.currentSubgraph(); cur != nil {
				parentID = cur.ID
			}
			sg := &MermaidSubgraph{ID: sgID, Title: sgTitle, Parent: parentID}
			gb.diag.Subgraphs = append(gb.diag.Subgraphs, sg)
			gb.subStack = append(gb.subStack, sg)
			continue
		case strings.HasPrefix(lower, "state "):
			rest := strings.TrimSpace(line[len("state "):])
			id, lbl := parseStateAlias(rest)
			if id != "" {
				gb.ensureNode(id, lbl, ShapeState, true)
			}
			continue
		}

		// Transition: A --> B [: label]
		if idx := strings.Index(line, "-->"); idx > 0 {
			fromTok := strings.TrimSpace(line[:idx])
			after := strings.TrimSpace(line[idx+3:])
			toTok := after
			label := ""
			if colon := strings.IndexByte(after, ':'); colon >= 0 {
				toTok = strings.TrimSpace(after[:colon])
				label = cleanMermaidLabel(after[colon+1:])
			}
			fromNode := resolveState(fromTok, true)
			toNode := resolveState(toTok, false)
			if fromNode != nil && toNode != nil {
				gb.diag.Edges = append(gb.diag.Edges, MermaidEdge{
					From:      fromNode.ID,
					To:        toNode.ID,
					Label:     label,
					Line:      EdgeLineSolid,
					EndMarker: MarkerArrow,
				})
			}
			continue
		}

		// State description: StateID : Description text
		if colon := strings.IndexByte(line, ':'); colon > 0 {
			id := strings.TrimSpace(line[:colon])
			desc := cleanMermaidLabel(line[colon+1:])
			if id != "" && !strings.ContainsAny(id, " \t") {
				nd := gb.ensureNode(id, id, ShapeState, true)
				if nd != nil && desc != "" {
					nd.Details = append(nd.Details, desc)
				}
			}
		}
	}

	if len(gb.diag.Nodes) == 0 {
		gb.diag.Error = "No states or transitions found in state diagram"
	}
	return gb.diag
}

func parseStateAlias(rest string) (id, label string) {
	lower := strings.ToLower(rest)
	if idx := strings.Index(lower, " as "); idx > 0 {
		label = cleanMermaidLabel(rest[:idx])
		id = strings.TrimSpace(rest[idx+4:])
		return id, label
	}
	clean := cleanMermaidLabel(rest)
	return clean, clean
}

// --- 4. Class Diagram Parser ---

func parseClassDiagram(lines []string) *MermaidDiagram {
	gb := newGraphBuilder(MermaidClass, DirTD)

	ensureClass := func(name string) *MermaidNode {
		name = strings.TrimSpace(strings.Trim(name, "\"`"))
		if name == "" {
			return nil
		}
		return gb.ensureNode(name, name, ShapeClass, true)
	}

	var activeClass *MermaidNode

	for _, line := range lines {
		lower := strings.ToLower(line)

		if activeClass != nil {
			if line == "}" {
				activeClass = nil
				continue
			}
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "<<") && strings.HasSuffix(trimmed, ">>") {
				activeClass.Stereotype = trimmed
			} else if strings.Contains(trimmed, "(") {
				activeClass.Methods = append(activeClass.Methods, trimmed)
			} else if trimmed != "" {
				activeClass.Fields = append(activeClass.Fields, trimmed)
			}
			continue
		}

		switch {
		case strings.HasPrefix(lower, "direction "):
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				gb.diag.Direction = parseMermaidDirection(fields[1])
			}
			continue
		case strings.HasPrefix(lower, "note ") || strings.HasPrefix(lower, "style ") || strings.HasPrefix(lower, "cssclass "):
			continue
		case strings.HasPrefix(line, "<<") && strings.Contains(line, ">>"):
			end := strings.Index(line, ">>")
			stereo := strings.TrimSpace(line[:end+2])
			clsName := strings.TrimSpace(line[end+2:])
			if cls := ensureClass(clsName); cls != nil {
				cls.Stereotype = stereo
			}
			continue
		case strings.HasPrefix(lower, "class "):
			rest := strings.TrimSpace(line[len("class "):])
			hasBrace := strings.HasSuffix(rest, "{")
			if hasBrace {
				rest = strings.TrimSpace(rest[:len(rest)-1])
			}
			// Optional inline body: class Foo { +bar }
			if openIdx := strings.IndexByte(rest, '{'); openIdx >= 0 && strings.HasSuffix(rest, "}") {
				clsName := strings.TrimSpace(rest[:openIdx])
				body := strings.TrimSpace(rest[openIdx+1 : len(rest)-1])
				cls := ensureClass(clsName)
				if cls != nil && body != "" {
					for _, m := range strings.Split(body, ";") {
						m = strings.TrimSpace(m)
						if m == "" {
							continue
						}
						if strings.Contains(m, "(") {
							cls.Methods = append(cls.Methods, m)
						} else {
							cls.Fields = append(cls.Fields, m)
						}
					}
				}
				continue
			}
			// Strip optional ["Display"] label
			name := rest
			display := ""
			if bIdx := strings.IndexByte(rest, '['); bIdx > 0 && strings.HasSuffix(rest, "]") {
				name = strings.TrimSpace(rest[:bIdx])
				display = cleanMermaidLabel(rest[bIdx+1 : len(rest)-1])
			}
			cls := ensureClass(name)
			if cls != nil {
				if display != "" {
					cls.Label = display
				}
				if hasBrace {
					activeClass = cls
				}
			}
			continue
		}

		// Try class relationship first (e.g. Animal <|-- Dog : extends)
		if edge, ok := parseClassRelation(line, ensureClass); ok {
			gb.diag.Edges = append(gb.diag.Edges, edge)
			continue
		}

		// Single-line member: ClassName : +method()
		if colon := strings.IndexByte(line, ':'); colon > 0 {
			clsName := strings.TrimSpace(line[:colon])
			member := strings.TrimSpace(line[colon+1:])
			if clsName != "" && !strings.ContainsAny(clsName, " \t") && member != "" {
				if cls := ensureClass(clsName); cls != nil {
					if strings.HasPrefix(member, "<<") && strings.HasSuffix(member, ">>") {
						cls.Stereotype = member
					} else if strings.Contains(member, "(") {
						cls.Methods = append(cls.Methods, member)
					} else {
						cls.Fields = append(cls.Fields, member)
					}
				}
			}
		}
	}

	if len(gb.diag.Nodes) == 0 {
		gb.diag.Error = "No classes or relationships found in class diagram"
	}
	return gb.diag
}

func parseClassRelation(line string, ensureClass func(string) *MermaidNode) (MermaidEdge, bool) {
	type relDef struct {
		tok         string
		line        MermaidEdgeLine
		startMarker MermaidMarker
		endMarker   MermaidMarker
	}
	// Longest operators first!
	rels := []relDef{
		{"<|--", EdgeLineSolid, MarkerHollowTriangle, MarkerNone},
		{"--|>", EdgeLineSolid, MarkerNone, MarkerHollowTriangle},
		{"<|..", EdgeLineDotted, MarkerHollowTriangle, MarkerNone},
		{"..|>", EdgeLineDotted, MarkerNone, MarkerHollowTriangle},
		{"*--", EdgeLineSolid, MarkerFilledDiamond, MarkerNone},
		{"--*", EdgeLineSolid, MarkerNone, MarkerFilledDiamond},
		{"o--", EdgeLineSolid, MarkerHollowDiamond, MarkerNone},
		{"--o", EdgeLineSolid, MarkerNone, MarkerHollowDiamond},
		{"<-->", EdgeLineSolid, MarkerArrow, MarkerArrow},
		{"<..>", EdgeLineDotted, MarkerArrow, MarkerArrow},
		{"-->", EdgeLineSolid, MarkerNone, MarkerArrow},
		{"<--", EdgeLineSolid, MarkerArrow, MarkerNone},
		{"..>", EdgeLineDotted, MarkerNone, MarkerArrow},
		{"<..", EdgeLineDotted, MarkerArrow, MarkerNone},
		{"--", EdgeLineSolid, MarkerNone, MarkerNone},
		{"..", EdgeLineDotted, MarkerNone, MarkerNone},
	}

	// Separate trailing ": label" safely.
	mainPart := line
	label := ""
	if colon := strings.IndexByte(line, ':'); colon >= 0 {
		mainPart = strings.TrimSpace(line[:colon])
		label = cleanMermaidLabel(line[colon+1:])
	}

	for _, rel := range rels {
		idx := strings.Index(mainPart, rel.tok)
		if idx <= 0 {
			continue
		}
		leftRaw := strings.TrimSpace(mainPart[:idx])
		rightRaw := strings.TrimSpace(mainPart[idx+len(rel.tok):])
		fromID, startMult := splitClassEndpoint(leftRaw, true)
		toID, endMult := splitClassEndpoint(rightRaw, false)
		if fromID == "" || toID == "" {
			continue
		}
		fromNode := ensureClass(fromID)
		toNode := ensureClass(toID)
		if fromNode == nil || toNode == nil {
			continue
		}
		return MermaidEdge{
			From:        fromNode.ID,
			To:          toNode.ID,
			Label:       label,
			Line:        rel.line,
			StartMarker: rel.startMarker,
			EndMarker:   rel.endMarker,
			StartMult:   startMult,
			EndMult:     endMult,
		}, true
	}
	return MermaidEdge{}, false
}

func splitClassEndpoint(raw string, multAtEnd bool) (classID, mult string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	// Extract optional quoted multiplicity: Foo "1" or "*" Bar
	if q1 := strings.IndexByte(raw, '"'); q1 >= 0 {
		if q2 := strings.IndexByte(raw[q1+1:], '"'); q2 >= 0 {
			mult = raw[q1+1 : q1+1+q2]
			without := strings.TrimSpace(raw[:q1] + " " + raw[q1+1+q2+1:])
			return without, mult
		}
	}
	fields := strings.Fields(raw)
	if len(fields) == 1 {
		return fields[0], ""
	}
	if multAtEnd {
		return fields[0], strings.Join(fields[1:], " ")
	}
	return fields[len(fields)-1], strings.Join(fields[:len(fields)-1], " ")
}
