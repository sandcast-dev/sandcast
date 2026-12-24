// Package redact detects credential values and replaces them with
// placeholders. Scan and Replace hold the general rule for any text;
// Redactor (mcp.go) adds the stricter rule for MCP server entries, where a
// value under a secret-looking name counts as a credential whatever its
// shape.
package redact
