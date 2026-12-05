package assets_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/Lynrando/Mote/internal/assets"
)

func assertRGBAImage(t *testing.T, label string, img image.Image, wantW, wantH int) {
	t.Helper()
	b := img.Bounds()
	if b.Dx() != wantW || b.Dy() != wantH {
		t.Fatalf("%s dimensions = %dx%d, want %dx%d", label, b.Dx(), b.Dy(), wantW, wantH)
	}
	switch img.(type) {
	case *image.NRGBA, *image.RGBA:
	default:
		t.Fatalf("%s unexpected image type %T, want RGBA/NRGBA", label, img)
	}

	// All 4 corners must be 100% transparent (A == 0).
	corners := [][2]int{
		{b.Min.X, b.Min.Y},
		{b.Max.X - 1, b.Min.Y},
		{b.Min.X, b.Max.Y - 1},
		{b.Max.X - 1, b.Max.Y - 1},
	}
	for _, pt := range corners {
		c := color.NRGBAModel.Convert(img.At(pt[0], pt[1])).(color.NRGBA)
		if c.A != 0 {
			t.Errorf("%s corner (%d,%d) alpha = %d, want 0", label, pt[0], pt[1], c.A)
		}
	}

	// Center region must contain opaque pixels from Mote's Crafted Minimal
	// Mind Flow emblem (warm stone paper, deep ink hero bars, Mote Blue accent bar).
	cx, cy := b.Min.X+wantW/2, b.Min.Y+wantH/2
	radius := wantW / 8
	opaqueCount := 0
	for y := cy - radius; y <= cy+radius; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 255 {
				opaqueCount++
			}
		}
	}
	totalCenter := (2*radius + 1) * (2*radius + 1)
	if opaqueCount != totalCenter {
		t.Errorf("%s center opaque pixels = %d/%d, want all opaque", label, opaqueCount, totalCenter)
	}

	// Verify warm stone-paper background in upper margin inside the squircle,
	// deep charcoal ink hero bars in center, and Mote Blue accent bar on the right.
	creamCount := 0
	for y := b.Min.Y + (wantH*11)/100; y <= b.Min.Y+(wantH*18)/100; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 255 && c.R >= 225 && c.G >= 220 && c.B >= 210 {
				creamCount++
			}
		}
	}
	if creamCount == 0 {
		t.Errorf("%s upper cream margin had 0 warm stone paper pixels", label)
	}

	inkCount := 0
	for y := b.Min.Y + (wantH*30)/100; y <= b.Min.Y+(wantH*70)/100; y++ {
		for x := b.Min.X + (wantW*38)/100; x <= b.Min.X+(wantW*62)/100; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 255 && c.R <= 45 && c.G <= 45 && c.B <= 50 {
				inkCount++
			}
		}
	}
	if inkCount == 0 {
		t.Errorf("%s center region had 0 deep charcoal ink bar pixels", label)
	}

	blueCount := 0
	for y := b.Min.Y + (wantH*36)/100; y <= b.Min.Y+(wantH*62)/100; y++ {
		for x := b.Min.X + (wantW*60)/100; x <= b.Min.X+(wantW*76)/100; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 255 && int(c.B)-int(c.R) > 120 && c.B > 180 {
				blueCount++
			}
		}
	}
	if blueCount == 0 {
		t.Errorf("%s right accent region had 0 Mote Blue bar pixels", label)
	}
}

func TestEmbeddedAppIconPNG(t *testing.T) {
	raw := assets.AppIconPNG()
	if len(raw) == 0 {
		t.Fatal("assets.AppIconPNG() returned empty slice")
	}

	// Defensive copy check: mutating returned slice must not corrupt subsequent calls.
	firstByte := raw[0]
	raw[0] ^= 0xff
	fresh := assets.AppIconPNG()
	if fresh[0] != firstByte {
		t.Fatal("assets.AppIconPNG() did not return a defensive copy")
	}

	img, err := png.Decode(bytes.NewReader(fresh))
	if err != nil {
		t.Fatalf("png.Decode(assets.AppIconPNG()): %v", err)
	}
	assertRGBAImage(t, "assets.AppIconPNG()", img, 256, 256)
}

