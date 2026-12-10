package shell

import (
	"container/list"
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/state"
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
		open:  newSpringScalar(0, 320, 20),
		mouth: newSpringScalar(0, 360, 22),
		papers: [folderPaperSlots]springScalar{
			newSpringScalar(0, 380, 21), // front paper springs crisply forward
			newSpringScalar(0, 285, 19), // middle paper trails fluidly
			newSpringScalar(0, 215, 17), // rear paper fans softly behind
		},
		dip: newSpringScalar(0, 580, 20),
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

const folderBackPathCacheCap = 64

type folderBackPathKey struct {
	w2, h2 int32
}

type folderBackPathEntry struct {
	key  folderBackPathKey
	path *ui.Path
}

var (
	folderBackPathMu    sync.Mutex
	folderBackPathLRU   = list.New()
	folderBackPathCache = make(map[folderBackPathKey]*list.Element, folderBackPathCacheCap)
)

// cachedCalmFolderBackPath returns an origin-relative (0, 0) folder back-plate vector path keyed
// by half-point quantized card dimensions, bounded by a 64-entry LRU cache. Drawing it through
// p.Transform(ui.Translation(...)) keeps local flattened coordinates constant across hover lift
// springs and scroll offsets so mygo's MaskAtlas stays hot instead of forcing synchronous Metal
// pipeline waits.
func cachedCalmFolderBackPath(w, h float32) *ui.Path {
	key := folderBackPathKey{
		w2: int32(math.Round(float64(w) * 2)),
		h2: int32(math.Round(float64(h) * 2)),
	}
	folderBackPathMu.Lock()
	if el, ok := folderBackPathCache[key]; ok {
		folderBackPathLRU.MoveToBack(el)
		p := el.Value.(folderBackPathEntry).path
		folderBackPathMu.Unlock()
		return p
	}
	folderBackPathMu.Unlock()

	p := buildCalmFolderBackPath(0, 0, float32(key.w2)/2, float32(key.h2)/2, 0)

	folderBackPathMu.Lock()
	if el, ok := folderBackPathCache[key]; ok {
		folderBackPathLRU.MoveToBack(el)
		existing := el.Value.(folderBackPathEntry).path
		folderBackPathMu.Unlock()
		return existing
	}
	el := folderBackPathLRU.PushBack(folderBackPathEntry{key: key, path: p})
	folderBackPathCache[key] = el
	for folderBackPathLRU.Len() > folderBackPathCacheCap {
		front := folderBackPathLRU.Front()
		if front == nil {
			break
		}
		evicted := folderBackPathLRU.Remove(front).(folderBackPathEntry)
		delete(folderBackPathCache, evicted.key)
	}
	folderBackPathMu.Unlock()
	return p
}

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

func paintFolderPaperSheet(p *ui.Painter, ox, oy float32, pp folderPaperPose, seed uint64, sketchOnly, withShadow, dark bool) {
	cx := ox + pp.cx
	cy := oy + pp.cy
	local := ui.Rect{X: cx - pp.w/2, Y: cy - pp.h/2, W: pp.w, H: pp.h}

	var sheetFill, sheetBorder, shadowCol, headCol, lineCol ui.Color
	theme.WithDark(dark, func() {
		sheetFill = design.ColorSurfaceCard()
		if dark {
			sheetBorder = design.Alpha(theme.Hex(theme.N00), 0.12)
			shadowCol = theme.RGBF(0, 0, 0, 0.36)
			headCol = design.Alpha(design.ColorForeground(), 0.24)
			lineCol = design.Alpha(design.ColorForeground(), 0.09)
		} else {
			sheetBorder = theme.CA(theme.N1000, 0.08)
			shadowCol = theme.RGBF(0, 0, 0, 0.07)
			headCol = theme.CA(theme.N900, 0.28)
			lineCol = theme.CA(theme.N1000, 0.09)
		}
	})

	drawBody := func() {
		if withShadow {
			p.Shadow(local, 10, 0, 3, 10, 0, shadowCol)
		}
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

type folderGlassTone struct {
	backFrom, backTo, backStroke ui.Color
	frontTop, frontMid, frontBot ui.Color
	accent                       ui.Color
}

// folderToneForID returns a deterministic, translucent Apple Liquid Glass pastel tone
// for a folder ID (zero configuration required, stable across sessions).
func folderToneForID(folderID string, dark bool) folderGlassTone {
	idx := int(folderPaperSeed(folderID) % 6)
	if dark {
		switch idx {
		case 1: // Emerald Sea Glass
			return folderGlassTone{
				backFrom: design.Alpha(theme.Hex(0x194d40), 0.72), backTo: design.Alpha(theme.Hex(0x10332b), 0.56), backStroke: design.Alpha(theme.Hex(0x99f6e4), 0.36),
				frontTop: design.Alpha(theme.Hex(0x2cd4aa), 0.24), frontMid: design.Alpha(theme.Hex(0x1b6654), 0.40), frontBot: design.Alpha(theme.Hex(0x103c32), 0.58),
				accent: theme.Hex(0x6ee7b7),
			}
		case 2: // Amethyst Prism Glass
			return folderGlassTone{
				backFrom: design.Alpha(theme.Hex(0x3b2f70), 0.72), backTo: design.Alpha(theme.Hex(0x241c4a), 0.56), backStroke: design.Alpha(theme.Hex(0xddd6fe), 0.38),
				frontTop: design.Alpha(theme.Hex(0x9f85ff), 0.24), frontMid: design.Alpha(theme.Hex(0x4c3d8f), 0.40), frontBot: design.Alpha(theme.Hex(0x2a2157), 0.58),
				accent: theme.Hex(0xc4b5fd),
			}
		case 3: // Amber Copper Glass (warm translucent copper-amber, calibrated for cool dark backdrop)
			return folderGlassTone{
				backFrom: design.Alpha(theme.Hex(0x6b3a1e), 0.74), backTo: design.Alpha(theme.Hex(0x452312), 0.58), backStroke: design.Alpha(theme.Hex(0xfed7aa), 0.34),
				frontTop: design.Alpha(theme.Hex(0xf59e56), 0.24), frontMid: design.Alpha(theme.Hex(0x7c4322), 0.42), frontBot: design.Alpha(theme.Hex(0x4a2614), 0.60),
				accent: theme.Hex(0xf5a962),
			}
		case 4: // Rose Quartz Glass
			return folderGlassTone{
				backFrom: design.Alpha(theme.Hex(0x612a3f), 0.72), backTo: design.Alpha(theme.Hex(0x3e1a28), 0.56), backStroke: design.Alpha(theme.Hex(0xfbcfe8), 0.36),
				frontTop: design.Alpha(theme.Hex(0xf472b6), 0.24), frontMid: design.Alpha(theme.Hex(0x75334c), 0.40), frontBot: design.Alpha(theme.Hex(0x441d2c), 0.58),
				accent: theme.Hex(0xf472b6),
			}
		case 5: // Glacier Cyan Glass
			return folderGlassTone{
				backFrom: design.Alpha(theme.Hex(0x184757), 0.72), backTo: design.Alpha(theme.Hex(0x0f2f3b), 0.56), backStroke: design.Alpha(theme.Hex(0xa5f3fc), 0.38),
				frontTop: design.Alpha(theme.Hex(0x38bdf8), 0.25), frontMid: design.Alpha(theme.Hex(0x1c5970), 0.40), frontBot: design.Alpha(theme.Hex(0x103645), 0.58),
				accent: theme.Hex(0x67e8f9),
			}
		default: // Sapphire Ice Glass
			return folderGlassTone{
				backFrom: design.Alpha(theme.Hex(0x1f3e78), 0.72), backTo: design.Alpha(theme.Hex(0x142952), 0.56), backStroke: design.Alpha(theme.Hex(0xbfdbfe), 0.40),
				frontTop: design.Alpha(theme.Hex(0x60a5fa), 0.26), frontMid: design.Alpha(theme.Hex(0x264c91), 0.40), frontBot: design.Alpha(theme.Hex(0x162f5e), 0.58),
				accent: theme.Hex(0x93c5fd),
			}
		}
	}

	switch idx {
	case 1: // Mint Sea Glass
		return folderGlassTone{
			backFrom: design.Alpha(theme.Hex(0x88dec0), 0.58), backTo: design.Alpha(theme.Hex(0xb8f0dc), 0.44), backStroke: theme.RGBF(255, 255, 255, 0.86),
			frontTop: design.Alpha(theme.Hex(0xd8fbf0), 0.24), frontMid: design.Alpha(theme.Hex(0xa8ebd4), 0.38), frontBot: design.Alpha(theme.Hex(0x86dfc2), 0.54),
			accent: theme.Hex(0x059669),
		}
	case 2: // Iris Lavender Glass
		return folderGlassTone{
			backFrom: design.Alpha(theme.Hex(0xb2a6f8), 0.58), backTo: design.Alpha(theme.Hex(0xd0c8fc), 0.44), backStroke: theme.RGBF(255, 255, 255, 0.86),
			frontTop: design.Alpha(theme.Hex(0xedeaff), 0.24), frontMid: design.Alpha(theme.Hex(0xccc2fc), 0.38), frontBot: design.Alpha(theme.Hex(0xb4a6fa), 0.54),
			accent: theme.Hex(0x7c3aed),
		}
	case 3: // Sunlit Peach-Amber Glass
		return folderGlassTone{
			backFrom: design.Alpha(theme.Hex(0xf2c288), 0.58), backTo: design.Alpha(theme.Hex(0xf8dab4), 0.44), backStroke: theme.RGBF(255, 255, 255, 0.86),
			frontTop: design.Alpha(theme.Hex(0xfff3e2), 0.24), frontMid: design.Alpha(theme.Hex(0xfad9b0), 0.38), frontBot: design.Alpha(theme.Hex(0xf2c48c), 0.54),
			accent: theme.Hex(0xd97706),
		}
	case 4: // Blossom Rose Glass
		return folderGlassTone{
			backFrom: design.Alpha(theme.Hex(0xf0a8bf), 0.58), backTo: design.Alpha(theme.Hex(0xf7c8d7), 0.44), backStroke: theme.RGBF(255, 255, 255, 0.86),
			frontTop: design.Alpha(theme.Hex(0xffeaf1), 0.24), frontMid: design.Alpha(theme.Hex(0xf9c6d6), 0.38), frontBot: design.Alpha(theme.Hex(0xf0a8c0), 0.54),
			accent: theme.Hex(0xe11d48),
		}
	case 5: // Glacier Aqua Glass
		return folderGlassTone{
			backFrom: design.Alpha(theme.Hex(0x82d2e8), 0.58), backTo: design.Alpha(theme.Hex(0xb4e7f4), 0.44), backStroke: theme.RGBF(255, 255, 255, 0.86),
			frontTop: design.Alpha(theme.Hex(0xe0f8ff), 0.24), frontMid: design.Alpha(theme.Hex(0xa8e2f2), 0.38), frontBot: design.Alpha(theme.Hex(0x82cfe6), 0.54),
			accent: theme.Hex(0x0284c7),
		}
	default: // Cerulean Sky Glass
		return folderGlassTone{
			backFrom: design.Alpha(theme.Hex(0x8cbef8), 0.58), backTo: design.Alpha(theme.Hex(0xbad9fc), 0.44), backStroke: theme.RGBF(255, 255, 255, 0.88),
			frontTop: design.Alpha(theme.Hex(0xe4f1ff), 0.24), frontMid: design.Alpha(theme.Hex(0xb4d6fc), 0.38), frontBot: design.Alpha(theme.Hex(0x8ebff8), 0.54),
			accent: theme.Hex(0x2563eb),
		}
	}
}

func paintFolderBackAndPapers(
	p *ui.Painter,
	r ui.Rect,
	pose folderCardPose,
	seeds []uint64,
	hasFrontReal bool,
	tone folderGlassTone,
	dark, dropOver, selected bool,
) {
	backPath := cachedCalmFolderBackPath(pose.w, pose.h)

	backFrom, backTo, backStroke := tone.backFrom, tone.backTo, tone.backStroke
	var strokeW float32 = 0.65
	if dropOver {
		backFrom = theme.BlockHover()
		backTo = theme.BlockSelected()
		backStroke = design.ColorBrandAccent()
		strokeW = 1.5
	} else if selected {
		backStroke = design.ColorBrandAccent()
		strokeW = 1.5
	}

	p.Transform(ui.Translation(r.X, r.Y+pose.lift), 0, 0, func() {
		p.FillPathGradient(backPath, ui.LinearGradient{
			From:  backFrom,
			To:    backTo,
			Angle: 180,
		})
		p.StrokePath(backPath, strokeW, backStroke)
	})

	// Paint peeking papers back-to-front so rear fanned sheets tuck behind sheet 0.
	// Skip the blurred shadow on the rear-most barely visible sheet (i >= 2).
	for i := len(pose.papers) - 1; i >= 0; i-- {
		var sd uint64
		if i < len(seeds) {
			sd = seeds[i]
		}
		sketchOnly := i > 0 || !hasFrontReal
		paintFolderPaperSheet(p, r.X, r.Y, pose.papers[i], sd, sketchOnly, i < 2, dark)
	}
}

func blendFolderOpaqueStop(fg, base ui.Color, outAlpha float32) ui.Color {
	a := clampF32(float32(fg.A)/255.0, 0, 1)
	mix := func(fc, bc uint8) uint8 {
		v := float32(fc)*a + float32(bc)*(1-a)
		return uint8(clampF32(v+0.5, 0, 255))
	}
	return ui.Color{
		R: mix(fg.R, base.R),
		G: mix(fg.G, base.G),
		B: mix(fg.B, base.B),
		A: uint8(clampF32(outAlpha*255.0+0.5, 0, 255)),
	}
}

func paintFolderFrostedFront(
	p *ui.Painter,
	r ui.Rect,
	pose folderCardPose,
	tone folderGlassTone,
	dark, opaque, dropOver, selected bool,
) {
	h := pose.h + pose.lift
	yr := pose.yr + pose.lift
	inset := pose.inset

	// Render the front frosted pocket exclusively with analytic GPU rounded-rectangle ops
	// (no dynamic vector paths or ClipPath) so hover spring flare never churns MaskAtlas.
	frontRect := ui.Rect{
		X: r.X + inset*0.5,
		Y: r.Y + yr,
		W: max(16, pose.w-inset),
		H: max(16, h-yr),
	}
	frontR := clampF32(18, 6, min(frontRect.W/4, frontRect.H/4))

	// Grounded soft shadow sitting cleanly under the front pocket.
	liftAmt := clampF32(-pose.lift/5.0, 0, 1.4)
	shadowRect := ui.Rect{
		X: frontRect.X + 6,
		Y: frontRect.Y + 10,
		W: max(8, frontRect.W-12),
		H: max(8, frontRect.H-10),
	}
	shadowAlpha := float32(0.065) + 0.04*liftAmt
	if dark {
		shadowAlpha = 0.36 + 0.08*liftAmt
	}
	p.Shadow(shadowRect, frontR, 0, 8+5*liftAmt, 22+8*liftAmt, -2, theme.RGBF(0, 0, 0, shadowAlpha))

	// Layered translucent frosted-acrylic pocket fill (zero per-folder Metal backdrop readback
	// passes so dense grids of folders keep constant O(1) GPU pass counts during hover and scroll).
	base := theme.Hex(0xf3f7fd)
	if dark {
		base = theme.Hex(0x162035)
	}
	var aTop, aMid, aBot float32 = 0.76, 0.84, 0.92
	if dark {
		aTop, aMid, aBot = 0.72, 0.81, 0.90
	}
	if opaque {
		aTop, aMid, aBot = 0.93, 0.95, 0.98
	}
	frontTop := blendFolderOpaqueStop(tone.frontTop, base, aTop)
	frontMid := blendFolderOpaqueStop(tone.frontMid, base, aMid)
	frontBot := blendFolderOpaqueStop(tone.frontBot, base, aBot)

	p.FillGradient(frontRect, ui.LinearGradient{
		Angle: 174,
		Stops: []ui.GradientStop{
			{Color: frontTop, At: 0.0},
			{Color: frontMid, At: 0.48},
			{Color: frontBot, At: 1.0},
		},
	}, frontR)

	// Multi-stop diagonal glossy acrylic-glass flare simulating sunlit studio dome reflection.
	if dark {
		p.FillGradient(frontRect, ui.LinearGradient{
			Angle: 132,
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(238, 248, 255, 0.24), At: 0.0},
				{Color: theme.RGBF(180, 222, 255, 0.07), At: 0.34},
				{Color: ui.Transparent, At: 0.56},
				{Color: theme.RGBF(214, 204, 255, 0.11), At: 1.0},
			},
		}, frontR)
	} else {
		p.FillGradient(frontRect, ui.LinearGradient{
			Angle: 132,
			Stops: []ui.GradientStop{
				{Color: theme.RGBF(255, 255, 255, 0.62), At: 0.0},
				{Color: theme.RGBF(255, 255, 255, 0.20), At: 0.34},
				{Color: theme.RGBF(255, 255, 255, 0.03), At: 0.56},
				{Color: theme.RGBF(255, 255, 255, 0.34), At: 1.0},
			},
		}, frontR)
	}

	// Thick beveled liquid meniscus crest clipped to the upper curved pocket lip (analytic SDF).
	openClamped := clampF32(pose.open, 0, 1)
	lipClip := ui.Rect{X: frontRect.X - 2, Y: frontRect.Y - 1, W: frontRect.W + 4, H: frontR + 1}
	lipRect := ui.Rect{X: frontRect.X, Y: frontRect.Y + 0.75, W: frontRect.W, H: frontRect.H}
	p.Clip(lipClip, 0, func() {
		if dark {
			p.Stroke(lipRect, design.Alpha(tone.accent, 0.18+0.12*openClamped), frontR, 2.6)
			p.Stroke(lipRect, theme.RGBF(242, 249, 255, 0.46+0.20*openClamped), frontR, 1.35)
		} else {
			p.Stroke(lipRect, theme.RGBF(255, 255, 255, 0.44+0.18*openClamped), frontR, 3.2)
			p.Stroke(lipRect, theme.RGBF(255, 255, 255, 0.96), frontR, 1.75)
		}
	})

	// Crisp luminous Fresnel glass rim around the entire front pocket.
	borderCol := theme.RGBF(255, 255, 255, 0.84)
	var borderW float32 = 1.05
	if dark {
		borderCol = design.Alpha(theme.Hex(0xe8f2ff), 0.30)
	}
	if dropOver || selected {
		borderCol = design.ColorBrandAccent()
		borderW = 1.75
	}
	p.Stroke(frontRect, borderCol, frontR, borderW)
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
	totalItems := idx.folderTotalItems[f.ID]
	countLabel := folderDisplayCountLabel(idx, f.ID)
	peekDocs := idx.peekDocsForFolder(node, folderPaperSlots)
	dark := theme.Dark()

	// Keep one ui.Box per payload type: mygo@v0.10.0/ui/dragdrop.go overwrites e.st.accepts
	// on every ui.DragOver[T]/ui.Drop[T] call, so merging multiple types onto a single element
	// breaks dropping all payload types except the last registered one.
	dropBox := ui.Box(c).Key("home-folder-drop-note-" + f.ID).
		Width(cardW).
		Height(cardH)

	dropOver := false
	if payload, ok := ui.DragOver[state.DragNotePayload](dropBox); ok && payload.NoteID != "" {
		dropOver = true
	}
	if payload, ok := ui.Drop[state.DragNotePayload](dropBox); ok && payload.NoteID != "" {
		fid := f.ID
		a.MoveNoteToFolder(payload.NoteID, &fid)
	}

	dropBox.Children(func() {
		wbDrop := ui.Box(c).Key("home-folder-drop-wb-" + f.ID).Fill()
		if payload, ok := ui.DragOver[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
			dropOver = true
		}
		if payload, ok := ui.Drop[state.DragWhiteboardPayload](wbDrop); ok && payload.WhiteboardID != "" {
			fid := f.ID
			a.MoveWhiteboardToFolder(payload.WhiteboardID, &fid)
		}
		wbDrop.Children(func() {
			folderDrop := ui.Box(c).Key("home-folder-drop-folder-" + f.ID).Fill()
			if payload, ok := ui.DragOver[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" && !idx.getFolderDescendants(payload.FolderID)[f.ID] {
				dropOver = true
			}
			if payload, ok := ui.Drop[state.DragFolderPayload](folderDrop); ok && payload.FolderID != "" && !idx.getFolderDescendants(payload.FolderID)[f.ID] {
				fid := f.ID
				a.MoveFolderToParent(payload.FolderID, &fid)
			}
			folderDrop.Children(func() {
				colDrop := ui.Box(c).Key("home-folder-drop-col-" + f.ID).Fill()
				if payload, ok := ui.DragOver[state.DragCollectionPayload](colDrop); ok && payload.DatabaseID != "" {
					dropOver = true
				}
				if payload, ok := ui.Drop[state.DragCollectionPayload](colDrop); ok && payload.DatabaseID != "" {
					fid := f.ID
					a.MoveCollectionToFolder(payload.DatabaseID, &fid)
				}
				colDrop.Children(func() {
					card := ui.Box(c).Key("home-folder-card-" + f.ID).
						Role(ui.RoleListItem).
						Label(f.Name).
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
					kbFocused := hs.kbNavActive && hs.kbFocusKey == itemKey
					if kbFocused && hs.kbScrollToFocus {
						design.ScrollMenuRowIntoView(c, card, true)
						hs.kbScrollToFocus = false
					}
					opaqueFront := theme.OpaqueWindow() || c.Preferences().ReduceTransparency
					moving := fx.step(c.Now(), hot, dropOver, c.Preferences().ReduceMotion || c.Instant())
					if moving {
						c.AnimationFrame()
					}

					tone := folderToneForID(f.ID, dark)

					// Direct collections in this folder (pre-indexed & lazily sorted by UpdatedAt desc).
					folderCols := idx.getFolderColsByUpdated(f.ID)

					// Dynamic paper stack count reflecting real contents:
					// 0 items -> clean empty pocket; 1 -> 1 upright sheet; 2 -> 2 fanned; 3+ -> full 3 fanned.
					// Keep peeking sheets for subfolder-only folders so the front sheet displays the subfolder index.
					realCount := totalItems
					if realCount < len(peekDocs) {
						realCount = len(peekDocs)
					}
					if realCount == 0 && len(node.Children) > 0 {
						realCount = len(node.Children)
					}
					paperCount := min(folderPaperSlots, max(0, realCount))
					pose := computeFolderCardPose(cardW, cardH, fx, paperCount)

					// Choose the front sheet's live preview content:
					// newest among Collection vs Note/Whiteboard, falling back to Subfolder index when only subfolders exist.
					var frontCol *model.Database
					var frontDoc *state.DocItem
					if len(folderCols) > 0 && (len(peekDocs) == 0 || folderCols[0].UpdatedAt > peekDocs[0].UpdatedAt) {
						frontCol = &folderCols[0]
					} else if len(peekDocs) > 0 {
						frontDoc = &peekDocs[0]
					}
					hasFrontSubfolders := frontCol == nil && frontDoc == nil && len(node.Children) > 0
					hasFrontReal := frontCol != nil || frontDoc != nil || hasFrontSubfolders

					var seedBuf [folderPaperSlots]uint64
					seeds := seedBuf[:paperCount]
					for i := 0; i < paperCount; i++ {
						if i < len(peekDocs) {
							seeds[i] = folderPaperSeed(peekDocs[i].ID)
						} else {
							seeds[i] = folderPaperSeed(fmt.Sprintf("%s:slot:%d", f.ID, i))
						}
					}

					// Layer 1: GPU-painted back plate + authentic fanned tilted paper sheets.
					card.Draw(func(p *ui.Painter, r ui.Rect) {
						paintFolderBackAndPapers(p, r, pose, seeds, hasFrontReal, tone, dark, dropOver, selected)
					})

					var actionClicked bool

					card.Children(func() {
						// Layer 2: Real child content (Note, Whiteboard, Collection, or Subfolder index)
						// overlaid on front paper sheet 0, gliding upward in lockstep with fx.papers[0].
						if hasFrontReal && len(pose.papers) > 0 {
							frontPaper := pose.papers[0]
							switch {
							case frontCol != nil:
								a.renderFolderFrontCollectionContent(c, snap, idx, *frontCol, frontPaper)
							case frontDoc != nil:
								a.renderFolderFrontPaperContent(c, *frontDoc, frontPaper)
							case hasFrontSubfolders:
								a.renderFolderFrontSubfoldersContent(c, idx, node.Children, frontPaper)
							}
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
								paintFolderFrostedFront(p, r, pose, tone, dark, opaqueFront, dropOver, selected || kbFocused)
							})

						// Layer 4: Bottom-left bold folder name + muted item count + subtle content-type icons, plus hover "…" button.
						hasBoards := len(node.Boards) > 0
						hasCols := len(folderCols) > 0
						hasSubs := len(node.Children) > 0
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
									ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(c, countLabel).
											SingleLine().
											Font(theme.UIFamily()).
											FontSize(design.TextXS).
											FixedLineHeight(design.TextXSLine).
											TextColor(design.ColorMutedForeground())
										if hasSubs || hasCols || hasBoards {
											ui.Row(c).Gap(3.5).AlignItems(ui.Center).Children(func() {
												if hasSubs {
													ui.Row(c).Tooltip("Contains folders").AlignItems(ui.Center).Children(func() {
														design.Icon(c, "folder", 10, design.Alpha(design.ColorMutedForeground(), 0.72))
													})
												}
												if hasCols {
													ui.Row(c).Tooltip("Contains collections").AlignItems(ui.Center).Children(func() {
														design.Icon(c, "layers", 10, design.Alpha(design.ColorMutedForeground(), 0.72))
													})
												}
												if hasBoards {
													ui.Row(c).Tooltip("Contains canvases").AlignItems(ui.Center).Children(func() {
														design.Icon(c, "board", 10, design.Alpha(design.ColorMutedForeground(), 0.72))
													})
												}
											})
										}
									})
								})

								// Fixed 24pt action slot reserved at rest & on hover so hovering "…" causes 0pt title shift.
								ui.Row(c).Key("home-folder-more-slot-"+f.ID).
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

func (a *App) renderFolderFrontCollectionContent(c *ui.Context, snap state.WorkspaceSnapshot, idx *workspaceIndex, db model.Database, paper folderPaperPose) {
	left := paper.cx - paper.w/2
	top := paper.cy - paper.h/2

	sheet := ui.Box(c).Key("home-folder-peek-col-" + db.ID).
		Absolute().
		Left(left).
		Top(top).
		Width(paper.w).
		Height(paper.h).
		ZIndex(2).
		Radius(10).
		Clip().
		IgnoreInput(true)

	title := strings.TrimSpace(db.Name)
	if title == "" {
		title = "Collection"
	}
	idx.ensureCollectionIndex(snap)
	dbRows := idx.rowsByDB[db.ID]
	limitRows := min(len(dbRows), 3)
	var rowsBuf [3]string
	rows := rowsBuf[:0]
	for i := 0; i < limitRows; i++ {
		rows = append(rows, noteDisplayTitle(dbRows[i].Title, dbRows[i].Excerpt))
	}

	sheet.Children(func() {
		ui.Column(c).Fill().Padding(10, 11).Gap(5).Children(func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				design.Icon(c, "layers", 11, design.ColorBrandAccent())
				ui.Text(c, truncateRunes(title, 22)).
					SingleLine().
					Grow(1).
					MinWidth(0).
					Font(theme.UIFamily()).
					FontSize(11).
					FontWeight(600).
					FixedLineHeight(15).
					TextColor(design.ColorForeground())
			})
			ui.Column(c).FillWidth().Radius(4).Border(0.5, theme.TableLine()).Clip().Children(func() {
				ui.Row(c).FillWidth().Padding(2.5, 5).Background(theme.TableHeader()).Children(func() {
					ui.Text(c, "Name").
						SingleLine().
						Font(theme.UIFamily()).
						FontSize(7.5).
						FontWeight(600).
						TextColor(design.ColorMutedForeground())
				})
				if len(rows) == 0 {
					ui.Row(c).FillWidth().Padding(3, 5).Children(func() {
						ui.Text(c, "No records yet").
							SingleLine().
							Font(theme.UIFamily()).
							FontSize(8).
							TextColor(design.ColorPlaceholder())
					})
				} else {
					for i, rTitle := range rows {
						rowEl := ui.Row(c).FillWidth().Padding(2.5, 5)
						if i > 0 {
							rowEl.BorderWidth(0.5, 0, 0, 0).BorderColor(theme.TableLine())
						}
						rowEl.Children(func() {
							ui.Text(c, truncateRunes(rTitle, 24)).
								SingleLine().
								Font(theme.UIFamily()).
								FontSize(8).
								TextColor(design.ColorMutedForeground())
						})
					}
				}
			})
		})
	})
}

func (a *App) renderFolderFrontSubfoldersContent(c *ui.Context, idx *workspaceIndex, subs []*folderTreeNode, paper folderPaperPose) {
	left := paper.cx - paper.w/2
	top := paper.cy - paper.h/2

	sheet := ui.Box(c).Key("home-folder-peek-subs").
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
		ui.Column(c).Fill().Padding(10, 11).Gap(4.5).Children(func() {
			limit := min(len(subs), 3)
			for i := 0; i < limit; i++ {
				sub := subs[i]
				if sub == nil {
					continue
				}
				subTone := folderToneForID(sub.Info.ID, theme.Dark())
				cnt := idx.folderTotalItems[sub.Info.ID]
				cntText := fmt.Sprintf("%d", cnt)
				if cnt == 0 && len(sub.Children) > 0 {
					cntText = formatFolderCount(len(sub.Children))
				}
				ui.Row(c).Key("fpeek-sub-" + sub.Info.ID).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
					design.Icon(c, "folder", 10, subTone.accent)
					ui.Text(c, truncateRunes(sub.Info.Name, 18)).
						SingleLine().
						Grow(1).
						MinWidth(0).
						Font(theme.UIFamily()).
						FontSize(9.5).
						FontWeight(500).
						FixedLineHeight(13.5).
						TextColor(design.ColorForeground())
					ui.Text(c, cntText).
						SingleLine().
						Shrink(0).
						Font(theme.UIFamily()).
						FontSize(8).
						TextColor(design.ColorPlaceholder())
				})
			}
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
					plateBg := theme.RGBF(241, 245, 252, 0.94)
					plateBorder := theme.RGBF(15, 23, 42, 0.14)
					if theme.Dark() {
						plateBg = theme.RGBF(255, 255, 255, 0.09)
						plateBorder = theme.RGBF(226, 232, 240, 0.20)
					}
					ui.Box(c).
						FillWidth().
						Height(max(44, paper.h*0.48)).
						Padding(4).
						Radius(6).
						Background(plateBg).
						Border(0.75, plateBorder).
						Clip().
						Center().
						Children(func() {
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
					_, segs := parseMiniPlainWithInlineMath(ln, 76)
					a.renderMiniTextBlock(c, fmt.Sprintf("fpeek-ex-%s-%d", doc.ID, idx), ln, segs, miniTextOpts{
						fontSize:   9,
						lineHeight: 13,
						maxLines:   1,
						compact:    true,
						color:      design.ColorMutedForeground(),
					})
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
