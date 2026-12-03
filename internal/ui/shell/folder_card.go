package shell

import (
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/ui/state"
	"github.com/Lynrando/Mote/internal/theme"
)

const (
	// folderTabFraction is the folder back-plate tab ear's share of total card height
	// (matching Mote folder_card.rs TAB = 0.06).
	folderTabFraction float32 = 0.06
	// folderPaperSlots is the number of peeking miniature paper sheets inside a pocket folder.
	folderPaperSlots = 3
)

// springScalar models a damped second-order spring (k stiffness, c damping)
// matching Mote sidebar_drag.rs `Fade`.
type springScalar struct {
	p, v, to float32
	k, c     float32
}

func newSpringScalar(initial, k, c float32) springScalar {
	return springScalar{p: initial, to: initial, k: k, c: c}
}

func (s *springScalar) step(dt float32) bool {
	if s.p == s.to && s.v == 0 {
		return false
	}
	sub := dt / 4
	for i := 0; i < 4; i++ {
		s.v += (s.k*(s.to-s.p) - s.c*s.v) * sub
		s.p += s.v * sub
	}
	if float32(math.Abs(float64(s.p-s.to))) < 0.002 && float32(math.Abs(float64(s.v))) < 0.02 {
		s.p = s.to
		s.v = 0
		return false
	}
	return true
}

func (s *springScalar) snap(target float32) {
	s.p = target
	s.to = target
	s.v = 0
}

// folderSpringFx stores per-folder critically damped spring channels for hover
// lift, drag-over mouth opening, staggered 3-paper fan rise, and press dip.
type folderSpringFx struct {
	open      springScalar
	mouth     springScalar
	papers    [folderPaperSlots]springScalar
	dip       springScalar
	lastFrame time.Time
	wasDown   bool
}

func newFolderSpringFx() *folderSpringFx {
	return &folderSpringFx{
		open:  newSpringScalar(0, 260, 26),
		mouth: newSpringScalar(0, 300, 28),
		papers: [folderPaperSlots]springScalar{
			newSpringScalar(0, 320, 27), // front paper leads crisply
			newSpringScalar(0, 230, 23), // middle paper trails slightly
			newSpringScalar(0, 170, 20), // rear paper fans softly behind
		},
		dip: newSpringScalar(0, 520, 24),
	}
}

// step advances all spring channels toward (hot, over) and returns true while animating.
func (fx *folderSpringFx) step(now time.Time, hot, over, reduceMotion bool) bool {
	openTarget := float32(0)
	if hot || over {
		openTarget = 1
	}
	mouthTarget := float32(0)
	if over {
		mouthTarget = 1
	}
	paperTarget := openTarget + 0.35*mouthTarget

	if reduceMotion {
		fx.open.snap(openTarget)
		fx.mouth.snap(mouthTarget)
		for i := range fx.papers {
			fx.papers[i].snap(paperTarget)
		}
		fx.dip.snap(0)
		fx.lastFrame = now
		return false
	}

	dt := float32(1.0 / 120.0)
	if !fx.lastFrame.IsZero() {
		elapsed := float32(now.Sub(fx.lastFrame).Seconds())
		if elapsed > 0 {
			dt = clampF32(elapsed, 1.0/240.0, 0.032)
		}
	}
	fx.lastFrame = now

	fx.open.to = openTarget
	fx.mouth.to = mouthTarget
	for i := range fx.papers {
		fx.papers[i].to = paperTarget
	}
	fx.dip.to = 0

	moving := fx.open.step(dt)
	moving = fx.mouth.step(dt) || moving
	moving = fx.dip.step(dt) || moving
	for i := range fx.papers {
		moving = fx.papers[i].step(dt) || moving
	}
	return moving
}

type folderPaperPose struct {
	cx, cy float32
	w, h   float32
	rotDeg float32
}

type folderCardPose struct {
	w, h   float32
	lift   float32
	open   float32
	yl, yr float32
	inset  float32
	papers []folderPaperPose
}

