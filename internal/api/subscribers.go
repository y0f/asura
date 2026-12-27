package api

import (
	"context"
	"html/template"
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

// ListSubscribers requires the explicit subscribers.read scope, because
// addresses and webhook URLs are not ordinary status-page metadata.
func (h *Handler) ListSubscribers(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if _, err := h.store.GetStatusPage(r.Context(), id); err != nil {
		h.fail(w, r, app.StoreError(err, statusPageMissing, "failed to load status page"))
		return
	}
	count, err := h.store.CountSubscribersByPage(r.Context(), id)
	if err != nil {
		h.fail(w, r, app.StoreError(err, statusPageMissing, "failed to count subscribers"))
		return
	}
	subscribers, err := h.store.ListConfirmedSubscribers(r.Context(), id)
	if err != nil {
		h.fail(w, r, app.StoreError(err, statusPageMissing, "failed to list subscribers"))
		return
	}
	for i, subscriber := range subscribers {
		response := *subscriber
		// Webhook URLs can contain bearer credentials in their path or query.
		response.WebhookURL = ""
		subscribers[i] = &response
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"count": count, "data": nonNil(subscribers)})
}

func (h *Handler) DeleteSubscriber(w http.ResponseWriter, r *http.Request) {
	pageID, ok := pathID(w, r)
	if !ok {
		return
	}
	id, err := httputil.ParsePathID(r, "subId")
	if err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.app.Subscribers.Delete(r.Context(), actor(r), pageID, id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "deleted")
}

// ConfirmSubscription serves the confirmation link from subscriber emails
// ({slug}/confirm?token=...) when the web UI, which normally serves it, is off.
func (h *Handler) ConfirmSubscription(w http.ResponseWriter, r *http.Request, pageID int64) {
	h.subscriberLink(w, r, pageID, "Confirm subscription", h.app.Subscribers.Confirm, "confirmed")
}

// Unsubscribe serves the unsubscribe link from subscriber emails
// ({slug}/unsubscribe?token=...) when the web UI is off.
func (h *Handler) Unsubscribe(w http.ResponseWriter, r *http.Request, pageID int64) {
	h.subscriberLink(w, r, pageID, "Unsubscribe", h.app.Subscribers.Unsubscribe, "unsubscribed")
}

// subscriberLink asks before it acts, because mail scanners open every link.
func (h *Handler) subscriberLink(w http.ResponseWriter, r *http.Request, pageID int64, action string, act func(context.Context, int64, string) error, done string) {
	ctx, token := r.Context(), r.URL.Query().Get("token")
	if r.Method == http.MethodPost {
		if err := act(ctx, pageID, token); err != nil {
			h.fail(w, r, err)
			return
		}
		writeStatus(w, done)
		return
	}
	err := h.app.Subscribers.CheckLink(ctx, pageID, token)
	invalid := err != nil && app.AsError(err).Kind == app.NotFound
	if err != nil && !invalid {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if invalid {
		w.WriteHeader(http.StatusNotFound)
	}
	if err := linkPage.Execute(w, map[string]any{"Action": action, "Invalid": invalid}); err != nil {
		h.logger.Error("render subscriber link", "error", err)
	}
}

// linkPage has no styles or scripts, because no other file is served with the
// web interface off.
var linkPage = template.Must(template.New("link").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{.Action}}</title>
</head>
<body>
<h1>{{.Action}}</h1>
{{if .Invalid}}<p>This link is invalid or already used.</p>{{else}}<form method="post"><button>{{.Action}}</button></form>{{end}}
</body>
</html>
`))

func (h *Handler) SubscribeAPI(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.Subscriptions.Enabled {
		httputil.WriteError(w, http.StatusServiceUnavailable, "subscriptions are disabled")
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	page, err := h.store.GetStatusPage(r.Context(), id)
	if err == nil && (!page.Enabled || !page.APIEnabled) {
		err = &app.Error{Kind: app.NotFound, Message: statusPageMissing}
	}
	if err != nil {
		h.fail(w, r, app.StoreError(err, statusPageMissing, "failed to load status page"))
		return
	}
	if !h.requireStatusPageAuth(w, r, page) {
		return
	}
	if page.PasswordHash != "" && r.Header.Get(statusPagePasswordHeader) == "" && h.fromOtherOrigin(r) {
		httputil.WriteError(w, http.StatusForbidden, "cross-origin requests must send the page password")
		return
	}
	if !page.ShowIncidents {
		httputil.WriteError(w, http.StatusServiceUnavailable, "this status page does not take subscriptions")
		return
	}
	// Subscribing is unauthenticated and can send email, so it shares the
	// login attempt budget like the web form does.
	ip := httputil.ExtractIP(r, h.cfg.TrustedNets())
	if !h.loginRL.Allow(ip) {
		h.loginRL.RetryAfter(w, ip)
		httputil.WriteError(w, http.StatusTooManyRequests, "too many requests")
		return
	}
	var input app.SubscriptionInput
	if !h.decode(w, r, &input) {
		return
	}
	if _, err := h.app.Subscribers.Subscribe(r.Context(), page, storage.PublicStatusPageAPISubscription, input); err != nil {
		h.fail(w, r, err)
		return
	}
	status := "subscribed"
	if input.Type == "email" {
		status = "confirmation email queued"
	}
	httputil.WriteJSON(w, http.StatusCreated, map[string]string{"status": status})
}

// fromOtherOrigin reports whether a browser sent r from a page of another
// origin, where the visitor's cookie proves nothing about the sender.
func (h *Handler) fromOtherOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "" && r.Header.Get("Origin") == "" {
		return false // not a browser, or one that did not say
	}
	return !httputil.SameOrigin(r, h.cfg.Server.ExternalURL, h.cfg.TrustedNets())
}
