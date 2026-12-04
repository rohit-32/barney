// Package web embeds the dashboard and the build-progress tracker so one
// binary has no external asset dependency.
package web

import _ "embed"

//go:embed index.html
var Index []byte

//go:embed tracker.html
var Tracker []byte

//go:embed flow.html
var Flow []byte
