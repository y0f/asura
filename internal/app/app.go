// Package app owns every operation that changes Asura's state on behalf of a
// user. The JSON API and the web UI decode their own input, call a service and
// render its result, so validation, authorization, auditing and side effects
// cannot differ between them.
package app

import (
	"log/slog"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/monitor"
	"github.com/y0f/asura/v4/internal/notifier"
	"github.com/y0f/asura/v4/internal/storage"
)

// Deps are the collaborators of the services. Pipeline, Notifier,
// SubscriberNotifier and OnStatusPageChange are optional.
type Deps struct {
	Config             *config.Config
	Store              storage.Store
	Pipeline           *monitor.Pipeline
	Notifier           *notifier.Dispatcher
	SubscriberNotifier *notifier.SubscriberNotifier
	Logger             *slog.Logger
	// OnStatusPageChange runs after status pages were added, changed or removed.
	OnStatusPageChange func()
}

// App groups the services, one per resource.
type App struct {
	Audit         *Auditor
	Monitors      *Monitors
	Groups        *Groups
	Tags          *Tags
	Maintenance   *Maintenance
	StatusPages   *StatusPages
	Subscribers   *Subscribers
	Proxies       *Proxies
	Notifications *Notifications
	Escalations   *Escalations
	OnCall        *OnCall
	Agents        *Agents
	Incidents     *Incidents
	Configuration *Configuration
	Database      *Database
}

func New(deps Deps) *App {
	auditor := &Auditor{store: deps.Store, logger: deps.Logger}
	c := &core{Deps: deps, audit: auditor}
	return &App{
		Audit:         auditor,
		Monitors:      &Monitors{c},
		Groups:        &Groups{c},
		Tags:          &Tags{c},
		Maintenance:   &Maintenance{c},
		StatusPages:   &StatusPages{c},
		Subscribers:   &Subscribers{c},
		Proxies:       &Proxies{c},
		Notifications: &Notifications{c},
		Escalations:   &Escalations{c},
		OnCall:        &OnCall{c},
		Agents:        &Agents{c},
		Incidents:     &Incidents{c},
		Configuration: &Configuration{c},
		Database:      &Database{c},
	}
}

// followUpTimeout bounds the audit entry that follows a saved change. It has its
// own deadline because the change stands even if the client disconnected.
const followUpTimeout = 5 * time.Second

type core struct {
	Deps
	audit *Auditor
}

func (c *core) reloadMonitors() {
	if c.Pipeline != nil {
		c.Pipeline.ReloadMonitors()
	}
}

func (c *core) statusPagesChanged() {
	if c.OnStatusPageChange != nil {
		c.OnStatusPageChange()
	}
}
