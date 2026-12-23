package views

import (
	"fmt"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

// responseLine draws the hourly response times of the last 24 hours, from zero
// and on a scale of its own. It breaks where no check was answered.
type responseLine struct {
	Path      string
	X, Y      float64 // where the line ends
	Low, High int64
}

const responseLineWidth, responseLineHeight = 128, 20

func newResponseLine(hours []*storage.MonitorHour, now time.Time) (line responseLine, ok bool) {
	var answered []*storage.MonitorHour
	for _, hour := range hours {
		if hour.ResponseTime != nil {
			answered = append(answered, hour)
		}
	}
	if len(answered) == 0 {
		return line, false
	}
	line.Low, line.High = *answered[0].ResponseTime, *answered[0].ResponseTime
	for _, hour := range answered {
		line.Low, line.High = min(line.Low, *hour.ResponseTime), max(line.High, *hour.ResponseTime)
	}

	// The margins leave room for the mark at the end of the line.
	const step, margin = (responseLineWidth - 8) / 24.0, 3
	first := now.Truncate(time.Hour).Add(-24 * time.Hour)
	scale := (responseLineHeight - 2*margin) / (1.25 * float64(max(line.High, 1)))
	var path strings.Builder
	var previous time.Time
	for _, hour := range answered {
		line.X = 1 + step*hour.Hour.Sub(first).Hours()
		line.Y = responseLineHeight - margin - float64(*hour.ResponseTime)*scale
		if hour.Hour.Sub(previous) == time.Hour {
			fmt.Fprintf(&path, "L%.1f %.1f", line.X, line.Y)
		} else {
			// A segment without length shows an hour that has no neighbours.
			fmt.Fprintf(&path, "M%.1f %.1fh0", line.X, line.Y)
		}
		previous = hour.Hour
	}
	line.Path = path.String()
	return line, true
}
