package whiteboard

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

func buildLargePerfWhiteboardScene() Scene {
	els := make([]Element, 0, 200)
	// 120 shapes/stickies spread across a wide 4000x3000 world (many off-screen at 1280x860)
	for i := 0; i < 120; i++ {
		col := i % 12
		row := i / 12
		x := float64(col*320 - 800)
		y := float64(row*260 - 600)
		kind := ElementSticky
		if i%3 == 1 {
			kind = ElementRect
		} else if i%3 == 2 {
			kind = ElementEllipse
		}
		els = append(els, Element{
			ID:          fmt.Sprintf("el-%03d", i),
			Type:        kind,
			X:           x,
			Y:           y,
			Width:       190,
			Height:      110,
			Tone:        StickySun,
			StrokeColor: "slate",
			FillColor:   "mist",
			Opacity:     1,
			Text:        fmt.Sprintf("Node %03d\nSpatial architecture item with wrapping text", i),
		})
	}
	// 40 connectors between adjacent shapes
	for i := 0; i < 40; i++ {
		a := els[i]
		bEl := els[i+1]
		els = append(els, Element{
			ID:          fmt.Sprintf("conn-%03d", i),
			Type:        ElementArrow,
			StartPoint:  Point{X: a.X + a.Width, Y: a.Y + a.Height/2},
			EndPoint:    Point{X: bEl.X, Y: bEl.Y + bEl.Height/2},
			StrokeColor: "slate",
			StrokeWidth: 2,
			Opacity:     1,
		})
	}
	// 40 freehand pen strokes with 120 points each
	for i := 0; i < 40; i++ {
		pts := make([]PenPoint, 120)
		for j := 0; j < 120; j++ {
			t := float64(j) * 0.15
			pts[j] = PenPoint{
				X:           float64(j) * 2.4,
				Y:           math.Sin(t)*32 + math.Cos(t*0.5)*14,
				Pressure:    0.5 + 0.3*math.Sin(t*0.25),
				HasPressure: true,
			}
		}
		els = append(els, Element{
			ID:          fmt.Sprintf("pen-%03d", i),
			Type:        ElementPen,
			X:           float64((i%8)*420 - 600),
			Y:           float64((i/8)*320 - 400),
			Width:       290,
			Height:      96,
			StrokeColor: "ink",
			StrokeWidth: 3,
			Opacity:     1,
			Points:      pts,
		})
	}
	return Scene{
		Version:  1,
		Viewport: Viewport{X: 300, Y: 200, Zoom: 0.75},
		Elements: els,
	}
}

func BenchmarkWhiteboardFrame200ElementsWithPen(b *testing.B) {
	scene := buildLargePerfWhiteboardScene()
	raw, err := MarshalScene(scene)
	if err != nil {
		b.Fatalf("MarshalScene: %v", err)
	}
	cv := New(contracts.WhiteboardDeps{
		LoadWhiteboard: func(id string) (*model.Whiteboard, error) {
			return &model.Whiteboard{
				ID:        id,
				Title:     "Perf Canvas",
				SceneJSON: raw,
			}, nil
		},
	})
	props := contracts.WhiteboardProps{
		WhiteboardID: "wb-perf-200",
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		cv.Render(c, props)
	}, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tt.Frame()
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt.Frame()
	}
}

func BenchmarkWhiteboardLivePenStroke500Pts(b *testing.B) {
	const numPts = 500
	moveEvents := make([]ui.InputEvent, numPts)
	for i := 0; i < numPts; i++ {
		t := float64(i) * 0.08
		moveEvents[i] = ui.InputEvent{
			Kind:     ui.InputPointerMove,
			Pointer:  ui.PointerPen,
			X:        float32(100 + float64(i)*1.9),
			Y:        float32(430 + math.Sin(t)*140 + math.Cos(t*0.37)*45),
			Pressure: float32(0.5 + 0.35*math.Sin(t*0.5)),
		}
	}
	downEv := ui.InputEvent{
		Kind:     ui.InputPointerDown,
		Button:   0,
		Pointer:  ui.PointerPen,
		X:        96,
		Y:        430,
		Pressure: 0.5,
	}
	upEv := ui.InputEvent{
		Kind:     ui.InputPointerUp,
		Button:   0,
		Pointer:  ui.PointerPen,
		X:        moveEvents[numPts-1].X,
		Y:        moveEvents[numPts-1].Y,
		Pressure: 0.5,
	}

	props := contracts.WhiteboardProps{
		WhiteboardID: "wb-perf-pen-500",
	}
	cv := New(contracts.WhiteboardDeps{})
	tt := ui.NewTesterWith(func(c *ui.Context) {
		cv.Render(c, props)
	}, 1280, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	cv.LoadScene(props.WhiteboardID, DefaultScene())
	cv.SetTool(ToolPen)
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		cv.LoadScene(props.WhiteboardID, DefaultScene())
		cv.SetTool(ToolPen)
		b.StartTimer()

		cv.handleCanvasInput(downEv)
		for j := 0; j < numPts; j++ {
			cv.handleCanvasInput(moveEvents[j])
			tt.Frame()
		}
		cv.handleCanvasInput(upEv)
		tt.Frame()
	}
}
