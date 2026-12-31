package wirespec

import _ "embed"

// Document is the API's OpenAPI document, and Reference its page for people. Both
// are written from the table (cmd/wire-codegen).
var (
	//go:embed openapi.gen.json
	Document []byte
	//go:embed reference.gen.html
	Reference []byte
)
