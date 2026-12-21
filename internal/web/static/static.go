// Package static holds the web app's page, embedded in the binary so the
// image needs no files beside it.
package static

import "embed"

//go:embed index.html style.css
var Files embed.FS
