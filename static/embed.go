// Package static holds the browser-side assets, embedded into the binary.
//
// Everything the browser needs ships inside the executable. The tracker runs on
// a tailnet with no inbound internet path, so a CDN reference would be a script
// tag that never resolves -- and `docker run` with no volumes is a complete
// installation.
package static

import "embed"

// FS holds the stylesheet, the client script, the icon, and vendored htmx.
//
//go:embed vendor styles.css app.js icon.svg
var FS embed.FS
