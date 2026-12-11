package web

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	toastCookie   = "toast"
	toastLifetime = time.Minute
)

// setFlash reports a successful action on the next page.
func (h *Handler) setFlash(w http.ResponseWriter, message string) {
	h.writeToastCookie(w, url.QueryEscape("success:"+message), int(toastLifetime.Seconds()))
}

// setError reports a failed action on the next page. Error toasts stay until
// dismissed.
func (h *Handler) setError(w http.ResponseWriter, message string) {
	h.writeToastCookie(w, url.QueryEscape("error:"+message), int(toastLifetime.Seconds()))
}

// takeToast returns the pending toast and clears it, so that it shows once.
func (h *Handler) takeToast(w http.ResponseWriter, r *http.Request) (kind, message string) {
	cookie, err := r.Cookie(toastCookie)
	if err != nil {
		return "", ""
	}
	h.writeToastCookie(w, "", -1)
	raw, err := url.QueryUnescape(cookie.Value)
	if err != nil {
		return "", ""
	}
	kind, message, found := strings.Cut(raw, ":")
	if !found {
		return "success", raw
	}
	return kind, message
}

func (h *Handler) writeToastCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     toastCookie,
		Value:    value,
		Path:     h.cfg.Server.BasePath + "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.cfg.Auth.Session.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}
