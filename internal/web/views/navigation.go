package views

import "strings"

// navItem is one destination in the app. The sidebar, the command palette and
// the visibility rules all read the same table.
type navItem struct {
	Path        string
	Label       string
	Description string
	Icon        string
	Permission  string
	// PaletteOnly keeps an action out of the sidebar.
	PaletteOnly bool
}

// Key is the LayoutParams.Active value of the pages behind this item.
func (i navItem) Key() string {
	switch i.Path {
	case "/":
		return "dashboard"
	case "/notifications/history":
		return "notification-history"
	default:
		return strings.ReplaceAll(i.Path[1:], "/", "-")
	}
}

type navSection struct {
	Title string
	Items []navItem
}

var navigation = []navSection{
	{"", []navItem{
		{Path: "/", Label: "Dashboard", Description: "Overview of monitors and incidents", Icon: "layout-dashboard", Permission: "monitors.read"},
	}},
	{"Monitoring", []navItem{
		{Path: "/monitors", Label: "Monitors", Description: "All monitors and their status", Icon: "activity", Permission: "monitors.read"},
		{Path: "/monitors/new", Label: "New monitor", Description: "Create a new monitor", Icon: "plus", Permission: "monitors.create", PaletteOnly: true},
		{Path: "/groups", Label: "Groups", Description: "Monitor groups", Icon: "folder", Permission: "groups.read"},
		{Path: "/tags", Label: "Tags", Description: "Monitor tags", Icon: "tag", Permission: "tags.read"},
	}},
	{"Alerting", []navItem{
		{Path: "/incidents", Label: "Incidents", Description: "Incident history and active incidents", Icon: "siren", Permission: "incidents.read"},
		{Path: "/notifications", Label: "Notifications", Description: "Notification channels", Icon: "bell", Permission: "notifications.read"},
		{Path: "/notifications/history", Label: "Notification history", Description: "Sent notification log", Icon: "rotate-ccw-clock", Permission: "notification_history.read"},
		{Path: "/escalation-policies", Label: "Escalation policies", Description: "On-call escalation rules", Icon: "list-ordered", Permission: "escalation_policies.read"},
		{Path: "/on-call", Label: "On-call", Description: "On-call rotations", Icon: "phone-call", Permission: "on_call.read"},
	}},
	{"Operations", []navItem{
		{Path: "/sla", Label: "SLA report", Description: "Uptime and SLA reporting", Icon: "target", Permission: "sla.read"},
		{Path: "/maintenance", Label: "Maintenance", Description: "Scheduled maintenance windows", Icon: "wrench", Permission: "maintenance.read"},
		{Path: "/status-pages", Label: "Status pages", Description: "Public status pages", Icon: "panels-top-left", Permission: "status_pages.read"},
	}},
	{"System", []navItem{
		{Path: "/logs", Label: "Request logs", Description: "HTTP requests served by Asura", Icon: "list", Permission: "request_logs.read"},
		{Path: "/audit", Label: "Audit log", Description: "Who changed what", Icon: "scroll-text", Permission: "audit.read"},
		{Path: "/agents", Label: "Agents", Description: "Remote monitoring agents", Icon: "radio-tower", Permission: "agents.read"},
		{Path: "/proxies", Label: "Proxies", Description: "Outbound proxies", Icon: "waypoints", Permission: "proxies.read"},
		{Path: "/settings", Label: "Settings", Description: "Application settings", Icon: "settings", Permission: "settings.read"},
	}},
}

// landingOrder ranks the sign-in destinations by how useful they are to a key
// that cannot open the dashboard, which differs from the sidebar order.
var landingOrder = []string{"/", "/incidents", "/notifications", "/escalation-policies", "/maintenance", "/groups", "/tags", "/sla", "/status-pages", "/agents", "/proxies", "/on-call", "/notifications/history", "/logs", "/audit", "/settings"}

func navigationPermission(path string) string {
	for _, section := range navigation {
		for _, item := range section.Items {
			if item.Path == path {
				return item.Permission
			}
		}
	}
	return ""
}

func (p LayoutParams) CanVisit(path string) bool {
	return p.HasCapability(navigationPermission(path))
}

// sidebarItems returns the section's links this key may open.
func (p LayoutParams) sidebarItems(section navSection) []navItem {
	var visible []navItem
	for _, item := range section.Items {
		if !item.PaletteOnly && p.HasCapability(item.Permission) {
			visible = append(visible, item)
		}
	}
	return visible
}

// paletteItems returns every page and action in the table this key may open.
func (p LayoutParams) paletteItems() []navItem {
	var items []navItem
	for _, section := range navigation {
		for _, item := range section.Items {
			if p.HasCapability(item.Permission) {
				items = append(items, item)
			}
		}
	}
	items = append(items, navItem{Path: "/settings/appearance", Label: "Appearance", Description: "Theme, size and layout"})
	return items
}

// LandingPath returns the first readable page, or empty when no page is allowed.
func LandingPath(perms map[string]bool) string {
	return landingPath(func(permission string) bool { return perms[permission] })
}

func landingPath(can func(string) bool) string {
	for _, path := range landingOrder {
		if can(navigationPermission(path)) {
			return path
		}
	}
	return ""
}

func (p LayoutParams) homeLabel() string {
	path := landingPath(p.HasCapability)
	for _, section := range navigation {
		for _, item := range section.Items {
			if item.Path == path {
				return item.Label
			}
		}
	}
	return "sign-in"
}

func (p LayoutParams) HomePath() string {
	path := landingPath(p.HasCapability)
	if path == "" {
		path = "/login"
	}
	return p.BasePath + path
}
