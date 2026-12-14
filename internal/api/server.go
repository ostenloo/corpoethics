package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/time/rate"

	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/narrative"
	"github.com/ostenloo/corpoethics/internal/quiz"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
)

// Server holds everything the handlers need.
//
// The API is read-mostly and never calls an LLM, in any phase: internal/llm is not
// importable from here, and a test in cmd/api enforces that (spec 5.8).
type Server struct {
	db        *db.DB
	cfg       *config.Config
	scoring   *score.Config
	quizCfg   *quiz.Config
	seeds     *seed.Seeds
	resolver  *resolve.Resolver
	narrative *narrative.Config
	log       *slog.Logger

	availMu              sync.RWMutex
	lastGoodAvailability []db.QuizIssueAvailability

	limiters          *ipLimiter
	editTokenLimiters *ipLimiter
	metrics           *metrics
	// enqueue triggers an ingest from the admin route. It is nil when the API runs
	// without a queue, in which case the route reports that plainly.
	enqueue func(ctx context.Context, sourceName string) error
}

// Options configure a server.
type Options struct {
	DB         *db.DB
	Config     *config.Config
	Scoring    *score.Config
	QuizConfig *quiz.Config
	Seeds      *seed.Seeds
	Narrative  *narrative.Config
	Log        *slog.Logger
	Enqueue    func(ctx context.Context, sourceName string) error
}

// New builds the server and its router.
func New(o Options) *Server {
	qcfg := o.QuizConfig
	if qcfg == nil {
		if loaded, err := quiz.LoadConfig("config/quiz.yaml"); err == nil {
			qcfg = loaded
		} else {
			qcfg = quiz.DefaultConfig()
		}
	}
	s := &Server{
		db: o.DB, cfg: o.Config, scoring: o.Scoring, quizCfg: qcfg, seeds: o.Seeds,
		narrative: o.Narrative, log: o.Log,
		resolver:          &resolve.Resolver{DB: o.DB, Cfg: o.Scoring, Seeds: o.Seeds},
		limiters:          newIPLimiter(o.Config.RateLimitRPM),
		editTokenLimiters: newIPLimiter(10), // 10 failed edit-token checks per minute per IP (spec v3)
		metrics:           newMetrics(),
		enqueue:           o.Enqueue,
	}
	return s
}

// Handler builds the HTTP routes.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(s.recoverer)
	r.Use(s.observe)
	r.Use(s.rateLimit)

	// Operational endpoints, outside /v1 and outside the rate limit's intent.
	r.Get("/healthz", s.handleHealthz)
	r.Get("/readyz", s.handleReadyz)
	r.Handle("/metrics", promhttp.HandlerFor(s.metrics.registry, promhttp.HandlerOpts{}))

	r.Route("/v1", func(r chi.Router) {
		r.Get("/issues", s.handleIssues)
		r.Get("/categories", s.handleCategories)
		r.Get("/categories/{code}/entities", s.handleCategoryEntities)
		r.Get("/politics/map", s.handlePoliticsMap)
		r.Get("/quiz", s.handleQuiz)
		r.Get("/featured_chains", s.handleFeaturedChains)
		r.Get("/search", s.handleSearch)
		r.Get("/products/gtin/{gtin}", s.handleProductByGTIN)

		r.Route("/entities/{id}", func(r chi.Router) {
			r.Get("/", s.handleEntity)
			r.Get("/lineage", s.handleLineage)
			r.Get("/subsidiaries", s.handleSubsidiaries)
			r.Get("/incidents", s.handleIncidents)
			r.Get("/explorer", s.handleExplorer)
			r.Get("/scores", s.handleScores)
			r.Get("/political", s.handlePolitical)
			r.Get("/alternatives", s.handleAlternatives)
		})

		r.Post("/profiles", s.handleCreateProfile)
		r.Patch("/profiles/{id}", s.handlePatchProfile)
		r.Get("/profiles/{id}", s.handleGetProfile)
		r.Get("/profiles/{id}/report", s.handleReport)
		r.Get("/profiles/{id}/map", s.handleMap)
		r.Delete("/profiles/{id}", s.handleDeleteProfile)

		r.Get("/meta/sources", s.handleMetaSources)
		r.Get("/meta/coverage", s.handleMetaCoverage)
		r.Post("/feedback", s.handleSubmitFeedback)

		r.Route("/admin", func(r chi.Router) {
			r.Use(s.requireAdmin)
			r.Get("/review", s.handleListReview)
			r.Get("/review/{id}", s.handleGetReview)
			r.Post("/review/{id}", s.handleDecideReview)
			r.Get("/corrections", s.handleListCorrections)
			r.Post("/corrections", s.handleCreateCorrection)
			r.Get("/llm", s.handleAdminLLM)
			r.Get("/unresolved", s.handleListUnresolved)
			r.Post("/unresolved/{norm}", s.handleResolveUnresolved)
			r.Post("/sources/{name}/run", s.handleRunSource)
		})
	})

	// Anything else is a 404 in the documented error format, not chi's plain text.
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		notFound(w, r, "no such endpoint")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, r, http.StatusMethodNotAllowed, "method-not-allowed",
			"Method not allowed", r.Method+" is not allowed on this endpoint")
	})
	return r
}

// envelope is the frame every successful /v1 response carries (spec 7).
type envelope struct {
	AsOf           *time.Time       `json:"as_of"`
	ScoringVersion string           `json:"scoring_version"`
	Attribution    []db.Attribution `json:"attribution"`
	Data           any              `json:"data,omitempty"`
}

