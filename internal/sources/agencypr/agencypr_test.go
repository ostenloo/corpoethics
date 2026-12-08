package agencypr

import (
	"strings"
	"testing"
)

func TestParseDOJJSON(t *testing.T) {
	raw := []byte(`{
	  "results": [
	    {
	      "title": "Acme Corp Agrees to Pay $50 Million to Resolve False Claims Act Allegations",
	      "body": "<p>Acme Corp agreed today to pay $50 million in civil penalties.</p>",
	      "url": "/opa/pr/acme-corp-50m",
	      "date": "1733616000"
	    }
	  ]
	}`)
	rels, err := ParseDOJJSON(raw)
	if err != nil {
		t.Fatalf("ParseDOJJSON: %v", err)
	}
	if len(rels) != 1 {
		t.Fatalf("got %d releases, want 1", len(rels))
	}
	r := rels[0]
	if r.URL != "https://www.justice.gov/opa/pr/acme-corp-50m" {
		t.Errorf("url = %q", r.URL)
	}
	if r.PublishedOn == nil || r.PublishedOn.Year() != 2024 {
		t.Errorf("published_on = %v, want 2024", r.PublishedOn)
	}
	if !strings.Contains(r.Body, "$50 million") {
		t.Errorf("body = %q", r.Body)
	}
	if got := guessCompanyHint(r.Title); got != "Acme Corp" {
		t.Errorf("guessCompanyHint = %q, want Acme Corp", got)
	}
}

func TestParseRSS(t *testing.T) {
	xmlBody := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
  <item>
    <title>EEOC Sues Sample Co. for Workplace Harassment</title>
    <link>https://www.eeoc.gov/newsroom/sample-co</link>
    <description>&lt;p&gt;The EEOC filed suit against Sample Co. alleging systemic harassment.&lt;/p&gt;</description>
    <pubDate>Tue, 03 Dec 2024 14:00:00 GMT</pubDate>
  </item>
</channel></rss>`)

	rels, err := ParseRSS("EEOC", xmlBody)
	if err != nil {
		t.Fatalf("ParseRSS: %v", err)
	}
	if len(rels) != 1 {
		t.Fatalf("got %d releases, want 1", len(rels))
	}
	if rels[0].Agency != "EEOC" || rels[0].PublishedOn == nil || rels[0].PublishedOn.Format("2006-01-02") != "2024-12-03" {
		t.Errorf("release = %+v", rels[0])
	}
}
