package skinrun

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

// Rect is one pixel rectangle in the page atlas.
type Rect struct {
	X      int
	Y      int
	Width  int
	Height int
}

// Point is a frame offset in points.
type Point struct {
	X int
	Y int
}

// AtlasFrame is one 1149.plist frame entry.
type AtlasFrame struct {
	Name       string
	Rect       Rect
	Offset     Point
	Rotated    bool
	SourceSize Size
}

// Plist is the parsed page atlas layout.
type Plist struct {
	Frames  []AtlasFrame
	Width   int
	Height  int
	Texture string
}

// AtlasPlan is the compiled atlas: the stock UI frames keep their rectangles
// and the two person frames get the exact 832x661 rectangles the packer draws.
type AtlasPlan struct {
	Width       int
	Height      int
	TextureName string
	Frames      []AtlasFrame
	Persons     map[string]Rect
}

// PersonRect returns the rectangle of one person frame name.
func (plan AtlasPlan) PersonRect(name string) (Rect, bool) {
	rect, found := plan.Persons[name]
	return rect, found
}

// PlanAtlas is PlanAtlasOf on the template's own stock layout.
func PlanAtlas(template Template) AtlasPlan {
	return PlanAtlasOf(template, template.AtlasFrames, template.AtlasSize)
}

// PlanAtlasOf keeps every supplied UI frame as it is (its rectangle, rotation
// and source size), replaces the two person frames with full-size unrotated
// 832x661 rectangles placed under the stock layout, and returns the new atlas
// size. The packer passes the current res-tree layout, so a changed stock atlas
// decides the rectangles it copies.
func PlanAtlasOf(template Template, stockFrames []AtlasFrame, stockSize Size) AtlasPlan {
	personWidth := template.PersonFrame.Width
	personHeight := template.PersonFrame.Height
	if personWidth <= 0 || personHeight <= 0 {
		personWidth, personHeight = 832, 661
	}
	width := stockSize.Width
	if needed := personWidth*2 + 4; width < needed {
		width = needed
	}
	height := stockSize.Height + personHeight + 2
	left := Rect{X: 1, Y: stockSize.Height + 1, Width: personWidth, Height: personHeight}
	right := Rect{X: left.X + personWidth + 2, Y: left.Y, Width: personWidth, Height: personHeight}
	persons := map[string]Rect{LeftFrameName: left, RightFrameName: right}
	frames := make([]AtlasFrame, 0, len(stockFrames))
	for _, frame := range stockFrames {
		replacement, person := persons[frame.Name]
		if !person {
			frames = append(frames, frame)
			continue
		}
		frames = append(frames, AtlasFrame{
			Name: frame.Name, Rect: replacement, Offset: Point{}, Rotated: false,
			SourceSize: Size{Width: personWidth, Height: personHeight},
		})
	}
	return AtlasPlan{Width: width, Height: height, TextureName: "1149.png", Frames: frames, Persons: persons}
}

// UIFrames returns the frames the packer must copy byte-exact: every stock
// frame that is not one of the two person frames.
func (plan AtlasPlan) UIFrames() []AtlasFrame {
	out := make([]AtlasFrame, 0, len(plan.Frames)-2)
	for _, frame := range plan.Frames {
		if _, person := plan.Persons[frame.Name]; person {
			continue
		}
		out = append(out, frame)
	}
	return out
}

