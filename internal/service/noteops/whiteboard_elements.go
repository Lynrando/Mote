package noteops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	// WhiteboardSceneVersion is the canonical SceneJSON schema version.
	WhiteboardSceneVersion = 1
	// WhiteboardRoutingOrthogonal identifies obstacle-aware right-angle connector routing.
	WhiteboardRoutingOrthogonal = "orthogonal"
)

// WhiteboardScene is the top-level SceneJSON v1 document schema shared across backend, CLI, MCP, and Electron Canvas.
type WhiteboardScene struct {
	Version  int                 `json:"version"`
	Viewport WhiteboardViewport  `json:"viewport"`
	Elements []WhiteboardElement `json:"elements"`
}

// ParseWhiteboardScene decodes a SceneJSON v1 payload into a typed WhiteboardScene.
func ParseWhiteboardScene(raw json.RawMessage) WhiteboardScene {
	doc, err := parseWhiteboardSceneDoc(raw)
	if err != nil {
		return WhiteboardScene{
			Version:  WhiteboardSceneVersion,
			Viewport: WhiteboardViewport{Zoom: 1},
		}
	}
	return WhiteboardScene{
		Version:  doc.Version,
		Viewport: doc.Viewport,
		Elements: doc.Elements,
	}
}

// RenderWhiteboardSceneSVG renders a WhiteboardScene into a standalone XSS-safe vector SVG.
func RenderWhiteboardSceneSVG(scene WhiteboardScene, dark bool) string {
	doc := parsedSceneDoc{
		Version:  scene.Version,
		Viewport: scene.Viewport,
		Elements: scene.Elements,
	}
	return renderWhiteboardSceneSVG(doc, dark, 32, true, nil)
}

// WhiteboardPoint represents a 2D coordinate in canvas world space.
type WhiteboardPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// WhiteboardViewport describes camera pan offset and zoom scale.
type WhiteboardViewport struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

// WhiteboardArrowBinding links a connector endpoint to a bindable element anchor.
type WhiteboardArrowBinding struct {
	ElementID string `json:"elementId"`
	Anchor    string `json:"anchor"` // top | right | bottom | left | center
}

// WhiteboardPenPoint represents a freehand sample [x, y] or [x, y, pressure] relative to (x, y).
type WhiteboardPenPoint struct {
	X           float64
	Y           float64
	Pressure    float64
	HasPressure bool
}

func (p WhiteboardPenPoint) MarshalJSON() ([]byte, error) {
	x := math.Round(p.X*100) / 100
	y := math.Round(p.Y*100) / 100
	if p.HasPressure {
		pr := math.Round(wbClampFloat(p.Pressure, 0, 1)*1000) / 1000
		return json.Marshal([3]float64{x, y, pr})
	}
	return json.Marshal([2]float64{x, y})
}

func (p *WhiteboardPenPoint) UnmarshalJSON(data []byte) error {
	var nums []float64
	if err := json.Unmarshal(data, &nums); err != nil {
		return err
	}
	if len(nums) < 2 {
		return fmt.Errorf("pen point requires at least 2 coordinates")
	}
	p.X = wbFiniteOr(nums[0], 0)
	p.Y = wbFiniteOr(nums[1], 0)
	if len(nums) >= 3 && !math.IsNaN(nums[2]) && !math.IsInf(nums[2], 0) {
		p.Pressure = wbClampFloat(nums[2], 0, 1)
		p.HasPressure = true
	} else {
		p.Pressure = 0.5
		p.HasPressure = false
	}
	return nil
}

// WhiteboardElement represents a structured SceneJSON v1 whiteboard element.
// Its serialized SceneJSON payload conforms 100% to internal/ui/whiteboard/scene.go.
type WhiteboardElement struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"`
	X           float64  `json:"x"`
	Y           float64  `json:"y"`
	Width       float64  `json:"width"`
	Height      float64  `json:"height"`
	StrokeColor string   `json:"strokeColor"`
	FillColor   string   `json:"fillColor"`
	StrokeWidth float64  `json:"strokeWidth"`
	StrokeStyle string   `json:"strokeStyle"`
	Opacity     float64  `json:"opacity"`
	FontSize    *float64 `json:"fontSize,omitempty"`
	Locked      bool     `json:"locked,omitempty"`
	ZIndex      int      `json:"zIndex"`

	// Shape & text fields (rect, ellipse, diamond, sticky, text)
	CornerRadius *float64 `json:"cornerRadius,omitempty"`
	Text         string   `json:"text,omitempty"`
	Tone         string   `json:"tone,omitempty"`

	// Frame & NoteCard title
	Title string `json:"title,omitempty"`

	// Pen stroke points (relative to x, y)
	Points []WhiteboardPenPoint `json:"points,omitempty"`

	// Connector fields (arrow, line)
	StartPoint     *WhiteboardPoint        `json:"startPoint,omitempty"`
	EndPoint       *WhiteboardPoint        `json:"endPoint,omitempty"`
	StartBinding   *WhiteboardArrowBinding `json:"startBinding,omitempty"`
	EndBinding     *WhiteboardArrowBinding `json:"endBinding,omitempty"`
	Routing        string                  `json:"routing,omitempty"`
	Label          string                  `json:"label,omitempty"`
	StartArrowhead string                  `json:"startArrowhead,omitempty"`
	EndArrowhead   string                  `json:"endArrowhead,omitempty"`

	// Image fields
	SHA256        string `json:"sha256,omitempty"`
	Alt           string `json:"alt,omitempty"`
	NaturalWidth  *int   `json:"naturalWidth,omitempty"`
	NaturalHeight *int   `json:"naturalHeight,omitempty"`

	// NoteCard fields
	NoteID      string `json:"noteId,omitempty"`
	FolderPath  string `json:"folderPath,omitempty"`
	Excerpt     string `json:"excerpt,omitempty"`
	DisplayMode string `json:"displayMode,omitempty"`

	extra map[string]json.RawMessage
}

// WhiteboardElementsResult is returned by ListWhiteboardElements.
type WhiteboardElementsResult struct {
	WhiteboardID    string              `json:"whiteboard_id"`
	Title           string              `json:"title"`
	Viewport        WhiteboardViewport  `json:"viewport"`
	ElementCount    int                 `json:"element_count"`
	AttachedNoteIDs []string            `json:"attached_note_ids"`
	Elements        []WhiteboardElement `json:"elements"`
}

// WhiteboardElementMutationResult is returned when adding, updating, or connecting elements.
type WhiteboardElementMutationResult struct {
	Element    WhiteboardElement       `json:"element"`
	Whiteboard model.WhiteboardSummary `json:"whiteboard"`
}

// DeleteWhiteboardElementResult is returned by DeleteWhiteboardElement.
type DeleteWhiteboardElementResult struct {
	Deleted    bool                    `json:"deleted"`
	ElementID  string                  `json:"element_id"`
	Whiteboard model.WhiteboardSummary `json:"whiteboard"`
}

// AddWhiteboardElementInput configures adding a structured element to a whiteboard without raw JSON.
type AddWhiteboardElementInput struct {
	ID             string           `json:"id,omitempty"`
	Type           string           `json:"type"`
	X              *float64         `json:"x,omitempty"`
	Y              *float64         `json:"y,omitempty"`
	Width          *float64         `json:"width,omitempty"`
	Height         *float64         `json:"height,omitempty"`
	Text           *string          `json:"text,omitempty"`
	Title          *string          `json:"title,omitempty"`
	Label          *string          `json:"label,omitempty"`
	StrokeColor    string           `json:"stroke_color,omitempty"`
	FillColor      string           `json:"fill_color,omitempty"`
	StrokeWidth    *float64         `json:"stroke_width,omitempty"`
	StrokeStyle    string           `json:"stroke_style,omitempty"` // solid | dashed
	Opacity        *float64         `json:"opacity,omitempty"`
	FontSize       *float64         `json:"font_size,omitempty"`
	CornerRadius   *float64         `json:"corner_radius,omitempty"`
	StickyTone     string           `json:"sticky_tone,omitempty"` // sun | mint | sky | rose | sand
	Tone           string           `json:"tone,omitempty"`
	NoteID         string           `json:"note_id,omitempty"`
	DisplayMode    string           `json:"display_mode,omitempty"` // compact | expanded
	Routing        string           `json:"routing,omitempty"`      // straight | curved | orthogonal
	StartPoint     *WhiteboardPoint `json:"start_point,omitempty"`
	EndPoint       *WhiteboardPoint `json:"end_point,omitempty"`
	StartArrowhead string           `json:"start_arrowhead,omitempty"` // none | arrow
	EndArrowhead   string           `json:"end_arrowhead,omitempty"`   // none | arrow
	Points         [][]float64      `json:"points,omitempty"`
	SHA256         string           `json:"sha256,omitempty"`
	Alt            string           `json:"alt,omitempty"`
	Locked         bool             `json:"locked,omitempty"`
	ZIndex         *int             `json:"z_index,omitempty"`
}

// UpdateWhiteboardElementInput defines a partial patch for an existing whiteboard element.
type UpdateWhiteboardElementInput struct {
	X              *float64         `json:"x,omitempty"`
	Y              *float64         `json:"y,omitempty"`
	Width          *float64         `json:"width,omitempty"`
	Height         *float64         `json:"height,omitempty"`
	Text           *string          `json:"text,omitempty"`
	Title          *string          `json:"title,omitempty"`
	Label          *string          `json:"label,omitempty"`
	StrokeColor    *string          `json:"stroke_color,omitempty"`
	FillColor      *string          `json:"fill_color,omitempty"`
	StrokeWidth    *float64         `json:"stroke_width,omitempty"`
	StrokeStyle    *string          `json:"stroke_style,omitempty"` // solid | dashed
	Opacity        *float64         `json:"opacity,omitempty"`
	FontSize       *float64         `json:"font_size,omitempty"`
	CornerRadius   *float64         `json:"corner_radius,omitempty"`
	StickyTone     *string          `json:"sticky_tone,omitempty"` // sun | mint | sky | rose | sand
	Tone           *string          `json:"tone,omitempty"`
	DisplayMode    *string          `json:"display_mode,omitempty"` // compact | expanded
	Routing        *string          `json:"routing,omitempty"`      // straight | curved | orthogonal
	StartPoint     *WhiteboardPoint `json:"start_point,omitempty"`
	EndPoint       *WhiteboardPoint `json:"end_point,omitempty"`
	StartArrowhead *string          `json:"start_arrowhead,omitempty"`
	EndArrowhead   *string          `json:"end_arrowhead,omitempty"`
	Locked         *bool            `json:"locked,omitempty"`
	ZIndex         *int             `json:"z_index,omitempty"`
}

// ConnectWhiteboardElementsInput configures creating a magnetically bound arrow or line between two elements.
type ConnectWhiteboardElementsInput struct {
	ID             string   `json:"id,omitempty"`
	Type           string   `json:"type,omitempty"` // arrow (default) | line
	FromElementID  string   `json:"from_element_id"`
	ToElementID    string   `json:"to_element_id"`
	FromAnchor     string   `json:"from_anchor,omitempty"` // top | right | bottom | left | center (auto if empty)
	ToAnchor       string   `json:"to_anchor,omitempty"`   // top | right | bottom | left | center (auto if empty)
	Label          string   `json:"label,omitempty"`
	Text           string   `json:"text,omitempty"`
	Routing        string   `json:"routing,omitempty"`      // straight (default) | curved | orthogonal
	StrokeStyle    string   `json:"stroke_style,omitempty"` // solid (default) | dashed
	StrokeColor    string   `json:"stroke_color,omitempty"`
	StrokeWidth    *float64 `json:"stroke_width,omitempty"`
	StartArrowhead string   `json:"start_arrowhead,omitempty"` // none | arrow
	EndArrowhead   string   `json:"end_arrowhead,omitempty"`   // none | arrow
}

type parsedSceneDoc struct {
	Version  int
	Viewport WhiteboardViewport
	Elements []WhiteboardElement
	Extra    map[string]json.RawMessage
}

var wbKnownSceneKeys = map[string]struct{}{
	"version":  {},
	"viewport": {},
	"elements": {},
}

var wbKnownElementKeys = map[string]struct{}{
	"id":             {},
	"type":           {},
	"x":              {},
	"y":              {},
	"width":          {},
	"height":         {},
	"strokeColor":    {},
	"fillColor":      {},
	"strokeWidth":    {},
	"strokeStyle":    {},
	"opacity":        {},
	"fontSize":       {},
	"locked":         {},
	"cornerRadius":   {},
	"text":           {},
	"tone":           {},
	"title":          {},
	"points":         {},
	"startPoint":     {},
	"endPoint":       {},
	"startBinding":   {},
	"endBinding":     {},
	"routing":        {},
	"curve":          {},
	"label":          {},
	"startArrowhead": {},
	"endArrowhead":   {},
	"startArrow":     {},
	"endArrow":       {},
	"sha256":         {},
	"alt":            {},
	"naturalWidth":   {},
	"naturalHeight":  {},
	"noteId":         {},
	"folderPath":     {},
	"excerpt":        {},
	"displayMode":    {},
}

// ExportWhiteboardSVG renders a clean standalone vector SVG of the whiteboard's SceneJSON v1 elements.
// ExportWhiteboardSVG renders a standalone SVG document (light theme) for the given whiteboard.
func (s *Service) ExportWhiteboardSVG(ctx context.Context, boardRef string) (string, error) {
	return s.ExportWhiteboardSVGWithTheme(ctx, boardRef, false)
}

// ExportWhiteboardSVGWithTheme renders a standalone SVG document in light or dark theme for the given whiteboard.
func (s *Service) ExportWhiteboardSVGWithTheme(ctx context.Context, boardRef string, dark bool) (string, error) {
	wb, err := s.resolveWhiteboardRef(ctx, boardRef)
	if err != nil {
		return "", err
	}
	doc, err := parseWhiteboardSceneDoc(wb.SceneJSON)
	if err != nil {
		return "", err
	}
	notesByID := s.loadNotesSummaryMap(ctx)
	return renderWhiteboardSceneSVG(doc, dark, 32, true, notesByID), nil
}

// ListWhiteboardElements returns the parsed structured elements, viewport, and summary counts of a whiteboard.
func (s *Service) ListWhiteboardElements(ctx context.Context, boardRef string) (*WhiteboardElementsResult, error) {
	wb, err := s.resolveWhiteboardRef(ctx, boardRef)
	if err != nil {
		return nil, err
	}
	doc, err := parseWhiteboardSceneDoc(wb.SceneJSON)
	if err != nil {
		return nil, err
	}
	recomputeZIndices(doc.Elements)
	attached := wb.AttachedNoteIDs
	if attached == nil {
		attached = model.ExtractWhiteboardAttachedNoteIDs(wb.SceneJSON)
	}
	return &WhiteboardElementsResult{
		WhiteboardID:    wb.ID,
		Title:           wb.Title,
		Viewport:        doc.Viewport,
		ElementCount:    len(doc.Elements),
		AttachedNoteIDs: attached,
		Elements:        doc.Elements,
	}, nil
}

