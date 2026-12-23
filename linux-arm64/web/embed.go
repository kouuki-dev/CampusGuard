// Package web embeds the local management panel static assets.
//
// The embed directive lists exactly the three whitelisted frontend files so no
// other file (including .go sources) can ever be compiled into the binary.
package web

import "embed"

// Files holds the three embedded static assets served by internal/api.
//
//go:embed index.html style.css app.js
var Files embed.FS
