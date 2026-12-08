package gleif

import (
	"archive/zip"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestParseGLEIFRelationships(t *testing.T) {
	csvBody := `Relationship.StartNode.NodeID,Relationship.StartNode.NodeIDType,Relationship.EndNode.NodeID,Relationship.EndNode.NodeIDType,Relationship.RelationshipType,Relationship.RelationshipStatus,Relationship.Period.1.startDate,Relationship.Period.1.endDate,Relationship.Period.1.periodType
549300CHILD000000001,LEI,549300PARENT00000001,LEI,IS_DIRECTLY_CONSOLIDATED_BY,ACTIVE,2018-04-01T00:00:00.000Z,,RELATIONSHIP_PERIOD
549300CHILD000000001,LEI,549300ULTIM000000001,LEI,IS_ULTIMATELY_CONSOLIDATED_BY,ACTIVE,2018-04-01T00:00:00.000Z,,RELATIONSHIP_PERIOD
549300FUND0000000001,LEI,549300MGR00000000001,LEI,IS_FUND-MANAGED_BY,ACTIVE,2015-01-01T00:00:00.000Z,,RELATIONSHIP_PERIOD
549300INACT000000001,LEI,549300PARENT00000001,LEI,IS_DIRECTLY_CONSOLIDATED_BY,INACTIVE,2010-01-01T00:00:00.000Z,2020-01-01T00:00:00.000Z,RELATIONSHIP_PERIOD
549300BRANC000000001,LEI,549300PARENT00000001,LEI,IS_INTERNATIONAL_BRANCH_OF,ACTIVE,2021-06-15T00:00:00.000Z,,RELATIONSHIP_PERIOD
`
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "rr.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("gleif-rr.csv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, csvBody); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	s := &Source{Base: &sources.Base{RunID: 1}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	batch := sources.RawBatch{RunID: 1, Files: []sources.RawFile{{ID: 7, Path: zipPath, Tag: "gleif-rr"}}}

	var edges []sources.EdgeRecord
	for rec, err := range s.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		edges = append(edges, rec.(sources.EdgeRecord))
	}
	if len(edges) != 2 {
		t.Fatalf("got %d edges, want 2 (direct subsidiary + active branch only): %+v", len(edges), edges)
	}
	if edges[0].Relation != db.RelSubsidiary || edges[0].Child.Value != "549300CHILD000000001" || edges[0].Parent.Value != "549300PARENT00000001" {
		t.Errorf("edge[0] = %+v", edges[0])
	}
	if edges[0].ValidFrom == nil || edges[0].ValidFrom.Format("2006-01-02") != "2018-04-01" {
		t.Errorf("edge[0].ValidFrom = %v, want 2018-04-01", edges[0].ValidFrom)
	}
	if edges[0].Child.CreateIfMissing || edges[0].Parent.CreateIfMissing {
		t.Errorf("gleif must not invent unlinked entities when LEI is unknown")
	}
	if edges[1].Relation != db.RelSubsidiary || edges[1].Child.Value != "549300BRANC000000001" {
		t.Errorf("edge[1] = %+v", edges[1])
	}
}