// AddWhiteboardElement adds a structured element (rect, ellipse, diamond, frame, sticky, text,
// line, arrow, pen, image, or noteCard) with sensible defaults and automatic non-overlapping placement.
func (s *Service) AddWhiteboardElement(ctx context.Context, boardRef string, in AddWhiteboardElementInput) (*WhiteboardElementMutationResult, error) {
	existing, err := s.resolveWhiteboardRef(ctx, boardRef)
	if err != nil {
		return nil, err
	}
	elType, err := normalizeElementTypeInput(in.Type)
	if err != nil {
		return nil, err
	}

	doc, err := parseWhiteboardSceneDoc(existing.SceneJSON)
	if err != nil {
		return nil, err
	}

	elemID := strings.TrimSpace(in.ID)
	if elemID == "" {
		elemID = newWhiteboardElementID(elType)
	} else {
		for _, cur := range doc.Elements {
			if cur.ID == elemID {
				return nil, &BadRequestError{
					Code:    "duplicate_element_id",
					Message: fmt.Sprintf("element id %q already exists on whiteboard", elemID),
				}
			}
		}
	}

	strokeStyle, err := validateStrokeStyleInput(in.StrokeStyle)
	if err != nil {
		return nil, err
	}
	strokeColor := normalizeStrokeColorToken(in.StrokeColor)
	fillColor := normalizeFillColorToken(elType, in.FillColor)

	strokeWidth := 2.0
	if elType == "noteCard" {
		strokeWidth = 1.0
	}
	if in.StrokeWidth != nil {
		if math.IsNaN(*in.StrokeWidth) || math.IsInf(*in.StrokeWidth, 0) || *in.StrokeWidth <= 0 {
			return nil, &BadRequestError{Code: "invalid_stroke_width", Message: "stroke_width must be > 0"}
		}
		strokeWidth = *in.StrokeWidth
	}

	opacity := 1.0
	if in.Opacity != nil {
		if math.IsNaN(*in.Opacity) || math.IsInf(*in.Opacity, 0) {
			return nil, &BadRequestError{Code: "invalid_opacity", Message: "opacity must be a finite number"}
		}
		opacity = wbClampFloat(*in.Opacity, 0.05, 1.0)
	}

	var fontSize *float64
	if in.FontSize != nil {
		if math.IsNaN(*in.FontSize) || math.IsInf(*in.FontSize, 0) || *in.FontSize <= 0 {
			return nil, &BadRequestError{Code: "invalid_font_size", Message: "font_size must be > 0"}
		}
		fs := *in.FontSize
		fontSize = &fs
	}

	defW, defH := defaultElementDimensions(elType, in.DisplayMode)
	w := defW
	h := defH
	if in.Width != nil {
		if math.IsNaN(*in.Width) || math.IsInf(*in.Width, 0) || *in.Width < 1 {
			return nil, &BadRequestError{Code: "invalid_dimensions", Message: "width must be >= 1"}
		}
		w = *in.Width
	}
	if in.Height != nil {
		if math.IsNaN(*in.Height) || math.IsInf(*in.Height, 0) || *in.Height < 1 {
			return nil, &BadRequestError{Code: "invalid_dimensions", Message: "height must be >= 1"}
		}
		h = *in.Height
	}

	rawElemsForPlacement := marshalElementsSliceForPlacement(doc.Elements)
	x, y := computeNoteCardPosition(rawElemsForPlacement, w, h, in.X, in.Y)

	el := WhiteboardElement{
		ID:          elemID,
		Type:        elType,
		X:           x,
		Y:           y,
		Width:       w,
		Height:      h,
		StrokeColor: strokeColor,
		FillColor:   fillColor,
		StrokeWidth: strokeWidth,
		StrokeStyle: strokeStyle,
		Opacity:     opacity,
		FontSize:    fontSize,
		Locked:      in.Locked,
	}

	switch elType {
	case "rect":
		cr := 12.0
		if in.CornerRadius != nil {
			if math.IsNaN(*in.CornerRadius) || math.IsInf(*in.CornerRadius, 0) || *in.CornerRadius < 0 {
				return nil, &BadRequestError{Code: "invalid_corner_radius", Message: "corner_radius must be >= 0"}
			}
			cr = *in.CornerRadius
		}
		el.CornerRadius = &cr
		if in.Text != nil {
			el.Text = *in.Text
		}
	case "ellipse", "diamond", "text":
		if in.Text != nil {
			el.Text = *in.Text
		}
	case "frame":
		title := "Frame"
		if in.Title != nil && strings.TrimSpace(*in.Title) != "" {
			title = strings.TrimSpace(*in.Title)
		} else if in.Text != nil && strings.TrimSpace(*in.Text) != "" {
			title = strings.TrimSpace(*in.Text)
		}
		el.Title = title
	case "sticky":
		rawTone := strings.TrimSpace(in.StickyTone)
		if rawTone == "" {
			rawTone = strings.TrimSpace(in.Tone)
		}
		tone, err := validateStickyToneInput(rawTone)
		if err != nil {
			return nil, err
		}
		el.Tone = tone
		if in.Text != nil {
			el.Text = *in.Text
		}
	case "pen":
		pts := make([]WhiteboardPenPoint, 0, len(in.Points))
		for _, rawPt := range in.Points {
			if len(rawPt) < 2 {
				return nil, &BadRequestError{Code: "invalid_points", Message: "each pen point requires [x, y] or [x, y, pressure]"}
			}
			pt := WhiteboardPenPoint{
				X: wbFiniteOr(rawPt[0], 0),
				Y: wbFiniteOr(rawPt[1], 0),
			}
			if len(rawPt) >= 3 && !math.IsNaN(rawPt[2]) && !math.IsInf(rawPt[2], 0) {
				pt.Pressure = wbClampFloat(rawPt[2], 0, 1)
				pt.HasPressure = true
			}
			pts = append(pts, pt)
		}
		if len(pts) == 0 {
			pts = []WhiteboardPenPoint{
				{X: 0, Y: h * 0.5},
				{X: w * 0.5, Y: 0},
				{X: w, Y: h * 0.5},
			}
		}
		el.Points = pts
	case "arrow", "line":
		routing, err := validateRoutingInput(in.Routing)
		if err != nil {
			return nil, err
		}
		startHead, err := validateArrowheadInput(in.StartArrowhead, "none")
		if err != nil {
			return nil, err
		}
		defEnd := "none"
		if elType == "arrow" {
			defEnd = "arrow"
		}
		endHead, err := validateArrowheadInput(in.EndArrowhead, defEnd)
		if err != nil {
			return nil, err
		}

		sp := WhiteboardPoint{X: x, Y: y}
		ep := WhiteboardPoint{X: x + w, Y: y}
		if in.Height != nil {
			ep.Y = y + h
		}
		if in.StartPoint != nil {
			sp = WhiteboardPoint{X: wbFiniteOr(in.StartPoint.X, sp.X), Y: wbFiniteOr(in.StartPoint.Y, sp.Y)}
		}
		if in.EndPoint != nil {
			ep = WhiteboardPoint{X: wbFiniteOr(in.EndPoint.X, ep.X), Y: wbFiniteOr(in.EndPoint.Y, ep.Y)}
		}
		b := computeWBConnectorBounds(sp, ep)
		el.X, el.Y, el.Width, el.Height = b.x, b.y, b.w, b.h
		el.StartPoint = &sp
		el.EndPoint = &ep
		el.Routing = routing
		el.StartArrowhead = startHead
		el.EndArrowhead = endHead
		if in.Label != nil {
			el.Label = *in.Label
		} else if in.Text != nil {
			el.Label = *in.Text
		}
	case "image":
		el.SHA256 = strings.ToLower(strings.TrimSpace(in.SHA256))
		el.Alt = strings.TrimSpace(in.Alt)
		if el.Alt == "" && in.Text != nil {
			el.Alt = strings.TrimSpace(*in.Text)
		}
	case "noteCard":
		noteRef := strings.TrimSpace(in.NoteID)
		if noteRef == "" {
			return nil, &BadRequestError{Code: "missing_note_id", Message: "note_id is required when adding a noteCard element"}
		}
		mode, err := validateDisplayModeInput(in.DisplayMode)
		if err != nil {
			return nil, err
		}
		ws, err := s.loadWorkspaceMetadata(ctx)
		if err != nil {
			return nil, err
		}
		note, err := resolveNoteForWhiteboard(ws, noteRef)
		if err != nil {
			return nil, err
		}
		summary := ws.buildNoteSummary(*note)
		cardTitle := strings.TrimSpace(summary.Title)
		if in.Title != nil && strings.TrimSpace(*in.Title) != "" {
			cardTitle = strings.TrimSpace(*in.Title)
		}
		if cardTitle == "" {
			cardTitle = "Untitled"
		}
		if in.Width == nil || in.Height == nil {
			cw, ch := noteCardDimensions(mode)
			if in.Width == nil {
				el.Width = cw
			}
			if in.Height == nil {
				el.Height = ch
			}
			el.X, el.Y = computeNoteCardPosition(rawElemsForPlacement, el.Width, el.Height, in.X, in.Y)
		}
		el.NoteID = summary.ID
		el.Title = cardTitle
		el.FolderPath = summary.FolderPath
		el.Excerpt = summary.Excerpt
		el.DisplayMode = mode
	}

	insertIdx := len(doc.Elements)
	if in.ZIndex != nil {
		insertIdx = clampInt(*in.ZIndex, 0, len(doc.Elements))
	}
	doc.Elements = insertElementAt(doc.Elements, insertIdx, el)
	recomputeZIndices(doc.Elements)

	updated, err := s.persistWhiteboardSceneDoc(ctx, *existing, doc)
	if err != nil {
		return nil, err
	}

	return &WhiteboardElementMutationResult{
		Element:    doc.Elements[insertIdx],
		Whiteboard: updated.Summary(),
	}, nil
}

// UpdateWhiteboardElement applies a partial patch to an element (resolved by exact ID or unique prefix),
// automatically syncing any bound connectors and recomputing scene summaries & thumbnail SVG.
func (s *Service) UpdateWhiteboardElement(ctx context.Context, boardRef, elemRef string, in UpdateWhiteboardElementInput) (*WhiteboardElementMutationResult, error) {
	existing, err := s.resolveWhiteboardRef(ctx, boardRef)
	if err != nil {
		return nil, err
	}
	doc, err := parseWhiteboardSceneDoc(existing.SceneJSON)
	if err != nil {
		return nil, err
	}
	idx, err := resolveElementIndex(doc.Elements, elemRef)
	if err != nil {
		return nil, err
	}

	el := doc.Elements[idx]
	geomChanged := false

	if in.X != nil {
		if math.IsNaN(*in.X) || math.IsInf(*in.X, 0) {
			return nil, &BadRequestError{Code: "invalid_coordinates", Message: "x must be a finite number"}
		}
		dx := *in.X - el.X
		el.X = *in.X
		if (el.Type == "arrow" || el.Type == "line") && in.StartPoint == nil && in.EndPoint == nil {
			if el.StartPoint != nil && el.StartBinding == nil {
				el.StartPoint.X += dx
			}
			if el.EndPoint != nil && el.EndBinding == nil {
				el.EndPoint.X += dx
			}
		}
		geomChanged = true
	}
	if in.Y != nil {
		if math.IsNaN(*in.Y) || math.IsInf(*in.Y, 0) {
			return nil, &BadRequestError{Code: "invalid_coordinates", Message: "y must be a finite number"}
		}
		dy := *in.Y - el.Y
		el.Y = *in.Y
		if (el.Type == "arrow" || el.Type == "line") && in.StartPoint == nil && in.EndPoint == nil {
			if el.StartPoint != nil && el.StartBinding == nil {
				el.StartPoint.Y += dy
			}
			if el.EndPoint != nil && el.EndBinding == nil {
				el.EndPoint.Y += dy
			}
		}
		geomChanged = true
	}
	if in.Width != nil {
		if math.IsNaN(*in.Width) || math.IsInf(*in.Width, 0) || *in.Width < 1 {
			return nil, &BadRequestError{Code: "invalid_dimensions", Message: "width must be >= 1"}
		}
		el.Width = *in.Width
		geomChanged = true
	}
	if in.Height != nil {
		if math.IsNaN(*in.Height) || math.IsInf(*in.Height, 0) || *in.Height < 1 {
			return nil, &BadRequestError{Code: "invalid_dimensions", Message: "height must be >= 1"}
		}
		el.Height = *in.Height
		geomChanged = true
	}
	if in.StrokeColor != nil {
		el.StrokeColor = normalizeStrokeColorToken(*in.StrokeColor)
	}
	if in.FillColor != nil {
		el.FillColor = normalizeFillColorToken(el.Type, *in.FillColor)
	}
	if in.StrokeWidth != nil {
		if math.IsNaN(*in.StrokeWidth) || math.IsInf(*in.StrokeWidth, 0) || *in.StrokeWidth <= 0 {
			return nil, &BadRequestError{Code: "invalid_stroke_width", Message: "stroke_width must be > 0"}
		}
		el.StrokeWidth = *in.StrokeWidth
	}
	if in.StrokeStyle != nil {
		style, err := validateStrokeStyleInput(*in.StrokeStyle)
		if err != nil {
			return nil, err
		}
		el.StrokeStyle = style
	}
	if in.Opacity != nil {
		if math.IsNaN(*in.Opacity) || math.IsInf(*in.Opacity, 0) {
			return nil, &BadRequestError{Code: "invalid_opacity", Message: "opacity must be a finite number"}
		}
		el.Opacity = wbClampFloat(*in.Opacity, 0.05, 1.0)
	}
	if in.FontSize != nil {
		if math.IsNaN(*in.FontSize) || math.IsInf(*in.FontSize, 0) || *in.FontSize <= 0 {
			return nil, &BadRequestError{Code: "invalid_font_size", Message: "font_size must be > 0"}
		}
		fs := *in.FontSize
		el.FontSize = &fs
	}
	if in.CornerRadius != nil {
		if math.IsNaN(*in.CornerRadius) || math.IsInf(*in.CornerRadius, 0) || *in.CornerRadius < 0 {
			return nil, &BadRequestError{Code: "invalid_corner_radius", Message: "corner_radius must be >= 0"}
		}
		cr := *in.CornerRadius
		el.CornerRadius = &cr
	}
	if in.Locked != nil {
		el.Locked = *in.Locked
	}

	rawTonePtr := in.StickyTone
	if rawTonePtr == nil {
		rawTonePtr = in.Tone
	}
	if rawTonePtr != nil {
		tone, err := validateStickyToneInput(*rawTonePtr)
		if err != nil {
			return nil, err
		}
		el.Tone = tone
	}

	if in.DisplayMode != nil {
		mode, err := validateDisplayModeInput(*in.DisplayMode)
		if err != nil {
			return nil, err
		}
		el.DisplayMode = mode
		if el.Type == "noteCard" {
			cw, ch := noteCardDimensions(mode)
			if in.Width == nil {
				el.Width = cw
			}
			if in.Height == nil {
				el.Height = ch
			}
			geomChanged = true
		}
	}

	if in.Routing != nil {
		routing, err := validateRoutingInput(*in.Routing)
		if err != nil {
			return nil, err
		}
		el.Routing = routing
	}
	if in.StartArrowhead != nil {
		sh, err := validateArrowheadInput(*in.StartArrowhead, "none")
		if err != nil {
			return nil, err
		}
		el.StartArrowhead = sh
	}
	if in.EndArrowhead != nil {
		defEnd := "none"
		if el.Type == "arrow" {
			defEnd = "arrow"
		}
		eh, err := validateArrowheadInput(*in.EndArrowhead, defEnd)
		if err != nil {
			return nil, err
		}
		el.EndArrowhead = eh
	}
	if in.StartPoint != nil {
		sp := WhiteboardPoint{X: wbFiniteOr(in.StartPoint.X, 0), Y: wbFiniteOr(in.StartPoint.Y, 0)}
		el.StartPoint = &sp
		el.StartBinding = nil
	}
	if in.EndPoint != nil {
		ep := WhiteboardPoint{X: wbFiniteOr(in.EndPoint.X, 0), Y: wbFiniteOr(in.EndPoint.Y, 0)}
		el.EndPoint = &ep
		el.EndBinding = nil
	}
	if (el.Type == "arrow" || el.Type == "line") && (in.StartPoint != nil || in.EndPoint != nil) {
		sp := WhiteboardPoint{X: el.X, Y: el.Y}
		ep := WhiteboardPoint{X: el.X + el.Width, Y: el.Y + el.Height}
		if el.StartPoint != nil {
			sp = *el.StartPoint
		}
		if el.EndPoint != nil {
			ep = *el.EndPoint
		}
		b := computeWBConnectorBounds(sp, ep)
		el.X, el.Y, el.Width, el.Height = b.x, b.y, b.w, b.h
	}

	if in.Title != nil {
		el.Title = strings.TrimSpace(*in.Title)
	}
	if in.Label != nil {
		el.Label = *in.Label
	}
	if in.Text != nil {
		switch el.Type {
		case "frame":
			if in.Title == nil {
				el.Title = strings.TrimSpace(*in.Text)
			}
		case "arrow", "line":
			if in.Label == nil {
				el.Label = *in.Text
			}
		case "noteCard":
			if in.Title == nil && strings.TrimSpace(*in.Text) != "" {
				el.Title = strings.TrimSpace(*in.Text)
			}
		default:
			el.Text = *in.Text
		}
	}

	doc.Elements[idx] = el
	finalIdx := idx
	if in.ZIndex != nil {
		targetIdx := clampInt(*in.ZIndex, 0, len(doc.Elements)-1)
		if targetIdx != idx {
			doc.Elements = moveElementIndex(doc.Elements, idx, targetIdx)
			finalIdx = targetIdx
		}
	}

	if geomChanged {
		syncWBConnectors(doc.Elements, map[string]bool{el.ID: true})
	}
	recomputeZIndices(doc.Elements)

	updated, err := s.persistWhiteboardSceneDoc(ctx, *existing, doc)
	if err != nil {
		return nil, err
	}
	return &WhiteboardElementMutationResult{
		Element:    doc.Elements[finalIdx],
		Whiteboard: updated.Summary(),
	}, nil
}

