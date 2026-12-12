package whiteboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
)

const (
	// SceneVersion is the canonical SceneJSON schema version compatible with backend & CLI.
	SceneVersion = 1

	MinZoom  = 0.15
	MaxZoom  = 4.0
	GridSize = 16.0

	NoteCardCompactWidth          = 280.0
	NoteCardCompactHeight         = 160.0
	NoteCardExpandedMinWidth      = 400.0
	NoteCardExpandedMinHeight     = 320.0
	NoteCardExpandedDefaultWidth  = 420.0
	NoteCardExpandedDefaultHeight = 360.0
)

// Point represents a 2D coordinate in world or local DIP space.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// RectBounds represents an axis-aligned rectangle in world coordinates.
type RectBounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Viewport describes camera pan offset (screen pixels) and zoom scale.
type Viewport struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

// Tool identifies the currently active interactive tool in the top toolbar.
type Tool string

const (
	ToolSelect   Tool = "select"
	ToolHand     Tool = "hand"
	ToolPen      Tool = "pen"
	ToolRect     Tool = "rect"
	ToolEllipse  Tool = "ellipse"
	ToolDiamond  Tool = "diamond"
	ToolSticky   Tool = "sticky"
	ToolArrow    Tool = "arrow"
	ToolLine     Tool = "line"
	ToolText     Tool = "text"
	ToolFrame    Tool = "frame"
	ToolImage    Tool = "image"
	ToolNoteCard Tool = "noteCard"
	ToolEraser   Tool = "eraser"
)

// ElementType identifies one of the 11 native whiteboard element types in SceneJSON v1.
type ElementType string

const (
	ElementRect     ElementType = "rect"
	ElementEllipse  ElementType = "ellipse"
	ElementDiamond  ElementType = "diamond"
	ElementFrame    ElementType = "frame"
	ElementSticky   ElementType = "sticky"
	ElementText     ElementType = "text"
	ElementPen      ElementType = "pen"
	ElementArrow    ElementType = "arrow"
	ElementLine     ElementType = "line"
	ElementImage    ElementType = "image"
	ElementNoteCard ElementType = "noteCard"
)

// AnchorPosition names one of the 5 magnetic connector attachment points on bindable elements.
type AnchorPosition string

const (
	AnchorTop    AnchorPosition = "top"
	AnchorRight  AnchorPosition = "right"
	AnchorBottom AnchorPosition = "bottom"
	AnchorLeft   AnchorPosition = "left"
	AnchorCenter AnchorPosition = "center"
)

// ArrowBinding links a connector endpoint to a bindable element anchor.
type ArrowBinding struct {
	ElementID string         `json:"elementId"`
	Anchor    AnchorPosition `json:"anchor"`
}

// StickyTone selects one of the 5 Mote paper sticky note color palettes.
type StickyTone string

const (
	StickySun  StickyTone = "sun"
	StickyMint StickyTone = "mint"
	StickySky  StickyTone = "sky"
	StickyRose StickyTone = "rose"
	StickySand StickyTone = "sand"
)

// StrokeStyle specifies solid or dashed stroke rendering.
type StrokeStyle string

const (
	StrokeSolid  StrokeStyle = "solid"
	StrokeDashed StrokeStyle = "dashed"
)

// ConnectorRouting selects straight, smoothly curved, or orthogonal elbow connector routing.
type ConnectorRouting string

const (
	RoutingStraight   ConnectorRouting = "straight"
	RoutingCurved     ConnectorRouting = "curved"
	RoutingOrthogonal ConnectorRouting = "orthogonal"
)

// NormalizeConnectorRouting normalizes raw connector routing names to straight, curved, or orthogonal.
func NormalizeConnectorRouting(raw string) ConnectorRouting {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "curved":
		return RoutingCurved
	case "orthogonal", "elbow", "ortho":
		return RoutingOrthogonal
	default:
		return RoutingStraight
	}
}

// ArrowheadType specifies whether a connector endpoint renders an arrowhead.
type ArrowheadType string

const (
	ArrowheadArrow ArrowheadType = "arrow"
	ArrowheadNone  ArrowheadType = "none"
)

// NoteCardDisplayMode selects compact summary or live-editable expanded note card presentation.
type NoteCardDisplayMode string

const (
	NoteCardCompact  NoteCardDisplayMode = "compact"
	NoteCardExpanded NoteCardDisplayMode = "expanded"
)

// PenPoint represents a pressure-sensitive ink sample relative to a pen element's (x, y).
// Encodes as [x, y, pressure] (or [x, y] when pressure was omitted).
type PenPoint struct {
	X           float64
	Y           float64
	Pressure    float64
	HasPressure bool
}

func (p PenPoint) MarshalJSON() ([]byte, error) {
	x := round2(p.X)
	y := round2(p.Y)
	buf := make([]byte, 0, 32)
	buf = append(buf, '[')
	buf = strconv.AppendFloat(buf, x, 'f', -1, 64)
	buf = append(buf, ',')
	buf = strconv.AppendFloat(buf, y, 'f', -1, 64)
	if p.HasPressure {
		pr := round3(clampFloat(p.Pressure, 0, 1))
		buf = append(buf, ',')
		buf = strconv.AppendFloat(buf, pr, 'f', -1, 64)
	}
	buf = append(buf, ']')
	return buf, nil
}

func (p *PenPoint) UnmarshalJSON(data []byte) error {
	var nums []float64
	if err := json.Unmarshal(data, &nums); err != nil {
		return err
	}
	if len(nums) < 2 {
		return fmt.Errorf("pen point requires at least 2 coordinates")
	}
	p.X = finiteOr(nums[0], 0)
	p.Y = finiteOr(nums[1], 0)
	if len(nums) >= 3 && !math.IsNaN(nums[2]) && !math.IsInf(nums[2], 0) {
		p.Pressure = clampFloat(nums[2], 0, 1)
		p.HasPressure = true
	} else {
		p.Pressure = 0.5
		p.HasPressure = false
	}
	return nil
}

