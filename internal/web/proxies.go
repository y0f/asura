package web

import (
	"net/http"
	"slices"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) Proxies(w http.ResponseWriter, r *http.Request) {
	proxies, err := h.store.ListProxies(r.Context())
	if err != nil {
		h.failRead(w, r, err, "failed to load proxies")
		return
	}
	h.renderComponent(w, r, views.ProxyListPage(views.ProxyListParams{
		LayoutParams: h.newLayoutParams(w, r, "Proxies", "proxies"),
		Proxies:      proxies,
	}))
}

func (h *Handler) ProxyForm(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("id") == "" {
		h.renderProxyForm(w, r, &storage.Proxy{Protocol: "http", Port: 8080, Enabled: true}, false, views.Rejection{})
		return
	}
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	proxy, err := h.store.GetProxy(r.Context(), id)
	if err != nil {
		h.failRead(w, r, err, "failed to load proxy")
		return
	}
	// Never write the stored password into the page.
	passwordStored := proxy.AuthPass != ""
	proxy.AuthPass = ""
	h.renderProxyForm(w, r, proxy, passwordStored, views.Rejection{})
}

func (h *Handler) renderProxyForm(w http.ResponseWriter, r *http.Request, proxy *storage.Proxy, passwordStored bool, rejected views.Rejection) {
	title := "New proxy"
	if proxy.ID > 0 {
		title = "Edit proxy"
	}
	lp := h.newLayoutParams(w, r, title, "proxies")
	h.renderComponent(w, r, views.ProxyFormPage(views.ProxyFormParams{LayoutParams: lp, Proxy: proxy, PasswordStored: passwordStored, Rejection: rejected}))
}

func (h *Handler) ProxyCreate(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	submitted := parseProxyForm(r)
	if _, err := h.app.Proxies.Create(r.Context(), actor(r), proxyInput(submitted)); err != nil {
		h.rejectProxy(w, r, submitted, err)
		return
	}
	h.done(w, r, "Proxy created", "/proxies")
}

func (h *Handler) ProxyUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	if !h.parseForm(w, r) {
		return
	}
	submitted := parseProxyForm(r)
	submitted.ID = id
	input := proxyInput(submitted)
	input.ClearAuthPass = slices.Contains(r.Form["clear_secrets"], "password")
	if _, err := h.app.Proxies.Update(r.Context(), actor(r), id, input); err != nil {
		h.rejectProxy(w, r, submitted, err)
		return
	}
	h.done(w, r, "Proxy updated", "/proxies")
}

func (h *Handler) ProxyDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.Proxies.Delete, "Proxy deleted", "/proxies")
}

// rejectProxy shows an invalid submission again, so that it can be corrected.
func (h *Handler) rejectProxy(w http.ResponseWriter, r *http.Request, submitted *storage.Proxy, err error) {
	failure := app.AsError(err)
	if failure.Kind != app.Invalid {
		h.fail(w, r, failure)
		return
	}
	passwordStored := false
	if submitted.ID > 0 && actor(r).Can("proxies.read") {
		if current, err := h.store.GetProxy(r.Context(), submitted.ID); err == nil {
			passwordStored = current.AuthPass != ""
		}
	}
	var blanked []string
	if submitted.AuthPass != "" {
		blanked = []string{"password"}
	}
	submitted.Host = redact.SubmittedURL(submitted.Host)
	rejected := rejection(err).Reenter(blanked)
	rejected.Removals = r.Form["clear_secrets"]
	h.renderProxyForm(w, r, submitted, passwordStored, rejected)
}

func proxyInput(p *storage.Proxy) app.ProxyInput {
	return app.ProxyInput{Name: &p.Name, Protocol: &p.Protocol, Host: &p.Host, Port: &p.Port, AuthUser: &p.AuthUser, AuthPass: &p.AuthPass, Enabled: &p.Enabled}
}

func parseProxyForm(r *http.Request) *storage.Proxy {
	return &storage.Proxy{
		Name:     r.FormValue("name"),
		Protocol: r.FormValue("protocol"),
		Host:     r.FormValue("host"),
		Port:     formInt(r, "port"),
		AuthUser: r.FormValue("auth_user"),
		AuthPass: r.FormValue("auth_pass"),
		Enabled:  formOn(r, "enabled"),
	}
}
