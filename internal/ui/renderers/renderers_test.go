package renderers

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

// --- 1. LaTeX Math Parser & 2D Layout Unit Tests ---

func TestMathParserAndLayoutComplexFormulas(t *testing.T) {
	cases := []struct {
		name    string
		latex   string
		display bool
	}{
		{
			name:    "quadratic_formula",
			latex:   `x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`,
			display: true,
		},
		{
			name:    "nth_root_and_scripts",
			latex:   `\sqrt[3]{x^{2n}_{i+1} + y'_k}`,
			display: false,
		},
		{
			name:    "sum_and_integral_limits",
			latex:   `\sum_{i=1}^{n} \frac{1}{i^2} = \frac{\pi^2}{6}, \quad \int_{0}^{\infty} e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}`,
			display: true,
		},
		{
			name:    "double_and_contour_integrals_and_bigops",
			latex:   `\iint_D f\,dA + \oint_C \mathbf{E}\cdot d\mathbf{l} + \prod_{k=1}^{m} \left(1 + \frac{1}{k}\right) + \lim_{x \to 0} \frac{\sin x}{x} + \bigcup_{i=1}^k A_i \cap \bigcap_{j=1}^m B_j`,
			display: true,
		},
		{
			name:    "font_styles_and_greek_and_symbols",
			latex:   `\mathbf{F} = \mathrm{d}\vec{p}/\mathrm{d}t, \text{ for } \forall x \in \mathbb{R}, \exists \varepsilon > 0: \alpha + \beta \leq \gamma \neq \delta \approx \Omega \infty \partial \nabla \notin \subset \subseteq \cup \cap \Rightarrow \Leftrightarrow \ldots \cdots \hat{u} \bar{v} \dot{q} \tilde{w} \mathcal{L}(f)`,
			display: true,
		},
		{
			name:    "scaled_delimiters",
			latex:   `\left( \frac{a}{b} \right) + \left[ \frac{c}{d} \right] + \left\{ x \mid x \geq 0 \right\} + \left| \frac{u}{v} \right|`,
			display: true,
		},
		{
			name:    "pmatrix_bmatrix_vmatrix",
			latex:   `\begin{pmatrix} a & b \\ c & d \end{pmatrix} \begin{bmatrix} 1 & 0 \\ 0 & 1 \end{bmatrix} = \begin{vmatrix} \lambda - a & -b \\ -c & \lambda - d \end{vmatrix}`,
			display: true,
		},
		{
			name:    "piecewise_cases",
			latex:   `f(x) = \begin{cases} x^2 & \text{if } x \geq 0 \\ -x & \text{if } x < 0 \end{cases}`,
			display: true,
		},
		{
			name:    "aligned_equations",
			latex:   `\begin{aligned} \nabla \cdot \mathbf{E} &= \frac{\rho}{\varepsilon_0} \\ \nabla \times \mathbf{B} &= \mu_0 \mathbf{J} + \mu_0 \varepsilon_0 \frac{\partial \mathbf{E}}{\partial t} \end{aligned}`,
			display: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			box, parsed := LayoutMath(tc.latex, 18, tc.display)
			if box == nil {
				t.Fatalf("LayoutMath returned nil box")
			}
			if len(parsed.Warnings) > 0 {
				t.Errorf("unexpected parse warnings for valid LaTeX: %v", parsed.Warnings)
			}
			if box.Width <= 0 || box.Ascent <= 0 || box.Height() <= 0 {
				t.Errorf("invalid box dimensions: w=%v asc=%v desc=%v", box.Width, box.Ascent, box.Descent)
			}
			if math.IsNaN(float64(box.Width)) || math.IsInf(float64(box.Width), 0) ||
				math.IsNaN(float64(box.Height())) || math.IsInf(float64(box.Height()), 0) {
				t.Errorf("non-finite box dimensions: %+v", box)
			}
		})
	}
}

func TestMathLayoutGeometryInvariants(t *testing.T) {
	// 1. Fraction numerator sits above baseline, denominator sits below baseline.
	fracBox, _ := LayoutMath(`\frac{a+b}{c+d}`, 18, true)
	if len(fracBox.Children) < 3 {
		t.Fatalf("expected fraction box with num, bar, den; got %d children", len(fracBox.Children))
	}
	numY := fracBox.Children[0].Y
	barY := fracBox.Children[1].Y
	denY := fracBox.Children[2].Y
	if !(numY < barY && barY < denY) {
		t.Errorf("expected numY (%v) < barY (%v) < denY (%v)", numY, barY, denY)
	}

	// 2. Display-mode sum stacks limits vertically -> taller than inline mode.
	_, dAsc, dDesc := MeasureMath(`\sum_{i=1}^{n} i`, 18, true)
	_, iAsc, iDesc := MeasureMath(`\sum_{i=1}^{n} i`, 18, false)
	if dAsc+dDesc <= iAsc+iDesc {
		t.Errorf("expected display sum height (%v) > inline sum height (%v)", dAsc+dDesc, iAsc+iDesc)
	}

	// 3. Matrix has multiple rows vertically ordered and wrapped in scaled delimiters.
	matBox, _ := LayoutMath(`\begin{pmatrix} 1 & 2 \\ 3 & 4 \end{pmatrix}`, 18, true)
	if len(matBox.Children) != 3 {
		t.Fatalf("expected pmatrix wrapped with left delim, body, right delim; got %d", len(matBox.Children))
	}
	if matBox.Children[0].Box.Kind != BoxDelim || matBox.Children[2].Box.Kind != BoxDelim {
		t.Errorf("expected BoxDelim wrappers around pmatrix")
	}
	if matBox.Height() <= 28 {
		t.Errorf("expected 2x2 matrix height > 28, got %v", matBox.Height())
	}

	// 4. All lowercase & uppercase Greek letters resolve to Unicode glyphs without warnings.
	greek := `\alpha\beta\gamma\delta\epsilon\zeta\eta\theta\iota\kappa\lambda\mu\nu\xi\pi\rho\sigma\tau\upsilon\phi\chi\psi\omega\Gamma\Delta\Theta\Lambda\Xi\Pi\Sigma\Upsilon\Phi\Psi\Omega`
	res := ParseMath(greek)
	if len(res.Warnings) != 0 {
		t.Errorf("unexpected Greek parse warnings: %v", res.Warnings)
	}
	if len(res.Root.Children) != 34 {
		t.Errorf("expected 34 Greek atoms, got %d", len(res.Root.Children))
	}
}