// ConnectWhiteboardElements creates a magnetically bound arrow or line element between two elements,
// auto-selecting the nearest facing edge anchors when omitted and computing exact anchor coordinates.
func (s *Service) ConnectWhiteboardElements(ctx context.Context, boardRef string, in ConnectWhiteboardElementsInput) (*WhiteboardElementMutationResult, error) {
	existing, err := s.resolveWhiteboardRef(ctx, boardRef)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.FromElementID) == "" || strings.TrimSpace(in.ToElementID) == "" {
		return nil, &BadRequestError{
			Code:    "missing_endpoints",
			Message: "from_element_id and to_element_id are required",
		}
	}

	connType := strings.ToLower(strings.TrimSpace(in.Type))
	if connType == "" {
		connType = "arrow"
	}
	if connType != "arrow" && connType != "line" {
		return nil, &BadRequestError{
			Code:    "invalid_connector_type",
			Message: fmt.Sprintf("connector type must be \"arrow\" or \"line\", got %q", in.Type),
		}
	}

	routing, err := validateRoutingInput(in.Routing)
	if err != nil {
		return nil, err
	}
	strokeStyle, err := validateStrokeStyleInput(in.StrokeStyle)
	if err != nil {
		return nil, err
	}
	startHead, err := validateArrowheadInput(in.StartArrowhead, "none")
	if err != nil {
		return nil, err
	}
	defEnd := "arrow"
	if connType == "line" {
		defEnd = "none"
	}
	endHead, err := validateArrowheadInput(in.EndArrowhead, defEnd)
	if err != nil {
		return nil, err
	}
	strokeColor := normalizeStrokeColorToken(in.StrokeColor)
	strokeWidth := 2.0
	if in.StrokeWidth != nil {
		if math.IsNaN(*in.StrokeWidth) || math.IsInf(*in.StrokeWidth, 0) || *in.StrokeWidth <= 0 {
			return nil, &BadRequestError{Code: "invalid_stroke_width", Message: "stroke_width must be > 0"}
		}
		strokeWidth = *in.StrokeWidth
	}

	doc, err := parseWhiteboardSceneDoc(existing.SceneJSON)
	if err != nil {
		return nil, err
	}

	fromIdx, err := resolveElementIndex(doc.Elements, in.FromElementID)
	if err != nil {
		return nil, err
	}
	toIdx, err := resolveElementIndex(doc.Elements, in.ToElementID)
	if err != nil {
		return nil, err
	}
	fromEl := doc.Elements[fromIdx]
	toEl := doc.Elements[toIdx]
	if fromEl.Type == "arrow" || fromEl.Type == "line" || fromEl.Type == "pen" {
		return nil, &BadRequestError{
			Code:    "not_bindable",
			Message: fmt.Sprintf("source element %q (%s) cannot be bound by a connector", fromEl.ID, fromEl.Type),
		}
	}
	if toEl.Type == "arrow" || toEl.Type == "line" || toEl.Type == "pen" {
		return nil, &BadRequestError{
			Code:    "not_bindable",
			Message: fmt.Sprintf("target element %q (%s) cannot be bound by a connector", toEl.ID, toEl.Type),
		}
	}

	autoFrom, autoTo := autoPickFacingAnchors(fromEl, toEl)
	fromAnchor := autoFrom
	if strings.TrimSpace(in.FromAnchor) != "" {
		fromAnchor, err = validateAnchorInput(in.FromAnchor)
		if err != nil {
			return nil, err
		}
	}
	toAnchor := autoTo
	if strings.TrimSpace(in.ToAnchor) != "" {
		toAnchor, err = validateAnchorInput(in.ToAnchor)
		if err != nil {
			return nil, err
		}
	}

	startPt := getWBElementAnchorPoint(fromEl, fromAnchor)
	endPt := getWBElementAnchorPoint(toEl, toAnchor)
	bounds := computeWBConnectorBounds(startPt, endPt)

	elemID := strings.TrimSpace(in.ID)
	if elemID == "" {
		elemID = newWhiteboardElementID(connType)
	} else {
		for _, cur := range doc.Elements {
			if cur.ID == elemID {
				return nil, &BadRequestError{
					Code:    "duplicate_element_id",
					Message: fmt.Sprintf("element id %q already exists on whiteboard", elemID),
				}
			}
		}
	}

	label := in.Label
	if label == "" && in.Text != "" {
		label = in.Text
	}

	conn := WhiteboardElement{
		ID:             elemID,
		Type:           connType,
		X:              bounds.x,
		Y:              bounds.y,
		Width:          bounds.w,
		Height:         bounds.h,
		StrokeColor:    strokeColor,
		FillColor:      "transparent",
		StrokeWidth:    strokeWidth,
		StrokeStyle:    strokeStyle,
		Opacity:        1.0,
		StartPoint:     &startPt,
		EndPoint:       &endPt,
		StartBinding:   &WhiteboardArrowBinding{ElementID: fromEl.ID, Anchor: fromAnchor},
		EndBinding:     &WhiteboardArrowBinding{ElementID: toEl.ID, Anchor: toAnchor},
		Routing:        routing,
		Label:          label,
		StartArrowhead: startHead,
		EndArrowhead:   endHead,
	}

	doc.Elements = append(doc.Elements, conn)
	recomputeZIndices(doc.Elements)

	updated, err := s.persistWhiteboardSceneDoc(ctx, *existing, doc)
	if err != nil {
		return nil, err
	}
	return &WhiteboardElementMutationResult{
		Element:    doc.Elements[len(doc.Elements)-1],
		Whiteboard: updated.Summary(),
	}, nil
}

// DeleteWhiteboardElement deletes an element by exact ID or unique prefix, cleans up any dangling
// connector bindings pointing to it, updates summaries & thumbnail SVG, and broadcasts SSE.
func (s *Service) DeleteWhiteboardElement(ctx context.Context, boardRef, elemRef string) (*DeleteWhiteboardElementResult, error) {
	existing, err := s.resolveWhiteboardRef(ctx, boardRef)
	if err != nil {
		return nil, err
	}
	doc, err := parseWhiteboardSceneDoc(existing.SceneJSON)
	if err != nil {
		return nil, err
	}
	idx, err := resolveElementIndex(doc.Elements, elemRef)
	if err != nil {
		return nil, err
	}

	deletedID := doc.Elements[idx].ID
	byID := indexWBElements(doc.Elements)

	next := make([]WhiteboardElement, 0, len(doc.Elements)-1)
	for i, el := range doc.Elements {
		if i == idx {
			continue
		}
		if el.Type == "arrow" || el.Type == "line" {
			if el.StartBinding != nil && el.StartBinding.ElementID == deletedID {
				if target, ok := byID[deletedID]; ok {
					pt := getWBElementAnchorPoint(target, el.StartBinding.Anchor)
					el.StartPoint = &pt
				}
				el.StartBinding = nil
			}
			if el.EndBinding != nil && el.EndBinding.ElementID == deletedID {
				if target, ok := byID[deletedID]; ok {
					pt := getWBElementAnchorPoint(target, el.EndBinding.Anchor)
					el.EndPoint = &pt
				}
				el.EndBinding = nil
			}
		}
		next = append(next, el)
	}
	doc.Elements = next
	recomputeZIndices(doc.Elements)

	updated, err := s.persistWhiteboardSceneDoc(ctx, *existing, doc)
	if err != nil {
		return nil, err
	}
	return &DeleteWhiteboardElementResult{
		Deleted:    true,
		ElementID:  deletedID,
		Whiteboard: updated.Summary(),
	}, nil
}

// ClearWhiteboardElements removes all elements from a whiteboard scene while preserving viewport,
// resets counts & thumbnail SVG, and broadcasts SSE.
func (s *Service) ClearWhiteboardElements(ctx context.Context, boardRef string) (*model.Whiteboard, error) {
	existing, err := s.resolveWhiteboardRef(ctx, boardRef)
	if err != nil {
		return nil, err
	}
	doc, err := parseWhiteboardSceneDoc(existing.SceneJSON)
	if err != nil {
		return nil, err
	}
	doc.Elements = []WhiteboardElement{}
	return s.persistWhiteboardSceneDoc(ctx, *existing, doc)
}

// --- Persistence & SceneJSON v1 Encoding/Decoding ---

func (s *Service) persistWhiteboardSceneDoc(ctx context.Context, existing model.Whiteboard, doc parsedSceneDoc) (*model.Whiteboard, error) {
	rawScene, err := marshalWhiteboardSceneDoc(doc)
	if err != nil {
		return nil, err
	}
	normScene, elemCount, err := normalizeWhiteboardSceneJSON(rawScene)
	if err != nil {
		return nil, err
	}

	notesByID := s.loadNotesSummaryMap(ctx)
	thumbSVG := renderWhiteboardThumbnailSVGFromDoc(doc, notesByID)

	nowMs := s.nowMs()
	updated := existing
	updated.SceneJSON = normScene
	updated.ElementCount = elemCount
	updated.AttachedNoteIDs = model.ExtractWhiteboardAttachedNoteIDs(normScene)
	updated.ThumbnailSVG = thumbSVG
	updated.UpdatedAt = nowMs

	err = s.store.WithTx(ctx, func(tx db.Tx) error {
		return tx.UpsertWhiteboard(ctx, updated)
	})
	if err != nil {
		return nil, err
	}
	s.publish("whiteboard", updated.ID, "upsert")
	return &updated, nil
}

func (s *Service) renderSceneThumbnailSVG(ctx context.Context, rawScene json.RawMessage) string {
	doc, err := parseWhiteboardSceneDoc(rawScene)
	if err != nil || len(doc.Elements) == 0 {
		return ""
	}
	hasNoteCard := false
	for i := range doc.Elements {
		if doc.Elements[i].Type == "noteCard" {
			hasNoteCard = true
			break
		}
	}
	if !hasNoteCard {
		return renderWhiteboardThumbnailSVGFromDoc(doc, nil)
	}
	return renderWhiteboardThumbnailSVGFromDoc(doc, s.loadNotesSummaryMap(ctx))
}

func (s *Service) loadNotesSummaryMap(ctx context.Context) map[string]NoteSummary {
	ws, err := s.loadWorkspaceMetadata(ctx)
	if err != nil {
		return nil
	}
	out := make(map[string]NoteSummary, len(ws.notes))
	for _, n := range ws.notes {
		if n.DeletedAt == nil {
			out[n.ID] = ws.buildNoteSummary(n)
		}
	}
	return out
}

func resolveNoteForWhiteboard(ws *workspaceSnapshot, ref string) (*model.Note, error) {
	note, err := ws.resolveNoteRef(ref)
	if err == nil {
		return note, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	trimmed := strings.TrimSpace(ref)
	var matches []model.Note
	for _, n := range ws.notes {
		if n.DeletedAt != nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(n.Title), trimmed) {
			matches = append(matches, n)
		}
	}
	if len(matches) == 1 {
		cp := matches[0]
		return &cp, nil
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("%w: note title %q matched %d notes", ErrAmbiguousID, ref, len(matches))
	}
	return nil, err
}

