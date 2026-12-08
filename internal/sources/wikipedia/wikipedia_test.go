package wikipedia

import (
	"strings"
	"testing"
)

func TestExtractSectionsFiltersHeadingsAndMapsRefs(t *testing.T) {
	sample := `
<h2>History</h2>
<p>Founded in 1995 in Seattle.</p>
<h2>Controversies and lawsuits<span class="mw-editsection">[edit]</span></h2>
<p>In 2023, Example Corp paid $18 million to settle environmental pollution claims.<sup class="reference"><a href="#cite_note-epa-1">[1]</a></sup></p>
<p>A separate labor dispute was filed in 2024.<sup class="reference"><a href="#cite_note-nlrb-2">[2]</a></sup></p>
<h2>Products</h2>
<p>Sells household goods.</p>
<ol class="references">
  <li id="cite_note-epa-1"><a href="https://www.epa.gov/enforcement/example-2023">EPA settlement</a></li>
  <li id="cite_note-nlrb-2"><a href="https://www.reuters.com/business/example-labor-2024">Reuters</a></li>
</ol>`

	secs := ExtractSections(sample, nil)
	if len(secs) != 1 {
		t.Fatalf("got %d sections, want 1 (only Controversies and lawsuits): %+v", len(secs), secs)
	}
	s := secs[0]
	if s.Heading != "Controversies and lawsuits" {
		t.Errorf("heading = %q, want Controversies and lawsuits", s.Heading)
	}
	if !strings.Contains(s.Body, "[1]") || !strings.Contains(s.Body, "[2]") {
		t.Errorf("expected numbered citation markers in body: %q", s.Body)
	}
	if len(s.Refs) != 2 {
		t.Fatalf("got %d refs, want 2: %+v", len(s.Refs), s.Refs)
	}
	if s.Refs[0].RefNum != 1 || s.Refs[0].URL != "https://www.epa.gov/enforcement/example-2023" {
		t.Errorf("ref[0] = %+v", s.Refs[0])
	}
	if s.Refs[1].RefNum != 2 || s.Refs[1].URL != "https://www.reuters.com/business/example-labor-2024" {
		t.Errorf("ref[1] = %+v", s.Refs[1])
	}
}

func TestExtractAllContentSectionsSkipsBoilerplate(t *testing.T) {
	sample := `
<h2>Working conditions</h2>
<p>Warehouse employees reported injuries and strict quotas across distribution centers in 2023.</p>
<h2>Taxation</h2>
<p>European regulators investigated tax arrangements in Luxembourg over a decade.</p>
<h2>See also</h2>
<p>List of corporate scandals and related topics.</p>
<h2>References</h2>
<p>Ref list text that is longer than forty characters to verify filtering.</p>`

	secs := ExtractAllContentSections(sample)
	if len(secs) != 2 {
		t.Fatalf("got %d sections, want 2: %+v", len(secs), secs)
	}
	if secs[0].Heading != "Working conditions" || secs[1].Heading != "Taxation" {
		t.Errorf("headings = %q, %q", secs[0].Heading, secs[1].Heading)
	}
}

func TestCriticismCandidates(t *testing.T) {
	got := CriticismCandidates("Amazon (company)")
	want := map[string]bool{
		"Criticism of Amazon (company)": true,
		"Criticism of Amazon":           true,
		"Amazon controversies":          true,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %d candidates", got, len(want))
	}
	for _, c := range got {
		if !want[c] {
			t.Errorf("unexpected candidate %q", c)
		}
	}
}

func TestSplitSectionBody(t *testing.T) {
	body := strings.Repeat("Acme Corp paid a fine for violating labor standards. ", 100)
	chunks := SplitSectionBody(body, 500)
	if len(chunks) < 10 {
		t.Fatalf("got %d chunks, want >= 10", len(chunks))
	}
	for i, ch := range chunks {
		if len(ch) > 500 {
			t.Errorf("chunk %d length %d > 500", i, len(ch))
		}
	}
}
