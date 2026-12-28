package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AbrahamCete/sepe-cli/internal/sepe"
)

const (
	cliParoBanner      = ";;;;PARO REGISTRADO POR MUNICIPIOS DESGLOSADO POR SEXO, TRAMOS DE EDAD Y SECTOR DE LA ACTIVIDAD ECON\xd3MICA;;;;;;;;;;;;;;;"
	cliParoHeader      = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Codigo Municipio; Municipio;total Paro Registrado;Paro hombre edad < 25;Paro hombre edad 25 -45 ;Paro hombre edad >=45;Paro mujer edad < 25;Paro mujer edad 25 -45 ;Paro mujer edad >=45;Paro Agricultura;Paro Industria;Paro Construcci\xf3n;Paro Servicios;Paro Sin empleo Anterior"
	cliContratosBanner = ";;;;CONTRATOS POR MUNICIPIOS DESGLOSADO POR SEXO, TIPO DE CONTRATO Y SECTOR DE LA ACTIVIDAD ECON\xd3MICA;;;;;;;;;;;;;;"
	cliContratosHeader = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Codigo Municipio; Municipio;Total Contratos;Contratos iniciales indefinidos hombres;Contratos iniciales temporales hombres;Contratos convertidos en indefinidos hombres;Contratos iniciales indefinidos mujeres;Contratos iniciales temporales mujeres;Contratos convertidos en indefinidos mujeres;Contratos  Agricultura;Contratos  Industria;Contratos Construcci\xf3n;Contratos  Servicios"
	cliGastosBanner    = ";;;;GASTOS DE PRESTACIONES POR DESEMPLEO ( miles de euros) POR PROVINCIA Y TIPO DE PRESTACI\xd3N;;;;;;"
	cliGastosHeader    = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Gasto Total Prestaci\xf3n;Gasto Prestaci\xf3n Contributiva;Gasto Subsidio Desempleo;Gasto Renta Activa Inserci\xf3n;Gasto Subsidio Eventuales Agrarios"
)

func cliCSV(banner, header string, rows ...string) []byte {
	var b strings.Builder
	b.WriteString(banner + "\r\n" + header + "\r\n")
	for _, r := range rows {
		b.WriteString(r + "\r\n")
	}
	return []byte(b.String())
}

func cliRoutes() map[string][]byte {
	return map[string][]byte{
		sepe.DatasetPathPrefix + "Paro_por_municipios_2026_csv.csv": cliCSV(cliParoBanner, cliParoHeader,
			"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;04001;Abla;65;0;10;24;0;10;21;10;<5;5;45;<5",
			"202602;Febrero de 2026;13;Madrid, Comunidad de;28;Madrid;28001;Madrid;1000;50;200;300;40;180;230;0;10;80;910;0",
		),
		sepe.DatasetPathPrefix + "Contratos_por_municipios_2026_csv.csv": cliCSV(cliContratosBanner, cliContratosHeader,
			"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;04001;Abla;42;6;15;0;5;16;0;<5;0;<5;37",
		),
		sepe.DatasetPathPrefix + "Gastos_Prestaciones_2026_csv.csv": cliCSV(cliGastosBanner, cliGastosHeader,
			"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;38821,05;25109,58;12976,29;8,98;726,2",
			"202601;Enero de 2026;;TOTAL;;;82866,05;53385,58;25604,29;993,98;2882,2",
		),
	}
}

type cliHarness struct {
	app   *App
	out   *bytes.Buffer
	err   *bytes.Buffer
	hits  *atomic.Int32
	serve *httptest.Server
}

func newCLIHarness(t *testing.T, routes map[string][]byte) *cliHarness {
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
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	client := sepe.NewClient(sepe.WithBaseURL(srv.URL), sepe.WithRetryDelay(0), sepe.WithNowFunc(func() time.Time { return fixedNow }))
	h := &cliHarness{out: &bytes.Buffer{}, err: &bytes.Buffer{}, hits: &hits, serve: srv}
	h.app = &App{
		Version: "1.2.3",
		Client:  client,
		Stdin:   strings.NewReader(""),
		Stdout:  h.out,
		Stderr:  h.err,
	}
	return h
}

