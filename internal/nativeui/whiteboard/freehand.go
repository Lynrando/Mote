package whiteboard

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

// FreehandOptions configures the pure-Go perfect-freehand variable-width ink outline engine.
type FreehandOptions struct {
	Size             float64
	Thinning         float64
	Smoothing        float64
	Streamline       float64
	SimulatePressure bool
	TaperStart       float64
	TaperEnd         float64
	CapStart         bool
	CapEnd           bool
}

// DefaultFreehandOptions returns Quiet.md tuned ink options for a given strokeWidth.
func DefaultFreehandOptions(strokeWidth float64, simulatePressure bool) FreehandOptions {
	size := math.Max(2.5, strokeWidth*2.2)
	return FreehandOptions{
		Size:             size,
		Thinning:         0.55,
		Smoothing:        0.5,
		Streamline:       0.48,
		SimulatePressure: simulatePressure,
		TaperStart:       size * 0.35,
		TaperEnd:         size * 0.45,
		CapStart:         true,
		CapEnd:           true,
	}
}

// HasRealStylusPressure reports whether points carry genuine variable pen pressure
// (as opposed to uniform mouse 0.5 or omitted pressure).
func HasRealStylusPressure(points []PenPoint) bool {
	if len(points) == 0 {
		return false
	}
	var minP, maxP float64 = 1, 0
	realCount := 0
	for _, pt := range points {
		if pt.HasPressure {
			realCount++
			if pt.Pressure < minP {
				minP = pt.Pressure
			}
			if pt.Pressure > maxP {
				maxP = pt.Pressure
			}
			if math.Abs(pt.Pressure-0.5) > 0.03 {
				return true
			}
		}
	}
	return realCount > 1 && (maxP-minP) > 0.03
}

type strokePoint struct {
	pt            Point
	pressure      float64
	distance      float64
	vector        Point // unit direction from this point to previous point
	runningLength float64
}

// GetStrokeOutline converts raw pressure points into a smooth closed outline polygon.
// Coordinates are returned in the same coordinate space as input points (typically relative to element x,y).
func GetStrokeOutline(points []PenPoint, opts FreehandOptions) []Point {
	if len(points) == 0 {
		return nil
	}
	if opts.Size <= 0 {
		opts.Size = 5
	}
	sp := getStrokePoints(points, opts)
	return getStrokeOutlinePoints(sp, opts)
}

// GetElementPenOutline computes the closed outline polygon for a pen element using its strokeWidth
// and auto-detected real vs simulated velocity pressure.
func GetElementPenOutline(el Element) []Point {
	if len(el.Points) == 0 {
		return nil
	}
	simulate := !HasRealStylusPressure(el.Points)
	opts := DefaultFreehandOptions(el.StrokeWidth, simulate)
	return GetStrokeOutline(el.Points, opts)
}

