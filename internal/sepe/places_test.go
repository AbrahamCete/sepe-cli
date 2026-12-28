package sepe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// placesRoutes serves rows whose codes and labels are copied from the live 2026 files.
func placesRoutes() map[string][]byte {
	rows := []string{
		paroRow("202601", "10", "Comunitat Valenciana", "12", "Castellón/Castelló", "12135", "Vila-real"),
		paroRow("202601", "2", "Aragón", "50", "Zaragoza", "50292", "Villarreal de Huerva"),
		paroRow("202601", "10", "Comunitat Valenciana", "3", "Alicante/Alacant", "03065", "Elche/Elx"),
		paroRow("202601", "8", "Castilla - La Mancha", "2", "Albacete", "02030", "Elche de la Sierra"),
		paroRow("202601", "10", "Comunitat Valenciana", "46", "Valencia/Valéncia", "46244", "Torrent"),
		paroRow("202601", "9", "Cataluña", "17", "Girona", "17197", "Torrent"),
		paroRow("202601", "4", "Balears, Illes", "7", "Balears, Illes", "07040", "Palma de Mallorca"),
		paroRow("202602", "4", "Balears, Illes", "7", "Balears, Illes", "07040", "Palma de Mallorca"),
		paroRow("202601", "1", "Andalucía", "14", "Córdoba", "14049", "Palma del Río"),
		paroRow("202601", "16", "País Vasco", "48", "Bizkaia", "48020", "Bilbao"),
		paroRow("202601", "16", "País Vasco", "20", "Gipuzkoa", "20069", "Donostia/San Sebastián"),
		paroRow("202601", "16", "País Vasco", "1", "Araba/Álava", "01059", "Vitoria-Gasteiz"),
		paroRow("202601", "9", "Cataluña", "25", "Lleida", "25120", "Lleida"),
		paroRow("202601", "12", "Galicia", "32", "Ourense", "32054", "Ourense"),
		paroRow("202601", "12", "Galicia", "15", "Coruña, A", "15030", "Coruña, A"),
		paroRow("202601", "15", "Navarra, Comunidad Foral de", "31", "Navarra", "31201", "Pamplona/Iruña"),
		paroRow("202601", "14", "Murcia, Región de", "30", "Murcia", "30030", "Murcia"),
		paroRow("202601", "13", "Madrid, Comunidad de", "28", "Madrid", "28134", "San Sebastián de los Reyes"),
	}
	for i := 1; i <= 30; i++ {
		rows = append(rows, paroRow("202601", "7", "Castilla y León", "9", "Burgos", fmt.Sprintf("099%02d", i), fmt.Sprintf("Quintana %d", i)))
	}
	contratos := make([]string, len(rows))
	for i, r := range rows {
		contratos[i] = r[:strings.LastIndexByte(r, ';')] // one value column fewer
	}
	return map[string][]byte{
		pathFor(KindParo, 2026):      joinCSV(paroBanner, paroHeader, rows...),
		pathFor(KindContratos, 2026): joinCSV(contratosBanner, contratosHeader, contratos...),
		pathFor(KindGastos, 2026): joinCSV(gastosBanner, gastosHeader,
			gastosRow("202601", "16", "País Vasco", "48", "Bizkaia"),
			gastosRow("202601", "4", "Balears, Illes", "7", "Balears, Illes"),
		),
	}
}

func municipalityCodes(rows []ParoRow) string {
	var codes []string
	for _, r := range rows {
		if len(codes) == 0 || codes[len(codes)-1] != r.MunicipalityCode {
			codes = append(codes, r.MunicipalityCode)
		}
	}
	return strings.Join(codes, " ")
}