func parseWhiteboardSceneDoc(raw json.RawMessage) (parsedSceneDoc, error) {
	norm, _, err := normalizeWhiteboardSceneJSON(raw)
	if err != nil {
		return parsedSceneDoc{}, err
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(norm, &rawMap); err != nil {
		return parsedSceneDoc{}, &BadRequestError{Code: "invalid_scene_json", Message: "invalid scene_json: " + err.Error()}
	}
	doc := parsedSceneDoc{
		Version:  WhiteboardSceneVersion,
		Viewport: WhiteboardViewport{X: 0, Y: 0, Zoom: 1},
		Elements: []WhiteboardElement{},
	}
	if rawVer, ok := rawMap["version"]; ok {
		var v int
		if json.Unmarshal(rawVer, &v) == nil && v > 0 {
			doc.Version = v
		}
	}
	if rawVP, ok := rawMap["viewport"]; ok {
		var vp WhiteboardViewport
		if json.Unmarshal(rawVP, &vp) == nil {
			zoom := wbFiniteOr(vp.Zoom, 1)
			if zoom <= 0 {
				zoom = 1
			}
			doc.Viewport = WhiteboardViewport{
				X:    wbFiniteOr(vp.X, 0),
				Y:    wbFiniteOr(vp.Y, 0),
				Zoom: wbClampFloat(zoom, 0.15, 4.0),
			}
		}
	}
	if rawElems, ok := rawMap["elements"]; ok {
		var items []json.RawMessage
		et := bytes.TrimSpace(rawElems)
		if len(et) > 0 && string(et) != "null" {
			if err := json.Unmarshal(et, &items); err != nil {
				return parsedSceneDoc{}, &BadRequestError{Code: "invalid_scene_json", Message: "scene_json.elements must be a JSON array"}
			}
			doc.Elements = make([]WhiteboardElement, 0, len(items))
			for i, item := range items {
				el, err := parseWhiteboardElementJSON(item)
				if err != nil {
					continue
				}
				el.ZIndex = i
				doc.Elements = append(doc.Elements, el)
			}
		}
	}
	for k, v := range rawMap {
		if _, known := wbKnownSceneKeys[k]; !known {
			if doc.Extra == nil {
				doc.Extra = make(map[string]json.RawMessage)
			}
			doc.Extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	return doc, nil
}

func parseWhiteboardElementJSON(raw json.RawMessage) (WhiteboardElement, error) {
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil || rawMap == nil {
		return WhiteboardElement{}, fmt.Errorf("invalid element object")
	}
	t := wbReadString(rawMap, "type", "")
	if !isSupportedWBElementType(t) {
		return WhiteboardElement{}, fmt.Errorf("unsupported element type %q", t)
	}
	var el WhiteboardElement
	el.Type = t
	el.ID = strings.TrimSpace(wbReadString(rawMap, "id", ""))
	if el.ID == "" {
		el.ID = newWhiteboardElementID(t)
	}
	defW, defH := defaultElementDimensions(t, wbReadString(rawMap, "displayMode", "compact"))
	el.X = wbReadFloat(rawMap, "x", 0)
	el.Y = wbReadFloat(rawMap, "y", 0)
	el.Width = math.Max(1, wbReadFloat(rawMap, "width", defW))
	el.Height = math.Max(1, wbReadFloat(rawMap, "height", defH))
	el.StrokeColor = wbReadString(rawMap, "strokeColor", "ink")
	if el.StrokeColor == "" {
		el.StrokeColor = "ink"
	}
	defFill := "transparent"
	if t == "noteCard" {
		defFill = "paper"
	}
	el.FillColor = wbReadString(rawMap, "fillColor", defFill)
	if el.FillColor == "" {
		el.FillColor = defFill
	}
	el.StrokeWidth = math.Max(0.5, wbReadFloat(rawMap, "strokeWidth", 2))
	if wbReadString(rawMap, "strokeStyle", "solid") == "dashed" {
		el.StrokeStyle = "dashed"
	} else {
		el.StrokeStyle = "solid"
	}
	el.Opacity = wbClampFloat(wbReadFloat(rawMap, "opacity", 1), 0.05, 1)

	if rawFS, ok := rawMap["fontSize"]; ok {
		var fs float64
		if json.Unmarshal(rawFS, &fs) == nil && !math.IsNaN(fs) && !math.IsInf(fs, 0) && fs > 0 {
			el.FontSize = &fs
		}
	}
	if rawLocked, ok := rawMap["locked"]; ok {
		var locked bool
		if json.Unmarshal(rawLocked, &locked) == nil {
			el.Locked = locked
		}
	}

	switch t {
	case "rect":
		cr := math.Max(0, wbReadFloat(rawMap, "cornerRadius", 12))
		el.CornerRadius = &cr
		el.Text = wbReadString(rawMap, "text", "")
	case "ellipse", "diamond", "text":
		el.Text = wbReadString(rawMap, "text", "")
	case "frame":
		el.Title = wbReadString(rawMap, "title", "Frame")
	case "sticky":
		tone, err := validateStickyToneInput(wbReadString(rawMap, "tone", "sun"))
		if err != nil {
			tone = "sun"
		}
		el.Tone = tone
		el.Text = wbReadString(rawMap, "text", "")
	case "pen":
		if rawPts, ok := rawMap["points"]; ok {
			var pts []WhiteboardPenPoint
			if json.Unmarshal(rawPts, &pts) == nil {
				el.Points = pts
			}
		}
		if el.Points == nil {
			el.Points = []WhiteboardPenPoint{}
		}
	case "arrow", "line":
		sp := wbReadPoint(rawMap, "startPoint", WhiteboardPoint{X: el.X, Y: el.Y})
		ep := wbReadPoint(rawMap, "endPoint", WhiteboardPoint{X: el.X + el.Width, Y: el.Y + el.Height})
		el.StartPoint = &sp
		el.EndPoint = &ep
		el.StartBinding = wbReadBinding(rawMap, "startBinding")
		el.EndBinding = wbReadBinding(rawMap, "endBinding")

		rStr := wbReadString(rawMap, "routing", "")
		if rStr == "" {
			rStr = wbReadString(rawMap, "curve", "straight")
		}
		el.Routing = normalizeConnectorRouting(rStr)
		el.Label = wbReadString(rawMap, "label", "")
		el.StartArrowhead = wbReadArrowhead(rawMap, "startArrowhead", "startArrow", "none")
		defEnd := "none"
		if t == "arrow" {
			defEnd = "arrow"
		}
		el.EndArrowhead = wbReadArrowhead(rawMap, "endArrowhead", "endArrow", defEnd)
	case "image":
		el.SHA256 = strings.ToLower(strings.TrimSpace(wbReadString(rawMap, "sha256", "")))
		el.Alt = wbReadString(rawMap, "alt", "")
		if rawW, ok := rawMap["naturalWidth"]; ok {
			var v int
			if json.Unmarshal(rawW, &v) == nil && v > 0 {
				el.NaturalWidth = &v
			}
		}
		if rawH, ok := rawMap["naturalHeight"]; ok {
			var v int
			if json.Unmarshal(rawH, &v) == nil && v > 0 {
				el.NaturalHeight = &v
			}
		}
	case "noteCard":
		el.NoteID = wbReadString(rawMap, "noteId", "")
		el.Title = wbReadString(rawMap, "title", "Untitled")
		el.FolderPath = wbReadString(rawMap, "folderPath", "")
		el.Excerpt = wbReadString(rawMap, "excerpt", "")
		if wbReadString(rawMap, "displayMode", "compact") == "expanded" {
			el.DisplayMode = "expanded"
		} else {
			el.DisplayMode = "compact"
		}
	}

	for k, v := range rawMap {
		if _, known := wbKnownElementKeys[k]; !known {
			if el.extra == nil {
				el.extra = make(map[string]json.RawMessage)
			}
			el.extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	return el, nil
}

func marshalWhiteboardSceneDoc(doc parsedSceneDoc) (json.RawMessage, error) {
	out := make(map[string]any, len(doc.Extra)+3)
	for k, v := range doc.Extra {
		if _, known := wbKnownSceneKeys[k]; !known {
			out[k] = v
		}
	}
	ver := doc.Version
	if ver <= 0 {
		ver = WhiteboardSceneVersion
	}
	vp := doc.Viewport
	vp.X = wbFiniteOr(vp.X, 0)
	vp.Y = wbFiniteOr(vp.Y, 0)
	if vp.Zoom <= 0 || math.IsNaN(vp.Zoom) || math.IsInf(vp.Zoom, 0) {
		vp.Zoom = 1
	} else {
		vp.Zoom = wbClampFloat(vp.Zoom, 0.15, 4.0)
	}
	elems := make([]json.RawMessage, 0, len(doc.Elements))
	for _, el := range doc.Elements {
		rawEl, err := marshalWhiteboardElementSceneJSON(el)
		if err != nil {
			return nil, err
		}
		elems = append(elems, rawEl)
	}
	out["version"] = ver
	out["viewport"] = vp
	out["elements"] = elems
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

// marshalWhiteboardElementSceneJSON serializes a WhiteboardElement to exact SceneJSON v1 format
// matching internal/ui/whiteboard/scene.go Element.MarshalJSON().
func marshalWhiteboardElementSceneJSON(e WhiteboardElement) (json.RawMessage, error) {
	out := make(map[string]any, len(e.extra)+21)
	for k, v := range e.extra {
		if _, known := wbKnownElementKeys[k]; !known {
			out[k] = v
		}
	}
	id := strings.TrimSpace(e.ID)
	if id == "" {
		id = newWhiteboardElementID(e.Type)
	}
	strokeColor := e.StrokeColor
	if strokeColor == "" {
		strokeColor = "ink"
	}
	fillColor := e.FillColor
	if fillColor == "" {
		if e.Type == "noteCard" {
			fillColor = "paper"
		} else {
			fillColor = "transparent"
		}
	}
	strokeWidth := e.StrokeWidth
	if strokeWidth <= 0 {
		strokeWidth = 2
	}
	strokeStyle := e.StrokeStyle
	if strokeStyle != "dashed" {
		strokeStyle = "solid"
	}
	opacity := wbClampFloat(wbFiniteOr(e.Opacity, 1), 0.05, 1)

	out["id"] = id
	out["type"] = e.Type
	out["x"] = wbFiniteOr(e.X, 0)
	out["y"] = wbFiniteOr(e.Y, 0)
	out["width"] = math.Max(1, wbFiniteOr(e.Width, 1))
	out["height"] = math.Max(1, wbFiniteOr(e.Height, 1))
	out["strokeColor"] = strokeColor
	out["fillColor"] = fillColor
	out["strokeWidth"] = strokeWidth
	out["strokeStyle"] = strokeStyle
	out["opacity"] = opacity
	if e.FontSize != nil && *e.FontSize > 0 {
		out["fontSize"] = *e.FontSize
	}
	if e.Locked {
		out["locked"] = true
	}

	switch e.Type {
	case "rect":
		cr := 12.0
		if e.CornerRadius != nil {
			cr = math.Max(0, *e.CornerRadius)
		}
		out["cornerRadius"] = cr
		out["text"] = e.Text
	case "ellipse", "diamond", "text":
		out["text"] = e.Text
	case "frame":
		title := strings.TrimSpace(e.Title)
		if title == "" {
			title = "Frame"
		}
		out["title"] = title
	case "sticky":
		tone, err := validateStickyToneInput(e.Tone)
		if err != nil {
			tone = "sun"
		}
		out["tone"] = tone
		out["text"] = e.Text
	case "pen":
		pts := e.Points
		if pts == nil {
			pts = []WhiteboardPenPoint{}
		}
		out["points"] = pts
	case "arrow", "line":
		routing := normalizeConnectorRouting(e.Routing)
		startHead := e.StartArrowhead
		if startHead != "arrow" {
			startHead = "none"
		}
		endHead := e.EndArrowhead
		if endHead != "arrow" && endHead != "none" {
			if e.Type == "arrow" {
				endHead = "arrow"
			} else {
				endHead = "none"
			}
		}
		sp := WhiteboardPoint{X: e.X, Y: e.Y}
		ep := WhiteboardPoint{X: e.X + e.Width, Y: e.Y + e.Height}
		if e.StartPoint != nil {
			sp = *e.StartPoint
		}
		if e.EndPoint != nil {
			ep = *e.EndPoint
		}
		out["startPoint"] = sp
		out["endPoint"] = ep
		out["startBinding"] = e.StartBinding
		out["endBinding"] = e.EndBinding
		out["routing"] = routing
		out["label"] = e.Label
		out["startArrowhead"] = startHead
		out["endArrowhead"] = endHead
	case "image":
		out["sha256"] = strings.ToLower(strings.TrimSpace(e.SHA256))
		if e.Alt != "" {
			out["alt"] = e.Alt
		}
		if e.NaturalWidth != nil && *e.NaturalWidth > 0 {
			out["naturalWidth"] = *e.NaturalWidth
		}
		if e.NaturalHeight != nil && *e.NaturalHeight > 0 {
			out["naturalHeight"] = *e.NaturalHeight
		}
	case "noteCard":
		mode := e.DisplayMode
		if mode != "expanded" {
			mode = "compact"
		}
		title := strings.TrimSpace(e.Title)
		if title == "" {
			title = "Untitled"
		}
		out["noteId"] = e.NoteID
		out["title"] = title
		out["folderPath"] = e.FolderPath
		out["excerpt"] = e.Excerpt
		out["displayMode"] = mode
	}

	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

// --- Element Resolution, Geometry & Validation Helpers ---

func resolveElementIndex(elements []WhiteboardElement, elemRef string) (int, error) {
	trimmed := strings.TrimSpace(elemRef)
	if trimmed == "" {
		return -1, &BadRequestError{Code: "missing_element_id", Message: "element id is required"}
	}
	for i, el := range elements {
		if el.ID == trimmed {
			return i, nil
		}
	}
	lower := strings.ToLower(trimmed)
	var matches []int
	var matchIDs []string
	for i, el := range elements {
		if strings.HasPrefix(strings.ToLower(el.ID), lower) {
			matches = append(matches, i)
			matchIDs = append(matchIDs, el.ID)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		if len(matchIDs) > 5 {
			matchIDs = matchIDs[:5]
		}
		return -1, fmt.Errorf("%w: element prefix %q matched %d elements (%s)", ErrAmbiguousID, elemRef, len(matches), strings.Join(matchIDs, ", "))
	}
	return -1, fmt.Errorf("%w: element %q", ErrNotFound, elemRef)
}

func newWhiteboardElementID(elType string) string {
	prefix := elType
	if prefix == "noteCard" {
		prefix = "note"
	} else if prefix == "" {
		prefix = "el"
	}
	idHex := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
	if len(idHex) > 12 {
		idHex = idHex[len(idHex)-12:]
	}
	return prefix + "_" + idHex
}

func normalizeElementTypeInput(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "rect", "rectangle", "box":
		return "rect", nil
	case "ellipse", "circle", "oval":
		return "ellipse", nil
	case "diamond":
		return "diamond", nil
	case "frame":
		return "frame", nil
	case "sticky":
		return "sticky", nil
	case "text", "label":
		return "text", nil
	case "pen", "freehand":
		return "pen", nil
	case "arrow":
		return "arrow", nil
	case "line":
		return "line", nil
	case "image":
		return "image", nil
	case "notecard", "note_card", "note-card", "note":
		return "noteCard", nil
	default:
		return "", &BadRequestError{
			Code:    "invalid_element_type",
			Message: fmt.Sprintf("unsupported element type %q (expected rect, ellipse, diamond, frame, sticky, text, line, arrow, pen, image, or noteCard)", raw),
		}
	}
}

func isSupportedWBElementType(t string) bool {
	switch t {
	case "rect", "ellipse", "diamond", "frame", "sticky", "text", "pen", "arrow", "line", "image", "noteCard":
		return true
	default:
		return false
	}
}

func defaultElementDimensions(elType, displayMode string) (float64, float64) {
	switch elType {
	case "noteCard":
		if strings.EqualFold(strings.TrimSpace(displayMode), "expanded") {
			return noteCardExpandedWidth, noteCardExpandedHeight
		}
		return noteCardCompactWidth, noteCardCompactHeight
	case "sticky":
		return 200, 180
	case "frame":
		return 480, 340
	case "text":
		return 180, 40
	case "pen":
		return 120, 48
	default:
		return 160, 96
	}
}

func validateStrokeStyleInput(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "solid":
		return "solid", nil
	case "dashed":
		return "dashed", nil
	default:
		return "", &BadRequestError{
			Code:    "invalid_stroke_style",
			Message: fmt.Sprintf("stroke_style must be \"solid\" or \"dashed\", got %q", raw),
		}
	}
}

func validateStickyToneInput(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "sun":
		return "sun", nil
	case "mint":
		return "mint", nil
	case "sky":
		return "sky", nil
	case "rose":
		return "rose", nil
	case "sand":
		return "sand", nil
	default:
		return "", &BadRequestError{
			Code:    "invalid_sticky_tone",
			Message: fmt.Sprintf("sticky_tone must be one of sun, mint, sky, rose, or sand, got %q", raw),
		}
	}
}

func validateDisplayModeInput(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "compact":
		return "compact", nil
	case "expanded":
		return "expanded", nil
	default:
		return "", &BadRequestError{
			Code:    "invalid_display_mode",
			Message: fmt.Sprintf("display_mode must be \"compact\" or \"expanded\", got %q", raw),
		}
	}
}

func normalizeConnectorRouting(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "curved", "curve", "bezier":
		return "curved"
	case "orthogonal", "elbow", "ortho":
		return "orthogonal"
	default:
		return "straight"
	}
}

func validateRoutingInput(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "straight":
		return "straight", nil
	case "curved":
		return "curved", nil
	case "orthogonal":
		return "orthogonal", nil
	default:
		return "", &BadRequestError{
			Code:    "invalid_routing",
			Message: fmt.Sprintf("routing must be \"straight\", \"curved\", or \"orthogonal\", got %q", raw),
		}
	}
}

func validateArrowheadInput(raw, fallback string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return fallback, nil
	case "arrow":
		return "arrow", nil
	case "none":
		return "none", nil
	default:
		return "", &BadRequestError{
			Code:    "invalid_arrowhead",
			Message: fmt.Sprintf("arrowhead must be \"arrow\" or \"none\", got %q", raw),
		}
	}
}

func validateAnchorInput(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "top", "right", "bottom", "left", "center":
		return strings.ToLower(strings.TrimSpace(raw)), nil
	default:
		return "", &BadRequestError{
			Code:    "invalid_anchor",
			Message: fmt.Sprintf("anchor must be one of top, right, bottom, left, or center, got %q", raw),
		}
	}
}

func normalizeStrokeColorToken(raw string) string {
	t := strings.TrimSpace(raw)
	switch strings.ToLower(t) {
	case "", "ink", "default":
		return "ink"
	case "slate", "gray", "grey", "tint-gray":
		return "#64748b"
	case "blue", "tint-blue":
		return "#336df4"
	case "emerald", "green", "tint-green":
		return "#10b981"
	case "amber", "orange", "yellow", "tint-amber":
		return "#d97706"
	case "rose", "red", "pink", "tint-rose":
		return "#e11d48"
	case "violet", "purple", "tint-violet":
		return "#7c3aed"
	default:
		return t
	}
}

func normalizeFillColorToken(elType, raw string) string {
	t := strings.TrimSpace(raw)
	switch strings.ToLower(t) {
	case "":
		if elType == "noteCard" {
			return "paper"
		}
		return "transparent"
	case "transparent", "none":
		return "transparent"
	case "paper", "white":
		return "paper"
	case "gray", "grey", "tint-gray":
		return "tint-gray"
	case "blue", "sky", "tint-blue":
		return "tint-blue"
	case "green", "emerald", "mint", "tint-green":
		return "tint-green"
	case "amber", "yellow", "sun", "tint-amber":
		return "tint-amber"
	case "rose", "pink", "red", "tint-rose":
		return "tint-rose"
	case "violet", "purple", "tint-violet":
		return "tint-violet"
	default:
		return t
	}
}

