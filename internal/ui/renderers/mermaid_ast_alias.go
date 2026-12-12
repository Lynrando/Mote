package renderers

import (
	"time"

	"github.com/Lynrando/Mote/internal/mermaid"
)

type (
	MermaidKind          = mermaid.MermaidKind
	MermaidDirection     = mermaid.MermaidDirection
	MermaidNodeShape     = mermaid.MermaidNodeShape
	MermaidEdgeLine      = mermaid.MermaidEdgeLine
	MermaidMarker        = mermaid.MermaidMarker
	MermaidNode          = mermaid.MermaidNode
	MermaidEdge          = mermaid.MermaidEdge
	MermaidSubgraph      = mermaid.MermaidSubgraph
	SequenceParticipant  = mermaid.SequenceParticipant
	SequenceItemKind     = mermaid.SequenceItemKind
	SequenceNotePos      = mermaid.SequenceNotePos
	SequenceItem         = mermaid.SequenceItem
	SequenceBlockDivider = mermaid.SequenceBlockDivider
	SequenceBlock        = mermaid.SequenceBlock
	MermaidDiagram       = mermaid.MermaidDiagram
	ERAttribute          = mermaid.ERAttribute
	MindmapNode          = mermaid.MindmapNode
	GanttStatus          = mermaid.GanttStatus
	GanttSection         = mermaid.GanttSection
	GanttTask            = mermaid.GanttTask
	PieSlice             = mermaid.PieSlice
)

const (
	MermaidUnknown   = mermaid.MermaidUnknown
	MermaidFlowchart = mermaid.MermaidFlowchart
	MermaidSequence  = mermaid.MermaidSequence
	MermaidState     = mermaid.MermaidState
	MermaidClass     = mermaid.MermaidClass
	MermaidER        = mermaid.MermaidER
	MermaidMindmap   = mermaid.MermaidMindmap
	MermaidGantt     = mermaid.MermaidGantt
	MermaidPie       = mermaid.MermaidPie

	DirTD = mermaid.DirTD
	DirLR = mermaid.DirLR
	DirRL = mermaid.DirRL
	DirBT = mermaid.DirBT

	ShapeRect       = mermaid.ShapeRect
	ShapeRound      = mermaid.ShapeRound
	ShapeStadium    = mermaid.ShapeStadium
	ShapeDiamond    = mermaid.ShapeDiamond
	ShapeCircle     = mermaid.ShapeCircle
	ShapeCylinder   = mermaid.ShapeCylinder
	ShapeSubroutine = mermaid.ShapeSubroutine
	ShapeHexagon    = mermaid.ShapeHexagon
	ShapeStateStart = mermaid.ShapeStateStart
	ShapeStateEnd   = mermaid.ShapeStateEnd
	ShapeState      = mermaid.ShapeState
	ShapeClass      = mermaid.ShapeClass
	ShapeEREntity   = mermaid.ShapeEREntity
	ShapeCloud      = mermaid.ShapeCloud
	ShapePlain      = mermaid.ShapePlain

	EdgeLineSolid  = mermaid.EdgeLineSolid
	EdgeLineDotted = mermaid.EdgeLineDotted
	EdgeLineThick  = mermaid.EdgeLineThick

	MarkerNone           = mermaid.MarkerNone
	MarkerArrow          = mermaid.MarkerArrow
	MarkerOpenArrow      = mermaid.MarkerOpenArrow
	MarkerHollowTriangle = mermaid.MarkerHollowTriangle
	MarkerFilledDiamond  = mermaid.MarkerFilledDiamond
	MarkerHollowDiamond  = mermaid.MarkerHollowDiamond
	MarkerCross          = mermaid.MarkerCross
	MarkerCircle         = mermaid.MarkerCircle
	MarkerERExactlyOne   = mermaid.MarkerERExactlyOne
	MarkerERZeroOrOne    = mermaid.MarkerERZeroOrOne
	MarkerEROneOrMore    = mermaid.MarkerEROneOrMore
	MarkerERZeroOrMore   = mermaid.MarkerERZeroOrMore

	SeqMessage = mermaid.SeqMessage
	SeqNote    = mermaid.SeqNote

	NoteRightOf = mermaid.NoteRightOf
	NoteLeftOf  = mermaid.NoteLeftOf
	NoteOver    = mermaid.NoteOver

	GanttStatusNormal = mermaid.GanttStatusNormal
	GanttStatusDone   = mermaid.GanttStatusDone
	GanttStatusActive = mermaid.GanttStatusActive
	GanttStatusCrit   = mermaid.GanttStatusCrit
)

func ParseMermaid(source string) *MermaidDiagram {
	return mermaid.ParseMermaid(source)
}

func formatGanttAxisTime(t time.Time, axisFmt string, totalSpan time.Duration) string {
	return mermaid.FormatGanttAxisTime(t, axisFmt, totalSpan)
}
