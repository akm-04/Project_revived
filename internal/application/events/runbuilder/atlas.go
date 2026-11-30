package runbuilder

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"

	"gxb.local/backend/v2/internal/domain/events/skinrun"
)

// ErrAtlas is a page atlas the packer cannot compose without losing a frame.
var ErrAtlas = errors.New("runbuilder: the 1149 atlas cannot be composed")

// AtlasInput is one atlas composition: the current res-tree atlas and plist,
// the two composed 832x661 canvases and the run template.
type AtlasInput struct {
	Template     skinrun.Template
	CurrentPNG   []byte
	CurrentPlist []byte
	Left         []byte
	Right        []byte
}

// AtlasOutput is the rewritten 1149.png and 1149.plist.
type AtlasOutput struct {
	PNG   []byte
	Plist []byte
	Plan  skinrun.AtlasPlan
}

// PackAtlas copies the six stock UI frames byte-exact by rectangle from the
// current 1149.png, draws the two composed 832x661 person PNGs at their new
// rectangles and writes the plist for the resulting atlas. It uses only
// image/png, image/draw and the standard library.
func PackAtlas(input AtlasInput) (AtlasOutput, error) {
	if len(input.CurrentPNG) == 0 || len(input.CurrentPlist) == 0 {
		return AtlasOutput{}, fmt.Errorf("%w: the current atlas or plist is missing", ErrAtlas)
	}
	stock, err := skinrun.ParsePlist(input.CurrentPlist)
	if err != nil {
		return AtlasOutput{}, fmt.Errorf("%w: %v", ErrAtlas, err)
	}
	if stock.Width != input.Template.AtlasSize.Width || stock.Height != input.Template.AtlasSize.Height {
		return AtlasOutput{}, fmt.Errorf("%w: the current atlas is %dx%d, the template expects %dx%d", ErrAtlas, stock.Width, stock.Height, input.Template.AtlasSize.Width, input.Template.AtlasSize.Height)
	}
	current, err := decodePNG(input.CurrentPNG)
	if err != nil {
		return AtlasOutput{}, fmt.Errorf("%w: current atlas: %v", ErrAtlas, err)
	}
	if current.Bounds().Dx() != stock.Width || current.Bounds().Dy() != stock.Height {
		return AtlasOutput{}, fmt.Errorf("%w: the current PNG is %dx%d but its plist says %dx%d", ErrAtlas, current.Bounds().Dx(), current.Bounds().Dy(), stock.Width, stock.Height)
	}
	left, err := decodeSizedPNG(input.Left, input.Template.PersonFrame, "left")
	if err != nil {
		return AtlasOutput{}, err
	}
	right, err := decodeSizedPNG(input.Right, input.Template.PersonFrame, "right")
	if err != nil {
		return AtlasOutput{}, err
	}
	plan := skinrun.PlanAtlasOf(input.Template, stock.Frames, skinrun.Size{Width: stock.Width, Height: stock.Height})
	canvas := image.NewNRGBA(image.Rect(0, 0, plan.Width, plan.Height))
	for _, frame := range plan.UIFrames() {
		stockFrame, found := findFrame(stock.Frames, frame.Name)
		if !found {
			return AtlasOutput{}, fmt.Errorf("%w: the stock plist has no frame %q", ErrAtlas, frame.Name)
		}
		if err := copyRect(canvas, current, stockFrame.Rect); err != nil {
			return AtlasOutput{}, fmt.Errorf("%w: %s: %v", ErrAtlas, frame.Name, err)
		}
	}
	leftRect, _ := plan.PersonRect(skinrun.LeftFrameName)
	rightRect, _ := plan.PersonRect(skinrun.RightFrameName)
	draw.Draw(canvas, toRect(leftRect), left, image.Point{}, draw.Src)
	draw.Draw(canvas, toRect(rightRect), right, image.Point{}, draw.Src)
	var encoded bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := encoder.Encode(&encoded, canvas); err != nil {
		return AtlasOutput{}, fmt.Errorf("%w: encode atlas: %v", ErrAtlas, err)
	}
	return AtlasOutput{PNG: encoded.Bytes(), Plist: skinrun.RenderPlist(plan), Plan: plan}, nil
}

func decodePNG(content []byte) (image.Image, error) {
	decoded, err := png.Decode(bytes.NewReader(content))
	if err != nil {
		return nil, err
	}
	return decoded, nil
}

func decodeSizedPNG(content []byte, size skinrun.Size, role string) (image.Image, error) {
	decoded, err := decodePNG(content)
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not a PNG: %v", ErrAtlas, role, err)
	}
	if decoded.Bounds().Dx() != size.Width || decoded.Bounds().Dy() != size.Height {
		return nil, fmt.Errorf("%w: %s is %dx%d, the template needs %dx%d", ErrAtlas, role, decoded.Bounds().Dx(), decoded.Bounds().Dy(), size.Width, size.Height)
	}
	return decoded, nil
}

func findFrame(frames []skinrun.AtlasFrame, name string) (skinrun.AtlasFrame, bool) {
	for _, frame := range frames {
		if frame.Name == name {
			return frame, true
		}
	}
	return skinrun.AtlasFrame{}, false
}

func copyRect(target *image.NRGBA, source image.Image, rect skinrun.Rect) error {
	sourceBounds := source.Bounds()
	if rect.X < sourceBounds.Min.X || rect.Y < sourceBounds.Min.Y || rect.X+rect.Width > sourceBounds.Max.X || rect.Y+rect.Height > sourceBounds.Max.Y {
		return fmt.Errorf("rectangle %+v leaves the %v source", rect, sourceBounds)
	}
	if rect.X < 0 || rect.Y < 0 || rect.X+rect.Width > target.Bounds().Dx() || rect.Y+rect.Height > target.Bounds().Dy() {
		return fmt.Errorf("rectangle %+v leaves the %v target", rect, target.Bounds())
	}
	draw.Draw(target, toRect(rect), source, image.Pt(rect.X, rect.Y), draw.Src)
	return nil
}

func toRect(rect skinrun.Rect) image.Rectangle {
	return image.Rect(rect.X, rect.Y, rect.X+rect.Width, rect.Y+rect.Height)
}
