package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

const (
	noticeSubscribed = "subscribed"
	noticePending    = "confirm"
)

// subscriptionNotices are the texts behind a public page's ?msg= codes. A link
// can select one, but cannot make the page say anything else.
var subscriptionNotices = map[string]string{
	noticeSubscribed: "Subscribed successfully.",
	noticePending:    "Check your email to confirm your subscription.",
}

func (h *Handler) StatusPageSubscribe(w http.ResponseWriter, r *http.Request, pageID int64) {
	if !h.cfg.Subscriptions.Enabled {
		h.errorPage(w, r, http.StatusServiceUnavailable, "This status page does not take subscriptions.")
		return
	}
	page, ok := h.publicStatusPage(w, r, pageID)
	if !ok || !h.requireStatusPageAuth(w, r, page) {
		return
	}
	// The visitor's cookie opens a protected page, so the form must be its own.
	if page.PasswordHash != "" && !h.requireSameOrigin(w, r) {
		return
	}
	if !page.ShowIncidents {
		h.errorPage(w, r, http.StatusServiceUnavailable, "This status page does not take subscriptions.")
		return
	}
	if !h.parseForm(w, r) {
		return
	}
	input := app.SubscriptionInput{Type: r.PostForm.Get("type"), Email: r.PostForm.Get("email"), WebhookURL: r.PostForm.Get("webhook_url")}
	if !h.loginRL.Allow(httputil.ExtractIP(r, h.cfg.TrustedNets())) {
		h.rejectSubscription(w, r, pageID, input, "Too many requests. Try again later.")
		return
	}
	page, err := h.app.Subscribers.Subscribe(r.Context(), page, storage.PublicStatusPageWebSubscription, input)
	if err == nil {
		h.redirectToNotice(w, r, page, acceptedNotice(input.Type))
		return
	}
	reason := subscriptionRejection(input.Type, err)
	if reason == "" {
		h.fail(w, r, err)
		return
	}
	h.rejectSubscription(w, r, pageID, input, reason)
}

// rejectSubscription shows an invalid subscription again, so that it can be
// corrected.
func (h *Handler) rejectSubscription(w http.ResponseWriter, r *http.Request, pageID int64, in app.SubscriptionInput, reason string) {
	h.renderStatusPage(w, r, pageID, &views.SubscriptionDraft{
		Type: in.Type, Email: in.Email, WebhookURL: redact.SubmittedURL(in.WebhookURL), Error: reason,
	})
}

func acceptedNotice(subscription string) string {
	if subscription == "email" {
		return noticePending
	}
	return noticeSubscribed
}

// subscriptionRejection returns "" when err needs an error page instead.
func subscriptionRejection(subscription string, err error) string {
	kind := app.AsError(err).Kind
	switch {
	case errors.Is(err, storage.ErrSubscriberLimit):
		return "This status page is not accepting new subscribers."
	case errors.Is(err, app.ErrNoSubscriberEmail):
		return "This status page does not send email. Use a webhook instead."
	case kind == app.Unavailable:
		return "Confirmation email unavailable. Try again later."
	case kind != app.Invalid:
		return ""
	case subscription == "email":
		return "Enter a valid email address."
	case subscription == "webhook":
		return "Enter a valid public https webhook URL."
	default:
		return "Choose an email or webhook subscription."
	}
}

func (h *Handler) StatusPageConfirm(w http.ResponseWriter, r *http.Request, pageID int64) {
	h.subscriberLink(w, r, pageID, h.app.Subscribers.Confirm, views.SubscriberPageParams{
		Heading: "Confirm your subscription", Message: "You will be notified when an incident is opened or resolved.", Action: "Confirm subscription",
	}, views.SubscriberPageParams{Heading: "Subscription confirmed", Message: "Your subscription is active."})
}

func (h *Handler) StatusPageUnsubscribe(w http.ResponseWriter, r *http.Request, pageID int64) {
	h.subscriberLink(w, r, pageID, h.app.Subscribers.Unsubscribe, views.SubscriberPageParams{
		Heading: "Unsubscribe", Message: "You will no longer be notified of incidents.", Action: "Unsubscribe",
	}, views.SubscriberPageParams{Heading: "Unsubscribed", Message: "You are no longer subscribed to updates."})
}

// subscriberLink asks before it acts on an emailed link, because mail scanners
// open every link. The pages are generic: an invalid or removed link must not
// disclose the status page's private branding, or pass its token on.
func (h *Handler) subscriberLink(w http.ResponseWriter, r *http.Request, pageID int64, act func(context.Context, int64, string) error, ask, done views.SubscriberPageParams) {
	page := ask
	if r.Method == http.MethodPost {
		page = done
	} else {
		act = h.app.Subscribers.CheckLink
	}
	if err := act(r.Context(), pageID, r.URL.Query().Get("token")); err != nil {
		failure := app.AsError(err)
		h.logFailure(r, failure)
		h.errorPage(w, r, httputil.StatusOf(failure), sentence(failure.Message))
		return
	}
	page.BasePath = h.cfg.Server.BasePath
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	h.renderComponent(w, r, views.SubscriberPage(page))
}

func (h *Handler) SubscriberDelete(w http.ResponseWriter, r *http.Request) {
	pageID, ok := h.pathID(w, r)
	if !ok {
		return
	}
	id, err := httputil.ParsePathID(r, "subId")
	if err != nil {
		h.notFound(w, r)
		return
	}
	if err := h.app.Subscribers.Delete(r.Context(), actor(r), pageID, id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.setFlash(w, "Subscriber removed")
	h.redirect(w, r, fmt.Sprintf("/status-pages/%d/edit#subscribers-title", pageID))
}

func (h *Handler) redirectToNotice(w http.ResponseWriter, r *http.Request, page *storage.StatusPage, notice string) {
	http.Redirect(w, r, h.cfg.Server.BasePath+"/"+page.Slug+"?msg="+notice, http.StatusSeeOther)
}
