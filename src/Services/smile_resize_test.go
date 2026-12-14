package Services

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"
)

func testPNG(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encoding test png: %v", err)
	}
	return buf.Bytes()
}

// testGIF builds an animated GIF whose frames are solid squares of the given colours.
// The frame after the first only covers the top-left quarter, to exercise compositing.
func testGIF(t *testing.T, w, h int, colors ...color.Color) []byte {
	t.Helper()
	palette := color.Palette{color.Transparent, color.Black}
	palette = append(palette, colors...)
	g := &gif.GIF{Config: image.Config{Width: w, Height: h, ColorModel: palette}}
	for i, c := range colors {
		bounds := image.Rect(0, 0, w, h)
		if i > 0 {
			bounds = image.Rect(0, 0, w/2, h/2)
		}
		frame := image.NewPaletted(bounds, palette)
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
				frame.Set(x, y, c)
			}
		}
		g.Image = append(g.Image, frame)
		g.Delay = append(g.Delay, 10)
		g.Disposal = append(g.Disposal, gif.DisposalNone)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encoding test gif: %v", err)
	}
	return buf.Bytes()
}

func TestSmileTargetSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		width, height int
		maxSide       int
		wantW, wantH  int
		wantResize    bool
	}{
		{"square larger", 200, 200, 50, 50, 50, true},
		{"wide keeps ratio", 200, 100, 50, 50, 25, true},
		{"tall keeps ratio", 100, 400, 50, 12, 50, true},
		{"already fits", 40, 30, 50, 40, 30, false},
		{"exactly the size", 50, 50, 50, 50, 50, false},
		{"zero size means no limit", 500, 500, 0, 500, 500, false},
		{"very thin keeps at least one pixel", 1000, 1, 50, 50, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w, h, resize := smileTargetSize(tt.width, tt.height, tt.maxSide)
			if w != tt.wantW || h != tt.wantH || resize != tt.wantResize {
				t.Errorf("smileTargetSize(%d, %d, %d) = %d, %d, %v; want %d, %d, %v",
					tt.width, tt.height, tt.maxSide, w, h, resize, tt.wantW, tt.wantH, tt.wantResize)
			}
		})
	}
}

func TestResizeSmile_StaticImages(t *testing.T) {
	t.Parallel()
	small := testPNG(t, 20, 20, color.NRGBA{255, 0, 0, 255})
	tests := []struct {
		name          string
		data          []byte
		maxSide       int
		wantW, wantH  int
		wantUnchanged bool
	}{
		{"large png shrinks into the box", testPNG(t, 200, 100, color.NRGBA{255, 0, 0, 255}), 40, 40, 20, false},
		{"jpeg becomes png of the target size", testJPEG(t, 100, 300, color.RGBA{0, 0, 255, 255}), 30, 10, 30, false},
		{"small image is returned unchanged", small, 40, 20, 20, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := ResizeSmile(tt.data, tt.maxSide)
			if err != nil {
				t.Fatalf("ResizeSmile: %v", err)
			}
			if tt.wantUnchanged && !bytes.Equal(out, tt.data) {
				t.Errorf("image was re-encoded, want the original bytes")
			}
			img, format, err := image.Decode(bytes.NewReader(out))
			if err != nil {
				t.Fatalf("decoding result: %v", err)
			}
			if format != "png" {
				t.Errorf("format = %s, want png", format)
			}
			if b := img.Bounds(); b.Dx() != tt.wantW || b.Dy() != tt.wantH {
				t.Errorf("size = %dx%d, want %dx%d", b.Dx(), b.Dy(), tt.wantW, tt.wantH)
			}
		})
	}
}

func TestResizeSmile_KeepsPNGTransparency(t *testing.T) {
	t.Parallel()
	out, err := ResizeSmile(testPNG(t, 100, 100, color.NRGBA{0, 0, 0, 0}), 20)
	if err != nil {
		t.Fatalf("ResizeSmile: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decoding result: %v", err)
	}
	if _, _, _, a := img.At(10, 10).RGBA(); a != 0 {
		t.Errorf("alpha = %d, want fully transparent", a)
	}
}

func TestResizeSmile_AnimatedGIF(t *testing.T) {
	t.Parallel()
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	data := testGIF(t, 100, 100, red, green)

	out, err := ResizeSmile(data, 20)
	if err != nil {
		t.Fatalf("ResizeSmile: %v", err)
	}
	g, err := gif.DecodeAll(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("result is not a GIF: %v", err)
	}
	if len(g.Image) != 2 {
		t.Fatalf("frames = %d, want 2 (animation kept)", len(g.Image))
	}
	if g.Config.Width != 20 || g.Config.Height != 20 {
		t.Errorf("canvas = %dx%d, want 20x20", g.Config.Width, g.Config.Height)
	}
	for i, frame := range g.Image {
		if b := frame.Bounds(); b.Dx() != 20 || b.Dy() != 20 {
			t.Errorf("frame %d size = %dx%d, want 20x20", i, b.Dx(), b.Dy())
		}
		if g.Delay[i] != 10 {
			t.Errorf("frame %d delay = %d, want 10", i, g.Delay[i])
		}
	}
	// The second frame only drew the top-left quarter, so its bottom-right must still show the first frame.
	if got := color.RGBAModel.Convert(g.Image[1].At(15, 15)); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("frame 2 bottom-right = %v, want red from frame 1", got)
	}
	if got := color.RGBAModel.Convert(g.Image[1].At(4, 4)); got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("frame 2 top-left = %v, want green", got)
	}
}

func TestResizeSmile_GIFKeepsTransparency(t *testing.T) {
	t.Parallel()
	out, err := ResizeSmile(testGIF(t, 60, 60, color.Transparent), 20)
	if err != nil {
		t.Fatalf("ResizeSmile: %v", err)
	}
	g, err := gif.DecodeAll(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("result is not a GIF: %v", err)
	}
	if _, _, _, a := g.Image[0].At(10, 10).RGBA(); a != 0 {
		t.Errorf("alpha = %d, want fully transparent", a)
	}
}

func TestResizeSmile_InvalidInput(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		data []byte
	}{
		{"not an image", []byte("plain text, not a picture")},
		{"truncated png", testPNG(t, 100, 100, color.Black)[:40]},
		{"over 10 MB", append(testPNG(t, 10, 10, color.Black), make([]byte, maxAvatarInputBytes)...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ResizeSmile(tt.data, 20); err == nil {
				t.Errorf("ResizeSmile returned no error for %s", tt.name)
			}
		})
	}
}