// Element represents any of the 11 SceneJSON v1 whiteboard elements while preserving
// unknown extension fields across load/save cycles.
type Element struct {
	ID          string      `json:"id"`
	Type        ElementType `json:"type"`
	X           float64     `json:"x"`
	Y           float64     `json:"y"`
	Width       float64     `json:"width"`
	Height      float64     `json:"height"`
	StrokeColor string      `json:"strokeColor"`
	FillColor   string      `json:"fillColor"`
	StrokeWidth float64     `json:"strokeWidth"`
	StrokeStyle StrokeStyle `json:"strokeStyle"`
	Opacity     float64     `json:"opacity"`
	FontSize    *float64    `json:"fontSize,omitempty"`
	GroupID     string      `json:"groupId,omitempty"`
	Locked      bool        `json:"locked,omitempty"`

	// Shape & text fields (rect, ellipse, diamond, sticky, text)
	CornerRadius *float64   `json:"cornerRadius,omitempty"`
	Text         string     `json:"text,omitempty"`
	Tone         StickyTone `json:"tone,omitempty"`

	// Frame & NoteCard title
	Title string `json:"title,omitempty"`

	// Pen stroke points (stored relative to x, y)
	Points []PenPoint `json:"points,omitempty"`

	// Connector fields (arrow, line)
	StartPoint     Point            `json:"startPoint,omitempty"`
	EndPoint       Point            `json:"endPoint,omitempty"`
	StartBinding   *ArrowBinding    `json:"startBinding,omitempty"`
	EndBinding     *ArrowBinding    `json:"endBinding,omitempty"`
	Routing        ConnectorRouting `json:"routing,omitempty"`
	Label          string           `json:"label,omitempty"`
	StartArrowhead ArrowheadType    `json:"startArrowhead,omitempty"`
	EndArrowhead   ArrowheadType    `json:"endArrowhead,omitempty"`

	// Image fields (CAS sha256)
	SHA256        string `json:"sha256,omitempty"`
	Alt           string `json:"alt,omitempty"`
	NaturalWidth  *int   `json:"naturalWidth,omitempty"`
	NaturalHeight *int   `json:"naturalHeight,omitempty"`

	// NoteCard fields
	NoteID      string              `json:"noteId,omitempty"`
	FolderPath  string              `json:"folderPath,omitempty"`
	Excerpt     string              `json:"excerpt,omitempty"`
	DisplayMode NoteCardDisplayMode `json:"displayMode,omitempty"`

	// Extra preserves unknown JSON keys for forward/cross-client compatibility.
	Extra map[string]json.RawMessage `json:"-"`

	// geomVersion is a process-unique monotonic tag bumped when this element's geometry
	// mutates (preserved across pure (x, y) translations of ElementPen because cached pen
	// paths live in local element coordinates). Zero indicates an unstamped external struct.
	geomVersion uint64 `json:"-"`
}

var nextElemGeomVer atomic.Uint64

func nextElementGeomVersion() uint64 {
	return nextElemGeomVer.Add(1)
}

func (e *Element) bumpGeomVersion() {
	if e != nil {
		e.geomVersion = nextElementGeomVersion()
	}
}

func stampSceneGeomVersions(elems []Element) {
	for i := range elems {
		if elems[i].geomVersion == 0 {
			elems[i].geomVersion = nextElementGeomVersion()
		}
	}
}

// Scene represents the full SceneJSON v1 document.
type Scene struct {
	Version  int                        `json:"version"`
	Viewport Viewport                   `json:"viewport"`
	Elements []Element                  `json:"elements"`
	Extra    map[string]json.RawMessage `json:"-"`
}

// DefaultScene returns a fresh empty SceneJSON v1 scene.
func DefaultScene() Scene {
	return Scene{
		Version:  SceneVersion,
		Viewport: Viewport{X: 0, Y: 0, Zoom: 1},
		Elements: []Element{},
	}
}

var nextElemIDSeq atomic.Uint64

// NewElementID generates a short, collision-resistant element ID with prefix.
func NewElementID(prefix string) string {
	clean := strings.TrimSpace(prefix)
	if clean == "" {
		clean = "el"
	}
	idHex := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
	seq := nextElemIDSeq.Add(1) & 0xffff
	if len(idHex) >= 8 {
		return fmt.Sprintf("%s_%s%04x", clean, idHex[len(idHex)-8:], seq)
	}
	return fmt.Sprintf("%s_%s%04x", clean, idHex, seq)
}

var knownSceneKeys = map[string]struct{}{
	"version":  {},
	"viewport": {},
	"elements": {},
}

