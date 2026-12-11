package web

import (
	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/storage"
)

func (h *Handler) useStore(store storage.Store) {
	h.useServices(app.Deps{Store: store})
}

// useServices replaces the handler's store and the services behind it.
func (h *Handler) useServices(deps app.Deps) {
	deps.Config, deps.Logger = h.cfg, h.logger
	h.store, h.app = deps.Store, app.New(deps)
}
