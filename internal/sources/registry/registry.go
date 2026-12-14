// Package registry wires the concrete adapters to their names. It is the only place
// that imports every source package, which keeps the contract in internal/sources
// free of import cycles.
package registry

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
	"github.com/ostenloo/corpoethics/internal/sources/cabreach"
	"github.com/ostenloo/corpoethics/internal/sources/cfpb"
	"github.com/ostenloo/corpoethics/internal/sources/cpr"
	"github.com/ostenloo/corpoethics/internal/sources/cpsc"
	"github.com/ostenloo/corpoethics/internal/sources/dol"
	"github.com/ostenloo/corpoethics/internal/sources/echo"
	"github.com/ostenloo/corpoethics/internal/sources/fdacompliance"
	"github.com/ostenloo/corpoethics/internal/sources/fec"
	"github.com/ostenloo/corpoethics/internal/sources/fsis"
	"github.com/ostenloo/corpoethics/internal/sources/ftc"
	"github.com/ostenloo/corpoethics/internal/sources/ghgrp"
	"github.com/ostenloo/corpoethics/internal/sources/gleif"
	"github.com/ostenloo/corpoethics/internal/sources/hhsocr"
	"github.com/ostenloo/corpoethics/internal/sources/lda"
	"github.com/ostenloo/corpoethics/internal/sources/nhtsa"
	"github.com/ostenloo/corpoethics/internal/sources/nlrb"
	"github.com/ostenloo/corpoethics/internal/sources/off"
	"github.com/ostenloo/corpoethics/internal/sources/openfda"
	"github.com/ostenloo/corpoethics/internal/sources/opensanctions"
	"github.com/ostenloo/corpoethics/internal/sources/oshasir"
	"github.com/ostenloo/corpoethics/internal/sources/rollcall"
	"github.com/ostenloo/corpoethics/internal/sources/sec"
	"github.com/ostenloo/corpoethics/internal/sources/seclit"
	"github.com/ostenloo/corpoethics/internal/sources/secxbrl"
	"github.com/ostenloo/corpoethics/internal/sources/tri"
	"github.com/ostenloo/corpoethics/internal/sources/wikidata"
	"github.com/ostenloo/corpoethics/internal/sources/wikirate"
)

// Deps are what every adapter needs.
type Deps struct {
	DB    *db.DB
	Store *sources.RawStore
	Cfg   *score.Config
	Log   *slog.Logger
}

// builder constructs one adapter once its source row and loader exist.
type builder func(base *sources.Base, log *slog.Logger) sources.Source

