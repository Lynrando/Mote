package renderers

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxMathParseDepth = 64

// MathNodeKind enumerates AST node types produced by the pure Go LaTeX parser.
type MathNodeKind uint8

const (
	MathRow MathNodeKind = iota
	MathAtom
	MathFrac
	MathSqrt
	MathScript
	MathBigOp
	MathDelim
	MathMatrix
	MathStyle
	MathAccent
	MathSpace
)

// MathAtomClass follows TeX atom spacing classes.
type MathAtomClass uint8

const (
	AtomOrd MathAtomClass = iota
	AtomOp
	AtomBin
	AtomRel
	AtomOpen
	AtomClose
	AtomPunct
)

// MathFontStyle selects typography styling within math expressions.
type MathFontStyle uint8

const (
	MathStyleDefault MathFontStyle = iota
	MathStyleRoman
	MathStyleBold
	MathStyleItalic
	MathStyleText
	MathStyleBlackboard
	MathStyleCalligraphic
	MathStyleFraktur
	MathStyleMono
	MathStyleSans
)

// MathNode is a node in the parsed LaTeX math AST.
type MathNode struct {
	Kind MathNodeKind

	// MathRow
	Children []*MathNode

	// MathAtom
	Text  string
	Class MathAtomClass
	// IsVar marks ASCII/Greek variables that should render italic in default style.
	IsVar bool

	// MathFrac
	Num      *MathNode
	Den      *MathNode
	NoBar    bool
	ForceDsp bool // \dfrac
	ForceTxt bool // \tfrac

	// MathSqrt
	Index    *MathNode
	Radicand *MathNode

	// MathScript
	Base        *MathNode
	Sub         *MathNode
	Sup         *MathNode
	ForceLimits int8 // 0=auto, +1=\limits, -1=\nolimits

	// MathBigOp
	OpSymbol      string
	OpWord        string // for \lim, \sup, \inf, \max, \min
	LimitsDefault bool

	// MathDelim
	LeftDelim  string
	RightDelim string
	Body       *MathNode

	// MathMatrix
	Env  string
	Rows [][]*MathNode

	// MathStyle
	Style MathFontStyle

	// MathAccent
	Accent string

	// MathSpace
	SpaceEM float32
}

// MathParseResult holds the parsed AST and any non-fatal syntax warnings.
type MathParseResult struct {
	Root     *MathNode
	Warnings []string
}

// ParseMath parses a LaTeX math expression into a MathNode AST.
// Malformed inputs degrade gracefully and never panic.
func ParseMath(latex string) MathParseResult {
	p := &mathParser{
		src: latex,
		pos: 0,
	}
	root := p.parseRow("", 0)
	return MathParseResult{
		Root:     root,
		Warnings: p.warnings,
	}
}

type mathParser struct {
	src      string
	pos      int
	warnings []string
}

func (p *mathParser) warn(msg string) {
	if len(p.warnings) < 16 {
		p.warnings = append(p.warnings, msg)
	}
}

func (p *mathParser) eof() bool {
	return p.pos >= len(p.src)
}

func (p *mathParser) peekByte() byte {
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

func (p *mathParser) skipSpacesAndComments() {
	for p.pos < len(p.src) {
		b := p.src[p.pos]
		if b == ' ' || b == '\t' || b == '\n' || b == '\r' {
			p.pos++
			continue
		}
		if b == '%' {
			for p.pos < len(p.src) && p.src[p.pos] != '\n' {
				p.pos++
			}
			continue
		}
		break
	}
}

func (p *mathParser) readCommand() string {
	if p.pos >= len(p.src) || p.src[p.pos] != '\\' {
		return ""
	}
	p.pos++ // consume '\'
	if p.pos >= len(p.src) {
		return "\\"
	}
	r, sz := utf8.DecodeRuneInString(p.src[p.pos:])
	if !unicode.IsLetter(r) {
		p.pos += sz
		return string(r)
	}
	start := p.pos
	for p.pos < len(p.src) {
		ch := p.src[p.pos]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
			p.pos++
		} else {
			break
		}
	}
	return p.src[start:p.pos]
}

func (p *mathParser) peekCommand() (string, int) {
	saved := p.pos
	cmd := p.readCommand()
	end := p.pos
	p.pos = saved
	return cmd, end
}

