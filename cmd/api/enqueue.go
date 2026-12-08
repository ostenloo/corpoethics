package main

import (
	"context"
	"log/slog"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/jobs"
)

// enqueueThroughQueue lets the admin route hand an ingest to the worker rather than
// running a multi-gigabyte download inside a request handler.
func enqueueThroughQueue(store *db.DB, log *slog.Logger) func(context.Context, string) error {
	client, err := jobs.NewInsertOnlyClient(store)
	if err != nil {
		log.Warn("job queue unavailable; POST /v1/admin/sources/{name}/run will report so", "err", err)
		return nil
	}
	return func(ctx context.Context, sourceName string) error {
		return client.EnqueueIngest(ctx, sourceName)
	}
}