func getStrokePoints(raw []PenPoint, opts FreehandOptions) []strokePoint {
	t := 0.15 + (1.0-clampFloat(opts.Streamline, 0, 1))*0.85
	pts := make([]PenPoint, len(raw))
	copy(pts, raw)

	// Single point: synthesize a tiny stroke so it renders as a crisp circular ink dot.
	if len(pts) == 1 {
		p := pts[0]
		pts = append(pts, PenPoint{
			X:           p.X + 0.01,
			Y:           p.Y + 0.01,
			Pressure:    p.Pressure,
			HasPressure: p.HasPressure,
		})
	} else if len(pts) == 2 {
		// Subdivide 2-point strokes into intermediate samples for smooth width interpolation.
		a, b := pts[0], pts[1]
		sub := make([]PenPoint, 0, 6)
		for i := 0; i <= 4; i++ {
			f := float64(i) / 4.0
			sub = append(sub, PenPoint{
				X:           a.X + (b.X-a.X)*f,
				Y:           a.Y + (b.Y-a.Y)*f,
				Pressure:    a.Pressure + (b.Pressure-a.Pressure)*f,
				HasPressure: a.HasPressure || b.HasPressure,
			})
		}
		pts = sub
	}

	out := make([]strokePoint, 0, len(pts))
	firstP := pts[0].Pressure
	if !pts[0].HasPressure {
		firstP = 0.5
	}
	prev := strokePoint{
		pt:            Point{X: pts[0].X, Y: pts[0].Y},
		pressure:      clampFloat(firstP, 0.05, 1),
		vector:        Point{X: 1, Y: 0},
		distance:      0,
		runningLength: 0,
	}
	out = append(out, prev)

	runningLength := 0.0
	hasMoved := false
	maxIdx := len(pts) - 1

	for i := 1; i < len(pts); i++ {
		var curPt Point
		if i == maxIdx {
			curPt = Point{X: pts[i].X, Y: pts[i].Y}
		} else {
			curPt = Point{
				X: prev.pt.X + (pts[i].X-prev.pt.X)*t,
				Y: prev.pt.Y + (pts[i].Y-prev.pt.Y)*t,
			}
		}
		dx := prev.pt.X - curPt.X
		dy := prev.pt.Y - curPt.Y
		dist := math.Hypot(dx, dy)
		if dist < 1e-4 && i < maxIdx {
			continue
		}
		runningLength += dist
		if i < maxIdx && !hasMoved {
			if runningLength < opts.Size*0.25 {
				continue
			}
			hasMoved = true
		}
		vx, vy := 1.0, 0.0
		if dist > 1e-6 {
			vx, vy = dx/dist, dy/dist
		}
		pr := pts[i].Pressure
		if !pts[i].HasPressure {
			pr = 0.5
		}
		prev = strokePoint{
			pt:            curPt,
			pressure:      clampFloat(pr, 0.05, 1),
			vector:        Point{X: vx, Y: vy},
			distance:      dist,
			runningLength: runningLength,
		}
		out = append(out, prev)
	}

	if len(out) > 1 {
		out[0].vector = out[1].vector
	}
	return out
}

