package editor

import (
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

const (
	minColumns        = 2
	maxColumns        = 4
	minColumnWidthPct = 15.0
)

// NewColumnList creates a columnList block with n equal-width columns (clamped to 2..4),
// each containing an initial empty paragraph.
func NewColumnList(n int) *BlockNode {
	n = clampInt(n, minColumns, maxColumns)
	cols := make([]*BlockNode, n)
	equal := roundPct(100.0 / float64(n))
	sum := 0.0
	for i := 0; i < n; i++ {
		w := equal
		if i == n-1 {
			w = roundPct(100.0 - sum)
		}
		sum += w
		cols[i] = &BlockNode{
			ID:       nextBlockID(),
			Type:     "column",
			Attrs:    map[string]any{"width": w},
			Children: []*BlockNode{NewParagraphBlock("")},
		}
	}
	return &BlockNode{
		ID:       nextBlockID(),
		Type:     "columnList",
		Attrs:    map[string]any{"columns": n},
		Children: cols,
	}
}

// ColumnWidths computes normalized percentage widths (summing to 100%, each >= minColumnWidthPct)
// for every column inside a columnList block.
func ColumnWidths(cl *BlockNode) []float64 {
	if cl == nil || len(cl.Children) == 0 {
		return nil
	}
	n := len(cl.Children)
	widths := make([]float64, n)
	knownSum := 0.0
	unsetCount := 0
	for i, col := range cl.Children {
		if wp := col.AttrFloatPtr("width"); wp != nil && *wp > 0 {
			widths[i] = *wp
			knownSum += *wp
		} else {
			unsetCount++
		}
	}
	if unsetCount > 0 {
		rem := max(0.0, 100.0-knownSum)
		fill := 100.0 / float64(n)
		if rem > float64(unsetCount)*minColumnWidthPct {
			fill = rem / float64(unsetCount)
		}
		for i := range widths {
			if widths[i] <= 0 {
				widths[i] = fill
			}
		}
	}
	// Normalize to sum 100 while respecting minColumnWidthPct.
	total := 0.0
	for _, w := range widths {
		total += w
	}
	if total <= 0 {
		eq := 100.0 / float64(n)
		for i := range widths {
			widths[i] = eq
		}
		return widths
	}
	for i := range widths {
		widths[i] = widths[i] / total * 100.0
	}
	// Clamp minimum widths and re-normalize excess if needed.
	deficit := 0.0
	surplus := 0.0
	for i := range widths {
		if widths[i] < minColumnWidthPct {
			deficit += minColumnWidthPct - widths[i]
			widths[i] = minColumnWidthPct
		} else {
			surplus += widths[i] - minColumnWidthPct
		}
	}
	if deficit > 0 && surplus > 0 {
		for i := range widths {
			if widths[i] > minColumnWidthPct {
				take := (widths[i] - minColumnWidthPct) / surplus * deficit
				widths[i] -= take
			}
		}
	}
	return widths
}

// EqualizeColumnWidths sets every column in cl to an equal percentage width summing to 100%.
func EqualizeColumnWidths(cl *BlockNode) bool {
	if cl == nil || len(cl.Children) == 0 {
		return false
	}
	n := len(cl.Children)
	eq := roundPct(100.0 / float64(n))
	sum := 0.0
	for i, col := range cl.Children {
		w := eq
		if i == n-1 {
			w = roundPct(100.0 - sum)
		}
		sum += w
		col.SetAttr("width", w)
	}
	cl.SetAttr("columns", n)
	return true
}

// AddColumn appends a new column to cl (up to maxColumns = 4), rebalancing widths >= 15%.
func AddColumn(cl *BlockNode) bool {
	if cl == nil || cl.Type != "columnList" || len(cl.Children) >= maxColumns {
		return false
	}
	oldWidths := ColumnWidths(cl)
	newCount := len(cl.Children) + 1
	newColWidth := roundPct(100.0 / float64(newCount))
	scale := (100.0 - newColWidth) / 100.0

	sum := 0.0
	for i, col := range cl.Children {
		w := roundPct(max(minColumnWidthPct, oldWidths[i]*scale))
		col.SetAttr("width", w)
		sum += w
	}
	rem := roundPct(max(minColumnWidthPct, 100.0-sum))
	newCol := &BlockNode{
		ID:       nextBlockID(),
		Type:     "column",
		Attrs:    map[string]any{"width": rem},
		Children: []*BlockNode{NewParagraphBlock("")},
	}
	cl.Children = append(cl.Children, newCol)
	cl.SetAttr("columns", len(cl.Children))
	// Re-normalize persisted widths cleanly to sum 100%.
	norm := ColumnWidths(cl)
	persistColumnWidths(cl, norm)
	return true
}

// ResizeColumnDivider adjusts the width between column dividerIdx and dividerIdx+1 by deltaPct,
// clamping both neighbors to >= minColumnWidthPct (15%) and persisting exact widths.
func ResizeColumnDivider(cl *BlockNode, dividerIdx int, deltaPct float64) bool {
	if cl == nil || dividerIdx < 0 || dividerIdx+1 >= len(cl.Children) {
		return false
	}
	widths := ColumnWidths(cl)
	left := widths[dividerIdx]
	right := widths[dividerIdx+1]
	pair := left + right

	nextLeft := left + deltaPct
	if nextLeft < minColumnWidthPct {
		nextLeft = minColumnWidthPct
	}
	if pair-nextLeft < minColumnWidthPct {
		nextLeft = pair - minColumnWidthPct
	}
	nextRight := pair - nextLeft
	if math.Abs(nextLeft-left) < 0.05 {
		return false
	}
	widths[dividerIdx] = roundPct(nextLeft)
	widths[dividerIdx+1] = roundPct(nextRight)
	persistColumnWidths(cl, widths)
	return true
}

// SplitColumnsToSingleColumn flattens all child blocks from every column of colListID
// back into the parent block list in reading order, preserving 100% of child content.
func SplitColumnsToSingleColumn(doc *DocumentAST, colListID string) bool {
	if doc == nil {
		return false
	}
	loc, ok := doc.FindBlock(colListID)
	if !ok || loc.Block.Type != "columnList" {
		return false
	}
	var flattened []*BlockNode
	for _, col := range loc.Block.Children {
		for _, ch := range col.Children {
			if ch != nil {
				flattened = append(flattened, ch)
			}
		}
	}
	// Strip purely empty placeholder paragraphs when real content blocks exist.
	var nonEmpty []*BlockNode
	for _, b := range flattened {
		if b.Type == "paragraph" && len(b.Inlines) == 0 && len(b.Children) == 0 {
			continue
		}
		nonEmpty = append(nonEmpty, b)
	}
	if len(nonEmpty) > 0 {
		flattened = nonEmpty
	} else if len(flattened) == 0 {
		flattened = []*BlockNode{NewParagraphBlock("")}
	}
	return doc.ReplaceBlock(colListID, flattened...)
}

// RemoveColumn removes column colIdx from colListID, moving its non-empty children into
// the adjacent column so no user data is lost. If only 1 column would remain, dissolves into single column.
func RemoveColumn(doc *DocumentAST, colListID string, colIdx int) bool {
	if doc == nil {
		return false
	}
	loc, ok := doc.FindBlock(colListID)
	if !ok || loc.Block.Type != "columnList" {
		return false
	}
	cl := loc.Block
	if colIdx < 0 || colIdx >= len(cl.Children) {
		return false
	}
	if len(cl.Children) <= minColumns {
		return SplitColumnsToSingleColumn(doc, colListID)
	}
	removed := cl.Children[colIdx]
	targetIdx := colIdx - 1
	if targetIdx < 0 {
		targetIdx = 1
	}
	target := cl.Children[targetIdx]
	for _, ch := range removed.Children {
		if ch != nil && !(ch.Type == "paragraph" && len(ch.Inlines) == 0) {
			target.Children = append(target.Children, ch)
		}
	}
	cl.Children = slices.Delete(cl.Children, colIdx, colIdx+1)
	cl.SetAttr("columns", len(cl.Children))
	EqualizeColumnWidths(cl)
	return true
}

func persistColumnWidths(cl *BlockNode, widths []float64) {
	sum := 0.0
	for i, col := range cl.Children {
		w := roundPct(widths[i])
		if i == len(cl.Children)-1 {
			w = roundPct(100.0 - sum)
		}
		sum += w
		col.SetAttr("width", w)
	}
}

func roundPct(v float64) float64 {
	return math.Round(v*100) / 100
}

// columnDragState tracks an active pointer drag on a multi-column resize divider.
type columnDragState struct {
	active       bool
	colListID    string
	dividerIdx   int
	startX       float32
	containerW   float32
	startWidths  []float64
	beforeDoc    *DocumentAST
	mutated      bool
}

// renderColumnList renders a 2-4 column multi-column layout block with:
//   - an outer top-outside floating micro-toolbar on hover (never overlapping the rightmost column's first line!)
//   - proportional column widths with quiet hover resize dividers (min 15%, double-click to equalize)
//   - recursive block editing inside each column
func (e *BlockEditor) renderColumnList(c *ui.Context, cl *BlockNode, props contracts.BlockEditorProps, p theme.Palette, depth int) {
	if cl == nil || len(cl.Children) == 0 {
		return
	}
	widths := ColumnWidths(cl)
	draggingThis := e.colDrag.active && e.colDrag.colListID == cl.ID

	outer := ui.Column(c).Gap(4).PaddingY(2)
	showToolbar := !props.ReadOnly && (outer.Hovered() || outer.FocusWithin() || draggingThis)

	outer.Children(func() {
		// Top-outside micro-toolbar row: sits completely ABOVE the columns row so it
		// never overlaps or obscures the rightmost column's first line.
		if !props.ReadOnly {
			bar := ui.Row(c).Height(24).Justify(ui.End).AlignItems(ui.Center).Gap(4).PaddingX(4)
			if showToolbar {
				bar.Children(func() {
					pill := ui.Row(c).
						Background(p.BgElevated).
						Border(0.5, p.Border).
						Radius(6).
						Padding(2, 6).
						Gap(4).
						AlignItems(ui.Center).
						Shadow(0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.06))
					pill.Children(func() {
						if len(cl.Children) < maxColumns {
							c.Key("col_add")
							addBtn := ui.ButtonBase(c).
								Padding(2, 6).Radius(4).Gap(3).
								AlignItems(ui.Center).Cursor(ui.CursorPointer).
								KeepFocus()
							if addBtn.Hovered() {
								addBtn.Background(p.BgHover)
							}
							addBtn.Children(func() {
								ui.Icon(c, lucide.Plus()).Size(11, 11).TextColor(p.TextSecondary)
								ui.Text(c, "加一栏").FontSize(11).TextColor(p.TextSecondary).SingleLine()
							})
							if addBtn.Clicked() {
								e.mutateStructural(props, func() bool {
									return AddColumn(cl)
								})
							}
						}
						c.Key("col_eq")
						eqBtn := ui.ButtonBase(c).
							Padding(2, 6).Radius(4).Gap(3).
							AlignItems(ui.Center).Cursor(ui.CursorPointer).
							KeepFocus()
						if eqBtn.Hovered() {
							eqBtn.Background(p.BgHover)
						}
						eqBtn.Children(func() {
							ui.Icon(c, lucide.Equal()).Size(11, 11).TextColor(p.TextSecondary)
							ui.Text(c, "均分宽度").FontSize(11).TextColor(p.TextSecondary).SingleLine()
						})
						if eqBtn.Clicked() {
							e.mutateStructural(props, func() bool {
								return EqualizeColumnWidths(cl)
							})
						}
						c.Key("col_split")
						splitBtn := ui.ButtonBase(c).
							Padding(2, 6).Radius(4).Gap(3).
							AlignItems(ui.Center).Cursor(ui.CursorPointer).
							KeepFocus()
						if splitBtn.Hovered() {
							splitBtn.Background(p.BgHover)
						}
						splitBtn.Children(func() {
							ui.Icon(c, lucide.SplitSquareHorizontal()).Size(11, 11).TextColor(p.TextSecondary)
							ui.Text(c, "拆分为单栏").FontSize(11).TextColor(p.TextSecondary).SingleLine()
						})
						if splitBtn.Clicked() {
							e.mutateStructural(props, func() bool {
								return SplitColumnsToSingleColumn(e.doc, cl.ID)
							})
						}
					})
				})
			}
		}

		// Columns container row
		colsRow := ui.Row(c).AlignItems(ui.Stretch).Radius(8).Padding(4)
		if showToolbar || draggingThis {
			colsRow.Border(0.5, p.BorderSubtle)
		}
		containerW := colsRow.Bounds().W
		if containerW <= 0 {
			containerW = float32(max(400, props.PaperWidth))
		}

		colsRow.Children(func() {
			for i, col := range cl.Children {
				c.Key(col.ID)
				wPct := float32(widths[i])
				colBox := ui.Column(c).
					Grow(wPct).
					Shrink(1).
					Basis(0).
					MinWidth(72).
					Padding(4, 6).
					Gap(2)
				colBox.Children(func() {
					e.renderBlockList(c, &col.Children, props, p, depth+1)
				})

				// Quiet hover resize divider between column i and i+1
				if i < len(cl.Children)-1 {
					divIdx := i
					c.Key(cl.ID + "_div_" + itoa(divIdx))
					isActiveDrag := draggingThis && e.colDrag.dividerIdx == divIdx
					div := ui.Box(c).
						Width(10).
						Shrink(0).
						AlignSelf(ui.Stretch).
						Cursor(ui.CursorResizeEW)
					divHovered := div.Hovered()
					div.Draw(func(pt *ui.Painter, r ui.Rect) {
						if !divHovered && !isActiveDrag && !showToolbar {
							return
						}
						lineCol := p.Border
						lineW := float32(1)
						if isActiveDrag {
							lineCol = p.Primary
							lineW = 2
						} else if divHovered {
							lineCol = p.BorderStrong
							lineW = 2
						}
						cx := r.X + (r.W-lineW)/2
						pt.Fill(ui.Rect{X: cx, Y: r.Y + 4, W: lineW, H: max(0, r.H-8)}, lineCol, 1)
					})
					if !props.ReadOnly {
						div.HandleInput(func(ev ui.InputEvent) bool {
							switch ev.Kind {
							case ui.InputPointerDown:
								if ev.Button != 0 {
									return false
								}
								if ev.Clicks >= 2 {
									e.colDrag = columnDragState{}
									e.mutateStructural(props, func() bool {
										return EqualizeColumnWidths(cl)
									})
									return true
								}
								e.colDrag = columnDragState{
									active:      true,
									colListID:   cl.ID,
									dividerIdx:  divIdx,
									startX:      ev.X,
									containerW:  containerW,
									startWidths: slices.Clone(ColumnWidths(cl)),
									beforeDoc:   e.doc.Clone(),
								}
								return true
							case ui.InputPointerMove:
								if !e.colDrag.active || e.colDrag.colListID != cl.ID || e.colDrag.dividerIdx != divIdx {
									return false
								}
								dx := ev.X - e.colDrag.startX
								if e.colDrag.containerW <= 0 {
									return true
								}
								deltaPct := float64(dx/e.colDrag.containerW) * 100.0
								// Reapply from drag start snapshot so movement is smooth and drift-free.
								persistColumnWidths(cl, e.colDrag.startWidths)
								if ResizeColumnDivider(cl, divIdx, deltaPct) {
									e.colDrag.mutated = true
									e.invalidate()
								}
								return true
							case ui.InputPointerUp:
								if !e.colDrag.active || e.colDrag.colListID != cl.ID || e.colDrag.dividerIdx != divIdx {
									return false
								}
								wasMutated := e.colDrag.mutated
								before := e.colDrag.beforeDoc
								e.colDrag = columnDragState{}
								if wasMutated && before != nil {
									e.history.Push(before, e.focusedBlockID, 0, 0, "", e.now())
									e.emitChange(props)
								}
								return true
							}
							return false
						})
					}
				}
			}
		})
	})
}
