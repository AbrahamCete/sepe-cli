package sepe

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

// These tests use only the public query API, except where noted, and reproduce the
// findings of the pre-release audit.

// latin1 encodes s the way SEPE publishes it.
func latin1(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		b = append(b, byte(r))
	}
	return string(b)
}

func paroRow(month, ccaaCode, ccaa, provCode, prov, muniCode, muni string) string {
	return latin1(strings.Join([]string{month, "Mes", ccaaCode, ccaa, provCode, prov, muniCode, muni}, ";")) + ";12;0;0;5;0;2;5;0;0;0;12;0"
}

func gastosRow(month, ccaaCode, ccaa, provCode, prov string) string {
	return latin1(strings.Join([]string{month, "Mes", ccaaCode, ccaa, provCode, prov}, ";")) + ";10,5;4;3;2;1,5"
}

func clientAt(t *testing.T, now time.Time, routes map[string][]byte) *Client {
	t.Helper()
	srv, _ := fixtureServer(t, routes)
	return NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithNowFunc(func() time.Time { return now }))
}

var june2026 = time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

func TestInvertedPlaceNamesMatchNaturalOrder(t *testing.T) {
	c := clientAt(t, june2026, map[string][]byte{
		pathFor(KindParo, 2026): joinCSV(paroBanner, paroHeader,
			paroRow("202601", "12", "Galicia", "15", "Coruña, A", "15030", "Coruña, A"),
			paroRow("202601", "17", "Rioja, La", "26", "Rioja, La", "26089", "Logroño"),
			paroRow("202601", "13", "Madrid, Comunidad de", "28", "Madrid", "28004", "Álamo, El"),
			paroRow("202601", "5", "Canarias", "35", "Palmas, Las", "35016", "Palmas de Gran Canaria, Las"),
			paroRow("202601", "4", "Balears, Illes", "7", "Balears, Illes", "07040", "Palma"),
			paroRow("202601", "14", "Murcia, Región de", "30", "Murcia", "30030", "Murcia"),
			paroRow("202601", "9", "Cataluña", "25", "Lleida", "25009", "Albi, L'"),
			paroRow("202601", "10", "Comunitat Valenciana", "3", "Alicante/Alacant", "03077", "Fondó de les Neus, el/Hondón de las Nieves"),
			paroRow("202601", "1", "Andalucía", "4", "Almería", "04001", "Abla"),
		),
	})
	cases := []struct {
		name   string
		filter SearchFilter
		want   string // municipality code of the only match; empty means no match
	}{
		{"province A Coruña", SearchFilter{Provincia: "A Coruña"}, "15030"},
		{"province without accents", SearchFilter{Provincia: "a coruna"}, "15030"},
		{"province published order", SearchFilter{Provincia: "Coruña, A"}, "15030"},
		{"province bare name", SearchFilter{Provincia: "Coruña"}, "15030"},
		{"province La Rioja", SearchFilter{Provincia: "La Rioja"}, "26089"},
		{"province Las Palmas", SearchFilter{Provincia: "Las Palmas"}, "35016"},
		{"province Illes Balears", SearchFilter{Provincia: "Illes Balears"}, "07040"},
		{"community name of a one-province community", SearchFilter{Provincia: "Comunidad de Madrid"}, "28004"},
		{"another one-province community", SearchFilter{Provincia: "Región de Murcia"}, "30030"},
		{"community of several provinces is not a province", SearchFilter{Provincia: "Galicia"}, ""},
		{"ccaa Comunidad de Madrid", SearchFilter{CCAA: "Comunidad de Madrid"}, "28004"},
		{"ccaa Región de Murcia", SearchFilter{CCAA: "Región de Murcia"}, "30030"},
		{"ccaa Illes Balears", SearchFilter{CCAA: "Illes Balears"}, "07040"},
		{"municipality El Álamo", SearchFilter{Municipio: "El Álamo"}, "28004"},
		{"municipality L'Albi", SearchFilter{Municipio: "L'Albi"}, "25009"},
		{"municipality with long qualifier", SearchFilter{Municipio: "Las Palmas de Gran Canaria"}, "35016"},
		{"bilingual municipality, inverted half", SearchFilter{Municipio: "el Fondó de les Neus"}, "03077"},
		{"bilingual municipality, plain half", SearchFilter{Municipio: "Hondón de las Nieves"}, "03077"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.filter.Year = 2026
			res, err := c.QueryParo(context.Background(), tc.filter)
			if err != nil {
				t.Fatalf("QueryParo: %v", err)
			}
			if tc.want == "" {
				if len(res.Rows) != 0 {
					t.Fatalf("unexpected rows: %+v", res.Rows)
				}
				return
			}
			if len(res.Rows) != 1 || res.Rows[0].MunicipalityCode != tc.want {
				t.Fatalf("matched %d rows, want only %s: %+v", len(res.Rows), tc.want, res.Rows)
			}
		})
	}

	res, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026, Provincia: "A Coruña"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows[0].ProvinceName != "Coruña, A" {
		t.Fatalf("published label must be preserved, got %q", res.Rows[0].ProvinceName)
	}
}

