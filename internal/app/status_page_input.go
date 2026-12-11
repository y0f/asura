package app

import (
	"errors"
	"fmt"

	"github.com/y0f/asura/v4/internal/pageauth"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

var (
	ErrStatusPageAnalytics = errors.New("only a super administrator may change analytics scripts")
	ErrInvalidStatusPage   = errors.New("invalid status page")
)

// StatusPageInput distinguishes omitted fields from explicit replacements.
// apply runs against the current transaction's page, preserving omitted
// membership, credentials and metadata without a stale pre-read.
type StatusPageInput struct {
	Title            *string                      `json:"title"`
	Slug             *string                      `json:"slug"`
	Description      *string                      `json:"description"`
	CustomCSS        *string                      `json:"custom_css"`
	ShowIncidents    *bool                        `json:"show_incidents"`
	Enabled          *bool                        `json:"enabled"`
	APIEnabled       *bool                        `json:"api_enabled"`
	SortOrder        *int                         `json:"sort_order"`
	LogoURL          *string                      `json:"logo_url"`
	FaviconURL       *string                      `json:"favicon_url"`
	CustomHeaderHTML *string                      `json:"custom_header_html"`
	AnalyticsScript  *string                      `json:"analytics_script"`
	Password         *string                      `json:"password"`
	Monitors         *[]storage.StatusPageMonitor `json:"monitors"`

	passwordHash *string
}

// preparePassword hashes the password, which is slow, before the writer
// transaction. An omitted password keeps the protection; an empty one removes it.
func (in *StatusPageInput) preparePassword() error {
	if in.Password == nil || in.passwordHash != nil {
		return nil
	}
	hash := ""
	if *in.Password != "" {
		var err error
		if hash, err = pageauth.Hash(*in.Password); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidStatusPage, err)
		}
	}
	in.passwordHash = &hash
	return nil
}

func (in StatusPageInput) apply(current *storage.StatusPage, superAdmin bool) (*storage.StatusPage, *[]storage.StatusPageMonitor, error) {
	next := storage.StatusPage{ShowIncidents: true}
	if current != nil {
		next = *current
	}
	keepAnalytics := in.AnalyticsScript == nil || *in.AnalyticsScript == next.AnalyticsScript
	if !keepAnalytics && !superAdmin {
		return nil, nil, ErrStatusPageAnalytics
	}
	if err := in.preparePassword(); err != nil {
		return nil, nil, err
	}
	replace(&next.Title, in.Title)
	replace(&next.Slug, in.Slug)
	replace(&next.Description, in.Description)
	replace(&next.CustomCSS, in.CustomCSS)
	replace(&next.ShowIncidents, in.ShowIncidents)
	replace(&next.Enabled, in.Enabled)
	replace(&next.APIEnabled, in.APIEnabled)
	replace(&next.SortOrder, in.SortOrder)
	replace(&next.LogoURL, in.LogoURL)
	replace(&next.FaviconURL, in.FaviconURL)
	replace(&next.CustomHeaderHTML, in.CustomHeaderHTML)
	replace(&next.AnalyticsScript, in.AnalyticsScript)
	replace(&next.PasswordHash, in.passwordHash)
	next.PasswordEnabled = next.PasswordHash != ""

	// Validation rewrites branding. What an older version saved stays as it is
	// until it is replaced; rendering sanitizes it.
	var restore []func()
	for _, branding := range []struct {
		field *string
		kept  bool
	}{
		{&next.CustomCSS, in.CustomCSS == nil},
		{&next.CustomHeaderHTML, in.CustomHeaderHTML == nil},
		{&next.AnalyticsScript, keepAnalytics},
		{&next.LogoURL, in.LogoURL == nil},
		{&next.FaviconURL, in.FaviconURL == nil},
	} {
		if branding.kept {
			saved := *branding.field
			*branding.field = ""
			restore = append(restore, func() { *branding.field = saved })
		}
	}
	if err := validate.ValidateStatusPage(&next, current); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidStatusPage, err)
	}
	for _, field := range restore {
		field()
	}
	return &next, in.Monitors, nil
}

func replace[T any](field *T, value *T) {
	if value != nil {
		*field = *value
	}
}
