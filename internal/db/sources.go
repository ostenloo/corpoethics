package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Source is a row of the sources table: the provenance record every other row
// points at.
type Source struct {
	ID            int16
	Name          string
	LicenseID     string
	Attribution   string
	HomepageURL   string
	ScheduleCron  string
	MaxStaleness  time.Duration
	Authority     int16
	Phase         int16
	Enabled       bool
	LastSuccessAt *time.Time
	NewestRawAt   *time.Time
	Stale         bool
}

// IsManual reports whether this source is updated via manual portal exports
// rather than the automated scheduler (spec v6 §2.2).
func (s Source) IsManual() bool {
	return s.ScheduleCron == "manual"
}

// RunStatus is the lifecycle of one ingest run.
type RunStatus string

const (
	RunRunning RunStatus = "running"
	RunOK      RunStatus = "ok"
	RunPartial RunStatus = "partial"
	RunFailed  RunStatus = "failed"
)

// UpsertSource registers or updates a source from seed/sources.yaml.
func (d *DB) UpsertSource(ctx context.Context, s Source) (int16, error) {
	var id int16
	err := d.Pool.QueryRow(ctx, d.q.get("UpsertSource"),
		s.Name, s.LicenseID, s.Attribution, s.HomepageURL, s.ScheduleCron,
		intervalString(s.MaxStaleness), s.Authority, s.Phase, s.Enabled,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("upsert source %s: %w", s.Name, err)
	}
	return id, nil
}

// ListSources returns every source with its staleness verdict (API /v1/meta/sources).
func (d *DB) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ListSources"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var s Source
		var staleness pgInterval
		if err := rows.Scan(&s.ID, &s.Name, &s.LicenseID, &s.Attribution, &s.HomepageURL,
			&s.ScheduleCron, &staleness, &s.Authority, &s.Phase, &s.Enabled,
			&s.LastSuccessAt, &s.NewestRawAt, &s.Stale); err != nil {
			return nil, err
		}
		s.MaxStaleness = staleness.Duration()
		out = append(out, s)
	}
	return out, rows.Err()
}

// SourceIDByName looks up a registered source.
func (d *DB) SourceIDByName(ctx context.Context, name string) (int16, error) {
	var id int16
	err := d.Pool.QueryRow(ctx, d.q.get("SourceIDByName"), name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("source %q is not registered (run `ce seed`)", name)
	}
	return id, err
}

// Attribution is one entry of the API's attribution[] list.
type Attribution struct {
	Source  string `json:"source"`
	License string `json:"license"`
	Text    string `json:"text,omitempty"`
}

