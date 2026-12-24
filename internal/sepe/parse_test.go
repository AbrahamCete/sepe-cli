package sepe

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

const paroBanner = ";;;;PARO REGISTRADO POR MUNICIPIOS DESGLOSADO POR SEXO, TRAMOS DE EDAD Y SECTOR DE LA ACTIVIDAD ECON\xd3MICA;;;;;;;;;;;;;;;"
const paroHeader = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Codigo Municipio; Municipio;total Paro Registrado;Paro hombre edad < 25;Paro hombre edad 25 -45 ;Paro hombre edad >=45;Paro mujer edad < 25;Paro mujer edad 25 -45 ;Paro mujer edad >=45;Paro Agricultura;Paro Industria;Paro Construcci\xf3n;Paro Servicios;Paro Sin empleo Anterior"

const contratosBanner = ";;;;CONTRATOS POR MUNICIPIOS DESGLOSADO POR SEXO, TIPO DE CONTRATO Y SECTOR DE LA ACTIVIDAD ECON\xd3MICA;;;;;;;;;;;;;;"
const contratosHeader = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Codigo Municipio; Municipio;Total Contratos;Contratos iniciales indefinidos hombres;Contratos iniciales temporales hombres;Contratos convertidos en indefinidos hombres;Contratos iniciales indefinidos mujeres;Contratos iniciales temporales mujeres;Contratos convertidos en indefinidos mujeres;Contratos  Agricultura;Contratos  Industria;Contratos Construcci\xf3n;Contratos  Servicios"

const gastosBanner = ";;;;GASTOS DE PRESTACIONES POR DESEMPLEO ( miles de euros) POR PROVINCIA Y TIPO DE PRESTACI\xd3N;;;;;;"
const gastosHeader = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Gasto Total Prestaci\xf3n;Gasto Prestaci\xf3n Contributiva;Gasto Subsidio Desempleo;Gasto Renta Activa Inserci\xf3n;Gasto Subsidio Eventuales Agrarios"

func joinCSV(banner, header string, rows ...string) []byte {
	var b strings.Builder
	b.WriteString(banner)
	b.WriteString("\r\n")
	b.WriteString(header)
	b.WriteString("\r\n")
	for _, r := range rows {
		b.WriteString(r)
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}

// parseAll runs a payload through the production page collector without filters.
func parseAll[T any](body []byte, kind DatasetKind, year int, build rowBuilder[T]) (*resultPage[T], error) {
	def, _ := DatasetDefFor(kind)
	return collectPage(body, def, &normalizedFilter{year: year}, build)
}

func parseParo(body []byte) (*resultPage[ParoRow], error) {
	return parseAll(body, KindParo, 2026, buildParoRow)
}

func parseGastos(body []byte, year int) (*resultPage[GastosRow], error) {
	return parseAll(body, KindGastos, year, buildGastosRow)
}

func paroFixture() []byte {
	return joinCSV(paroBanner, paroHeader,
		"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;04001;Abla;65;0;10;24;0;10;21;10;<5;5;45;<5",
		"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;04002;Almer\xeda;12;0;0;5;0;2;5;0;0;0;12;0",
		"202602;Febrero de 2026;13;Madrid, Comunidad de;28;Madrid;28001;Madrid;1000;50;200;300;40;180;230;0;10;80;910;0",
		"202603;Marzo de 2026;19;Melilla;52;Melilla;52001;Melilla;<5;0;0;0;0;0;0;0;0;0;<5;0",
	)
}

func contratosFixture() []byte {
	return joinCSV(contratosBanner, contratosHeader,
		"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;04001;Abla;42;6;15;0;5;16;0;<5;0;<5;37",
		"202602;Febrero de 2026;13;Madrid, Comunidad de;28;Madrid;28001;Madrid;500;100;200;10;90;180;10;0;20;70;420",
	)
}

func gastosFixture() []byte {
	return joinCSV(gastosBanner, gastosHeader,
		"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;38821,05;25109,58;12976,29;8,98;726,2",
		"202601;Enero de 2026;13;Madrid, Comunidad de;28;Madrid;44045;28276;12628;985;2156",
		"202601;Enero de 2026;;TOTAL;;;82866,05;53385,58;25604,29;993,98;2882,2",
	)
}

func TestDecodeTextLatin1AndWindows1252(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"plain ascii", []byte("Abla;65"), "Abla;65"},
		{"utf8 passes through", []byte("Almería"), "Almería"},
		{"latin1 accents", []byte("Almer\xeda;Andaluc\xeda;ECON\xd3MICA"), "Almería;Andalucía;ECONÓMICA"},
		{"cp1252 euro and quotes", []byte("a\x80b\x93c\x94d"), "a€b“c”d"},
		{"cp1252 undefined stays C1", []byte("a\x81b"), "a\u0081b"},
		{"utf8 bom stripped", append([]byte{0xEF, 0xBB, 0xBF}, []byte("hola")...), "hola"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DecodeText(tc.in)
			if got != tc.want {
				t.Fatalf("DecodeText(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("DecodeText returned invalid UTF-8: %q", got)
			}
		})
	}
}