func (p *mathParser) parseRow(stopOn string, depth int) *MathNode {
	if depth > maxMathParseDepth {
		p.warn("maximum nesting depth exceeded")
		return &MathNode{Kind: MathRow}
	}
	row := &MathNode{Kind: MathRow}
	for {
		p.skipSpacesAndComments()
		if p.eof() {
			if stopOn == "}" {
				p.warn("unclosed '{'")
			} else if stopOn == "\\right" {
				p.warn("missing \\right delimiter")
			} else if stopOn == "\\end" {
				p.warn("missing \\end environment")
			}
			break
		}
		b := p.peekByte()
		if b == '}' {
			if stopOn == "}" {
				p.pos++
				break
			}
			if stopOn == "cell" || stopOn == "\\end" || stopOn == "\\right" {
				// Stray '}' inside env or \left..\right: consume and warn to avoid infinite loop.
				p.warn("unexpected '}'")
				p.pos++
				continue
			}
			p.warn("stray '}'")
			p.pos++
			continue
		}
		if stopOn == "cell" {
			if b == '&' {
				break
			}
			if b == '\\' {
				cmd, _ := p.peekCommand()
				if cmd == "\\" || cmd == "cr" || cmd == "end" {
					break
				}
			}
		}
		if stopOn == "\\right" && b == '\\' {
			cmd, _ := p.peekCommand()
			if cmd == "right" {
				break
			}
		}
		if stopOn == "\\end" && b == '\\' {
			cmd, _ := p.peekCommand()
			if cmd == "end" {
				break
			}
		}

		// Top-level row break \\ outside matrix environments: keep going cleanly.
		if b == '\\' {
			cmd, end := p.peekCommand()
			if cmd == "\\" || cmd == "cr" {
				if stopOn == "" {
					p.pos = end
					row.Children = append(row.Children, &MathNode{Kind: MathSpace, SpaceEM: 0.75})
					continue
				}
			}
		}

		node := p.parseScriptedAtom(depth)
		if node != nil {
			row.Children = append(row.Children, node)
		}
	}
	return row
}

func (p *mathParser) parseScriptedAtom(depth int) *MathNode {
	base := p.parseAtom(depth)
	if base == nil {
		return nil
	}

	var sub, sup *MathNode
	var forceLimits int8
	var primes strings.Builder

	for {
		p.skipSpacesAndComments()
		if p.eof() {
			break
		}
		b := p.peekByte()
		if b == '\'' {
			p.pos++
			primes.WriteRune('′')
			continue
		}
		if b == '\\' {
			cmd, end := p.peekCommand()
			if cmd == "limits" {
				p.pos = end
				forceLimits = 1
				continue
			}
			if cmd == "nolimits" {
				p.pos = end
				forceLimits = -1
				continue
			}
		}
		if b == '^' {
			p.pos++
			arg := p.parseArg(depth + 1)
			if sup == nil {
				sup = arg
			} else {
				sup = &MathNode{Kind: MathRow, Children: []*MathNode{sup, arg}}
			}
			continue
		}
		if b == '_' {
			p.pos++
			arg := p.parseArg(depth + 1)
			if sub == nil {
				sub = arg
			} else {
				sub = &MathNode{Kind: MathRow, Children: []*MathNode{sub, arg}}
			}
			continue
		}
		break
	}

	if primes.Len() > 0 {
		primeNode := &MathNode{Kind: MathAtom, Text: primes.String(), Class: AtomOrd}
		if sup == nil {
			sup = primeNode
		} else {
			sup = &MathNode{Kind: MathRow, Children: []*MathNode{primeNode, sup}}
		}
	}

	if sub != nil || sup != nil {
		return &MathNode{
			Kind:        MathScript,
			Base:        base,
			Sub:         sub,
			Sup:         sup,
			ForceLimits: forceLimits,
		}
	}
	return base
}

func (p *mathParser) parseArg(depth int) *MathNode {
	p.skipSpacesAndComments()
	if p.eof() {
		p.warn("expected argument")
		return &MathNode{Kind: MathRow}
	}
	if p.peekByte() == '{' {
		p.pos++
		return p.parseRow("}", depth+1)
	}
	atom := p.parseAtom(depth + 1)
	if atom == nil {
		return &MathNode{Kind: MathRow}
	}
	return atom
}

func (p *mathParser) parseBracketOptional(depth int) *MathNode {
	p.skipSpacesAndComments()
	if p.eof() || p.peekByte() != '[' {
		return nil
	}
	p.pos++ // consume '['
	start := p.pos
	nest := 0
	for p.pos < len(p.src) {
		ch := p.src[p.pos]
		if ch == '{' {
			nest++
		} else if ch == '}' && nest > 0 {
			nest--
		} else if ch == ']' && nest == 0 {
			sub := p.src[start:p.pos]
			p.pos++ // consume ']'
			sp := &mathParser{src: sub}
			res := sp.parseRow("", depth+1)
			p.warnings = append(p.warnings, sp.warnings...)
			return res
		}
		p.pos++
	}
	p.warn("unclosed '['")
	sub := p.src[start:]
	sp := &mathParser{src: sub}
	return sp.parseRow("", depth+1)
}

func (p *mathParser) parseRawGroupText() string {
	p.skipSpacesAndComments()
	if p.eof() {
		return ""
	}
	if p.peekByte() != '{' {
		r, sz := utf8.DecodeRuneInString(p.src[p.pos:])
		p.pos += sz
		return string(r)
	}
	p.pos++ // consume '{'
	var b strings.Builder
	nest := 0
	for p.pos < len(p.src) {
		ch := p.src[p.pos]
		if ch == '\\' && p.pos+1 < len(p.src) {
			next := p.src[p.pos+1]
			switch next {
			case '{', '}', '%', '$', '&', '#', '_', ' ':
				b.WriteByte(next)
				p.pos += 2
				continue
			}
		}
		if ch == '{' {
			nest++
			p.pos++
			continue
		}
		if ch == '}' {
			if nest == 0 {
				p.pos++
				return b.String()
			}
			nest--
			p.pos++
			continue
		}
		b.WriteByte(ch)
		p.pos++
	}
	p.warn("unclosed text group")
	return b.String()
}

