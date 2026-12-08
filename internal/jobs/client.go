package jobs

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/ostenloo/corpoethics/internal/db"
)

// Client enqueues jobs without running any. The API uses it so an admin request can
// hand work to the worker instead of doing it in a request handler.
type Client struct {
	river *river.Client[pgx.Tx]
}

// NewInsertOnlyClient builds a queue client that can insert but not work jobs.
func NewInsertOnlyClient(store *db.DB) (*Client, error) {
	c, err := river.NewClient(riverpgxv5.New(store.Pool), &river.Config{})
	if err != nil {
		return nil, fmt.Errorf("river client: %w", err)
	}
	return &Client{river: c}, nil
}

// EnqueueIngest queues one source's ingest.
func (c *Client) EnqueueIngest(ctx context.Context, source string) error {
	_, err := c.river.Insert(ctx, IngestArgs{Source: source},
		&river.InsertOpts{Queue: QueueDefault})
	return err
}
