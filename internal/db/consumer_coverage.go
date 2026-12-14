package db

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// ConsumerSourceCount is the per-source breakdown of incidents and metrics for
// consumer-reachable parents on a single issue (spec v6 §1.2).
type ConsumerSourceCount struct {
	Source    string `json:"source"`
	Incidents int64  `json:"incidents"`
	Metrics   int64  `json:"metrics"`
}

// ConsumerIssueCoverage is one row of the consumer coverage report (spec v6 §1.2 & §6).
type ConsumerIssueCoverage struct {
	IssueCode               string                `json:"issue"`
	Parents                 int64                 `json:"parents"`
	WithIncident10y         int64                 `json:"with_incident_10y"`
	WithMetric              int64                 `json:"with_metric"`
	WithAny                 int64                 `json:"with_any"`
	DistinctScores          int64                 `json:"distinct_scores"`
	ScoreIQR                *float64              `json:"score_iqr"`
	WeightedWithAny         float64               `json:"weighted_with_any"`
	ConflictingChainRecords int64                 `json:"conflicting_chain_records"`
	Sources                 []ConsumerSourceCount `json:"sources"`
}

// ConsumerPoliticsCoverage summarizes political axis coverage over consumer_parents.
type ConsumerPoliticsCoverage struct {
	PACAxes0      int64 `json:"pac_axes_0"`
	PACAxes1      int64 `json:"pac_axes_1"`
	PACAxes2      int64 `json:"pac_axes_2"`
	EmployeeAxes0 int64 `json:"employee_axes_0,omitempty"`
	EmployeeAxes1 int64 `json:"employee_axes_1,omitempty"`
	EmployeeAxes2 int64 `json:"employee_axes_2,omitempty"`
}

// ConsumerCoverage is the full spec v6 §1 consumer coverage report.
type ConsumerCoverage struct {
	Parents    int64                    `json:"parents"`
	TotalReach int64                    `json:"total_reach"`
	Issues     []ConsumerIssueCoverage  `json:"issues"`
	Politics   ConsumerPoliticsCoverage `json:"politics"`
}

// RefreshConsumerParents recomputes the consumer_parents materialized view.
// Falls back to the blocking refresh if the view has never been populated.
func (d *DB) RefreshConsumerParents(ctx context.Context) error {
	if _, err := d.Pool.Exec(ctx, d.q.get("RefreshConsumerParents")); err != nil {
		if _, err2 := d.Pool.Exec(ctx, d.q.get("RefreshConsumerParentsBlocking")); err2 != nil {
			return fmt.Errorf("refresh consumer_parents: %w (concurrent attempt: %v)", err2, err)
		}
	}
	return nil
}

// ConsumerCoverageReport computes the spec v6 §1 consumer coverage aggregates.
// Runs inside a read-only transaction with parallel gather disabled so large
// hash joins stay within work_mem and never exhaust small container /dev/shm.
func (d *DB) ConsumerCoverageReport(ctx context.Context) (*ConsumerCoverage, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SET LOCAL max_parallel_workers_per_gather = 0"); err != nil {
		return nil, err
	}

	rep := &ConsumerCoverage{
		Issues: []ConsumerIssueCoverage{},
	}
	if err := tx.QueryRow(ctx, d.q.get("ConsumerParentsSummary")).Scan(&rep.Parents, &rep.TotalReach); err != nil {
		return nil, fmt.Errorf("consumer parents summary: %w", err)
	}

	// Load per-source counts keyed by issue code.
	srcMap := map[string][]ConsumerSourceCount{}
	srows, err := tx.Query(ctx, d.q.get("ConsumerCoverageSourcesByIssue"))
	if err != nil {
		return nil, fmt.Errorf("consumer coverage sources: %w", err)
	}
	defer srows.Close()
	for srows.Next() {
		var issue string
		var sc ConsumerSourceCount
		if err := srows.Scan(&issue, &sc.Source, &sc.Incidents, &sc.Metrics); err != nil {
			return nil, err
		}
		srcMap[issue] = append(srcMap[issue], sc)
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}
	for k := range srcMap {
		sort.Slice(srcMap[k], func(i, j int) bool { return srcMap[k][i].Source < srcMap[k][j].Source })
	}

	// Load per-issue metrics.
	rows, err := tx.Query(ctx, d.q.get("ConsumerCoverageByIssue"))
	if err != nil {
		return nil, fmt.Errorf("consumer coverage by issue: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row ConsumerIssueCoverage
		var coveredReach int64
		if err := rows.Scan(
			&row.IssueCode,
			&row.WithIncident10y,
			&row.WithMetric,
			&row.WithAny,
			&row.DistinctScores,
			&row.ScoreIQR,
			&coveredReach,
			&row.ConflictingChainRecords,
		); err != nil {
			return nil, err
		}
		row.Parents = rep.Parents
		if rep.TotalReach > 0 {
			row.WeightedWithAny = float64(coveredReach) / float64(rep.TotalReach)
		}
		if srcs := srcMap[row.IssueCode]; len(srcs) > 0 {
			row.Sources = srcs
		} else {
			row.Sources = []ConsumerSourceCount{}
		}
		rep.Issues = append(rep.Issues, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Load political axis coverage.
	if err := tx.QueryRow(ctx, d.q.get("ConsumerPoliticsCoverage")).Scan(
		&rep.Politics.PACAxes0,
		&rep.Politics.PACAxes1,
		&rep.Politics.PACAxes2,
		&rep.Politics.EmployeeAxes0,
		&rep.Politics.EmployeeAxes1,
		&rep.Politics.EmployeeAxes2,
	); err != nil {
		return nil, fmt.Errorf("consumer politics coverage: %w", err)
	}

	return rep, nil
}

// FormatConsumerSources renders a deterministic summary like "cpr:12, echo:45(i)/3(m)".
func FormatConsumerSources(srcs []ConsumerSourceCount) string {
	if len(srcs) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(srcs))
	for _, s := range srcs {
		switch {
		case s.Incidents > 0 && s.Metrics > 0:
			parts = append(parts, fmt.Sprintf("%s:%di/%dm", s.Source, s.Incidents, s.Metrics))
		case s.Incidents > 0:
			parts = append(parts, fmt.Sprintf("%s:%d", s.Source, s.Incidents))
		case s.Metrics > 0:
			parts = append(parts, fmt.Sprintf("%s:%dm", s.Source, s.Metrics))
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}