func computeFolderCardPose(w, h float32, fx *folderSpringFx, paperCount int) folderCardPose {
	if paperCount < 0 {
		paperCount = 0
	}
	if paperCount > folderPaperSlots {
		paperCount = folderPaperSlots
	}

	o, m, dip := fx.open.p, fx.mouth.p, fx.dip.p
	lift := -5.0*o - 2.0*m + 3.0*dip

	type paperSpec struct {
		restDX, restTop, restDeg float32
		riseDX, riseTop, riseDeg float32
		partDX, partTop, partDeg float32
	}
	specs := [folderPaperSlots]paperSpec{
		// Front sheet stays upright (0 deg) so real child document typography stays razor-sharp.
		{0.000, 0.160, 0.0, 0.000, -0.070, 0.0, 0.000, -0.030, 0.0},
		// Middle sheet fans right and tilts clockwise.
		{0.032, 0.135, 2.6, 0.030, -0.056, 2.2, 0.012, -0.020, 1.5},
		// Rear sheet fans left and counter-tilts.
		{-0.036, 0.115, -3.1, -0.030, -0.050, -2.5, -0.012, -0.020, -1.5},
	}

	pw := 0.80 * w
	ph := 0.64 * h
	papers := make([]folderPaperPose, 0, paperCount)
	for i := 0; i < paperCount; i++ {
		sp := specs[i]
		r := fx.papers[i].p
		dx := (sp.restDX + sp.riseDX*r + sp.partDX*m) * w
		top := (sp.restTop+sp.riseTop*r+sp.partTop*m)*h + lift
		deg := sp.restDeg + sp.riseDeg*r + sp.partDeg*m
		papers = append(papers, folderPaperPose{
			cx:     w/2 + dx,
			cy:     top + ph/2,
			w:      pw,
			h:      ph,
			rotDeg: deg,
		})
	}

	lean := 0.03*h*o + 0.045*h*m + 0.05*h*dip
	return folderCardPose{
		w:      w,
		h:      h,
		lift:   lift,
		open:   o,
		yl:     0.49*h + lean,
		yr:     0.54*h + lean,
		inset:  -(3.0*o + 7.0*m),
		papers: papers,
	}
}

func folderPaperSeed(id string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	v := h.Sum64()
	if v == 0 {
		return 0x9e3779b97f4a7c15
	}
	return v
}

// collectFolderPeekDocs returns up to limit newest descendant documents (notes &
// standalone whiteboards) beneath node so the pocket folder's sheets reflect real content.
func collectFolderPeekDocs(node *folderTreeNode, limit int) []state.DocItem {
	if node == nil || limit <= 0 {
		return nil
	}
	var docs []state.DocItem
	var walk func(n *folderTreeNode, depth int)
	walk = func(n *folderTreeNode, depth int) {
		if n == nil || depth > 32 {
			return
		}
		for _, note := range n.Notes {
			if note.DeletedAt != nil {
				continue
			}
			docs = append(docs, state.DocItem{
				Kind:          state.DocKindNote,
				ID:            note.ID,
				Title:         note.Title,
				FolderID:      note.FolderID,
				FolderPath:    note.FolderPath,
				Excerpt:       note.Excerpt,
				CoverBlobHash: note.CoverBlobHash,
				Pinned:        note.Pinned,
				CreatedAt:     note.CreatedAt,
				UpdatedAt:     note.UpdatedAt,
			})
		}
		for _, wb := range n.Boards {
			if wb.DeletedAt != nil || wb.IsEmbedded {
				continue
			}
			docs = append(docs, state.DocItem{
				Kind:         state.DocKindWhiteboard,
				ID:           wb.ID,
				Title:        wb.Title,
				FolderID:     wb.FolderID,
				Pinned:       wb.Pinned,
				ThumbnailSVG: wb.ThumbnailSVG,
				ElementCount: wb.ElementCount,
				CreatedAt:    wb.CreatedAt,
				UpdatedAt:    wb.UpdatedAt,
			})
		}
		for _, ch := range n.Children {
			walk(ch, depth+1)
		}
	}
	walk(node, 0)
	sort.SliceStable(docs, func(i, j int) bool {
		if docs[i].UpdatedAt != docs[j].UpdatedAt {
			return docs[i].UpdatedAt > docs[j].UpdatedAt
		}
		return docs[i].ID < docs[j].ID
	})
	if len(docs) > limit {
		docs = docs[:limit]
	}
	return docs
}

// --- Mote GPU Vector Paths for Back Plate, Peeking Papers, and Frosted Front Pocket ---