func autoPickFacingAnchors(fromEl, toEl WhiteboardElement) (string, string) {
	fcx := fromEl.X + fromEl.Width/2
	fcy := fromEl.Y + fromEl.Height/2
	tcx := toEl.X + toEl.Width/2
	tcy := toEl.Y + toEl.Height/2

	dx := tcx - fcx
	dy := tcy - fcy
	if math.Abs(dx) >= math.Abs(dy) {
		if dx >= 0 {
			return "right", "left"
		}
		return "left", "right"
	}
	if dy >= 0 {
		return "bottom", "top"
	}
	return "top", "bottom"
}

func getWBElementAnchorPoint(el WhiteboardElement, anchor string) WhiteboardPoint {
	cx := el.X + el.Width/2
	cy := el.Y + el.Height/2
	switch anchor {
	case "top":
		return WhiteboardPoint{X: cx, Y: el.Y}
	case "right":
		return WhiteboardPoint{X: el.X + el.Width, Y: cy}
	case "bottom":
		return WhiteboardPoint{X: cx, Y: el.Y + el.Height}
	case "left":
		return WhiteboardPoint{X: el.X, Y: cy}
	default:
		return WhiteboardPoint{X: cx, Y: cy}
	}
}

func computeWBConnectorBounds(start, end WhiteboardPoint) rectBox {
	minX := math.Min(start.X, end.X)
	minY := math.Min(start.Y, end.Y)
	maxX := math.Max(start.X, end.X)
	maxY := math.Max(start.Y, end.Y)
	return rectBox{
		x: minX,
		y: minY,
		w: math.Max(1, maxX-minX),
		h: math.Max(1, maxY-minY),
	}
}

func syncWBConnectors(elements []WhiteboardElement, movedIDs map[string]bool) {
	byID := indexWBElements(elements)
	for i := range elements {
		el := &elements[i]
		if el.Type != "arrow" && el.Type != "line" {
			continue
		}
		changed := false
		if el.StartBinding != nil && (movedIDs == nil || movedIDs[el.StartBinding.ElementID]) {
			if target, ok := byID[el.StartBinding.ElementID]; ok {
				pt := getWBElementAnchorPoint(target, el.StartBinding.Anchor)
				el.StartPoint = &pt
				changed = true
			}
		}
		if el.EndBinding != nil && (movedIDs == nil || movedIDs[el.EndBinding.ElementID]) {
			if target, ok := byID[el.EndBinding.ElementID]; ok {
				pt := getWBElementAnchorPoint(target, el.EndBinding.Anchor)
				el.EndPoint = &pt
				changed = true
			}
		}
		if changed {
			sp := WhiteboardPoint{X: el.X, Y: el.Y}
			ep := WhiteboardPoint{X: el.X + el.Width, Y: el.Y + el.Height}
			if el.StartPoint != nil {
				sp = *el.StartPoint
			}
			if el.EndPoint != nil {
				ep = *el.EndPoint
			}
			b := computeWBConnectorBounds(sp, ep)
			el.X, el.Y, el.Width, el.Height = b.x, b.y, b.w, b.h
		}
	}
}

func indexWBElements(elements []WhiteboardElement) map[string]WhiteboardElement {
	out := make(map[string]WhiteboardElement, len(elements))
	for _, el := range elements {
		out[el.ID] = el
	}
	return out
}

func recomputeZIndices(elements []WhiteboardElement) {
	for i := range elements {
		elements[i].ZIndex = i
	}
}

func insertElementAt(elements []WhiteboardElement, idx int, el WhiteboardElement) []WhiteboardElement {
	idx = clampInt(idx, 0, len(elements))
	next := make([]WhiteboardElement, 0, len(elements)+1)
	next = append(next, elements[:idx]...)
	next = append(next, el)
	next = append(next, elements[idx:]...)
	return next
}

func moveElementIndex(elements []WhiteboardElement, fromIdx, toIdx int) []WhiteboardElement {
	if fromIdx == toIdx || fromIdx < 0 || fromIdx >= len(elements) {
		return elements
	}
	toIdx = clampInt(toIdx, 0, len(elements)-1)
	item := elements[fromIdx]
	without := make([]WhiteboardElement, 0, len(elements)-1)
	without = append(without, elements[:fromIdx]...)
	without = append(without, elements[fromIdx+1:]...)
	return insertElementAt(without, toIdx, item)
}

func marshalElementsSliceForPlacement(elements []WhiteboardElement) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(elements))
	for _, el := range elements {
		if raw, err := json.Marshal(map[string]float64{
			"x":      el.X,
			"y":      el.Y,
			"width":  el.Width,
			"height": el.Height,
		}); err == nil {
			out = append(out, raw)
		}
	}
	return out
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func wbFiniteOr(v, fallback float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fallback
	}
	return v
}

func wbClampFloat(v, minV, maxV float64) float64 {
	if math.IsNaN(v) {
		return minV
	}
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func wbReadString(m map[string]json.RawMessage, key, fallback string) string {
	raw, ok := m[key]
	if !ok {
		return fallback
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return fallback
	}
	return s
}

func wbReadFloat(m map[string]json.RawMessage, key string, fallback float64) float64 {
	raw, ok := m[key]
	if !ok {
		return fallback
	}
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return fallback
	}
	return v
}

func wbReadPoint(m map[string]json.RawMessage, key string, fallback WhiteboardPoint) WhiteboardPoint {
	raw, ok := m[key]
	if !ok {
		return fallback
	}
	var pt WhiteboardPoint
	if err := json.Unmarshal(raw, &pt); err != nil {
		return fallback
	}
	return WhiteboardPoint{
		X: wbFiniteOr(pt.X, fallback.X),
		Y: wbFiniteOr(pt.Y, fallback.Y),
	}
}

func wbReadBinding(m map[string]json.RawMessage, key string) *WhiteboardArrowBinding {
	raw, ok := m[key]
	trimmed := bytes.TrimSpace(raw)
	if !ok || len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var b struct {
		ElementID string `json:"elementId"`
		Anchor    string `json:"anchor"`
	}
	if err := json.Unmarshal(trimmed, &b); err != nil || strings.TrimSpace(b.ElementID) == "" {
		return nil
	}
	anchor, err := validateAnchorInput(b.Anchor)
	if err != nil {
		anchor = "center"
	}
	return &WhiteboardArrowBinding{
		ElementID: strings.TrimSpace(b.ElementID),
		Anchor:    anchor,
	}
}

func wbReadArrowhead(m map[string]json.RawMessage, primary, alias, fallback string) string {
	for _, key := range []string{primary, alias} {
		raw, ok := m[key]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "arrow":
				return "arrow"
			case "none":
				return "none"
			}
		}
		var b bool
		if json.Unmarshal(raw, &b) == nil {
			if b {
				return "arrow"
			}
			return "none"
		}
	}
	return fallback
}

// --- Pure-Go Vector SVG & Thumbnail Renderer (Mote Palette, Zero GUI Dependency) ---

func renderWhiteboardThumbnailSVGFromDoc(doc parsedSceneDoc, notesByID map[string]NoteSummary) string {
	if len(doc.Elements) == 0 {
		return ""
	}
	svg := renderWhiteboardSceneSVG(doc, false, 28, false, notesByID)
	const maxThumbBytes = 200 * 1024
	if len(svg) <= maxThumbBytes {
		if validated, err := validateWhiteboardThumbnailSVG(svg); err == nil {
			return validated
		}
	}
	light := make([]WhiteboardElement, 0, len(doc.Elements))
	for _, el := range doc.Elements {
		if el.Type != "pen" {
			light = append(light, el)
			if len(light) >= 120 {
				break
			}
		}
	}
	if len(light) == 0 {
		return ""
	}
	trimmed := parsedSceneDoc{Version: doc.Version, Viewport: doc.Viewport, Elements: light}
	out := renderWhiteboardSceneSVG(trimmed, false, 28, false, notesByID)
	if len(out) > maxThumbBytes {
		return ""
	}
	if validated, err := validateWhiteboardThumbnailSVG(out); err == nil {
		return validated
	}
	return ""
}

func renderWhiteboardSceneSVG(doc parsedSceneDoc, dark bool, pad float64, includeBg bool, notesByID map[string]NoteSummary) string {
	if pad <= 0 {
		pad = 32
	}
	bgHex := "#f8f8f7"
	if dark {
		bgHex = "#19191b"
	}

	bounds, ok := wbSceneBounds(doc.Elements)
	if !ok || len(doc.Elements) == 0 {
		const w, h = 480, 300
		var b strings.Builder
		fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d">`, w, h, w, h)
		if includeBg {
			fmt.Fprintf(&b, `<rect x="0" y="0" width="%d" height="%d" fill="%s"/>`, w, h, bgHex)
		}
		b.WriteString(`</svg>`)
		return b.String()
	}

	vx := bounds.x - pad
	vy := bounds.y - pad
	vw := math.Max(80, bounds.w+pad*2)
	vh := math.Max(60, bounds.h+pad*2)

	byID := indexWBElements(doc.Elements)

	ordered := make([]WhiteboardElement, 0, len(doc.Elements))
	for _, el := range doc.Elements {
		if el.Type == "frame" {
			ordered = append(ordered, el)
		}
	}
	for _, el := range doc.Elements {
		if el.Type != "frame" {
			ordered = append(ordered, el)
		}
	}

	var b strings.Builder
	b.Grow(len(ordered)*256 + 256)
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="%.1f %.1f %.1f %.1f" width="%d" height="%d">`,
		vx, vy, vw, vh, int(math.Round(vw)), int(math.Round(vh)))
	if includeBg {
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`, vx, vy, vw, vh, bgHex)
	}
	for _, el := range ordered {
		writeWBElementSVG(&b, el, dark, byID, notesByID)
	}
	b.WriteString(`</svg>`)
	return b.String()
}

