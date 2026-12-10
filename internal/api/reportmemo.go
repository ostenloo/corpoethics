package api

import (
	"strings"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
)

// reportScope is an entity plus its controlled descendants, with the roll-up weight
// each one carries.
type reportScope struct {
	ids     []uuid.UUID
	weights map[uuid.UUID]float64
}

// reportMemo caches the per-entity work inside one report. A 30-item profile usually
// names fewer than 30 distinct parents — several products often share one owner — and
// without this each repeat costs a fresh set of round trips.
//
// It lives for one request only, so it cannot serve stale data across requests.
type reportMemo struct {
	lineages     map[uuid.UUID][]db.LineageStep
	scopes       map[uuid.UUID]reportScope
	incidentSets map[uuid.UUID][]db.Incident
	politicals   map[uuid.UUID][]db.PoliticalFlow
	alts         map[uuid.UUID][]map[string]any
	cats         map[uuid.UUID][]db.Category
	peerSets     map[string][]uuid.UUID
}

func newReportMemo() *reportMemo {
	return &reportMemo{
		lineages:     map[uuid.UUID][]db.LineageStep{},
		scopes:       map[uuid.UUID]reportScope{},
		incidentSets: map[uuid.UUID][]db.Incident{},
		politicals:   map[uuid.UUID][]db.PoliticalFlow{},
		alts:         map[uuid.UUID][]map[string]any{},
		cats:         map[uuid.UUID][]db.Category{},
		peerSets:     map[string][]uuid.UUID{},
	}
}

func (m *reportMemo) categories(id uuid.UUID, load func() ([]db.Category, error)) ([]db.Category, error) {
	if v, ok := m.cats[id]; ok {
		return v, nil
	}
	v, err := load()
	if err != nil {
		return nil, err
	}
	m.cats[id] = v
	return v, nil
}

func (m *reportMemo) peers(codes []string, load func() ([]uuid.UUID, error)) ([]uuid.UUID, error) {
	key := strings.Join(codes, ",")
	if v, ok := m.peerSets[key]; ok {
		return v, nil
	}
	v, err := load()
	if err != nil {
		return nil, err
	}
	m.peerSets[key] = v
	return v, nil
}

func (m *reportMemo) lineage(id uuid.UUID, load func() ([]db.LineageStep, error)) ([]db.LineageStep, error) {
	if v, ok := m.lineages[id]; ok {
		return v, nil
	}
	v, err := load()
	if err != nil {
		return nil, err
	}
	m.lineages[id] = v
	return v, nil
}

func (m *reportMemo) scope(id uuid.UUID, load func() (reportScope, error)) (reportScope, error) {
	if v, ok := m.scopes[id]; ok {
		return v, nil
	}
	v, err := load()
	if err != nil {
		return reportScope{}, err
	}
	m.scopes[id] = v
	return v, nil
}

func (m *reportMemo) incidents(id uuid.UUID, load func() ([]db.Incident, error)) ([]db.Incident, error) {
	if v, ok := m.incidentSets[id]; ok {
		return v, nil
	}
	v, err := load()
	if err != nil {
		return nil, err
	}
	m.incidentSets[id] = v
	return v, nil
}

func (m *reportMemo) political(id uuid.UUID, load func() ([]db.PoliticalFlow, error)) ([]db.PoliticalFlow, error) {
	if v, ok := m.politicals[id]; ok {
		return v, nil
	}
	v, err := load()
	if err != nil {
		return nil, err
	}
	m.politicals[id] = v
	return v, nil
}

func (m *reportMemo) alternatives(id uuid.UUID, load func() ([]map[string]any, error)) ([]map[string]any, error) {
	if v, ok := m.alts[id]; ok {
		return v, nil
	}
	v, err := load()
	if err != nil {
		return nil, err
	}
	m.alts[id] = v
	return v, nil
}
