package main

import (
	"fmt"
	"strings"

	"github.com/y0f/asura/v4/internal/validate"
	"github.com/y0f/asura/v4/internal/web/views"
)

type picture struct {
	name, title string
	height      int
	draw        func(*canvas)
}

var pictures = []picture{
	{"how-it-works", "How Asura works", 3*stepPitch + stepHeight, drawHowItWorks},
	{"check-types", "Check types", len(checkGroups) * groupPitch, drawCheckTypes},
	{"benchmark", "1,000+ monitors on a $5/month VPS", squareRows * squarePitch, drawBenchmark},
}

// drawAll returns every picture in every theme by file name.
func drawAll() (map[string][]byte, error) {
	faces, err := loadFaces()
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte)
	for _, p := range pictures {
		for suffix, colours := range themes {
			c := newCanvas(colours, faces)
			p.draw(c)
			if c.err != nil {
				return nil, fmt.Errorf("draw %s: %w", p.name, c.err)
			}
			files[p.name+suffix+".svg"] = c.svg(p.title, p.height)
		}
	}
	return files, nil
}

var (
	titleStyle  = textStyle{"strong", 28}
	detailStyle = textStyle{"regular", 23}
	labelStyle  = textStyle{"strong", 22}
	nameStyle   = textStyle{"regular", 22}
	figureStyle = textStyle{"strong", 56}
	unitStyle   = textStyle{"regular", 27}
)

const (
	stepHeight = 84
	stepPitch  = 118
	stepWidth  = 402
)

func drawHowItWorks(c *canvas) {
	const right = width - stepWidth
	const readersHeight = stepPitch + stepHeight

	channels, err := countChannels()
	c.fail(err)

	c.block(0, 0, stepWidth, stepHeight)
	c.step(0, 0, "Checks", fmt.Sprintf("%d types, from HTTP to heartbeats", len(validate.ValidMonitorTypes)))
	c.block(right, 0, stepWidth, stepHeight)
	c.step(right, 0, "Remote agents", "Checks from other locations")

	c.dissolvingBlock(stepPitch, width, stepHeight, 36)
	c.text(titleStyle, c.onBrand, 24, stepPitch+37, "Results")
	c.text(detailStyle, c.onBrand, 24, stepPitch+66, "Saved in SQLite or PostgreSQL")

	c.block(0, 2*stepPitch, stepWidth, stepHeight)
	c.step(0, 2*stepPitch, "Incident", "Opens when checks keep failing")
	c.block(0, 3*stepPitch, stepWidth, stepHeight)
	c.step(0, 3*stepPitch, "Alerts", fmt.Sprintf("%d channels, reminders, escalation", channels))

	// Status pages and the dashboard both read the results. They share a block
	// so that neither looks like a step after the other.
	c.block(right, 2*stepPitch, stepWidth, readersHeight)
	c.path(c.line, rect(right, 2*stepPitch+readersHeight/2, stepWidth, 1))
	c.step(right, 2*stepPitch, "Status pages", "Current status and past incidents")
	c.step(right, 3*stepPitch, "Dashboard and API", "Behind sign-in or an API key")

	for row := range 3 {
		c.arrow(36, row*stepPitch+stepHeight, stepPitch-stepHeight)
	}
	for row := range 2 {
		c.arrow(right+36, row*stepPitch+stepHeight, stepPitch-stepHeight)
	}
}

func (c *canvas) step(x, y int, title, detail string) {
	c.text(titleStyle, c.ink, x+24, y+37, title)
	c.text(detailStyle, c.muted, x+24, y+66, detail)
}

const (
	groupPitch = 48
	nameHeight = 36
)

func drawCheckTypes(c *canvas) {
	const labelsWidth, fade, gap = 252, 12, 10

	c.fail(validateGroups(checkGroups, validate.ValidMonitorTypes))

	c.dissolvingBlock(0, labelsWidth, len(checkGroups)*groupPitch, fade)
	for row, group := range checkGroups {
		y := row * groupPitch
		c.text(labelStyle, c.onBrand, 24, y+32, group.name)
		x := labelsWidth + 18
		for _, kind := range group.types {
			name := views.TypeLabel(kind)
			w := c.textWidth(nameStyle, name) + 28
			c.block(x, y+(groupPitch-nameHeight)/2, w, nameHeight)
			c.text(nameStyle, c.ink, x+14, y+32, name)
			x += w + gap
		}
		if x-gap > width {
			c.fail(fmt.Errorf("group %q is too wide", group.name))
		}
	}
}

const (
	squarePitch   = 9
	squareRows    = 20
	squareColumns = 64
	squareFade    = 16 // Leaves exactly 1,000 squares in the full columns.
)

// drawBenchmark draws 1,000 squares, then a few that dissolve for the plus sign.
func drawBenchmark(c *canvas) {
	const (
		square = 6
		left   = width - squareColumns*squarePitch
	)
	c.text(figureStyle, c.ink, 0, 42, "1,000+")
	c.text(unitStyle, c.ink, 0, 87, "monitors on a")
	c.text(unitStyle, c.ink, 0, 120, "$5/month VPS")
	c.text(detailStyle, c.muted, 0, 172, "One square each")

	var d strings.Builder
	for column := range squareColumns {
		for row := range squareRows {
			if inked(column, row, squareColumns, squareFade) {
				d.WriteString(rect(left+column*squarePitch, row*squarePitch, square, square))
			}
		}
	}
	c.path(c.brand, d.String())
}
