package app

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

// legacyData is the legacy v1 format, retained only for importing old files.
type legacyData struct {
	Version              int                            `json:"version"`
	ExportedAt           time.Time                      `json:"exported_at"`
	Monitors             []legacyMonitor                `json:"monitors"`
	NotificationChannels []*storage.NotificationChannel `json:"notification_channels"`
	MonitorGroups        []*storage.MonitorGroup        `json:"monitor_groups"`
	MaintenanceWindows   []*storage.MaintenanceWindow   `json:"maintenance_windows"`
	Proxies              []legacyProxy                  `json:"proxies"`
	StatusPages          []legacyStatusPage             `json:"status_pages"`
}

type legacyMonitor struct {
	Name                     string             `json:"name"`
	Description              string             `json:"description,omitempty"`
	Type                     string             `json:"type"`
	Target                   string             `json:"target"`
	Interval                 int                `json:"interval"`
	Timeout                  int                `json:"timeout"`
	Enabled                  bool               `json:"enabled"`
	Tags                     []legacyMonitorTag `json:"tags,omitempty"`
	Settings                 json.RawMessage    `json:"settings,omitempty"`
	Assertions               json.RawMessage    `json:"assertions,omitempty"`
	TrackChanges             bool               `json:"track_changes,omitempty"`
	FailureThreshold         int                `json:"failure_threshold"`
	SuccessThreshold         int                `json:"success_threshold"`
	UpsideDown               bool               `json:"upside_down,omitempty"`
	ResendInterval           int                `json:"resend_interval,omitempty"`
	SLATarget                float64            `json:"sla_target,omitempty"`
	GroupName                string             `json:"group_name,omitempty"`
	ProxyName                string             `json:"proxy_name,omitempty"`
	NotificationChannelNames []string           `json:"notification_channel_names,omitempty"`
	AgentEnabled             bool               `json:"agent_enabled,omitempty"`
	// Legacy files used an empty list for implicit delegation. Importing into
	// v2 preserves an empty assignment; it never grants jobs to all agents.
	AgentNames []string `json:"agent_names,omitempty"`
}

type legacyMonitorTag struct {
	TagName string `json:"tag_name"`
	Color   string `json:"color,omitempty"`
	Value   string `json:"value,omitempty"`
}

type legacyProxy struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	AuthUser string `json:"auth_user,omitempty"`
	AuthPass string `json:"auth_pass,omitempty"`
	Enabled  bool   `json:"enabled"`
}

type legacyStatusPage struct {
	Slug          string                `json:"slug"`
	Title         string                `json:"title"`
	Description   string                `json:"description,omitempty"`
	CustomCSS     string                `json:"custom_css,omitempty"`
	ShowIncidents bool                  `json:"show_incidents"`
	Enabled       bool                  `json:"enabled"`
	APIEnabled    bool                  `json:"api_enabled"`
	SortOrder     int                   `json:"sort_order"`
	Monitors      []legacyStatusPageMon `json:"monitors,omitempty"`
}

type legacyStatusPageMon struct {
	MonitorName string `json:"monitor_name"`
	SortOrder   int    `json:"sort_order"`
	GroupName   string `json:"group_name,omitempty"`
}

