package sources

import (
	"archive/zip"
	"bufio"
	"compress/gzip"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// OpenCSV opens a .csv, .csv.gz or .zip raw file and returns a reader over its rows
// plus a column index. Adapters address columns by name, so a source that reorders or
// adds columns does not silently shift every field.
func OpenCSV(path string, comma rune) (*csv.Reader, map[string]int, io.Closer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, err
	}
	var src io.Reader = f
	closers := multiCloser{f}

	switch {
	case strings.HasSuffix(path, ".gz"):
		gz, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			return nil, nil, nil, fmt.Errorf("gunzip %s: %w", path, err)
		}
		src = gz
		closers = append(closers, gz)
	case strings.HasSuffix(path, ".zip"):
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, nil, nil, err
		}
		zr, err := zip.NewReader(f, info.Size())
		if err != nil {
			f.Close()
			return nil, nil, nil, fmt.Errorf("unzip %s: %w", path, err)
		}
		var entry *zip.File
		for _, e := range zr.File {
			if strings.HasSuffix(strings.ToLower(e.Name), ".csv") ||
				strings.HasSuffix(strings.ToLower(e.Name), ".txt") {
				entry = e
				break
			}
		}
		if entry == nil {
			f.Close()
			return nil, nil, nil, fmt.Errorf("%s contains no csv", path)
		}
		rc, err := entry.Open()
		if err != nil {
			f.Close()
			return nil, nil, nil, err
		}
		src = rc
		closers = append(closers, rc)
	}

	r := csv.NewReader(src)
	r.Comma = comma
	r.FieldsPerRecord = -1 // tolerate ragged rows; columns are addressed by name
	r.LazyQuotes = true
	r.ReuseRecord = true

	header, err := r.Read()
	if err != nil {
		closers.Close()
		return nil, nil, nil, fmt.Errorf("read header of %s: %w", path, err)
	}
	cols := make(map[string]int, len(header))
	for i, h := range header {
		cols[strings.ToLower(strings.TrimSpace(strings.Trim(h, "\ufeff")))] = i
	}
	return r, cols, closers, nil
}

// Row addresses one CSV record by column name.
type Row struct {
	rec  []string
	cols map[string]int
}

// NewRow pairs a record with its column index.
func NewRow(rec []string, cols map[string]int) Row { return Row{rec: rec, cols: cols} }

// Has reports whether the column exists in this file.
func (r Row) Has(col string) bool {
	_, ok := r.cols[strings.ToLower(col)]
	return ok
}

// CleanUTF8 strips NUL bytes and invalid UTF-8 sequences that Postgres text columns
// reject (SQLSTATE 22021), which occasionally appear in bulk agency exports.
func CleanUTF8(s string) string {
	if !strings.ContainsRune(s, 0) && utf8.ValidString(s) {
		return s
	}
	s = strings.ReplaceAll(s, "\x00", "")
	return strings.ToValidUTF8(s, "")
}

// Str returns a trimmed, valid-UTF-8 column value, or "" when absent or short.
func (r Row) Str(col string) string {
	i, ok := r.cols[strings.ToLower(col)]
	if !ok || i >= len(r.rec) {
		return ""
	}
	return strings.TrimSpace(CleanUTF8(r.rec[i]))
}

// First returns the first non-empty value among the given columns, which lets an
// adapter tolerate a source renaming a field.
func (r Row) First(cols ...string) string {
	for _, c := range cols {
		if v := r.Str(c); v != "" {
			return v
		}
	}
	return ""
}

// Float parses a numeric column, returning nil when it is empty or unparseable.
func (r Row) Float(col string) *float64 {
	s := r.Str(col)
	if s == "" {
		return nil
	}
	s = strings.NewReplacer(",", "", "$", "", " ", "").Replace(s)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

// Int parses an integer column.
func (r Row) Int(col string) *int {
	if f := r.Float(col); f != nil {
		v := int(*f)
		return &v
	}
	return nil
}

// IntOr parses an integer column, falling back to def.
func (r Row) IntOr(col string, def int) int {
	if v := r.Int(col); v != nil {
		return *v
	}
	return def
}

// Bool reads the Y/N, T/F and 1/0 conventions the enforcement files use.
func (r Row) Bool(col string) bool {
	switch strings.ToUpper(r.Str(col)) {
	case "Y", "YES", "T", "TRUE", "1":
		return true
	}
	return false
}

// dateLayouts covers the formats the public datasets use in practice.
var dateLayouts = []string{
	"2006-01-02", "01/02/2006", "2006/01/02", "20060102",
	"2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05", "2006-01-02T15:04:05",
	"01-02-2006", "Jan 2, 2006", "2 January 2006", "January 2, 2006",
}

// ParseDate parses a date in any of the layouts the public datasets use.
func ParseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("empty date")
	}
	if i := strings.IndexByte(s, ' '); i > 0 && len(s) > 10 {
		// "2024-03-01 00:00:00" and friends
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t, nil
		}
	}
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Truncate(24 * time.Hour), nil
		}
	}
	return time.Time{}, fmt.Errorf("date %q: no known layout", s)
}

