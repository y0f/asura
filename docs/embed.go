// Package docs embeds the stylesheets, script and fonts the server's own API
// reference shares with the documentation site.
package docs

import "embed"

//go:embed assets/api.css assets/api.js assets/site.css assets/dither.png assets/favicon.svg assets/fonts
var Assets embed.FS