func (p *mathParser) parseDelimiterToken() string {
	p.skipSpacesAndComments()
	if p.eof() {
		p.warn("missing delimiter")
		return "."
	}
	ch := p.peekByte()
	if ch == '\\' {
		cmd := p.readCommand()
		switch cmd {
		case "{", "lbrace":
			return "{"
		case "}", "rbrace":
			return "}"
		case "|", "Vert", "lVert", "rVert":
			return "‖"
		case "vert", "lvert", "rvert":
			return "|"
		case "langle":
			return "⟨"
		case "rangle":
			return "⟩"
		case "lfloor":
			return "⌊"
		case "rfloor":
			return "⌋"
		case "lceil":
			return "⌈"
		case "rceil":
			return "⌉"
		case "backslash":
			return "\\"
		default:
			if sym, ok := mathSymbolTable[cmd]; ok {
				return sym.text
			}
			return "."
		}
	}
	p.pos++
	switch ch {
	case '(', ')', '[', ']', '|', '/', '.':
		return string(ch)
	case '<':
		return "⟨"
	case '>':
		return "⟩"
	default:
		return string(ch)
	}
}

func (p *mathParser) parseAtom(depth int) *MathNode {
	if depth > maxMathParseDepth {
		p.warn("maximum nesting depth exceeded")
		if !p.eof() {
			_, sz := utf8.DecodeRuneInString(p.src[p.pos:])
			p.pos += sz
		}
		return &MathNode{Kind: MathRow}
	}
	p.skipSpacesAndComments()
	if p.eof() {
		return nil
	}
	ch := p.peekByte()

	// Group { ... }
	if ch == '{' {
		p.pos++
		return p.parseRow("}", depth+1)
	}

	// Bare ^ or _ with no preceding atom: create empty base so script still parses safely.
	if ch == '^' || ch == '_' {
		return &MathNode{Kind: MathAtom, Text: "", Class: AtomOrd}
	}

	// Command \...
	if ch == '\\' {
		cmd := p.readCommand()
		return p.handleCommand(cmd, depth)
	}

	// Special tilde non-breaking space
	if ch == '~' {
		p.pos++
		return &MathNode{Kind: MathSpace, SpaceEM: 0.33}
	}

	// Single character / Unicode rune
	r, sz := utf8.DecodeRuneInString(p.src[p.pos:])
	p.pos += sz
	return classifyRuneAtom(r)
}