func buildCalmFolderBackPath(ox, oy, w, h, lift float32) *ui.Path {
	r := clampF32(18, 6, min(w/4, h/4))
	top := folderTabFraction*h + lift
	tabTop := lift
	tab := 0.40 * w
	tabLead := max(r+4, tab-22)
	tabJoin := min(w-r-4, tab+14)

	p := new(ui.Path)
	p.MoveTo(ox, oy+h-r+lift)
	p.LineTo(ox, oy+tabTop+r)
	p.QuadTo(ox, oy+tabTop, ox+r, oy+tabTop)
	p.LineTo(ox+tabLead, oy+tabTop)
	p.CubeTo(
		ox+tab-6, oy+tabTop,
		ox+tab-2, oy+top,
		ox+tabJoin, oy+top,
	)
	p.LineTo(ox+w-r, oy+top)
	p.QuadTo(ox+w, oy+top, ox+w, oy+top+r)
	p.LineTo(ox+w, oy+h-r+lift)
	p.QuadTo(ox+w, oy+h+lift, ox+w-r, oy+h+lift)
	p.LineTo(ox+r, oy+h+lift)
	p.QuadTo(ox, oy+h+lift, ox, oy+h-r+lift)
	p.Close()
	return p
}

func appendCalmFolderFrontEdge(p *ui.Path, ox, oy, w, _, yr, inset, r float32) {
	// Clean flat-top rounded pocket matching approved prototype (only back plate has the tab ear).
	p.MoveTo(ox+inset, oy+yr+r)
	p.QuadTo(ox+inset, oy+yr, ox+inset+r, oy+yr)
	p.LineTo(ox+w-inset-r, oy+yr)
	p.QuadTo(ox+w-inset, oy+yr, ox+w-inset, oy+yr+r)
}

func buildCalmFolderFrontPath(ox, oy, w, h, yl, yr, inset float32) *ui.Path {
	r := clampF32(18, 6, min(w/4, h/4))
	p := new(ui.Path)
	appendCalmFolderFrontEdge(p, ox, oy, w, yl, yr, inset, r)
	p.LineTo(ox+w, oy+h-r)
	p.QuadTo(ox+w, oy+h, ox+w-r, oy+h)
	p.LineTo(ox+r, oy+h)
	p.QuadTo(ox, oy+h, ox, oy+h-r)
	p.Close()
	return p
}

func buildCalmFolderLipPath(ox, oy, w, yl, yr, inset float32) *ui.Path {
	r := clampF32(18, 6, min(w/4, 48))
	p := new(ui.Path)
	appendCalmFolderFrontEdge(p, ox, oy, w, yl+0.75, yr+0.75, inset, r)
	return p
}

func paintFolderPaperSheet(p *ui.Painter, ox, oy float32, pp folderPaperPose, seed uint64, sketchOnly bool, dark bool) {
	cx := ox + pp.cx
	cy := oy + pp.cy
	local := ui.Rect{X: cx - pp.w/2, Y: cy - pp.h/2, W: pp.w, H: pp.h}

	sheetFill := theme.Raised(theme.BgBody())
	sheetBorder := theme.CA(theme.N1000, 0.08)
	shadowCol := theme.RGBF(0, 0, 0, 0.07)
	if dark {
		sheetBorder = design.Alpha(theme.Hex(theme.N00), 0.10)
		shadowCol = theme.RGBF(0, 0, 0, 0.32)
	}

	drawBody := func() {
		p.Shadow(local, 10, 0, 3, 10, 0, shadowCol)
		p.Fill(local, sheetFill, 10)
		p.Stroke(local, sheetBorder, 10, 0.75)

		if !sketchOnly {
			return
		}

		// Subtle faux heading + body text bars on rear fanned papers (matching Mote folder_card.rs).
		rng := seed
		if rng == 0 {
			rng = 0x517cc1b727220a95
		}
		next := func() float32 {
			rng ^= rng << 13
			rng ^= rng >> 7
			rng ^= rng << 17
			return float32(rng%1000) / 1000.0
		}

		pad := float32(11)
		full := max(20, pp.w-2*pad)
		headCol := theme.CA(theme.N900, 0.28)
		lineCol := theme.CA(theme.N1000, 0.09)
		if dark {
			headCol = design.Alpha(design.ColorForeground(), 0.24)
			lineCol = design.Alpha(design.ColorForeground(), 0.09)
		}

		headLen := full * (0.42 + 0.28*next())
		p.Fill(ui.Rect{X: local.X + pad, Y: local.Y + 13, W: headLen, H: 4}, headCol, 2)

		y := local.Y + 26
		limitY := local.Y + pp.h - 16
		for y < limitY {
			var lineW float32
			if next() < 0.22 {
				lineW = full * (0.32 + 0.28*next())
			} else {
				lineW = full * (0.70 + 0.28*next())
			}
			p.Fill(ui.Rect{X: local.X + pad, Y: y, W: lineW, H: 3}, lineCol, 1.5)
			y += 8.5
		}
	}

	if float32(math.Abs(float64(pp.rotDeg))) > 0.01 {
		p.Transform(ui.Rotation(pp.rotDeg), cx, cy, drawBody)
	} else {
		drawBody()
	}
}