func getStrokeOutlinePoints(pts []strokePoint, opts FreehandOptions) []Point {
	if len(pts) == 0 || opts.Size <= 0 {
		return nil
	}
	totalLength := pts[len(pts)-1].runningLength
	minDistance := math.Pow(opts.Size*opts.Smoothing, 2)

	radiusForPressure := func(pressure float64) float64 {
		p := clampFloat(pressure, 0.05, 1)
		if opts.Thinning == 0 {
			return opts.Size / 2
		}
		return math.Max(0.4, opts.Size*(0.5-opts.Thinning*(0.5-p)))
	}

	// Very short stroke -> crisp circle dot.
	if len(pts) <= 2 || totalLength < 1.0 {
		r := radiusForPressure(pts[0].pressure)
		const steps = 14
		circle := make([]Point, 0, steps)
		c := pts[0].pt
		for i := 0; i < steps; i++ {
			ang := float64(i) / float64(steps) * 2 * math.Pi
			circle = append(circle, Point{
				X: c.X + math.Cos(ang)*r,
				Y: c.Y + math.Sin(ang)*r,
			})
		}
		return circle
	}

	// Simulate velocity-based pressure if no real stylus pressure.
	prevPressure := pts[0].pressure
	if opts.SimulatePressure {
		// Seed initial pressure smoothly from the first few samples.
		acc := 0.5
		limit := min(10, len(pts))
		for i := 0; i < limit; i++ {
			sp := math.Min(1, pts[i].distance/opts.Size)
			rp := math.Min(1, 1-sp)
			acc = math.Min(1, acc+(rp-acc)*(sp*0.275))
		}
		prevPressure = acc
	}

	leftPts := make([]Point, 0, len(pts))
	rightPts := make([]Point, 0, len(pts))

	prevVector := pts[0].vector
	pl := pts[0].pt
	pr := pts[0].pt
	firstRadius := radiusForPressure(prevPressure)
	radius := firstRadius

	for i := 0; i < len(pts); i++ {
		sp := pts[i]
		pressure := sp.pressure
		if opts.SimulatePressure {
			speed := math.Min(1, sp.distance/opts.Size)
			rate := math.Min(1, 1-speed)
			pressure = math.Min(1, prevPressure+(rate-prevPressure)*(speed*0.275))
		} else {
			// Lightly smooth noisy digitizer samples.
			pressure = prevPressure + (pressure-prevPressure)*0.45
		}
		prevPressure = pressure

		r := radiusForPressure(pressure)

		// Apply natural calligraphy taper at start & end.
		ts := 1.0
		if opts.TaperStart > 0 && sp.runningLength < opts.TaperStart {
			t := clampFloat(sp.runningLength/opts.TaperStart, 0, 1)
			ts = t * (2 - t) // ease-out quad
		}
		te := 1.0
		if opts.TaperEnd > 0 && totalLength-sp.runningLength < opts.TaperEnd {
			t := clampFloat((totalLength-sp.runningLength)/opts.TaperEnd, 0, 1)
			te = t * (2 - t)
		}
		radius = math.Max(0.35, r*math.Min(ts, te))
		if i == 0 {
			firstRadius = radius
		}

		nextVector := sp.vector
		if i+1 < len(pts) {
			nextVector = pts[i+1].vector
		}
		nextDpr := sp.vector.X*nextVector.X + sp.vector.Y*nextVector.Y
		prevDpr := sp.vector.X*prevVector.X + sp.vector.Y*prevVector.Y

		isPointSharpCorner := prevDpr < 0
		isNextPointSharpCorner := nextDpr < 0

		if isPointSharpCorner || isNextPointSharpCorner {
			// Rounded joint around sharp direction changes to prevent twisted ribbons.
			off := Point{X: -prevVector.Y * radius, Y: prevVector.X * radius}
			const step = 1.0 / 6.0
			for k := 0; k <= 6; k++ {
				ang := math.Pi * float64(k) * step
				tl := rotateAround(Point{X: sp.pt.X - off.X, Y: sp.pt.Y - off.Y}, sp.pt, ang)
				tr := rotateAround(Point{X: sp.pt.X + off.X, Y: sp.pt.Y + off.Y}, sp.pt, -ang)
				leftPts = append(leftPts, tl)
				rightPts = append(rightPts, tr)
			}
			pl = leftPts[len(leftPts)-1]
			pr = rightPts[len(rightPts)-1]
			prevVector = nextVector
			continue
		}

		// Smooth normal interpolation between previous and next segment directions.
		avgX := nextVector.X + sp.vector.X
		avgY := nextVector.Y + sp.vector.Y
		avgLen := math.Hypot(avgX, avgY)
		if avgLen > 1e-6 {
			avgX /= avgLen
			avgY /= avgLen
		} else {
			avgX, avgY = sp.vector.X, sp.vector.Y
		}
		off := Point{X: -avgY * radius, Y: avgX * radius}
		tl := Point{X: sp.pt.X - off.X, Y: sp.pt.Y - off.Y}
		tr := Point{X: sp.pt.X + off.X, Y: sp.pt.Y + off.Y}

		if i <= 1 || distSq(pl, tl) > minDistance {
			leftPts = append(leftPts, tl)
			pl = tl
		}
		if i <= 1 || distSq(pr, tr) > minDistance {
			rightPts = append(rightPts, tr)
			pr = tr
		}
		prevVector = sp.vector
	}

	if len(leftPts) == 0 || len(rightPts) == 0 {
		return nil
	}

	firstPt := pts[0].pt
	lastPt := pts[len(pts)-1].pt

	// Build start cap (semicircle connecting rightPts[0] -> leftPts[0]).
	startCap := make([]Point, 0, 8)
	if opts.CapStart && opts.TaperStart <= 0 {
		start := rightPts[0]
		const steps = 8
		for i := 1; i < steps; i++ {
			ang := math.Pi * float64(i) / float64(steps)
			startCap = append(startCap, rotateAround(start, firstPt, ang))
		}
	} else {
		// Tapered soft tip
		tip := Point{
			X: firstPt.X + pts[0].vector.X*firstRadius*0.5,
			Y: firstPt.Y + pts[0].vector.Y*firstRadius*0.5,
		}
		startCap = append(startCap, tip)
	}

	// Build end cap (semicircle connecting leftPts[last] -> rightPts[last]).
	endCap := make([]Point, 0, 8)
	if opts.CapEnd && opts.TaperEnd <= 0 {
		start := leftPts[len(leftPts)-1]
		const steps = 8
		for i := 1; i < steps; i++ {
			ang := math.Pi * float64(i) / float64(steps)
			endCap = append(endCap, rotateAround(start, lastPt, ang))
		}
	} else {
		dir := pts[len(pts)-1].vector
		tip := Point{
			X: lastPt.X - dir.X*radius*0.6,
			Y: lastPt.Y - dir.Y*radius*0.6,
		}
		endCap = append(endCap, tip)
	}

	outline := make([]Point, 0, len(leftPts)+len(endCap)+len(rightPts)+len(startCap))
	outline = append(outline, leftPts...)
	outline = append(outline, endCap...)
	for i := len(rightPts) - 1; i >= 0; i-- {
		outline = append(outline, rightPts[i])
	}
	outline = append(outline, startCap...)
	return outline
}

