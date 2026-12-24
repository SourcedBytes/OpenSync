// Package openrouting provides the embedded project changelog.
package openrouting

import _ "embed"

// Changelog is the project's release history in Markdown.
//
//go:embed CHANGELOG.md
var Changelog string
