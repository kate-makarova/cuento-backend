package Services

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/png"

	"github.com/disintegration/imaging"
)

// ResizeSmile shrinks an image so neither side exceeds maxSide, keeping the aspect ratio.
// Images already within the box are returned unchanged. Animated GIFs are resized frame by
// frame and stay GIFs; everything else is re-encoded as PNG to keep transparency.
func ResizeSmile(data []byte, maxSide int) ([]byte, error) {
	mime, err := checkImageInput(data)
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("invalid or corrupt image data")
	}
	w, h, ok := smileTargetSize(cfg.Width, cfg.Height, maxSide)
	if !ok {
		return data, nil
	}
	if mime == "image/gif" {
		return resizeGIF(data, w, h)
	}

	src, err := imaging.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("invalid or corrupt image data")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, imaging.Resize(src, w, h, imaging.Lanczos)); err != nil {
		return nil, errors.New("failed to encode image")
	}
	return buf.Bytes(), nil
}

// smileTargetSize returns the size that fits width×height into a maxSide box, and false when no resize is needed.
func smileTargetSize(width, height, maxSide int) (int, int, bool) {
	if maxSide <= 0 || width <= 0 || height <= 0 || (width <= maxSide && height <= maxSide) {
		return width, height, false
	}
	if width >= height {
		return maxSide, max(1, height*maxSide/width), true
	}
	return max(1, width*maxSide/height), maxSide, true
}

// resizeGIF composites every frame onto the full canvas (honouring each frame's disposal),
// resizes the composites and writes them back as full frames that clear before the next one.
func resizeGIF(data []byte, w, h int) ([]byte, error) {
	src, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil || len(src.Image) == 0 {
		return nil, errors.New("invalid or corrupt image data")
	}

	out := &gif.GIF{
		LoopCount: src.LoopCount,
		Delay:     src.Delay,
		Config:    image.Config{Width: w, Height: h},
	}
	for i, frame := range composeGIFFrames(src) {
		resized := imaging.Resize(frame, w, h, imaging.Lanczos)
		palettedFrame := image.NewPaletted(resized.Bounds(), gifFramePalette(src.Image[i].Palette))
		draw.FloydSteinberg.Draw(palettedFrame, resized.Bounds(), resized, image.Point{})
		out.Image = append(out.Image, palettedFrame)
		out.Disposal = append(out.Disposal, gif.DisposalBackground)
	}

	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, out); err != nil {
		return nil, errors.New("failed to encode image")
	}
	return buf.Bytes(), nil
}

// composeGIFFrames returns what the viewer sees at each frame of the animation.
func composeGIFFrames(g *gif.GIF) []*image.NRGBA {
	bounds := image.Rect(0, 0, g.Config.Width, g.Config.Height)
	if bounds.Empty() {
		for _, frame := range g.Image {
			bounds = bounds.Union(frame.Bounds())
		}
	}

	canvas := image.NewNRGBA(bounds)
	frames := make([]*image.NRGBA, 0, len(g.Image))
	for i, frame := range g.Image {
		disposal := byte(gif.DisposalNone)
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}
		var previous *image.NRGBA
		if disposal == gif.DisposalPrevious {
			previous = imaging.Clone(canvas)
		}

		draw.Draw(canvas, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)
		frames = append(frames, imaging.Clone(canvas))

		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, frame.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			canvas = previous
		}
	}
	return frames
}

// gifFramePalette reuses the frame's palette and makes sure it has a fully transparent entry,
// so transparent areas of the resized frame stay transparent.
func gifFramePalette(p color.Palette) color.Palette {
	for _, c := range p {
		if _, _, _, a := c.RGBA(); a == 0 {
			return p
		}
	}
	palette := append(color.Palette{}, p...)
	if len(palette) >= 256 {
		palette = palette[:255]
	}
	return append(palette, color.Transparent)
}