// Rows copied from the live Gastos_Prestaciones_2013 file: every line has 12 columns, and
// March splits the CCAA name at a fixed width instead of leaving the last column empty.
func gastos2013Fixture(extra ...string) []byte {
	rows := []string{
		"201301;Enero de 2013;1;Andaluc\xeda;4;Almer\xeda;35767,67;21622,26;10194,37;2297,9;1752,13;",
		"201301;Enero de 2013;7;Castilla y Le\xf3n;5;\xc1vila;8300;5700;2200;400;0;",
		"201301;Enero de 2013;13;Madrid, Comunidad de;27;Madrid;336000;278000;51000;7000;0;",
		"201301;Enero de 2013;17;Ceuta;51;Ceuta;3000;1500;1200;300;0;",
		"201301;Enero de 2013;18;Rioja, La;26;Rioja, La;17600;14400;2800;400;0;",
		"201303;Marzo de 2013;1;Andaluc\xeda;;4;Almer\xeda;34662,71;20589,19;10159,12;2249,85;1664,55",
		"201303;Marzo de 2013;7;Castilla y;Le\xf3n;5;\xc1vila;8239,52;5713,02;2170,74;355,76;0",
		"201303;Marzo de 2013;13;Madrid, Co;munidad de;28;Madrid;336129,13;278023,67;51132,85;6972,61;0",
		"201303;Marzo de 2013;17;Rioja, La;;26;Rioja, La;17639,76;14416,14;2802,36;421,26;0",
	}
	return joinCSV(gastosBanner+";", gastosHeader+";", append(rows, extra...)...)
}