func paintFolderBackAndPapers(
	p *ui.Painter,
	r ui.Rect,
	pose folderCardPose,
	seeds []uint64,
	hasFrontReal bool,
	dark, dropOver, selected bool,
) {
	backPath := buildCalmFolderBackPath(r.X, r.Y, pose.w, pose.h, pose.lift)

	// Calibrated back-plate gradient per surface preset:
	// Apple Glass uses airy sky-blue / sapphire-navy glass; Crafted Minimal uses warm architectural stone.
	var backFrom, backTo, backStroke ui.Color
	var strokeW float32 = 0.65
	if dark {
		if theme.IsGlassSurface() {
			backFrom = theme.Hex(0x25385c)
			backTo = theme.Hex(0x1d2c48)
			backStroke = design.Alpha(theme.Hex(0x93c5fd), 0.20)
		} else {
			backFrom = theme.Hex(0x2a2a30)
			backTo = theme.Hex(0x242429)
			backStroke = design.Alpha(theme.Hex(theme.N00), 0.09)
		}
	} else {
		if theme.IsGlassSurface() {
			backFrom = theme.Hex(0xcde0f6)
			backTo = theme.Hex(0xdae7f8)
			backStroke = theme.RGBF(85, 130, 195, 0.16)
		} else {
			backFrom = theme.Hex(0xe9e8e4)
			backTo = theme.Hex(0xf1f0ec)
			backStroke = theme.CA(theme.N1000, 0.07)
		}
	}
	if dropOver {
		backFrom = theme.BlockHover()
		backTo = theme.BlockSelected()
		backStroke = theme.Primary()
		strokeW = 1.5
	} else if selected {
		backStroke = theme.Primary()
		strokeW = 1.5
	}

	p.FillPathGradient(backPath, ui.LinearGradient{
		From:  backFrom,
		To:    backTo,
		Angle: 180,
	})
	p.StrokePath(backPath, strokeW, backStroke)

	// Paint peeking papers back-to-front so rear fanned sheets tuck behind sheet 0.
	for i := len(pose.papers) - 1; i >= 0; i-- {
		var sd uint64
		if i < len(seeds) {
			sd = seeds[i]
		}
		sketchOnly := i > 0 || !hasFrontReal
		paintFolderPaperSheet(p, r.X, r.Y, pose.papers[i], sd, sketchOnly, dark)
	}
}