func TestPlaceAliasesResolveToPublishedPlaces(t *testing.T) {
	c := clientAt(t, june2026, placesRoutes())
	for _, tc := range []struct{ filter, name, want string }{
		{"municipio", "Villarreal", "12135"},
		{"municipio", "VILLARREAL", "12135"},
		{"municipio", "Vila-real", "12135"},
		{"municipio", "Villarreal de Huerva", "50292"},
		{"municipio", "Elche", "03065"},
		{"municipio", "Elx", "03065"},
		{"municipio", "Torrente", "46244"},
		{"municipio", "San Sebastián", "20069"},
		{"municipio", "Donostia", "20069"},
		{"municipio", "Vitoria", "01059"},
		{"municipio", "Pamplona", "31201"},
		{"municipio", "Lérida", "25120"},
		{"municipio", "Orense", "32054"},
		{"municipio", "La Coruña", "15030"},
		{"municipio", "Palma de Mallorca", "07040"},
		{"provincia", "Vizcaya", "48020"},
		{"provincia", "Guipúzcoa", "20069"},
		{"provincia", "Álava", "01059"},
		{"provincia", "Gerona", "17197"},
		{"provincia", "Lérida", "25120"},
		{"provincia", "Orense", "32054"},
		{"provincia", "La Coruña", "15030"},
		{"provincia", "Baleares", "07040"},
		{"provincia", "Islas Baleares", "07040"},
		{"provincia", "Nafarroa", "31201"},
		{"provincia", "Comunidad de Murcia", "30030"},
		{"provincia", "Alicante", "03065"},
		{"provincia", "Alacant", "03065"},
		{"provincia", "Castelló", "12135"},
		{"provincia", "València", "46244"},
		{"ccaa", "Euskadi", "48020 20069 01059"},
		{"ccaa", "Catalunya", "17197 25120"},
		{"ccaa", "Comunidad Valenciana", "12135 03065 46244"},
		{"ccaa", "País Valencià", "12135 03065 46244"},
		{"ccaa", "Baleares", "07040"},
		{"ccaa", "Galiza", "32054 15030"},
		{"ccaa", "Nafarroa", "31201"},
		{"ccaa", "Comunidad de Madrid", "28134"},
	} {
		t.Run(tc.filter+" "+tc.name, func(t *testing.T) {
			f := SearchFilter{Year: 2026}
			switch tc.filter {
			case "municipio":
				f.Municipio = tc.name
			case "provincia":
				f.Provincia = tc.name
			case "ccaa":
				f.CCAA = tc.name
			}
			res, err := c.QueryParo(context.Background(), f)
			if err != nil {
				t.Fatal(err)
			}
			if got := municipalityCodes(res.Rows); got != tc.want {
				t.Fatalf("municipalities = %q, want %q (warnings %q)", got, tc.want, res.Warnings)
			}
			contratos, err := c.QueryContratos(context.Background(), f)
			if err != nil {
				t.Fatal(err)
			}
			if contratos.MatchedRows != res.MatchedRows {
				t.Fatalf("contratos matched %d rows, paro matched %d", contratos.MatchedRows, res.MatchedRows)
			}
		})
	}

	gastos, err := c.QueryGastos(context.Background(), SearchFilter{Year: 2026, Provincia: "Vizcaya", CCAA: "Euskadi"})
	if err != nil {
		t.Fatal(err)
	}
	if len(gastos.Rows) != 1 || gastos.Rows[0].ProvinceName != "Bizkaia" {
		t.Fatalf("gastos rows = %+v", gastos.Rows)
	}
}

