package renderers

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
)

const sampleERDiagram = `
erDiagram
    CUSTOMER { string id PK "primary"
        int age
        varchar(120) email UK "login email"
    }
    ORDER {
        uuid id PK
        string customer_id FK
        decimal(10, 2) total_amount
        timestamp created_at
    }
    LINE-ITEM["Line Item"] {
        int order_id PK, FK "composite"
        int line_num PK
        int quantity
    }
    INVOICE {
        uuid id PK
        uuid order_id FK
    }
    COUPON
    CUSTOMER ||--o{ ORDER : places
    ORDER ||--|{ LINE-ITEM : "contains items"
    ORDER |o..o| INVOICE : "billed via"
    COUPON }o..}| ORDER : applies
`

const sampleMindmap = `
mindmap
  root((Mote Core))
    Editor(Native Block Editor)
      [Rich Markdown]
      {{Pure-Go Math}}
      Mermaid Diagrams
    Storage[Local-First Store]
      ))SQLite & Blob CAS((
      API (v2)
    ::icon(book)
    Design{{Apple Liquid Glass}}
      (Light Theme)
      ((Dark Theme))
    Export))Offline HTML & SVG((
      Standalone Vector Math
       Crisp Diagrams
`

const sampleGantt = `
gantt
    title Mote 2.0 Release Schedule
    dateFormat YYYY-MM-DD
    axisFormat %m-%d
    section Foundation
    Pure-Go Parser       :done, p1, 2026-01-01, 5d
    2D Layout Engine     :done, p2, after p1, 4d
    section Rendering
    GPU Canvas Painter   :active, r1, after p2, 6d
    Critical Path Audit  :crit, r2, 2026-01-12, 2026-01-18
    SVG Offline Export   :r3, after r1, 4d
    section Delivery
    Code Freeze          :milestone, m1, after r2, 0d
    GA Launch            :crit, milestone, m2, 2026-01-22, 0d
`

const samplePie = `
pie showData
    title Rendering Frame Budget (ms)
    "Layout & Shaping" : 42.5
    "Vector GPU Scene" : 31.5
    "SQLite Snapshot" : 16
    "Idle Headroom: 60fps" : 10
`

func assertWellFormedSVG(t *testing.T, label, svgStr string) {
	t.Helper()
	if !strings.HasPrefix(svgStr, "<svg ") || !strings.HasSuffix(svgStr, "</svg>") {
		t.Fatalf("%s: expected <svg ...>...</svg>, got prefix=%q suffix=%q",
			label,
			svgStr[:min(len(svgStr), 40)],
			svgStr[max(0, len(svgStr)-20):],
		)
	}
	if !strings.Contains(svgStr, `xmlns="http://www.w3.org/2000/svg"`) {
		t.Errorf("%s: missing SVG xmlns attribute", label)
	}
	if !strings.Contains(svgStr, `viewBox="0 0 `) {
		t.Errorf("%s: missing viewBox attribute", label)
	}

	dec := xml.NewDecoder(strings.NewReader(svgStr))
	elemCount := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("%s: malformed XML in generated SVG: %v\nSVG:\n%s", label, err, svgStr)
		}
		if _, isStart := tok.(xml.StartElement); isStart {
			elemCount++
		}
	}
	if elemCount < 2 {
		t.Errorf("%s: expected non-empty SVG children elements, got %d start tags", label, elemCount)
	}
}

func assertNoMindmapOverlap(t *testing.T, layout *MermaidLayout) {
	t.Helper()
	const eps float32 = 0.5
	for i := 0; i < len(layout.MindmapNodes); i++ {
		a := layout.MindmapNodes[i]
		if a.W <= 0 || a.H <= 0 {
			t.Errorf("mindmap node %q has non-positive size %vx%v", a.Node.Label, a.W, a.H)
		}
		if a.X < 0 || a.Y < 0 || a.X+a.W > layout.Width+1 || a.Y+a.H > layout.Height+1 {
			t.Errorf("mindmap node %q (%v,%v %vx%v) exceeds layout (%vx%v)",
				a.Node.Label, a.X, a.Y, a.W, a.H, layout.Width, layout.Height)
		}
		for j := i + 1; j < len(layout.MindmapNodes); j++ {
			b := layout.MindmapNodes[j]
			overlapX := a.X+a.W-eps > b.X && b.X+b.W-eps > a.X
			overlapY := a.Y+a.H-eps > b.Y && b.Y+b.H-eps > a.Y
			if overlapX && overlapY {
				t.Errorf("mindmap nodes %q and %q overlap", a.Node.Label, b.Node.Label)
			}
		}
	}
}

