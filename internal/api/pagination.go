package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

// Pagination conventions (spec 7): cursor paging with ?cursor=&limit=, max 100.
const (
	defaultLimit = 25
	maxLimit     = 100
)

// readLimit parses ?limit=, clamped to the documented maximum.
func readLimit(r *http.Request) (int, error) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return defaultLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("limit must be an integer")
	}
	if n < 1 {
		return 0, fmt.Errorf("limit must be at least 1")
	}
	if n > maxLimit {
		n = maxLimit
	}
	return n, nil
}

// encodeCursor packs an opaque cursor. The payload is base64url JSON so a client
// cannot usefully construct one by hand, and the shape can change without breaking
// the documented contract.
func encodeCursor(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// decodeCursor unpacks a cursor into dst.
func decodeCursor(cursor string, dst any) error {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return fmt.Errorf("cursor is not valid")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("cursor is not valid")
	}
	return nil
}

// page wraps a list response with its next cursor.
type page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}