func (h *cliHarness) run(args ...string) int {
	h.out.Reset()
	h.err.Reset()
	return h.app.Run(context.Background(), args)
}

func decodeJSON(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, string(b))
	}
	return m
}

func TestParoJSONDefault(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	code := h.run("paro", "--year", "2026", "--municipio", "Abla", "--mes", "202601")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr=%s", code, h.err.String())
	}
	if h.err.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", h.err.String())
	}
	m := decodeJSON(t, h.out.Bytes())
	if m["dataset"] != "paro_por_municipios" || m["year"].(float64) != 2026 || m["returned_rows"].(float64) != 1 {
		t.Fatalf("meta = %v", m)
	}
	rows := m["rows"].([]any)
	row := rows[0].(map[string]any)
	if row["municipality"] != "Abla" || row["province"] != "Almería" || row["ccaa"] != "Andalucía" {
		t.Fatalf("row = %v", row)
	}
	industry := row["sector_industry"].(map[string]any)
	if industry["suppressed_lt5"] != true || industry["value"] != nil || industry["raw"] != "<5" {
		t.Fatalf("suppressed cell = %v", industry)
	}
	if row["sector_agriculture"].(map[string]any)["value"].(float64) != 10 {
		t.Fatalf("agriculture = %v", row["sector_agriculture"])
	}
	supp := m["suppression"].(map[string]any)
	if supp["marker"] != "<5" || supp["aggregate_totals_exact"] != false {
		t.Fatalf("suppression = %v", supp)
	}
	src := m["source"].(map[string]any)
	if src["license"] != "CC-BY 4.0" || src["license_url"] != "http://publications.europa.eu/resource/authority/licence/CC_BY_4_0" {
		t.Fatalf("source = %v", src)
	}
	if src["name"] != "Servicio Público de Empleo Estatal - SEPE" {
		t.Fatalf("source name = %v", src["name"])
	}
	if m["loopback_override"] != true {
		t.Fatalf("loopback_override missing")
	}
}

func TestHumanOutputFooterAndLoopbackNotice(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	code := h.run("paro", "--year", "2026", "--municipio", "Abla", "--human")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr=%s", code, h.err.String())
	}
	out := h.out.String()
	for _, want := range []string{
		"SEPE — Registered unemployment by municipality",
		"Abla (04001)",
		"industry=<5",
		"Suppressed cells: 2",
		"loopback override in effect (SEPE_BASE_URL)",
		"Source: Servicio Público de Empleo Estatal - SEPE — ",
		"License: CC-BY 4.0 (http://publications.europa.eu/resource/authority/licence/CC_BY_4_0)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("human output missing %q:\n%s", want, out)
		}
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	licenseIdx, sourceIdx := -1, -1
	for i, l := range lines {
		if strings.HasPrefix(l, "License: ") {
			licenseIdx = i
		}
		if strings.HasPrefix(l, "Source: ") {
			sourceIdx = i
		}
	}
	if sourceIdx < 0 || licenseIdx < 0 || sourceIdx < licenseIdx {
		t.Fatalf("Source footer must follow the license line (license=%d source=%d)", licenseIdx, sourceIdx)
	}
	if strings.Contains(out, `"rows"`) {
		t.Fatalf("human output unexpectedly contains JSON")
	}
}

