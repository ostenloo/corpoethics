package sources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/ostenloo/corpoethics/internal/db"
)

// RawFile is one downloaded file, recorded so every parsed row links back to it.
type RawFile struct {
	ID     int64
	URL    string
	Path   string
	SHA256 []byte
	Bytes  int64
	Tag    string // the adapter's own label for this file ("inspections", "page-3")
}

// RawBatch is everything one Fetch wrote.
type RawBatch struct {
	RunID   int64
	Files   []RawFile
	Partial bool // true when a resumable walk made progress but is not yet complete (spec v6 §2.1)
}

// File returns the first file with the given tag.
func (b RawBatch) File(tag string) (RawFile, bool) {
	for _, f := range b.Files {
		if f.Tag == tag {
			return f, true
		}
	}
	return RawFile{}, false
}

// FilesWithTag returns every file carrying the tag, in fetch order.
func (b RawBatch) FilesWithTag(tag string) []RawFile {
	var out []RawFile
	for _, f := range b.Files {
		if f.Tag == tag {
			out = append(out, f)
		}
	}
	return out
}

// RawStore fetches URLs and writes them to content-addressed files under
// data/raw/<source>/<run_id>/<sha256>.<ext>, recording each in raw_files.
type RawStore struct {
	DB     *db.DB
	Dir    string
	Client *http.Client
	Log    *slog.Logger
	// UserAgent is sent on every request. Some sources (SEC) require a contact
	// address in it and reject requests without one.
	UserAgent string
	limiters  map[string]*rate.Limiter
}

// NewRawStore builds a store rooted at dir.
func NewRawStore(d *db.DB, dir string, log *slog.Logger, userAgent string) *RawStore {
	if userAgent == "" {
		userAgent = "corpoethics/1.0 (+https://github.com/ostenloo/corpoethics)"
	}
	return &RawStore{
		DB:  d,
		Dir: dir,
		Log: log,
		Client: &http.Client{
			Timeout: 10 * time.Minute,
		},
		UserAgent: userAgent,
		limiters:  map[string]*rate.Limiter{},
	}
}

// Limit sets a per-host request rate. SEC asks for no more than 10 requests a second.
func (s *RawStore) Limit(host string, perSecond float64, burst int) {
	s.limiters[host] = rate.NewLimiter(rate.Limit(perSecond), burst)
}

func (s *RawStore) wait(ctx context.Context, host string) error {
	if l, ok := s.limiters[host]; ok {
		return l.Wait(ctx)
	}
	return nil
}

// FetchOptions tune one download.
type FetchOptions struct {
	Tag     string
	Ext     string
	Headers map[string]string
	// Retries is the number of extra attempts on a 5xx or network error.
	Retries int
}

// Fetch downloads a URL into the run's raw directory and records it. The file name is
// its SHA-256, so an unchanged file downloaded twice occupies one path, and the
// returned RawFile carries the raw_files id that parsed rows reference.
func (s *RawStore) Fetch(ctx context.Context, source string, runID int64, url string, opt FetchOptions) (RawFile, error) {
	if opt.Ext == "" {
		opt.Ext = extFromURL(url)
	}
	if opt.Retries == 0 {
		opt.Retries = 3
	}

	var lastErr error
	for attempt := 0; attempt <= opt.Retries; attempt++ {
		if attempt > 0 {
			delay := time.Duration(1<<attempt) * time.Second
			s.Log.Warn("retrying fetch", "source", source, "url", RedactURL(url),
				"attempt", attempt, "delay", delay, "err", lastErr)
			select {
			case <-ctx.Done():
				return RawFile{}, ctx.Err()
			case <-time.After(delay):
			}
		}
		f, err := s.fetchOnce(ctx, source, runID, url, opt)
		if err == nil {
			return f, nil
		}
		lastErr = err
		if !retryable(err) {
			return RawFile{}, err
		}
	}
	return RawFile{}, fmt.Errorf("fetch %s: %w", RedactURL(url), lastErr)
}

