package db

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

//go:embed queries/*.sql
var queryFS embed.FS

// queries holds every statement in queries/*.sql, keyed by the name in its
// `-- name: Foo` header. The header convention matches sqlc's, so the same files
// can be fed to sqlc generate without edits.
type queries struct{ m map[string]string }

var queryHeader = regexp.MustCompile(`(?m)^--\s*name:\s*(\w+)`)

func loadQueries() (*queries, error) {
	q := &queries{m: map[string]string{}}
	err := fs.WalkDir(queryFS, "queries", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".sql") {
			return err
		}
		body, err := queryFS.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(body)
		locs := queryHeader.FindAllStringSubmatchIndex(text, -1)
		if len(locs) == 0 {
			return fmt.Errorf("%s: no `-- name:` headers", path)
		}
		for i, loc := range locs {
			name := text[loc[2]:loc[3]]
			end := len(text)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			sql := strings.TrimSpace(text[loc[1]:end])
			if sql == "" {
				return fmt.Errorf("%s: query %s is empty", path, name)
			}
			if _, dup := q.m[name]; dup {
				return fmt.Errorf("duplicate query name %q (%s)", name, path)
			}
			q.m[name] = sql
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return q, nil
}

// get returns the named statement, panicking on a typo: query names are compile-time
// constants in this package, so a missing one is a programming error, not a runtime
// condition to handle.
func (q *queries) get(name string) string {
	sql, ok := q.m[name]
	if !ok {
		panic("db: unknown query " + name)
	}
	return sql
}

// SQL exposes a named statement for callers that compose their own queries.
func (d *DB) SQL(name string) string { return d.q.get(name) }

// QueryNames lists every loaded statement, for the registry test.
func (d *DB) QueryNames() []string {
	names := make([]string, 0, len(d.q.m))
	for n := range d.q.m {
		names = append(names, n)
	}
	return names
}
