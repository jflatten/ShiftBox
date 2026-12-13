// Package icons embeds the ShiftBox tab icons for workspace origins.
package icons

import _ "embed"

// FaviconSVG is the primary browser tab icon.
//
//go:embed favicon.svg
var FaviconSVG string

// FaviconICO is the fallback for browsers without SVG icon support.
//
//go:embed favicon.ico
var FaviconICO string
