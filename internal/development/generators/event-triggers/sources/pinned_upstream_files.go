// Package sources holds the pinned upstream inputs that the workflow generators read.
package sources

import "embed"

//go:embed manifest.json workflow-v1.0.json LICENSE.languageservices
var PinnedUpstreamFiles embed.FS
