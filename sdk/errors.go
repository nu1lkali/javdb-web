package javdb

import "github.com/nu1lkali/javdb-web/internal/javdb/appapi"

// Error aliases for callers.
type (
	APIError     = appapi.Error
	AuthRequired = appapi.AuthRequired
)