func TestAliasNamesTheMunicipalitiesItLeavesOut(t *testing.T) {
	c := clientAt(t, june2026, placesRoutes())
	for name, tc := range map[string]struct {
		filter SearchFilter
		rows   int
		want   string
	}{
		"other name exists":       {SearchFilter{Municipio: "Villarreal"}, 1, `"Villarreal" was read as Vila-real (12135); not included: Villarreal de Huerva (50292).`},
		"alias in other province": {SearchFilter{Municipio: "Villarreal", Provincia: "Zaragoza"}, 0, "not included: Villarreal de Huerva (50292)."},
		"nothing left out":        {SearchFilter{Municipio: "Orense"}, 1, ""},
	} {
		t.Run(name, func(t *testing.T) {
			tc.filter.Year = 2026
			res, err := c.QueryParo(context.Background(), tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			w := strings.Join(res.Warnings, "\n")
			if len(res.Rows) != tc.rows || !strings.Contains(w, tc.want) || (tc.want == "" && strings.Contains(w, "was read as")) {
				t.Fatalf("rows = %d, warnings = %q", len(res.Rows), w)
			}
		})
	}
}

func TestUnknownProvinceOrCCAAIsAValidationError(t *testing.T) {
	c := clientAt(t, june2026, placesRoutes())
	for name, tc := range map[string]struct {
		filter SearchFilter
		want   []string
	}{
		"province":                      {SearchFilter{Provincia: "Narnia"}, []string{`unknown provincia "Narnia"`, "2026"}},
		"province code":                 {SearchFilter{Provincia: "99"}, []string{`unknown provincia "99"`}},
		"province in unpublished month": {SearchFilter{Provincia: "Narnia", Mes: "diciembre"}, []string{`unknown provincia "Narnia"`}},
		"ccaa":                          {SearchFilter{CCAA: "Narnia"}, []string{`unknown ccaa "Narnia"`}},
		"ccaa in unpublished month":     {SearchFilter{CCAA: "Narnia", Mes: "12"}, []string{`unknown ccaa "Narnia"`}},
		"both":                          {SearchFilter{Provincia: "Mordor", CCAA: "Narnia"}, []string{`unknown provincia "Mordor"`, `unknown ccaa "Narnia"`}},
		"community given as province":   {SearchFilter{Provincia: "Galiza"}, []string{`unknown provincia "Galiza"`, "use ccaa"}},
		"province given as community":   {SearchFilter{CCAA: "Vizcaya"}, []string{`unknown ccaa "Vizcaya"`, "use provincia"}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.filter.Year = 2026
			_, paroErr := c.QueryParo(context.Background(), tc.filter)
			_, contratosErr := c.QueryContratos(context.Background(), tc.filter)
			for _, err := range []error{paroErr, contratosErr} {
				var ve *ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("expected ValidationError, got %v", err)
				}
				for _, want := range tc.want {
					if !strings.Contains(ve.Message, want) {
						t.Fatalf("message = %q, want %q", ve.Message, want)
					}
				}
			}
		})
	}

	_, err := c.QueryGastos(context.Background(), SearchFilter{Year: 2026, Provincia: "Narnia"})
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("gastos: expected ValidationError, got %v", err)
	}

	// Known places that do not overlap are a genuinely empty result, not an unknown place.
	res, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026, Provincia: "Vizcaya", CCAA: "Galicia"})
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(res.Warnings, "\n"); len(res.Rows) != 0 || !strings.Contains(w, "No rows matched the supplied filters.") {
		t.Fatalf("rows = %d, warnings = %q", len(res.Rows), w)
	}
}

func TestUnknownMunicipalityIsExplained(t *testing.T) {
	c := clientAt(t, june2026, placesRoutes())
	for name, f := range map[string]SearchFilter{
		"name":              {Municipio: "Rivendel"},
		"code":              {Municipio: "99999"},
		"unpublished month": {Municipio: "Rivendel", Mes: "diciembre"},
		"known province":    {Municipio: "Rivendel", Provincia: "Girona"},
	} {
		t.Run(name, func(t *testing.T) {
			f.Year = 2026
			res, err := c.QueryParo(context.Background(), f)
			if err != nil {
				t.Fatal(err)
			}
			w := strings.Join(res.Warnings, "\n")
			if len(res.Rows) != 0 || !strings.Contains(w, fmt.Sprintf("Unknown municipio %q", f.Municipio)) || strings.Contains(w, "No rows matched") {
				t.Fatalf("rows = %d, warnings = %q", len(res.Rows), w)
			}
		})
	}

	res, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026, Municipio: "Bilbao", Mes: "diciembre"})
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(res.Warnings, "\n"); strings.Contains(w, "Unknown municipio") || !strings.Contains(w, "Month 202612 is not published") {
		t.Fatalf("known municipality in an unpublished month: %q", w)
	}
}

