// Package viewer provides the embedded single-file SPA and vendored frontend
// assets for the shark status viewer dashboard. Assets are embedded at build
// time via go:embed so that the binary ships with no external runtime CDN
// dependencies.
package viewer

import "embed"

//go:embed assets/viewer.html
var ViewerHTML []byte

//go:embed assets/css/*.css
var CSSFS embed.FS

//go:embed assets/js/*.js
var JSFS embed.FS

//go:embed assets/vendor/*.js
var VendorFS embed.FS
