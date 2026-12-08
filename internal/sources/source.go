// Package sources defines the contract every ingester implements, plus the shared
// machinery for fetching raw files, loading records idempotently and bracketing a
// run (spec 2, 5).
//
// One package per source lives under this one. The adapters import this package;
// this package never imports them, so the registry lives in sources/registry.
package sources

import (
	"context"
	"iter"
	"time"

	"github.com/jackc/pgx/v5"
)

// Source is implemented by every ingester. Ingest is always fetch -> store raw ->
// parse -> upsert -> enqueue resolution, and re-running a source over the same raw
// batch must leave the same database state.
type Source interface {
	// Name is the key in the sources table ("osha", "wikidata").
	Name() string

	// License reports the terms the data is served under, which the API returns as
	// attribution for every record from this source.
	License() License

	// Fetch downloads what has changed since the given time and writes it to the
	// raw store, returning the batch of files it wrote.
	Fetch(ctx context.Context, since time.Time) (RawBatch, error)

	// Parse streams typed records from a raw batch. It must not hit the network:
	// everything it needs is in the files Fetch wrote.
	Parse(ctx context.Context, batch RawBatch) iter.Seq2[Record, error]

	// Load upserts one record inside the caller's transaction, keyed on
	// (source, source_record_id) so a repeat run is a no-op.
	Load(ctx context.Context, tx pgx.Tx, rec Record) error

	// Schedule is the cron expression for this source's refresh.
	Schedule() string
}

// License is a source's terms, as registered in the sources table.
type License struct {
	SPDXID      string // "CC0-1.0", "ODbL-1.0", "public-domain", ...
	Attribution string
	URL         string
}

// Record is one parsed row. Each source emits the concrete record types below;
// Loader dispatches on them so adapters do not each repeat the SQL.
type Record interface {
	// RecordID is the source's own stable key for this row. It is half of the
	// idempotency key, so it must not change between runs for the same row.
	RecordID() string
}