func TestMermaidERParseAndLayout(t *testing.T) {
	layout := LayoutMermaid(sampleERDiagram)
	if layout.Diagram.Error != "" {
		t.Fatalf("unexpected ER parse error: %s", layout.Diagram.Error)
	}
	if layout.Diagram.Kind != MermaidER {
		t.Fatalf("kind = %v, want MermaidER", layout.Diagram.Kind)
	}
	if got := layout.Diagram.Kind.Label(); got != "ER Diagram" {
		t.Errorf("Kind.Label() = %q, want 'ER Diagram'", got)
	}
	if len(layout.Nodes) != 5 {
		t.Fatalf("expected 5 ER entities, got %d", len(layout.Nodes))
	}
	if len(layout.Edges) != 4 {
		t.Fatalf("expected 4 ER relationships, got %d", len(layout.Edges))
	}

	// Verify inline first-line attribute & closing-brace attribute on CUSTOMER.
	cust := layout.Nodes[layout.NodeByID["CUSTOMER"]].Node
	if len(cust.ERAttrs) != 3 {
		t.Fatalf("CUSTOMER attrs = %d, want 3: %+v", len(cust.ERAttrs), cust.ERAttrs)
	}
	if cust.ERAttrs[0].Type != "string" || cust.ERAttrs[0].Name != "id" ||
		len(cust.ERAttrs[0].Keys) != 1 || cust.ERAttrs[0].Keys[0] != "PK" ||
		cust.ERAttrs[0].Comment != "primary" {
		t.Errorf("unexpected CUSTOMER.id attr: %+v", cust.ERAttrs[0])
	}
	if cust.ERAttrs[1].Type != "int" || cust.ERAttrs[1].Name != "age" {
		t.Errorf("unexpected CUSTOMER.age attr: %+v", cust.ERAttrs[1])
	}

	// Verify composite PK, FK and entity alias on LINE-ITEM.
	li := layout.Nodes[layout.NodeByID["LINE-ITEM"]].Node
	if li.Label != "Line Item" {
		t.Errorf("LINE-ITEM label = %q, want 'Line Item'", li.Label)
	}
	if len(li.ERAttrs) != 3 || len(li.ERAttrs[0].Keys) != 2 {
		t.Errorf("expected composite PK+FK on LINE-ITEM.order_id, got %+v", li.ERAttrs)
	}

	// Verify parenthesized decimal(10, 2) SQL type stays intact on ORDER.
	ord := layout.Nodes[layout.NodeByID["ORDER"]].Node
	if len(ord.ERAttrs) != 4 || ord.ERAttrs[2].Type != "decimal(10, 2)" {
		t.Errorf("expected decimal(10, 2) type on ORDER, got %+v", ord.ERAttrs)
	}

	// Verify all 4 crow's-foot / circle / tee marker variants and dashed/solid lines.
	e0 := layout.Edges[0].Edge // CUSTOMER ||--o{ ORDER : places
	if e0.StartMarker != MarkerERExactlyOne || e0.EndMarker != MarkerERZeroOrMore || e0.Line != EdgeLineSolid || e0.Label != "places" {
		t.Errorf("unexpected relation 0: %+v", e0)
	}
	e1 := layout.Edges[1].Edge // ORDER ||--|{ LINE-ITEM : "contains items"
	if e1.StartMarker != MarkerERExactlyOne || e1.EndMarker != MarkerEROneOrMore || e1.Label != "contains items" {
		t.Errorf("unexpected relation 1: %+v", e1)
	}
	e2 := layout.Edges[2].Edge // ORDER |o..o| INVOICE : "billed via"
	if e2.StartMarker != MarkerERZeroOrOne || e2.EndMarker != MarkerERZeroOrOne || e2.Line != EdgeLineDotted {
		t.Errorf("unexpected relation 2: %+v", e2)
	}
	e3 := layout.Edges[3].Edge // COUPON }o..}| ORDER : applies
	if e3.StartMarker != MarkerERZeroOrMore || e3.EndMarker != MarkerEROneOrMore || e3.Line != EdgeLineDotted {
		t.Errorf("unexpected relation 3: %+v", e3)
	}

	assertNoNodeOverlap(t, layout)

	// Disconnected multi-table ER schema wraps into multiple ranks instead of one ultra-wide row.
	isoLayout := LayoutMermaid("erDiagram\n T1\n T2\n T3\n T4\n T5\n T6")
	if isoLayout.Diagram.Error != "" || len(isoLayout.Nodes) != 6 {
		t.Fatalf("unexpected isolated ER layout: err=%q nodes=%d", isoLayout.Diagram.Error, len(isoLayout.Nodes))
	}
	assertNoNodeOverlap(t, isoLayout)
}