func TestAmbiguousMunicipalityWarning(t *testing.T) {
	c := clientAt(t, june2026, placesRoutes())
	for name, tc := range map[string]struct {
		filter SearchFilter
		want   string // empty means no ambiguity warning
	}{
		"two towns":                     {SearchFilter{Municipio: "Palma"}, `"Palma" matches 2 different municipalities: Palma de Mallorca (07040), Palma del Río (14049).`},
		"not limited to the page":       {SearchFilter{Municipio: "Palma", Limit: 1}, "Palma del Río (14049)"},
		"same label twice":              {SearchFilter{Municipio: "Torrent"}, "Torrent (17197), Torrent (46244)"},
		"long lists are bounded":        {SearchFilter{Municipio: "Quintana"}, "matches 30 different municipalities: Quintana 1 (09901)"},
		"narrowed by province":          {SearchFilter{Municipio: "Palma", Provincia: "Baleares"}, ""},
		"one town over several months":  {SearchFilter{Municipio: "Palma de Mallorca"}, ""},
		"no municipality filter at all": {SearchFilter{Provincia: "Burgos"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			tc.filter.Year = 2026
			res, err := c.QueryParo(context.Background(), tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			w := strings.Join(res.Warnings, "\n")
			if !strings.Contains(w, tc.want) || (tc.want == "" && strings.Contains(w, "different municipalities")) {
				t.Fatalf("warnings = %q, want %q", w, tc.want)
			}
			if tc.filter.Municipio == "Quintana" && (!strings.Contains(w, "and 15 more") || strings.Contains(w, "Quintana 16 ")) {
				t.Fatalf("list is not bounded: %q", w)
			}
		})
	}
}

func TestFetchedAtReportsTheDownloadTime(t *testing.T) {
	now := june2026
	srv, hits := fixtureServer(t, placesRoutes())
	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithNowFunc(func() time.Time { return now }))
	fetchedAt := func() string {
		t.Helper()
		res, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		var meta struct {
			FetchedAt string `json:"fetched_at"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			t.Fatal(err)
		}
		return meta.FetchedAt
	}
	if got := fetchedAt(); got != "2026-06-15T12:00:00Z" {
		t.Fatalf("fetched_at = %q", got)
	}
	now = now.Add(20 * time.Minute)
	if got := fetchedAt(); got != "2026-06-15T12:00:00Z" || hits.Load() != 1 {
		t.Fatalf("cached fetched_at = %q after %d requests, want the original download time", got, hits.Load())
	}
	now = now.Add(20 * time.Minute)
	if got := fetchedAt(); got != "2026-06-15T12:40:00Z" || hits.Load() != 2 {
		t.Fatalf("refreshed fetched_at = %q after %d requests", got, hits.Load())
	}
}

func TestAliasTablesAreConsistent(t *testing.T) {
	seen := map[string]string{}
	for _, a := range municipalityAliases {
		if len(a.code) != 5 || !allDigits(a.code) {
			t.Errorf("%s: invalid INE code %q", a.published, a.code)
		}
		for _, name := range a.names {
			if FoldSearch(name) != name {
				t.Errorf("alias %q is not folded, so it can never match", name)
			}
			if other, dup := seen[name]; dup {
				t.Errorf("alias %q belongs to both %s and %s", name, other, a.code)
			}
			seen[name] = a.code
		}
	}
	for _, table := range []map[string]string{ccaaAliases, provinceAliases} {
		for name := range table {
			if FoldSearch(name) != name {
				t.Errorf("alias %q is not folded, so it can never match", name)
			}
		}
	}
}
