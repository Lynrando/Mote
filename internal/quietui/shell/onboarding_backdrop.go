package shell

import (
	"image"
	"image/color"
	"math"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/theme"
)

const (
	onboardingBackdropW = 320
	onboardingBackdropH = 200
)

var (
	onboardingBackdropOnce sync.Once
	onboardingBackdropBmp  *ui.Bitmap
)

// bayer4x4 is the classic 4x4 ordered dithering threshold matrix (values 0..15).
var bayer4x4 = [4][4]float64{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

// Curated Quiet.md / sunlit-meadow pixel-art color ramps.
// Per-ramp ordered Bayer 4x4 dithering preserves crisp pixel-art crosshatching
// with zero muddy cross-hue quantization artifacts and zero network requests.
var (
	onboardingSkyRamp = []color.RGBA{
		{R: 38, G: 118, B: 206, A: 255},  // clear sunlit zenith cerulean
		{R: 56, G: 142, B: 222, A: 255},  // crisp summer blue
		{R: 80, G: 166, B: 235, A: 255},  // luminous azure
		{R: 110, G: 188, B: 244, A: 255}, // airy mid sky
		{R: 144, G: 208, B: 249, A: 255}, // pastel summer sky
		{R: 178, G: 226, B: 252, A: 255}, // soft lower sky
		{R: 210, G: 239, B: 252, A: 255}, // misty horizon blue
		{R: 235, G: 248, B: 253, A: 255}, // bright sunlit horizon haze
	}

	onboardingCloudRamp = []color.RGBA{
		{R: 255, G: 255, B: 251, A: 255}, // luminous warm-white crown
		{R: 247, G: 251, B: 255, A: 255}, // crisp sunlit white
		{R: 230, G: 241, B: 251, A: 255}, // soft cloud body
		{R: 202, G: 223, B: 242, A: 255}, // delicate mid-shade
		{R: 166, G: 196, B: 227, A: 255}, // cool periwinkle shade
		{R: 130, G: 168, B: 209, A: 255}, // cumulus underside shadow
	}

	onboardingFarHillRamp = []color.RGBA{
		{R: 162, G: 215, B: 192, A: 255}, // sunlit hazy ridge
		{R: 128, G: 193, B: 166, A: 255}, // misty sage
		{R: 95, G: 169, B: 143, A: 255},  // distant pine teal
		{R: 69, G: 141, B: 119, A: 255},  // shaded far slope
		{R: 51, G: 115, B: 97, A: 255},   // deep valley mist
	}

	onboardingMeadowRamp = []color.RGBA{
		{R: 166, G: 224, B: 106, A: 255}, // sun-drenched warm lime-grass crest
		{R: 132, G: 204, B: 90, A: 255},  // sunlit summer meadow
		{R: 98, G: 181, B: 79, A: 255},   // fresh vivid grass
		{R: 70, G: 155, B: 71, A: 255},   // lush meadow green
		{R: 50, G: 130, B: 65, A: 255},   // rich emerald grass
		{R: 37, G: 106, B: 57, A: 255},   // shaded slope green
		{R: 27, G: 82, B: 48, A: 255},    // deep meadow shadow
		{R: 18, G: 60, B: 37, A: 255},    // dark grass under-canopy
	}

	onboardingFoliageRamp = []color.RGBA{
		{R: 126, G: 204, B: 96, A: 255}, // backlit translucent leaf tips
		{R: 88, G: 172, B: 82, A: 255},  // sunlit outer foliage
		{R: 58, G: 142, B: 72, A: 255},  // vibrant canopy emerald
		{R: 39, G: 114, B: 61, A: 255},  // lush mid canopy
		{R: 26, G: 88, B: 49, A: 255},   // shaded inner leaves
		{R: 17, G: 64, B: 38, A: 255},   // deep forest shadow
		{R: 11, G: 43, B: 27, A: 255},   // dark silhouette interior
	}
)

type cloudPuff struct {
	cx, cy, rx, ry float64
}

type leafCluster struct {
	cx, cy, rx, ry float64
	depth          float64 // 0 = airy outer backlit spray, 1 = deep inner canopy
}

// onboardingBackdropBitmap lazily generates and caches the offline Bayer 4x4
// ordered-dithered pixel-art summer sky, meadow, and tree-canopy bitmap once.
func onboardingBackdropBitmap() *ui.Bitmap {
	onboardingBackdropOnce.Do(func() {
		img := generateOnboardingBackdropImage(onboardingBackdropW, onboardingBackdropH)
		onboardingBackdropBmp = ui.NewBitmap(img).Pixelated()
	})
	return onboardingBackdropBmp
}

// drawOnboardingBackdropScrim overlays a gentle atmospheric vertical balance and
// subtle cerulean mid-sky luminance cushion so Step 1 & Step 2 white hero titles
// and subtitles remain effortlessly legible over the bright sky and clouds.
func drawOnboardingBackdropScrim(p *ui.Painter, r ui.Rect) {
	p.FillGradient(r, ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: theme.RGBF(10, 22, 38, 0.14), At: 0.0},
			{Color: theme.RGBF(14, 34, 62, 0.14), At: 0.38},
			{Color: theme.RGBF(10, 24, 42, 0.15), At: 0.68},
			{Color: theme.RGBF(8, 16, 26, 0.30), At: 1.0},
		},
	}, 0)

	// Cerulean mid-sky luminance cushion behind centered hero copy + soft outer vignette.
	p.FillRadialGradient(r, ui.RadialGradient{
		Center: ui.Point{X: 0.50, Y: 0.37},
		Stops: []ui.GradientStop{
			{Color: theme.RGBF(16, 46, 86, 0.24), At: 0.0},
			{Color: theme.RGBF(12, 30, 56, 0.12), At: 0.44},
			{Color: theme.RGBF(8, 14, 24, 0.32), At: 1.0},
		},
	}, 0)
}