var knownElementKeys = map[string]struct{}{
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
	"groupId":        {},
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

type sceneWire struct {
	Version  int       `json:"version"`
	Viewport Viewport  `json:"viewport"`
	Elements []Element `json:"elements"`
}

func hasUnknownKeys(extra map[string]json.RawMessage, known map[string]struct{}) bool {
	for k := range extra {
		if _, ok := known[k]; !ok {
			return true
		}
	}
	return false
}

func (s Scene) MarshalJSON() ([]byte, error) {
	ver := s.Version
	if ver <= 0 {
		ver = SceneVersion
	}
	vp := s.Viewport
	vp.X = finiteOr(vp.X, 0)
	vp.Y = finiteOr(vp.Y, 0)
	vp.Zoom = ClampZoom(vp.Zoom)
	elems := s.Elements
	if elems == nil {
		elems = []Element{}
	}
	if !hasUnknownKeys(s.Extra, knownSceneKeys) {
		return json.Marshal(sceneWire{
			Version:  ver,
			Viewport: vp,
			Elements: elems,
		})
	}
	out := make(map[string]any, len(s.Extra)+3)
	for k, v := range s.Extra {
		if _, known := knownSceneKeys[k]; !known {
			out[k] = v
		}
	}
	out["version"] = ver
	out["viewport"] = vp
	out["elements"] = elems
	return json.Marshal(out)
}

func (s *Scene) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*s = DefaultScene()
		return nil
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil {
		return err
	}
	res := DefaultScene()
	if rawVer, ok := rawMap["version"]; ok {
		var ver int
		if json.Unmarshal(rawVer, &ver) == nil && ver > 0 {
			res.Version = ver
		}
	}
	if rawVP, ok := rawMap["viewport"]; ok {
		var vp Viewport
		if json.Unmarshal(rawVP, &vp) == nil {
			res.Viewport = Viewport{
				X:    finiteOr(vp.X, 0),
				Y:    finiteOr(vp.Y, 0),
				Zoom: ClampZoom(finiteOr(vp.Zoom, 1)),
			}
		}
	}
	if rawElems, ok := rawMap["elements"]; ok {
		var items []json.RawMessage
		if json.Unmarshal(rawElems, &items) == nil {
			res.Elements = make([]Element, 0, len(items))
			for _, item := range items {
				var el Element
				if err := json.Unmarshal(item, &el); err == nil && isSupportedElementType(el.Type) {
					res.Elements = append(res.Elements, el)
				}
			}
		}
	}
	for k, v := range rawMap {
		if _, known := knownSceneKeys[k]; !known {
			if res.Extra == nil {
				res.Extra = make(map[string]json.RawMessage)
			}
			res.Extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	*s = res
	return nil
}

type elementBaseWire struct {
	ID          string      `json:"id"`
	Type        ElementType `json:"type"`
	X           float64     `json:"x"`
	Y           float64     `json:"y"`
	Width       float64     `json:"width"`
	Height      float64     `json:"height"`
	StrokeColor string      `json:"strokeColor"`
	FillColor   string      `json:"fillColor"`
	StrokeWidth float64     `json:"strokeWidth"`
	StrokeStyle StrokeStyle `json:"strokeStyle"`
	Opacity     float64     `json:"opacity"`
	FontSize    *float64    `json:"fontSize,omitempty"`
	GroupID     string      `json:"groupId,omitempty"`
	Locked      bool        `json:"locked,omitempty"`
}

type rectElementWire struct {
	elementBaseWire
	CornerRadius float64 `json:"cornerRadius"`
	Text         string  `json:"text"`
}

type textBodyElementWire struct {
	elementBaseWire
	Text string `json:"text"`
}

type frameElementWire struct {
	elementBaseWire
	Title string `json:"title"`
}

type stickyElementWire struct {
	elementBaseWire
	Tone StickyTone `json:"tone"`
	Text string     `json:"text"`
}

type penElementWire struct {
	elementBaseWire
	Points []PenPoint `json:"points"`
}

type connectorElementWire struct {
	elementBaseWire
	StartPoint     Point            `json:"startPoint"`
	EndPoint       Point            `json:"endPoint"`
	StartBinding   *ArrowBinding    `json:"startBinding"`
	EndBinding     *ArrowBinding    `json:"endBinding"`
	Routing        ConnectorRouting `json:"routing"`
	Label          string           `json:"label"`
	StartArrowhead ArrowheadType    `json:"startArrowhead"`
	EndArrowhead   ArrowheadType    `json:"endArrowhead"`
}

type imageElementWire struct {
	elementBaseWire
	SHA256        string `json:"sha256"`
	Alt           string `json:"alt,omitempty"`
	NaturalWidth  *int   `json:"naturalWidth,omitempty"`
	NaturalHeight *int   `json:"naturalHeight,omitempty"`
}

type noteCardElementWire struct {
	elementBaseWire
	NoteID      string              `json:"noteId"`
	Title       string              `json:"title"`
	FolderPath  string              `json:"folderPath"`
	Excerpt     string              `json:"excerpt"`
	DisplayMode NoteCardDisplayMode `json:"displayMode"`
}

func (e Element) normalizedBaseWire() elementBaseWire {
	id := strings.TrimSpace(e.ID)
	if id == "" {
		id = NewElementID(string(e.Type))
	}
	strokeColor := e.StrokeColor
	if strokeColor == "" {
		strokeColor = "ink"
	}
	fillColor := e.FillColor
	if fillColor == "" {
		if e.Type == ElementNoteCard {
			fillColor = "paper"
		} else {
			fillColor = "transparent"
		}
	}
	strokeWidth := finiteOr(e.StrokeWidth, 2)
	if strokeWidth <= 0 {
		strokeWidth = 2
	}
	strokeStyle := e.StrokeStyle
	if strokeStyle != StrokeDashed {
		strokeStyle = StrokeSolid
	}
	var fontSize *float64
	if e.FontSize != nil && *e.FontSize > 0 {
		fontSize = e.FontSize
	}
	return elementBaseWire{
		ID:          id,
		Type:        e.Type,
		X:           finiteOr(e.X, 0),
		Y:           finiteOr(e.Y, 0),
		Width:       math.Max(1, finiteOr(e.Width, 1)),
		Height:      math.Max(1, finiteOr(e.Height, 1)),
		StrokeColor: strokeColor,
		FillColor:   fillColor,
		StrokeWidth: strokeWidth,
		StrokeStyle: strokeStyle,
		Opacity:     clampFloat(finiteOr(e.Opacity, 1), 0.05, 1),
		FontSize:    fontSize,
		GroupID:     strings.TrimSpace(e.GroupID),
		Locked:      e.Locked,
	}
}

func (e Element) normalizedConnectorHeadAndRouting() (ConnectorRouting, ArrowheadType, ArrowheadType) {
	routing := NormalizeConnectorRouting(string(e.Routing))
	startHead := e.StartArrowhead
	if startHead != ArrowheadArrow {
		startHead = ArrowheadNone
	}
	endHead := e.EndArrowhead
	if endHead != ArrowheadArrow && endHead != ArrowheadNone {
		if e.Type == ElementArrow {
			endHead = ArrowheadArrow
		} else {
			endHead = ArrowheadNone
		}
	}
	return routing, startHead, endHead
}

func (e Element) MarshalJSON() ([]byte, error) {
	base := e.normalizedBaseWire()
	if !hasUnknownKeys(e.Extra, knownElementKeys) {
		switch e.Type {
		case ElementRect:
			cr := 12.0
			if e.CornerRadius != nil {
				cr = math.Max(0, *e.CornerRadius)
			}
			return json.Marshal(rectElementWire{elementBaseWire: base, CornerRadius: cr, Text: e.Text})
		case ElementEllipse, ElementDiamond, ElementText:
			return json.Marshal(textBodyElementWire{elementBaseWire: base, Text: e.Text})
		case ElementFrame:
			title := e.Title
			if title == "" {
				title = "Frame"
			}
			return json.Marshal(frameElementWire{elementBaseWire: base, Title: title})
		case ElementSticky:
			return json.Marshal(stickyElementWire{elementBaseWire: base, Tone: normalizeStickyTone(e.Tone), Text: e.Text})
		case ElementPen:
			pts := e.Points
			if pts == nil {
				pts = []PenPoint{}
			}
			return json.Marshal(penElementWire{elementBaseWire: base, Points: pts})
		case ElementArrow, ElementLine:
			routing, startHead, endHead := e.normalizedConnectorHeadAndRouting()
			return json.Marshal(connectorElementWire{
				elementBaseWire: base,
				StartPoint:      e.StartPoint,
				EndPoint:        e.EndPoint,
				StartBinding:    e.StartBinding,
				EndBinding:      e.EndBinding,
				Routing:         routing,
				Label:           e.Label,
				StartArrowhead:  startHead,
				EndArrowhead:    endHead,
			})
		case ElementImage:
			var nw, nh *int
			if e.NaturalWidth != nil && *e.NaturalWidth > 0 {
				nw = e.NaturalWidth
			}
			if e.NaturalHeight != nil && *e.NaturalHeight > 0 {
				nh = e.NaturalHeight
			}
			return json.Marshal(imageElementWire{
				elementBaseWire: base,
				SHA256:          strings.ToLower(strings.TrimSpace(e.SHA256)),
				Alt:             e.Alt,
				NaturalWidth:    nw,
				NaturalHeight:   nh,
			})
		case ElementNoteCard:
			mode := e.DisplayMode
			if mode != NoteCardExpanded {
				mode = NoteCardCompact
			}
			title := e.Title
			if title == "" {
				title = "Untitled"
			}
			return json.Marshal(noteCardElementWire{
				elementBaseWire: base,
				NoteID:          e.NoteID,
				Title:           title,
				FolderPath:      e.FolderPath,
				Excerpt:         e.Excerpt,
				DisplayMode:     mode,
			})
		default:
			return json.Marshal(base)
		}
	}

	out := make(map[string]any, len(e.Extra)+21)
	for k, v := range e.Extra {
		if _, known := knownElementKeys[k]; !known {
			out[k] = v
		}
	}
	out["id"] = base.ID
	out["type"] = base.Type
	out["x"] = base.X
	out["y"] = base.Y
	out["width"] = base.Width
	out["height"] = base.Height
	out["strokeColor"] = base.StrokeColor
	out["fillColor"] = base.FillColor
	out["strokeWidth"] = base.StrokeWidth
	out["strokeStyle"] = base.StrokeStyle
	out["opacity"] = base.Opacity
	if base.FontSize != nil {
		out["fontSize"] = *base.FontSize
	}
	if base.GroupID != "" {
		out["groupId"] = base.GroupID
	}
	if base.Locked {
		out["locked"] = true
	}

	switch e.Type {
	case ElementRect:
		cr := 12.0
		if e.CornerRadius != nil {
			cr = math.Max(0, *e.CornerRadius)
		}
		out["cornerRadius"] = cr
		out["text"] = e.Text
	case ElementEllipse, ElementDiamond, ElementText:
		out["text"] = e.Text
	case ElementFrame:
		title := e.Title
		if title == "" {
			title = "Frame"
		}
		out["title"] = title
	case ElementSticky:
		out["tone"] = normalizeStickyTone(e.Tone)
		out["text"] = e.Text
	case ElementPen:
		pts := e.Points
		if pts == nil {
			pts = []PenPoint{}
		}
		out["points"] = pts
	case ElementArrow, ElementLine:
		routing, startHead, endHead := e.normalizedConnectorHeadAndRouting()
		out["startPoint"] = e.StartPoint
		out["endPoint"] = e.EndPoint
		out["startBinding"] = e.StartBinding
		out["endBinding"] = e.EndBinding
		out["routing"] = routing
		out["label"] = e.Label
		out["startArrowhead"] = startHead
		out["endArrowhead"] = endHead
	case ElementImage:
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
	case ElementNoteCard:
		mode := e.DisplayMode
		if mode != NoteCardExpanded {
			mode = NoteCardCompact
		}
		title := e.Title
		if title == "" {
			title = "Untitled"
		}
		out["noteId"] = e.NoteID
		out["title"] = title
		out["folderPath"] = e.FolderPath
		out["excerpt"] = e.Excerpt
		out["displayMode"] = mode
	}

	return json.Marshal(out)
}

type rawArrowBinding struct {
	ElementID string `json:"elementId"`
	Anchor    string `json:"anchor"`
}

type elementFastDecode struct {
	ID             string           `json:"id"`
	Type           ElementType      `json:"type"`
	X              float64          `json:"x"`
	Y              float64          `json:"y"`
	Width          *float64         `json:"width"`
	Height         *float64         `json:"height"`
	StrokeColor    string           `json:"strokeColor"`
	FillColor      string           `json:"fillColor"`
	StrokeWidth    *float64         `json:"strokeWidth"`
	StrokeStyle    string           `json:"strokeStyle"`
	Opacity        *float64         `json:"opacity"`
	FontSize       *float64         `json:"fontSize"`
	GroupID        string           `json:"groupId"`
	Locked         bool             `json:"locked"`
	CornerRadius   *float64         `json:"cornerRadius"`
	Text           string           `json:"text"`
	Tone           string           `json:"tone"`
	Title          *string          `json:"title"`
	Points         []PenPoint       `json:"points"`
	StartPoint     *Point           `json:"startPoint"`
	EndPoint       *Point           `json:"endPoint"`
	StartBinding   *rawArrowBinding `json:"startBinding"`
	EndBinding     *rawArrowBinding `json:"endBinding"`
	Routing        string           `json:"routing"`
	Label          string           `json:"label"`
	StartArrowhead string           `json:"startArrowhead"`
	EndArrowhead   string           `json:"endArrowhead"`
	SHA256         string           `json:"sha256"`
	Alt            string           `json:"alt"`
	NaturalWidth   *int             `json:"naturalWidth"`
	NaturalHeight  *int             `json:"naturalHeight"`
	NoteID         string           `json:"noteId"`
	FolderPath     string           `json:"folderPath"`
	Excerpt        string           `json:"excerpt"`
	DisplayMode    string           `json:"displayMode"`
}

func isCanonicalFastElementKey(key []byte) bool {
	switch string(key) {
	case "id", "type", "x", "y", "width", "height",
		"strokeColor", "fillColor", "strokeWidth", "strokeStyle", "opacity",
		"fontSize", "groupId", "locked", "cornerRadius", "text", "tone", "title",
		"points", "startPoint", "endPoint", "startBinding", "endBinding",
		"routing", "label", "startArrowhead", "endArrowhead",
		"sha256", "alt", "naturalWidth", "naturalHeight",
		"noteId", "folderPath", "excerpt", "displayMode":
		return true
	default:
		return false
	}
}

func skipJSONSpaces(data []byte, i int) int {
	for i < len(data) {
		switch data[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func skipJSONString(data []byte, i int) (int, bool) {
	i++ // consume opening '"'
	for i < len(data) {
		c := data[i]
		if c == '"' {
			return i + 1, true
		}
		if c == '\\' {
			i += 2
			continue
		}
		if c < 0x20 {
			return 0, false
		}
		i++
	}
	return 0, false
}

func skipJSONValue(data []byte, i int) (int, bool) {
	if i >= len(data) {
		return 0, false
	}
	switch data[i] {
	case '"':
		return skipJSONString(data, i)
	case '{', '[':
		depth := 1
		i++
		for i < len(data) && depth > 0 {
			switch data[i] {
			case '"':
				next, ok := skipJSONString(data, i)
				if !ok {
					return 0, false
				}
				i = next
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
			i++
		}
		return i, depth == 0
	default:
		start := i
		for i < len(data) {
			switch data[i] {
			case ' ', '\t', '\r', '\n', ',', '}', ']':
				return i, i > start
			default:
				i++
			}
		}
		return i, i > start
	}
}

// jsonObjectHasOnlyCanonicalElementKeys checks without allocating whether data is a JSON object
// whose top-level keys are all unescaped exact-case canonical SceneJSON v1 element keys (excluding
// legacy aliases and non-binding null values so the fallback map path preserves edge-case semantics).
func jsonObjectHasOnlyCanonicalElementKeys(data []byte) bool {
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return skipJSONSpaces(data, i+1) == len(data)
	}
	for {
		if i >= len(data) || data[i] != '"' {
			return false
		}
		keyStart := i + 1
		i = keyStart
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' || data[i] < 0x20 {
				return false
			}
			i++
		}
		if i >= len(data) {
			return false
		}
		key := data[keyStart:i]
		if !isCanonicalFastElementKey(key) {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		if i >= len(data) {
			return false
		}
		if data[i] == 'n' && string(key) != "startBinding" && string(key) != "endBinding" {
			return false
		}
		next, ok := skipJSONValue(data, i)
		if !ok {
			return false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) {
			return false
		}
		if data[i] == '}' {
			return skipJSONSpaces(data, i+1) == len(data)
		}
		if data[i] != ',' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
	}
}

func parseArrowheadString(raw string, fallback ArrowheadType) ArrowheadType {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "arrow":
		return ArrowheadArrow
	case "none":
		return ArrowheadNone
	default:
		return fallback
	}
}

func normalizeRawBinding(b *rawArrowBinding) *ArrowBinding {
	if b == nil {
		return nil
	}
	id := strings.TrimSpace(b.ElementID)
	if id == "" {
		return nil
	}
	return &ArrowBinding{
		ElementID: id,
		Anchor:    normalizeAnchor(b.Anchor),
	}
}

func (e *Element) unmarshalFast(data []byte) (bool, error) {
	var dec elementFastDecode
	if err := json.Unmarshal(data, &dec); err != nil {
		return false, nil
	}
	if !isSupportedElementType(dec.Type) {
		return true, fmt.Errorf("unsupported element type %q", dec.Type)
	}
	el := Element{
		Type:        dec.Type,
		ID:          strings.TrimSpace(dec.ID),
		X:           finiteOr(dec.X, 0),
		Y:           finiteOr(dec.Y, 0),
		StrokeColor: dec.StrokeColor,
		FillColor:   dec.FillColor,
		StrokeStyle: StrokeSolid,
		GroupID:     strings.TrimSpace(dec.GroupID),
		Locked:      dec.Locked,
	}
	if el.ID == "" {
		el.ID = NewElementID(string(el.Type))
	}
	w := defaultElementWidth(el.Type)
	if dec.Width != nil {
		w = finiteOr(*dec.Width, w)
	}
	el.Width = math.Max(1, w)
	h := defaultElementHeight(el.Type)
	if dec.Height != nil {
		h = finiteOr(*dec.Height, h)
	}
	el.Height = math.Max(1, h)
	if el.StrokeColor == "" {
		el.StrokeColor = "ink"
	}
	if el.FillColor == "" {
		if el.Type == ElementNoteCard {
			el.FillColor = "paper"
		} else {
			el.FillColor = "transparent"
		}
	}
	sw := 2.0
	if dec.StrokeWidth != nil {
		sw = finiteOr(*dec.StrokeWidth, 2)
	}
	el.StrokeWidth = math.Max(0.5, sw)
	if dec.StrokeStyle == "dashed" {
		el.StrokeStyle = StrokeDashed
	}
	op := 1.0
	if dec.Opacity != nil {
		op = finiteOr(*dec.Opacity, 1)
	}
	el.Opacity = clampFloat(op, 0.05, 1)
	if dec.FontSize != nil && !math.IsNaN(*dec.FontSize) && !math.IsInf(*dec.FontSize, 0) && *dec.FontSize > 0 {
		el.FontSize = dec.FontSize
	}

	switch el.Type {
	case ElementRect:
		cr := 12.0
		if dec.CornerRadius != nil {
			cr = math.Max(0, finiteOr(*dec.CornerRadius, 12))
		}
		el.CornerRadius = &cr
		el.Text = dec.Text
	case ElementEllipse, ElementDiamond, ElementText:
		el.Text = dec.Text
	case ElementFrame:
		if dec.Title != nil {
			el.Title = *dec.Title
		} else {
			el.Title = "Frame"
		}
	case ElementSticky:
		el.Tone = normalizeStickyTone(StickyTone(dec.Tone))
		el.Text = dec.Text
	case ElementPen:
		if dec.Points != nil {
			el.Points = dec.Points
		} else {
			el.Points = []PenPoint{}
		}
	case ElementArrow, ElementLine:
		el.StartPoint = Point{X: el.X, Y: el.Y}
		if dec.StartPoint != nil {
			el.StartPoint = Point{
				X: finiteOr(dec.StartPoint.X, el.X),
				Y: finiteOr(dec.StartPoint.Y, el.Y),
			}
		}
		defEndX := el.X + el.Width
		defEndY := el.Y + el.Height
		el.EndPoint = Point{X: defEndX, Y: defEndY}
		if dec.EndPoint != nil {
			el.EndPoint = Point{
				X: finiteOr(dec.EndPoint.X, defEndX),
				Y: finiteOr(dec.EndPoint.Y, defEndY),
			}
		}
		el.StartBinding = normalizeRawBinding(dec.StartBinding)
		el.EndBinding = normalizeRawBinding(dec.EndBinding)
		el.Routing = NormalizeConnectorRouting(dec.Routing)
		el.Label = dec.Label
		el.StartArrowhead = parseArrowheadString(dec.StartArrowhead, ArrowheadNone)
		defaultEnd := ArrowheadNone
		if el.Type == ElementArrow {
			defaultEnd = ArrowheadArrow
		}
		el.EndArrowhead = parseArrowheadString(dec.EndArrowhead, defaultEnd)
	case ElementImage:
		el.SHA256 = strings.ToLower(strings.TrimSpace(dec.SHA256))
		el.Alt = dec.Alt
		if dec.NaturalWidth != nil && *dec.NaturalWidth > 0 {
			el.NaturalWidth = dec.NaturalWidth
		}
		if dec.NaturalHeight != nil && *dec.NaturalHeight > 0 {
			el.NaturalHeight = dec.NaturalHeight
		}
	case ElementNoteCard:
		el.NoteID = dec.NoteID
		if dec.Title != nil {
			el.Title = *dec.Title
		} else {
			el.Title = "Untitled"
		}
		el.FolderPath = dec.FolderPath
		el.Excerpt = dec.Excerpt
		if dec.DisplayMode == "expanded" {
			el.DisplayMode = NoteCardExpanded
		} else {
			el.DisplayMode = NoteCardCompact
		}
	}

	*e = el
	return true, nil
}

func (e *Element) UnmarshalJSON(data []byte) error {
	if jsonObjectHasOnlyCanonicalElementKeys(data) {
		if handled, err := e.unmarshalFast(data); handled {
			return err
		}
	}
	return e.unmarshalWithMap(data)
}

func (e *Element) unmarshalWithMap(data []byte) error {
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawMap); err != nil {
		return err
	}
	if rawMap == nil {
		return fmt.Errorf("element must be JSON object")
	}

	var el Element
	el.Type = ElementType(readStringField(rawMap, "type", ""))
	if !isSupportedElementType(el.Type) {
		return fmt.Errorf("unsupported element type %q", el.Type)
	}

	el.ID = strings.TrimSpace(readStringField(rawMap, "id", ""))
	if el.ID == "" {
		el.ID = NewElementID(string(el.Type))
	}
	el.X = readFloatField(rawMap, "x", 0)
	el.Y = readFloatField(rawMap, "y", 0)
	el.Width = math.Max(1, readFloatField(rawMap, "width", defaultElementWidth(el.Type)))
	el.Height = math.Max(1, readFloatField(rawMap, "height", defaultElementHeight(el.Type)))
	el.StrokeColor = readStringField(rawMap, "strokeColor", "ink")
	if el.StrokeColor == "" {
		el.StrokeColor = "ink"
	}
	defaultFill := "transparent"
	if el.Type == ElementNoteCard {
		defaultFill = "paper"
	}
	el.FillColor = readStringField(rawMap, "fillColor", defaultFill)
	if el.FillColor == "" {
		el.FillColor = defaultFill
	}
	el.StrokeWidth = math.Max(0.5, readFloatField(rawMap, "strokeWidth", 2))
	if readStringField(rawMap, "strokeStyle", "solid") == "dashed" {
		el.StrokeStyle = StrokeDashed
	} else {
		el.StrokeStyle = StrokeSolid
	}
	el.Opacity = clampFloat(readFloatField(rawMap, "opacity", 1), 0.05, 1)

	if rawFS, ok := rawMap["fontSize"]; ok {
		var fs float64
		if json.Unmarshal(rawFS, &fs) == nil && !math.IsNaN(fs) && !math.IsInf(fs, 0) && fs > 0 {
			el.FontSize = &fs
		}
	}
	el.GroupID = strings.TrimSpace(readStringField(rawMap, "groupId", ""))
	if rawLocked, ok := rawMap["locked"]; ok {
		var locked bool
		if json.Unmarshal(rawLocked, &locked) == nil {
			el.Locked = locked
		}
	}

	switch el.Type {
	case ElementRect:
		cr := math.Max(0, readFloatField(rawMap, "cornerRadius", 12))
		el.CornerRadius = &cr
		el.Text = readStringField(rawMap, "text", "")
	case ElementEllipse, ElementDiamond:
		el.Text = readStringField(rawMap, "text", "")
	case ElementFrame:
		el.Title = readStringField(rawMap, "title", "Frame")
	case ElementSticky:
		el.Tone = normalizeStickyTone(StickyTone(readStringField(rawMap, "tone", "sun")))
		el.Text = readStringField(rawMap, "text", "")
	case ElementText:
		el.Text = readStringField(rawMap, "text", "")
	case ElementPen:
		if rawPts, ok := rawMap["points"]; ok {
			var pts []PenPoint
			if json.Unmarshal(rawPts, &pts) == nil {
				el.Points = pts
			}
		}
		if el.Points == nil {
			el.Points = []PenPoint{}
		}
	case ElementArrow, ElementLine:
		el.StartPoint = readPointField(rawMap, "startPoint", Point{X: el.X, Y: el.Y})
		el.EndPoint = readPointField(rawMap, "endPoint", Point{X: el.X + el.Width, Y: el.Y + el.Height})
		el.StartBinding = readBindingField(rawMap, "startBinding")
		el.EndBinding = readBindingField(rawMap, "endBinding")

		routingStr := readStringField(rawMap, "routing", "")
		if routingStr == "" {
			routingStr = readStringField(rawMap, "curve", "straight")
		}
		el.Routing = NormalizeConnectorRouting(routingStr)
		el.Label = readStringField(rawMap, "label", "")

		el.StartArrowhead = readArrowheadField(rawMap, "startArrowhead", "startArrow", ArrowheadNone)
		defaultEnd := ArrowheadNone
		if el.Type == ElementArrow {
			defaultEnd = ArrowheadArrow
		}
		el.EndArrowhead = readArrowheadField(rawMap, "endArrowhead", "endArrow", defaultEnd)
	case ElementImage:
		el.SHA256 = strings.ToLower(strings.TrimSpace(readStringField(rawMap, "sha256", "")))
		el.Alt = readStringField(rawMap, "alt", "")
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
	case ElementNoteCard:
		el.NoteID = readStringField(rawMap, "noteId", "")
		el.Title = readStringField(rawMap, "title", "Untitled")
		el.FolderPath = readStringField(rawMap, "folderPath", "")
		el.Excerpt = readStringField(rawMap, "excerpt", "")
		if readStringField(rawMap, "displayMode", "compact") == "expanded" {
			el.DisplayMode = NoteCardExpanded
		} else {
			el.DisplayMode = NoteCardCompact
		}
	}

	for k, v := range rawMap {
		if _, known := knownElementKeys[k]; !known {
			if el.Extra == nil {
				el.Extra = make(map[string]json.RawMessage)
			}
			el.Extra[k] = append(json.RawMessage(nil), v...)
		}
	}

	*e = el
	return nil
}

// ParseSceneStrict decodes raw SceneJSON v1 bytes, returning DefaultScene only when raw is
// empty, whitespace-only, or JSON null. Any malformed JSON, non-object root, or non-array
// non-null elements field returns an error so callers never silently overwrite corrupt data.
func ParseSceneStrict(raw []byte) (Scene, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return DefaultScene(), nil
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawMap); err != nil {
		return Scene{}, fmt.Errorf("corrupt scene JSON: %w", err)
	}
	if rawElems, ok := rawMap["elements"]; ok {
		et := bytes.TrimSpace(rawElems)
		if len(et) > 0 && !bytes.Equal(et, []byte("null")) {
			var items []json.RawMessage
			if err := json.Unmarshal(et, &items); err != nil {
				return Scene{}, fmt.Errorf("corrupt scene elements: %w", err)
			}
		}
	}
	var s Scene
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return Scene{}, fmt.Errorf("corrupt scene JSON: %w", err)
	}
	if s.Elements == nil {
		s.Elements = []Element{}
	}
	return s, nil
}