func TestContratosAndPrestacionesCommands(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	if code := h.run("contratos", "--year", "2026", "--municipio", "abla", "--human"); code != ExitOK {
		t.Fatalf("contratos exit = %d, stderr=%s", code, h.err.String())
	}
	if !strings.Contains(h.out.String(), "SEPE — Registered contracts by municipality") || !strings.Contains(h.out.String(), "agric=<5") {
		t.Fatalf("contratos human output = %s", h.out.String())
	}
	if code := h.run("contratos", "--year", "2026"); code != ExitOK {
		t.Fatalf("contratos json exit = %d", code)
	}
	m := decodeJSON(t, h.out.Bytes())
	if m["dataset"] != "contratos_por_municipios" {
		t.Fatalf("dataset = %v", m["dataset"])
	}

	if code := h.run("prestaciones", "--year", "2026"); code != ExitOK {
		t.Fatalf("prestaciones exit = %d, stderr=%s", code, h.err.String())
	}
	m = decodeJSON(t, h.out.Bytes())
	if m["dataset"] != "gastos_prestaciones" || m["returned_rows"].(float64) != 2 {
		t.Fatalf("prestaciones meta = %v", m)
	}
	rows := m["rows"].([]any)
	total := rows[1].(map[string]any)
	if total["is_total"] != true || total["total_benefit_expenditure"].(map[string]any)["raw"] != "82866,05" {
		t.Fatalf("TOTAL row = %v", total)
	}
	if code := h.run("prestaciones", "--year", "2026", "--human"); code != ExitOK {
		t.Fatalf("prestaciones human exit = %d", code)
	}
	out := h.out.String()
	if !strings.Contains(out, "SEPE — Unemployment benefit expenditure by province") || !strings.Contains(out, "| TOTAL |") || !strings.Contains(out, "thousands of euros") {
		t.Fatalf("prestaciones human output = %s", out)
	}
}

func TestCatalogAndVersionAndHelp(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	if code := h.run("catalog"); code != ExitOK {
		t.Fatalf("catalog exit = %d", code)
	}
	m := decodeJSON(t, h.out.Bytes())
	lic := m["license"].(map[string]any)
	if lic["name"] != "CC-BY 4.0" || lic["url"] != "http://publications.europa.eu/resource/authority/licence/CC_BY_4_0" {
		t.Fatalf("license = %v", lic)
	}
	if len(m["datasets"].([]any)) != 3 || len(m["mcp_tools"].([]any)) != 4 {
		t.Fatalf("catalog shape = %v", m)
	}
	if code := h.run("catalog", "--human"); code != ExitOK {
		t.Fatalf("catalog human exit = %d", code)
	}
	for _, want := range []string{"SEPE Open Data catalog", "Paro_por_municipios_%d_csv.csv", "Source: Servicio Público de Empleo Estatal - SEPE", "CC-BY 4.0"} {
		if !strings.Contains(h.out.String(), want) {
			t.Fatalf("catalog human missing %q", want)
		}
	}
	if h.hits.Load() != 0 {
		t.Fatalf("catalog issued %d HTTP requests, want 0", h.hits.Load())
	}

	if code := h.run("version"); code != ExitOK {
		t.Fatalf("version exit = %d", code)
	}
	if m := decodeJSON(t, h.out.Bytes()); m["name"] != "sepe" || m["version"] != "1.2.3" {
		t.Fatalf("version = %v", m)
	}
	if code := h.run("version", "--human"); code != ExitOK || h.out.String() != "sepe 1.2.3\n" {
		t.Fatalf("version human = %q exit=%d", h.out.String(), code)
	}
	if code := h.run("--version"); code != ExitOK {
		t.Fatalf("--version exit = %d", code)
	}
	if code := h.run(); code != ExitOK || !strings.Contains(h.out.String(), "Usage:") {
		t.Fatalf("no-arg usage exit=%d out=%q", code, h.out.String())
	}
	for _, topic := range []string{"paro", "contratos", "prestaciones", "catalog", "mcp", "version", "help"} {
		if code := h.run("help", topic); code != ExitOK || !strings.Contains(h.out.String(), "Usage:") {
			t.Fatalf("help %s exit=%d out=%q", topic, code, h.out.String())
		}
	}
	if code := h.run("help", "bogus"); code != ExitValidation {
		t.Fatalf("help bogus exit = %d, want 2", code)
	}
	if code := h.run("paro", "--help"); code != ExitOK || !strings.Contains(h.out.String(), "Usage: sepe paro") {
		t.Fatalf("paro --help exit=%d out=%q", code, h.out.String())
	}
	if code := h.run("--help", "extra"); code != ExitValidation {
		t.Fatalf("--help extra exit = %d, want 2", code)
	}
	if code := h.run("unknowncmd"); code != ExitValidation {
		t.Fatalf("unknown command exit = %d, want 2", code)
	}
	if !strings.Contains(h.err.String(), "validation_error") {
		t.Fatalf("unknown command stderr = %s", h.err.String())
	}
}