func TestMermaidMindmapParseAndLayout(t *testing.T) {
	layout := LayoutMermaid(sampleMindmap)
	if layout.Diagram.Error != "" {
		t.Fatalf("unexpected mindmap parse error: %s", layout.Diagram.Error)
	}
	if layout.Diagram.Kind != MermaidMindmap {
		t.Fatalf("kind = %v, want MermaidMindmap", layout.Diagram.Kind)
	}
	if layout.Diagram.MindmapRoot == nil || layout.Diagram.MindmapRoot.Label != "Mote Core" {
		t.Fatalf("unexpected root node: %+v", layout.Diagram.MindmapRoot)
	}
	if layout.Diagram.MindmapRoot.Shape != ShapeCircle {
		t.Errorf("expected root shape ShapeCircle, got %v", layout.Diagram.MindmapRoot.Shape)
	}
	if len(layout.Diagram.MindmapRoot.Children) != 4 {
		t.Fatalf("expected 4 top-level mindmap branches (::icon skipped), got %d", len(layout.Diagram.MindmapRoot.Children))
	}
	if len(layout.MindmapNodes) != 14 {
		t.Errorf("expected 14 total mindmap nodes, got %d", len(layout.MindmapNodes))
	}
	if len(layout.MindmapEdges) != 13 {
		t.Errorf("expected 13 Bezier branch connectors, got %d", len(layout.MindmapEdges))
	}

	// Check balanced left/right wing distribution and shape wrappers.
	hasLeft, hasRight := false, false
	shapesSeen := make(map[MermaidNodeShape]bool)
	foundAPIV2 := false
	for _, nl := range layout.MindmapNodes {
		if nl.Side < 0 {
			hasLeft = true
		} else if nl.Side > 0 {
			hasRight = true
		}
		shapesSeen[nl.Node.Shape] = true
		if nl.Node.Label == "API (v2)" && nl.Node.Shape == ShapePlain {
			foundAPIV2 = true
		}
	}
	if !hasLeft || !hasRight {
		t.Errorf("expected balanced left & right wings, got hasLeft=%v hasRight=%v", hasLeft, hasRight)
	}
	for _, wantShape := range []MermaidNodeShape{ShapeCircle, ShapeRound, ShapeRect, ShapeHexagon, ShapeCloud, ShapePlain} {
		if !shapesSeen[wantShape] {
			t.Errorf("expected mindmap shape %v to be parsed and laid out", wantShape)
		}
	}
	if !foundAPIV2 {
		t.Errorf("expected 'API (v2)' plain label with space before parens to remain intact")
	}

	assertNoMindmapOverlap(t, layout)
}