func TestParseParoCSVSuppressionHonesty(t *testing.T) {
	body := paroFixture()
	if utf8.Valid(body) {
		t.Fatalf("fixture must be Latin-1 bytes that are invalid UTF-8")
	}
	parsed, err := parseParo(body)
	if err != nil {
		t.Fatalf("parseParo: %v", err)
	}
	if len(parsed.rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(parsed.rows))
	}
	first := parsed.rows[0]
	if first.CCAAName != "Andalucía" || first.ProvinceName != "Almería" {
		t.Fatalf("accents were not decoded: %+v", first)
	}
	if first.TotalRegisteredUnemployment.Value == nil || *first.TotalRegisteredUnemployment.Value != 65 {
		t.Fatalf("total = %+v, want 65", first.TotalRegisteredUnemployment)
	}
	if !first.Industry.SuppressedLT5 || first.Industry.Value != nil || first.Industry.Raw != "<5" {
		t.Fatalf("industry must stay suppressed with nil value: %+v", first.Industry)
	}
	if first.Agriculture.Value == nil || *first.Agriculture.Value != 10 {
		t.Fatalf("agriculture must be 10: %+v", first.Agriculture)
	}
	if !first.NoPreviousEmployment.SuppressedLT5 || first.NoPreviousEmployment.Value != nil {
		t.Fatalf("no-previous must stay suppressed: %+v", first.NoPreviousEmployment)
	}
	if first.SuppressedCells != 2 {
		t.Fatalf("row suppressed = %d, want 2", first.SuppressedCells)
	}
	if first.MenUnder25.Value == nil || *first.MenUnder25.Value != 0 {
		t.Fatalf("explicit zero must stay zero: %+v", first.MenUnder25)
	}
	last := parsed.rows[3]
	if !last.TotalRegisteredUnemployment.SuppressedLT5 || last.TotalRegisteredUnemployment.Value != nil {
		t.Fatalf("suppressed total must have nil value, never 0: %+v", last.TotalRegisteredUnemployment)
	}
	if parsed.suppressed != 4 {
		t.Fatalf("dataset suppressed = %d, want 4", parsed.suppressed)
	}
	if len(parsed.info.months) != 3 || parsed.info.months[0].Code != "202601" || parsed.info.months[2].Name != "Marzo de 2026" {
		t.Fatalf("months = %+v", parsed.info.months)
	}
}

func TestParseContratosCSV(t *testing.T) {
	parsed, err := parseAll(contratosFixture(), KindContratos, 2026, buildContratosRow)
	if err != nil {
		t.Fatalf("ParseContratosCSV: %v", err)
	}
	if len(parsed.rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(parsed.rows))
	}
	r := parsed.rows[0]
	if *r.TotalContracts.Value != 42 {
		t.Fatalf("total contracts = %+v", r.TotalContracts)
	}
	if !r.Agriculture.SuppressedLT5 || !r.Construction.SuppressedLT5 {
		t.Fatalf("expected suppressed cells in %+v", r)
	}
	if r.SuppressedCells != 2 || parsed.suppressed != 2 {
		t.Fatalf("suppressed counts: row=%d dataset=%d", r.SuppressedCells, parsed.suppressed)
	}
}

