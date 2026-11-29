// Command gen_icons converts Mote's master square artwork into transparent Apple HIG
// 1024x1024 master PNG, multi-size Linux/runtime PNGs, multi-resolution Windows ICO,
// and macOS multi-resolution ICNS (via /usr/bin/iconutil).
//
// Usage:
//
//	go run ./scripts/gen_icons -src /path/to/mote_master.jpg
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/image/draw"
)

const (
	masterSize       = 1024
	higBodySize      = 824
	higMargin        = (masterSize - higBodySize) / 2 // 100px
	superellipseExp  = 5.0
	aaFeatherPx      = 1.5
	shadowOffsetY    = 12
	shadowBlurRadius = 24.0 // standard blur radius (sigma = blur / 2)
	shadowAlpha      = 0.22
)

func main() {
	srcPath := flag.String("src", "", "path to master source artwork (JPEG or PNG)")
	outDir := flag.String("out-dir", "build/icons", "output directory for platform icon assets")
	embedOut := flag.String("embed-out", "internal/assets/mote_app_icon.png", "output path for compact embedded 256x256 runtime PNG (empty to skip)")
	previewPath := flag.String("preview", "", "optional path to render a light/dark contact-sheet preview PNG")
	fullBleed := flag.Bool("full-bleed", false, "crop centered square directly from full-bleed artwork (skip legacy blue-rim chroma detection)")
	hairline := flag.Bool("hairline", true, "add a subtle 1.5px warm hairline border along the inner squircle edge (used with -full-bleed)")
	flag.Parse()

	if *srcPath == "" {
		fatalf("missing required -src path to master artwork")
	}

	srcImg, format, err := loadImage(*srcPath)
	if err != nil {
		fatalf("load source artwork %q: %v", *srcPath, err)
	}
	fmt.Printf("Loaded %s (%s): %dx%d\n", *srcPath, format, srcImg.Bounds().Dx(), srcImg.Bounds().Dy())

	var cropBox image.Rectangle
	if *fullBleed {
		cropBox = centeredSquareBounds(srcImg)
		fmt.Printf("Using full-bleed centered square crop: %v (%dx%d)\n", cropBox, cropBox.Dx(), cropBox.Dy())
	} else {
		rawBox, detected := detectSquircleBounds(srcImg)
		cropBox = detected
		fmt.Printf("Detected squircle chroma bbox: %v (%dx%d)\n", rawBox, rawBox.Dx(), rawBox.Dy())
		fmt.Printf("Tightened square crop bbox:    %v (%dx%d)\n", cropBox, cropBox.Dx(), cropBox.Dy())
	}

	master := buildHIGMaster(srcImg, cropBox, *fullBleed && *hairline)
	verifyMasterCorners(master)

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatalf("mkdir %s: %v", *outDir, err)
	}

	// Cache resampled sizes so PNGs, ICO, ICNS, and preview share identical frames.
	frames := map[int]*image.NRGBA{
		1024: master,
	}
	getFrame := func(size int) *image.NRGBA {
		if img, ok := frames[size]; ok {
			return img
		}
		img := scaleNRGBA(master, size, size)
		frames[size] = img
		return img
	}

	// 1. Standard PNG sizes in build/icons/
	for _, size := range []int{1024, 512, 256, 128} {
		outPath := filepath.Join(*outDir, fmt.Sprintf("mote-icon-%d.png", size))
		if err := writePNGFile(outPath, getFrame(size)); err != nil {
			fatalf("write %s: %v", outPath, err)
		}
		fmt.Printf("Wrote %s (%dx%d)\n", outPath, size, size)
	}

	// 2. Compact 256x256 runtime PNG embedded in internal/assets/
	if *embedOut != "" {
		if err := os.MkdirAll(filepath.Dir(*embedOut), 0o755); err != nil {
			fatalf("mkdir %s: %v", filepath.Dir(*embedOut), err)
		}
		if err := writePNGFile(*embedOut, getFrame(256)); err != nil {
			fatalf("write %s: %v", *embedOut, err)
		}
		fmt.Printf("Wrote %s (256x256 embedded runtime icon)\n", *embedOut)
	}

	// 3. Multi-resolution Windows ICO (16, 32, 48, 64, 128, 256)
	icoSizes := []int{16, 32, 48, 64, 128, 256}
	icoPath := filepath.Join(*outDir, "AppIcon.ico")
	if err := writeICO(icoPath, icoSizes, getFrame); err != nil {
		fatalf("write %s: %v", icoPath, err)
	}
	fmt.Printf("Wrote %s (%d resolutions: %v)\n", icoPath, len(icoSizes), icoSizes)

	// 4. Multi-resolution macOS ICNS via /usr/bin/iconutil
	icnsPath := filepath.Join(*outDir, "AppIcon.icns")
	if err := writeICNS(icnsPath, getFrame); err != nil {
		fatalf("write %s: %v", icnsPath, err)
	}
	fmt.Printf("Wrote %s (via /usr/bin/iconutil)\n", icnsPath)

	// 5. Optional visual inspection contact sheet
	if *previewPath != "" {
		if err := writeContactSheet(*previewPath, master, getFrame); err != nil {
			fatalf("write preview %s: %v", *previewPath, err)
		}
		fmt.Printf("Wrote contact sheet %s\n", *previewPath)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "gen_icons: "+format+"\n", args...)
	os.Exit(1)
}