func TestMermaidGanttParseAndLayout(t *testing.T) {
	layout := LayoutMermaid(sampleGantt)
	if layout.Diagram.Error != "" {
		t.Fatalf("unexpected Gantt parse error: %s", layout.Diagram.Error)
	}
	if layout.Diagram.Kind != MermaidGantt || layout.Gantt == nil {
		t.Fatalf("expected MermaidGantt with non-nil Gantt layout, got kind=%v gantt=%v", layout.Diagram.Kind, layout.Gantt)
	}
	if layout.Gantt.Title != "Mote 2.0 Release Schedule" {
		t.Errorf("Gantt title = %q, want 'Mote 2.0 Release Schedule'", layout.Gantt.Title)
	}
	if len(layout.Gantt.Sections) != 3 {
		t.Errorf("expected 3 Gantt section headers, got %d", len(layout.Gantt.Sections))
	}
	if len(layout.Gantt.Tasks) != 7 {
		t.Fatalf("expected 7 Gantt tasks, got %d", len(layout.Gantt.Tasks))
	}
	if len(layout.Gantt.Ticks) < 3 {
		t.Errorf("expected >= 3 date ticks on top axis, got %d", len(layout.Gantt.Ticks))
	}

	// Verify `after p1` dependency resolution: p2 starts right when p1 ends (2026-01-06).
	p1 := layout.Gantt.Tasks[0]
	p2 := layout.Gantt.Tasks[1]
	if !p2.Task.Start.Equal(p1.Task.End) {
		t.Errorf("expected p2 start (%v) == p1 end (%v)", p2.Task.Start, p1.Task.End)
	}
	if math.Abs(float64(p2.BarX-(p1.BarX+p1.BarW))) > 1.5 {
		t.Errorf("expected p2 bar (%v) aligned with p1 end (%v)", p2.BarX, p1.BarX+p1.BarW)
	}

	// Verify task statuses & milestone diamonds.
	if p1.Task.Status != GanttStatusDone || layout.Gantt.Tasks[2].Task.Status != GanttStatusActive || layout.Gantt.Tasks[3].Task.Status != GanttStatusCrit {
		t.Errorf("unexpected task status sequence")
	}
	m1 := layout.Gantt.Tasks[5]
	m2 := layout.Gantt.Tasks[6]
	if !m1.Task.Milestone || m1.DiamondR <= 0 || !m2.Task.Milestone || !m2.Task.IsCrit {
		t.Errorf("expected m1 & m2 milestones with positive diamond radius, got m1=%+v m2=%+v", m1, m2)
	}
}

func TestMermaidPieParseAndLayout(t *testing.T) {
	layout := LayoutMermaid(samplePie)
	if layout.Diagram.Error != "" {
		t.Fatalf("unexpected Pie parse error: %s", layout.Diagram.Error)
	}
	if layout.Diagram.Kind != MermaidPie || layout.Pie == nil {
		t.Fatalf("expected MermaidPie with non-nil Pie layout")
	}
	if !layout.Diagram.PieShowData {
		t.Errorf("expected PieShowData = true")
	}
	if layout.Pie.Title != "Rendering Frame Budget (ms)" {
		t.Errorf("unexpected pie title: %q", layout.Pie.Title)
	}
	if len(layout.Pie.Slices) != 4 {
		t.Fatalf("expected 4 pie slices, got %d", len(layout.Pie.Slices))
	}
	// Quoted label containing a colon must stay intact.
	if layout.Pie.Slices[3].LegendText != "Idle Headroom: 60fps" {
		t.Errorf("expected colon-bearing quoted label preserved, got %q", layout.Pie.Slices[3].LegendText)
	}
	// showData appends `[value]` after percentage.
	if layout.Pie.Slices[0].ValueText != "42.5% [42.5]" {
		t.Errorf("ValueText = %q, want '42.5%% [42.5]'", layout.Pie.Slices[0].ValueText)
	}

	// Without showData, `[value]` is omitted.
	noDataLayout := LayoutMermaid("pie\n \"A\" : 30\n \"B\" : 70")
	if noDataLayout.Pie == nil || len(noDataLayout.Pie.Slices) != 2 {
		t.Fatalf("unexpected 2-slice pie layout")
	}
	if noDataLayout.Pie.Slices[0].ValueText != "30%" {
		t.Errorf("ValueText without showData = %q, want '30%%'", noDataLayout.Pie.Slices[0].ValueText)
	}

	// Single-slice pie marks FullCircle = true.
	single := LayoutMermaid("pie\n \"Only\" : 100")
	if single.Pie == nil || len(single.Pie.Slices) != 1 || !single.Pie.Slices[0].FullCircle {
		t.Errorf("expected single-slice pie FullCircle = true, got %+v", single.Pie)
	}
}