func (p *mathParser) handleCommand(cmd string, depth int) *MathNode {
	switch cmd {
	case "frac", "dfrac", "tfrac", "cfrac":
		num := p.parseArg(depth + 1)
		den := p.parseArg(depth + 1)
		return &MathNode{
			Kind:     MathFrac,
			Num:      num,
			Den:      den,
			ForceDsp: cmd == "dfrac" || cmd == "cfrac",
			ForceTxt: cmd == "tfrac",
		}
	case "binom", "dbinom", "tbinom":
		num := p.parseArg(depth + 1)
		den := p.parseArg(depth + 1)
		frac := &MathNode{
			Kind:     MathFrac,
			Num:      num,
			Den:      den,
			NoBar:    true,
			ForceDsp: cmd == "dbinom",
			ForceTxt: cmd == "tbinom",
		}
		return &MathNode{
			Kind:       MathDelim,
			LeftDelim:  "(",
			RightDelim: ")",
			Body:       frac,
		}
	case "sqrt":
		idx := p.parseBracketOptional(depth + 1)
		rad := p.parseArg(depth + 1)
		return &MathNode{
			Kind:     MathSqrt,
			Index:    idx,
			Radicand: rad,
		}
	case "left":
		ld := p.parseDelimiterToken()
		body := p.parseRow("\\right", depth+1)
		rd := "."
		p.skipSpacesAndComments()
		if p.peekByte() == '\\' {
			nc, end := p.peekCommand()
			if nc == "right" {
				p.pos = end
				rd = p.parseDelimiterToken()
			}
		}
		return &MathNode{
			Kind:       MathDelim,
			LeftDelim:  ld,
			RightDelim: rd,
			Body:       body,
		}
	case "right":
		p.warn("unmatched \\right")
		d := p.parseDelimiterToken()
		if d == "." {
			return &MathNode{Kind: MathRow}
		}
		return &MathNode{Kind: MathAtom, Text: d, Class: AtomClose}
	case "middle":
		d := p.parseDelimiterToken()
		return &MathNode{Kind: MathAtom, Text: d, Class: AtomRel}
	case "big", "Big", "bigg", "Bigg",
		"bigl", "Bigl", "biggl", "Biggl",
		"bigr", "Bigr", "biggr", "Biggr",
		"bigm", "Bigm", "biggm", "Biggm":
		d := p.parseDelimiterToken()
		cls := AtomOrd
		if strings.HasSuffix(cmd, "l") {
			cls = AtomOpen
		} else if strings.HasSuffix(cmd, "r") {
			cls = AtomClose
		} else if strings.HasSuffix(cmd, "m") {
			cls = AtomRel
		}
		return &MathNode{Kind: MathAtom, Text: d, Class: cls}
	case "begin":
		env := strings.TrimSpace(p.parseRawGroupText())
		return p.parseEnvironment(env, depth+1)
	case "end":
		_ = p.parseRawGroupText()
		p.warn("unmatched \\end")
		return &MathNode{Kind: MathRow}

	// Text / font style commands
	case "text", "textrm", "mbox", "hbox":
		txt := p.parseRawGroupText()
		return &MathNode{
			Kind:  MathStyle,
			Style: MathStyleText,
			Body:  &MathNode{Kind: MathAtom, Text: txt, Class: AtomOrd},
		}
	case "textbf":
		txt := p.parseRawGroupText()
		return &MathNode{
			Kind:  MathStyle,
			Style: MathStyleBold,
			Body:  &MathNode{Kind: MathAtom, Text: txt, Class: AtomOrd},
		}
	case "textit":
		txt := p.parseRawGroupText()
		return &MathNode{
			Kind:  MathStyle,
			Style: MathStyleItalic,
			Body:  &MathNode{Kind: MathAtom, Text: txt, Class: AtomOrd},
		}
	case "texttt":
		txt := p.parseRawGroupText()
		return &MathNode{
			Kind:  MathStyle,
			Style: MathStyleMono,
			Body:  &MathNode{Kind: MathAtom, Text: txt, Class: AtomOrd},
		}
	case "mathbf", "boldsymbol", "bm":
		return &MathNode{Kind: MathStyle, Style: MathStyleBold, Body: p.parseArg(depth + 1)}
	case "mathrm", "rm":
		return &MathNode{Kind: MathStyle, Style: MathStyleRoman, Body: p.parseArg(depth + 1)}
	case "mathit":
		return &MathNode{Kind: MathStyle, Style: MathStyleItalic, Body: p.parseArg(depth + 1)}
	case "mathbb", "Bbb":
		return &MathNode{Kind: MathStyle, Style: MathStyleBlackboard, Body: p.parseArg(depth + 1)}
	case "mathcal", "mathscr":
		return &MathNode{Kind: MathStyle, Style: MathStyleCalligraphic, Body: p.parseArg(depth + 1)}
	case "mathfrak":
		return &MathNode{Kind: MathStyle, Style: MathStyleFraktur, Body: p.parseArg(depth + 1)}
	case "mathtt":
		return &MathNode{Kind: MathStyle, Style: MathStyleMono, Body: p.parseArg(depth + 1)}
	case "mathsf":
		return &MathNode{Kind: MathStyle, Style: MathStyleSans, Body: p.parseArg(depth + 1)}
	case "operatorname":
		txt := p.parseRawGroupText()
		return &MathNode{Kind: MathAtom, Text: txt, Class: AtomOp}

	// Accents / over-under decorations
	case "hat", "widehat", "bar", "overline", "underline", "vec", "dot", "ddot",
		"tilde", "widetilde", "check", "breve", "acute", "grave",
		"overbrace", "underbrace", "overrightarrow", "overleftarrow":
		body := p.parseArg(depth + 1)
		return &MathNode{Kind: MathAccent, Accent: cmd, Body: body}

	// Color / styling no-op wrappers
	case "color", "textcolor":
		_ = p.parseRawGroupText()
		if cmd == "textcolor" {
			return p.parseArg(depth + 1)
		}
		return &MathNode{Kind: MathRow}
	case "displaystyle", "textstyle", "scriptstyle", "scriptscriptstyle", "hline", "notag", "nonumber":
		return &MathNode{Kind: MathRow}
	case "phantom", "hphantom":
		_ = p.parseArg(depth + 1)
		return &MathNode{Kind: MathSpace, SpaceEM: 0.4}
	case "not":
		next := p.parseAtom(depth + 1)
		if next != nil && next.Kind == MathAtom {
			switch next.Text {
			case "=":
				next.Text = "≠"
				return next
			case "∈":
				next.Text = "∉"
				return next
			case "⊂":
				next.Text = "⊄"
				return next
			case "≡":
				next.Text = "≢"
				return next
			case "≈":
				next.Text = "≉"
				return next
			}
		}
		return next

	// Explicit spaces
	case ",", "thinspace":
		return &MathNode{Kind: MathSpace, SpaceEM: 0.17}
	case ":", ">", "medspace":
		return &MathNode{Kind: MathSpace, SpaceEM: 0.22}
	case ";", "thickspace":
		return &MathNode{Kind: MathSpace, SpaceEM: 0.28}
	case "!":
		return &MathNode{Kind: MathSpace, SpaceEM: -0.14}
	case " ", "enspace":
		return &MathNode{Kind: MathSpace, SpaceEM: 0.35}
	case "quad":
		return &MathNode{Kind: MathSpace, SpaceEM: 1.0}
	case "qquad":
		return &MathNode{Kind: MathSpace, SpaceEM: 2.0}

	// Escaped punctuation
	case "{":
		return &MathNode{Kind: MathAtom, Text: "{", Class: AtomOpen}
	case "}":
		return &MathNode{Kind: MathAtom, Text: "}", Class: AtomClose}
	case "%", "$", "&", "#", "_":
		return &MathNode{Kind: MathAtom, Text: cmd, Class: AtomOrd}
	case "|":
		return &MathNode{Kind: MathAtom, Text: "‖", Class: AtomOrd}
	case "\\":
		return &MathNode{Kind: MathSpace, SpaceEM: 0.5}
	}

	// Big operators
	if bo, ok := mathBigOpTable[cmd]; ok {
		return &MathNode{
			Kind:          MathBigOp,
			OpSymbol:      bo.sym,
			OpWord:        bo.word,
			LimitsDefault: bo.limits,
		}
	}

	// Standard named upright operators (\sin, \cos, \log, ...)
	if opName, ok := mathFuncOpTable[cmd]; ok {
		return &MathNode{
			Kind:  MathAtom,
			Text:  opName,
			Class: AtomOp,
		}
	}

	// Greek letters & math symbols
	if sym, ok := mathSymbolTable[cmd]; ok {
		return &MathNode{
			Kind:  MathAtom,
			Text:  sym.text,
			Class: sym.class,
			IsVar: sym.isVar,
		}
	}

	// Unknown command: degrade gracefully by displaying the command name without panicking.
	p.warn("unknown command \\" + cmd)
	return &MathNode{
		Kind:  MathAtom,
		Text:  "\\" + cmd,
		Class: AtomOrd,
	}
}

