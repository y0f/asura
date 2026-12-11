package web

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/totp"
	"github.com/y0f/asura/v4/internal/web/views"
)

type totpChallenge struct {
	apiKeyName string
	keyHash    string
	createdAt  time.Time
}

func (h *Handler) createTOTPChallenge(apiKeyName, keyHash string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)

	h.totpMu.Lock()
	h.totpChallenges[token] = &totpChallenge{
		apiKeyName: apiKeyName,
		keyHash:    keyHash,
		createdAt:  time.Now(),
	}
	h.totpMu.Unlock()
	return token, nil
}

func (h *Handler) consumeTOTPChallenge(token string) *totpChallenge {
	h.totpMu.Lock()
	defer h.totpMu.Unlock()
	ch, ok := h.totpChallenges[token]
	if !ok {
		return nil
	}
	delete(h.totpChallenges, token)
	if time.Since(ch.createdAt) > 5*time.Minute {
		return nil
	}
	return ch
}

func (h *Handler) cleanupTOTPChallenges() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-h.stopped:
			return
		case <-ticker.C:
			h.totpMu.Lock()
			for k, ch := range h.totpChallenges {
				if time.Since(ch.createdAt) > 5*time.Minute {
					delete(h.totpChallenges, k)
				}
			}
			h.totpMu.Unlock()
		}
	}
}

// askTOTP shows the code form for a new challenge.
func (h *Handler) askTOTP(w http.ResponseWriter, r *http.Request, apiKey *config.APIKeyConfig, message string) {
	token, err := h.createTOTPChallenge(apiKey.Name, apiKey.Hash)
	if err != nil {
		h.logger.Error("create totp challenge", "error", err)
		h.loginError(w, r, loginInternalError)
		return
	}
	h.renderComponent(w, r, views.TOTPPage(views.TOTPParams{
		BasePath:       h.cfg.Server.BasePath,
		Error:          message,
		ChallengeToken: token,
		Next:           h.returnPath(r.FormValue("next")),
	}))
}

func (h *Handler) TOTPLogin(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, h.cfg.Server.BasePath+"/login", http.StatusSeeOther)
}

func (h *Handler) TOTPLoginPost(w http.ResponseWriter, r *http.Request) {
	if !h.requireSameOrigin(w, r) {
		return
	}
	ip := httputil.ExtractIP(r, h.cfg.TrustedNets())

	if !h.loginRL.Allow(ip) {
		h.auditLogin(r, "login_rate_limited", "", ip)
		h.loginLimited(w, r)
		return
	}

	challengeToken := r.FormValue("challenge")
	code := r.FormValue("code")

	ch := h.consumeTOTPChallenge(challengeToken)
	if ch == nil {
		h.loginError(w, r, "Session expired. Please sign in again.")
		return
	}

	apiKey := h.cfg.LookupAPIKeyByName(ch.apiKeyName)
	if apiKey == nil || apiKey.Hash != ch.keyHash {
		h.loginError(w, r, "API key no longer valid. Please sign in again.")
		return
	}

	totpKey, err := h.store.GetTOTPKey(r.Context(), apiKey.Name)
	if err != nil {
		h.loginError(w, r, "TOTP configuration error.")
		return
	}

	secret, err := totp.DecodeSecret(totpKey.Secret)
	if err != nil {
		h.logger.Error("decode totp secret", "error", err)
		h.loginError(w, r, loginInternalError)
		return
	}

	var matchedCounter uint64
	ok, limited := h.totpKeyRL.LimitFailures("key:"+apiKey.Name, func() bool {
		var valid bool
		matchedCounter, valid = totp.ValidateWithCounter(secret, code, time.Now())
		return valid
	})
	if limited {
		h.auditLogin(r, "login_totp_rate_limited", apiKey.Name, ip)
		h.loginLimited(w, r)
		return
	}
	if !ok {
		h.auditLogin(r, "login_totp_failed", apiKey.Name, ip)
		h.askTOTP(w, r, apiKey, "Invalid code. Please try again.")
		return
	}

	// Atomic compare-and-swap: only accept the code if its time-step is strictly
	// greater than the last accepted one. This closes the TOCTOU window so two
	// concurrent logins reusing the same code cannot both succeed.
	fresh, err := h.store.AdvanceTOTPCounter(r.Context(), apiKey.Name, matchedCounter)
	if err != nil {
		h.logger.Error("advance totp counter", "error", err)
		h.loginError(w, r, loginInternalError)
		return
	}
	if !fresh {
		h.auditLogin(r, "login_totp_replay", apiKey.Name, ip)
		h.askTOTP(w, r, apiKey, "This code has already been used. Wait for a new code.")
		return
	}

	h.auditLogin(r, "login_success_totp", apiKey.Name, ip)
	h.createSessionAndLogin(w, r, apiKey, ip)
}