func TestStrictFlagParsing(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		wantMsg string
		human   bool
	}{
		{"repeated scalar flag", []string{"paro", "--year", "2026", "--year", "2025"}, "must not be repeated", false},
		{"repeated string flag", []string{"paro", "--year", "2026", "--municipio", "Abla", "--municipio", "Madrid"}, "must not be repeated", false},
		{"repeated boolean flag", []string{"paro", "--human", "--human"}, "must not be repeated", true},
		{"repeated boolean equals", []string{"paro", "--human=true", "--human=false"}, "must not be repeated", false},
		{"unknown flag", []string{"paro", "--nope", "1"}, "unknown flag", false},
		{"single dash flag", []string{"paro", "-year", "2026"}, "unknown flag", false},
		{"positional argument", []string{"paro", "extra"}, "positional", false},
		{"missing flag value", []string{"paro", "--year"}, "requires a value", false},
		{"empty flag value", []string{"paro", "--municipio="}, "must not be empty", false},
		{"blank flag value", []string{"paro", "--municipio", "   "}, "must not be empty", false},
		{"empty folding filter", []string{"paro", "--year", "2026", "--municipio", "---"}, "letter or digit", false},
		{"control or bidi argument", []string{"paro", "--municipio", "A\u202ebla"}, "control or formatting", false},
		{"municipio on province dataset", []string{"prestaciones", "--municipio", "Abla"}, "unknown flag", false},
		{"invalid year", []string{"paro", "--year", "abc"}, "non-negative integer", false},
		{"negative year", []string{"paro", "--year", "-1"}, "non-negative integer", false},
		{"invalid limit", []string{"paro", "--limit", "x"}, "non-negative integer", false},
		{"invalid offset", []string{"paro", "--offset", "-2"}, "non-negative integer", false},
		{"invalid bool value", []string{"paro", "--human=maybe"}, "boolean", false},
		{"help with unexpected positionals", []string{"version", "extra"}, "positional", false},
		{"mcp rejects flags", []string{"mcp", "--human"}, "unknown flag", false},
		{"mcp rejects positionals", []string{"mcp", "extra"}, "positional", false},
		{"catalog rejects positionals", []string{"catalog", "extra"}, "positional", false},
		{"double dash exposes positional", []string{"paro", "--", "--year"}, "positional", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newCLIHarness(t, cliRoutes())
			code := h.run(tc.args...)
			if code != ExitValidation {
				t.Fatalf("exit = %d, want 2 (stderr=%s)", code, h.err.String())
			}
			if h.hits.Load() != 0 {
				t.Fatalf("invalid flags triggered %d HTTP requests", h.hits.Load())
			}
			if !strings.Contains(h.err.String(), tc.wantMsg) {
				t.Fatalf("stderr %q missing %q", h.err.String(), tc.wantMsg)
			}
			if tc.human && !strings.Contains(h.err.String(), "Error [validation_error]") {
				t.Fatalf("expected human error rendering, got %q", h.err.String())
			}
		})
	}
}

func TestFlagEqualsSyntaxWorks(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	code := h.run("paro", "--year=2026", "--municipio=Abla", "--limit=1", "--human=false")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr=%s", code, h.err.String())
	}
	m := decodeJSON(t, h.out.Bytes())
	if m["returned_rows"].(float64) != 1 || m["query"].(map[string]any)["limit"].(float64) != 1 {
		t.Fatalf("output = %v", m)
	}
}

