// Package jobs defines the River job types and the periodic schedules that keep the
// data fresh (spec 5.7).
//
// Every job is idempotent: a repeated run is a no-op, so a retry after a crash is
// safe. Jobs that need an LLM live on their own queue and are phase 2 (5.8).
package jobs

import (
	"github.com/google/uuid"
)

// Queue names. LLM work is kept off the default queue so it can be paused, limited
// to one at a time and confined to a nightly window without touching the rest (5.8).
const (
	QueueDefault = "default"
	QueueLLM     = "llm"
)

// IngestArgs runs one source end to end: fetch, store raw, parse, upsert.
type IngestArgs struct {
	Source string `json:"source"`
}

// Kind implements river.JobArgs.
func (IngestArgs) Kind() string { return "ingest" }

// ResolveArgs attaches unmatched incident parties to entities (5.3).
type ResolveArgs struct {
	// Limit bounds one run so a huge backlog is worked through in slices.
	Limit int `json:"limit"`
}

// Kind implements river.JobArgs.
func (ResolveArgs) Kind() string { return "resolve" }

// GraphArgs rebuilds ownership consensus and the closure table (5.2).
type GraphArgs struct{}

// Kind implements river.JobArgs.
func (GraphArgs) Kind() string { return "graph" }

// DedupeArgs merges incidents that describe the same event (5.5).
type DedupeArgs struct{}

// Kind implements river.JobArgs.
func (DedupeArgs) Kind() string { return "dedupe" }

// RescoreArgs recomputes scores. With no entities named it is a full rescore; with
// entities it is the narrow pass a finished ingest enqueues (5.7).
type RescoreArgs struct {
	EntityIDs []uuid.UUID `json:"entity_ids,omitempty"`
}

// Kind implements river.JobArgs.
func (RescoreArgs) Kind() string { return "rescore" }

// StalenessArgs checks every source against its max_staleness and logs the ones that
// have fallen behind (5.7), and runs the hourly operational alert checks (v2 E.3).
type StalenessArgs struct{}

// Kind implements river.JobArgs.
func (StalenessArgs) Kind() string { return "staleness" }

// CleanupProfilesArgs deletes anonymous profiles that have not been opened in 12
// months (spec v2 E.4).
type CleanupProfilesArgs struct{}

// Kind implements river.JobArgs.
func (CleanupProfilesArgs) Kind() string { return "cleanup_profiles" }

// PoliticsPositionsArgs recomputes company_political_positions from roll-call votes
// and FEC candidate PAC flows (spec v3).
type PoliticsPositionsArgs struct{}

// Kind implements river.JobArgs.
func (PoliticsPositionsArgs) Kind() string { return "politics_positions" }

// FeaturedChainsArgs rebuilds the cached GET /v1/featured_chains entries (spec v3).
type FeaturedChainsArgs struct{}

// Kind implements river.JobArgs.
func (FeaturedChainsArgs) Kind() string { return "featured_chains" }

// QuizGateArgs checks curated quiz cases and recomputes quiz_issue_availability (spec v7 §2.1 & §3.2).
type QuizGateArgs struct{}

// Kind implements river.JobArgs.
func (QuizGateArgs) Kind() string { return "quiz_gate" }
