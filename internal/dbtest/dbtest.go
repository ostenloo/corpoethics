// Package dbtest gives integration tests a migrated, isolated Postgres database.
//
// It prefers CE_TEST_DATABASE_URL (the home server's Postgres over Tailscale, or any
// reachable instance), creating and dropping a throwaway database per test. With no
// URL set it starts postgres:16 through testcontainers-go. With neither available the
// test skips rather than failing, so `go test ./...` still works on a bare machine.
package dbtest

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/ostenloo/corpoethics/internal/db"
)

const envURL = "CE_TEST_DATABASE_URL"

var (
	containerOnce sync.Once
	containerURL  string
	containerErr  error
)

// New returns a migrated database that is dropped when the test finishes.
func New(t *testing.T) *db.DB {
	t.Helper()
	ctx := context.Background()

	adminURL := os.Getenv(envURL)
	if adminURL == "" {
		adminURL = startContainer(t)
	}

	name := fmt.Sprintf("ce_test_%d_%d", time.Now().UnixNano()%1e9, rand.IntN(1<<16))
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Skipf("dbtest: cannot reach %s (%v); set %s to run integration tests", redact(adminURL), err, envURL)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatalf("dbtest: create database: %v", err)
	}
	admin.Close(ctx)

	testURL := replaceDBName(adminURL, name)
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		a, err := pgx.Connect(dropCtx, adminURL)
		if err != nil {
			return
		}
		defer a.Close(dropCtx)
		_, _ = a.Exec(dropCtx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})

	if err := db.Migrate(ctx, testURL); err != nil {
		t.Fatalf("dbtest: migrate: %v", err)
	}
	d, err := db.Open(ctx, testURL)
	if err != nil {
		t.Fatalf("dbtest: open: %v", err)
	}
	t.Cleanup(d.Close)
	return d
}

func startContainer(t *testing.T) string {
	t.Helper()
	containerOnce.Do(func() {
		ctx := context.Background()
		c, err := tcpostgres.Run(ctx, "postgres:16",
			tcpostgres.WithDatabase("postgres"),
			tcpostgres.WithUsername("postgres"),
			tcpostgres.WithPassword("postgres"),
			testcontainers.WithWaitStrategy(
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2).WithStartupTimeout(2*time.Minute)),
		)
		if err != nil {
			containerErr = err
			return
		}
		containerURL, containerErr = c.ConnectionString(ctx, "sslmode=disable")
	})
	if containerErr != nil {
		t.Skipf("dbtest: no %s set and no Docker available (%v)", envURL, containerErr)
	}
	return containerURL
}

func replaceDBName(raw, name string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Path = "/" + name
	return u.String()
}

func redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "the configured database"
	}
	if u.User != nil {
		u.User = url.User(u.User.Username())
	}
	return strings.TrimSuffix(u.String(), "?")
}
