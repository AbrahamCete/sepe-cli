package sepe

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func pathFor(kind DatasetKind, year int) string {
	file, _ := FileNameFor(kind, year)
	return DatasetPathPrefix + file
}

func fixtureServer(t *testing.T, routes map[string][]byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func newFixtureClient(t *testing.T, routes map[string][]byte) (*Client, *atomic.Int32) {
	t.Helper()
	srv, hits := fixtureServer(t, routes)
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	return NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithNowFunc(func() time.Time { return fixedNow })), hits
}

// paroFixtureFor returns the paro fixture with its months moved to another year.
func paroFixtureFor(year int) []byte {
	return bytes.ReplaceAll(paroFixture(), []byte("2026"), []byte(strconv.Itoa(year)))
}

func baseRoutes() map[string][]byte {
	return map[string][]byte{
		pathFor(KindParo, 2026):      paroFixture(),
		pathFor(KindContratos, 2026): contratosFixture(),
		pathFor(KindGastos, 2026):    gastosFixture(),
	}
}

func TestQueryParoFilters(t *testing.T) {
	c, _ := newFixtureClient(t, baseRoutes())
	cases := []struct {
		name         string
		filter       SearchFilter
		wantMatched  int
		wantReturned int
		wantTrunc    bool
		check        func(t *testing.T, res *ParoResult)
	}{
		{
			name:         "no filters returns everything with suppression metadata",
			filter:       SearchFilter{Year: 2026},
			wantMatched:  4,
			wantReturned: 4,
			check: func(t *testing.T, res *ParoResult) {
				if res.SuppressedCells != 4 {
					t.Fatalf("suppressed = %d, want 4", res.SuppressedCells)
				}
				if res.Suppression == nil || res.Suppression.Marker != "<5" || res.Suppression.AggregateTotalsExact {
					t.Fatalf("suppression info = %+v", res.Suppression)
				}
				if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "<5") {
					t.Fatalf("warnings = %v", res.Warnings)
				}
				if res.Dataset != "paro_por_municipios" || res.Year != 2026 || res.DatasetRows != 4 || res.ReturnedRows != 4 {
					t.Fatalf("meta = %+v", res.ResultMeta)
				}
				if len(res.Months) != 3 || len(res.Columns) != 20 {
					t.Fatalf("months=%d columns=%d", len(res.Months), len(res.Columns))
				}
				if res.Query.Limit != 0 || res.Truncated {
					t.Fatalf("query/truncated = %+v %v", res.Query, res.Truncated)
				}
			},
		},
		{
			name:         "municipality accent and case insensitive",
			filter:       SearchFilter{Year: 2026, Municipio: "almeria"},
			wantMatched:  1,
			wantReturned: 1,
			check: func(t *testing.T, res *ParoResult) {
				if res.Rows[0].MunicipalityName != "Almería" || res.Rows[0].MunicipalityCode != "04002" {
					t.Fatalf("row = %+v", res.Rows[0])
				}
				if res.SuppressedCells != 0 || res.Suppression != nil {
					t.Fatalf("plain row should have no suppression: %d %+v", res.SuppressedCells, res.Suppression)
				}
			},
		},
		{
			name:         "municipality code exact",
			filter:       SearchFilter{Year: 2026, Municipio: "04001"},
			wantMatched:  1,
			wantReturned: 1,
			check: func(t *testing.T, res *ParoResult) {
				if res.Rows[0].MunicipalityName != "Abla" {
					t.Fatalf("row = %+v", res.Rows[0])
				}
				if res.SuppressedCells != 2 {
					t.Fatalf("Abla suppressed = %d, want 2", res.SuppressedCells)
				}
				if res.Rows[0].TotalRegisteredUnemployment.Value == nil || *res.Rows[0].TotalRegisteredUnemployment.Value != 65 {
					t.Fatalf("total = %+v", res.Rows[0].TotalRegisteredUnemployment)
				}
				if !res.Rows[0].Industry.SuppressedLT5 || res.Rows[0].Industry.Value != nil {
					t.Fatalf("suppressed cell fabricated a value: %+v", res.Rows[0].Industry)
				}
				if !res.Rows[0].NoPreviousEmployment.SuppressedLT5 || res.Rows[0].NoPreviousEmployment.Value != nil {
					t.Fatalf("suppressed cell fabricated a value: %+v", res.Rows[0].NoPreviousEmployment)
				}
			},
		},
		{
			name:         "municipality unpadded numeric code",
			filter:       SearchFilter{Year: 2026, Municipio: "4001"},
			wantMatched:  1,
			wantReturned: 1,
		},
		{
			name:         "province accent insensitive",
			filter:       SearchFilter{Year: 2026, Provincia: "almeria"},
			wantMatched:  2,
			wantReturned: 2,
		},
		{
			name:         "province numeric code",
			filter:       SearchFilter{Year: 2026, Provincia: "4"},
			wantMatched:  2,
			wantReturned: 2,
		},
		{
			name:         "ccaa name match",
			filter:       SearchFilter{Year: 2026, CCAA: "andalucia"},
			wantMatched:  2,
			wantReturned: 2,
		},
		{
			name:         "ccaa code match",
			filter:       SearchFilter{Year: 2026, CCAA: "13"},
			wantMatched:  1,
			wantReturned: 1,
		},
		{
			name:         "month full code",
			filter:       SearchFilter{Year: 2026, Mes: "202602"},
			wantMatched:  1,
			wantReturned: 1,
			check: func(t *testing.T, res *ParoResult) {
				if res.Rows[0].MonthCode != "202602" {
					t.Fatalf("month = %s", res.Rows[0].MonthCode)
				}
			},
		},
		{
			name:         "month number",
			filter:       SearchFilter{Year: 2026, Mes: "2"},
			wantMatched:  1,
			wantReturned: 1,
		},
		{
			name:         "month spanish name accented case",
			filter:       SearchFilter{Year: 2026, Mes: "Febrero"},
			wantMatched:  1,
			wantReturned: 1,
		},
		{
			name:         "limit and offset truncate",
			filter:       SearchFilter{Year: 2026, Limit: 2, Offset: 1},
			wantMatched:  4,
			wantReturned: 2,
			wantTrunc:    true,
			check: func(t *testing.T, res *ParoResult) {
				if res.Rows[0].MunicipalityCode != "04002" || res.Rows[1].MunicipalityCode != "28001" {
					t.Fatalf("paged rows = %+v", res.Rows)
				}
				if len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, " "), "truncated") {
					t.Fatalf("expected truncation warning, got %v", res.Warnings)
				}
			},
		},
		{
			name:         "limit exact match is not truncated",
			filter:       SearchFilter{Year: 2026, Limit: 4},
			wantMatched:  4,
			wantReturned: 4,
			wantTrunc:    false,
		},
		{
			name:         "offset beyond matched yields empty not truncated",
			filter:       SearchFilter{Year: 2026, Offset: 10},
			wantMatched:  4,
			wantReturned: 0,
			wantTrunc:    false,
		},
		{
			name:         "unknown municipality emits warning",
			filter:       SearchFilter{Year: 2026, Municipio: "NoExiste"},
			wantMatched:  0,
			wantReturned: 0,
			check: func(t *testing.T, res *ParoResult) {
				if len(res.Rows) != 0 || res.Rows == nil {
					t.Fatalf("rows should be an empty non-nil slice: %#v", res.Rows)
				}
				if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "Unknown municipio") {
					t.Fatalf("warnings = %v", res.Warnings)
				}
			},
		},
		{
			name:         "combined filters",
			filter:       SearchFilter{Year: 2026, CCAA: "Andalucía", Provincia: "4", Mes: "enero"},
			wantMatched:  2,
			wantReturned: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := c.QueryParo(context.Background(), tc.filter)
			if err != nil {
				t.Fatalf("QueryParo: %v", err)
			}
			if res.MatchedRows != tc.wantMatched {
				t.Fatalf("matched = %d, want %d", res.MatchedRows, tc.wantMatched)
			}
			if res.ReturnedRows != tc.wantReturned || len(res.Rows) != tc.wantReturned {
				t.Fatalf("returned = %d (rows %d), want %d", res.ReturnedRows, len(res.Rows), tc.wantReturned)
			}
			if res.Truncated != tc.wantTrunc {
				t.Fatalf("truncated = %v, want %v", res.Truncated, tc.wantTrunc)
			}
			if tc.check != nil {
				tc.check(t, res)
			}
		})
	}
}