func TestMathParserGracefulDegradation(t *testing.T) {
	malformed := []string{
		"",
		"   ",
		`\frac{a}`,
		`\frac`,
		`\sqrt[3`,
		`\left( a + b`,
		`a + b \right)`,
		`\begin{pmatrix} 1 & 2 \\ 3`,
		`\begin{cases} x & y \end{pmatrix}`,
		`\end{matrix}`,
		`{{{unclosed`,
		`}}}stray`,
		`^2 + _i`,
		`\unknowncommand{x}`,
		`\`,
		string(bytes.Repeat([]byte("{"), 120)) + "x" + string(bytes.Repeat([]byte("}"), 120)),
	}

	for i, src := range malformed {
		t.Run(fmt.Sprintf("malformed_%d", i), func(t *testing.T) {
			box, _ := LayoutMath(src, 16, true)
			if box == nil {
				t.Fatalf("nil box for malformed input %q", src)
			}
			if box.Width < 0 || box.Ascent < 0 || box.Descent < 0 {
				t.Errorf("negative dimensions for %q: w=%v asc=%v desc=%v", src, box.Width, box.Ascent, box.Descent)
			}
		})
	}
}

// --- 2. Mermaid Parser & Layout Unit Tests ---

const sampleFlowchart = `
flowchart TD
    A[User Request] --> B(API Gateway)
    B --> C{Authenticated?}
    C -->|Yes| D([Load Workspace])
    C -- No --> E((Reject 401))
    subgraph Storage [Local Storage Layer]
        D -.->|Read| F[(SQLite DB)]
        D ==>|Cache| G[(Blob CAS)]
    end
    F --- G
    D --> H[Render Canvas] --> I([Done])
`

const sampleCyclicFlowchart = `
graph LR
    Start([Init]) --> Check{Ready?}
    Check -->|No| Wait[Backoff]
    Wait --> Check
    Check -->|Yes| Run[Execute]
    Run --> Run
    Run --> End([Complete])
`

const sampleSequence = `
sequenceDiagram
    actor U as User
    participant App as Mote Native
    participant DB as SQLite Store
    U->>+App: Open Note
    Note right of App: Pure Go GPU Frame
    loop Sync Check
        App->>DB: Fetch Note JSON
        DB-->>App: Content + Metadata
    end
    alt Has Math & Mermaid
        App->>App: Layout Vector AST
        Note over App,DB: Cached in ui.Canvas LRU
    else Plain Note
        App->>U: Render Paragraphs
    end
    opt Telemetry Disabled
        App-->>-U: Display Frame (60fps)
    end
`

const sampleState = `
stateDiagram-v2
    [*] --> Idle
    Idle --> Editing : click block
    Editing --> Dirty : keystroke
    Dirty --> Saving : 600ms debounce
    Saving --> Saved : commit ok
    Saving --> Error : io error
    Error --> Dirty : retry edit
    Saved --> Idle : blur
    Saved --> [*]
`

const sampleClass = `
classDiagram
    class Renderer {
        <<service>>
        -mathCache lruCache
        -mermaidCache lruCache
        +RenderInlineMath(c, latex, size, dark)
        +RenderBlockMath(c, latex, maxW, dark)
        +RenderMermaid(c, src, maxW, dark)
    }
    class MathBox {
        +Width float32
        +Ascent float32
        +Descent float32
        +Height() float32
    }
    class MermaidLayout {
        +Width float32
        +Height float32
        +Nodes []MermaidNodeLayout
    }
    class MathMermaidRenderer {
        <<interface>>
        +RenderInlineMath()
        +RenderBlockMath()
        +RenderMermaid()
    }
    MathMermaidRenderer <|.. Renderer : implements
    Renderer *-- MathBox : composes
    Renderer o-- MermaidLayout : caches
    MathBox --> MermaidLayout : shares metrics
`

func assertNoNodeOverlap(t *testing.T, layout *MermaidLayout) {
	t.Helper()
	const eps float32 = 0.5
	for i := 0; i < len(layout.Nodes); i++ {
		a := layout.Nodes[i]
		if a.W <= 0 || a.H <= 0 {
			t.Errorf("node %q has non-positive size: %vx%v", a.Node.ID, a.W, a.H)
		}
		if a.X < 0 || a.Y < 0 || a.X+a.W > layout.Width+1 || a.Y+a.H > layout.Height+1 {
			t.Errorf("node %q (%v,%v,%v,%v) out of diagram bounds (%vx%v)",
				a.Node.ID, a.X, a.Y, a.W, a.H, layout.Width, layout.Height)
		}
		for j := i + 1; j < len(layout.Nodes); j++ {
			b := layout.Nodes[j]
			overlapX := a.X+a.W-eps > b.X && b.X+b.W-eps > a.X
			overlapY := a.Y+a.H-eps > b.Y && b.Y+b.H-eps > a.Y
			if overlapX && overlapY {
				t.Errorf("nodes %q (%v,%v %vx%v) and %q (%v,%v %vx%v) overlap",
					a.Node.ID, a.X, a.Y, a.W, a.H,
					b.Node.ID, b.X, b.Y, b.W, b.H)
			}
		}
	}
}

func TestMermaidFlowchartParseAndLayout(t *testing.T) {
	layout := LayoutMermaid(sampleFlowchart)
	if layout.Diagram.Error != "" {
		t.Fatalf("unexpected parse error: %s", layout.Diagram.Error)
	}
	if layout.Diagram.Kind != MermaidFlowchart {
		t.Fatalf("kind = %v, want Flowchart", layout.Diagram.Kind)
	}
	if len(layout.Nodes) != 9 {
		t.Errorf("expected 9 flowchart nodes, got %d", len(layout.Nodes))
	}
	if len(layout.Subgraphs) != 1 {
		t.Errorf("expected 1 subgraph, got %d", len(layout.Subgraphs))
	}
	if len(layout.Edges) != 9 {
		t.Errorf("expected 9 flowchart edges, got %d", len(layout.Edges))
	}

	wantShapes := map[string]MermaidNodeShape{
		"A": ShapeRect,
		"B": ShapeRound,
		"C": ShapeDiamond,
		"D": ShapeStadium,
		"E": ShapeCircle,
		"F": ShapeCylinder,
		"G": ShapeCylinder,
	}
	for id, want := range wantShapes {
		idx, ok := layout.NodeByID[id]
		if !ok {
			t.Errorf("missing node %q", id)
			continue
		}
		if got := layout.Nodes[idx].Node.Shape; got != want {
			t.Errorf("node %q shape = %v, want %v", id, got, want)
		}
	}

	// Verify subgraph frame encloses its member nodes F and G.
	sg := layout.Subgraphs[0]
	for _, memberID := range []string{"F", "G"} {
		nd := layout.Nodes[layout.NodeByID[memberID]]
		if nd.X < sg.X || nd.Y < sg.Y || nd.X+nd.W > sg.X+sg.W || nd.Y+nd.H > sg.Y+sg.H {
			t.Errorf("subgraph %+v does not enclose member %q %+v", sg, memberID, nd)
		}
	}

	assertNoNodeOverlap(t, layout)
}

func TestMermaidCyclicGraphAndDirections(t *testing.T) {
	layout := LayoutMermaid(sampleCyclicFlowchart)
	if layout.Diagram.Error != "" {
		t.Fatalf("unexpected error: %s", layout.Diagram.Error)
	}
	if layout.Diagram.Direction != DirLR {
		t.Errorf("expected DirLR, got %v", layout.Diagram.Direction)
	}
	foundBack := false
	foundSelf := false
	for _, e := range layout.Edges {
		if e.IsBackEdge {
			foundBack = true
		}
		if e.IsSelfLoop {
			foundSelf = true
		}
	}
	if !foundBack || !foundSelf {
		t.Errorf("expected both back-edge (%v) and self-loop (%v) detected", foundBack, foundSelf)
	}
	assertNoNodeOverlap(t, layout)

	for _, dir := range []string{"RL", "BT"} {
		src := fmt.Sprintf("flowchart %s\nA[One] --> B[Two] --> C[Three]", dir)
		l := LayoutMermaid(src)
		if l.Diagram.Error != "" || len(l.Nodes) != 3 {
			t.Fatalf("direction %s failed: err=%q nodes=%d", dir, l.Diagram.Error, len(l.Nodes))
		}
		assertNoNodeOverlap(t, l)
	}
}

func TestMermaidSequenceStateClassParseAndLayout(t *testing.T) {
	// Sequence
	seq := LayoutMermaid(sampleSequence)
	if seq.Diagram.Error != "" || seq.Diagram.Kind != MermaidSequence {
		t.Fatalf("sequence failed: kind=%v err=%q", seq.Diagram.Kind, seq.Diagram.Error)
	}
	if len(seq.Participants) != 3 {
		t.Errorf("expected 3 participants, got %d", len(seq.Participants))
	}
	if !seq.Participants[0].Participant.IsActor || seq.Participants[0].Participant.Label != "User" {
		t.Errorf("expected first participant to be actor User, got %+v", seq.Participants[0].Participant)
	}
	if len(seq.SeqBlocks) != 3 {
		t.Errorf("expected 3 sequence blocks (loop, alt, opt), got %d", len(seq.SeqBlocks))
	}
	for i := 1; i < len(seq.Participants); i++ {
		if seq.Participants[i].CenterX <= seq.Participants[i-1].CenterX {
			t.Errorf("participants not ordered left-to-right")
		}
	}

	// State
	st := LayoutMermaid(sampleState)
	if st.Diagram.Error != "" || st.Diagram.Kind != MermaidState {
		t.Fatalf("state failed: kind=%v err=%q", st.Diagram.Kind, st.Diagram.Error)
	}
	if _, ok := st.NodeByID["__start__"]; !ok {
		t.Errorf("expected __start__ node for [*]")
	}
	if _, ok := st.NodeByID["__end__"]; !ok {
		t.Errorf("expected __end__ node for [*]")
	}
	assertNoNodeOverlap(t, st)

	// Class
	cls := LayoutMermaid(sampleClass)
	if cls.Diagram.Error != "" || cls.Diagram.Kind != MermaidClass {
		t.Fatalf("class failed: kind=%v err=%q", cls.Diagram.Kind, cls.Diagram.Error)
	}
	if len(cls.Nodes) != 4 || len(cls.Edges) != 4 {
		t.Errorf("expected 4 classes and 4 edges, got %d classes / %d edges", len(cls.Nodes), len(cls.Edges))
	}
	rNode := cls.Nodes[cls.NodeByID["Renderer"]].Node
	if rNode.Stereotype != "<<service>>" || len(rNode.Fields) != 2 || len(rNode.Methods) != 3 {
		t.Errorf("unexpected Renderer class members: stereo=%q fields=%v methods=%v", rNode.Stereotype, rNode.Fields, rNode.Methods)
	}
	assertNoNodeOverlap(t, cls)
}

func TestMermaidInvalidAndEmptyInputs(t *testing.T) {
	badInputs := []string{
		"",
		"   \n%% only a comment\n",
		"notADiagram\nA --> B",
		"flowchart TD\n",
		"sequenceDiagram\n%% empty",
		"stateDiagram-v2\n",
		"classDiagram\n",
	}
	for i, src := range badInputs {
		t.Run(fmt.Sprintf("bad_%d", i), func(t *testing.T) {
			l := LayoutMermaid(src)
			if l.Diagram.Error == "" {
				t.Errorf("expected graceful Error for %q", src)
			}
			if l.Width <= 0 || l.Height <= 0 {
				t.Errorf("expected positive fallback dimensions, got %vx%v", l.Width, l.Height)
			}
		})
	}
}

// --- 3. Headless GPU Visual Rendering + PNG Verification Tests (Light & Dark) ---

func imageLuminanceStats(img *image.RGBA) (meanLum, stdLum float64, uniqueColors int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	n := w * h
	if n == 0 {
		return 0, 0, 0
	}
	var sum, sumSq float64
	seen := make(map[uint32]struct{}, 64)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			lum := 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
			sum += lum
			sumSq += lum * lum
			if len(seen) < 256 {
				key := uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
				seen[key] = struct{}{}
			}
		}
	}
	meanLum = sum / float64(n)
	variance := sumSq/float64(n) - meanLum*meanLum
	if variance < 0 {
		variance = 0
	}
	return meanLum, math.Sqrt(variance), len(seen)
}

func assertValidNonBlankPNG(t *testing.T, label string, img *image.RGBA) (meanLum float64) {
	t.Helper()
	if img == nil {
		t.Fatalf("%s: nil image", label)
	}
	mean, std, unique := imageLuminanceStats(img)
	if std < 1.5 || unique < 4 {
		t.Errorf("%s: rendered image appears blank/flat (meanLum=%.2f, stdLum=%.2f, uniqueColors=%d)", label, mean, std, unique)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("%s: png.Encode failed: %v", label, err)
	}
	raw := buf.Bytes()
	pngMagic := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if len(raw) < len(pngMagic) || !bytes.Equal(raw[:len(pngMagic)], pngMagic) {
		t.Fatalf("%s: encoded bytes lack valid PNG magic header", label)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("%s: png.DecodeConfig failed: %v", label, err)
	}
	if cfg.Width != img.Bounds().Dx() || cfg.Height != img.Bounds().Dy() {
		t.Errorf("%s: PNG size %dx%d != image size %dx%d", label, cfg.Width, cfg.Height, img.Bounds().Dx(), img.Bounds().Dy())
	}
	if dir := os.Getenv("MOTE_DUMP_SNAPSHOTS_DIR"); dir != "" {
		safe := strings.NewReplacer("/", "_", "=", "_", " ", "_").Replace(label) + ".png"
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, safe), raw, 0o644)
	}
	return mean
}

func TestHeadlessRenderMathLightAndDarkPNG(t *testing.T) {
	var _ contracts.MathMermaidRenderer = New()

	formulas := []struct {
		name  string
		latex string
	}{
		{"quadratic", `x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`},
		{"integral_sum", `\int_{-\infty}^{\infty} e^{-x^2}\,dx = \sqrt{\pi}, \quad \sum_{n=1}^{\infty} \frac{1}{n^2} = \frac{\pi^2}{6}`},
		{"matrix_cases", `A = \begin{pmatrix} \alpha & \beta \\ \gamma & \delta \end{pmatrix}, \quad |x| = \begin{cases} x & x \geq 0 \\ -x & x < 0 \end{cases}`},
	}

	for _, f := range formulas {
		t.Run(f.name, func(t *testing.T) {
			var lightLum, darkLum float64
			for _, dark := range []bool{false, true} {
				r := New()
				tt := ui.NewTesterWith(func(c *ui.Context) {
					theme.WithDark(dark, func() {
						ui.Column(c).
							Fill().
							Background(theme.BgBody()).
							Padding(16).
							Gap(12).
							Children(func() {
								r.RenderBlockMath(c, f.latex, 620, dark)
								ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
									ui.Text(c, "Inline:").Font(theme.UIFamily()).FontSize(15).TextColor(theme.Text())
									r.RenderInlineMath(c, `E = mc^2 + \sqrt{\alpha_i}`, 15, dark)
								})
							})
					})
				}, 680, 260, ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				img := tt.Image()
				lum := assertValidNonBlankPNG(t, fmt.Sprintf("math/%s/dark=%v", f.name, dark), img)
				if dark {
					darkLum = lum
				} else {
					lightLum = lum
				}
				// Verify offscreen ui.Canvas cache populated & reused on subsequent frames.
				if r.MathCacheLen() < 2 {
					t.Errorf("expected >= 2 cached math canvases (block+inline), got %d", r.MathCacheLen())
				}
				tt.Frame()
				if r.MathCacheLen() < 2 {
					t.Errorf("cache shrank unexpectedly after frame 2")
				}
			}
			if lightLum <= darkLum+40 {
				t.Errorf("expected Light luminance (%.1f) significantly brighter than Dark luminance (%.1f)", lightLum, darkLum)
			}
		})
	}
}

func TestHeadlessRenderMermaidAll4TypesLightAndDarkPNG(t *testing.T) {
	diagrams := []struct {
		name string
		src  string
		w, h int
	}{
		{"flowchart", sampleFlowchart, 780, 620},
		{"sequence", sampleSequence, 780, 620},
		{"state", sampleState, 780, 620},
		{"class", sampleClass, 780, 620},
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
				lum := assertValidNonBlankPNG(t, fmt.Sprintf("mermaid/%s/dark=%v", d.name, dark), img)
				if dark {
					darkLum = lum
				} else {
					lightLum = lum
				}
				if r.MermaidCacheLen() != 1 {
					t.Errorf("expected 1 cached mermaid canvas, got %d", r.MermaidCacheLen())
				}
				// Re-rendering a second frame must reuse the cached offscreen texture.
				tt.Frame()
				if r.MermaidCacheLen() != 1 {
					t.Errorf("expected 1 cached mermaid canvas after second frame, got %d", r.MermaidCacheLen())
				}
			}
			if lightLum <= darkLum+40 {
				t.Errorf("expected Light luminance (%.1f) significantly brighter than Dark luminance (%.1f)", lightLum, darkLum)
			}
		})
	}
}

func TestMermaidLightboxModalClickAndEscape(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			r := New()
			tt := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(dark, func() {
					ui.Column(c).
						Fill().
						Background(theme.BgBody()).
						Padding(16).
						Children(func() {
							r.RenderMermaid(c, sampleFlowchart, 720, dark)
						})
				})
			}, 960, 700, ui.TesterOptions{
				Dark:        dark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})

			if tt.HasText("Flowchart Preview") {
				t.Fatalf("lightbox modal should not be open initially")
			}

			if tt.HasText("Click to zoom") || tt.HasText("Flowchart") {
				t.Fatalf("mermaid diagram should render without nested Flowchart / Click to zoom chrome, texts=%v", tt.Texts())
			}

			// Click diagram canvas directly to open Mote design.Dialog lightbox.
			if err := tt.Click("Zoom diagram"); err != nil {
				t.Fatalf("failed to click Mermaid diagram canvas: %v", err)
			}
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()

			if !tt.HasText("Flowchart Preview") {
				t.Fatalf("expected lightbox modal title 'Flowchart Preview', texts=%v", tt.Texts())
			}

			// Switch zoom control inside modal to 150% and verify valid render.
			if err := tt.Click("150%"); err != nil {
				t.Fatalf("failed to click 150%% zoom segment: %v", err)
			}
			tt.Frame()
			assertValidNonBlankPNG(t, fmt.Sprintf("mermaid/lightbox_150_dark=%v", dark), tt.Image())

			// Press Escape to close lightbox modal cleanly.
			tt.Key(0, ui.KeyEscape)
			tt.Advance(300 * time.Millisecond)
			tt.Frame()

			if tt.HasText("Flowchart Preview") {
				t.Errorf("expected lightbox modal closed after Escape, texts=%v", tt.Texts())
			}
		})
	}
}

func TestMathLRUCacheEvictionAndZeroDuplicateRedraw(t *testing.T) {
	r := New()
	// Render 140 distinct inline formulas -> LRU cap must bound cache at 128.
	idx := 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			r.RenderInlineMath(c, fmt.Sprintf(`x_{%d} + \alpha`, idx), 15, false)
		})
	}, 240, 80, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	for i := 1; i < 140; i++ {
		idx = i
		tt.Frame()
	}
	if got := r.MathCacheLen(); got != defaultMathCacheCap {
		t.Errorf("MathCacheLen = %d, want capped at %d", got, defaultMathCacheCap)
	}

	// Verify zero duplicate redraw when rendering the exact same formula across multiple frames.
	r2 := New()
	tt2 := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			r2.RenderBlockMath(c, `a^2 + b^2 = c^2`, 400, false)
		})
	}, 440, 140, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt2.Frame()
	tt2.Frame()
	tt2.Frame()

	// Inspect cachedMathLayout layout count directly (zero duplicate re-layout, zero offscreen Canvas).
	r2.mathCache.mu.Lock()
	defer r2.mathCache.mu.Unlock()
	if r2.mathCache.ll.Len() != 1 {
		t.Fatalf("expected 1 entry in mathCache, got %d", r2.mathCache.ll.Len())
	}
	entry := r2.mathCache.ll.Front().Value.(*lruEntry[mathCacheKey, *cachedMathLayout]).val
	if entry.box == nil || entry.layoutCnt != 1 {
		t.Errorf("expected LayoutMath called exactly once across 4 frames, got box=%v layoutCnt=%d", entry.box != nil, entry.layoutCnt)
	}
}

func TestGracefulRenderInvalidInputsNoPanic(t *testing.T) {
	r := New()
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(true, func() {
			ui.Column(c).Fill().Background(theme.BgBody()).Padding(16).Gap(12).Children(func() {
				r.RenderInlineMath(c, "", 14, true)
				r.RenderBlockMath(c, `\frac{broken`, 500, true)
				r.RenderMermaid(c, "invalid mermaid syntax ???", 500, true)
				r.RenderMermaid(c, "", 500, true)
			})
		})
	}, 560, 320, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	assertValidNonBlankPNG(t, "graceful_invalid", tt.Image())
}

func TestDirectVectorMath1xAnd2xTransparentBackgroundAndNoGlyphCorruption(t *testing.T) {
	formulas := []struct {
		name  string
		latex string
	}{
		{"piecewise_cases", `|x| = \begin{cases} x, &\quad x \geq 0 \\ -x, &\quad x < 0 \end{cases}`},
		{"quadratic", `\frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`},
		{"sum_squares", `\sum_{i=1}^{n} x_i^2`},
		{"einstein", `E = mc^2`},
	}

	for _, f := range formulas {
		for _, scale := range []float32{1.0, 2.0} {
			for _, dark := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/scale=%.0fx/dark=%v", f.name, scale, dark), func(t *testing.T) {
					r := New()
					sentinel := ui.Color{R: 236, G: 244, B: 252, A: 255}
					if dark {
						sentinel = ui.Color{R: 20, G: 26, B: 40, A: 255}
					}
					churnIdx := 0

					const logicalW, logicalH = 640, 280
					tt := ui.NewTesterWith(func(c *ui.Context) {
						theme.WithDark(dark, func() {
							ui.Column(c).
								Fill().
								Background(sentinel).
								Padding(16).
								Gap(10).
								Children(func() {
									r.RenderBlockMath(c, f.latex, 600, dark)
									ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
										r.RenderInlineMath(c, f.latex, 15, dark)
										ui.Box(c).Size(120, 28).Draw(func(p *ui.Painter, rect ui.Rect) {
											PaintMath(p, `E = mc^2`, 15, false, rect.X+4, rect.Y+20, theme.Text())
										})
									})
									ui.Spacer(c)
									if churnIdx > 0 {
										ui.Text(c, fmt.Sprintf("Atlas churn frame %d 中文测试程αβγ∑∫√x_%d", churnIdx, churnIdx)).
											Font(theme.UIFamily()).
											FontSize(14).
											TextColor(theme.Text())
									}
								})
						})
					}, logicalW, logicalH, ui.TesterOptions{
						Dark:        dark,
						Preferences: ui.Preferences{ReduceMotion: true},
					})
					if scale != 1.0 {
						tt.SetScale(scale)
						tt.Frame()
					}

					imgBefore := tt.Image()
					wantPxW := int(float32(logicalW) * scale)
					wantPxH := int(float32(logicalH) * scale)
					if imgBefore.Bounds().Dx() != wantPxW || imgBefore.Bounds().Dy() != wantPxH {
						t.Fatalf("expected %dx%d pixel image at %.0fx scale, got %dx%d",
							wantPxW, wantPxH, scale, imgBefore.Bounds().Dx(), imgBefore.Bounds().Dy())
					}
					assertValidNonBlankPNG(t, fmt.Sprintf("direct_math/%s_%.0fx_dark=%v", f.name, scale, dark), imgBefore)

					// Verify 100% transparent background around the centered block formula:
					// Left padding interior of RenderBlockMath (x=24 DIPs, y=24 DIPs) must equal sentinel, NEVER CodeBg!
					sampleX := int(24 * scale)
					sampleY := int(24 * scale)
					gotBg := imgBefore.RGBAAt(sampleX, sampleY)
					if gotBg.R != sentinel.R || gotBg.G != sentinel.G || gotBg.B != sentinel.B {
						t.Fatalf("expected 100%% transparent math background matching sentinel %+v at (%d,%d), got %+v",
							sentinel, sampleX, sampleY, gotBg)
					}

					// Count ink pixels inside the isolated upper math band (above bottom ui.Spacer + churn text).
					mathBandMaxY := int(190 * scale)
					inkBefore := 0
					for y := int(16 * scale); y < mathBandMaxY && y < imgBefore.Bounds().Dy(); y++ {
						for x := int(16 * scale); x < imgBefore.Bounds().Dx()-int(16*scale); x++ {
							px := imgBefore.RGBAAt(x, y)
							if px.R != sentinel.R || px.G != sentinel.G || px.B != sentinel.B {
								inkBefore++
							}
						}
					}
					if inkBefore < int(40*scale*scale) {
						t.Fatalf("expected crisp math ink pixels in math band, got only %d", inkBefore)
					}

					// Churn shared glyph/mask atlas across 25 frames and verify pixel-exact stability in the math band!
					for i := 1; i <= 25; i++ {
						churnIdx = i
						tt.Frame()
					}
					imgAfter := tt.Image()
					mismatches := 0
					for y := int(16 * scale); y < mathBandMaxY && y < imgAfter.Bounds().Dy(); y++ {
						for x := int(16 * scale); x < imgAfter.Bounds().Dx()-int(16*scale); x++ {
							if imgAfter.RGBAAt(x, y) != imgBefore.RGBAAt(x, y) {
								mismatches++
							}
						}
					}
					if mismatches != 0 {
						t.Fatalf("math pixels drifted at %d coordinates across 25 atlas-churn frames; possible glyph corruption",
							mismatches)
					}
				})
			}
		}
	}

	// Standalone empty RenderBlockMath shows "Add a TeX equation" with transparent background.
	rEmpty := New()
	sentinel := ui.Color{R: 245, G: 247, B: 250, A: 255}
	ttEmpty := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Column(c).Fill().Background(sentinel).Padding(12).Children(func() {
				rEmpty.RenderBlockMath(c, "   ", 480, false)
			})
		})
	}, 520, 100, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	if !ttEmpty.HasText("TeX") || !ttEmpty.HasText("Add a TeX equation") {
		t.Fatalf("expected standalone empty RenderBlockMath to display 'TeX' and 'Add a TeX equation', texts=%v", ttEmpty.Texts())
	}
	bgPx := ttEmpty.Image().RGBAAt(20, 20)
	if bgPx.R != sentinel.R || bgPx.G != sentinel.G || bgPx.B != sentinel.B {
		t.Fatalf("expected standalone empty RenderBlockMath to have transparent background %+v, got %+v", sentinel, bgPx)
	}
}

func TestMathParserTriangleqAndProbabilityRelations(t *testing.T) {
	box, res := LayoutMath(`p(x) \triangleq P(X=x) = \prod_{k=1}^{K} P(X_k = x_k)`, 16, true)
	if box == nil || box.Width <= 0 || box.Height() <= 0 {
		t.Fatalf("expected valid layout box for probability equation, got %+v", box)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "triangleq") {
			t.Fatalf("unexpected warning for \\triangleq: %v", res.Warnings)
		}
	}
	var collectGlyphs func(b *MathBox) string
	collectGlyphs = func(b *MathBox) string {
		if b == nil {
			return ""
		}
		var sb strings.Builder
		sb.WriteString(b.Text)
		for _, ch := range b.Children {
			sb.WriteString(collectGlyphs(ch.Box))
		}
		return sb.String()
	}
	got := collectGlyphs(box)
	if !strings.ContainsRune(got, '≜') || !strings.ContainsRune(got, '∏') {
		t.Fatalf("expected rendered glyphs to contain ≜ and ∏, got %q", got)
	}
}

func TestShapedTextCacheReuseAcrossThemesAndBoundedEviction(t *testing.T) {
	font := mermaidLabelFont(13, 500)
	c1 := shapeTextCached("Cache Probe Label", font, 0)
	c2 := shapeTextCached("Cache Probe Label", font, 0)
	if c1.layout == nil || c1.layout != c2.layout {
		t.Fatalf("expected cached *ui.TextLayout pointer reuse across identical lookups")
	}

	// Different font weight produces a distinct layout entry.
	boldFont := mermaidLabelFont(13, 600)
	cBold := shapeTextCached("Cache Probe Label", boldFont, 0)
	if cBold.layout == nil || cBold.layout == c1.layout {
		t.Fatalf("expected distinct *ui.TextLayout for different font weight")
	}

	// Render the same Mermaid diagram in Light and Dark themes: same TextLayout entries are reused.
	r := New()
	dark := false
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(dark, func() {
			r.RenderMermaid(c, sampleFlowchart, 720, dark)
		})
	}, 760, 560, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	_ = tt.Image()
	lenAfterLight := sharedShapedTextCache.Len()
	dark = true
	tt.Frame()
	_ = tt.Image()
	if got := sharedShapedTextCache.Len(); got != lenAfterLight {
		t.Fatalf("expected Light and Dark Mermaid renders to share shaped text cache (light=%d, dark=%d)", lenAfterLight, got)
	}

	// Flood cache past cap and verify strict LRU bound.
	for i := 0; i < defaultShapedTextCacheCap+64; i++ {
		_ = shapeTextCached(fmt.Sprintf("evict-label-%d", i), font, 0)
	}
	if got := sharedShapedTextCache.Len(); got != defaultShapedTextCacheCap {
		t.Fatalf("sharedShapedTextCache.Len() = %d, want capped at %d", got, defaultShapedTextCacheCap)
	}
}

func TestCachedMermaidAndBlockMathPixelParity(t *testing.T) {
	assertCloseImages := func(t *testing.T, label string, a, b *image.RGBA, maxDiff int) {
		t.Helper()
		if a.Bounds() != b.Bounds() {
			t.Fatalf("%s: bounds mismatch %v vs %v", label, a.Bounds(), b.Bounds())
		}
		bad := 0
		first := ""
		for i := range a.Pix {
			d := int(a.Pix[i]) - int(b.Pix[i])
			if d < -maxDiff || d > maxDiff {
				bad++
				if first == "" {
					px := i / 4
					first = fmt.Sprintf("(%d,%d) ch=%d %d!=%d", px%a.Rect.Dx(), px/a.Rect.Dx(), i%4, a.Pix[i], b.Pix[i])
				}
			}
		}
		if bad > 0 {
			t.Errorf("%s: %d channel bytes differed by >%d (first at %s)", label, bad, maxDiff, first)
		}
	}

	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("mermaid_dark=%v", dark), func(t *testing.T) {
			r := New()
			layout := r.LayoutMermaidCached(sampleFlowchart)
			w, h := int(math.Ceil(float64(layout.Width)))+32, int(math.Ceil(float64(layout.Height)))+32
			cachedT := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(dark, func() {
					ui.Column(c).Fill().Background(theme.BgBody()).Padding(16).Children(func() {
						ui.Box(c).Size(layout.Width, layout.Height).Cache().Draw(func(p *ui.Painter, rect ui.Rect) {
							PaintMermaidLayout(p, rect, dark, layout)
						})
					})
				})
			}, w, h, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: true}})
			directT := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(dark, func() {
					ui.Column(c).Fill().Background(theme.BgBody()).Padding(16).Children(func() {
						ui.Box(c).Size(layout.Width, layout.Height).Draw(func(p *ui.Painter, rect ui.Rect) {
							PaintMermaidLayout(p, rect, dark, layout)
						})
					})
				})
			}, w, h, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: true}})
			assertCloseImages(t, "mermaid_frame1", cachedT.Image(), directT.Image(), 2)
			cachedT.Frame()
			directT.Frame()
			assertCloseImages(t, "mermaid_frame2", cachedT.Image(), directT.Image(), 2)
		})

		t.Run(fmt.Sprintf("math_dark=%v", dark), func(t *testing.T) {
			r := New()
			box := r.LayoutMathCached(`x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`, 18, true)
			const padX, padY float32 = 6, 4
			bw := max(1, box.Width+2*padX)
			bh := max(float32(18*1.4), box.Height()+2*padY)
			baseOff := (bh-box.Height())/2 + box.Ascent
			cachedT := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(dark, func() {
					ink := theme.Text()
					ui.Column(c).Fill().Background(theme.BgBody()).Padding(16).Children(func() {
						ui.Box(c).Size(bw, bh).Cache().Draw(func(p *ui.Painter, rect ui.Rect) {
							PaintMathBox(p, box, rect.X+padX, rect.Y+baseOff, ink)
						})
					})
				})
			}, 420, 140, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: true}})
			directT := ui.NewTesterWith(func(c *ui.Context) {
				theme.WithDark(dark, func() {
					ink := theme.Text()
					ui.Column(c).Fill().Background(theme.BgBody()).Padding(16).Children(func() {
						ui.Box(c).Size(bw, bh).Draw(func(p *ui.Painter, rect ui.Rect) {
							PaintMathBox(p, box, rect.X+padX, rect.Y+baseOff, ink)
						})
					})
				})
			}, 420, 140, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: true}})
			// Premultiplied compositing on transparent cached layers can differ by <=2 levels per channel (see mygo cache_test).
			assertCloseImages(t, "math_frame1", cachedT.Image(), directT.Image(), 3)
			cachedT.Frame()
			directT.Frame()
			assertCloseImages(t, "math_frame2", cachedT.Image(), directT.Image(), 3)
		})
	}
}

func BenchmarkMermaidRenderFrame(b *testing.B) {
	r := New()
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(false, func() {
			ui.Column(c).Fill().Background(theme.BgBody()).Padding(16).Gap(12).Children(func() {
				r.RenderMermaid(c, sampleFlowchart, 720, false)
				r.RenderMermaid(c, sampleSequence, 720, false)
			})
		})
	}, 780, 1100, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	_ = tt.Image()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		tt.Frame()
	}
}

func TestStage2BMermaidCalmEmptyStateAndTransparentGlassDarkCanvas(t *testing.T) {
	// 1. Empty Mermaid source renders calm placeholder (never orange syntax error card).
	r := New()
	ttEmpty := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(true, func() {
			ui.Column(c).Fill().Background(ui.RGB(21, 25, 35)).Padding(16).Children(func() {
				r.RenderMermaid(c, "   \n  ", 520, true)
			})
		})
	}, 580, 160, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	if !ttEmpty.HasText("Write diagram code to preview (e.g. flowchart LR; A --> B)") {
		t.Fatalf("expected calm empty Mermaid placeholder text, got %v", ttEmpty.Texts())
	}
	for _, txt := range ttEmpty.Texts() {
		if txt == "Mermaid syntax" || txt == "Empty Mermaid diagram" {
			t.Fatalf("empty Mermaid must not show syntax error card, got %v", ttEmpty.Texts())
		}
	}

	// 2. Populated Mermaid diagram paints directly over transparent host canvas (no opaque #1d1d1d cutout).
	prevSurface := theme.Surface()
	theme.SetSurface(theme.SurfaceGlass)
	defer theme.SetSurface(prevSurface)

	sentinel := ui.RGB(21, 25, 35) // Glass Dark #151923
	rPop := New()
	ttPop := ui.NewTesterWith(func(c *ui.Context) {
		theme.WithDark(true, func() {
			ui.Column(c).Fill().Background(sentinel).Padding(16).Children(func() {
				rPop.RenderMermaid(c, "flowchart LR\nA[Alpha] --> B[Beta]", 520, true)
			})
		})
	}, 580, 220, ui.TesterOptions{
		Dark:        true,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	img := ttPop.Image()
	// Top-left corner inside the rendered diagram box (offset past card padding) must equal sentinel, never #1d1d1d.
	got := img.RGBAAt(22, 22)
	if got.R != sentinel.R || got.G != sentinel.G || got.B != sentinel.B {
		t.Fatalf("expected transparent Mermaid background matching sentinel %+v at (22,22), got %+v", sentinel, got)
	}
	// Unhovered top-right corner where the floating zoom pill sits must also stay clean sentinel at Opacity(0).
	gotCorner := img.RGBAAt(520, 28)
	if gotCorner.R != sentinel.R || gotCorner.G != sentinel.G || gotCorner.B != sentinel.B {
		t.Fatalf("expected hidden hover zoom pill not to paint over sentinel %+v at (520,28), got %+v", sentinel, gotCorner)
	}
}

func TestMermaidLabelFontCrossPlatformFallbacks(t *testing.T) {
	family := mermaidLabelFont(13, 500).Family
	wantOrder := []string{
		"PingFang SC",
		"Segoe UI",
		"Microsoft YaHei UI",
		"Noto Sans CJK SC",
		"sans-serif",
	}
	prevIdx := -1
	for _, name := range wantOrder {
		idx := strings.Index(family, name)
		if idx < 0 {
			t.Fatalf("mermaidLabelFont family %q missing fallback %q", family, name)
		}
		if idx <= prevIdx {
			t.Fatalf("mermaidLabelFont family %q has fallback %q out of order", family, name)
		}
		prevIdx = idx
	}

	w, h, kind, parseErr := MeasureMermaid("flowchart LR\nA[开始节点] --> B[结束节点]")
	if parseErr != "" || kind != MermaidFlowchart || w <= 0 || h <= 0 {
		t.Fatalf("MeasureMermaid CJK failed: w=%.1f h=%.1f kind=%v err=%q", w, h, kind, parseErr)
	}
}

func TestMermaidLiquidGlassPillAndLightboxFallback(t *testing.T) {
	renderScene := func(dark, reduceTransparency bool) (pillImg, lightboxImg *image.RGBA) {
		r := New()
		bg := ui.RGB(72, 162, 245)
		if dark {
			bg = ui.RGB(28, 86, 178)
		}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			theme.WithDark(dark, func() {
				ui.Column(c).
					Fill().
					Background(bg).
					Padding(16).
					Children(func() {
						r.RenderMermaid(c, sampleFlowchart, 720, dark)
					})
			})
		}, 960, 700, ui.TesterOptions{
			Dark: dark,
			Preferences: ui.Preferences{
				ReduceMotion:       true,
				ReduceTransparency: reduceTransparency,
			},
		})
		cardRect, ok := tt.Find("Zoom diagram")
		if !ok {
			t.Fatalf("dark=%v reduce=%v: missing Zoom diagram card", dark, reduceTransparency)
		}
		tt.Move(cardRect.X+cardRect.W/2, cardRect.Y+cardRect.H/2)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		pillImg = tt.Image()
		assertValidNonBlankPNG(t, fmt.Sprintf("mermaid/glass_pill_dark=%v_reduce=%v", dark, reduceTransparency), pillImg)

		if err := tt.Click("Zoom diagram"); err != nil {
			t.Fatalf("dark=%v reduce=%v: click Zoom diagram: %v", dark, reduceTransparency, err)
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if !tt.HasText("Flowchart Preview") {
			t.Fatalf("dark=%v reduce=%v: lightbox did not open, texts=%v", dark, reduceTransparency, tt.Texts())
		}
		lightboxImg = tt.Image()
		assertValidNonBlankPNG(t, fmt.Sprintf("mermaid/glass_lightbox_dark=%v_reduce=%v", dark, reduceTransparency), lightboxImg)
		return pillImg, lightboxImg
	}

	differs := func(a, b *image.RGBA) bool {
		return !bytes.Equal(a.Pix, b.Pix)
	}

	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			pillGlass, lbGlass := renderScene(dark, false)
			pillOpaque, lbOpaque := renderScene(dark, true)
			if !differs(pillGlass, pillOpaque) {
				t.Errorf("dark=%v: expected Liquid Glass zoom pill to differ from ReduceTransparency opaque fallback", dark)
			}
			if !differs(lbGlass, lbOpaque) {
				t.Errorf("dark=%v: expected Liquid Glass lightbox and scrim to differ from ReduceTransparency opaque fallback", dark)
			}
		})
	}
}