func (s *RawStore) fetchOnce(ctx context.Context, source string, runID int64, url string, opt FetchOptions) (RawFile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return RawFile{}, err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	// Accept-Encoding is deliberately left to the transport. Setting it by hand
	// turns off Go's transparent decompression, which silently stores a gzip stream
	// under a .json name and fails at parse time. Files that are themselves
	// compressed (.csv.gz, .zip) are unaffected: that is the file's own format, not
	// a transfer encoding.
	for k, v := range opt.Headers {
		req.Header.Set(k, v)
	}
	if err := s.wait(ctx, req.URL.Host); err != nil {
		return RawFile{}, err
	}

	resp, err := s.Client.Do(req)
	if err != nil {
		return RawFile{}, &httpError{retry: true, err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return RawFile{}, &httpError{retry: true,
			err: fmt.Errorf("%s returned %s", RedactURL(url), resp.Status)}
	}
	if resp.StatusCode != http.StatusOK {
		return RawFile{}, &httpError{
			err: fmt.Errorf("%s returned %s", RedactURL(url), resp.Status)}
	}

	dir := filepath.Join(s.Dir, source, fmt.Sprint(runID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return RawFile{}, err
	}
	tmp, err := os.CreateTemp(dir, ".partial-*")
	if err != nil {
		return RawFile{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hash), resp.Body)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return RawFile{}, &httpError{retry: true, err: fmt.Errorf("read %s: %w", RedactURL(url), err)}
	}

	sum := hash.Sum(nil)
	final := filepath.Join(dir, hex.EncodeToString(sum)+opt.Ext)
	if err := os.Rename(tmpName, final); err != nil {
		return RawFile{}, err
	}

	id, err := s.DB.InsertRawFile(ctx, runID, RedactURL(url), sum, final, written)
	if err != nil {
		return RawFile{}, fmt.Errorf("record raw file: %w", err)
	}
	s.Log.Info("fetched", "source", source, "url", RedactURL(url), "bytes", written, "path", final)
	return RawFile{ID: id, URL: RedactURL(url), Path: final, SHA256: sum, Bytes: written, Tag: opt.Tag}, nil
}

// Save writes bytes the adapter produced itself (a SPARQL response body, a paged API
// page assembled in memory) into the raw store under the same rules as a download.
func (s *RawStore) Save(ctx context.Context, source string, runID int64, label string, body []byte, opt FetchOptions) (RawFile, error) {
	if opt.Ext == "" {
		opt.Ext = ".json"
	}
	dir := filepath.Join(s.Dir, source, fmt.Sprint(runID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return RawFile{}, err
	}
	sum := sha256.Sum256(body)
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+opt.Ext)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return RawFile{}, err
	}
	id, err := s.DB.InsertRawFile(ctx, runID, label, sum[:], path, int64(len(body)))
	if err != nil {
		return RawFile{}, err
	}
	return RawFile{ID: id, URL: RedactURL(label), Path: path, SHA256: sum[:],
		Bytes: int64(len(body)), Tag: opt.Tag}, nil
}

// GetJSON fetches a URL and returns the body without storing it, for small control
// requests (a listing that only tells the adapter which bulk file to download).
func (s *RawStore) GetJSON(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	if err := s.wait(ctx, req.URL.Host); err != nil {
		return nil, err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned %s", RedactURL(url), resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

type httpError struct {
	retry bool
	err   error
}

func (e *httpError) Error() string { return e.err.Error() }
func (e *httpError) Unwrap() error { return e.err }

func retryable(err error) bool {
	var he *httpError
	for err != nil {
		if h, ok := err.(*httpError); ok {
			he = h
			break
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			break
		}
		err = u.Unwrap()
	}
	return he != nil && he.retry
}

// secretParams are query parameters whose values must never reach a log line, an
// error message or a stored raw-file label. Several of these APIs take their
// credential in the query string, so the URL itself is a secret.
var secretParams = map[string]bool{
	"x-api-key": true, "api_key": true, "apikey": true, "key": true,
	"token": true, "access_token": true, "secret": true,
}

// RedactURL replaces the value of every credential-bearing query parameter with
// "REDACTED". Every error and log path that mentions a URL goes through this.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	changed := false
	for k := range q {
		if secretParams[strings.ToLower(k)] {
			q.Set(k, "REDACTED")
			changed = true
		}
	}
	if !changed {
		return raw
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func extFromURL(url string) string {
	if i := strings.IndexAny(url, "?#"); i >= 0 {
		url = url[:i]
	}
	ext := filepath.Ext(url)
	switch ext {
	case ".json", ".csv", ".zip", ".gz", ".xml", ".txt", ".htm", ".html", ".parquet", ".xlsx":
		return ext
	}
	return ".bin"
}

// GetWithHeaders fetches a URL with extra request headers and returns the body
// without storing it, for API calls that need a key header.
func (s *RawStore) GetWithHeaders(ctx context.Context, url string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if err := s.wait(ctx, req.URL.Host); err != nil {
		return nil, err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned %s: %s", RedactURL(url), resp.Status, Truncate(string(body), 200))
	}
	return body, readErr
}

// GetStatus fetches a URL and returns the body with its HTTP status, without storing
// it and without treating a non-200 as an error. Callers that need to react to a
// specific status (a rate limit they should wait out rather than fail on) use this
// instead of GetWithHeaders.
func (s *RawStore) GetStatus(ctx context.Context, url string, headers map[string]string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", s.UserAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if err := s.wait(ctx, req.URL.Host); err != nil {
		return nil, 0, err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	return body, resp.StatusCode, readErr
}