func paintFolderFrostedFront(
	p *ui.Painter,
	r ui.Rect,
	pose folderCardPose,
	dark, dropOver, selected bool,
) {
	h := pose.h + pose.lift
	yl := pose.yl + pose.lift
	yr := pose.yr + pose.lift
	inset := pose.inset

	frontPath := buildCalmFolderFrontPath(r.X, r.Y, pose.w, h, yl, yr, inset)
	lipPath := buildCalmFolderLipPath(r.X, r.Y, pose.w, yl, yr, inset)

	// Grounded soft shadow sitting cleanly under the front pocket.
	liftAmt := clampF32(-pose.lift/5.0, 0, 1.4)
	shadowRect := ui.Rect{
		X: r.X + 6,
		Y: r.Y + yr + 10,
		W: max(8, pose.w-12),
		H: max(8, h-yr-10),
	}
	shadowAlpha := float32(0.065) + 0.04*liftAmt
	if dark {
		shadowAlpha = 0.36 + 0.08*liftAmt
	}
	p.Shadow(shadowRect, 18, 0, 8+5*liftAmt, 22+8*liftAmt, -2, theme.RGBF(0, 0, 0, shadowAlpha))

	// Frosted translucent glass pocket: airy ice-blue frosted glass in Apple Glass,
	// crisp white-to-stone paper pocket in Crafted Minimal.
	var topGlass, midGlass, botGlass ui.Color
	if dark {
		if theme.IsGlassSurface() {
			topGlass = design.Alpha(theme.Hex(0x293f68), 0.84)
			midGlass = design.Alpha(theme.Hex(0x223456), 0.93)
			botGlass = design.Alpha(theme.Hex(0x1d2d4a), 0.97)
		} else {
			base := theme.Hex(0x2a2a2f)
			topGlass = design.Alpha(base, 0.92)
			midGlass = design.Alpha(theme.Hex(0x252529), 0.97)
			botGlass = design.Alpha(theme.Hex(0x222226), 0.99)
		}
	} else {
		if theme.IsGlassSurface() {
			topGlass = design.Alpha(theme.Hex(0xeaf2fc), 0.86)
			midGlass = design.Alpha(theme.Hex(0xe0ecfa), 0.94)
			botGlass = design.Alpha(theme.Hex(0xd8e7f8), 0.97)
		} else {
			topGlass = design.Alpha(theme.Hex(0xffffff), 0.96)
			midGlass = design.Alpha(theme.Hex(0xf9f9f7), 0.98)
			botGlass = design.Alpha(theme.Hex(0xf3f3f0), 0.99)
		}
	}
	p.FillPathGradient(frontPath, ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: topGlass, At: 0.0},
			{Color: midGlass, At: 0.44},
			{Color: botGlass, At: 1.0},
		},
	})

	// Subtle cool glass sheen overlay separating the pocket from white sheets behind it.
	if dark {
		p.FillPathGradient(frontPath, ui.LinearGradient{
			From:  theme.RGBF(255, 255, 255, 0.055),
			To:    theme.RGBF(0, 0, 0, 0.08),
			Angle: 180,
		})
	} else {
		p.FillPathGradient(frontPath, ui.LinearGradient{
			From:  theme.RGBF(255, 255, 255, 0.24),
			To:    theme.CA(theme.N1000, 0.032),
			Angle: 180,
		})
	}

	// Specular top rim highlight catching more light as the flap leans open on hover.
	openClamped := clampF32(pose.open, 0, 1)
	rimAlpha := float32(0.84) + 0.16*openClamped
	if dark {
		rimAlpha = 0.16 + 0.08*openClamped
	}
	p.StrokePath(lipPath, 1.35, theme.RGBF(255, 255, 255, rimAlpha))

	// Hairline border around the pocket (or primary accent on drag-over / batch selection).
	borderCol := theme.CA(theme.N1000, 0.085)
	var borderW float32 = 0.75
	if dark {
		borderCol = design.Alpha(theme.Hex(theme.N00), 0.11)
	}
	if dropOver || selected {
		borderCol = theme.Primary()
		borderW = 1.5
	}
	p.StrokePath(frontPath, borderW, borderCol)
}