func TestNewMermaidKindsMalformedAndLiveTypingGraceful(t *testing.T) {
	liveTypingCases := []string{
		"erDiagram",
		"erDiagram\n CUSTOMER {",
		"erDiagram\n CUSTOMER {\n string\n int id PK",
		"erDiagram\n CUSTOMER ||--",
		"mindmap",
		"mindmap\n  ((Unclosed",
		"mindmap\n  Root\n  SiblingAtSameIndent\n        DeepJump",
		"gantt",
		"gantt\n title WIP\n section Alpha",
		"gantt\n section Alpha\n Typing task :active",
		"gantt\n Task A :after unknown_id",
		"pie",
		"pie showData\n title Empty Slices",
		"pie\n \"Zero\" : 0\n \"Neg\" : -5",
		"pie\n \"Valid\" : 10\n \"Typing\" :",
	}

	for i, src := range liveTypingCases {
		t.Run(fmt.Sprintf("live_%d", i), func(t *testing.T) {
			layout := LayoutMermaid(src)
			if layout == nil || layout.Width <= 0 || layout.Height <= 0 {
				t.Fatalf("invalid layout dimensions for %q: %+v", src, layout)
			}
			for _, dark := range []bool{false, true} {
				r := New()
				tt := ui.NewTesterWith(func(c *ui.Context) {
					theme.WithDark(dark, func() {
						ui.Column(c).Fill().Background(theme.BgBody()).Padding(12).Children(func() {
							r.RenderMermaid(c, src, 520, dark)
						})
					})
				}, 560, 260, ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				if img := tt.Image(); img == nil || img.Bounds().Dx() != 560 {
					t.Fatalf("expected valid headless frame for %q dark=%v", src, dark)
				}
			}
		})
	}
}

func TestHeadlessRenderNew4MermaidTypesLightAndDarkPNG(t *testing.T) {
	diagrams := []struct {
		name         string
		src          string
		previewTitle string
		w, h         int
	}{
		{"erDiagram", sampleERDiagram, "ER Diagram Preview", 820, 620},
		{"mindmap", sampleMindmap, "Mindmap Preview", 860, 560},
		{"gantt", sampleGantt, "Gantt Chart Preview", 860, 460},
		{"pie", samplePie, "Pie Chart Preview", 720, 380},
	}

	for _, d := range diagrams {
		t.Run(d.name, func(t *testing.T) {
			var lightLum, darkLum float64
			for _, dark := range []bool{false, true} {
				r := New()
				tt := ui.NewTesterWith(func(c *ui.Context) {
					theme.WithDark(dark, func() {
						ui.Column(c).
							Fill().
							Background(theme.BgBody()).
							Padding(16).
							Children(func() {
								r.RenderMermaid(c, d.src, float32(d.w-32), dark)
							})
					})
				}, d.w, d.h, ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				img := tt.Image()
				lum := assertValidNonBlankPNG(t, fmt.Sprintf("mermaid_extra/%s/dark=%v", d.name, dark), img)
				if dark {
					darkLum = lum
				} else {
					lightLum = lum
				}
				if r.MermaidCacheLen() != 1 {
					t.Errorf("expected 1 cached mermaid layout, got %d", r.MermaidCacheLen())
				}

				// Click diagram to open lightbox preview and verify modal title & Escape dismissal.
				if err := tt.Click("Zoom diagram"); err != nil {
					t.Fatalf("failed to click %s canvas: %v", d.name, err)
				}
				tt.Frame()
				tt.Advance(250 * time.Millisecond)
				tt.Frame()
				if !tt.HasText(d.previewTitle) {
					t.Errorf("expected lightbox title %q, texts=%v", d.previewTitle, tt.Texts())
				}
				tt.Key(0, ui.KeyEscape)
				tt.Advance(250 * time.Millisecond)
				tt.Frame()
			}
			if lightLum <= darkLum+40 {
				t.Errorf("%s: expected Light luminance (%.1f) significantly brighter than Dark (%.1f)", d.name, lightLum, darkLum)
			}
		})
	}
}

func TestRenderMermaidSVGAll8KindsAndEscaping(t *testing.T) {
	allKinds := []struct {
		name   string
		src    string
		expect []string
	}{
		{"flowchart", sampleFlowchart, []string{"User Request", "Authenticated?", "SQLite DB"}},
		{"sequence", sampleSequence, []string{"Mote Native", "Pure Go GPU Frame", "LOOP"}},
		{"state", sampleState, []string{"Editing", "600ms debounce"}},
		{"class", sampleClass, []string{"&lt;&lt;service&gt;&gt;", "MathMermaidRenderer", "implements"}},
		{"er", sampleERDiagram, []string{"CUSTOMER", "Line Item", "PK", "FK", "UK", "places"}},
		{"mindmap", sampleMindmap, []string{"Mote Core", "Apple Liquid Glass", "Offline HTML &amp; SVG"}},
		{"gantt", sampleGantt, []string{"Mote 2.0 Release Schedule", "Pure-Go Parser", "GA Launch"}},
		{"pie", samplePie, []string{"Rendering Frame Budget (ms)", "42.5% [42.5]", "Idle Headroom: 60fps"}},
		{
			"xml_special_chars",
			"flowchart LR\n A[\"R&D <Phase 1> 'Quote'\"] -->|\"x < y & z > 0\"| B(\"Done & Shipped\")",
			[]string{"R&amp;D &lt;Phase 1&gt; &#39;Quote&#39;", "x &lt; y &amp; z &gt; 0", "Done &amp; Shipped"},
		},
	}

	for _, tc := range allKinds {
		t.Run(tc.name, func(t *testing.T) {
			svgLight, okL := RenderMermaidSVG(tc.src, 640, false)
			if !okL || svgLight == "" {
				t.Fatalf("RenderMermaidSVG(%s, light) returned ok=%v", tc.name, okL)
			}
			assertWellFormedSVG(t, tc.name+"/light", svgLight)

			svgDark, okD := RenderMermaidSVG(tc.src, 640, true)
			if !okD || svgDark == "" {
				t.Fatalf("RenderMermaidSVG(%s, dark) returned ok=%v", tc.name, okD)
			}
			assertWellFormedSVG(t, tc.name+"/dark", svgDark)

			if svgLight == svgDark {
				t.Errorf("%s: expected Light and Dark SVGs to use distinct theme colors", tc.name)
			}
			for _, sub := range tc.expect {
				if !strings.Contains(svgLight, sub) {
					t.Errorf("%s: expected SVG to contain %q\nSVG:\n%s", tc.name, sub, svgLight)
				}
			}
		})
	}

	// Verify maxWidth proportional scaling preserves viewBox while clamping width Attribute.
	wideSVG, ok := RenderMermaidSVG(sampleSequence, 320, false)
	if !ok {
		t.Fatal("expected valid sequence SVG")
	}
	if !strings.Contains(wideSVG, `width="320.00"`) {
		t.Errorf("expected width clamped to 320.00 when natural width > 320, got: %s", wideSVG[:140])
	}

	// Empty or invalid inputs return ("", false).
	for _, bad := range []string{"", "   ", "notADiagram ???", "pie\n \"Zero\" : 0"} {
		if got, ok := RenderMermaidSVG(bad, 600, false); ok || got != "" {
			t.Errorf("expected RenderMermaidSVG(%q) = ('', false), got ok=%v len=%d", bad, ok, len(got))
		}
	}
}

func TestRenderMathSVGInlineDisplayAndOfflineEscaping(t *testing.T) {
	equations := []struct {
		name    string
		latex   string
		display bool
	}{
		{"inline_einstein", `E = mc^2`, false},
		{"quadratic_radical", `x = \frac{-b \pm \sqrt[3]{b^2 - 4ac}}{2a}`, true},
		{"sum_integral", `\sum_{i=1}^{n} i^2 + \int_{0}^{\infty} e^{-x}\,dx`, true},
		{"matrix_and_cases", `\begin{pmatrix} a & b \\ c & d \end{pmatrix} = \begin{cases} 1 & x < 0 \\ 2 & x \geq 0 \end{cases}`, true},
		{"accents_and_delims", `\hat{u} + \tilde{w} + \vec{F} + \overline{z} + \overbrace{a+b}^{k} + \left\langle \psi \mid \phi \right\rangle + \left\| v \right\|`, true},
		{"xml_chars_in_math", `a < b \text{ & } c > "d"`, false},
	}

	for _, eq := range equations {
		t.Run(eq.name, func(t *testing.T) {
			svgLight, okL := RenderMathSVG(eq.latex, eq.display, false)
			if !okL || svgLight == "" {
				t.Fatalf("RenderMathSVG(%s, light) failed", eq.name)
			}
			assertWellFormedSVG(t, "math/"+eq.name+"/light", svgLight)

			svgDark, okD := RenderMathSVG(eq.latex, eq.display, true)
			if !okD || svgDark == "" {
				t.Fatalf("RenderMathSVG(%s, dark) failed", eq.name)
			}
			assertWellFormedSVG(t, "math/"+eq.name+"/dark", svgDark)

			if svgLight == svgDark {
				t.Errorf("%s: expected Light and Dark math SVGs to differ in theme ink color", eq.name)
			}
			if eq.display && !strings.Contains(svgLight, "display:block;") {
				t.Errorf("%s: expected display math SVG to carry display:block style", eq.name)
			}
			if !eq.display && !strings.Contains(svgLight, "vertical-align:-") {
				t.Errorf("%s: expected inline math SVG to carry baseline vertical-align offset", eq.name)
			}
		})
	}

	if got, ok := RenderMathSVG("   ", false, false); ok || got != "" {
		t.Errorf("expected empty RenderMathSVG to return ('', false), got (%q, %v)", got, ok)
	}
}

func TestRetina2xAndConcurrentSVGExport(t *testing.T) {
	// 1. Verify crisp 2x Retina headless GPU rendering across all 4 new diagram types in Light and Dark themes.
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"er", sampleERDiagram},
		{"mindmap", sampleMindmap},
		{"gantt", sampleGantt},
		{"pie", samplePie},
	} {
		for _, dark := range []bool{false, true} {
			r := New()
			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(dark, func() {
					ui.Column(c).Fill().Background(theme.BgBody()).Padding(12).Children(func() {
						r.RenderMermaid(c, tc.src, 640, dark)
					})
				})
			}, 680, 420, ui.TesterOptions{
				Dark:        dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.SetScale(2.0)
			tt.Frame()
			img := tt.Image()
			if img.Bounds().Dx() != 1360 || img.Bounds().Dy() != 840 {
				t.Fatalf("expected 1360x840 2x Retina frame, got %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
			}
			assertValidNonBlankPNG(t, fmt.Sprintf("retina2x/%s/dark=%v", tc.name, dark), img)
		}
	}

	// 2. Concurrent SVG export stress test across goroutines.
	sources := []string{
		sampleFlowchart, sampleSequence, sampleState, sampleClass,
		sampleERDiagram, sampleMindmap, sampleGantt, samplePie,
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 16; i++ {
				src := sources[(id+i)%len(sources)]
				dark := (id+i)%2 == 1
				if svg, ok := RenderMermaidSVG(src, 640, dark); !ok || !strings.HasSuffix(svg, "</svg>") {
					t.Errorf("concurrent RenderMermaidSVG failed for idx=%d", (id+i)%len(sources))
				}
				if msvg, ok := RenderMathSVG(`\frac{-b \pm \sqrt{b^2-4ac}}{2a}`, dark, dark); !ok || !strings.HasSuffix(msvg, "</svg>") {
					t.Errorf("concurrent RenderMathSVG failed")
				}
			}
		}(g)
	}
	wg.Wait()
}