func TestParseGastosCSVDecimalsAndTotalRow(t *testing.T) {
	parsed, err := parseGastos(gastosFixture(), 2026)
	if err != nil {
		t.Fatalf("ParseGastosCSV: %v", err)
	}
	if len(parsed.rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(parsed.rows))
	}
	r0 := parsed.rows[0]
	if r0.TotalBenefitExpenditure.Raw != "38821,05" || r0.TotalBenefitExpenditure.Value == nil {
		t.Fatalf("decimal cell = %+v", r0.TotalBenefitExpenditure)
	}
	if got := *r0.TotalBenefitExpenditure.Value; got < 38821.049 || got > 38821.051 {
		t.Fatalf("decimal value = %v", got)
	}
	if got := *r0.ActiveInsertionIncome.Value; got < 8.979 || got > 8.981 {
		t.Fatalf("small decimal value = %v", got)
	}
	r1 := parsed.rows[1]
	if r1.TotalBenefitExpenditure.Raw != "44045" || r1.TotalBenefitExpenditure.Value == nil || *r1.TotalBenefitExpenditure.Value != 44045 {
		t.Fatalf("integer decimal cell = %+v", r1.TotalBenefitExpenditure)
	}
	total := parsed.rows[2]
	if !total.IsTotal || total.ProvinceCode != "" || total.ProvinceName != "" || total.CCAAName != "TOTAL" {
		t.Fatalf("TOTAL row not flagged correctly: %+v", total)
	}
	if total.TotalBenefitExpenditure.Raw != "82866,05" {
		t.Fatalf("TOTAL raw = %q", total.TotalBenefitExpenditure.Raw)
	}
}