// renderFolderCard renders a 1:1 Mote spring-animated frosted pocket folder card
// with the exact same 5:6 footprint as document cards.
func (a *App) renderFolderCard(
	c *ui.Context,
	snap state.WorkspaceSnapshot,
	node *folderTreeNode,
	cardW, cardH float32,
) {
	if node == nil {
		return
	}
	f := node.Info
	hs := a.homeState()
	itemKey := state.FolderManualOrderKey(f.ID)
	batchMode := hs.batchMode
	selected := batchMode && hs.selectedKeys[itemKey]
	idx := a.workspaceIdx(snap)
	totalItems := idx.folderCounts[f.ID]
	peekDocs := idx.peekDocsForFolder(node, folderPaperSlots)
	dark := theme.Dark()

	// Nested native drag-and-drop targets (notes, whiteboards, and child folders).
	noteDrop := ui.Box(c).Key("home-folder-drop-n-" + f.ID).
		Width(cardW).
		Height(cardH)

	dropOver := false
	if payload, ok := ui.DragOver[state.DragNotePayload](noteDrop); ok && payload.NoteID != "" {
		dropOver = true
	}
	if payload, ok := ui.Drop[state.DragNotePayload](noteDrop); ok && payload.NoteID != "" {
		fid := f.ID
		a.MoveNoteToFolder(payload.NoteID, &fid)
	}

	noteDrop.Children(func() {
		wbDrop := ui.Box(c).Key("home-folder-drop-w-" + f.ID).Fill()
		if payload, ok := ui.DragOver[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
			dropOver = true
		}
		if payload, ok := ui.Drop[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
			fid := f.ID
			a.MoveWhiteboardToFolder(payload.WhiteboardID, &fid)
		}

		wbDrop.Children(func() {
			fldDrop := ui.Box(c).Key("home-folder-drop-f-" + f.ID).Fill()
			if payload, ok := ui.DragOver[state.DragFolderPayload](fldDrop); ok && payload.FolderID != "" && payload.FolderID != f.ID {
				dropOver = true
			}
			if payload, ok := ui.Drop[state.DragFolderPayload](fldDrop); ok && payload.FolderID != "" && payload.FolderID != f.ID {
				fid := f.ID
				a.MoveFolderToParent(payload.FolderID, &fid)
			}

			fldDrop.Children(func() {
				colDrop := ui.Box(c).Key("home-folder-drop-c-" + f.ID).Fill()
				if payload, ok := ui.DragOver[state.DragCollectionPayload](colDrop); ok && payload.DatabaseID != "" {
					dropOver = true
				}
				if payload, ok := ui.Drop[state.DragCollectionPayload](colDrop); ok && payload.DatabaseID != "" {
					fid := f.ID
					a.MoveCollectionToFolder(payload.DatabaseID, &fid)
				}

				colDrop.Children(func() {
					card := ui.Box(c).Key("home-folder-card-" + f.ID).
						Fill().
						Cursor(ui.CursorPointer)

				if !batchMode {
					card.Drag(state.DragFolderPayload{FolderID: f.ID, Name: f.Name})
				}

				hovered := card.Hovered()
				pressed := card.Pressed()
				menuOpen := hs.cardMenuOpen && hs.cardMenuKey == itemKey
				if hovered {
					hs.hoveredCardKey = itemKey
				} else if hs.hoveredCardKey == itemKey {
					hs.hoveredCardKey = ""
				}

				// Advance critically damped spring physics and request next animation frame while moving.
				fx := hs.folderFx(f.ID)
				if pressed && !fx.wasDown {
					fx.dip.v += 2.2
				}
				fx.wasDown = pressed

				hot := hovered || menuOpen
				moving := fx.step(c.Now(), hot, dropOver, c.Preferences().ReduceMotion)
				if moving {
					c.AnimationFrame()
				}

				// Always show 3 fanned peeking sheets when the folder has content, or 2 calm
				// blank sheets when empty so empty folders retain the signature glass pocket feel.
				paperCount := folderPaperSlots
				if len(peekDocs) == 0 {
					paperCount = 2
				}
				pose := computeFolderCardPose(cardW, cardH, fx, paperCount)

				seeds := make([]uint64, paperCount)
				for i := 0; i < paperCount; i++ {
					if i < len(peekDocs) {
						seeds[i] = folderPaperSeed(peekDocs[i].ID)
					} else {
						seeds[i] = folderPaperSeed(fmt.Sprintf("%s:slot:%d", f.ID, i))
					}
				}
				hasFrontReal := len(peekDocs) > 0

				// Layer 1: GPU-painted back plate + 3 fanned tilted paper sheets.
				card.Draw(func(p *ui.Painter, r ui.Rect) {
					paintFolderBackAndPapers(p, r, pose, seeds, hasFrontReal, dark, dropOver, selected)
				})

				var actionClicked bool

				card.Children(func() {
					// Layer 2: Real child document title & preview lines overlaid on front paper sheet 0,
					// gliding upward in lockstep with fx.papers[0].
					if hasFrontReal && len(pose.papers) > 0 {
						frontPaper := pose.papers[0]
						a.renderFolderFrontPaperContent(c, peekDocs[0], frontPaper)
					}

					// Layer 3: Frosted translucent glass front pocket painted ABOVE the peeking sheets.
					ui.Box(c).Key("home-folder-glass-" + f.ID).
						Absolute().
						Left(0).
						Top(0).
						Right(0).
						Bottom(0).
						ZIndex(3).
						IgnoreInput(true).
						Draw(func(p *ui.Painter, r ui.Rect) {
							paintFolderFrostedFront(p, r, pose, dark, dropOver, selected)
						})

					// Layer 4: Bottom-left bold folder name + muted item count, plus silent hover "…" button.
					bottomInset := max(float32(10), 14-pose.lift)
					ui.Row(c).Key("home-folder-meta-" + f.ID).
						Absolute().
						Left(16).
						Right(12).
						Bottom(bottomInset).
						ZIndex(4).
						AlignItems(ui.End).
						Justify(ui.SpaceBetween).
						Gap(8).
						Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, f.Name).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(15).
									FontWeight(600).
									FixedLineHeight(20).
									TextColor(design.ColorForeground())
								ui.Text(c, formatItemCount(totalItems)).
									SingleLine().
									Font(theme.UIFamily()).
									FontSize(design.TextXS).
									FixedLineHeight(design.TextXSLine).
									TextColor(design.ColorMutedForeground())
							})

							// Fixed 24pt action slot reserved at rest & on hover so hovering "…" causes 0pt title shift.
							ui.Row(c).Key("home-folder-more-slot-" + f.ID).
								Size(24, 24).
								Center().
								Shrink(0).
								Children(func() {
									if !batchMode && (hovered || menuOpen) {
										var moreBtn ui.Element
										moreBtn = design.GhostButton("home-folder-more-" + f.ID).
											Size(design.ButtonXs).
											Width(24).
											Height(24).
											Icon("ellipsis").
											Selected(menuOpen).
											Tooltip("Folder actions").
											OnClick(func() {
												actionClicked = true
												a.openHomeFolderMenu(f, moreBtn.Bounds())
											}).
											Render(c).
											Label("Folder actions")
									}
								})
						})

					// Layer 5: Clean top-left design.Checkbox in batch management mode.
					if batchMode {
						ui.Box(c).Key("home-folder-chk-wrap-" + f.ID).
							Absolute().
							Left(12).
							Top(folderTabFraction*cardH + 12 + pose.lift).
							ZIndex(5).
							Children(func() {
								design.Checkbox(c, selected,
									design.WithCheckboxID("home-chk-"+itemKey),
									design.WithCheckboxOnClick(func() {
										actionClicked = true
										hs.toggleSelected(itemKey)
									}),
								)
							})
					}
				})

				if !batchMode && card.RightClicked() {
					actionClicked = true
					a.openHomeFolderMenu(f, card.Bounds())
				}

				if !actionClicked && card.Clicked() {
					if batchMode {
						hs.toggleSelected(itemKey)
					} else {
						a.OpenFolder(f.ID)
					}
				}
				})
			})
		})
	})
}