func TestGastos2013ExtraColumn(t *testing.T) {
	c := clientAt(t, june2026, map[string][]byte{pathFor(KindGastos, 2013): gastos2013Fixture()})
	res, err := c.QueryGastos(context.Background(), SearchFilter{Year: 2013})
	if err != nil {
		t.Fatalf("QueryGastos 2013: %v", err)
	}
	if len(res.Rows) != 9 {
		t.Fatalf("rows = %d, want 9", len(res.Rows))
	}
	for i, want := range []struct{ ccaa, code, province, total, last string }{
		{"Andalucía", "4", "Almería", "35767,67", "1752,13"},
		{"Castilla y León", "5", "Ávila", "8300", "0"},
		{"Madrid, Comunidad de", "27", "Madrid", "336000", "0"},
		{"Ceuta", "51", "Ceuta", "3000", "0"},
		{"Rioja, La", "26", "Rioja, La", "17600", "0"},
		{"Andalucía", "4", "Almería", "34662,71", "1664,55"},
		{"Castilla y León", "5", "Ávila", "8239,52", "0"},
		{"Madrid, Comunidad de", "28", "Madrid", "336129,13", "0"},
		{"Rioja, La", "26", "Rioja, La", "17639,76", "0"},
	} {
		r := res.Rows[i]
		if r.CCAAName != want.ccaa || r.ProvinceCode != want.code || r.ProvinceName != want.province ||
			r.TotalBenefitExpenditure.Raw != want.total || r.AgriculturalCasualSubsidy.Raw != want.last {
			t.Fatalf("row %d = %+v, want %+v", i, r, want)
		}
	}
	if w := strings.Join(res.Warnings, "\n"); !strings.Contains(w, "4 matching row(s) had their CCAA name split") {
		t.Fatalf("missing realignment warning: %s", w)
	}

	// SEPE publishes Madrid with code 27 in January 2013, so only names are reliable.
	for filter, want := range map[string]struct {
		rows   int
		warned bool
	}{"Comunidad de Madrid": {2, false}, "28": {1, true}} {
		res, err := c.QueryGastos(context.Background(), SearchFilter{Year: 2013, Provincia: filter})
		if err != nil {
			t.Fatal(err)
		}
		warned := strings.Contains(strings.Join(res.Warnings, "\n"), "filter by name instead of code")
		if len(res.Rows) != want.rows || warned != want.warned {
			t.Fatalf("%s: rows = %d, warned = %v, want %+v", filter, len(res.Rows), warned, want)
		}
	}

	for name, body := range map[string][]byte{
		"split label that matches no known community": gastos2013Fixture("201303;Marzo de 2013;13;Madrid, Co;XX;28;Madrid;1;1;0;0;0"),
		"data in the extra column without a split":    gastos2013Fixture("201303;Marzo de 2013;1;Andaluc\xeda;4;Almer\xeda;1;1;0;0;0;9"),
		"two extra header columns":                    joinCSV(gastosBanner, gastosHeader+";;", "201301;Enero de 2013;1;Andaluc\xeda;4;Almer\xeda;1;1;0;0;0;;"),
		"extra column in a row but not in the header": joinCSV(gastosBanner, gastosHeader, "201301;Enero de 2013;1;Andaluc\xeda;4;Almer\xeda;1;1;0;0;0;"),
	} {
		t.Run(name, func(t *testing.T) {
			c := clientAt(t, june2026, map[string][]byte{pathFor(KindGastos, 2013): body})
			_, err := c.QueryGastos(context.Background(), SearchFilter{Year: 2013})
			var fe *FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("expected FormatError, got %v", err)
			}
		})
	}
}

func gastosMonths(year, months int) []byte {
	var rows []string
	for m := 1; m <= months; m++ {
		rows = append(rows, gastosRow(fmt.Sprintf("%d%02d", year, m), "1", "Andalucía", "4", "Almería"))
	}
	return joinCSV(gastosBanner, gastosHeader, rows...)
}

func TestIncompleteYearWarnings(t *testing.T) {
	c := clientAt(t, june2026, map[string][]byte{
		pathFor(KindGastos, 2020): gastosMonths(2020, 10),
		pathFor(KindGastos, 2021): gastosMonths(2021, 12),
	})
	cases := []struct {
		name      string
		filter    SearchFilter
		want, not string
	}{
		{"incomplete year", SearchFilter{Year: 2020}, "Year 2020 is incomplete: SEPE publishes 10 of 12 months (missing: 202011, 202012)", "No rows matched"},
		{"unpublished month", SearchFilter{Year: 2020, Mes: "diciembre"}, "Month 202012 is not published", "No rows matched"},
		{"unknown place in an incomplete year", SearchFilter{Year: 2020, Provincia: "Nowhere"}, "No rows matched", "Month 2020"},
		{"complete year", SearchFilter{Year: 2021}, "", "incomplete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := c.QueryGastos(context.Background(), tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			w := strings.Join(res.Warnings, "\n")
			if !strings.Contains(w, tc.want) || strings.Contains(w, tc.not) {
				t.Fatalf("warnings = %q, want %q and not %q", w, tc.want, tc.not)
			}
		})
	}
}