func TestRuntimeErrorExitCodes(t *testing.T) {
	routes := cliRoutes()
	routes[sepe.DatasetPathPrefix+"Paro_por_municipios_2024_csv.csv"] = []byte("broken payload")

	t.Run("not found returns exit 3", func(t *testing.T) {
		h := newCLIHarness(t, routes)
		if code := h.run("paro", "--year", "2025"); code != ExitNotFound {
			t.Fatalf("exit = %d, want 3", code)
		}
		m := decodeJSON(t, h.err.Bytes())
		errObj := m["error"].(map[string]any)
		if errObj["code"] != "not_found" || errObj["status_code"].(float64) != 404 {
			t.Fatalf("error = %v", errObj)
		}
	})

	t.Run("format error returns exit 1", func(t *testing.T) {
		h := newCLIHarness(t, routes)
		code := h.run("paro", "--year", "2024")
		if code != ExitRuntime {
			t.Fatalf("exit = %d, want 1", code)
		}
		m := decodeJSON(t, h.err.Bytes())
		if m["error"].(map[string]any)["code"] != "data_format_error" {
			t.Fatalf("error = %v", m)
		}
	})

	t.Run("upstream blocked returns exit 1 with redacted retry-after", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusForbidden)
		}))
		defer srv.Close()
		h := &cliHarness{out: &bytes.Buffer{}, err: &bytes.Buffer{}, hits: &hits, serve: srv}
		h.app = &App{Version: "test", Client: sepe.NewClient(sepe.WithBaseURL(srv.URL)), Stdout: h.out, Stderr: h.err}
		code := h.app.Run(context.Background(), []string{"paro", "--year", "2026"})
		if code != ExitRuntime {
			t.Fatalf("exit = %d, want 1", code)
		}
		m := decodeJSON(t, h.err.Bytes())
		errObj := m["error"].(map[string]any)
		if errObj["code"] != "upstream_blocked" || errObj["status_code"].(float64) != 403 || errObj["retry_after"] != "120" {
			t.Fatalf("error = %v", errObj)
		}
		if hits.Load() != 1 {
			t.Fatalf("blocked status was retried: %d", hits.Load())
		}
	})

	t.Run("validation error before I/O returns exit 2", func(t *testing.T) {
		h := newCLIHarness(t, routes)
		if code := h.run("paro", "--year", "1999"); code != ExitValidation {
			t.Fatalf("exit = %d, want 2", code)
		}
		if h.hits.Load() != 0 {
			t.Fatalf("invalid year triggered HTTP request")
		}
	})

	t.Run("human runtime error is sanitized text", func(t *testing.T) {
		h := newCLIHarness(t, routes)
		if code := h.run("paro", "--year", "2025", "--human"); code != ExitNotFound {
			t.Fatalf("exit = %d, want 3", code)
		}
		if !strings.Contains(h.err.String(), "Error [not_found]") {
			t.Fatalf("stderr = %s", h.err.String())
		}
	})

	t.Run("stderr write error surfaces json envelope", func(t *testing.T) {
		h := newCLIHarness(t, routes)
		h.app.Stderr = failingWriter{}
		if code := h.run("paro", "--year", "2025"); code != ExitNotFound {
			t.Fatalf("exit = %d, want 3 even when stderr fails", code)
		}
	})
}

type failingWriter struct{}

func (failingWriter) Write(p []byte) (int, error) { return 0, errors.New("write failed") }

func TestOutputWriteFailureReturnsExitOne(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	h.app.Stdout = failingWriter{}
	code := h.app.Run(context.Background(), []string{"version"})
	if code != ExitRuntime {
		t.Fatalf("exit = %d, want 1", code)
	}
	m := decodeJSON(t, h.err.Bytes())
	if m["error"].(map[string]any)["code"] != "internal_error" {
		t.Fatalf("error = %v", m)
	}
}

func TestCanceledContextReturnsPromptly(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code := h.app.Run(ctx, []string{"version"})
	if code != ExitRuntime {
		t.Fatalf("exit = %d, want 1", code)
	}
	if h.out.Len() != 0 {
		t.Fatalf("canceled write should not emit stdout, got %q", h.out.String())
	}
}