func (p *mathParser) parseEnvironment(env string, depth int) *MathNode {
	// Skip optional column specification for array environments, e.g. \begin{array}{cc}
	if env == "array" || env == "tabular" {
		p.skipSpacesAndComments()
		if p.peekByte() == '{' {
			_ = p.parseRawGroupText()
		}
	}

	var rows [][]*MathNode
	var curRow []*MathNode
	for {
		cell := p.parseRow("cell", depth+1)
		curRow = append(curRow, cell)
		p.skipSpacesAndComments()
		if p.eof() {
			p.warn("unclosed environment " + env)
			if len(curRow) > 0 {
				rows = append(rows, curRow)
			}
			break
		}
		ch := p.peekByte()
		if ch == '&' {
			p.pos++
			continue
		}
		if ch == '\\' {
			cmd, end := p.peekCommand()
			if cmd == "\\" || cmd == "cr" {
				p.pos = end
				// Optional vertical spacing like \\[4pt]
				_ = p.parseBracketOptional(depth + 1)
				rows = append(rows, curRow)
				curRow = nil
				continue
			}
			if cmd == "end" {
				p.pos = end
				endEnv := strings.TrimSpace(p.parseRawGroupText())
				if endEnv != env {
					p.warn("mismatched \\end{" + endEnv + "} for \\begin{" + env + "}")
				}
				// Avoid trailing empty row caused by trailing \\ before \end.
				if len(curRow) > 1 || (len(curRow) == 1 && len(curRow[0].Children) > 0) || len(rows) == 0 {
					rows = append(rows, curRow)
				}
				break
			}
		}
		// Safety fallback so we always make forward progress.
		rows = append(rows, curRow)
		break
	}

	return &MathNode{
		Kind: MathMatrix,
		Env:  env,
		Rows: rows,
	}
}

func classifyRuneAtom(r rune) *MathNode {
	switch r {
	case '+':
		return &MathNode{Kind: MathAtom, Text: "+", Class: AtomBin}
	case '-':
		return &MathNode{Kind: MathAtom, Text: "−", Class: AtomBin}
	case '*':
		return &MathNode{Kind: MathAtom, Text: "∗", Class: AtomBin}
	case '=', '<', '>':
		return &MathNode{Kind: MathAtom, Text: string(r), Class: AtomRel}
	case '(', '[':
		return &MathNode{Kind: MathAtom, Text: string(r), Class: AtomOpen}
	case ')', ']':
		return &MathNode{Kind: MathAtom, Text: string(r), Class: AtomClose}
	case ',', ';':
		return &MathNode{Kind: MathAtom, Text: string(r), Class: AtomPunct}
	case ':':
		return &MathNode{Kind: MathAtom, Text: ":", Class: AtomRel}
	case '/':
		return &MathNode{Kind: MathAtom, Text: "/", Class: AtomOrd}
	case '|':
		return &MathNode{Kind: MathAtom, Text: "|", Class: AtomOrd}
	default:
		isVar := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		return &MathNode{Kind: MathAtom, Text: string(r), Class: AtomOrd, IsVar: isVar}
	}
}

type bigOpSpec struct {
	sym    string
	word   string
	limits bool
}