func TestDefaultYearFallsBackWhenNotPublished(t *testing.T) {
	// 23:30 UTC on 31 December is already 1 January 2027 in Madrid.
	newYear := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	c := clientAt(t, newYear, map[string][]byte{pathFor(KindGastos, 2026): gastosMonths(2026, 10)})

	for name, f := range map[string]SearchFilter{"no filters": {}, "month name": {Mes: "enero"}} {
		t.Run(name, func(t *testing.T) {
			res, err := c.QueryGastos(context.Background(), f)
			if err != nil {
				t.Fatalf("default year: %v", err)
			}
			if res.Year != 2026 || res.Query.Year != 2026 || res.Source.FileName != "Gastos_Prestaciones_2026_csv.csv" || len(res.Rows) == 0 {
				t.Fatalf("fallback result = %+v", res.ResultMeta)
			}
			if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "has not published 2027 yet, so this result is for 2026") {
				t.Fatalf("warnings = %v", res.Warnings)
			}
		})
	}

	for name, f := range map[string]SearchFilter{"explicit year": {Year: 2027}, "month code pins the year": {Mes: "202701"}} {
		t.Run(name, func(t *testing.T) {
			_, err := c.QueryGastos(context.Background(), f)
			var nf *NotFoundError
			if !errors.As(err, &nf) || !strings.Contains(err.Error(), "2027") {
				t.Fatalf("expected NotFoundError for 2027, got %v", err)
			}
		})
	}

	t.Run("falls back only once", func(t *testing.T) {
		srv, hits := fixtureServer(t, map[string][]byte{pathFor(KindGastos, 2025): gastosMonths(2025, 12)})
		c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithNowFunc(func() time.Time { return newYear }))
		_, err := c.QueryGastos(context.Background(), SearchFilter{})
		var nf *NotFoundError
		if !errors.As(err, &nf) || !strings.Contains(err.Error(), "2026") || !strings.Contains(err.Error(), "2027") {
			t.Fatalf("expected NotFoundError naming both years, got %v", err)
		}
		if hits.Load() != 2 {
			t.Fatalf("requests = %d, want 2", hits.Load())
		}
	})

	t.Run("other upstream errors do not fall back", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "2027") {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write(gastosMonths(2026, 10))
		}))
		defer srv.Close()
		c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithNowFunc(func() time.Time { return newYear }))
		_, err := c.QueryGastos(context.Background(), SearchFilter{})
		var ue *UpstreamError
		if !errors.As(err, &ue) || ue.StatusCode != http.StatusInternalServerError {
			t.Fatalf("expected HTTP 500, got %v", err)
		}
	})
}

// allocatedBy returns the bytes allocated while fn runs.
func allocatedBy(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestParsingMemoryIsBounded(t *testing.T) {
	const mib = 1 << 20
	valid := paroRow("202601", "1", "Andalucía", "4", "Almería", "04001", "Abla")
	head := string(joinCSV(paroBanner, paroHeader))
	cases := []struct {
		name    string
		body    string
		wantErr string
		maxMiB  uint64 // includes downloading the body (about 6 times its size)
	}{
		{"1 MiB of blank lines", head + strings.Repeat("\n", mib), "no data rows", 16},
		{"1 MiB of blank lines around a row", head + valid + strings.Repeat("\r\n", mib/2), "", 16},
		{"1 MiB of separators in one line", head + strings.Repeat(";", mib), "exceeds 4096 bytes", 16},
		{"1 MiB of lines with too few columns", head + strings.Repeat(";\n", mib/2), "2 columns", 16},
		{"10 MiB of valid rows with a small page", head + strings.Repeat(valid+"\n", 10*mib/len(valid)), "", 160},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := clientAt(t, june2026, map[string][]byte{pathFor(KindParo, 2026): []byte(tc.body)})
			var res *ParoResult
			var err error
			used := allocatedBy(func() {
				res, err = c.QueryParo(context.Background(), SearchFilter{Year: 2026, Limit: 10})
			})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("error = %v, want %q", err, tc.wantErr)
				}
			} else if err != nil || len(res.Rows) == 0 || len(res.Rows) > 10 {
				t.Errorf("result = %+v, %v", res, err)
			}
			if used > tc.maxMiB*mib {
				t.Errorf("allocated %d MiB, want at most %d MiB", used/mib, tc.maxMiB)
			}
		})
	}
}

