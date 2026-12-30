package views

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

type StatusPageFormParams struct {
	LayoutParams
	// StatusPage is a saved page or a rejected submission, or nil for a new one.
	StatusPage        *storage.StatusPage
	Monitors          []*storage.Monitor
	Assigned          map[int64]bool
	AssignedData      map[int64]storage.StatusPageMonitor
	CanManageMonitors bool
	Rejection         Rejection
	HasAnalytics      bool // the saved page has an analytics script
	Subscribers       []*storage.StatusPageSubscriber
	TakesSubscribers  bool // the saved page accepts subscriptions
}

// showsSubscribers leaves the section out where nobody can subscribe or has.
func (p StatusPageFormParams) showsSubscribers() bool {
	return p.editing() && p.Can("subscribers.read") && (p.TakesSubscribers || len(p.Subscribers) > 0)
}

func (p StatusPageFormParams) editing() bool {
	return p.StatusPage != nil && p.StatusPage.ID > 0
}

// page is the page being edited, or the defaults for a new one.
func (p StatusPageFormParams) page() *storage.StatusPage {
	if p.StatusPage != nil {
		return p.StatusPage
	}
	return &storage.StatusPage{Slug: "status", ShowIncidents: true}
}

func (p StatusPageFormParams) action() string {
	if p.editing() {
		return fmt.Sprintf("%s/status-pages/%d", p.BasePath, p.StatusPage.ID)
	}
	return p.BasePath + "/status-pages"
}

func (p StatusPageFormParams) header() PageHeaderParams {
	h := PageHeaderParams{Title: "New status page", BackHref: p.BasePath + "/status-pages", BackLabel: "Status pages"}
	if p.editing() {
		h.Title, h.Subtitle = "Edit status page", p.StatusPage.Title
	}
	return h
}

func (p StatusPageFormParams) submitLabel() string {
	if p.editing() {
		return "Save changes"
	}
	return "Create status page"
}

// statusMonitor is a monitor the page may show, read by statusMonitors in
// web/static/forms.js.
type statusMonitor struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Group string `json:"group"`
	Shown bool   `json:"shown"`
	sort  int
}

// monitorChoices lists the shown monitors in display order, then the rest by
// name.
func (p StatusPageFormParams) monitorChoices() string {
	choices := make([]statusMonitor, len(p.Monitors))
	for i, m := range p.Monitors {
		assigned := p.AssignedData[m.ID]
		choices[i] = statusMonitor{
			ID: m.ID, Name: m.Name, Type: TypeLabel(m.Type),
			Group: assigned.GroupName, Shown: p.Assigned[m.ID], sort: assigned.SortOrder,
		}
	}
	slices.SortStableFunc(choices, func(a, b statusMonitor) int {
		switch {
		case a.Shown && b.Shown:
			return cmp.Or(cmp.Compare(a.sort, b.sort), cmp.Compare(a.ID, b.ID))
		case a.Shown:
			return -1
		case b.Shown:
			return 1
		default:
			return 0
		}
	})
	return ToJSON(choices)
}

// subscriberRow is read by subscriberList in web/static/forms.js.
type subscriberRow struct {
	ID    int64     `json:"id"`
	Name  string    `json:"name"`
	Since time.Time `json:"since"`
}

// subscriberRows names a webhook by its number, because its URL can hold a
// credential.
func (p StatusPageFormParams) subscriberRows() string {
	rows := make([]subscriberRow, len(p.Subscribers))
	for i, s := range p.Subscribers {
		rows[i] = subscriberRow{ID: s.ID, Name: s.Email, Since: s.CreatedAt}
		if s.Type == "webhook" {
			rows[i].Name = fmt.Sprintf("Webhook %d", s.ID)
		}
	}
	return ToJSON(rows)
}