// v1 used names for most relationships and omitted monitor IDs entirely. Give
// it file-local identities once, rejecting ambiguity instead of guessing.
func legacyConfigurationSnapshot(file *legacyData) (*storage.ConfigurationSnapshot, error) {
	c := &storage.ConfigurationSnapshot{HeartbeatGrace: make(map[int64]int)}
	groups, proxies, channels, monitors, tags, agents := map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}
	addName := func(index map[string]int64, name, kind string) (int64, error) {
		if _, exists := index[name]; exists {
			return 0, fmt.Errorf("v1 contains ambiguous %s names; export the configuration again from the source instead", kind)
		}
		id := int64(len(index) + 1)
		index[name] = id
		return id, nil
	}
	lookup := func(index map[string]int64, name, kind string) (int64, error) {
		id, ok := index[name]
		if !ok {
			return 0, fmt.Errorf("v1 references an unknown %s name", kind)
		}
		return id, nil
	}
	for _, g := range file.MonitorGroups {
		if g == nil {
			return nil, fmt.Errorf("v1 group must not be null")
		}
		id, err := addName(groups, g.Name, "group")
		if err != nil {
			return nil, err
		}
		c.Groups = append(c.Groups, &storage.MonitorGroup{ID: id, Name: g.Name, SortOrder: g.SortOrder})
	}
	for _, p := range file.Proxies {
		id, err := addName(proxies, p.Name, "proxy")
		if err != nil {
			return nil, err
		}
		c.Proxies = append(c.Proxies, &storage.Proxy{ID: id, Name: p.Name, Protocol: p.Protocol, Host: p.Host, Port: p.Port, AuthUser: p.AuthUser, AuthPass: p.AuthPass, Enabled: p.Enabled})
	}
	for _, ch := range file.NotificationChannels {
		if ch == nil {
			return nil, fmt.Errorf("v1 notification channel must not be null")
		}
		id, err := addName(channels, ch.Name, "notification channel")
		if err != nil {
			return nil, err
		}
		c.Channels = append(c.Channels, &storage.NotificationChannel{ID: id, Name: ch.Name, Type: ch.Type, Enabled: ch.Enabled, Settings: ch.Settings, Events: ch.Events, MinSeverity: ch.MinSeverity})
	}
	for _, m := range file.Monitors {
		id, err := addName(monitors, m.Name, "monitor")
		if err != nil {
			return nil, err
		}
		out := &storage.Monitor{ID: id, Name: m.Name, Description: m.Description, Type: m.Type, Target: m.Target, Interval: m.Interval, Timeout: m.Timeout, Enabled: m.Enabled, Settings: m.Settings, Assertions: m.Assertions, TrackChanges: m.TrackChanges, FailureThreshold: m.FailureThreshold, SuccessThreshold: m.SuccessThreshold, UpsideDown: m.UpsideDown, ResendInterval: m.ResendInterval, SLATarget: m.SLATarget, AgentEnabled: m.AgentEnabled}
		if m.GroupName != "" {
			id, err := lookup(groups, m.GroupName, "group")
			if err != nil {
				return nil, err
			}
			out.GroupID = &id
		}
		if m.ProxyName != "" {
			id, err := lookup(proxies, m.ProxyName, "proxy")
			if err != nil {
				return nil, err
			}
			out.ProxyID = &id
		}
		for _, name := range m.NotificationChannelNames {
			id, err := lookup(channels, name, "notification channel")
			if err != nil {
				return nil, err
			}
			out.NotificationChannelIDs = append(out.NotificationChannelIDs, id)
		}
		for _, name := range m.AgentNames {
			id, exists := agents[name]
			if !exists {
				id = int64(len(agents) + 1)
				agents[name] = id
				c.Agents = append(c.Agents, storage.ConfigurationAgent{ID: id, Name: name})
			}
			out.AgentIDs = append(out.AgentIDs, id)
		}
		for _, tag := range m.Tags {
			id, exists := tags[tag.TagName]
			color := tag.Color
			if color == "" {
				color = "#808080"
			}
			if !exists {
				id = int64(len(tags) + 1)
				tags[tag.TagName] = id
				c.Tags = append(c.Tags, &storage.Tag{ID: id, Name: tag.TagName, Color: color})
			} else if c.Tags[id-1].Color != color {
				return nil, fmt.Errorf("v1 contains conflicting tag definitions")
			}
			out.MonitorTags = append(out.MonitorTags, storage.MonitorTag{TagID: id, Value: tag.Value})
		}
		if m.Type == "heartbeat" {
			grace, err := storage.HeartbeatGrace(m.Settings)
			if err != nil {
				return nil, fmt.Errorf("v1 heartbeat settings are invalid: %w", err)
			}
			c.HeartbeatGrace[id] = grace
		}
		c.Monitors = append(c.Monitors, out)
	}
	for i, mw := range file.MaintenanceWindows {
		if mw == nil {
			return nil, fmt.Errorf("v1 maintenance window must not be null")
		}
		if len(mw.MonitorIDs) != 0 {
			return nil, fmt.Errorf("v1 maintenance monitor IDs cannot be mapped safely because version 1 files omit monitor identities; export the configuration again from the source or restore the full database backup")
		}
		c.Maintenance = append(c.Maintenance, &storage.MaintenanceWindow{ID: int64(i + 1), Name: mw.Name, StartTime: mw.StartTime, EndTime: mw.EndTime, Recurring: mw.Recurring, CronExpr: mw.CronExpr, TimeZone: mw.TimeZone, Active: mw.Active, ShowOnStatusPages: mw.ShowOnStatusPages})
	}
	for i, p := range file.StatusPages {
		id := int64(i + 1)
		c.StatusPages = append(c.StatusPages, &storage.StatusPage{ID: id, Slug: p.Slug, Title: p.Title, Description: p.Description, CustomCSS: p.CustomCSS, ShowIncidents: p.ShowIncidents, Enabled: p.Enabled, APIEnabled: p.APIEnabled, SortOrder: p.SortOrder})
		for _, relation := range p.Monitors {
			monitorID, err := lookup(monitors, relation.MonitorName, "status page monitor")
			if err != nil {
				return nil, err
			}
			c.StatusPageMonitors = append(c.StatusPageMonitors, storage.StatusPageMonitor{PageID: id, MonitorID: monitorID, SortOrder: relation.SortOrder, GroupName: relation.GroupName})
		}
	}
	return c, nil
}