// RenderPlist writes the 1149.plist in the stock file's layout (BOM, tabs, no
// trailing newline).
func RenderPlist(plan AtlasPlan) []byte {
	var builder strings.Builder
	builder.WriteString(luaBOM)
	builder.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n")
	builder.WriteString("<!DOCTYPE plist PUBLIC \"-//Apple Computer//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
	builder.WriteString("<plist version=\"1.0\">\n")
	builder.WriteString("\t<dict>\n")
	builder.WriteString("\t\t<key>frames</key>\n")
	builder.WriteString("\t\t<dict>\n")
	for _, frame := range plan.Frames {
		builder.WriteString("\t\t\t<key>" + escapeXML(frame.Name) + "</key>\n")
		builder.WriteString("\t\t\t<dict>\n")
		builder.WriteString("\t\t\t\t<key>frame</key>\n")
		builder.WriteString("\t\t\t\t<string>{{" + strconv.Itoa(frame.Rect.X) + "," + strconv.Itoa(frame.Rect.Y) + "},{" + strconv.Itoa(frame.Rect.Width) + "," + strconv.Itoa(frame.Rect.Height) + "}}</string>\n")
		builder.WriteString("\t\t\t\t<key>offset</key>\n")
		builder.WriteString("\t\t\t\t<string>{" + strconv.Itoa(frame.Offset.X) + "," + strconv.Itoa(frame.Offset.Y) + "}</string>\n")
		builder.WriteString("\t\t\t\t<key>rotated</key>\n")
		if frame.Rotated {
			builder.WriteString("\t\t\t\t<true />\n")
		} else {
			builder.WriteString("\t\t\t\t<false />\n")
		}
		builder.WriteString("\t\t\t\t<key>sourceSize</key>\n")
		builder.WriteString("\t\t\t\t<string>{" + strconv.Itoa(frame.SourceSize.Width) + "," + strconv.Itoa(frame.SourceSize.Height) + "}</string>\n")
		builder.WriteString("\t\t\t</dict>\n")
	}
	builder.WriteString("\t\t</dict>\n")
	builder.WriteString("\t\t<key>metadata</key>\n")
	builder.WriteString("\t\t<dict>\n")
	builder.WriteString("\t\t\t<key>format</key>\n\t\t\t<integer>2</integer>\n")
	builder.WriteString("\t\t\t<key>textureFileName</key>\n\t\t\t<string>" + escapeXML(plan.TextureName) + "</string>\n")
	builder.WriteString("\t\t\t<key>realTextureFileName</key>\n\t\t\t<string>" + escapeXML(plan.TextureName) + "</string>\n")
	builder.WriteString("\t\t\t<key>size</key>\n\t\t\t<string>{" + strconv.Itoa(plan.Width) + "," + strconv.Itoa(plan.Height) + "}</string>\n")
	builder.WriteString("\t\t</dict>\n")
	builder.WriteString("\t\t<key>texture</key>\n")
	builder.WriteString("\t\t<dict>\n")
	builder.WriteString("\t\t\t<key>width</key>\n\t\t\t<integer>" + strconv.Itoa(plan.Width) + "</integer>\n")
	builder.WriteString("\t\t\t<key>height</key>\n\t\t\t<integer>" + strconv.Itoa(plan.Height) + "</integer>\n")
	builder.WriteString("\t\t</dict>\n")
	builder.WriteString("\t</dict>\n")
	builder.WriteString("</plist>")
	return []byte(builder.String())
}

func escapeXML(text string) string {
	var buffer bytes.Buffer
	_ = xml.EscapeText(&buffer, []byte(text))
	return buffer.String()
}

type plistNode struct {
	XMLName  xml.Name
	Text     string      `xml:",chardata"`
	Children []plistNode `xml:",any"`
}

func parsePlistDocument(content []byte) ([]AtlasFrame, Size, string, error) {
	content = bytes.TrimPrefix(content, []byte(luaBOM))
	var root plistNode
	if err := xml.Unmarshal(content, &root); err != nil {
		return nil, Size{}, "", fmt.Errorf("%w: plist: %v", ErrArt, err)
	}
	top := findChild(root, "dict")
	if top == nil {
		return nil, Size{}, "", fmt.Errorf("%w: plist has no dict", ErrArt)
	}
	framesNode, metadataNode, textureNode, err := plistSections(*top)
	if err != nil {
		return nil, Size{}, "", err
	}
	frames, err := parsePlistFrames(framesNode)
	if err != nil {
		return nil, Size{}, "", err
	}
	width, height, texture, err := parsePlistMetadata(metadataNode, textureNode)
	if err != nil {
		return nil, Size{}, "", err
	}
	return frames, Size{Width: width, Height: height}, texture, nil
}

func findChild(node plistNode, name string) *plistNode {
	for index := range node.Children {
		if node.Children[index].XMLName.Local == name {
			return &node.Children[index]
		}
	}
	return nil
}

func plistSections(dict plistNode) (frames, metadata, texture *plistNode, err error) {
	children := dict.Children
	for index := 0; index+1 < len(children); index += 2 {
		key := children[index]
		if key.XMLName.Local != "key" {
			return nil, nil, nil, fmt.Errorf("%w: plist dict entry without a key", ErrArt)
		}
		value := &children[index+1]
		switch strings.TrimSpace(key.Text) {
		case "frames":
			frames = value
		case "metadata":
			metadata = value
		case "texture":
			texture = value
		}
	}
	if frames == nil || metadata == nil || texture == nil {
		return nil, nil, nil, fmt.Errorf("%w: plist lacks frames, metadata or texture", ErrArt)
	}
	return frames, metadata, texture, nil
}

func parsePlistFrames(node *plistNode) ([]AtlasFrame, error) {
	if node.XMLName.Local != "dict" {
		return nil, fmt.Errorf("%w: frames is not a dict", ErrArt)
	}
	children := node.Children
	frames := make([]AtlasFrame, 0, len(children)/2)
	for index := 0; index+1 < len(children); index += 2 {
		key := children[index]
		if key.XMLName.Local != "key" {
			return nil, fmt.Errorf("%w: frame entry without a key", ErrArt)
		}
		frameNode := children[index+1]
		frame, err := parsePlistFrame(strings.TrimSpace(key.Text), frameNode)
		if err != nil {
			return nil, err
		}
		frames = append(frames, frame)
	}
	return frames, nil
}

func parsePlistFrame(name string, node plistNode) (AtlasFrame, error) {
	if node.XMLName.Local != "dict" {
		return AtlasFrame{}, fmt.Errorf("%w: frame %q is not a dict", ErrArt, name)
	}
	var frame AtlasFrame
	frame.Name = name
	children := node.Children
	for index := 0; index+1 < len(children); index += 2 {
		key := strings.TrimSpace(children[index].Text)
		value := children[index+1]
		switch key {
		case "frame":
			rect, err := parsePlistRect(value.Text)
			if err != nil {
				return AtlasFrame{}, err
			}
			frame.Rect = rect
		case "offset":
			point, err := parsePlistPoint(value.Text)
			if err != nil {
				return AtlasFrame{}, err
			}
			frame.Offset = point
		case "rotated":
			frame.Rotated = value.XMLName.Local == "true"
		case "sourceSize":
			size, err := parsePlistSize(value.Text)
			if err != nil {
				return AtlasFrame{}, err
			}
			frame.SourceSize = size
		}
	}
	if frame.Rect.Width <= 0 || frame.Rect.Height <= 0 {
		return AtlasFrame{}, fmt.Errorf("%w: frame %q has no rectangle", ErrArt, name)
	}
	return frame, nil
}

func parsePlistRect(text string) (Rect, error) {
	var x, y, width, height int
	if _, err := fmt.Sscanf(strings.TrimSpace(text), "{{%d,%d},{%d,%d}}", &x, &y, &width, &height); err != nil {
		return Rect{}, fmt.Errorf("%w: rectangle %q", ErrArt, text)
	}
	return Rect{X: x, Y: y, Width: width, Height: height}, nil
}

func parsePlistSize(text string) (Size, error) {
	var width, height int
	if _, err := fmt.Sscanf(strings.TrimSpace(text), "{%d,%d}", &width, &height); err != nil {
		return Size{}, fmt.Errorf("%w: size %q", ErrArt, text)
	}
	return Size{Width: width, Height: height}, nil
}

func parsePlistPoint(text string) (Point, error) {
	var x, y int
	if _, err := fmt.Sscanf(strings.TrimSpace(text), "{%d,%d}", &x, &y); err != nil {
		return Point{}, fmt.Errorf("%w: offset %q", ErrArt, text)
	}
	return Point{X: x, Y: y}, nil
}

func parsePlistMetadata(metadata, texture *plistNode) (int, int, string, error) {
	if metadata.XMLName.Local != "dict" || texture.XMLName.Local != "dict" {
		return 0, 0, "", fmt.Errorf("%w: metadata or texture is not a dict", ErrArt)
	}
	var width, height int
	textureName := "1149.png"
	children := metadata.Children
	for index := 0; index+1 < len(children); index += 2 {
		key := strings.TrimSpace(children[index].Text)
		value := children[index+1]
		switch key {
		case "size":
			size, err := parsePlistSize(value.Text)
			if err != nil {
				return 0, 0, "", err
			}
			width, height = size.Width, size.Height
		case "textureFileName":
			if strings.TrimSpace(value.Text) != "" {
				textureName = strings.TrimSpace(value.Text)
			}
		}
	}
	width, height, err := textureSize(texture, width, height)
	if err != nil {
		return 0, 0, "", err
	}
	if width <= 0 || height <= 0 {
		return 0, 0, "", fmt.Errorf("%w: the plist has no atlas size", ErrArt)
	}
	return width, height, textureName, nil
}

func textureSize(texture *plistNode, width, height int) (int, int, error) {
	children := texture.Children
	for index := 0; index+1 < len(children); index += 2 {
		key := strings.TrimSpace(children[index].Text)
		if key != "width" && key != "height" {
			continue
		}
		parsed, err := strconv.Atoi(strings.TrimSpace(children[index+1].Text))
		if err != nil {
			return 0, 0, fmt.Errorf("%w: texture %s: %v", ErrArt, key, err)
		}
		if key == "width" {
			width = parsed
		} else {
			height = parsed
		}
	}
	return width, height, nil
}

// ParsePlist reads the stock 1149.plist.
func ParsePlist(content []byte) (Plist, error) {
	frames, size, texture, err := parsePlistDocument(content)
	if err != nil {
		return Plist{}, err
	}
	return Plist{Frames: frames, Width: size.Width, Height: size.Height, Texture: texture}, nil
}