// AttributionFor returns the licence of every named source, for a response footer.
func (d *DB) AttributionFor(ctx context.Context, names []string) ([]Attribution, error) {
	if len(names) == 0 {
		return []Attribution{}, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("SourceAttribution"), names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attribution{}
	for rows.Next() {
		var a Attribution
		if err := rows.Scan(&a.Source, &a.License, &a.Text); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// StartRun opens a source_runs row; every ingest is bracketed by one.
func (d *DB) StartRun(ctx context.Context, sourceID int16) (int64, error) {
	var id int64
	err := d.Pool.QueryRow(ctx, d.q.get("StartRun"), sourceID).Scan(&id)
	return id, err
}

// FinishRun closes a run and, on success, stamps the source's freshness.
func (d *DB) FinishRun(ctx context.Context, runID int64, sourceID int16, st RunStatus, fetched, loaded, rejected, skipped int, runErr error) error {
	var msg *string
	if runErr != nil {
		s := runErr.Error()
		msg = &s
	}
	if _, err := d.Pool.Exec(ctx, d.q.get("FinishRun"), runID, string(st), fetched,
		loaded, rejected, skipped, msg); err != nil {
		return err
	}
	if st == RunOK || st == RunPartial {
		if _, err := d.Pool.Exec(ctx, d.q.get("MarkSourceSuccess"), sourceID); err != nil {
			return err
		}
	}
	return nil
}

// LastSuccessfulRun reports when this source last finished, so Fetch can ask for
// only what changed since. A source that has never finished a run returns the zero
// time, which every adapter reads as "fetch everything".
func (d *DB) LastSuccessfulRun(ctx context.Context, sourceID int16) (time.Time, error) {
	var t *time.Time
	if err := d.Pool.QueryRow(ctx, d.q.get("LastRunStartedAt"), sourceID).Scan(&t); err != nil {
		return time.Time{}, err
	}
	if t == nil {
		return time.Time{}, nil
	}
	return *t, nil
}

// InsertRawFile records a downloaded file so every parsed row can link back to it.
func (d *DB) InsertRawFile(ctx context.Context, runID int64, url string, sha []byte, path string, bytes int64) (int64, error) {
	var id int64
	err := d.Pool.QueryRow(ctx, d.q.get("InsertRawFile"), runID, url, sha, path, bytes).Scan(&id)
	return id, err
}

// SourceCounts is the row-count summary behind /v1/meta/coverage.
type SourceCounts struct {
	Name           string `json:"source"`
	Incidents      int64  `json:"incidents"`
	Edges          int64  `json:"ownership_edges"`
	PoliticalFlows int64  `json:"political_flows"`
	Ratings        int64  `json:"ratings"`
}

// SourceRowCounts counts what each source has contributed.
func (d *DB) SourceRowCounts(ctx context.Context) ([]SourceCounts, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("SourceRowCounts"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceCounts{}
	for rows.Next() {
		var c SourceCounts
		if err := rows.Scan(&c.Name, &c.Incidents, &c.Edges, &c.PoliticalFlows, &c.Ratings); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetSetting reads an operational flag (for example the `ce llm pause` switch).
func (d *DB) GetSetting(ctx context.Context, key string, dst any) (bool, error) {
	var raw []byte
	err := d.Pool.QueryRow(ctx, d.q.get("GetSetting"), key).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if dst == nil {
		return true, nil
	}
	return true, json.Unmarshal(raw, dst)
}

// SetSetting writes an operational flag.
func (d *DB) SetSetting(ctx context.Context, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = d.Pool.Exec(ctx, d.q.get("SetSetting"), key, raw)
	return err
}

// SourceRunSummary is the latest run of one enabled source, used for alerts.
type SourceRunSummary struct {
	SourceName string
	Status     string
	StartedAt  time.Time
	FinishedAt *time.Time
	Error      *string
}

// LatestSourceRuns returns the most recent run for each enabled source.
func (d *DB) LatestSourceRuns(ctx context.Context) ([]SourceRunSummary, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("LatestSourceRuns"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceRunSummary{}
	for rows.Next() {
		var r SourceRunSummary
		if err := rows.Scan(&r.SourceName, &r.Status, &r.StartedAt, &r.FinishedAt, &r.Error); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LLMTokensToday returns total LLM tokens logged in llm_calls since midnight UTC.
func (d *DB) LLMTokensToday(ctx context.Context) (int64, error) {
	var n int64
	err := d.Pool.QueryRow(ctx, d.q.get("LLMTokensToday")).Scan(&n)
	return n, err
}

// SettingRow is one key/value row from the settings table.
type SettingRow struct {
	Key       string
	Value     json.RawMessage
	UpdatedAt time.Time
}

// RawFileRef is a previously stored raw file for a source.
type RawFileRef struct {
	ID   int64
	URL  string
	Path string
}

// RawFilesForSource lists all raw files recorded for a source, oldest first.
func (d *DB) RawFilesForSource(ctx context.Context, sourceName string) ([]RawFileRef, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("RawFilesForSource"), sourceName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RawFileRef
	for rows.Next() {
		var r RawFileRef
		if err := rows.Scan(&r.ID, &r.URL, &r.Path); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListSettingsByPrefix returns every setting whose key starts with prefix.
func (d *DB) ListSettingsByPrefix(ctx context.Context, prefix string) ([]SettingRow, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ListSettingsByPrefix"), prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SettingRow
	for rows.Next() {
		var r SettingRow
		if err := rows.Scan(&r.Key, &r.Value, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ConflictingChainMatchesForSource counts matched records from sourceID whose
// resolved entity rolls up through a chain flagged as conflicting (spec v6 §6).
func (d *DB) ConflictingChainMatchesForSource(ctx context.Context, sourceID int16) (int64, error) {
	var n int64
	err := d.Pool.QueryRow(ctx, d.q.get("ConflictingChainMatchesForSource"), sourceID).Scan(&n)
	return n, err
}
