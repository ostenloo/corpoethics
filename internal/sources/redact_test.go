package sources_test

import (
	"testing"

	"github.com/ostenloo/corpoethics/internal/sources"
)

// Several of these APIs take their credential in the query string, so a URL in a log
// line or an error message is a secret. The first FEC run printed the live key in
// every warning it logged.
func TestRedactURLHidesCredentials(t *testing.T) {
	cases := []struct{ in, want string }{
		{
			"https://api.open.fec.gov/v1/schedules/schedule_b/?api_key=SECRET123&committee_id=C00089136",
			"https://api.open.fec.gov/v1/schedules/schedule_b/?api_key=REDACTED&committee_id=C00089136",
		},
		{
			"https://apiprod.dol.gov/v4/get/osha/inspection/json?X-API-KEY=SECRET123&limit=1000",
			"https://apiprod.dol.gov/v4/get/osha/inspection/json?X-API-KEY=REDACTED&limit=1000",
		},
		{
			"https://example.gov/data?apikey=SECRET123",
			"https://example.gov/data?apikey=REDACTED",
		},
		{
			"https://example.gov/data?token=SECRET123&x=1",
			"https://example.gov/data?token=REDACTED&x=1",
		},
		// Nothing secret: left exactly as it was, so raw-file labels stay stable.
		{
			"https://corporate-prosecution-registry.com/media/corp-crime.csv",
			"https://corporate-prosecution-registry.com/media/corp-crime.csv",
		},
		{
			"https://api.fda.gov/food/enforcement.json?limit=1000&skip=0",
			"https://api.fda.gov/food/enforcement.json?limit=1000&skip=0",
		},
	}
	for _, c := range cases {
		got := sources.RedactURL(c.in)
		if got != c.want {
			t.Errorf("RedactURL(%q)\n  = %q\n want %q", c.in, got, c.want)
		}
		if got != c.want || containsSecret(got) {
			t.Errorf("RedactURL(%q) still leaks the credential: %q", c.in, got)
		}
	}
}

func containsSecret(s string) bool {
	for i := 0; i+9 <= len(s); i++ {
		if s[i:i+9] == "SECRET123" {
			return true
		}
	}
	return false
}