func TestParseRejectsMalformedInputs(t *testing.T) {
	goodRow := "202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;04001;Abla;65;0;10;24;0;10;21;10;<5;5;45;<5"
	cases := []struct {
		name string
		body []byte
		want string
	}{
		{"empty body", nil, "empty CSV payload"},
		{"banner only", []byte(paroBanner), "banner line and a header line"},
		{"missing banner prefix", joinCSV("PARO SIN PREFIJO", paroHeader, goodRow), "banner"},
		{"wrong header column", joinCSV(paroBanner, strings.Replace(paroHeader, "Provincia", "ProvinciaX", 1), goodRow), "header mismatch"},
		{"short header", joinCSV(paroBanner, "Código mes ;mes", goodRow), "columns"},
		{"short row", joinCSV(paroBanner, paroHeader, "202601;Enero de 2026;1"), "columns"},
		{"unexpected count token", joinCSV(paroBanner, paroHeader, strings.Replace(goodRow, ";65;", ";N/A;", 1)), "unexpected count value"},
		{"negative count", joinCSV(paroBanner, paroHeader, strings.Replace(goodRow, ";65;", ";-4;", 1)), "unexpected count value"},
		{"empty count", joinCSV(paroBanner, paroHeader, strings.Replace(goodRow, ";65;", ";;", 1)), "empty numeric cell"},
		{"bad month code", joinCSV(paroBanner, paroHeader, strings.Replace(goodRow, "202601;", "2026;", 1)), "invalid month code"},
		{"missing municipality", joinCSV(paroBanner, paroHeader, strings.Replace(goodRow, ";04001;Abla;", ";;;", 1)), "missing municipality"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseParo(tc.body)
			if err == nil {
				t.Fatalf("expected error")
			}
			var fe *FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("expected *FormatError, got %T: %v", err, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}

	t.Run("gastos rejects double separators", func(t *testing.T) {
		body := joinCSV(gastosBanner, gastosHeader,
			"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;1.234,56;1;1;1;1")
		if _, err := parseGastos(body, 2026); err == nil || !strings.Contains(err.Error(), "unexpected decimal value") {
			t.Fatalf("expected decimal error, got %v", err)
		}
	})
	t.Run("gastos rejects masked token in decimal column", func(t *testing.T) {
		body := joinCSV(gastosBanner, gastosHeader,
			"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;<5;1;1;1;1")
		if _, err := parseGastos(body, 2026); err == nil || !strings.Contains(err.Error(), "unexpected decimal value") {
			t.Fatalf("expected decimal error, got %v", err)
		}
	})
	t.Run("gastos rejects TOTAL row with province", func(t *testing.T) {
		body := joinCSV(gastosBanner, gastosHeader,
			"202601;Enero de 2026;;TOTAL;4;Almer\xeda;1;1;1;1;1")
		if _, err := parseGastos(body, 2026); err == nil || !strings.Contains(err.Error(), "TOTAL row") {
			t.Fatalf("expected TOTAL row error, got %v", err)
		}
	})
}

func TestControlAndBiDiFieldsAreStrippedOnParse(t *testing.T) {
	// Decode the Latin-1 fixture to UTF-8, inject raw control/BiDi runes, and feed the
	// UTF-8 payload through the parser (DecodeText passes valid UTF-8 through unchanged).
	decoded := DecodeText(paroFixture())
	poisoned := strings.Replace(decoded, ";Abla;", ";A\x1bb\u202ela;", 1)
	if poisoned == decoded {
		t.Fatalf("failed to inject control characters into fixture")
	}
	body := []byte(poisoned)
	parsed, err := parseParo(body)
	if err != nil {
		t.Fatalf("parseParo: %v", err)
	}
	if got := parsed.rows[0].MunicipalityName; got != "Abla" {
		t.Fatalf("municipality = %q, want sanitized Abla", got)
	}
	if HasControlChars(parsed.rows[0].MunicipalityName) {
		t.Fatalf("control or BiDi rune survived parsing")
	}
}

func TestCountCellJSONShape(t *testing.T) {
	c := CountCell{Raw: "<5", SuppressedLT5: true}
	if c.Value != nil {
		t.Fatalf("suppressed cell must have nil value")
	}
	n := intPtr(0)
	z := CountCell{Raw: "0", Value: n}
	if z.SuppressedLT5 || *z.Value != 0 {
		t.Fatalf("zero cell = %+v", z)
	}
}

func TestCatalogMetadata(t *testing.T) {
	cat := BuildCatalog()
	if cat.License.Name != "CC-BY 4.0" || cat.License.URL != "http://publications.europa.eu/resource/authority/licence/CC_BY_4_0" {
		t.Fatalf("license = %+v", cat.License)
	}
	if cat.Source != "Servicio Público de Empleo Estatal - SEPE" {
		t.Fatalf("source = %q", cat.Source)
	}
	if len(cat.Datasets) != 3 {
		t.Fatalf("datasets = %d, want 3", len(cat.Datasets))
	}
	want := map[string]struct {
		first int
		last  int
		cols  int
	}{
		"paro_por_municipios":      {2006, 2026, 20},
		"contratos_por_municipios": {2006, 2026, 19},
		"gastos_prestaciones":      {2010, 2026, 11},
	}
	for _, ds := range cat.Datasets {
		w, ok := want[ds.ID]
		if !ok {
			t.Fatalf("unexpected dataset %q", ds.ID)
		}
		if ds.FirstYear != w.first || ds.LastVerifiedYear != w.last {
			t.Fatalf("%s years = %d..%d, want %d..%d", ds.ID, ds.FirstYear, ds.LastVerifiedYear, w.first, w.last)
		}
		if len(ds.Years) != w.last-w.first+1 || ds.Years[0] != w.first || ds.Years[len(ds.Years)-1] != w.last {
			t.Fatalf("%s years list = %v", ds.ID, ds.Years)
		}
		if len(ds.Columns) != w.cols {
			t.Fatalf("%s columns = %d, want %d", ds.ID, len(ds.Columns), w.cols)
		}
		if ds.URLTemplate == "" || ds.FileTemplate == "" {
			t.Fatalf("%s missing templates", ds.ID)
		}
	}
}

func TestFiveColumnGuardNote(t *testing.T) {
	// Guard against accidentally changing the number of count cells asserted in tests.
	def, _ := DatasetDefFor(KindParo)
	if len(def.Headers) != 20 {
		t.Fatalf("paro headers = %d", len(def.Headers))
	}
}
