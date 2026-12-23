// Package docs embeds the stylesheets, scripts, logo and fonts the server's own
// API reference shares with the documentation site.
package docs

import "embed"

//go:embed assets/api.css assets/api.js assets/site.css assets/site.js assets/favicon.svg assets/wordmark.svg assets/wordmark-dark.svg assets/fonts
var Assets embed.FS