func TestQueryContratos(t *testing.T) {
	c, _ := newFixtureClient(t, baseRoutes())
	res, err := c.QueryContratos(context.Background(), SearchFilter{Year: 2026, Municipio: "abla"})
	if err != nil {
		t.Fatalf("QueryContratos: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0].TotalContracts.Value == nil || *res.Rows[0].TotalContracts.Value != 42 {
		t.Fatalf("rows = %+v", res.Rows)
	}
	if res.Dataset != "contratos_por_municipios" || len(res.Columns) != 19 {
		t.Fatalf("meta = %+v", res.ResultMeta)
	}
	if !res.Rows[0].Agriculture.SuppressedLT5 || !res.Rows[0].Construction.SuppressedLT5 || res.SuppressedCells != 2 {
		t.Fatalf("suppression = %+v", res.Rows[0])
	}
}

func TestQueryGastos(t *testing.T) {
	c, _ := newFixtureClient(t, baseRoutes())
	res, err := c.QueryGastos(context.Background(), SearchFilter{Year: 2026})
	if err != nil {
		t.Fatalf("QueryGastos: %v", err)
	}
	if len(res.Rows) != 3 || res.MatchedRows != 3 {
		t.Fatalf("rows = %d matched = %d", len(res.Rows), res.MatchedRows)
	}
	if res.Rows[0].TotalBenefitExpenditure.Raw != "38821,05" {
		t.Fatalf("first row = %+v", res.Rows[0])
	}
	foundTotal := false
	for _, r := range res.Rows {
		if r.IsTotal {
			foundTotal = true
			if r.TotalBenefitExpenditure.Raw != "82866,05" || r.ProvinceCode != "" {
				t.Fatalf("TOTAL row = %+v", r)
			}
		}
	}
	if !foundTotal {
		t.Fatalf("TOTAL row missing")
	}
	if res.SuppressedCells != 0 || res.Suppression != nil {
		t.Fatalf("gastos should have no suppression: %d", res.SuppressedCells)
	}

	res, err = c.QueryGastos(context.Background(), SearchFilter{Year: 2026, Provincia: "Madrid"})
	if err != nil {
		t.Fatalf("province filter: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0].ProvinceCode != "28" || res.Rows[0].IsTotal {
		t.Fatalf("province filtered rows = %+v", res.Rows)
	}
	res, err = c.QueryGastos(context.Background(), SearchFilter{Year: 2026, Mes: "enero", CCAA: "1"})
	if err != nil {
		t.Fatalf("ccaa filter: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0].ProvinceCode != "4" {
		t.Fatalf("ccaa filtered rows = %+v", res.Rows)
	}

	_, err = c.QueryGastos(context.Background(), SearchFilter{Year: 2026, Municipio: "Abla"})
	var ve *ValidationError
	if !errors.As(err, &ve) || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("expected validation error for municipio on gastos, got %v", err)
	}
}

func TestQueryValidationFailsBeforeNetworkIO(t *testing.T) {
	c, hits := newFixtureClient(t, baseRoutes())
	cases := []struct {
		name   string
		kind   DatasetKind
		filter SearchFilter
		want   string
	}{
		{"year before first available", KindParo, SearchFilter{Year: 2005}, "first available year"},
		{"gastos year before first available", KindGastos, SearchFilter{Year: 2009}, "first available year"},
		{"year beyond allowed", KindParo, SearchFilter{Year: 2027}, "latest allowed year"},
		{"invalid month name", KindParo, SearchFilter{Year: 2026, Mes: "foo"}, "Spanish month name"},
		{"invalid month number", KindParo, SearchFilter{Year: 2026, Mes: "13"}, "between 1 and 12"},
		{"invalid month code", KindParo, SearchFilter{Year: 2026, Mes: "202613"}, "between 01 and 12"},
		{"empty folding municipio", KindParo, SearchFilter{Year: 2026, Municipio: "---"}, "letter or digit"},
		{"empty folding provincia", KindParo, SearchFilter{Year: 2026, Provincia: "  ** "}, "letter or digit"},
		{"bidirectional control rune", KindParo, SearchFilter{Year: 2026, CCAA: "Andaluc\u202eia"}, "control or formatting"},
		{"control rune in mes", KindParo, SearchFilter{Year: 2026, Mes: "\x1b1"}, "control or formatting"},
		{"negative limit", KindParo, SearchFilter{Year: 2026, Limit: -1}, "limit"},
		{"limit above max", KindParo, SearchFilter{Year: 2026, Limit: MaxLimit + 1}, "limit"},
		{"negative offset", KindParo, SearchFilter{Year: 2026, Offset: -3}, "offset"},
		{"offset above max", KindParo, SearchFilter{Year: 2026, Offset: MaxOffset + 1}, "offset"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			switch tc.kind {
			case KindParo:
				_, err = c.QueryParo(context.Background(), tc.filter)
			case KindContratos:
				_, err = c.QueryContratos(context.Background(), tc.filter)
			default:
				_, err = c.QueryGastos(context.Background(), tc.filter)
			}
			if err == nil {
				t.Fatalf("expected validation error")
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("expected *ValidationError, got %T: %v", err, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
	if hits.Load() != 0 {
		t.Fatalf("validation errors issued %d HTTP requests, want 0", hits.Load())
	}
}

func TestQueryNotFoundAndUpstreamErrors(t *testing.T) {
	routes := map[string][]byte{
		pathFor(KindParo, 2024): []byte("not found"),
	}
	srv, _ := fixtureServer(t, routes)
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithNowFunc(func() time.Time { return fixedNow }))

	_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2025})
	var nf *NotFoundError
	if !errors.As(err, &nf) {
		t.Fatalf("expected NotFoundError, got %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), "Paro_por_municipios_2025_csv.csv") {
		t.Fatalf("error = %q", err.Error())
	}

	_, err = c.QueryParo(context.Background(), SearchFilter{Year: 2024})
	var fe *FormatError
	if !errors.As(err, &fe) || !strings.Contains(err.Error(), "banner") {
		t.Fatalf("expected FormatError, got %T: %v", err, err)
	}

	// Format errors are not cached: a repaired payload is fetched again.
	routes[pathFor(KindParo, 2024)] = paroFixtureFor(2024)
	if _, err := c.QueryParo(context.Background(), SearchFilter{Year: 2024}); err != nil {
		t.Fatalf("expected repaired payload to succeed: %v", err)
	}
}

func TestQueryDefaultYearAndClock(t *testing.T) {
	c2026, _ := newFixtureClient(t, baseRoutes())
	res, err := c2026.QueryParo(context.Background(), SearchFilter{})
	if err != nil {
		t.Fatalf("default year query: %v", err)
	}
	if res.Year != 2026 || res.Query.Year != 2026 {
		t.Fatalf("default year = %d / %d, want 2026", res.Year, res.Query.Year)
	}

	// In 2027 the default year becomes 2027 and the year bound follows the wall clock.
	srv, _ := fixtureServer(t, map[string][]byte{pathFor(KindParo, 2027): paroFixtureFor(2027)})
	c2027 := NewClient(WithBaseURL(srv.URL), WithNowFunc(func() time.Time {
		return time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	}), WithRetryDelay(0))
	res, err = c2027.QueryParo(context.Background(), SearchFilter{})
	if err != nil {
		t.Fatalf("2027 default query: %v", err)
	}
	if res.Year != 2027 {
		t.Fatalf("year = %d, want 2027", res.Year)
	}
	if err := ValidateYear(mustDef(t, KindParo), 2027, 2027); err != nil {
		t.Fatalf("2027 should be allowed when current year is 2027: %v", err)
	}
}

func mustDef(t *testing.T, kind DatasetKind) *DatasetDef {
	t.Helper()
	def, ok := DatasetDefFor(kind)
	if !ok {
		t.Fatalf("missing dataset def %q", kind)
	}
	return def
}

func TestPageBounds(t *testing.T) {
	cases := []struct {
		total, offset, limit int
		wantStart, wantEnd   int
		wantTrunc            bool
	}{
		{10, 0, 0, 0, 10, false},
		{10, 0, 5, 0, 5, true},
		{10, 5, 5, 5, 10, false},
		{10, 5, 6, 5, 10, false},
		{10, 0, 10, 0, 10, false},
		{10, 0, 11, 0, 10, false},
		{10, 10, 5, 10, 10, false},
		{10, 20, 5, 10, 10, false},
		{0, 0, 5, 0, 0, false},
	}
	for _, tc := range cases {
		start, end, trunc := pageBounds(tc.total, tc.offset, tc.limit)
		if start != tc.wantStart || end != tc.wantEnd || trunc != tc.wantTrunc {
			t.Fatalf("pageBounds(%d,%d,%d) = (%d,%d,%v), want (%d,%d,%v)",
				tc.total, tc.offset, tc.limit, start, end, trunc, tc.wantStart, tc.wantEnd, tc.wantTrunc)
		}
	}
}

func TestFoldSearch(t *testing.T) {
	cases := map[string]string{
		"Ávila":           "avila",
		"ALMERÍA":         "almeria",
		"A Coruña":        "a coruna",
		"Rioja, La":       "rioja la",
		"Castellón":       "castellon",
		"  Málaga  ":      "malaga",
		"País Vasco":      "pais vasco",
		"Ceuta y Melilla": "ceuta y melilla",
		"---":             "",
	}
	for in, want := range cases {
		if got := FoldSearch(in); got != want {
			t.Fatalf("FoldSearch(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedactSensitive(t *testing.T) {
	cases := []struct {
		in       string
		mustHide string
		want     string
	}{
		{"failed GET https://sede.sepe.gob.es/path?token=abc failed", "token=abc", "failed GET [redacted-url] failed"},
		{"Authorization: Bearer supersecret", "supersecret", "Authorization=[redacted]"},
		{"Bearer\u202e abc123xyz rest", "abc123xyz", "Bearer=[redacted] rest"},
		{"password=hunter2; retry", "hunter2", "password=[redacted]; retry"},
		{"api_key: k-999", "k-999", "api_key=[redacted]"},
		{"plain message", "", "plain message"},
	}
	for _, tc := range cases {
		got := RedactSensitive(tc.in)
		if tc.mustHide != "" && strings.Contains(got, tc.mustHide) {
			t.Fatalf("RedactSensitive(%q) leaked %q: %q", tc.in, tc.mustHide, got)
		}
		if got != tc.want {
			t.Fatalf("RedactSensitive(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if HasControlChars(RedactSensitive("Bearer\u202e\u200f abc")) {
		t.Fatalf("redaction output still contains control/BiDi runes")
	}
}

func TestValidateFilterText(t *testing.T) {
	for _, ok := range []string{"Abla", "  Almería  ", "04001", "A Coruña", "a"} {
		if _, err := ValidateFilterText("f", ok); err != nil {
			t.Fatalf("ValidateFilterText(%q) error: %v", ok, err)
		}
	}
	bad := []string{"", "   ", "---", "***", "abc\x00def", "abc\u202edef", "abc\u200fdef", strings.Repeat("a", MaxFilterLen+1)}
	for _, in := range bad {
		if _, err := ValidateFilterText("f", in); err == nil {
			t.Fatalf("ValidateFilterText(%q) should fail", in)
		}
	}
}

func TestParseExactJSONInt64(t *testing.T) {
	good := map[string]int64{"0": 0, "-0": 0, "42": 42, "-7": -7, " 15\t": 15}
	for in, want := range good {
		got, err := ParseExactJSONInt64([]byte(in))
		if err != nil || got != want {
			t.Fatalf("ParseExactJSONInt64(%q) = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "1.0", "1e3", "+1", "01", "-", "abc", "9223372036854775808"} {
		if _, err := ParseExactJSONInt64([]byte(in)); err == nil {
			t.Fatalf("ParseExactJSONInt64(%q) should fail", in)
		}
	}
}

func TestParseStrictBase10Int(t *testing.T) {
	if got, err := ParseStrictBase10Int("2026"); err != nil || got != 2026 {
		t.Fatalf("ParseStrictBase10Int = %d, %v", got, err)
	}
	for _, in := range []string{"", "+1", "-1", "1 ", "0x10", "abc"} {
		if _, err := ParseStrictBase10Int(in); err == nil {
			t.Fatalf("ParseStrictBase10Int(%q) should fail", in)
		}
	}
}

func TestStripControlAndBiDiAndHasControlChars(t *testing.T) {
	if HasControlChars("plain text") {
		t.Fatalf("plain text flagged")
	}
	for _, r := range []string{"\x00", "\x1b", "\x7f", "\u0085", "\u202e", "\u2066", "\u200e", "\u2028"} {
		if !HasControlChars("a" + r + "b") {
			t.Fatalf("rune %q not flagged", r)
		}
	}
	if got := StripControlAndBiDi("A\x1b\u202eb\u200f"); got != "Ab" {
		t.Fatalf("StripControlAndBiDi = %q", got)
	}
}
