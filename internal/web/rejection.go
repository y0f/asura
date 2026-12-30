package web

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

// formMessages words the service messages that name API fields for a form.
var formMessages = map[string]views.Rejection{
	"name is required":                                      {Field: "name", Message: "Enter a name."},
	"start_time is required":                                {Field: "start_time", Message: "Enter when the window starts."},
	"end_time is required":                                  {Field: "end_time", Message: "Enter when the window ends."},
	"end_time must be after start_time":                     {Field: "end_time", Message: "The end must be after the start."},
	"cron_expr is required when recurring is cron":          {Field: "cron_expr", Message: "Enter a cron expression."},
	storage.ErrStatusPageSlugConflict.Error():               {Field: "slug", Message: "Another status page already uses this URL."},
	"assertion groups/operator exceed supported limits":     {Field: "assertions_json", Message: fmt.Sprintf("Use at most %d groups of conditions.", assertion.MaxGroups)},
	"assertion conditions/operator exceed supported limits": {Field: "assertions_json", Message: fmt.Sprintf("Use at most %d conditions in a group.", assertion.MaxConditions)},
	storage.ErrTagNameConflict.Error():                      {Field: "name", Message: "Another tag already has this name."},
}

// correctable reports whether the form at path can be shown again for err to
// be corrected in it. A missing object or permission cannot.
func (h *Handler) correctable(r *http.Request, path string, err error) bool {
	switch app.AsError(err).Kind {
	case app.Invalid, app.Unprocessable, app.Conflict:
		return h.navigation(r).CanVisit(path)
	default:
		return false
	}
}

// rejection says why a form was refused and which field is at fault.
func rejection(err error) views.Rejection {
	message := app.AsError(err).Message
	if !strings.HasPrefix(message, "invalid cron expression") {
		message = invalidObject.ReplaceAllString(message, "")
	}
	if known, ok := formMessages[message]; ok {
		return known
	}
	for _, known := range messageFields {
		if strings.HasPrefix(message, known.prefix) {
			return views.Rejection{Message: sentence(message), Field: known.field}
		}
	}
	// Most messages start with the field they are about.
	field, rest, _ := strings.Cut(message, " ")
	if name, ok := strings.CutSuffix(field, ":"); ok {
		return views.Rejection{Message: sentence(rest), Field: name}
	}
	return views.Rejection{Message: sentence(strings.TrimSpace(fieldName(field) + " " + rest)), Field: field}
}

// invalidObject is how some services introduce what is wrong.
var invalidObject = regexp.MustCompile(`^invalid [a-z -]+: `)

// messageFields names the field of messages that do not start with it.
var messageFields = []struct{ prefix, field string }{
	{"invalid cron expression", "cron_expr"},
	{"heartbeat grace", "heartbeat_grace"},
	{"HTTP target", "target"},
	{"websocket target", "target"},
	{"changing the credential destination", "target"},
	{"invalid HTTP status", "settings_expected_status"},
	{"multi-step HTTP", "settings_json"},
	{"invalid step", "settings_json"},
	{"settings JSON", "settings_json"},
	{"Settings JSON", "settings_json"},
	{"Conditions JSON", "assertions_json"},
	{"oauth2 token URL", "settings_oauth2_token_url"},
	{"oauth2 client ID", "settings_oauth2_client_id"},
	{"oauth2 client secret", "settings_oauth2_client_secret"},
	{"oauth2 scopes", "settings_oauth2_scopes"},
	{"oauth2 audience", "settings_oauth2_audience"},
	{"mTLS client key", "settings_mtls_client_key"},
	{"CA certificate", "settings_mtls_ca_cert"},
	{"mTLS", "settings_mtls_client_cert"},
	{"unsupported DNS record", "settings_record_type"},
	{"invalid TLS expiry", "settings_warn_days_before"},
	{"invalid domain expiry", "settings_domain_warn_days"},
	{"invalid SMTP port", "settings_smtp_port"},
	{"command settings", "settings_command"},
	{"container name", "settings_container_name"},
	{"socket path", "settings_socket_path"},
	{"SLA target", "sla_target"},
	{"position", "sort_order"},
}

// fieldWords are the parts of an API field that are not plain words.
var fieldWords = map[string]string{"url": "URL", "api": "API", "id": "ID", "sla": "SLA", "html": "HTML", "css": "CSS", "pass": "password"}

// fieldName words an API field, such as "webhook_url".
func fieldName(field string) string {
	words := strings.Split(field, "_")
	for i, word := range words {
		if known, ok := fieldWords[word]; ok {
			words[i] = known
		}
	}
	return strings.Join(words, " ")
}

// credentialNames words the settings that a form came back without.
func credentialNames(keys []string) []string {
	names := make([]string, len(keys))
	for i, key := range keys {
		if key == "headers" {
			key = "header_values"
		}
		names[i] = fieldName(key)
	}
	return names
}
