package main

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// width is that of the README column on GitHub, so pictures show at full size.
const width = 828

type palette struct {
	brand, onBrand, surface, line, ink, muted string
}

// The suffixes match those of docs/assets/wordmark.svg.
var themes = map[string]palette{
	"":      {brand: "#1456d8", onBrand: "#ffffff", surface: "#f2f5fb", line: "#cbd6ea", ink: "#14161a", muted: "#525b6b"},
	"-dark": {brand: "#7db0ff", onBrand: "#0b1526", surface: "#161c27", line: "#303b4e", ink: "#f2f4f8", muted: "#a3adbd"},
}

// canvas collects the elements of one SVG and keeps the first error.
type canvas struct {
	palette
	faces    map[string]face
	outlines map[string]string // The glyphs in use, by element ID.
	body     bytes.Buffer
	err      error
}

func newCanvas(colours palette, faces map[string]face) *canvas {
	return &canvas{palette: colours, faces: faces, outlines: make(map[string]string)}
}

func (c *canvas) svg(title string, height int) []byte {
	var out bytes.Buffer
	fmt.Fprintf(&out, "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"%d\" height=\"%d\" viewBox=\"0 0 %d %d\" role=\"img\">\n", width, height, width, height)
	fmt.Fprintf(&out, "<title>%s</title>\n", title)
	out.WriteString("<defs>\n")
	for _, id := range slices.Sorted(maps.Keys(c.outlines)) {
		fmt.Fprintf(&out, "<path id=\"%s\" d=\"%s\"/>\n", id, c.outlines[id])
	}
	out.WriteString("</defs>\n")
	out.Write(c.body.Bytes())
	out.WriteString("</svg>\n")
	return out.Bytes()
}

func (c *canvas) path(fill, d string) {
	fmt.Fprintf(&c.body, "<path fill=\"%s\" d=\"%s\"/>\n", fill, d)
}

func rect(x, y, w, h int) string {
	return fmt.Sprintf("M%d %dh%dv%dh-%dz", x, y, w, h, w)
}

// block draws a flat tile with a hairline border.
func (c *canvas) block(x, y, w, h int) {
	c.path(c.line, rect(x, y, w, h))
	c.path(c.surface, rect(x+1, y+1, w-2, h-2))
}

// arrow points down from y and stops just above y+length.
func (c *canvas) arrow(x, y, length int) {
	c.path(c.brand, fmt.Sprintf("M%d %dh2v%dh6l-7 8l-7-8h6z", x-1, y, length-10))
}

// text draws outlines, because GitHub loads no fonts for an image.
func (c *canvas) text(style textStyle, fill string, x, y int, text string) {
	glyphs, _ := c.shape(style, text)
	fmt.Fprintf(&c.body, "<g fill=\"%s\" transform=\"translate(%d %d) scale(%g -%[4]g)\">", fill, x, y, float64(style.size)/unitsPerEm)
	for _, glyph := range glyphs {
		id := fmt.Sprintf("%s-%d", style.face, glyph.char)
		c.outlines[id] = glyph.outline
		fmt.Fprintf(&c.body, "<use href=\"#%s\" x=\"%d\"/>", id, glyph.x)
	}
	c.body.WriteString("</g>\n")
}

func (c *canvas) textWidth(style textStyle, text string) int {
	_, units := c.shape(style, text)
	return units * style.size / unitsPerEm
}

func (c *canvas) shape(style textStyle, text string) ([]placedGlyph, int) {
	glyphs, units, err := c.faces[style.face].shape(text)
	c.fail(err)
	return glyphs, units
}

func (c *canvas) fail(err error) {
	if c.err == nil {
		c.err = err
	}
}

const cell = 6

// dissolvingBlock fills a block whose last columns dissolve like the logo's leg.
func (c *canvas) dissolvingBlock(y, w, h, fade int) {
	columns := w / cell
	var d strings.Builder
	for row := range h / cell {
		for column := 0; column < columns; column++ {
			start := column
			for column < columns && inked(column, row, columns, fade) {
				column++
			}
			if column > start {
				d.WriteString(rect(start*cell, y+row*cell, (column-start)*cell, cell))
			}
		}
	}
	c.path(c.brand, d.String())
}

// bayer is the ordered dither matrix the logo is drawn with.
var bayer = [4][4]int{{0, 8, 2, 10}, {12, 4, 14, 6}, {3, 11, 1, 9}, {15, 7, 13, 5}}

// inked reports whether a cell is filled when density falls evenly to nothing
// over the last fade columns.
func inked(column, row, columns, fade int) bool {
	return 32*(columns-column) > fade*(2*bayer[row%4][column%4]+1)
}
