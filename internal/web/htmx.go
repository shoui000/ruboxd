package web

// HTMX is loaded from a CDN at a pinned version with Subresource Integrity
// (AGENTS.md, SPEC §7): if the CDN served anything else, the browser would
// refuse to run it. The hash was computed from the file in the npm package
// htmx.org@2.0.11 (license 0BSD), which matches the CDN copy byte for byte.
// To upgrade: download the new dist/htmx.min.js from npm, compare it with
// the CDN copy and recompute with
//
//	openssl dgst -sha384 -binary htmx.min.js | openssl base64 -A
const (
	htmxSrc       = "https://cdn.jsdelivr.net/npm/htmx.org@2.0.11/dist/htmx.min.js"
	htmxIntegrity = "sha384-2OatzQy1H+Zd/IIrjr1TcuDGqLXeHhbooAyJY1KdQMKnr4LZ22k31GBLdYKHmVjg"
)

// contentSecurityPolicy allows scripts only from this site and the exact
// HTMX file, styles and fonts only from this site (SPEC §7, §11.1: the fonts
// are served from static/fonts, so no visitor request goes to Google). No
// inline script or style: htmx is configured not to inject its indicator
// styles nor to eval.
const contentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self' " + htmxSrc + "; " +
	"img-src 'self' data:; " +
	"style-src 'self'; " +
	"font-src 'self'; " +
	"frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