// builders is the v1 source set. Order matters for bootstrap: ownership first, so the
// incident sources have a graph to resolve their parties against (spec 5.1).
var builders = []struct {
	Name  string
	Build builder
	// Ownership marks the sources that build the graph rather than attach to it.
	Ownership bool
}{
	{"wikidata", func(b *sources.Base, l *slog.Logger) sources.Source { return wikidata.New(b, l) }, true},
	{"sec", func(b *sources.Base, l *slog.Logger) sources.Source { return sec.New(b, l) }, true},
	{"gleif", func(b *sources.Base, l *slog.Logger) sources.Source { return gleif.New(b, l) }, true},
	{"off", func(b *sources.Base, l *slog.Logger) sources.Source { return off.New(b, l) }, true},
	{"osha", func(b *sources.Base, l *slog.Logger) sources.Source { return dol.NewOSHA(b, l) }, false},
	{"whd", func(b *sources.Base, l *slog.Logger) sources.Source { return dol.NewWHD(b, l) }, false},
	{"echo", func(b *sources.Base, l *slog.Logger) sources.Source { return echo.New(b, l) }, false},
	{"openfda", func(b *sources.Base, l *slog.Logger) sources.Source { return openfda.New(b, l) }, false},
	{"cpsc", func(b *sources.Base, l *slog.Logger) sources.Source { return cpsc.New(b, l) }, false},
	{"nhtsa", func(b *sources.Base, l *slog.Logger) sources.Source { return nhtsa.New(b, l) }, false},
	{"cpr", func(b *sources.Base, l *slog.Logger) sources.Source { return cpr.New(b, l) }, false},
	{"fec", func(b *sources.Base, l *slog.Logger) sources.Source { return fec.New(b, l) }, false},
	{"fec_indiv", func(b *sources.Base, l *slog.Logger) sources.Source { return fec.NewIndiv(b, l) }, false},
	{"fec_corp", func(b *sources.Base, l *slog.Logger) sources.Source { return fec.NewCorp(b, l) }, false},
	{"lda", func(b *sources.Base, l *slog.Logger) sources.Source { return lda.New(b, l) }, false},
	{"lda203", func(b *sources.Base, l *slog.Logger) sources.Source { return lda.New203(b, l) }, false},
	{"ghgrp", func(b *sources.Base, l *slog.Logger) sources.Source { return ghgrp.New(b, l) }, false},
	{"opensanctions", func(b *sources.Base, l *slog.Logger) sources.Source { return opensanctions.New(b, l) }, false},
	{"nlrb", func(b *sources.Base, l *slog.Logger) sources.Source { return nlrb.New(b, l) }, false},
	{"hhs_ocr", func(b *sources.Base, l *slog.Logger) sources.Source { return hhsocr.New(b, l) }, false},
	{"wikirate", func(b *sources.Base, l *slog.Logger) sources.Source { return wikirate.New(b, l) }, false},
	{"bcorp", func(b *sources.Base, l *slog.Logger) sources.Source { return wikirate.NewBCorp(b, l) }, false},
	{"rollcall", func(b *sources.Base, l *slog.Logger) sources.Source { return rollcall.New(b, l) }, false},
	{"cfpb", func(b *sources.Base, l *slog.Logger) sources.Source { return cfpb.New(b, l) }, false},
	{"tri", func(b *sources.Base, l *slog.Logger) sources.Source { return tri.New(b, l) }, false},
	{"fsis", func(b *sources.Base, l *slog.Logger) sources.Source { return fsis.New(b, l) }, false},
	{"sec_xbrl_tax", func(b *sources.Base, l *slog.Logger) sources.Source { return secxbrl.New(b, l) }, false},
	{"ca_breach", func(b *sources.Base, l *slog.Logger) sources.Source { return cabreach.New(b, l) }, false},
	{"sec_lit", func(b *sources.Base, l *slog.Logger) sources.Source { return seclit.New(b, l) }, false},
	{"ftc", func(b *sources.Base, l *slog.Logger) sources.Source { return ftc.New(b, l) }, false},
	{"fda_compliance", func(b *sources.Base, l *slog.Logger) sources.Source { return fdacompliance.New(b, l) }, false},
	{"osha_sir", func(b *sources.Base, l *slog.Logger) sources.Source { return oshasir.New(b, l) }, false},
}

// Build constructs one adapter by name.
func Build(d Deps, name string) (sources.Source, error) {
	for _, b := range builders {
		if b.Name != name {
			continue
		}
		sourceID, err := d.DB.SourceIDByName(context.Background(), name)
		if err != nil {
			return nil, err
		}
		base := &sources.Base{
			Store:  d.Store,
			Loader: sources.NewLoader(d.DB, d.Cfg, sourceID, name, d.Log),
		}
		return b.Build(base, d.Log.With("source", name)), nil
	}
	return nil, fmt.Errorf("no adapter named %q (have %v)", name, Names())
}

// All constructs every v1 adapter, ownership sources first.
func All(d Deps) ([]sources.Source, error) {
	var out []sources.Source
	for _, b := range builders {
		s, err := Build(d, b.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// OwnershipNames lists the sources that build the ownership graph, in bootstrap
// order.
func OwnershipNames() []string {
	var out []string
	for _, b := range builders {
		if b.Ownership {
			out = append(out, b.Name)
		}
	}
	return out
}

// IncidentNames lists the sources that attach incidents and signals to the graph.
func IncidentNames() []string {
	var out []string
	for _, b := range builders {
		if !b.Ownership {
			out = append(out, b.Name)
		}
	}
	return out
}

// Names lists every adapter this build carries.
func Names() []string {
	out := make([]string, 0, len(builders))
	for _, b := range builders {
		out = append(out, b.Name)
	}
	sort.Strings(out)
	return out
}