// respond writes a JSON body with the shared envelope fields, an ETag and the
// caching headers. Payload fields are merged into the top level so the documented
// shapes (for example the report) stay flat.
func (s *Server) respond(w http.ResponseWriter, r *http.Request, status int, asOf *time.Time, sources []string, payload map[string]any) {
	attribution, err := s.db.AttributionFor(r.Context(), sources)
	if err != nil {
		s.log.Warn("attribution lookup failed", "err", err)
		attribution = []db.Attribution{}
	}

	body := map[string]any{
		"as_of":           asOf,
		"scoring_version": s.scoring.Version,
		"attribution":     attribution,
	}
	for k, v := range payload {
		body[k] = v
	}

	raw, err := json.Marshal(body)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	sum := sha256.Sum256(raw)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", "application/json")
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

// requireAdmin gates the admin routes on ADMIN_TOKEN (spec 7).
func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.AdminToken == "" {
			unauthorized(w, r, "admin routes are disabled: ADMIN_TOKEN is not set")
			return
		}
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if token == "" {
			token = r.Header.Get("X-Admin-Token")
		}
		// Constant-time, so a wrong token leaks nothing through timing.
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.AdminToken)) != 1 {
			unauthorized(w, r, "a valid admin token is required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ipLimiter is a per-IP token bucket (spec 7: 60 requests a minute, configurable).
type ipLimiter struct {
	mu       sync.Mutex
	perMin   int
	buckets  map[string]*bucket
	lastSeen time.Time
}

type bucket struct {
	limiter *rate.Limiter
	seen    time.Time
}

func newIPLimiter(perMin int) *ipLimiter {
	if perMin <= 0 {
		perMin = 60
	}
	return &ipLimiter{perMin: perMin, buckets: map[string]*bucket{}}
}

func (l *ipLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	b, ok := l.buckets[ip]
	if !ok {
		b = &bucket{limiter: rate.NewLimiter(rate.Limit(float64(l.perMin)/60), l.perMin)}
		l.buckets[ip] = b
	}
	b.seen = now

	// Sweep idle buckets occasionally so a long-running server does not grow a
	// bucket per address forever.
	if now.Sub(l.lastSeen) > 10*time.Minute {
		for addr, old := range l.buckets {
			if now.Sub(old.seen) > 30*time.Minute {
				delete(l.buckets, addr)
			}
		}
		l.lastSeen = now
	}
	return b.limiter.Allow()
}

func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/healthz") ||
			strings.HasPrefix(r.URL.Path, "/readyz") ||
			strings.HasPrefix(r.URL.Path, "/metrics") {
			next.ServeHTTP(w, r)
			return
		}
		ip := clientIP(r)
		if !s.limiters.allow(ip) {
			s.metrics.rateLimited.Inc()
			w.Header().Set("Retry-After", "60")
			tooManyRequests(w, r, fmt.Sprintf("the limit is %d requests a minute", s.cfg.RateLimitRPM))
			return
		}
		next.ServeHTTP(w, r)
	})
}

var tailscalePrefix = netip.MustParsePrefix("100.64.0.0/10")

func isTrustedProxy(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || tailscalePrefix.Contains(addr)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap()
	if isTrustedProxy(peer) {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
			if ip, err := netip.ParseAddr(cf); err == nil {
				return ip.Unmap().String()
			}
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			for _, part := range strings.Split(xff, ",") {
				if ip, err := netip.ParseAddr(strings.TrimSpace(part)); err == nil {
					return ip.Unmap().String()
				}
			}
		}
	}
	return peer.String()
}

// recoverer turns a panic into a problem document rather than a dropped connection.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic serving request", logValue(r), "panic", rec)
				writeProblem(w, r, http.StatusInternalServerError, "internal",
					"Internal error", "the request could not be completed")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// metrics is the Prometheus surface exposed at /metrics.
type metrics struct {
	registry    *prometheus.Registry
	requests    *prometheus.CounterVec
	duration    *prometheus.HistogramVec
	rateLimited prometheus.Counter
}

func newMetrics() *metrics {
	reg := prometheus.NewRegistry()
	m := &metrics{
		registry: reg,
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "corpoethics_http_requests_total",
			Help: "HTTP requests by route and status.",
		}, []string{"route", "method", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "corpoethics_http_request_duration_seconds",
			Help:    "Request duration by route.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
		}, []string{"route", "method"}),
		rateLimited: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "corpoethics_rate_limited_total",
			Help: "Requests rejected by the per-IP rate limit.",
		}),
	}
	reg.MustRegister(m.requests, m.duration, m.rateLimited,
		prometheus.NewGoCollector(), prometheus.NewProcessCollector(prometheus.ProcessCollectorOpts{}))
	return m
}

func (s *Server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)

		route := chi.RouteContext(r.Context()).RoutePattern()
		if route == "" {
			route = "unmatched"
		}
		s.metrics.requests.WithLabelValues(route, r.Method,
			fmt.Sprint(ww.Status())).Inc()
		s.metrics.duration.WithLabelValues(route, r.Method).
			Observe(time.Since(started).Seconds())

		// The report endpoint has a latency budget, so a slow one is worth a line.
		if d := time.Since(started); d > 500*time.Millisecond {
			s.log.Warn("slow request", logValue(r), "duration", d.Round(time.Millisecond))
		}
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

// handleReadyz reports whether the database is reachable, which is what readiness
// means for a read-mostly API.
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.Pool.Ping(ctx); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"unavailable","reason":"database"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ready"}`))
}