// ParseScene decodes raw SceneJSON v1 bytes safely, falling back to DefaultScene on invalid/empty input.
func ParseScene(raw json.RawMessage) Scene {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return DefaultScene()
	}
	var s Scene
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return DefaultScene()
	}
	if s.Elements == nil {
		s.Elements = []Element{}
	}
	return s
}

// MarshalScene serializes a Scene to canonical SceneJSON v1 JSON bytes.
func MarshalScene(s Scene) (json.RawMessage, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// Clone returns a deep copy of e.
func (e Element) Clone() Element {
	return CloneElement(e)
}

// CloneElement returns a deep copy of el.
func CloneElement(el Element) Element {
	cp := el
	if el.FontSize != nil {
		v := *el.FontSize
		cp.FontSize = &v
	}
	if el.CornerRadius != nil {
		v := *el.CornerRadius
		cp.CornerRadius = &v
	}
	if el.Points != nil {
		cp.Points = make([]PenPoint, len(el.Points))
		copy(cp.Points, el.Points)
	}
	if el.StartBinding != nil {
		b := *el.StartBinding
		cp.StartBinding = &b
	}
	if el.EndBinding != nil {
		b := *el.EndBinding
		cp.EndBinding = &b
	}
	if el.NaturalWidth != nil {
		v := *el.NaturalWidth
		cp.NaturalWidth = &v
	}
	if el.NaturalHeight != nil {
		v := *el.NaturalHeight
		cp.NaturalHeight = &v
	}
	if el.Extra != nil {
		cp.Extra = make(map[string]json.RawMessage, len(el.Extra))
		for k, v := range el.Extra {
			cp.Extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	return cp
}

// CloneScene returns a deep immutable copy of s.
func CloneScene(s Scene) Scene {
	cp := Scene{
		Version:  s.Version,
		Viewport: s.Viewport,
		Elements: make([]Element, len(s.Elements)),
	}
	for i := range s.Elements {
		cp.Elements[i] = CloneElement(s.Elements[i])
	}
	if s.Extra != nil {
		cp.Extra = make(map[string]json.RawMessage, len(s.Extra))
		for k, v := range s.Extra {
			cp.Extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	return cp
}

// snapshotScene copies Canvas-owned scene state into a fresh Elements slice while structurally
// sharing read-only pointer/slice/map sub-objects (Points, bindings, numeric pointers, Extra) on
// stamped elements (geomVersion != 0), which Canvas always updates copy-on-write by replacing the
// pointer/slice reference wholesale. Unstamped elements fall back to CloneElement defensively.
func snapshotScene(s Scene) Scene {
	cp := Scene{
		Version:  s.Version,
		Viewport: s.Viewport,
		Elements: make([]Element, len(s.Elements)),
	}
	for i := range s.Elements {
		el := s.Elements[i]
		if el.geomVersion == 0 {
			cp.Elements[i] = CloneElement(el)
			continue
		}
		if len(el.Points) > 0 {
			n := len(el.Points)
			el.Points = el.Points[:n:n]
		}
		cp.Elements[i] = el
	}
	if s.Extra != nil {
		cp.Extra = make(map[string]json.RawMessage, len(s.Extra))
		for k, v := range s.Extra {
			cp.Extra[k] = append(json.RawMessage(nil), v...)
		}
	}
	return cp
}

func elementsHaveNoteCards(elems []Element) bool {
	for i := range elems {
		if elems[i].Type == ElementNoteCard {
			return true
		}
	}
	return false
}

// --- Color resolution & theme helpers ---

// ResolveStrokeColor maps a persisted stroke color token to a theme-aware ui.Color.
func ResolveStrokeColor(p BoardPalette, raw string) ui.Color {
	return p.ResolveStroke(raw)
}

// ResolveTextColor maps a persisted stroke color token for standalone ElementText to an
// accessible, theme-aware ui.Color (darkening Light-mode green and amber for WCAG AA >= 4.5:1).
func ResolveTextColor(p BoardPalette, raw string) ui.Color {
	return p.ResolveTextColor(raw)
}

// ResolveFillColor maps a persisted fill color token to a theme-aware ui.Color.
func ResolveFillColor(p BoardPalette, raw string) ui.Color {
	return p.ResolveFill(raw)
}

// ApplyOpacity scales c's alpha channel by opacity in [0, 1].
func ApplyOpacity(c ui.Color, opacity float64) ui.Color {
	if c.A == 0 {
		return c
	}
	op := clampFloat(opacity, 0, 1)
	if op >= 0.999 {
		return c
	}
	c.A = uint8(math.Round(float64(c.A) * op))
	return c
}

// ColorToHex converts a ui.Color to #rrggbb (or "none" if transparent).
func ColorToHex(c ui.Color) string {
	if c.A == 0 {
		return "none"
	}
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// ResolveStrokeHex maps a stroke color token to an SVG hex color string.
func ResolveStrokeHex(dark bool, raw string) string {
	p := PaletteFor(dark)
	return ColorToHex(p.ResolveStroke(raw))
}

// ResolveFillHex maps a fill color token to an SVG hex color string (or "none").
func ResolveFillHex(dark bool, raw string) string {
	p := PaletteFor(dark)
	c := p.ResolveFill(raw)
	if c.A == 0 {
		return "none"
	}
	return ColorToHex(c)
}

// StickyToneHex returns the SVG hex colors for a sticky tone in light or dark mode.
func StickyToneHex(dark bool, tone StickyTone) (bg, border, text string) {
	p := PaletteFor(dark)
	tc := p.StickyTone(string(normalizeStickyTone(tone)))
	return ColorToHex(tc.Bg), ColorToHex(tc.Border), ColorToHex(tc.Text)
}

// --- internal helpers ---

func isSupportedElementType(t ElementType) bool {
	switch t {
	case ElementRect, ElementEllipse, ElementDiamond, ElementFrame,
		ElementSticky, ElementText, ElementPen, ElementArrow,
		ElementLine, ElementImage, ElementNoteCard:
		return true
	default:
		return false
	}
}

func defaultElementWidth(t ElementType) float64 {
	switch t {
	case ElementNoteCard:
		return NoteCardCompactWidth
	case ElementSticky:
		return 200
	case ElementFrame:
		return 480
	case ElementText:
		return 180
	default:
		return 160
	}
}

func defaultElementHeight(t ElementType) float64 {
	switch t {
	case ElementNoteCard:
		return NoteCardCompactHeight
	case ElementSticky:
		return 180
	case ElementFrame:
		return 340
	case ElementText:
		return 40
	default:
		return 96
	}
}

func normalizeStickyTone(t StickyTone) StickyTone {
	switch StickyTone(strings.ToLower(strings.TrimSpace(string(t)))) {
	case StickyMint:
		return StickyMint
	case StickySky:
		return StickySky
	case StickyRose:
		return StickyRose
	case StickySand:
		return StickySand
	default:
		return StickySun
	}
}

func normalizeAnchor(raw string) AnchorPosition {
	switch AnchorPosition(strings.ToLower(strings.TrimSpace(raw))) {
	case AnchorTop:
		return AnchorTop
	case AnchorRight:
		return AnchorRight
	case AnchorBottom:
		return AnchorBottom
	case AnchorLeft:
		return AnchorLeft
	default:
		return AnchorCenter
	}
}

func readStringField(m map[string]json.RawMessage, key, fallback string) string {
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

func readFloatField(m map[string]json.RawMessage, key string, fallback float64) float64 {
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

func readPointField(m map[string]json.RawMessage, key string, fallback Point) Point {
	raw, ok := m[key]
	if !ok {
		return fallback
	}
	var pt Point
	if err := json.Unmarshal(raw, &pt); err != nil {
		return fallback
	}
	return Point{
		X: finiteOr(pt.X, fallback.X),
		Y: finiteOr(pt.Y, fallback.Y),
	}
}

func readBindingField(m map[string]json.RawMessage, key string) *ArrowBinding {
	raw, ok := m[key]
	if !ok || len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	var b struct {
		ElementID string `json:"elementId"`
		Anchor    string `json:"anchor"`
	}
	if err := json.Unmarshal(raw, &b); err != nil || strings.TrimSpace(b.ElementID) == "" {
		return nil
	}
	return &ArrowBinding{
		ElementID: strings.TrimSpace(b.ElementID),
		Anchor:    normalizeAnchor(b.Anchor),
	}
}

func readArrowheadField(m map[string]json.RawMessage, primary, alias string, fallback ArrowheadType) ArrowheadType {
	for _, key := range []string{primary, alias} {
		raw, ok := m[key]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "arrow":
				return ArrowheadArrow
			case "none":
				return ArrowheadNone
			}
		}
		var b bool
		if json.Unmarshal(raw, &b) == nil {
			if b {
				return ArrowheadArrow
			}
			return ArrowheadNone
		}
	}
	return fallback
}

func finiteOr(v, fallback float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fallback
	}
	return v
}

func clampFloat(v, minV, maxV float64) float64 {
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

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
