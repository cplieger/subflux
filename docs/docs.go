// Package docs is the description of the API as subflux serves it. The other pages here
// are for GitHub.
package docs

import _ "embed"

// OpenAPI is the API's OpenAPI document, and Reference its page for people. Both
// are written from the table (cmd/wire-codegen).
var (
	//go:embed openapi.json
	OpenAPI []byte
	//go:embed api-reference.html
	Reference []byte
)