func (a *App) renderFolderFrontPaperContent(c *ui.Context, doc state.DocItem, paper folderPaperPose) {
	left := paper.cx - paper.w/2
	top := paper.cy - paper.h/2

	sheet := ui.Box(c).Key("home-folder-peek-" + doc.ID).
		Absolute().
		Left(left).
		Top(top).
		Width(paper.w).
		Height(paper.h).
		ZIndex(2).
		Radius(10).
		Clip().
		IgnoreInput(true)

	sheet.Children(func() {
		if doc.Kind == state.DocKindWhiteboard {
			thumbSVG := a.resolveHomeWhiteboardThumbSVG(doc, theme.Dark())
			ui.Column(c).Fill().Padding(10, 11).Gap(5).Children(func() {
				ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "board", 11, design.ColorMutedForeground())
					ui.Text(c, doc.DisplayTitle()).
						SingleLine().
						Grow(1).
						MinWidth(0).
						Font(theme.UIFamily()).
						FontSize(11).
						FontWeight(600).
						FixedLineHeight(15).
						TextColor(design.ColorForeground())
				})
				if thumbSVG != nil {
					ui.Box(c).FillWidth().Height(max(36, paper.h*0.42)).Center().Children(func() {
						ui.Image(c, thumbSVG).Fill().Fit(ui.Contain)
					})
				}
			})
			return
		}

		preview := a.getOrLoadHomeNotePreview(doc.ID, doc.UpdatedAt)
		ui.Column(c).Fill().Padding(10, 11).Gap(3.5).Children(func() {
			ui.Text(c, truncateRunes(doc.DisplayTitle(), 26)).
				SingleLine().
				Font(theme.UIFamily()).
				FontSize(11.5).
				FontWeight(600).
				FixedLineHeight(15).
				TextColor(design.ColorForeground())

			if preview != nil && len(preview.Blocks) > 0 {
				a.renderMiniNoteBlocks(c, "fpeek-"+doc.ID, preview.Blocks, 4, true)
			} else {
				lines := splitHomeExcerptLines(doc.Excerpt, 3)
				for idx, ln := range lines {
					ui.Text(c, ln).Key(fmt.Sprintf("fpeek-ex-%s-%d", doc.ID, idx)).
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(9).
						FixedLineHeight(13).
						TextColor(design.ColorMutedForeground())
				}
			}
		})
	})
}

func clampF32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
