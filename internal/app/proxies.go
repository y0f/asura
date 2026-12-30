package app

import (
	"context"

	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
)

const (
	proxyEntity  = "proxy"
	proxyMissing = "proxy not found"
)

// Moving a proxy sends the credentials of its monitors to another server, like
// choosing another proxy for each of them.
var errProxyCredentials = InvalidInput("only a super administrator can change the protocol or address of this proxy, because monitors with saved credentials or a hidden URL path use it")

type Proxies struct{ *core }

func (s *Proxies) Create(ctx context.Context, actor Actor, in ProxyInput) (*storage.Proxy, error) {
	proxy, err := in.apply(nil, false)
	if err != nil {
		return nil, inputError(err)
	}
	if err := s.Store.CreateProxy(ctx, proxy); err != nil {
		return nil, StoreError(err, proxyMissing, "failed to create proxy")
	}
	s.audit.record(ctx, actor, "create", proxyEntity, proxy.ID, "")
	return proxy, nil
}

func (s *Proxies) Update(ctx context.Context, actor Actor, id int64, in ProxyInput) (*storage.Proxy, error) {
	var mayMove storage.ProxyMove
	if !actor.SuperAdmin() {
		mayMove = func(m *storage.Monitor) error {
			if redact.HoldsCredentials(m) {
				return errProxyCredentials
			}
			return nil
		}
	}
	proxy, err := s.Store.UpdateProxyWith(ctx, id, mayMove, func(current *storage.Proxy) (*storage.Proxy, error) {
		next, err := in.apply(current, actor.SuperAdmin())
		return next, inputError(err)
	}, actor.MonitorAccess("monitors.update", "monitors.assign")...)
	if err != nil {
		return nil, StoreError(err, proxyMissing, "failed to update proxy")
	}
	s.audit.record(ctx, actor, "update", proxyEntity, proxy.ID, "")
	s.reloadMonitors()
	return proxy, nil
}

func (s *Proxies) Delete(ctx context.Context, actor Actor, id int64) error {
	if err := s.Store.DeleteProxy(ctx, id); err != nil {
		return StoreError(err, proxyMissing, "failed to delete proxy")
	}
	s.audit.record(ctx, actor, "delete", proxyEntity, id, "")
	return nil
}