func writeWBElementSVG(b *strings.Builder, el WhiteboardElement, dark bool, byID map[string]WhiteboardElement, notesByID map[string]NoteSummary) {
	stroke := resolveWBStrokeHex(dark, el.StrokeColor)
	fill := resolveWBFillHex(dark, el.FillColor)
	sw := math.Max(0.5, el.StrokeWidth)
	op := wbClampFloat(el.Opacity, 0.05, 1)
	dashAttr := ""
	if el.StrokeStyle == "dashed" {
		dashAttr = ` stroke-dasharray="8 6"`
	}
	opAttr := ""
	if op < 0.999 {
		opAttr = fmt.Sprintf(` opacity="%.2f"`, op)
	}

	const fontFamily = `-apple-system, BlinkMacSystemFont, "PingFang SC", "Helvetica Neue", sans-serif`
	inkHex := "#1f2329"
	mutedHex := "#6b7280"
	subtleHex := "#787f8a"
	borderHex := "#e5e5e5"
	cardBorderHex := "#dcdcdc"
	cardBgHex := "#ffffff"
	cardSubtleHex := "#f3f4f6"
	accentHex := "#336df4"
	if dark {
		inkHex = "#f4f4f5"
		mutedHex = "#a1a1aa"
		subtleHex = "#8e8e98"
		borderHex = "#3a3a40"
		cardBorderHex = "#3f3f46"
		cardBgHex = "#232326"
		cardSubtleHex = "#2c2c30"
		accentHex = "#60a5fa"
	}

	shapeTextHex := wbTextColorForFill(dark, fill, inkHex)

	switch el.Type {
	case "frame":
		frameBg := "rgba(255,255,255,0.45)"
		if dark {
			frameBg = "rgba(38,38,38,0.45)"
		}
		if el.FillColor != "" && el.FillColor != "transparent" {
			frameBg = fill
		}
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="%s" stroke="%s" stroke-width="1.25" stroke-dasharray="6 4"/>`,
			el.X, el.Y, el.Width, el.Height, frameBg, borderHex)
		title := strings.TrimSpace(el.Title)
		if title == "" {
			title = "Frame"
		}
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="12" font-weight="600" fill="%s">%s</text>`,
			el.X+6, el.Y-8, escapeWBSVGAttr(fontFamily), mutedHex, escapeWBSVGText(title))
		b.WriteString(`</g>`)

	case "rect":
		cr := 12.0
		if el.CornerRadius != nil {
			cr = math.Max(0, *el.CornerRadius)
		}
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="%.1f" fill="%s" stroke="%s" stroke-width="%.1f"%s/>`,
			el.X, el.Y, el.Width, el.Height, cr, fill, stroke, sw, dashAttr)
		if strings.TrimSpace(el.Text) != "" {
			fs := wbElementFontSize(el, 14)
			writeWBCenteredMultilineSVGText(b, el.Text, el.X+el.Width/2, el.Y+el.Height/2, el.Width-20, fs, shapeTextHex, fontFamily)
		}
		b.WriteString(`</g>`)

	case "ellipse":
		cx := el.X + el.Width/2
		cy := el.Y + el.Height/2
		rx := math.Max(1, el.Width/2)
		ry := math.Max(1, el.Height/2)
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<ellipse cx="%.1f" cy="%.1f" rx="%.1f" ry="%.1f" fill="%s" stroke="%s" stroke-width="%.1f"%s/>`,
			cx, cy, rx, ry, fill, stroke, sw, dashAttr)
		if strings.TrimSpace(el.Text) != "" {
			fs := wbElementFontSize(el, 14)
			writeWBCenteredMultilineSVGText(b, el.Text, cx, cy, el.Width*0.72, fs, shapeTextHex, fontFamily)
		}
		b.WriteString(`</g>`)

	case "diamond":
		cx := el.X + el.Width/2
		cy := el.Y + el.Height/2
		pts := fmt.Sprintf("%.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f",
			cx, el.Y, el.X+el.Width, cy, cx, el.Y+el.Height, el.X, cy)
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<polygon points="%s" fill="%s" stroke="%s" stroke-width="%.1f" stroke-linejoin="round"%s/>`,
			pts, fill, stroke, sw, dashAttr)
		if strings.TrimSpace(el.Text) != "" {
			fs := wbElementFontSize(el, 14)
			writeWBCenteredMultilineSVGText(b, el.Text, cx, cy, el.Width*0.58, fs, shapeTextHex, fontFamily)
		}
		b.WriteString(`</g>`)

	case "sticky":
		bg, border, textHex := resolveWBStickyToneHex(dark, el.Tone)
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="10" fill="rgba(15,23,42,0.08)"/>`,
			el.X+1, el.Y+3, el.Width, el.Height)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="10" fill="%s" stroke="%s" stroke-width="1"/>`,
			el.X, el.Y, el.Width, el.Height, bg, border)
		if strings.TrimSpace(el.Text) != "" {
			fs := wbElementFontSize(el, 14)
			writeWBTopLeftMultilineSVGText(b, el.Text, el.X+14, el.Y+18, el.Width-28, el.Height-28, fs, textHex, fontFamily)
		}
		b.WriteString(`</g>`)

	case "text":
		if strings.TrimSpace(el.Text) == "" {
			return
		}
		fs := wbElementFontSize(el, 16)
		fmt.Fprintf(b, `<g%s>`, opAttr)
		writeWBTopLeftMultilineSVGText(b, el.Text, el.X+4, el.Y+4, math.Max(40, el.Width-8), math.Max(fs*1.5, el.Height), fs, stroke, fontFamily)
		b.WriteString(`</g>`)

	case "pen":
		if len(el.Points) == 0 {
			return
		}
		if len(el.Points) == 1 {
			cx := el.X + el.Points[0].X
			cy := el.Y + el.Points[0].Y
			fmt.Fprintf(b, `<circle cx="%.1f" cy="%.1f" r="%.1f" fill="%s"%s/>`, cx, cy, math.Max(1.5, sw*0.8), stroke, opAttr)
			return
		}
		var pathBuf strings.Builder
		fmt.Fprintf(&pathBuf, "M %.1f %.1f", el.X+el.Points[0].X, el.Y+el.Points[0].Y)
		for _, pt := range el.Points[1:] {
			fmt.Fprintf(&pathBuf, " L %.1f %.1f", el.X+pt.X, el.Y+pt.Y)
		}
		fmt.Fprintf(b, `<path d="%s" fill="none" stroke="%s" stroke-width="%.1f" stroke-linecap="round" stroke-linejoin="round"%s%s/>`,
			pathBuf.String(), stroke, sw, dashAttr, opAttr)

	case "arrow", "line":
		start, end := resolveWBConnectorEndpoints(el, byID)
		var orthoPts []WhiteboardPoint
		fmt.Fprintf(b, `<g%s>`, opAttr)
		if el.Routing == "orthogonal" {
			orthoPts = wbResolveConnectorOrthoPoints(el, byID)
			d := wbBuildRoundedOrthoSVGPathD(orthoPts, 6.0)
			fmt.Fprintf(b, `<path d="%s" fill="none" stroke="%s" stroke-width="%.1f" stroke-linecap="round" stroke-linejoin="round"%s/>`,
				d, stroke, sw, dashAttr)
		} else if el.Routing == "curved" {
			ctrl := wbConnectorControlPoint(start, end, el.Routing)
			fmt.Fprintf(b, `<path d="M %.1f %.1f Q %.1f %.1f %.1f %.1f" fill="none" stroke="%s" stroke-width="%.1f" stroke-linecap="round" stroke-linejoin="round"%s/>`,
				start.X, start.Y, ctrl.X, ctrl.Y, end.X, end.Y, stroke, sw, dashAttr)
		} else {
			fmt.Fprintf(b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%.1f" stroke-linecap="round"%s/>`,
				start.X, start.Y, end.X, end.Y, stroke, sw, dashAttr)
		}
		if el.StartArrowhead == "arrow" {
			var tan WhiteboardPoint
			if el.Routing == "orthogonal" && len(orthoPts) >= 2 {
				tan = wbOrthoConnectorTangent(orthoPts, true)
			} else {
				tan = wbConnectorTangent(start, end, el.Routing, true)
			}
			writeWBSVGArrowhead(b, start, tan, sw, stroke)
		}
		if el.EndArrowhead == "arrow" {
			var tan WhiteboardPoint
			if el.Routing == "orthogonal" && len(orthoPts) >= 2 {
				tan = wbOrthoConnectorTangent(orthoPts, false)
			} else {
				tan = wbConnectorTangent(start, end, el.Routing, false)
			}
			writeWBSVGArrowhead(b, end, tan, sw, stroke)
		}
		if strings.TrimSpace(el.Label) != "" {
			labelText := strings.TrimSpace(el.Label)
			estW := math.Max(36, wbMeasureApproxTextWidth(labelText, 11.5)+16)
			estH := 24.0
			var center WhiteboardPoint
			if el.Routing == "orthogonal" && len(orthoPts) >= 2 {
				center = wbOrthoConnectorLabelPosition(orthoPts, estW, estH, el.StartArrowhead == "arrow", el.EndArrowhead == "arrow")
			} else {
				center = wbConnectorLabelPosition(
					start, end, el.Routing, estW, estH,
					el.StartArrowhead == "arrow",
					el.EndArrowhead == "arrow",
				)
			}
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="6" fill="%s" stroke="%s" stroke-width="1"/>`,
				center.X-estW/2, center.Y-estH/2, estW, estH, cardBgHex, cardBorderHex)
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="11.5" fill="%s">%s</text>`,
				center.X, center.Y, escapeWBSVGAttr(fontFamily), inkHex, escapeWBSVGText(labelText))
		}
		b.WriteString(`</g>`)

	case "image":
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="10" fill="%s" stroke="%s" stroke-width="1"/>`,
			el.X, el.Y, el.Width, el.Height, cardSubtleHex, cardBorderHex)
		caption := strings.TrimSpace(el.Alt)
		if caption == "" {
			caption = "Image"
		}
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="12" fill="%s">%s</text>`,
			el.X+el.Width/2, el.Y+el.Height/2, escapeWBSVGAttr(fontFamily), subtleHex, escapeWBSVGText(wbTruncateRunes(caption, 24)))
		b.WriteString(`</g>`)

	case "noteCard":
		title := strings.TrimSpace(el.Title)
		folderPath := strings.TrimSpace(el.FolderPath)
		excerpt := strings.TrimSpace(el.Excerpt)
		if notesByID != nil {
			if live, ok := notesByID[el.NoteID]; ok {
				if strings.TrimSpace(live.Title) != "" {
					title = strings.TrimSpace(live.Title)
				}
				if strings.TrimSpace(live.FolderPath) != "" {
					folderPath = strings.TrimSpace(live.FolderPath)
				}
				if strings.TrimSpace(live.Excerpt) != "" {
					excerpt = strings.TrimSpace(live.Excerpt)
				}
			}
		}
		if title == "" {
			title = "Untitled"
		}
		fmt.Fprintf(b, `<g%s>`, opAttr)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="rgba(15,23,42,0.06)"/>`,
			el.X+1, el.Y+2, el.Width, el.Height)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="12" fill="%s" stroke="%s" stroke-width="1"/>`,
			el.X, el.Y, el.Width, el.Height, cardBgHex, cardBorderHex)
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="3" height="20" rx="1.5" fill="%s"/>`,
			el.X+12, el.Y+14, accentHex)
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="14" font-weight="600" fill="%s">%s</text>`,
			el.X+22, el.Y+29, escapeWBSVGAttr(fontFamily), inkHex, escapeWBSVGText(wbTruncateRunes(title, 26)))
		bodyY := el.Y + 48
		if folderPath != "" {
			fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="11" fill="%s">%s</text>`,
				el.X+14, bodyY, escapeWBSVGAttr(fontFamily), subtleHex, escapeWBSVGText(wbTruncateRunes(folderPath, 34)))
			bodyY += 18
		}
		if excerpt != "" {
			writeWBTopLeftMultilineSVGText(b, excerpt, el.X+14, bodyY, el.Width-28, math.Max(20, el.Y+el.Height-bodyY-12), 12, mutedHex, fontFamily)
		}
		b.WriteString(`</g>`)
	}
}

func wbSceneBounds(elements []WhiteboardElement) (rectBox, bool) {
	if len(elements) == 0 {
		return rectBox{}, false
	}
	byID := indexWBElements(elements)
	first := wbElementBounds(elements[0], byID)
	minX, minY := first.x, first.y
	maxX, maxY := first.x+first.w, first.y+first.h
	for _, el := range elements[1:] {
		b := wbElementBounds(el, byID)
		if b.x < minX {
			minX = b.x
		}
		if b.y < minY {
			minY = b.y
		}
		if b.x+b.w > maxX {
			maxX = b.x + b.w
		}
		if b.y+b.h > maxY {
			maxY = b.y + b.h
		}
	}
	return rectBox{x: minX, y: minY, w: math.Max(1, maxX-minX), h: math.Max(1, maxY-minY)}, true
}

func wbElementBounds(el WhiteboardElement, byID map[string]WhiteboardElement) rectBox {
	if el.Type == "arrow" || el.Type == "line" {
		start, end := resolveWBConnectorEndpoints(el, byID)
		minX := math.Min(start.X, end.X)
		minY := math.Min(start.Y, end.Y)
		maxX := math.Max(start.X, end.X)
		maxY := math.Max(start.Y, end.Y)
		var orthoPts []WhiteboardPoint
		if el.Routing == "orthogonal" {
			orthoPts = wbResolveConnectorOrthoPoints(el, byID)
			for _, pt := range orthoPts {
				minX = math.Min(minX, pt.X)
				minY = math.Min(minY, pt.Y)
				maxX = math.Max(maxX, pt.X)
				maxY = math.Max(maxY, pt.Y)
			}
		} else if el.Routing == "curved" {
			mid := wbConnectorMidpoint(start, end, el.Routing)
			minX = math.Min(minX, mid.X)
			minY = math.Min(minY, mid.Y)
			maxX = math.Max(maxX, mid.X)
			maxY = math.Max(maxY, mid.Y)
		}
		if lbl := strings.TrimSpace(el.Label); lbl != "" {
			lw := math.Max(36, wbMeasureApproxTextWidth(lbl, 11.5)+16)
			lh := 24.0
			var lc WhiteboardPoint
			if el.Routing == "orthogonal" && len(orthoPts) >= 2 {
				lc = wbOrthoConnectorLabelPosition(orthoPts, lw, lh, el.StartArrowhead == "arrow", el.EndArrowhead == "arrow")
			} else {
				lc = wbConnectorLabelPosition(start, end, el.Routing, lw, lh, el.StartArrowhead == "arrow", el.EndArrowhead == "arrow")
			}
			minX = math.Min(minX, lc.X-lw/2)
			minY = math.Min(minY, lc.Y-lh/2)
			maxX = math.Max(maxX, lc.X+lw/2)
			maxY = math.Max(maxY, lc.Y+lh/2)
		}
		pad := math.Max(6, el.StrokeWidth*2)
		return rectBox{
			x: minX - pad,
			y: minY - pad,
			w: math.Max(1, maxX-minX+pad*2),
			h: math.Max(1, maxY-minY+pad*2),
		}
	}
	if el.Type == "pen" && len(el.Points) > 0 {
		minX, maxX := el.X+el.Points[0].X, el.X+el.Points[0].X
		minY, maxY := el.Y+el.Points[0].Y, el.Y+el.Points[0].Y
		for _, pt := range el.Points[1:] {
			wx, wy := el.X+pt.X, el.Y+pt.Y
			if wx < minX {
				minX = wx
			}
			if wx > maxX {
				maxX = wx
			}
			if wy < minY {
				minY = wy
			}
			if wy > maxY {
				maxY = wy
			}
		}
		pad := math.Max(4, el.StrokeWidth*1.5)
		return rectBox{
			x: minX - pad,
			y: minY - pad,
			w: math.Max(2, maxX-minX+pad*2),
			h: math.Max(2, maxY-minY+pad*2),
		}
	}
	return rectBox{x: el.X, y: el.Y, w: math.Max(1, el.Width), h: math.Max(1, el.Height)}
}

func resolveWBConnectorEndpoints(el WhiteboardElement, byID map[string]WhiteboardElement) (WhiteboardPoint, WhiteboardPoint) {
	start := WhiteboardPoint{X: el.X, Y: el.Y}
	end := WhiteboardPoint{X: el.X + el.Width, Y: el.Y + el.Height}
	if el.StartPoint != nil {
		start = *el.StartPoint
	}
	if el.EndPoint != nil {
		end = *el.EndPoint
	}
	if el.StartBinding != nil {
		if target, ok := byID[el.StartBinding.ElementID]; ok {
			start = getWBElementAnchorPoint(target, el.StartBinding.Anchor)
		}
	}
	if el.EndBinding != nil {
		if target, ok := byID[el.EndBinding.ElementID]; ok {
			end = getWBElementAnchorPoint(target, el.EndBinding.Anchor)
		}
	}
	return start, end
}

func wbConnectorControlPoint(start, end WhiteboardPoint, routing string) WhiteboardPoint {
	mx := (start.X + end.X) * 0.5
	my := (start.Y + end.Y) * 0.5
	if routing != "curved" {
		return WhiteboardPoint{X: mx, Y: my}
	}
	dx := end.X - start.X
	dy := end.Y - start.Y
	dist := math.Hypot(dx, dy)
	if dist < 1e-3 {
		return WhiteboardPoint{X: mx, Y: my}
	}
	bend := math.Min(80, dist*0.22)
	nx := -dy / dist
	ny := dx / dist
	return WhiteboardPoint{X: mx + nx*bend, Y: my + ny*bend}
}

func wbConnectorMidpoint(start, end WhiteboardPoint, routing string) WhiteboardPoint {
	if routing != "curved" {
		return WhiteboardPoint{X: (start.X + end.X) * 0.5, Y: (start.Y + end.Y) * 0.5}
	}
	ctrl := wbConnectorControlPoint(start, end, routing)
	return WhiteboardPoint{
		X: 0.25*start.X + 0.5*ctrl.X + 0.25*end.X,
		Y: 0.25*start.Y + 0.5*ctrl.Y + 0.25*end.Y,
	}
}

func wbConnectorTangent(start, end WhiteboardPoint, routing string, atStart bool) WhiteboardPoint {
	var dx, dy float64
	if routing == "curved" {
		ctrl := wbConnectorControlPoint(start, end, routing)
		if atStart {
			dx, dy = start.X-ctrl.X, start.Y-ctrl.Y
		} else {
			dx, dy = end.X-ctrl.X, end.Y-ctrl.Y
		}
	} else {
		if atStart {
			dx, dy = start.X-end.X, start.Y-end.Y
		} else {
			dx, dy = end.X-start.X, end.Y-start.Y
		}
	}
	l := math.Hypot(dx, dy)
	if l < 1e-6 {
		return WhiteboardPoint{X: 1, Y: 0}
	}
	return WhiteboardPoint{X: dx / l, Y: dy / l}
}

func wbConnectorLabelPosition(start, end WhiteboardPoint, routing string, labelW, labelH float64, hasStartHead, hasEndHead bool) WhiteboardPoint {
	mid := wbConnectorMidpoint(start, end, routing)
	dx := end.X - start.X
	dy := end.Y - start.Y
	dist := math.Hypot(dx, dy)
	if dist < 1e-3 {
		return mid
	}
	ux, uy := dx/dist, dy/dist
	nx, ny := -uy, ux
	if routing != "curved" && ny > 0 {
		nx, ny = -nx, -ny
	}
	headMargin := 16.0
	if hasStartHead {
		headMargin += 18.0
	}
	if hasEndHead {
		headMargin += 18.0
	}
	chordSpan := math.Abs(ux)*labelW + math.Abs(uy)*labelH
	if dist < chordSpan+headMargin {
		normalSpan := math.Abs(nx)*labelW + math.Abs(ny)*labelH
		shift := normalSpan*0.5 + 10.0
		return WhiteboardPoint{X: mid.X + nx*shift, Y: mid.Y + ny*shift}
	}
	if routing == "curved" {
		return WhiteboardPoint{X: mid.X + nx*6.0, Y: mid.Y + ny*6.0}
	}
	return mid
}

func writeWBSVGArrowhead(b *strings.Builder, tip, unitTangent WhiteboardPoint, sw float64, stroke string) {
	headLen := math.Max(10, sw*4.2)
	angle := math.Atan2(unitTangent.Y, unitTangent.X)
	spread := 0.45
	x1 := tip.X - headLen*math.Cos(angle-spread)
	y1 := tip.Y - headLen*math.Sin(angle-spread)
	x2 := tip.X - headLen*math.Cos(angle+spread)
	y2 := tip.Y - headLen*math.Sin(angle+spread)
	fmt.Fprintf(b, `<path d="M %.1f %.1f L %.1f %.1f L %.1f %.1f" fill="none" stroke="%s" stroke-width="%.1f" stroke-linecap="round" stroke-linejoin="round"/>`,
		x1, y1, tip.X, tip.Y, x2, y2, stroke, sw)
}

const wbOrthoStubDistance = 24.0

func wbPointDistance(a, b WhiteboardPoint) float64 {
	return math.Hypot(b.X-a.X, b.Y-a.Y)
}

func wbOrthoAnchorNormal(anchor string, pt, toward WhiteboardPoint, box *rectBox) (dx, dy float64, explicit bool) {
	switch anchor {
	case "right":
		return 1, 0, true
	case "left":
		return -1, 0, true
	case "bottom":
		return 0, 1, true
	case "top":
		return 0, -1, true
	}
	if box != nil {
		if math.Abs(pt.X-(box.x+box.w)) <= 1.5 {
			return 1, 0, true
		}
		if math.Abs(pt.X-box.x) <= 1.5 {
			return -1, 0, true
		}
		if math.Abs(pt.Y-(box.y+box.h)) <= 1.5 {
			return 0, 1, true
		}
		if math.Abs(pt.Y-box.y) <= 1.5 {
			return 0, -1, true
		}
	}
	if math.Abs(toward.X-pt.X) >= math.Abs(toward.Y-pt.Y) {
		if toward.X >= pt.X {
			return 1, 0, false
		}
		return -1, 0, false
	}
	if toward.Y >= pt.Y {
		return 0, 1, false
	}
	return 0, -1, false
}

func wbCollapseOrthogonalPoints(in []WhiteboardPoint) []WhiteboardPoint {
	if len(in) <= 2 {
		out := make([]WhiteboardPoint, len(in))
		copy(out, in)
		return out
	}
	pts := make([]WhiteboardPoint, 0, len(in))
	for _, p := range in {
		if len(pts) == 0 || wbPointDistance(pts[len(pts)-1], p) >= 0.5 {
			pts = append(pts, p)
		}
	}
	if len(pts) <= 2 {
		if len(pts) == 1 {
			return []WhiteboardPoint{in[0], in[len(in)-1]}
		}
		return pts
	}
	for {
		changed := false
		next := make([]WhiteboardPoint, 0, len(pts))
		next = append(next, pts[0])
		for i := 1; i < len(pts)-1; i++ {
			a := next[len(next)-1]
			b := pts[i]
			c := pts[i+1]
			sameX := math.Abs(a.X-b.X) < 0.5 && math.Abs(b.X-c.X) < 0.5
			sameY := math.Abs(a.Y-b.Y) < 0.5 && math.Abs(b.Y-c.Y) < 0.5
			if sameX || sameY {
				changed = true
				continue
			}
			next = append(next, b)
		}
		next = append(next, pts[len(pts)-1])
		pts = next
		if !changed || len(pts) <= 2 {
			break
		}
	}
	for i := 1; i < len(pts)-1; i++ {
		if math.Abs(pts[i].X-pts[i-1].X) < 0.5 {
			pts[i].X = pts[i-1].X
		}
		if math.Abs(pts[i].Y-pts[i-1].Y) < 0.5 {
			pts[i].Y = pts[i-1].Y
		}
	}
	return pts
}

func wbOrthoSegmentHitsBox(a, b WhiteboardPoint, box *rectBox, pad float64) bool {
	if box == nil || box.w <= 0 || box.h <= 0 {
		return false
	}
	bx0 := box.x - pad
	by0 := box.y - pad
	bx1 := box.x + box.w + pad
	by1 := box.y + box.h + pad
	if bx1 <= bx0 || by1 <= by0 {
		return false
	}
	minX := math.Min(a.X, b.X)
	maxX := math.Max(a.X, b.X)
	minY := math.Min(a.Y, b.Y)
	maxY := math.Max(a.Y, b.Y)
	if math.Abs(a.Y-b.Y) < 0.5 {
		y := (a.Y + b.Y) * 0.5
		return y > by0 && y < by1 && maxX > bx0 && minX < bx1
	}
	if math.Abs(a.X-b.X) < 0.5 {
		x := (a.X + b.X) * 0.5
		return x > bx0 && x < bx1 && maxY > by0 && minY < by1
	}
	return maxX > bx0 && minX < bx1 && maxY > by0 && minY < by1
}

func wbResolveConnectorOrthoPoints(el WhiteboardElement, byID map[string]WhiteboardElement) []WhiteboardPoint {
	start, end := resolveWBConnectorEndpoints(el, byID)
	var startAnchor, endAnchor string
	var startBounds, endBounds *rectBox
	if el.StartBinding != nil {
		startAnchor = el.StartBinding.Anchor
		if byID != nil {
			if target, ok := byID[el.StartBinding.ElementID]; ok {
				b := rectBox{x: target.X, y: target.Y, w: math.Max(1, target.Width), h: math.Max(1, target.Height)}
				startBounds = &b
			}
		}
	}
	if el.EndBinding != nil {
		endAnchor = el.EndBinding.Anchor
		if byID != nil {
			if target, ok := byID[el.EndBinding.ElementID]; ok {
				b := rectBox{x: target.X, y: target.Y, w: math.Max(1, target.Width), h: math.Max(1, target.Height)}
				endBounds = &b
			}
		}
	}
	return wbComputeOrthogonalConnectorPoints(start, end, startAnchor, endAnchor, startBounds, endBounds)
}

func wbComputeOrthogonalConnectorPoints(
	start, end WhiteboardPoint,
	startAnchor, endAnchor string,
	startBounds, endBounds *rectBox,
) []WhiteboardPoint {
	if wbPointDistance(start, end) < 1.0 {
		return []WhiteboardPoint{start, end}
	}

	sdx, sdy, sExp := wbOrthoAnchorNormal(startAnchor, start, end, startBounds)
	edx, edy, eExp := wbOrthoAnchorNormal(endAnchor, end, start, endBounds)

	if !sExp && !eExp && startBounds == nil && endBounds == nil {
		if math.Abs(start.X-end.X) < 0.5 || math.Abs(start.Y-end.Y) < 0.5 {
			return []WhiteboardPoint{start, end}
		}
		if math.Abs(end.X-start.X) >= math.Abs(end.Y-start.Y) {
			mx := (start.X + end.X) * 0.5
			return wbCollapseOrthogonalPoints([]WhiteboardPoint{start, {X: mx, Y: start.Y}, {X: mx, Y: end.Y}, end})
		}
		my := (start.Y + end.Y) * 0.5
		return wbCollapseOrthogonalPoints([]WhiteboardPoint{start, {X: start.X, Y: my}, {X: end.X, Y: my}, end})
	}

	p1 := WhiteboardPoint{X: start.X + sdx*wbOrthoStubDistance, Y: start.Y + sdy*wbOrthoStubDistance}
	if startBounds != nil {
		switch {
		case sdx > 0:
			p1 = WhiteboardPoint{X: math.Max(start.X, startBounds.x+startBounds.w) + wbOrthoStubDistance, Y: start.Y}
		case sdx < 0:
			p1 = WhiteboardPoint{X: math.Min(start.X, startBounds.x) - wbOrthoStubDistance, Y: start.Y}
		case sdy > 0:
			p1 = WhiteboardPoint{X: start.X, Y: math.Max(start.Y, startBounds.y+startBounds.h) + wbOrthoStubDistance}
		case sdy < 0:
			p1 = WhiteboardPoint{X: start.X, Y: math.Min(start.Y, startBounds.y) - wbOrthoStubDistance}
		}
	}

	p2 := WhiteboardPoint{X: end.X + edx*wbOrthoStubDistance, Y: end.Y + edy*wbOrthoStubDistance}
	if endBounds != nil {
		switch {
		case edx > 0:
			p2 = WhiteboardPoint{X: math.Max(end.X, endBounds.x+endBounds.w) + wbOrthoStubDistance, Y: end.Y}
		case edx < 0:
			p2 = WhiteboardPoint{X: math.Min(end.X, endBounds.x) - wbOrthoStubDistance, Y: end.Y}
		case edy > 0:
			p2 = WhiteboardPoint{X: end.X, Y: math.Max(end.Y, endBounds.y+endBounds.h) + wbOrthoStubDistance}
		case edy < 0:
			p2 = WhiteboardPoint{X: end.X, Y: math.Min(end.Y, endBounds.y) - wbOrthoStubDistance}
		}
	}

	if sdx == 1 && edx == -1 && end.X > start.X && end.X-start.X < 2*wbOrthoStubDistance {
		mx := (start.X + end.X) * 0.5
		p1.X, p2.X = mx, mx
	} else if sdx == -1 && edx == 1 && start.X > end.X && start.X-end.X < 2*wbOrthoStubDistance {
		mx := (start.X + end.X) * 0.5
		p1.X, p2.X = mx, mx
	} else if sdy == 1 && edy == -1 && end.Y > start.Y && end.Y-start.Y < 2*wbOrthoStubDistance {
		my := (start.Y + end.Y) * 0.5
		p1.Y, p2.Y = my, my
	} else if sdy == -1 && edy == 1 && start.Y > end.Y && start.Y-end.Y < 2*wbOrthoStubDistance {
		my := (start.Y + end.Y) * 0.5
		p1.Y, p2.Y = my, my
	}

	candXs := make([]float64, 0, 12)
	candYs := make([]float64, 0, 12)
	candXs = append(candXs, (p1.X+p2.X)*0.5, p1.X, p2.X)
	candYs = append(candYs, (p1.Y+p2.Y)*0.5, p1.Y, p2.Y)
	if startBounds != nil {
		candXs = append(candXs, startBounds.x-wbOrthoStubDistance, startBounds.x+startBounds.w+wbOrthoStubDistance)
		candYs = append(candYs, startBounds.y-wbOrthoStubDistance, startBounds.y+startBounds.h+wbOrthoStubDistance)
	}
	if endBounds != nil {
		candXs = append(candXs, endBounds.x-wbOrthoStubDistance, endBounds.x+endBounds.w+wbOrthoStubDistance)
		candYs = append(candYs, endBounds.y-wbOrthoStubDistance, endBounds.y+endBounds.h+wbOrthoStubDistance)
	}
	if startBounds != nil && endBounds != nil {
		minL := math.Min(startBounds.x, endBounds.x) - wbOrthoStubDistance
		maxR := math.Max(startBounds.x+startBounds.w, endBounds.x+endBounds.w) + wbOrthoStubDistance
		minT := math.Min(startBounds.y, endBounds.y) - wbOrthoStubDistance
		maxB := math.Max(startBounds.y+startBounds.h, endBounds.y+endBounds.h) + wbOrthoStubDistance
		candXs = append(candXs, minL, maxR)
		candYs = append(candYs, minT, maxB)
		if startBounds.x+startBounds.w < endBounds.x {
			candXs = append(candXs, (startBounds.x+startBounds.w+endBounds.x)*0.5)
		} else if endBounds.x+endBounds.w < startBounds.x {
			candXs = append(candXs, (endBounds.x+endBounds.w+startBounds.x)*0.5)
		}
		if startBounds.y+startBounds.h < endBounds.y {
			candYs = append(candYs, (startBounds.y+startBounds.h+endBounds.y)*0.5)
		} else if endBounds.y+endBounds.h < startBounds.y {
			candYs = append(candYs, (endBounds.y+endBounds.h+startBounds.y)*0.5)
		}
	}

	var best []WhiteboardPoint
	bestScore := math.MaxFloat64

	evaluate := func(raw []WhiteboardPoint) {
		pts := wbCollapseOrthogonalPoints(raw)
		if len(pts) < 2 {
			return
		}
		for i := 1; i < len(pts); i++ {
			if math.Abs(pts[i].X-pts[i-1].X) >= 0.5 && math.Abs(pts[i].Y-pts[i-1].Y) >= 0.5 {
				return
			}
		}

		badDirs := 0
		if sExp || startBounds != nil {
			v0x := pts[1].X - pts[0].X
			v0y := pts[1].Y - pts[0].Y
			if v0x*sdx+v0y*sdy <= 0.5 {
				badDirs++
			}
		}
		if eExp || endBounds != nil {
			n := len(pts)
			vnx := pts[n-1].X - pts[n-2].X
			vny := pts[n-1].Y - pts[n-2].Y
			if vnx*(-edx)+vny*(-edy) <= 0.5 {
				badDirs++
			}
		}

		boxHits := 0
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			if i == 1 {
				if wbOrthoSegmentHitsBox(a, b, startBounds, -2.0) {
					boxHits++
				}
				if wbOrthoSegmentHitsBox(a, b, endBounds, 4.0) {
					if !(len(pts) == 2 && !wbOrthoSegmentHitsBox(a, b, endBounds, -2.0)) {
						boxHits++
					}
				}
			} else if i == len(pts)-1 {
				if wbOrthoSegmentHitsBox(a, b, startBounds, 4.0) {
					boxHits++
				}
				if wbOrthoSegmentHitsBox(a, b, endBounds, -2.0) {
					boxHits++
				}
			} else {
				if wbOrthoSegmentHitsBox(a, b, startBounds, 4.0) {
					boxHits++
				}
				if wbOrthoSegmentHitsBox(a, b, endBounds, 4.0) {
					boxHits++
				}
			}
		}

		totalLen := 0.0
		for i := 1; i < len(pts); i++ {
			totalLen += wbPointDistance(pts[i-1], pts[i])
		}
		bends := len(pts) - 2
		score := float64(badDirs)*1e7 + float64(boxHits)*1e5 + totalLen + float64(bends)*28.0
		if score < bestScore {
			bestScore = score
			best = pts
		}
	}

	if math.Abs(p1.X-p2.X) < 0.5 || math.Abs(p1.Y-p2.Y) < 0.5 {
		evaluate([]WhiteboardPoint{start, p1, p2, end})
	}
	evaluate([]WhiteboardPoint{start, p1, {X: p2.X, Y: p1.Y}, p2, end})
	evaluate([]WhiteboardPoint{start, p1, {X: p1.X, Y: p2.Y}, p2, end})

	for _, cx := range candXs {
		evaluate([]WhiteboardPoint{start, p1, {X: cx, Y: p1.Y}, {X: cx, Y: p2.Y}, p2, end})
	}
	for _, cy := range candYs {
		evaluate([]WhiteboardPoint{start, p1, {X: p1.X, Y: cy}, {X: p2.X, Y: cy}, p2, end})
	}
	for _, cx := range candXs {
		for _, cy := range candYs {
			evaluate([]WhiteboardPoint{start, p1, {X: cx, Y: p1.Y}, {X: cx, Y: cy}, {X: p2.X, Y: cy}, p2, end})
			evaluate([]WhiteboardPoint{start, p1, {X: p1.X, Y: cy}, {X: cx, Y: cy}, {X: cx, Y: p2.Y}, p2, end})
		}
	}

	if len(best) >= 2 {
		return best
	}
	mx := (start.X + end.X) * 0.5
	return wbCollapseOrthogonalPoints([]WhiteboardPoint{start, {X: mx, Y: start.Y}, {X: mx, Y: end.Y}, end})
}

func wbPolylineMidpoint(pts []WhiteboardPoint) WhiteboardPoint {
	if len(pts) == 0 {
		return WhiteboardPoint{}
	}
	if len(pts) == 1 {
		return pts[0]
	}
	total := 0.0
	for i := 1; i < len(pts); i++ {
		total += wbPointDistance(pts[i-1], pts[i])
	}
	if total < 1e-6 {
		return pts[0]
	}
	half := total * 0.5
	acc := 0.0
	for i := 1; i < len(pts); i++ {
		seg := wbPointDistance(pts[i-1], pts[i])
		if acc+seg >= half && seg > 1e-6 {
			t := (half - acc) / seg
			return WhiteboardPoint{
				X: pts[i-1].X + (pts[i].X-pts[i-1].X)*t,
				Y: pts[i-1].Y + (pts[i].Y-pts[i-1].Y)*t,
			}
		}
		acc += seg
	}
	return pts[len(pts)-1]
}

func wbOrthoConnectorTangent(pts []WhiteboardPoint, atStart bool) WhiteboardPoint {
	if len(pts) < 2 {
		return WhiteboardPoint{X: 1, Y: 0}
	}
	var dx, dy float64
	if atStart {
		dx = pts[0].X - pts[1].X
		dy = pts[0].Y - pts[1].Y
	} else {
		n := len(pts)
		dx = pts[n-1].X - pts[n-2].X
		dy = pts[n-1].Y - pts[n-2].Y
	}
	l := math.Hypot(dx, dy)
	if l < 1e-6 {
		return WhiteboardPoint{X: 1, Y: 0}
	}
	return WhiteboardPoint{X: dx / l, Y: dy / l}
}

func wbOrthoConnectorLabelPosition(pts []WhiteboardPoint, labelW, labelH float64, hasStartHead, hasEndHead bool) WhiteboardPoint {
	if len(pts) < 2 {
		if len(pts) == 1 {
			return pts[0]
		}
		return WhiteboardPoint{}
	}
	mid := wbPolylineMidpoint(pts)
	total := 0.0
	for i := 1; i < len(pts); i++ {
		total += wbPointDistance(pts[i-1], pts[i])
	}
	headMargin := 16.0
	if hasStartHead {
		headMargin += 18.0
	}
	if hasEndHead {
		headMargin += 18.0
	}
	if total < math.Max(labelW, labelH)+headMargin {
		return WhiteboardPoint{X: mid.X, Y: mid.Y - (labelH*0.5 + 10.0)}
	}
	return mid
}

func wbBuildRoundedOrthoSVGPathD(pts []WhiteboardPoint, cornerRadius float64) string {
	if len(pts) == 0 {
		return ""
	}
	var d strings.Builder
	fmt.Fprintf(&d, "M %.1f %.1f", pts[0].X, pts[0].Y)
	if len(pts) == 1 {
		return d.String()
	}
	if cornerRadius <= 0 || len(pts) == 2 {
		for i := 1; i < len(pts); i++ {
			fmt.Fprintf(&d, " L %.1f %.1f", pts[i].X, pts[i].Y)
		}
		return d.String()
	}
	for i := 1; i < len(pts)-1; i++ {
		prev := pts[i-1]
		cur := pts[i]
		next := pts[i+1]
		d1 := wbPointDistance(prev, cur)
		d2 := wbPointDistance(cur, next)
		r := math.Min(cornerRadius, math.Min(d1, d2)*0.45)
		if r < 1.0 || d1 < 1e-3 || d2 < 1e-3 {
			fmt.Fprintf(&d, " L %.1f %.1f", cur.X, cur.Y)
			continue
		}
		inPt := WhiteboardPoint{
			X: cur.X - (cur.X-prev.X)/d1*r,
			Y: cur.Y - (cur.Y-prev.Y)/d1*r,
		}
		outPt := WhiteboardPoint{
			X: cur.X + (next.X-cur.X)/d2*r,
			Y: cur.Y + (next.Y-cur.Y)/d2*r,
		}
		fmt.Fprintf(&d, " L %.1f %.1f Q %.1f %.1f %.1f %.1f",
			inPt.X, inPt.Y, cur.X, cur.Y, outPt.X, outPt.Y)
	}
	last := pts[len(pts)-1]
	fmt.Fprintf(&d, " L %.1f %.1f", last.X, last.Y)
	return d.String()
}

func wbParseHexRGB(raw string) (uint8, uint8, uint8, bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "#") {
		return 0, 0, 0, false
	}
	hex := s[1:]
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	if len(hex) != 6 {
		return 0, 0, 0, false
	}
	var r, g, b uint8
	if _, err := fmt.Sscanf(hex, "%02x%02x%02x", &r, &g, &b); err != nil {
		return 0, 0, 0, false
	}
	return r, g, b, true
}

func wbRelativeLuminance(r, g, b uint8) float64 {
	toLin := func(v uint8) float64 {
		c := float64(v) / 255.0
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*toLin(r) + 0.7152*toLin(g) + 0.0722*toLin(b)
}

func wbRGBToHSL(r, g, b uint8) (float64, float64, float64) {
	rn, gn, bn := float64(r)/255.0, float64(g)/255.0, float64(b)/255.0
	mx := math.Max(rn, math.Max(gn, bn))
	mn := math.Min(rn, math.Min(gn, bn))
	l := (mx + mn) / 2.0
	if mx == mn {
		return 0, 0, l
	}
	d := mx - mn
	var s float64
	if l > 0.5 {
		s = d / (2.0 - mx - mn)
	} else {
		s = d / (mx + mn)
	}
	var h float64
	switch mx {
	case rn:
		h = (gn - bn) / d
		if gn < bn {
			h += 6
		}
	case gn:
		h = (bn-rn)/d + 2
	default:
		h = (rn-gn)/d + 4
	}
	return h / 6.0, s, l
}

func wbHSLToHex(h, s, l float64) string {
	hue2rgb := func(p, q, t float64) float64 {
		if t < 0 {
			t += 1
		}
		if t > 1 {
			t -= 1
		}
		if t < 1.0/6.0 {
			return p + (q-p)*6*t
		}
		if t < 0.5 {
			return q
		}
		if t < 2.0/3.0 {
			return p + (q-p)*(2.0/3.0-t)*6
		}
		return p
	}
	var r, g, b float64
	if s == 0 {
		r, g, b = l, l, l
	} else {
		var q float64
		if l < 0.5 {
			q = l * (1 + s)
		} else {
			q = l + s - l*s
		}
		p := 2*l - q
		r = hue2rgb(p, q, h+1.0/3.0)
		g = hue2rgb(p, q, h)
		b = hue2rgb(p, q, h-1.0/3.0)
	}
	clampByte := func(v float64) uint8 {
		n := math.Round(v * 255.0)
		if n < 0 {
			return 0
		}
		if n > 255 {
			return 255
		}
		return uint8(n)
	}
	return fmt.Sprintf("#%02x%02x%02x", clampByte(r), clampByte(g), clampByte(b))
}

func wbAdaptStrokeHexForDark(hex string) (string, bool) {
	r, g, b, ok := wbParseHexRGB(hex)
	if !ok || wbRelativeLuminance(r, g, b) >= 0.16 {
		return "", false
	}
	h, s, l := wbRGBToHSL(r, g, b)
	if s < 0.22 {
		if l < 0.22 {
			return "#e5e7eb", true
		}
		return "#cbd5e1", true
	}
	liftedL := wbClampFloat(0.68+(0.28-math.Min(0.28, l))*0.25, 0.64, 0.78)
	liftedS := wbClampFloat(s, 0.56, 0.88)
	return wbHSLToHex(h, liftedS, liftedL), true
}

func wbAdaptFillHexForDark(hex string) (string, bool) {
	r, g, b, ok := wbParseHexRGB(hex)
	if !ok || wbRelativeLuminance(r, g, b) <= 0.72 {
		return "", false
	}
	h, s, _ := wbRGBToHSL(r, g, b)
	if s < 0.14 {
		return "#23262e", true
	}
	darkS := wbClampFloat(s*0.42, 0.22, 0.42)
	return wbHSLToHex(h, darkS, 0.20), true
}

func wbTextColorForFill(dark bool, resolvedFill, defaultInk string) string {
	if r, g, b, ok := wbParseHexRGB(resolvedFill); ok {
		if wbRelativeLuminance(r, g, b) > 0.50 {
			return "#1f2329"
		}
		return "#f4f4f5"
	}
	return defaultInk
}

func resolveWBStrokeHex(dark bool, raw string) string {
	c := strings.ToLower(strings.TrimSpace(raw))
	switch c {
	case "", "ink", "default", "black",
		"#000", "#000000", "#0a0a0a", "#111", "#111111", "#111827", "#0f172a",
		"#171717", "#18181b", "#191919", "#1e293b", "#1f2329",
		"#222", "#222222", "#262626", "#27272a", "#333", "#333333", "#334155", "#374151":
		if dark {
			return "#f4f4f5"
		}
		return "#1f2329"
	case "paper", "white", "#fff", "#ffffff":
		if dark {
			return "#23262e"
		}
		return "#ffffff"
	}
	// Resolve semantic stroke tokens consistently with the desktop Canvas palette
	switch c {
	case "tint-gray", "gray", "grey", "slate", "#64748b":
		if dark {
			return "#94a3b8"
		}
		return "#64748b"
	case "tint-blue", "blue", "#336df4":
		if dark {
			return "#60a5fa"
		}
		return "#336df4"
	case "tint-green", "green", "emerald", "#10b981":
		if dark {
			return "#34d399"
		}
		return "#10b981"
	case "tint-amber", "amber", "orange", "yellow", "#d97706":
		if dark {
			return "#fbbf24"
		}
		return "#d97706"
	case "tint-rose", "rose", "red", "pink", "#e11d48":
		if dark {
			return "#fb7185"
		}
		return "#e11d48"
	case "tint-violet", "violet", "purple", "#7c3aed":
		if dark {
			return "#a78bfa"
		}
		return "#7c3aed"
	}
	if hex, ok := sanitizeHexColor(c); ok {
		if dark {
			if adapted, changed := wbAdaptStrokeHexForDark(hex); changed {
				return adapted
			}
		}
		return hex
	}
	if dark {
		return "#f4f4f5"
	}
	return "#1f2329"
}

func resolveWBFillHex(dark bool, raw string) string {
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" || c == "transparent" || c == "none" {
		return "none"
	}
	switch c {
	case "white", "#ffffff", "#fff", "#fafafa", "#f9f9f9", "#f9fafb", "#f8fafc", "#f8f8f7", "#f4f4f5", "#f3f4f6", "#f1f5f9":
		c = "paper"
	case "#f2f3f5":
		c = "tint-gray"
	case "#edf3ff", "#dbeafe", "#eff6ff":
		c = "tint-blue"
	case "#eaf7f0", "#dcfce7", "#ecfdf5":
		c = "tint-green"
	case "#fcf4e3", "#fef3c7", "#fef9c3", "#ffffde":
		c = "tint-amber"
	case "#fcecef", "#fce7f3", "#ffe4e6":
		c = "tint-rose"
	case "#f3effd", "#f3e8ff", "#ede9fe", "#ececff":
		c = "tint-violet"
	}
	if dark {
		switch c {
		case "paper":
			return "#232326"
		case "tint-gray":
			return "#2c2d31"
		case "tint-blue":
			return "#1e2c44"
		case "tint-green":
			return "#1c3328"
		case "tint-amber":
			return "#382f1e"
		case "tint-rose":
			return "#3a2229"
		case "tint-violet":
			return "#2c233f"
		}
	} else {
		switch c {
		case "paper":
			return "#ffffff"
		case "tint-gray":
			return "#f2f3f5"
		case "tint-blue":
			return "#edf3ff"
		case "tint-green":
			return "#eaf7f0"
		case "tint-amber":
			return "#fcf4e3"
		case "tint-rose":
			return "#fcecef"
		case "tint-violet":
			return "#f3effd"
		}
	}
	if hex, ok := sanitizeHexColor(c); ok {
		if dark {
			if adapted, changed := wbAdaptFillHexForDark(hex); changed {
				return adapted
			}
		}
		return hex
	}
	return "none"
}

func resolveWBStickyToneHex(dark bool, tone string) (bg, border, text string) {
	t := strings.ToLower(strings.TrimSpace(tone))
	if dark {
		switch t {
		case "mint":
			return "#1e362a", "#315744", "#c5edd6"
		case "sky":
			return "#1d2f45", "#314f73", "#c7e0fc"
		case "rose":
			return "#3e222a", "#633743", "#f7cad3"
		case "sand":
			return "#312e29", "#4e4941", "#e6dfd3"
		default:
			return "#3c341d", "#5d502b", "#f5e7b5"
		}
	}
	switch t {
	case "mint":
		return "#dff5e8", "#b2dfc6", "#193b29"
	case "sky":
		return "#e1effd", "#b5d4f5", "#1a3454"
	case "rose":
		return "#fce6ea", "#efc0c9", "#4c1d28"
	case "sand":
		return "#f3efe6", "#dcd5c6", "#332f28"
	default:
		return "#fdf4cf", "#e8d896", "#3f3415"
	}
}

func sanitizeHexColor(raw string) (string, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	switch len(s) {
	case 3:
		r, err1 := strconv.ParseUint(s[0:1]+s[0:1], 16, 8)
		g, err2 := strconv.ParseUint(s[1:2]+s[1:2], 16, 8)
		b, err3 := strconv.ParseUint(s[2:3]+s[2:3], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return "", false
		}
		return fmt.Sprintf("#%02x%02x%02x", r, g, b), true
	case 6:
		r, err1 := strconv.ParseUint(s[0:2], 16, 8)
		g, err2 := strconv.ParseUint(s[2:4], 16, 8)
		b, err3 := strconv.ParseUint(s[4:6], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return "", false
		}
		return fmt.Sprintf("#%02x%02x%02x", r, g, b), true
	default:
		return "", false
	}
}

func wbElementFontSize(el WhiteboardElement, fallback float64) float64 {
	if el.FontSize != nil && *el.FontSize > 0 {
		return *el.FontSize
	}
	return fallback
}

func wbApproxRuneWidth(r rune, fontSize float64) float64 {
	if r >= 0x2E80 {
		return fontSize * 1.10
	}
	if r == ' ' || r == 'i' || r == 'l' || r == '1' || r == '.' || r == ',' || r == '/' || r == ':' {
		return fontSize * 0.40
	}
	return fontSize * 0.62
}

func wbMeasureApproxTextWidth(s string, fontSize float64) float64 {
	var total float64
	for _, r := range s {
		total += wbApproxRuneWidth(r, fontSize)
	}
	return total
}

func wbWrapTextLines(text string, maxW, fontSize float64) []string {
	if maxW < fontSize {
		maxW = fontSize * 4
	}
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(rawLines))
	for _, raw := range rawLines {
		if raw == "" {
			out = append(out, "")
			continue
		}
		words := strings.Fields(raw)
		if len(words) <= 1 {
			var cur strings.Builder
			var curW float64
			for _, r := range raw {
				rw := wbApproxRuneWidth(r, fontSize)
				if curW+rw > maxW && cur.Len() > 0 {
					out = append(out, strings.TrimRight(cur.String(), " \t"))
					cur.Reset()
					curW = 0
				}
				cur.WriteRune(r)
				curW += rw
			}
			if cur.Len() > 0 {
				out = append(out, strings.TrimRight(cur.String(), " \t"))
			}
			continue
		}
		spaceW := wbApproxRuneWidth(' ', fontSize)
		var cur strings.Builder
		var curW float64
		for _, w := range words {
			ww := wbMeasureApproxTextWidth(w, fontSize)
			if cur.Len() == 0 {
				cur.WriteString(w)
				curW = ww
			} else if curW+spaceW+ww <= maxW {
				cur.WriteByte(' ')
				cur.WriteString(w)
				curW += spaceW + ww
			} else {
				out = append(out, cur.String())
				cur.Reset()
				cur.WriteString(w)
				curW = ww
			}
		}
		if cur.Len() > 0 {
			out = append(out, cur.String())
		}
	}
	return out
}

func writeWBCenteredMultilineSVGText(b *strings.Builder, text string, cx, cy, maxW, fontSize float64, color, fontFamily string) {
	lines := wbWrapTextLines(text, maxW, fontSize)
	if len(lines) == 0 {
		return
	}
	lineH := fontSize * 1.4
	startY := cy - float64(len(lines)-1)*lineH/2
	for i, line := range lines {
		y := startY + float64(i)*lineH
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="central" font-family="%s" font-size="%.1f" fill="%s">%s</text>`,
			cx, y, escapeWBSVGAttr(fontFamily), fontSize, color, escapeWBSVGText(line))
	}
}

