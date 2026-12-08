package api_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"gopkg.in/yaml.v3"

	"github.com/ostenloo/corpoethics/internal/api"
	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/narrative"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
)

const specPath = "../../api/openapi.yaml"

type openAPISpec struct {
	OpenAPI string `yaml:"openapi"`
	Paths   map[string]map[string]struct {
		OperationID string         `yaml:"operationId"`
		Summary     string         `yaml:"summary"`
		Responses   map[string]any `yaml:"responses"`
	} `yaml:"paths"`
	Components struct {
		Schemas map[string]any `yaml:"schemas"`
	} `yaml:"components"`
}

func loadSpec(t *testing.T) openAPISpec {
	t.Helper()
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read %s: %v", specPath, err)
	}
	var spec openAPISpec
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("parse %s: %v", specPath, err)
	}
	return spec
}

// routerRoutes walks the live chi router and returns every method and path pattern it
// serves, translated into OpenAPI's {param} notation.
func routerRoutes(t *testing.T) map[string]bool {
	t.Helper()
	cfg := &config.Config{DatabaseURL: "x", AdminToken: "x", RateLimitRPM: 100}
	scoring, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	seeds, err := seed.Load("../../seed")
	if err != nil {
		t.Fatal(err)
	}
	narrativeCfg, err := narrative.LoadConfig("../../config/narrative.yaml")
	if err != nil {
		t.Fatal(err)
	}
	handler := api.New(api.Options{
		Config: cfg, Scoring: scoring, Seeds: seeds, Narrative: narrativeCfg,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}).Handler()

	router, ok := handler.(chi.Routes)
	if !ok {
		t.Fatal("the handler is not a chi router")
	}
	out := map[string]bool{}
	err = chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		// chi renders a trailing slash for a sub-router's index route.
		route = strings.TrimSuffix(route, "/")
		if route == "" {
			route = "/"
		}
		out[method+" "+route] = true
		return nil
	})
	if err != nil {
		t.Fatalf("walk routes: %v", err)
	}
	return out
}

// TestOpenAPIMatchesTheRouter is the contract test from spec 8.2: the hand-written
// spec is only useful if it stays in sync, so every documented operation must exist
// on the router and every served route must be documented.
func TestOpenAPIMatchesTheRouter(t *testing.T) {
	spec := loadSpec(t)
	if !strings.HasPrefix(spec.OpenAPI, "3.1") {
		t.Errorf("openapi version = %q, want 3.1.x", spec.OpenAPI)
	}

	routes := routerRoutes(t)
	documented := map[string]bool{}
	for path, methods := range spec.Paths {
		for method := range methods {
			switch method {
			case "get", "post", "patch", "put", "delete", "head", "options":
			default:
				continue // `parameters`, `summary` and friends at the path level
			}
			documented[strings.ToUpper(method)+" "+path] = true
		}
	}

	var missing, undocumented []string
	for route := range routes {
		// /metrics is served by the Prometheus handler for every method chi records.
		if strings.HasSuffix(route, "/metrics") && !strings.HasPrefix(route, "GET") {
			continue
		}
		if !documented[route] {
			undocumented = append(undocumented, route)
		}
	}
	for op := range documented {
		if !routes[op] {
			missing = append(missing, op)
		}
	}
	sort.Strings(missing)
	sort.Strings(undocumented)

	for _, op := range undocumented {
		t.Errorf("the router serves %s but api/openapi.yaml does not document it", op)
	}
	for _, op := range missing {
		t.Errorf("api/openapi.yaml documents %s but the router does not serve it", op)
	}
	t.Logf("%d routes, %d documented operations", len(routes), len(documented))
}

// Every documented operation needs an operationId and a summary, or the spec is not
// usable for generating a client.
func TestOpenAPIOperationsAreComplete(t *testing.T) {
	spec := loadSpec(t)
	seen := map[string]string{}
	for path, methods := range spec.Paths {
		for method, op := range methods {
			switch method {
			case "get", "post", "patch", "put", "delete":
			default:
				continue
			}
			where := strings.ToUpper(method) + " " + path
			if op.OperationID == "" {
				t.Errorf("%s has no operationId", where)
				continue
			}
			if prev, dup := seen[op.OperationID]; dup {
				t.Errorf("operationId %q is used by both %s and %s", op.OperationID, prev, where)
			}
			seen[op.OperationID] = where
			if op.Summary == "" {
				t.Errorf("%s has no summary", where)
			}
			if len(op.Responses) == 0 {
				t.Errorf("%s documents no responses", where)
			}
		}
	}
}

// TestOpenAPIReferencesResolve catches a $ref typo, which otherwise only shows up in
// whatever tool consumes the spec.
func TestOpenAPIReferencesResolve(t *testing.T) {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatal(err)
	}
	spec := loadSpec(t)

	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	components, _ := doc["components"].(map[string]any)

	refPattern := regexp.MustCompile(`#/components/(\w+)/(\w+)`)
	for _, m := range refPattern.FindAllStringSubmatch(string(raw), -1) {
		section, name := m[1], m[2]
		group, ok := components[section].(map[string]any)
		if !ok {
			t.Errorf("$ref %s points at a missing components section", m[0])
			continue
		}
		if _, ok := group[name]; !ok {
			t.Errorf("$ref %s does not resolve", m[0])
		}
	}
	if len(spec.Components.Schemas) < 20 {
		t.Errorf("only %d schemas defined; the response shapes are probably not described",
			len(spec.Components.Schemas))
	}
}

// TestDocumentedErrorShapeIsWhatIsServed checks the actual error body against the
// documented Problem schema's required fields.
func TestDocumentedErrorShapeIsWhatIsServed(t *testing.T) {
	h := newHarness(t)
	req := httptest.NewRequest(http.MethodGet, "/v1/entities/not-a-uuid", nil)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)

	spec := loadSpec(t)
	schemas, _ := spec.Components.Schemas["Problem"].(map[string]any)
	required, _ := schemas["required"].([]any)
	if len(required) == 0 {
		t.Fatal("the Problem schema declares no required fields")
	}

	var body map[string]any
	if err := yaml.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not parseable: %v", err)
	}
	for _, raw := range required {
		field, _ := raw.(string)
		if _, ok := body[field]; !ok {
			t.Errorf("the served problem document is missing the required field %q", field)
		}
	}
}