func TestBuildIconsPNGMasterAndSizes(t *testing.T) {
	iconsDir := filepath.Join("..", "..", "build", "icons")
	specs := []struct {
		file string
		size int
	}{
		{"mote-icon-1024.png", 1024},
		{"mote-icon-512.png", 512},
		{"mote-icon-256.png", 256},
		{"mote-icon-128.png", 128},
	}

	for _, sp := range specs {
		p := filepath.Join(iconsDir, sp.file)
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("png.Decode(%s): %v", p, err)
		}
		assertRGBAImage(t, sp.file, img, sp.size, sp.size)

		if sp.size == 1024 {
			// Verify the outer 1px perimeter of the 1024x1024 master is fully transparent
			// so the Dock contact shadow never clips at the canvas edge.
			b := img.Bounds()
			for x := b.Min.X; x < b.Max.X; x++ {
				if a := color.NRGBAModel.Convert(img.At(x, b.Min.Y)).(color.NRGBA).A; a != 0 {
					t.Fatalf("mote-icon-1024.png top edge (%d,0) alpha = %d, want 0", x, a)
				}
				if a := color.NRGBAModel.Convert(img.At(x, b.Max.Y-1)).(color.NRGBA).A; a != 0 {
					t.Fatalf("mote-icon-1024.png bottom edge (%d,1023) alpha = %d, want 0", x, a)
				}
			}
			for y := b.Min.Y; y < b.Max.Y; y++ {
				if a := color.NRGBAModel.Convert(img.At(b.Min.X, y)).(color.NRGBA).A; a != 0 {
					t.Fatalf("mote-icon-1024.png left edge (0,%d) alpha = %d, want 0", y, a)
				}
				if a := color.NRGBAModel.Convert(img.At(b.Max.X-1, y)).(color.NRGBA).A; a != 0 {
					t.Fatalf("mote-icon-1024.png right edge (1023,%d) alpha = %d, want 0", y, a)
				}
			}
		}
	}
}

func TestBuildIconsICNS(t *testing.T) {
	icnsPath := filepath.Join("..", "..", "build", "icons", "AppIcon.icns")
	data, err := os.ReadFile(icnsPath)
	if err != nil {
		t.Fatalf("read %s: %v", icnsPath, err)
	}
	if len(data) <= 50*1024 {
		t.Fatalf("AppIcon.icns size = %d bytes, want > 50KB for multi-resolution icon", len(data))
	}
	if string(data[:4]) != "icns" {
		t.Fatalf("AppIcon.icns magic = %q, want \"icns\"", string(data[:4]))
	}
	declaredLen := binary.BigEndian.Uint32(data[4:8])
	if int(declaredLen) != len(data) {
		t.Fatalf("AppIcon.icns header length = %d, actual file length = %d", declaredLen, len(data))
	}

	// Walk ICNS chunks and verify multi-resolution entries including 1024px (ic10).
	chunks := map[string]int{}
	for off := 8; off+8 <= len(data); {
		tag := string(data[off : off+4])
		chunkLen := int(binary.BigEndian.Uint32(data[off+4 : off+8]))
		if chunkLen < 8 || off+chunkLen > len(data) {
			t.Fatalf("invalid ICNS chunk %q at offset %d with length %d", tag, off, chunkLen)
		}
		chunks[tag] = chunkLen
		off += chunkLen
	}
	if len(chunks) < 5 {
		t.Fatalf("expected multi-resolution ICNS with >=5 chunks, got %d (%v)", len(chunks), chunks)
	}
	if _, ok := chunks["ic10"]; !ok {
		t.Errorf("AppIcon.icns missing 1024x1024 Retina chunk 'ic10'; chunks=%v", chunks)
	}
}

func TestBuildIconsICO(t *testing.T) {
	icoPath := filepath.Join("..", "..", "build", "icons", "AppIcon.ico")
	data, err := os.ReadFile(icoPath)
	if err != nil {
		t.Fatalf("read %s: %v", icoPath, err)
	}
	if len(data) < 6 {
		t.Fatalf("AppIcon.ico too small: %d bytes", len(data))
	}
	if !bytes.Equal(data[:4], []byte{0x00, 0x00, 0x01, 0x00}) {
		t.Fatalf("AppIcon.ico header = %x, want 00000100", data[:4])
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	wantSizes := []int{16, 32, 48, 64, 128, 256}
	if count != len(wantSizes) {
		t.Fatalf("AppIcon.ico entry count = %d, want %d", count, len(wantSizes))
	}
	if len(data) < 6+count*16 {
		t.Fatalf("AppIcon.ico truncated directory: %d bytes", len(data))
	}

	for i, wantSize := range wantSizes {
		entry := data[6+i*16 : 6+(i+1)*16]
		w := int(entry[0])
		h := int(entry[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if w != wantSize || h != wantSize {
			t.Errorf("ICO entry %d dimensions = %dx%d, want %dx%d", i, w, h, wantSize, wantSize)
		}
		resBytes := int(binary.LittleEndian.Uint32(entry[8:12]))
		offset := int(binary.LittleEndian.Uint32(entry[12:16]))
		if offset < 6+count*16 || offset+resBytes > len(data) {
			t.Fatalf("ICO entry %d payload range [%d:%d] out of bounds (%d)", i, offset, offset+resBytes, len(data))
		}
		frame, err := png.Decode(bytes.NewReader(data[offset : offset+resBytes]))
		if err != nil {
			t.Fatalf("ICO entry %d (%dx%d) PNG decode failed: %v", i, wantSize, wantSize, err)
		}
		if fb := frame.Bounds(); fb.Dx() != wantSize || fb.Dy() != wantSize {
			t.Errorf("ICO entry %d decoded PNG = %dx%d, want %dx%d", i, fb.Dx(), fb.Dy(), wantSize, wantSize)
		}
	}
}