func TestMCPCommandWiring(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	wantErr := errors.New("mcp failed")
	called := false
	h.app.RunMCP = func(ctx context.Context, c *sepe.Client, in io.Reader, out io.Writer) error {
		called = true
		if c == nil || in == nil || out == nil {
			t.Fatalf("mcp wiring passed nil dependency")
		}
		return wantErr
	}
	if code := h.run("mcp"); code != ExitRuntime {
		t.Fatalf("mcp failure exit = %d, want 1", code)
	}
	if !called {
		t.Fatalf("RunMCP was not called")
	}
	if !strings.Contains(h.err.String(), "mcp failed") {
		t.Fatalf("stderr = %s", h.err.String())
	}

	h.app.RunMCP = func(ctx context.Context, c *sepe.Client, in io.Reader, out io.Writer) error {
		return nil
	}
	if code := h.run("mcp"); code != ExitOK {
		t.Fatalf("mcp success exit = %d, want 0", code)
	}
}

func TestEmptyMCPConfigReturnsValidationError(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	h.app.RunMCP = nil
	if code := h.run("mcp"); code != ExitValidation {
		t.Fatalf("exit = %d, want 2", code)
	}
}

func TestEffectiveHumanFlag(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"paro"}, false},
		{[]string{"paro", "--human"}, true},
		{[]string{"paro", "--human=true"}, true},
		{[]string{"paro", "--human=false"}, false},
		{[]string{"paro", "--", "--human"}, false},
		{[]string{"--human", "paro"}, true},
	}
	for _, tc := range cases {
		if got := EffectiveHumanFlag(tc.args); got != tc.want {
			t.Fatalf("EffectiveHumanFlag(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestSanitizeText(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"plain", "plain"},
		{"a\x1b[31mred\x1b[0mb", "aredb"},
		{"a\x1b]0;title\x07b", "ab"},
		{"a\x1b]0;title\x1b\\b", "ab"},
		{"tab\there\nline", "tab here line"},
		{"bidi\u202eoverride\u2066isolate\u200f", "bidioverrideisolate"},
		{"c1\u0085control", "c1control"},
		{"del\x7fchar", "delchar"},
		{"line\u2028sep\u2029", "linesep"},
	}
	for _, tc := range cases {
		if got := sanitizeText(tc.in); got != tc.want {
			t.Fatalf("sanitizeText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestZeroRowHumanOutput(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	if code := h.run("paro", "--year", "2026", "--municipio", "NoExiste", "--human"); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(h.out.String(), "(no rows)") || !strings.Contains(h.out.String(), `Unknown municipio "NoExiste"`) {
		t.Fatalf("output = %s", h.out.String())
	}
}

func TestPlaceFiltersOnEveryCommand(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	for _, cmd := range []string{"paro", "contratos", "prestaciones"} {
		for _, args := range [][]string{{"--provincia", "Narnia"}, {"--ccaa", "Narnia"}, {"--provincia", "Narnia", "--mes", "12"}} {
			if code := h.run(append([]string{cmd, "--year", "2026"}, args...)...); code != ExitValidation {
				t.Fatalf("%s %v: exit = %d, want %d", cmd, args, code, ExitValidation)
			}
			if h.out.Len() != 0 || !strings.Contains(h.err.String(), "validation_error") || !strings.Contains(h.err.String(), "Narnia") {
				t.Fatalf("%s %v: stdout = %q, stderr = %q", cmd, args, h.out.String(), h.err.String())
			}
		}
		if code := h.run(cmd, "--year", "2026", "--ccaa", "Andalusia"); code != ExitOK {
			t.Fatalf("%s alias: exit = %d, stderr = %s", cmd, code, h.err.String())
		}
		if got := decodeJSON(t, h.out.Bytes()); got["matched_rows"] != float64(1) || got["fetched_at"] != "2026-06-15T12:00:00Z" {
			t.Fatalf("%s alias: matched_rows = %v, fetched_at = %v", cmd, got["matched_rows"], got["fetched_at"])
		}
		if code := h.run(cmd, "--year", "2026", "--human"); code != ExitOK || !strings.Contains(h.out.String(), "Fetched: 2026-06-15T12:00:00Z") {
			t.Fatalf("%s --human: exit = %d, output = %s", cmd, code, h.out.String())
		}
	}
}
