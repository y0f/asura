package api

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
)

func (h *Handler) ListProxies(w http.ResponseWriter, r *http.Request) {
	proxies, err := h.store.ListProxies(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list proxies"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, listing(proxies))
}

func (h *Handler) GetProxy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	proxy, err := h.store.GetProxy(r.Context(), id)
	if err != nil {
		h.fail(w, r, app.StoreError(err, "proxy not found", "failed to get proxy"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, proxy)
}

func (h *Handler) CreateProxy(w http.ResponseWriter, r *http.Request) {
	var input app.ProxyInput
	if !h.decode(w, r, &input) {
		return
	}
	proxy, err := h.app.Proxies.Create(r.Context(), actor(r), input)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusCreated, actor(r).Can("proxies.read"), proxy.ID, proxy)
}

func (h *Handler) UpdateProxy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var input app.ProxyInput
	if !h.decode(w, r, &input) {
		return
	}
	proxy, err := h.app.Proxies.Update(r.Context(), actor(r), id, input)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusOK, actor(r).Can("proxies.read"), proxy.ID, proxy)
}

func (h *Handler) DeleteProxy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.Proxies.Delete(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "deleted")
}
