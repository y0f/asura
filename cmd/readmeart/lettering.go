package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// glyphs.json holds the outlines of Geist, the font of the web interface.
// glyphs.py makes it, because the standard library cannot read a WOFF2 file.
//
//go:embed glyphs.json
var glyphData []byte

const unitsPerEm = 1000

type textStyle struct {
	face string
	size int
}

// face holds one weight of the font. Kerning is by pair of characters.
type face struct {
	Outlines map[string]string `json:"outlines"`
	Widths   map[string]int    `json:"widths"`
	Kerning  map[string]int    `json:"kerning"`
}

type placedGlyph struct {
	char    rune
	outline string
	x       int
}

func loadFaces() (map[string]face, error) {
	var faces map[string]face
	if err := json.Unmarshal(glyphData, &faces); err != nil {
		return nil, fmt.Errorf("read glyphs.json: %w", err)
	}
	return faces, nil
}

// shape places the characters of text on a line and returns its width, both in
// font units.
func (f face) shape(text string) (glyphs []placedGlyph, width int, err error) {
	previous := ""
	for _, r := range text {
		char := string(r)
		advance, ok := f.Widths[char]
		if !ok {
			return nil, 0, fmt.Errorf("glyphs.json has no %q, needed for %q", char, text)
		}
		width += f.Kerning[previous+char]
		if outline := f.Outlines[char]; outline != "" {
			glyphs = append(glyphs, placedGlyph{r, outline, width})
		}
		width += advance
		previous = char
	}
	return glyphs, width, nil
}