var mathBigOpTable = map[string]bigOpSpec{
	"sum":        {sym: "∑", limits: true},
	"prod":       {sym: "∏", limits: true},
	"coprod":     {sym: "∐", limits: true},
	"int":        {sym: "∫", limits: false},
	"iint":       {sym: "∬", limits: false},
	"iiint":      {sym: "∭", limits: false},
	"oint":       {sym: "∮", limits: false},
	"bigcup":     {sym: "⋃", limits: true},
	"bigcap":     {sym: "⋂", limits: true},
	"bigvee":     {sym: "⋁", limits: true},
	"bigwedge":   {sym: "⋀", limits: true},
	"bigoplus":   {sym: "⨁", limits: true},
	"bigotimes":  {sym: "⨂", limits: true},
	"bigsqcup":   {sym: "⨆", limits: true},
	"biguplus":   {sym: "⨄", limits: true},
	"lim":        {word: "lim", limits: true},
	"limsup":     {word: "lim sup", limits: true},
	"liminf":     {word: "lim inf", limits: true},
	"sup":        {word: "sup", limits: true},
	"inf":        {word: "inf", limits: true},
	"max":        {word: "max", limits: true},
	"min":        {word: "min", limits: true},
	"argmax":     {word: "arg max", limits: true},
	"argmin":     {word: "arg min", limits: true},
	"det":        {word: "det", limits: true},
	"Pr":         {word: "Pr", limits: true},
	"gcd":        {word: "gcd", limits: true},
}

var mathFuncOpTable = map[string]string{
	"sin": "sin", "cos": "cos", "tan": "tan",
	"cot": "cot", "sec": "sec", "csc": "csc",
	"arcsin": "arcsin", "arccos": "arccos", "arctan": "arctan",
	"sinh": "sinh", "cosh": "cosh", "tanh": "tanh", "coth": "coth",
	"log": "log", "ln": "ln", "lg": "lg", "exp": "exp",
	"arg": "arg", "deg": "deg", "dim": "dim", "hom": "hom", "ker": "ker",
	"mod": "mod", "bmod": "mod", "pmod": "mod",
}

type mathSymbolSpec struct {
	text  string
	class MathAtomClass
	isVar bool
}