func TestDecomposedAndInvisibleFilterText(t *testing.T) {
	c, _ := newFixtureClient(t, baseRoutes())
	for name, f := range map[string]SearchFilter{
		"combining acute accent":   {Municipio: "Almeri\u0301a"},
		"zero-width space in name": {Municipio: "Alme\u200bría"},
		"zero-width space in code": {Municipio: "04\u200b002"},
		"byte order mark":          {Municipio: "\ufeffAlmería"},
	} {
		t.Run(name, func(t *testing.T) {
			f.Year = 2026
			res, err := c.QueryParo(context.Background(), f)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Rows) != 1 || res.Rows[0].MunicipalityCode != "04002" {
				t.Fatalf("rows = %+v", res.Rows)
			}
		})
	}
	t.Run("zero-width space in month", func(t *testing.T) {
		res, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026, Mes: "2026\u200b02"})
		if err != nil || len(res.Rows) != 1 {
			t.Fatalf("rows = %+v, %v", res, err)
		}
	})
	t.Run("only invisible characters", func(t *testing.T) {
		_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026, Municipio: "\u200b\u0301"})
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("expected ValidationError, got %v", err)
		}
	})
}

func TestMonthCodeMustBelongToYear(t *testing.T) {
	c, hits := newFixtureClient(t, baseRoutes())
	for name, f := range map[string]SearchFilter{
		"explicit year": {Year: 2026, Mes: "202501"},
		"default year":  {Mes: "202501"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := c.QueryParo(context.Background(), f)
			var ve *ValidationError
			if !errors.As(err, &ve) || !strings.Contains(err.Error(), "set year to 2025") {
				t.Fatalf("expected ValidationError, got %v", err)
			}
		})
	}
	if hits.Load() != 0 {
		t.Fatalf("requests = %d, want 0", hits.Load())
	}
}

func TestPayloadIdentityChecks(t *testing.T) {
	cases := []struct {
		name, want string
		rows       []string
	}{
		{"header only", "no data rows", nil},
		{"month 99", "invalid month code", []string{paroRow("202699", "1", "Andalucía", "4", "Almería", "04001", "Abla")}},
		{"month 00", "invalid month code", []string{paroRow("202600", "1", "Andalucía", "4", "Almería", "04001", "Abla")}},
		{"another year", "does not belong to the requested year 2026", []string{paroRow("202501", "1", "Andalucía", "4", "Almería", "04001", "Abla")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			routes := map[string][]byte{pathFor(KindParo, 2026): joinCSV(paroBanner, paroHeader, tc.rows...)}
			c := clientAt(t, june2026, routes)
			_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
			var fe *FormatError
			if !errors.As(err, &fe) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want FormatError with %q", err, tc.want)
			}
			// The rejected payload must not stay cached.
			routes[pathFor(KindParo, 2026)] = paroFixture()
			if _, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026}); err != nil {
				t.Fatalf("repaired payload: %v", err)
			}
		})
	}
}

func TestPartialContentIsReportedAsTemporary(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Header().Set("Content-Range", "bytes 0-900/10117465")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(paroFixture())
	}))
	defer srv.Close()
	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithNowFunc(func() time.Time { return june2026 }))
	_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.StatusCode != http.StatusPartialContent || !strings.Contains(err.Error(), "temporary") {
		t.Fatalf("error = %v, want a temporary HTTP 206 error", err)
	}
	if hits != 1 {
		t.Fatalf("requests = %d, want 1", hits)
	}
}

func TestOffsetPastTheEndWarns(t *testing.T) {
	c, _ := newFixtureClient(t, baseRoutes())
	res, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026, Offset: 4, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 0 || res.MatchedRows != 4 || res.Truncated {
		t.Fatalf("meta = %+v", res.ResultMeta)
	}
	if w := strings.Join(res.Warnings, "\n"); !strings.Contains(w, "Offset 4 is past the last result: 4 rows matched") {
		t.Fatalf("warnings = %s", w)
	}
}

func TestDotDecimalsAreRejected(t *testing.T) {
	for _, v := range []string{"38.821", "38.82", "1.234.567", "1.234,5"} {
		c := clientAt(t, june2026, map[string][]byte{pathFor(KindGastos, 2026): joinCSV(gastosBanner, gastosHeader,
			latin1("202601;Enero;1;Andalucía;4;Almería;")+v+";1;1;1;1")})
		_, err := c.QueryGastos(context.Background(), SearchFilter{Year: 2026})
		var fe *FormatError
		if !errors.As(err, &fe) || !strings.Contains(err.Error(), "unexpected decimal value") {
			t.Fatalf("%s: error = %v, want FormatError", v, err)
		}
	}
}