func loadImage(path string) (image.Image, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	return image.Decode(f)
}

// detectSquircleBounds locates the exact outer bounding box of the sky-glass squircle
// rim by separating its cool-blue chroma (B - R >= 16) from the neutral light studio
// background and drop shadow (where B - R <= 8 everywhere). It then insets by 1px on
// each edge to discard the 1px JPEG fringe blended with the studio backdrop and returns
// both the raw chroma bbox and the tightened centered square crop rect.
func detectSquircleBounds(src image.Image) (raw image.Rectangle, crop image.Rectangle) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()

	const (
		chromaThreshold = 16 // minimum (B - R) in 8-bit units for sky-glass rim
		minRunPixels    = 32 // minimum rim pixels per row/col to ignore stray JPEG artifacts
	)

	rowCounts := make([]int, h)
	colCounts := make([]int, w)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r16, _, b16, _ := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			r8 := int(r16 >> 8)
			b8 := int(b16 >> 8)
			if b8-r8 >= chromaThreshold {
				rowCounts[y]++
				colCounts[x]++
			}
		}
	}

	minX, maxX := w, -1
	for x := 0; x < w; x++ {
		if colCounts[x] >= minRunPixels {
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
		}
	}
	minY, maxY := h, -1
	for y := 0; y < h; y++ {
		if rowCounts[y] >= minRunPixels {
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if minX >= maxX || minY >= maxY {
		fatalf("failed to detect squircle bounds in %dx%d source image", w, h)
	}

	raw = image.Rect(b.Min.X+minX, b.Min.Y+minY, b.Min.X+maxX+1, b.Min.Y+maxY+1)

	// Inset 1px on each side to remove the single JPEG anti-aliased fringe pixel
	// that mixes outer rim glass with the light studio background.
	tightMinX := raw.Min.X + 1
	tightMaxX := raw.Max.X - 1
	tightMinY := raw.Min.Y + 1
	tightMaxY := raw.Max.Y - 1

	tw := tightMaxX - tightMinX
	th := tightMaxY - tightMinY
	side := tw
	if th < side {
		side = th
	}
	cx := (tightMinX + tightMaxX) / 2
	cy := (tightMinY + tightMaxY) / 2
	cropMinX := cx - side/2
	cropMinY := cy - side/2
	crop = image.Rect(cropMinX, cropMinY, cropMinX+side, cropMinY+side)
	return raw, crop
}

// centeredSquareBounds returns the largest centered square inside src.Bounds().
func centeredSquareBounds(src image.Image) image.Rectangle {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	side := w
	if h < side {
		side = h
	}
	minX := b.Min.X + (w-side)/2
	minY := b.Min.Y + (h-side)/2
	return image.Rect(minX, minY, minX+side, minY+side)
}

// buildHIGMaster extracts cropBox into an isolated tile, resamples it smoothly to
// 824x824 using Catmull-Rom, masks it with an antialiased continuous n=5 macOS
// superellipse centered at (100, 100) on a transparent 1024x1024 canvas, and
// composites a subtle Apple HIG Dock contact shadow behind the tile.
// When addHairline is true, a delicate warm-charcoal inner border is blended
// along the squircle edge so light cream-paper icons remain crisp on Light Docks.
func buildHIGMaster(src image.Image, cropBox image.Rectangle, addHairline bool) *image.NRGBA {
	// 1. Copy crop into standalone NRGBA so Catmull-Rom never samples outside cropBox.
	cropped := image.NewNRGBA(image.Rect(0, 0, cropBox.Dx(), cropBox.Dy()))
	draw.Copy(cropped, image.Point{}, src, cropBox, draw.Src, nil)

	// 2. Resample cropped squircle into the exact Apple HIG 824x824 body.
	body := scaleNRGBA(cropped, higBodySize, higBodySize)

	// 3. Build continuous n=5 superellipse coverage mask over the 1024x1024 canvas.
	// Using half-size a = 412 - feather/2 keeps the entire 1.5px subpixel AA transition
	// strictly inside [100, 924) with zero edge clamping or overflow.
	bodyMask := make([]float64, masterSize*masterSize)
	rimStrength := make([]float64, masterSize*masterSize)
	const (
		cx           = float64(masterSize) / 2.0
		cy           = float64(masterSize) / 2.0
		halfA        = float64(higBodySize)/2.0 - aaFeatherPx*0.5
		halfFth      = aaFeatherPx * 0.5
		hairlineInPx = 3.2
	)
	for y := 0; y < masterSize; y++ {
		dy := math.Abs((float64(y) + 0.5) - cy)
		v := dy / halfA
		v4 := v * v * v * v
		v5 := v4 * v
		rowOff := y * masterSize
		for x := 0; x < masterSize; x++ {
			dx := math.Abs((float64(x) + 0.5) - cx)
			u := dx / halfA
			if u == 0 && v == 0 {
				bodyMask[rowOff+x] = 1.0
				continue
			}
			u4 := u * u * u * u
			u5 := u4 * u
			f := u5 + v5 - 1.0
			grad := (superellipseExp / halfA) * math.Hypot(u4, v4)
			distPx := f / grad // signed Euclidean distance in pixels
			if distPx <= -halfFth {
				bodyMask[rowOff+x] = 1.0
			} else if distPx >= halfFth {
				bodyMask[rowOff+x] = 0.0
			} else {
				t := (distPx + halfFth) / aaFeatherPx
				bodyMask[rowOff+x] = 1.0 - t*t*(3.0-2.0*t)
			}
			if addHairline && distPx > -hairlineInPx && distPx < halfFth {
				// Smooth bell curve along the inner edge for crisp Light-Dock separation.
				t := clamp01((distPx + hairlineInPx) / hairlineInPx)
				rimStrength[rowOff+x] = t * t * 0.085
			}
		}
	}

	// 4. Build soft macOS Dock contact shadow (dy=+12, blur=24, alpha=0.22).
	shadowMask := make([]float64, masterSize*masterSize)
	for y := shadowOffsetY; y < masterSize; y++ {
		srcRow := (y - shadowOffsetY) * masterSize
		dstRow := y * masterSize
		copy(shadowMask[dstRow:dstRow+masterSize], bodyMask[srcRow:srcRow+masterSize])
	}
	// Standard blur=24 corresponds to Gaussian sigma=12 (3-sigma support = 36px,
	// staying cleanly inside the 88px bottom margin and 100px side margins).
	blurredShadow := gaussianBlurMask(shadowMask, masterSize, masterSize, shadowBlurRadius/2.0)

	// 5. Composite straight-alpha squircle OVER black contact shadow into 1024x1024 NRGBA.
	dst := image.NewNRGBA(image.Rect(0, 0, masterSize, masterSize))
	for y := 0; y < masterSize; y++ {
		rowOff := y * masterSize
		for x := 0; x < masterSize; x++ {
			af := bodyMask[rowOff+x]
			as := clamp01(blurredShadow[rowOff+x] * shadowAlpha)
			aOut := af + as*(1.0-af)
			if aOut < 0.5/255.0 {
				continue // strictly R=0, G=0, B=0, A=0
			}

			var fgR, fgG, fgB float64
			if af > 0 {
				bx := clampInt(x-higMargin, 0, higBodySize-1)
				by := clampInt(y-higMargin, 0, higBodySize-1)
				boff := body.PixOffset(bx, by)
				fgR = float64(body.Pix[boff])
				fgG = float64(body.Pix[boff+1])
				fgB = float64(body.Pix[boff+2])
				if rim := rimStrength[rowOff+x]; rim > 0 {
					// Blend delicate warm-charcoal inner hairline (#26201C).
					inv := 1.0 - rim
					fgR = fgR*inv + 38.0*rim
					fgG = fgG*inv + 32.0*rim
					fgB = fgB*inv + 28.0*rim
				}
			}

			// Shadow RGB is (0, 0, 0), so premultiplied output RGB is fgRGB * af.
			scale := af / aOut
			doff := dst.PixOffset(x, y)
			dst.Pix[doff] = uint8(math.Round(clampFloat(fgR*scale, 0, 255)))
			dst.Pix[doff+1] = uint8(math.Round(clampFloat(fgG*scale, 0, 255)))
			dst.Pix[doff+2] = uint8(math.Round(clampFloat(fgB*scale, 0, 255)))
			dst.Pix[doff+3] = uint8(math.Round(clampFloat(aOut*255.0, 0, 255)))
		}
	}
	return dst
}

func gaussianBlurMask(src []float64, w, h int, sigma float64) []float64 {
	radius := int(math.Ceil(3.0 * sigma))
	kernel := make([]float64, 2*radius+1)
	var sum float64
	invTwoSigSq := 1.0 / (2.0 * sigma * sigma)
	for i := -radius; i <= radius; i++ {
		v := math.Exp(-float64(i*i) * invTwoSigSq)
		kernel[i+radius] = v
		sum += v
	}
	for i := range kernel {
		kernel[i] /= sum
	}

	tmp := make([]float64, w*h)
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			var acc float64
			for k := -radius; k <= radius; k++ {
				sx := x + k
				if sx >= 0 && sx < w {
					acc += src[row+sx] * kernel[k+radius]
				}
			}
			tmp[row+x] = acc
		}
	}

	dst := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var acc float64
			for k := -radius; k <= radius; k++ {
				sy := y + k
				if sy >= 0 && sy < h {
					acc += tmp[sy*w+x] * kernel[k+radius]
				}
			}
			dst[y*w+x] = acc
		}
	}
	return dst
}