var mathSymbolTable = map[string]mathSymbolSpec{
	// Lowercase Greek (italic variables by TeX convention)
	"alpha":      {"α", AtomOrd, true},
	"beta":       {"β", AtomOrd, true},
	"gamma":      {"γ", AtomOrd, true},
	"delta":      {"δ", AtomOrd, true},
	"epsilon":    {"ϵ", AtomOrd, true},
	"varepsilon": {"ε", AtomOrd, true},
	"zeta":       {"ζ", AtomOrd, true},
	"eta":        {"η", AtomOrd, true},
	"theta":      {"θ", AtomOrd, true},
	"vartheta":   {"ϑ", AtomOrd, true},
	"iota":       {"ι", AtomOrd, true},
	"kappa":      {"κ", AtomOrd, true},
	"lambda":     {"λ", AtomOrd, true},
	"mu":         {"μ", AtomOrd, true},
	"nu":         {"ν", AtomOrd, true},
	"xi":         {"ξ", AtomOrd, true},
	"omicron":    {"ο", AtomOrd, true},
	"pi":         {"π", AtomOrd, true},
	"varpi":      {"ϖ", AtomOrd, true},
	"rho":        {"ρ", AtomOrd, true},
	"varrho":     {"ϱ", AtomOrd, true},
	"sigma":      {"σ", AtomOrd, true},
	"varsigma":   {"ς", AtomOrd, true},
	"tau":        {"τ", AtomOrd, true},
	"upsilon":    {"υ", AtomOrd, true},
	"phi":        {"ϕ", AtomOrd, true},
	"varphi":     {"φ", AtomOrd, true},
	"chi":        {"χ", AtomOrd, true},
	"psi":        {"ψ", AtomOrd, true},
	"omega":      {"ω", AtomOrd, true},

	// Uppercase Greek (upright by TeX convention)
	"Alpha":   {"Α", AtomOrd, false},
	"Beta":    {"Β", AtomOrd, false},
	"Gamma":   {"Γ", AtomOrd, false},
	"Delta":   {"Δ", AtomOrd, false},
	"Epsilon": {"Ε", AtomOrd, false},
	"Zeta":    {"Ζ", AtomOrd, false},
	"Eta":     {"Η", AtomOrd, false},
	"Theta":   {"Θ", AtomOrd, false},
	"Iota":    {"Ι", AtomOrd, false},
	"Kappa":   {"Κ", AtomOrd, false},
	"Lambda":  {"Λ", AtomOrd, false},
	"Mu":      {"Μ", AtomOrd, false},
	"Nu":      {"Ν", AtomOrd, false},
	"Xi":      {"Ξ", AtomOrd, false},
	"Omicron": {"Ο", AtomOrd, false},
	"Pi":      {"Π", AtomOrd, false},
	"Rho":     {"Ρ", AtomOrd, false},
	"Sigma":   {"Σ", AtomOrd, false},
	"Tau":     {"Τ", AtomOrd, false},
	"Upsilon": {"Υ", AtomOrd, false},
	"Phi":     {"Φ", AtomOrd, false},
	"Chi":     {"Χ", AtomOrd, false},
	"Psi":     {"Ψ", AtomOrd, false},
	"Omega":   {"Ω", AtomOrd, false},

	// Binary operators
	"pm":       {"±", AtomBin, false},
	"mp":       {"∓", AtomBin, false},
	"times":    {"×", AtomBin, false},
	"div":      {"÷", AtomBin, false},
	"cdot":     {"·", AtomBin, false},
	"ast":      {"∗", AtomBin, false},
	"star":     {"⋆", AtomBin, false},
	"circ":     {"∘", AtomBin, false},
	"bullet":   {"•", AtomBin, false},
	"cup":      {"∪", AtomBin, false},
	"cap":      {"∩", AtomBin, false},
	"sqcup":    {"⊔", AtomBin, false},
	"sqcap":    {"⊓", AtomBin, false},
	"vee":      {"∨", AtomBin, false},
	"lor":      {"∨", AtomBin, false},
	"wedge":    {"∧", AtomBin, false},
	"land":     {"∧", AtomBin, false},
	"oplus":    {"⊕", AtomBin, false},
	"ominus":   {"⊖", AtomBin, false},
	"otimes":   {"⊗", AtomBin, false},
	"oslash":   {"⊘", AtomBin, false},
	"odot":     {"⊙", AtomBin, false},
	"setminus": {"∖", AtomBin, false},
	"uplus":    {"⊎", AtomBin, false},
	"triangle": {"△", AtomOrd, false},
	"dagger":   {"†", AtomBin, false},
	"ddagger":  {"‡", AtomBin, false},
	"amalg":    {"⨿", AtomBin, false},
	"wr":       {"≀", AtomBin, false},

	// Relations
	"leq":            {"≤", AtomRel, false},
	"le":             {"≤", AtomRel, false},
	"leqslant":       {"⩽", AtomRel, false},
	"geq":            {"≥", AtomRel, false},
	"ge":             {"≥", AtomRel, false},
	"geqslant":       {"⩾", AtomRel, false},
	"neq":            {"≠", AtomRel, false},
	"ne":             {"≠", AtomRel, false},
	"approx":         {"≈", AtomRel, false},
	"equiv":          {"≡", AtomRel, false},
	"cong":           {"≅", AtomRel, false},
	"sim":            {"∼", AtomRel, false},
	"simeq":          {"≃", AtomRel, false},
	"asymp":          {"≍", AtomRel, false},
	"propto":         {"∝", AtomRel, false},
	"doteq":          {"≐", AtomRel, false},
	"triangleq":      {"≜", AtomRel, false},
	"defeq":          {"≝", AtomRel, false},
	"eqdef":          {"≝", AtomRel, false},
	"coloneq":        {"≔", AtomRel, false},
	"eqcolon":        {"≕", AtomRel, false},
	"indep":          {"⫫", AtomRel, false},
	"independent":    {"⫫", AtomRel, false},
	"lesssim":        {"≲", AtomRel, false},
	"gtrsim":         {"≳", AtomRel, false},
	"nleq":           {"≰", AtomRel, false},
	"ngeq":           {"≱", AtomRel, false},
	"ll":             {"≪", AtomRel, false},
	"gg":             {"≫", AtomRel, false},
	"prec":           {"≺", AtomRel, false},
	"succ":           {"≻", AtomRel, false},
	"preceq":         {"≼", AtomRel, false},
	"succeq":         {"≽", AtomRel, false},
	"in":             {"∈", AtomRel, false},
	"notin":          {"∉", AtomRel, false},
	"ni":             {"∋", AtomRel, false},
	"subset":         {"⊂", AtomRel, false},
	"subseteq":       {"⊆", AtomRel, false},
	"supset":         {"⊃", AtomRel, false},
	"supseteq":       {"⊇", AtomRel, false},
	"nsubseteq":      {"⊈", AtomRel, false},
	"sqsubseteq":     {"⊑", AtomRel, false},
	"sqsupseteq":     {"⊒", AtomRel, false},
	"perp":           {"⊥", AtomRel, false},
	"parallel":       {"∥", AtomRel, false},
	"mid":            {"∣", AtomRel, false},
	"nmid":           {"∤", AtomRel, false},
	"vdash":          {"⊢", AtomRel, false},
	"dashv":          {"⊣", AtomRel, false},
	"models":         {"⊨", AtomRel, false},
	"bowtie":         {"⋈", AtomRel, false},
	"coloneqq":       {"≔", AtomRel, false},
	"eqqcolon":       {"≕", AtomRel, false},
	"to":             {"→", AtomRel, false},
	"rightarrow":     {"→", AtomRel, false},
	"longrightarrow": {"⟶", AtomRel, false},
	"leftarrow":      {"←", AtomRel, false},
	"longleftarrow":  {"⟵", AtomRel, false},
	"gets":           {"←", AtomRel, false},
	"leftrightarrow": {"↔", AtomRel, false},
	"Rightarrow":     {"⇒", AtomRel, false},
	"implies":        {"⟹", AtomRel, false},
	"Leftarrow":      {"⇐", AtomRel, false},
	"Leftrightarrow": {"⇔", AtomRel, false},
	"iff":            {"⟺", AtomRel, false},
	"mapsto":         {"↦", AtomRel, false},
	"longmapsto":     {"⟼", AtomRel, false},
	"uparrow":        {"↑", AtomRel, false},
	"downarrow":      {"↓", AtomRel, false},
	"updownarrow":    {"↕", AtomRel, false},
	"Uparrow":        {"⇑", AtomRel, false},
	"Downarrow":      {"⇓", AtomRel, false},
	"nearrow":        {"↗", AtomRel, false},
	"searrow":        {"↘", AtomRel, false},
	"swarrow":        {"↙", AtomRel, false},
	"nwarrow":        {"↖", AtomRel, false},
	"hookrightarrow": {"↪", AtomRel, false},
	"hookleftarrow":  {"↩", AtomRel, false},
	"rightharpoonup": {"⇀", AtomRel, false},

	// Miscellaneous & calculus symbols
	"infty":      {"∞", AtomOrd, false},
	"partial":    {"∂", AtomOrd, false},
	"nabla":      {"∇", AtomOrd, false},
	"forall":     {"∀", AtomOrd, false},
	"exists":     {"∃", AtomOrd, false},
	"nexists":    {"∄", AtomOrd, false},
	"emptyset":   {"∅", AtomOrd, false},
	"varnothing": {"∅", AtomOrd, false},
	"neg":        {"¬", AtomOrd, false},
	"lnot":       {"¬", AtomOrd, false},
	"top":        {"⊤", AtomOrd, false},
	"bot":        {"⊥", AtomOrd, false},
	"angle":      {"∠", AtomOrd, false},
	"measuredangle": {"∡", AtomOrd, false},
	"degree":     {"°", AtomOrd, false},
	"prime":      {"′", AtomOrd, false},
	"hbar":       {"ℏ", AtomOrd, true},
	"ell":        {"ℓ", AtomOrd, true},
	"wp":         {"℘", AtomOrd, false},
	"Re":         {"ℜ", AtomOrd, false},
	"Im":         {"ℑ", AtomOrd, false},
	"aleph":      {"ℵ", AtomOrd, false},
	"imath":      {"ı", AtomOrd, true},
	"jmath":      {"ȷ", AtomOrd, true},
	"therefore":  {"∴", AtomRel, false},
	"because":    {"∵", AtomRel, false},
	"checkmark":  {"✓", AtomOrd, false},
	"square":     {"□", AtomOrd, false},
	"blacksquare": {"■", AtomOrd, false},
	"qed":        {"∎", AtomOrd, false},
	"diamond":    {"◇", AtomBin, false},
	"clubsuit":   {"♣", AtomOrd, false},
	"diamondsuit": {"♢", AtomOrd, false},
	"heartsuit":  {"♡", AtomOrd, false},
	"spadesuit":  {"♠", AtomOrd, false},
	"flat":       {"♭", AtomOrd, false},
	"natural":    {"♮", AtomOrd, false},
	"sharp":      {"♯", AtomOrd, false},
	"backslash":  {"\\", AtomOrd, false},

	// Dots
	"ldots": {"…", AtomOrd, false},
	"dots":  {"…", AtomOrd, false},
	"cdots": {"⋯", AtomOrd, false},
	"vdots": {"⋮", AtomOrd, false},
	"ddots": {"⋱", AtomOrd, false},

	// Delimiter symbols used standalone
	"langle": {"⟨", AtomOpen, false},
	"rangle": {"⟩", AtomClose, false},
	"lfloor": {"⌊", AtomOpen, false},
	"rfloor": {"⌋", AtomClose, false},
	"lceil":  {"⌈", AtomOpen, false},
	"rceil":  {"⌉", AtomClose, false},
	"vert":   {"|", AtomOrd, false},
	"Vert":   {"‖", AtomOrd, false},
	"lvert":  {"|", AtomOpen, false},
	"rvert":  {"|", AtomClose, false},
	"lVert":  {"‖", AtomOpen, false},
	"rVert":  {"‖", AtomClose, false},
	"lbrace": {"{", AtomOpen, false},
	"rbrace": {"}", AtomClose, false},
}