// BuildPenPath constructs a smooth closed quadratic-Bezier ui.Path from an outline polygon,
// translated by (offsetX, offsetY). Ready for GPU Painter.FillPath and Path.Contains hit testing.
func BuildPenPath(outline []Point, offsetX, offsetY float64) *ui.Path {
	var path ui.Path
	n := len(outline)
	if n < 3 {
		return &path
	}
	mid := func(a, b Point) (float32, float32) {
		return float32((a.X+b.X)*0.5 + offsetX), float32((a.Y+b.Y)*0.5 + offsetY)
	}
	sx, sy := mid(outline[n-1], outline[0])
	path.MoveTo(sx, sy)
	for i := 0; i < n; i++ {
		cur := outline[i]
		next := outline[(i+1)%n]
		mx, my := mid(cur, next)
		path.QuadTo(float32(cur.X+offsetX), float32(cur.Y+offsetY), mx, my)
	}
	path.Close()
	return &path
}

// OutlineToSVGPath converts a closed freehand outline polygon into a smooth SVG path `d` string.
func OutlineToSVGPath(outline []Point, offsetX, offsetY float64) string {
	n := len(outline)
	if n < 3 {
		return ""
	}
	var b strings.Builder
	b.Grow(n * 24)
	firstMidX := (outline[n-1].X+outline[0].X)*0.5 + offsetX
	firstMidY := (outline[n-1].Y+outline[0].Y)*0.5 + offsetY
	fmt.Fprintf(&b, "M %.2f %.2f", firstMidX, firstMidY)
	for i := 0; i < n; i++ {
		cur := outline[i]
		next := outline[(i+1)%n]
		mx := (cur.X+next.X)*0.5 + offsetX
		my := (cur.Y+next.Y)*0.5 + offsetY
		fmt.Fprintf(&b, " Q %.2f %.2f %.2f %.2f", cur.X+offsetX, cur.Y+offsetY, mx, my)
	}
	b.WriteString(" Z")
	return b.String()
}

// NormalizePenPoints converts world-space ink points into an element origin (x, y), size (w, h),
// and relative PenPoints stored inside SceneJSON.
func NormalizePenPoints(worldPts []PenPoint) (x, y, w, h float64, rel []PenPoint) {
	if len(worldPts) == 0 {
		return 0, 0, 1, 1, nil
	}
	minX, maxX := worldPts[0].X, worldPts[0].X
	minY, maxY := worldPts[0].Y, worldPts[0].Y
	for _, pt := range worldPts[1:] {
		if pt.X < minX {
			minX = pt.X
		}
		if pt.X > maxX {
			maxX = pt.X
		}
		if pt.Y < minY {
			minY = pt.Y
		}
		if pt.Y > maxY {
			maxY = pt.Y
		}
	}
	rel = make([]PenPoint, len(worldPts))
	for i, pt := range worldPts {
		rel[i] = PenPoint{
			X:           round2(pt.X - minX),
			Y:           round2(pt.Y - minY),
			Pressure:    pt.Pressure,
			HasPressure: pt.HasPressure,
		}
	}
	return minX, minY, math.Max(2, maxX-minX), math.Max(2, maxY-minY), rel
}

func rotateAround(pt, center Point, angle float64) Point {
	s, c := math.Sin(angle), math.Cos(angle)
	dx, dy := pt.X-center.X, pt.Y-center.Y
	return Point{
		X: center.X + dx*c - dy*s,
		Y: center.Y + dx*s + dy*c,
	}
}

func distSq(a, b Point) float64 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}