// drawOnboardingBackdrop paints the cached pixelated landscape full-bleed plus scrim.
func drawOnboardingBackdrop(p *ui.Painter, r ui.Rect) {
	if bmp := onboardingBackdropBitmap(); bmp != nil {
		p.Image(bmp, r, ui.Cover)
	} else {
		p.Fill(r, theme.Hex(0x3a88d8), 0)
	}
	drawOnboardingBackdropScrim(p, r)
}

// renderOnboardingBackdropLayer mounts the full-bleed cached pixel-art bitmap via ui.Image
// and layers the atmospheric cerulean mid-sky luminance cushion above it.
func renderOnboardingBackdropLayer(c *ui.Context) {
	if bmp := onboardingBackdropBitmap(); bmp != nil {
		ui.Image(c, bmp).
			Key("onboarding-backdrop-image").
			Fit(ui.Cover).
			Absolute().
			Top(0).
			Left(0).
			Right(0).
			Bottom(0).
			PassThrough()
	}
	ui.Box(c).
		Key("onboarding-backdrop-scrim").
		Absolute().
		Top(0).
		Left(0).
		Right(0).
		Bottom(0).
		PassThrough().
		Draw(drawOnboardingBackdropScrim)
}

// generateOnboardingBackdropImage deterministically synthesizes a tranquil, luminous
// Quiet.md-inspired 320x200 pixel-art landscape with Bayer 4x4 ordered dithering.
func generateOnboardingBackdropImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	// Fluffy sunlit cumulus cloud banks across mid-left, mid-right, and low horizon.
	clouds := []cloudPuff{
		// Left cumulus bank
		{cx: 0.15, cy: 0.49, rx: 0.12, ry: 0.068},
		{cx: 0.24, cy: 0.42, rx: 0.11, ry: 0.098},
		{cx: 0.33, cy: 0.46, rx: 0.10, ry: 0.080},
		{cx: 0.40, cy: 0.51, rx: 0.09, ry: 0.054},
		{cx: 0.20, cy: 0.53, rx: 0.14, ry: 0.050},
		// Soft distant mid-horizon puff
		{cx: 0.50, cy: 0.55, rx: 0.11, ry: 0.044},
		// Right billowing cumulus tower
		{cx: 0.61, cy: 0.48, rx: 0.10, ry: 0.072},
		{cx: 0.69, cy: 0.36, rx: 0.11, ry: 0.108},
		{cx: 0.77, cy: 0.41, rx: 0.12, ry: 0.094},
		{cx: 0.85, cy: 0.48, rx: 0.12, ry: 0.072},
		{cx: 0.66, cy: 0.52, rx: 0.13, ry: 0.050},
		// Small high airy cloudlet upper-left of center
		{cx: 0.43, cy: 0.21, rx: 0.065, ry: 0.022},
		{cx: 0.48, cy: 0.22, rx: 0.048, ry: 0.018},
	}

	// Organic multi-scale framing foliage silhouettes: top-left overhanging branch,
	// lush right-side tree canopy, and soft bottom corners framing the open central meadow.
	canopy := []leafCluster{
		// Top-left overhanging bough
		{cx: -0.02, cy: -0.02, rx: 0.19, ry: 0.21, depth: 0.94},
		{cx: 0.08, cy: 0.01, rx: 0.13, ry: 0.13, depth: 0.78},
		{cx: 0.17, cy: -0.01, rx: 0.10, ry: 0.10, depth: 0.56},
		{cx: 0.25, cy: -0.02, rx: 0.08, ry: 0.072, depth: 0.32},
		{cx: 0.01, cy: 0.15, rx: 0.12, ry: 0.12, depth: 0.72},
		{cx: 0.11, cy: 0.11, rx: 0.085, ry: 0.082, depth: 0.46},
		{cx: 0.19, cy: 0.08, rx: 0.062, ry: 0.056, depth: 0.22},
		{cx: 0.06, cy: 0.18, rx: 0.068, ry: 0.065, depth: 0.34},
		{cx: -0.01, cy: 0.28, rx: 0.095, ry: 0.105, depth: 0.64},
		{cx: 0.06, cy: 0.27, rx: 0.058, ry: 0.060, depth: 0.26},
		{cx: -0.01, cy: 0.40, rx: 0.068, ry: 0.085, depth: 0.46},
		{cx: 0.04, cy: 0.36, rx: 0.044, ry: 0.046, depth: 0.18},

		// Right-side lush layered tree canopy
		{cx: 1.03, cy: 0.03, rx: 0.20, ry: 0.24, depth: 0.95},
		{cx: 0.91, cy: 0.01, rx: 0.13, ry: 0.13, depth: 0.76},
		{cx: 0.82, cy: -0.01, rx: 0.095, ry: 0.088, depth: 0.46},
		{cx: 0.75, cy: -0.02, rx: 0.065, ry: 0.058, depth: 0.22},
		{cx: 0.99, cy: 0.20, rx: 0.17, ry: 0.18, depth: 0.88},
		{cx: 0.88, cy: 0.15, rx: 0.105, ry: 0.098, depth: 0.56},
		{cx: 0.81, cy: 0.11, rx: 0.068, ry: 0.064, depth: 0.26},
		{cx: 0.84, cy: 0.21, rx: 0.062, ry: 0.056, depth: 0.24},
		{cx: 1.00, cy: 0.38, rx: 0.16, ry: 0.17, depth: 0.84},
		{cx: 0.89, cy: 0.33, rx: 0.10, ry: 0.092, depth: 0.48},
		{cx: 0.83, cy: 0.29, rx: 0.062, ry: 0.056, depth: 0.20},
		{cx: 0.99, cy: 0.54, rx: 0.14, ry: 0.14, depth: 0.78},
		{cx: 0.90, cy: 0.49, rx: 0.086, ry: 0.082, depth: 0.38},
		{cx: 0.85, cy: 0.43, rx: 0.056, ry: 0.052, depth: 0.16},
		{cx: 1.00, cy: 0.70, rx: 0.12, ry: 0.14, depth: 0.74},
		{cx: 0.93, cy: 0.64, rx: 0.072, ry: 0.070, depth: 0.34},
		{cx: 0.96, cy: 0.82, rx: 0.13, ry: 0.14, depth: 0.82},

		// Bottom-left soft meadow foliage silhouette
		{cx: 0.00, cy: 0.99, rx: 0.16, ry: 0.13, depth: 0.82},
		{cx: 0.10, cy: 0.97, rx: 0.092, ry: 0.080, depth: 0.44},
		{cx: 0.16, cy: 1.01, rx: 0.068, ry: 0.054, depth: 0.22},

		// Bottom-right meadow hedge
		{cx: 0.98, cy: 0.99, rx: 0.17, ry: 0.14, depth: 0.86},
		{cx: 0.87, cy: 0.98, rx: 0.095, ry: 0.078, depth: 0.42},
	}

	fw := float64(w)
	fh := float64(h)

	for y := 0; y < h; y++ {
		v := (float64(y) + 0.5) / fh
		for x := 0; x < w; x++ {
			u := (float64(x) + 0.5) / fw
			th := (bayer4x4[y&3][x&3] + 0.5) / 16.0

			// 1. Base luminous summer sky with soft sun-glow near upper-center-left.
			skyT := onboardingClamp01(math.Pow(onboardingClamp01(v/0.66), 0.92))
			sunDX := (u - 0.42) * 1.12
			sunDY := (v - 0.36) * 1.32
			sunDist := math.Sqrt(sunDX*sunDX + sunDY*sunDY)
			sunGlow := onboardingClamp01(1.0-sunDist/0.60) * 0.22
			skyT = onboardingClamp01(skyT + sunGlow)
			px := ditherRamp(onboardingSkyRamp, skyT, th)

			// 2. Fluffy warm-white cumulus clouds (above horizon).
			if v < 0.66 {
				cDensity, cCrown := evalCloudField(u, v, clouds)
				cloudAlpha := onboardingClamp01((cDensity - 0.55) * 2.7)
				if cloudAlpha > th {
					shade := onboardingClamp01(0.86 - cCrown*0.84 + (u-0.38)*0.09)
					px = ditherRamp(onboardingCloudRamp, shade, th)
				}
			}

			// 3. Distant misty atmospheric hills.
			farHorizon := 0.618 - 0.042*math.Sin(u*5.2-0.45) - 0.018*math.Cos(u*9.6+1.1)
			if v >= farHorizon {
				d := onboardingClamp01((v - farHorizon) / 0.14)
				ridgeWave := 0.07 * math.Sin(u*14.0+v*8.0)
				hillShade := onboardingClamp01(0.14 + d*0.76 + ridgeWave)
				px = ditherRamp(onboardingFarHillRamp, hillShade, th)
			}

			// 4. Mid-ground rolling sunlit grass meadow.
			midHorizon := 0.690 + 0.044*math.Cos(u*4.1-0.25) - 0.022*math.Sin(u*7.9+0.55)
			if v >= midHorizon {
				d := onboardingClamp01((v - midHorizon) / 0.26)
				sunBand := 0.15 * math.Sin(u*7.5-v*5.2+0.6)
				grassTex := 0.055 * smoothNoise2D(u*42.0, v*36.0)
				meadowTone := onboardingClamp01(0.08 + d*0.58 - sunBand + grassTex)
				px = ditherRamp(onboardingMeadowRamp, meadowTone, th)
			}

			// 5. Foreground lush meadow slope.
			nearHorizon := 0.820 - 0.050*math.Cos((u-0.50)*3.3) + 0.015*math.Sin(u*10.5+0.4)
			if v >= nearHorizon {
				d := onboardingClamp01((v - nearHorizon) / 0.20)
				dapple := 0.12 * math.Sin(u*12.0+v*6.0) * math.Cos(u*5.5-0.8)
				blades := 0.065 * smoothNoise2D(u*58.0, v*44.0)
				nearTone := onboardingClamp01(0.30 + d*0.54 - dapple + blades)
				px = ditherRamp(onboardingMeadowRamp, nearTone, th)
			}

			// 6. Framing leafy tree canopy silhouettes (top-left, right side, bottom corners).
			leafMask, leafShade := evalCanopyField(u, v, canopy)
			if leafMask > th {
				px = ditherRamp(onboardingFoliageRamp, leafShade, th)
			}

			img.SetRGBA(x, y, px)
		}
	}
	return img
}

