// Package web holds the phone web app (plain HTML, CSS and JavaScript, no
// build step), embedded into the server binary.
package web

import "embed"

// FS is the web app's files.
//
//go:embed index.html app.js style.css sw.js manifest.webmanifest icons
var FS embed.FS