// Date parses a date column, returning nil when absent or unparseable.
func (r Row) Date(col string) *time.Time {
	t, err := ParseDate(r.Str(col))
	if err != nil {
		return nil
	}
	return &t
}

// MustDate parses a date column and reports why it failed, for required fields.
func (r Row) MustDate(cols ...string) (time.Time, error) {
	for _, c := range cols {
		if v := r.Str(c); v != "" {
			return ParseDate(v)
		}
	}
	return time.Time{}, fmt.Errorf("none of %v holds a date", cols)
}

type multiCloser []io.Closer

func (m multiCloser) Close() error {
	var err error
	for i := len(m) - 1; i >= 0; i-- {
		if cerr := m[i].Close(); cerr != nil && err == nil {
			err = cerr
		}
	}
	return err
}

// Truncate shortens a string to n runes, for summary fields with a length limit.
func Truncate(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// USD parses a dollar amount that may carry symbols, commas or parentheses.
func USD(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	neg := strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")")
	s = strings.NewReplacer("$", "", ",", "", "(", "", ")", "", " ", "").Replace(s)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	if neg {
		v = -v
	}
	return &v
}

// OpenCSVInZip opens one named CSV inside a zip raw file. Bulk downloads that ship a
// set of related tables (EPA ECHO) need a named entry rather than the first CSV.
func OpenCSVInZip(path, entryName string, comma rune) (*csv.Reader, map[string]int, io.Closer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, nil, err
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		f.Close()
		return nil, nil, nil, fmt.Errorf("unzip %s: %w", path, err)
	}
	var entry *zip.File
	for _, e := range zr.File {
		if strings.EqualFold(e.Name, entryName) {
			entry = e
			break
		}
	}
	if entry == nil {
		f.Close()
		return nil, nil, nil, fmt.Errorf("%s has no entry %s", path, entryName)
	}
	rc, err := entry.Open()
	if err != nil {
		f.Close()
		return nil, nil, nil, err
	}

	r := csv.NewReader(rc)
	r.Comma = comma
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.ReuseRecord = true
	header, err := r.Read()
	if err != nil {
		rc.Close()
		f.Close()
		return nil, nil, nil, fmt.Errorf("read header of %s/%s: %w", path, entryName, err)
	}
	cols := make(map[string]int, len(header))
	for i, h := range header {
		cols[strings.ToLower(strings.TrimSpace(strings.Trim(h, "\ufeff")))] = i
	}
	return r, cols, multiCloser{f, rc}, nil
}

// OpenLinesInZip opens one named entry inside a zip and returns a buffered line
// reader. Pipe-delimited bulk files (FEC) are read line by line rather than through
// encoding/csv, because a few rows carry stray quotes and delimiters inside free-text
// fields that a strict CSV reader rejects outright.
func OpenLinesInZip(zipPath, entry string) (*bufio.Reader, io.Closer, error) {
	f, err := os.Open(zipPath)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("unzip %s: %w", zipPath, err)
	}
	var found *zip.File
	for _, e := range zr.File {
		if strings.EqualFold(e.Name, entry) {
			found = e
			break
		}
	}
	// Bulk files have renamed their inner entry before now, so fall back to the only
	// .txt in the archive rather than failing the run.
	if found == nil {
		for _, e := range zr.File {
			if strings.HasSuffix(strings.ToLower(e.Name), ".txt") {
				found = e
				break
			}
		}
	}
	if found == nil {
		return nil, nil, fmt.Errorf("%s has no entry %s", zipPath, entry)
	}
	rc, err := found.Open()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return bufio.NewReaderSize(rc, 1<<20), multiCloser{f, rc}, nil
}