func evalCloudField(u, v float64, puffs []cloudPuff) (density float64, crown float64) {
	n1 := smoothNoise2D(u*16.0+2.3, v*14.0-1.1)
	n2 := smoothNoise2D(u*32.0-4.7, v*28.0+3.2)
	wobble := (n1-0.5)*0.16 + (n2-0.5)*0.08

	var bestDensity float64
	var bestCrown float64
	for _, cf := range puffs {
		dx := (u - cf.cx) / cf.rx
		dy := (v - cf.cy) / cf.ry
		if dy > 0 {
			dy *= 1.38
		}
		d2 := dx*dx + dy*dy
		if d2 >= 2.2 {
			continue
		}
		val := math.Exp(-d2*1.05) + wobble*0.45
		if val > bestDensity {
			bestDensity = val
			bestCrown = onboardingClamp01(0.58 - dy*0.44 - dx*0.18 + (n2-0.5)*0.14)
		}
	}
	return bestDensity, bestCrown
}

func evalCanopyField(u, v float64, clusters []leafCluster) (mask float64, shade float64) {
	nBroad := smoothNoise2D(u*14.0+3.7, v*12.0+0.8)
	nCoarse := smoothNoise2D(u*26.0+7.1, v*22.0+1.9)
	nFine := smoothNoise2D(u*56.0-3.4, v*48.0+5.6)
	leafTexture := (nBroad-0.5)*0.26 + (nCoarse-0.5)*0.28 + (nFine-0.5)*0.24

	bestField := -1.0
	weightedDepth := 0.0
	weightedLight := 0.0
	weightSum := 0.0

	for _, lc := range clusters {
		dx := (u - lc.cx) / lc.rx
		dy := (v - lc.cy) / lc.ry
		d2 := dx*dx + dy*dy
		if d2 > 2.4 {
			continue
		}
		field := 1.0 - math.Sqrt(d2) + leafTexture
		if field > bestField {
			bestField = field
		}
		if field > -0.15 {
			w := math.Exp(field * 4.5)
			toCenterX := 0.5 - lc.cx
			toCenterY := 0.45 - lc.cy
			normLen := math.Hypot(toCenterX, toCenterY) + 1e-6
			dotSky := (dx*(toCenterX/normLen) + dy*(toCenterY/normLen)) * 0.5
			localLight := onboardingClamp01(0.46 + dotSky*0.56 - dy*0.16 + (nFine-0.5)*0.26)
			weightedDepth += lc.depth * w
			weightedLight += localLight * w
			weightSum += w
		}
	}

	if bestField <= -0.06 || weightSum == 0 {
		return 0, 0
	}

	avgDepth := weightedDepth / weightSum
	avgLight := weightedLight / weightSum

	mask = onboardingClamp01((bestField + 0.05) * 3.4)
	if bestField < 0.24 && nFine < 0.34 {
		mask *= 0.38
	}

	shade = onboardingClamp01(0.16 + avgDepth*0.72 - avgLight*0.36 + (nCoarse-0.5)*0.18 + (nFine-0.5)*0.10)
	return mask, shade
}