func mapBlackboardText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case 'C':
			b.WriteRune('ℂ')
		case 'H':
			b.WriteRune('ℍ')
		case 'N':
			b.WriteRune('ℕ')
		case 'P':
			b.WriteRune('ℙ')
		case 'Q':
			b.WriteRune('ℚ')
		case 'R':
			b.WriteRune('ℝ')
		case 'Z':
			b.WriteRune('ℤ')
		default:
			if r >= 'A' && r <= 'Z' {
				b.WriteRune(rune(0x1D538 + (r - 'A')))
			} else if r >= '0' && r <= '9' {
				b.WriteRune(rune(0x1D7D8 + (r - '0')))
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func mapCalligraphicText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case 'B':
			b.WriteRune('ℬ')
		case 'E':
			b.WriteRune('ℰ')
		case 'F':
			b.WriteRune('ℱ')
		case 'H':
			b.WriteRune('ℋ')
		case 'I':
			b.WriteRune('ℐ')
		case 'L':
			b.WriteRune('ℒ')
		case 'M':
			b.WriteRune('ℳ')
		case 'R':
			b.WriteRune('ℛ')
		default:
			// Keep ASCII uppercase rendered in italic serif for guaranteed font availability.
			b.WriteRune(r)
		}
	}
	return b.String()
}