func writeWBTopLeftMultilineSVGText(b *strings.Builder, text string, x, y, maxW, maxH, fontSize float64, color, fontFamily string) {
	lines := wbWrapTextLines(text, maxW, fontSize)
	if len(lines) == 0 {
		return
	}
	lineH := fontSize * 1.45
	maxLines := max(1, int(math.Floor(maxH/lineH)))
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[maxLines-1] = wbTruncateRunes(lines[maxLines-1], max(2, len([]rune(lines[maxLines-1]))))
	}
	for i, line := range lines {
		ly := y + fontSize + float64(i)*lineH
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="%s" font-size="%.1f" fill="%s">%s</text>`,
			x, ly, escapeWBSVGAttr(fontFamily), fontSize, color, escapeWBSVGText(line))
	}
}

func wbTruncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return "…"
	}
	return strings.TrimRight(string(r[:maxRunes-1]), " \t.…") + "…"
}

var wbSVGSchemeTextRe = regexp.MustCompile(`(?i)\b(javascript|vbscript)(\s*:)`)
var wbSVGDataHTMLTextRe = regexp.MustCompile(`(?i)\b(data)(\s*:\s*text/html)`)

func escapeWBSVGText(s string) string {
	safe := wbSVGSchemeTextRe.ReplaceAllString(s, "$1\u200b$2")
	safe = wbSVGDataHTMLTextRe.ReplaceAllString(safe, "$1\u200b$2")
	escaped := html.EscapeString(safe)
	escaped = strings.ReplaceAll(escaped, "=", "&#61;")
	return escaped
}

func escapeWBSVGAttr(s string) string {
	return html.EscapeString(s)
}