func scaleNRGBA(src *image.NRGBA, w, h int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	// Clean up any fully transparent pixels to canonical (0,0,0,0).
	for i := 0; i < len(dst.Pix); i += 4 {
		if dst.Pix[i+3] == 0 {
			dst.Pix[i] = 0
			dst.Pix[i+1] = 0
			dst.Pix[i+2] = 0
		}
	}
	return dst
}

func verifyMasterCorners(img *image.NRGBA) {
	b := img.Bounds()
	corners := [][2]int{
		{b.Min.X, b.Min.Y},
		{b.Max.X - 1, b.Min.Y},
		{b.Min.X, b.Max.Y - 1},
		{b.Max.X - 1, b.Max.Y - 1},
	}
	for _, pt := range corners {
		if a := img.NRGBAAt(pt[0], pt[1]).A; a != 0 {
			fatalf("master corner (%d,%d) has non-zero alpha %d", pt[0], pt[1], a)
		}
	}
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writePNGFile(path string, img image.Image) error {
	data, err := encodePNG(img)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func writeICO(path string, sizes []int, getFrame func(int) *image.NRGBA) error {
	payloads := make([][]byte, len(sizes))
	for i, size := range sizes {
		data, err := encodePNG(getFrame(size))
		if err != nil {
			return fmt.Errorf("encode %dx%d PNG for ICO: %w", size, size, err)
		}
		payloads[i] = data
	}

	var buf bytes.Buffer
	// ICONDIR header (6 bytes)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))          // idReserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))          // idType = ICO
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(sizes))) // idCount

	offset := uint32(6 + 16*len(sizes))
	for i, size := range sizes {
		dim := uint8(size)
		if size >= 256 {
			dim = 0 // 0 represents 256px in ICO directory entries
		}
		_ = binary.Write(&buf, binary.LittleEndian, dim)                    // bWidth
		_ = binary.Write(&buf, binary.LittleEndian, dim)                    // bHeight
		_ = binary.Write(&buf, binary.LittleEndian, uint8(0))               // bColorCount
		_ = binary.Write(&buf, binary.LittleEndian, uint8(0))               // bReserved
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))              // wPlanes
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))             // wBitCount
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(payloads[i]))) // dwBytesInRes
		_ = binary.Write(&buf, binary.LittleEndian, offset)                 // dwImageOffset
		offset += uint32(len(payloads[i]))
	}
	for _, p := range payloads {
		buf.Write(p)
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func writeICNS(outPath string, getFrame func(int) *image.NRGBA) error {
	tmpRoot, err := os.MkdirTemp("", "mote-icns-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpRoot)

	iconsetDir := filepath.Join(tmpRoot, "AppIcon.iconset")
	if err := os.MkdirAll(iconsetDir, 0o755); err != nil {
		return err
	}

	entries := []struct {
		name string
		size int
	}{
		{"icon_16x16.png", 16},
		{"icon_16x16@2x.png", 32},
		{"icon_32x32.png", 32},
		{"icon_32x32@2x.png", 64},
		{"icon_128x128.png", 128},
		{"icon_128x128@2x.png", 256},
		{"icon_256x256.png", 256},
		{"icon_256x256@2x.png", 512},
		{"icon_512x512.png", 512},
		{"icon_512x512@2x.png", 1024},
	}
	for _, e := range entries {
		if err := writePNGFile(filepath.Join(iconsetDir, e.name), getFrame(e.size)); err != nil {
			return err
		}
	}

	cmd := exec.Command("/usr/bin/iconutil", "-c", "icns", "-o", outPath, iconsetDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("iconutil failed: %w: %s", err, string(out))
	}
	return nil
}

// writeContactSheet renders a visual verification sheet compositing the icon at
// 256px, 64px, 32px, and 16px on both light (#f5f5f7) and dark (#18181b) panels,
// plus 4x nearest-neighbor corner & small-size magnifications to audit subpixel edges.
func writeContactSheet(path string, master *image.NRGBA, getFrame func(int) *image.NRGBA) error {
	const (
		panelW = 760
		panelH = 340
		totalW = panelW
		totalH = panelH*2 + 260
	)
	canvas := image.NewNRGBA(image.Rect(0, 0, totalW, totalH))

	fillRect := func(r image.Rectangle, c color.NRGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				canvas.SetNRGBA(x, y, c)
			}
		}
	}

	compositeOver := func(dstX, dstY int, fg *image.NRGBA) {
		b := fg.Bounds()
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				fc := fg.NRGBAAt(b.Min.X+x, b.Min.Y+y)
				if fc.A == 0 {
					continue
				}
				bc := canvas.NRGBAAt(dstX+x, dstY+y)
				fa := float64(fc.A) / 255.0
				inv := 1.0 - fa
				canvas.SetNRGBA(dstX+x, dstY+y, color.NRGBA{
					R: uint8(math.Round(float64(fc.R)*fa + float64(bc.R)*inv)),
					G: uint8(math.Round(float64(fc.G)*fa + float64(bc.G)*inv)),
					B: uint8(math.Round(float64(fc.B)*fa + float64(bc.B)*inv)),
					A: 255,
				})
			}
		}
	}

	lightBg := color.NRGBA{R: 0xf5, G: 0xf5, B: 0xf7, A: 255}
	darkBg := color.NRGBA{R: 0x18, G: 0x18, B: 0x1b, A: 255}

	// Top panel: light background (#f5f5f7)
	fillRect(image.Rect(0, 0, panelW, panelH), lightBg)
	// Middle panel: dark background (#18181b)
	fillRect(image.Rect(0, panelH, panelW, panelH*2), darkBg)

	sizes := []int{256, 64, 32, 16}
	xOffsets := []int{40, 340, 444, 516}
	for row, yBase := range []int{0, panelH} {
		_ = row
		for i, sz := range sizes {
			yPos := yBase + (panelH-sz)/2
			compositeOver(xOffsets[i], yPos, getFrame(sz))
		}
		// Also draw 4x zoomed nearest-neighbor previews of 32px and 16px on the right
		z32 := nearestScale(getFrame(32), 128, 128)
		compositeOver(568, yBase+(panelH-128)/2, z32)
	}

	// Bottom inspection strip on dark #18181b: 2x zoomed crops of TL, TR, BL, BR corners of 1024px master
	stripY := panelH * 2
	fillRect(image.Rect(0, stripY, totalW, totalH), darkBg)
	cornerCrops := []image.Rectangle{
		image.Rect(85, 85, 215, 215),     // top-left squircle corner
		image.Rect(809, 85, 939, 215),    // top-right squircle corner
		image.Rect(85, 809, 215, 939),    // bottom-left squircle corner + shadow
		image.Rect(809, 809, 939, 939),   // bottom-right squircle corner + shadow
	}
	for i, cr := range cornerCrops {
		sub := image.NewNRGBA(image.Rect(0, 0, cr.Dx(), cr.Dy()))
		draw.Copy(sub, image.Point{}, master, cr, draw.Src, nil)
		zoomed := nearestScale(sub, 170, 170)
		compositeOver(20+i*182, stripY+45, zoomed)
	}

	return writePNGFile(path, canvas)
}

func nearestScale(src *image.NRGBA, w, h int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.NearestNeighbor.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return dst
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
