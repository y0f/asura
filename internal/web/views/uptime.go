package views

import (
	"slices"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

// Uptime counts the checks of a period.
type Uptime struct {
	Checks, Up, Failed int64
}

// SumUptime adds up the checks of days.
func SumUptime(days []*storage.DailyUptime) Uptime {
	var sum Uptime
	for _, day := range days {
		sum.Checks += day.TotalChecks
		sum.Up += day.UpChecks
		sum.Failed += day.DownChecks
	}
	return sum
}

func (u Uptime) degraded() int64 { return u.Checks - u.Up - u.Failed }

// percent is a dash without checks, which is neither up nor down.
func (u Uptime) percent() string {
	if u.Checks == 0 {
		return "—"
	}
	return UptimeFmt(100 * float64(u.Up) / float64(u.Checks))
}

// problems says what kept a period below 100%.
func (u Uptime) problems() string {
	return formatInt(u.Failed) + " failed, " + formatInt(u.degraded()) + " degraded"
}

type dayUptime struct {
	Day time.Time
	Uptime
}

type monthUptime struct {
	Month time.Time
	Uptime
	Lowest dayUptime
}

// dailyUptimes returns a row for each day from the last one in days back to the
// first, which includes days without checks.
func dailyUptimes(days []*storage.DailyUptime) []dayUptime {
	var rows []dayUptime
	for _, day := range slices.Backward(days) {
		date, err := time.Parse(time.DateOnly, day.Date)
		if err != nil {
			continue
		}
		if len(rows) > 0 {
			for missing := rows[len(rows)-1].Day.AddDate(0, 0, -1); missing.After(date); missing = missing.AddDate(0, 0, -1) {
				rows = append(rows, dayUptime{Day: missing})
			}
		}
		rows = append(rows, dayUptime{date, SumUptime([]*storage.DailyUptime{day})})
	}
	return rows
}

// monthlyUptimes sums up days, newest first, by month. The lowest day of a month
// is the latest of those with the lowest uptime.
func monthlyUptimes(days []dayUptime) []monthUptime {
	var months []monthUptime
	for _, day := range days {
		if day.Checks == 0 {
			continue
		}
		first := day.Day.AddDate(0, 0, 1-day.Day.Day())
		if len(months) == 0 || !months[len(months)-1].Month.Equal(first) {
			months = append(months, monthUptime{Month: first, Lowest: day})
		}
		month := &months[len(months)-1]
		month.Checks += day.Checks
		month.Up += day.Up
		month.Failed += day.Failed
		// The same as comparing the two ratios.
		if day.Up*month.Lowest.Checks < month.Lowest.Up*day.Checks {
			month.Lowest = day
		}
	}
	return months
}

// label is the month, with its year unless it is the one of the latest month.
func (m monthUptime) label(latest time.Time) string {
	if m.Month.Year() == latest.Year() {
		return m.Month.Format("Jan")
	}
	return m.Month.Format("Jan 2006")
}