// ditherRamp selects a palette color from ramp at continuous position t in [0, 1]
// using ordered Bayer threshold th in (0, 1).
func ditherRamp(ramp []color.RGBA, t, th float64) color.RGBA {
	n := len(ramp)
	if n == 0 {
		return color.RGBA{A: 255}
	}
	if n == 1 {
		return ramp[0]
	}
	scaled := onboardingClamp01(t) * float64(n-1)
	idx := int(math.Floor(scaled))
	if idx >= n-1 {
		return ramp[n-1]
	}
	frac := scaled - float64(idx)
	if frac > th {
		return ramp[idx+1]
	}
	return ramp[idx]
}

// smoothNoise2D produces smooth deterministic value noise in [0, 1] with zero global RNG.
func smoothNoise2D(x, y float64) float64 {
	ix := int(math.Floor(x))
	iy := int(math.Floor(y))
	fx := x - float64(ix)
	fy := y - float64(iy)
	sx := fx * fx * (3.0 - 2.0*fx)
	sy := fy * fy * (3.0 - 2.0*fy)

	v00 := hash2D(ix, iy)
	v10 := hash2D(ix+1, iy)
	v01 := hash2D(ix, iy+1)
	v11 := hash2D(ix+1, iy+1)

	nx0 := v00 + (v10-v00)*sx
	nx1 := v01 + (v11-v01)*sx
	return nx0 + (nx1-nx0)*sy
}

func hash2D(x, y int) float64 {
	h := uint32(x)*374761393 + uint32(y)*668265263 + 1442695041
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float64(h&0xffff) / 65535.0
}

func onboardingClamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
