package fixtures

import _ "embed"

// InsertUsers adds deterministic users to a test schema, preserving existing rows.
// Pass the desired fixture count as the single SQL parameter.
//
//go:embed users.sql
var InsertUsers string

const FirstUserID = "00000000-0000-4000-8000-000000000001"
