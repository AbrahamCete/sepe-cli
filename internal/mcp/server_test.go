package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/AbrahamCete/sepe-cli/internal/sepe"
)

const (
	mcpParoBanner      = ";;;;PARO REGISTRADO POR MUNICIPIOS DESGLOSADO POR SEXO, TRAMOS DE EDAD Y SECTOR DE LA ACTIVIDAD ECON\xd3MICA;;;;;;;;;;;;;;;"
	mcpParoHeader      = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Codigo Municipio; Municipio;total Paro Registrado;Paro hombre edad < 25;Paro hombre edad 25 -45 ;Paro hombre edad >=45;Paro mujer edad < 25;Paro mujer edad 25 -45 ;Paro mujer edad >=45;Paro Agricultura;Paro Industria;Paro Construcci\xf3n;Paro Servicios;Paro Sin empleo Anterior"
	mcpContratosBanner = ";;;;CONTRATOS POR MUNICIPIOS DESGLOSADO POR SEXO, TIPO DE CONTRATO Y SECTOR DE LA ACTIVIDAD ECON\xd3MICA;;;;;;;;;;;;;;"
	mcpContratosHeader = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Codigo Municipio; Municipio;Total Contratos;Contratos iniciales indefinidos hombres;Contratos iniciales temporales hombres;Contratos convertidos en indefinidos hombres;Contratos iniciales indefinidos mujeres;Contratos iniciales temporales mujeres;Contratos convertidos en indefinidos mujeres;Contratos  Agricultura;Contratos  Industria;Contratos Construcci\xf3n;Contratos  Servicios"
	mcpGastosBanner    = ";;;;GASTOS DE PRESTACIONES POR DESEMPLEO ( miles de euros) POR PROVINCIA Y TIPO DE PRESTACI\xd3N;;;;;;"
	mcpGastosHeader    = "C\xf3digo mes ;mes;C\xf3digo de CA;Comunidad Aut\xf3noma;Codigo Provincia;Provincia;Gasto Total Prestaci\xf3n;Gasto Prestaci\xf3n Contributiva;Gasto Subsidio Desempleo;Gasto Renta Activa Inserci\xf3n;Gasto Subsidio Eventuales Agrarios"
)

func mcpCSV(banner, header string, rows ...string) []byte {
	var b strings.Builder
	b.WriteString(banner + "\r\n" + header + "\r\n")
	for _, r := range rows {
		b.WriteString(r + "\r\n")
	}
	return []byte(b.String())
}

func mcpRoutes() map[string][]byte {
	return map[string][]byte{
		sepe.DatasetPathPrefix + "Paro_por_municipios_2026_csv.csv": mcpCSV(mcpParoBanner, mcpParoHeader,
			"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;04001;Abla;65;0;10;24;0;10;21;10;<5;5;45;<5",
			"202602;Febrero de 2026;13;Madrid, Comunidad de;28;Madrid;28001;Madrid;1000;50;200;300;40;180;230;0;10;80;910;0",
		),
		sepe.DatasetPathPrefix + "Contratos_por_municipios_2026_csv.csv": mcpCSV(mcpContratosBanner, mcpContratosHeader,
			"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;04001;Abla;42;6;15;0;5;16;0;<5;0;<5;37",
		),
		sepe.DatasetPathPrefix + "Gastos_Prestaciones_2026_csv.csv": mcpCSV(mcpGastosBanner, mcpGastosHeader,
			"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;38821,05;25109,58;12976,29;8,98;726,2",
			"202601;Enero de 2026;;TOTAL;;;82866,05;53385,58;25604,29;993,98;2882,2",
		),
		sepe.DatasetPathPrefix + "Paro_por_municipios_2024_csv.csv": []byte("broken payload"),
	}
}

type mcpFixture struct {
	client *sepe.Client
	hits   *atomic.Int32
	server *httptest.Server
}

func newMCPFixture(t *testing.T) *mcpFixture {
	t.Helper()
	routes := mcpRoutes()
	var hits atomic.Int32
	var blockMu sync.Mutex
	block := make(chan struct{})
	blockClosed := false
	fx := &mcpFixture{hits: &hits}
	fx.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		blockMu.Lock()
		select {
		case <-block:
		default:
			// not blocked
		}
		blockMu.Unlock()
		body, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(func() {
		blockMu.Lock()
		if !blockClosed {
			close(block)
			blockClosed = true
		}
		blockMu.Unlock()
		fx.server.Close()
	})
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	fx.client = sepe.NewClient(sepe.WithBaseURL(fx.server.URL), sepe.WithRetryDelay(0), sepe.WithNowFunc(func() time.Time { return fixedNow }))
	return fx
}

type mcpSession struct {
	t     *testing.T
	inW   *io.PipeWriter
	lines chan []byte
	done  chan struct{}
	mu    sync.Mutex
	err   error
}

func startSessionWithClient(t *testing.T, client *sepe.Client, opts serveOptions) *mcpSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	s := &mcpSession{t: t, inW: inW, lines: make(chan []byte, 4096), done: make(chan struct{})}
	go func() {
		s.mu.Lock()
		s.err = serveStdio(ctx, client, "test-version", inR, outW, opts)
		s.mu.Unlock()
		close(s.done)
	}()
	go func() {
		br := bufio.NewReaderSize(outR, 64*1024)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				trimmed := append([]byte(nil), bytes.TrimSuffix(line, []byte("\n"))...)
				s.lines <- trimmed
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = inW.Close()
		_ = outR.Close()
	})
	return s
}

func startSession(t *testing.T, client *sepe.Client) *mcpSession {
	return startSessionWithClient(t, client, defaultServeOptions())
}

func (s *mcpSession) serverErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *mcpSession) sendRaw(line []byte) {
	s.t.Helper()
	if _, err := s.inW.Write(append(append([]byte(nil), line...), '\n')); err != nil {
		s.t.Fatalf("write frame: %v", err)
	}
}

func (s *mcpSession) send(v any) {
	s.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		s.t.Fatalf("marshal request: %v", err)
	}
	s.sendRaw(b)
}

func (s *mcpSession) decodeLine(b []byte) map[string]any {
	s.t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		s.t.Fatalf("invalid response JSON %q: %v", string(b), err)
	}
	if m["jsonrpc"] != "2.0" {
		s.t.Fatalf("response missing jsonrpc 2.0: %v", m)
	}
	return m
}

// tryReadLine prefers an already-delivered frame over server-exit observation so a
// response flushed just before a clean EOF shutdown is never lost to channel ordering.
func (s *mcpSession) tryReadLine() (map[string]any, bool) {
	select {
	case b := <-s.lines:
		return s.decodeLine(b), true
	default:
		return nil, false
	}
}

func (s *mcpSession) read() map[string]any {
	s.t.Helper()
	if m, ok := s.tryReadLine(); ok {
		return m
	}
	select {
	case b := <-s.lines:
		return s.decodeLine(b)
	case <-s.done:
		if m, ok := s.tryReadLine(); ok {
			return m
		}
		s.t.Fatalf("server exited unexpectedly: %v", s.serverErr())
		return nil
	case <-time.After(10 * time.Second):
		s.t.Fatalf("timed out waiting for server response")
		return nil
	}
}

func (s *mcpSession) readWithin(d time.Duration) (map[string]any, bool) {
	s.t.Helper()
	if m, ok := s.tryReadLine(); ok {
		return m, true
	}
	select {
	case b := <-s.lines:
		return s.decodeLine(b), true
	case <-s.done:
		if m, ok := s.tryReadLine(); ok {
			return m, true
		}
		return nil, false
	case <-time.After(d):
		return nil, false
	}
}

func (s *mcpSession) expectNoResponseWithin(d time.Duration) {
	s.t.Helper()
	if m, ok := s.readWithin(d); ok {
		s.t.Fatalf("expected no response, got %v", m)
	}
}

func (s *mcpSession) closeInput() {
	s.t.Helper()
	_ = s.inW.Close()
}

func (s *mcpSession) waitDone(d time.Duration) error {
	s.t.Helper()
	select {
	case <-s.done:
		return s.serverErr()
	case <-time.After(d):
		s.t.Fatalf("server did not stop within %v", d)
		return nil
	}
}

func initializeParams(proto string) map[string]any {
	return map[string]any{
		"protocolVersion": proto,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test-client", "version": "1.0"},
	}
}

func (s *mcpSession) handshake() map[string]any {
	s.t.Helper()
	s.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": initializeParams("2025-06-18")})
	resp := s.read()
	if resp["error"] != nil {
		s.t.Fatalf("initialize failed: %v", resp)
	}
	s.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	return resp
}

func errCode(t *testing.T, m map[string]any) float64 {
	t.Helper()
	e, ok := m["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected JSON-RPC error, got %v", m)
	}
	return e["code"].(float64)
}

func errMsg(t *testing.T, m map[string]any) string {
	t.Helper()
	e := m["error"].(map[string]any)
	return e["message"].(string)
}

func toolCall(s *mcpSession, id any, name string, args map[string]any) map[string]any {
	s.t.Helper()
	params := map[string]any{"name": name}
	if args != nil {
		params["arguments"] = args
	}
	s.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": params})
	return s.read()
}

func toolCallText(t *testing.T, resp map[string]any) (map[string]any, bool) {
	t.Helper()
	if resp["error"] != nil {
		t.Fatalf("unexpected JSON-RPC error: %v", resp["error"])
	}
	result := resp["result"].(map[string]any)
	content := result["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content length = %d", len(content))
	}
	item := content[0].(map[string]any)
	if item["type"] != "text" {
		t.Fatalf("content type = %v", item["type"])
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(item["text"].(string)), &payload); err != nil {
		t.Fatalf("tool text is not JSON: %v", err)
	}
	isErr, _ := result["isError"].(bool)
	return payload, isErr
}

func TestMCPHardeningConstants(t *testing.T) {
	if maxFrameBytes != 2<<20 || maxResponseFrameBytes != 2<<20 {
		t.Fatalf("frame caps = %d / %d", maxFrameBytes, maxResponseFrameBytes)
	}
	if maxWriterQueueBytes != 8<<20 {
		t.Fatalf("outbound queue cap = %d", maxWriterQueueBytes)
	}
	if maxIngressQueueBytes != 1<<20 {
		t.Fatalf("ingress queue cap = %d", maxIngressQueueBytes)
	}
	if maxEncodedRequestIDBytes != 1024 {
		t.Fatalf("id wire cap = %d", maxEncodedRequestIDBytes)
	}
	if maxJSONValidationDepth != 64 {
		t.Fatalf("depth limit = %d", maxJSONValidationDepth)
	}
	opts := defaultServeOptions()
	if opts.maxResponseFrame != 2<<20 || opts.maxQueuedBytes != 8<<20 || opts.maxIngressBytes != 1<<20 {
		t.Fatalf("default serve options = %+v", opts)
	}
	if sepe.DefaultMCPLimit != 100 || sepe.MaxMCPToolLimit != 1000 {
		t.Fatalf("tool limits = %d / %d", sepe.DefaultMCPLimit, sepe.MaxMCPToolLimit)
	}
}

func TestMCPStrictThreePhaseHandshake(t *testing.T) {
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)

	// Phase 0: requests before initialize are rejected.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 10, "method": "tools/list"})
	resp := s.read()
	if resp["id"].(float64) != 10 || errCode(t, resp) != -32600 || !strings.Contains(errMsg(t, resp), "not initialized") {
		t.Fatalf("pre-init tools/list = %v", resp)
	}
	// A premature notifications/initialized must not advance the handshake.
	s.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	s.send(map[string]any{"jsonrpc": "2.0", "id": 11, "method": "tools/list"})
	resp = s.read()
	if resp["id"].(float64) != 11 || errCode(t, resp) != -32600 || !strings.Contains(errMsg(t, resp), "not initialized") {
		t.Fatalf("pre-init tools/list after stray initialized = %v", resp)
	}

	// Phase 1: initialize.
	s.send(map[string]any{"jsonrpc": "2.0", "id": "init-1", "method": "initialize", "params": initializeParams("2025-06-18")})
	resp = s.read()
	if resp["id"] != "init-1" {
		t.Fatalf("initialize id = %v", resp["id"])
	}
	result := resp["result"].(map[string]any)
	if result["protocolVersion"] != "2025-06-18" {
		t.Fatalf("protocolVersion = %v", result["protocolVersion"])
	}
	info := result["serverInfo"].(map[string]any)
	if info["name"] != "sepe-cli" || info["version"] != "test-version" {
		t.Fatalf("serverInfo = %v", info)
	}
	caps := result["capabilities"].(map[string]any)
	if tools, ok := caps["tools"].(map[string]any); !ok || tools["listChanged"] != false {
		t.Fatalf("capabilities = %v", caps)
	}
	instructions, _ := result["instructions"].(string)
	if !strings.Contains(instructions, "CC-BY 4.0") || !strings.Contains(instructions, "<5") {
		t.Fatalf("instructions missing license/suppression notes: %q", instructions)
	}

	// Phase 2 is still pending: tools/list and tools/call must be rejected.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 12, "method": "tools/list"})
	resp = s.read()
	if errCode(t, resp) != -32600 || !strings.Contains(errMsg(t, resp), "awaiting notifications/initialized") {
		t.Fatalf("tools/list before initialized = %v", resp)
	}
	callResp := toolCall(s, 13, "sepe_catalog", nil)
	if callResp["error"] == nil || errCode(t, callResp) != -32600 || !strings.Contains(errMsg(t, callResp), "awaiting notifications/initialized") {
		t.Fatalf("tools/call before initialized = %v", callResp)
	}

	// Phase 3: notifications/initialized (no response), then tools work.
	s.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	s.send(map[string]any{"jsonrpc": "2.0", "id": 14, "method": "tools/list"})
	resp = s.read()
	if resp["id"].(float64) != 14 || resp["error"] != nil {
		t.Fatalf("tools/list after initialized = %v", resp)
	}
	tools := resp["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 4 {
		t.Fatalf("tools = %d, want 4", len(tools))
	}
	wantNames := map[string]bool{
		"sepe_paro_municipios":      true,
		"sepe_contratos_municipios": true,
		"sepe_gastos_prestaciones":  true,
		"sepe_catalog":              true,
	}
	for _, rawTool := range tools {
		tool := rawTool.(map[string]any)
		name := tool["name"].(string)
		if !wantNames[name] {
			t.Fatalf("unexpected tool %q", name)
		}
		delete(wantNames, name)
		ann, ok := tool["annotations"].(map[string]any)
		if !ok {
			t.Fatalf("tool %s missing annotations", name)
		}
		for _, key := range []string{"readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint"} {
			if _, present := ann[key]; !present {
				t.Fatalf("tool %s annotation %s missing", name, key)
			}
			if _, isBool := ann[key].(bool); !isBool {
				t.Fatalf("tool %s annotation %s is not boolean", name, key)
			}
		}
		if ann["readOnlyHint"] != true || ann["destructiveHint"] != false || ann["idempotentHint"] != true {
			t.Fatalf("tool %s unsafe annotations: %v", name, ann)
		}
		schema := tool["inputSchema"].(map[string]any)
		if schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Fatalf("tool %s schema = %v", name, schema)
		}
		if _, hasDesc := tool["description"].(string); !hasDesc {
			t.Fatalf("tool %s description missing", name)
		}
	}
	if len(wantNames) != 0 {
		t.Fatalf("missing tools: %v", wantNames)
	}

	// Duplicate initialize rejected.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 15, "method": "initialize", "params": initializeParams("2025-06-18")})
	resp = s.read()
	if errCode(t, resp) != -32600 || !strings.Contains(errMsg(t, resp), "already initialized") {
		t.Fatalf("duplicate initialize = %v", resp)
	}
	// Another notifications/initialized is ignored, and ping/unknown method behave.
	s.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	s.send(map[string]any{"jsonrpc": "2.0", "id": 16, "method": "ping"})
	resp = s.read()
	if resp["id"].(float64) != 16 || resp["error"] != nil {
		t.Fatalf("ping = %v", resp)
	}
	if len(resp["result"].(map[string]any)) != 0 {
		t.Fatalf("ping result = %v", resp["result"])
	}
	s.send(map[string]any{"jsonrpc": "2.0", "id": 17, "method": "does/not/exist"})
	resp = s.read()
	if errCode(t, resp) != -32601 {
		t.Fatalf("unknown method = %v", resp)
	}

	s.closeInput()
	if err := s.waitDone(3 * time.Second); err != nil {
		t.Fatalf("clean shutdown error: %v", err)
	}
	if fx.hits.Load() != 0 {
		t.Fatalf("handshake issued HTTP requests: %d", fx.hits.Load())
	}
}

func TestMCPProtocolVersionNegotiation(t *testing.T) {
	fx := newMCPFixture(t)
	for _, tc := range []struct{ requested, want string }{
		{"2024-11-05", "2024-11-05"},
		{"2025-03-26", "2025-03-26"},
		{"2025-06-18", "2025-06-18"},
		{"1999-01-01", "2025-06-18"},
	} {
		s := startSession(t, fx.client)
		s.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": initializeParams(tc.requested)})
		resp := s.read()
		if resp["error"] != nil {
			t.Fatalf("%s: initialize error %v", tc.requested, resp)
		}
		got := resp["result"].(map[string]any)["protocolVersion"]
		if got != tc.want {
			t.Fatalf("requested %s negotiated %v, want %s", tc.requested, got, tc.want)
		}
		s.closeInput()
		if err := s.waitDone(2 * time.Second); err != nil {
			t.Fatalf("shutdown error: %v", err)
		}
	}
}

func TestMCPInitializeParamValidation(t *testing.T) {
	fx := newMCPFixture(t)
	cases := []struct {
		name   string
		params map[string]any
		msg    string
	}{
		{"missing protocolVersion", map[string]any{"capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "x", "version": "1"}}, "missing protocolVersion"},
		{"unexpected field", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "extra": true}, "unexpected field"},
		{"capabilities not object", map[string]any{"protocolVersion": "2025-06-18", "capabilities": []any{}}, "capabilities must be a JSON object"},
		{"clientInfo.name wrong type", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": 5}}, "clientInfo.name must be a string"},
		{"missing capabilities", map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": "x", "version": "1"}}, "missing capabilities"},
		{"missing clientInfo", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}}, "missing clientInfo"},
		{"clientInfo without version", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "x"}}, "clientInfo.version must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startSession(t, fx.client)
			s.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": tc.params})
			resp := s.read()
			if errCode(t, resp) != -32602 || !strings.Contains(errMsg(t, resp), tc.msg) {
				t.Fatalf("resp = %v", resp)
			}
			// Failed initialize does not advance the handshake.
			s.send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "initialize", "params": initializeParams("2025-06-18")})
			resp = s.read()
			if resp["error"] != nil {
				t.Fatalf("retry initialize failed: %v", resp)
			}
			s.closeInput()
			_ = s.waitDone(2 * time.Second)
		})
	}
}

func TestMCPInvalidFramesRejected(t *testing.T) {
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()

	deep := func(depth int) string {
		return `{"jsonrpc":"2.0","id":900,"method":"ping","params":` + strings.Repeat("[", depth) + strings.Repeat("]", depth) + `}`
	}
	cases := []struct {
		name     string
		raw      []byte
		wantCode float64
		wantMsg  string
	}{
		{"invalid utf8", []byte{0xff, 0xfe, '{', '}'}, -32700, "invalid UTF-8"},
		{"malformed json", []byte(`{"jsonrpc":`), -32700, "malformed JSON"},
		{"unpaired high surrogate", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"\ud800"}}`), -32700, "unpaired UTF-16 surrogate"},
		{"unpaired low surrogate", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"\udc00"}}`), -32700, "unpaired UTF-16 surrogate"},
		{"batch array rejected", []byte(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`), -32600, "expected JSON object"},
		{"duplicate top-level key", []byte(`{"jsonrpc":"2.0","id":1,"id":2,"method":"ping"}`), -32600, "duplicate key"},
		{"duplicate nested key", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"a":1,"a":2}}`), -32600, "duplicate key"},
		{"depth 65 rejected", []byte(deep(64)), -32600, "nesting depth"},
		{"hybrid result envelope", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping","result":{}}`), -32600, "hybrid"},
		{"hybrid error envelope", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping","error":{}}`), -32600, "hybrid"},
		{"unexpected top-level field", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping","extra":1}`), -32600, "unexpected top-level field"},
		{"wrong jsonrpc version", []byte(`{"jsonrpc":"1.0","id":1,"method":"ping"}`), -32600, "jsonrpc must be"},
		{"missing method", []byte(`{"jsonrpc":"2.0","id":1}`), -32600, "method must be"},
		{"empty method", []byte(`{"jsonrpc":"2.0","id":1,"method":"  "}`), -32600, "method must be"},
		{"explicit null id", []byte(`{"jsonrpc":"2.0","id":null,"method":"ping"}`), -32600, "id must be a valid"},
		{"fractional id", []byte(`{"jsonrpc":"2.0","id":1.5,"method":"ping"}`), -32600, "id must be a valid"},
		{"boolean id", []byte(`{"jsonrpc":"2.0","id":true,"method":"ping"}`), -32600, "id must be a valid"},
		{"object id", []byte(`{"jsonrpc":"2.0","id":{"a":1},"method":"ping"}`), -32600, "id must be a valid"},
		{"oversized number token", []byte(`{"jsonrpc":"2.0","id":` + strings.Repeat("9", maxJSONNumberBytes+1) + `,"method":"ping"}`), -32600, "number token exceeds"},
		{"oversized key length", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"` + strings.Repeat("k", maxJSONKeyBytes+1) + `":1}}`), -32600, "key exceeds length"},
		{"id exceeds wire limit", []byte(`{"jsonrpc":"2.0","id":"` + strings.Repeat("i", 1100) + `","method":"ping"}`), -32600, "wire limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s.sendRaw(tc.raw)
			resp := s.read()
			if resp["id"] != nil {
				t.Fatalf("error response id = %v, want null", resp["id"])
			}
			if errCode(t, resp) != tc.wantCode || !strings.Contains(errMsg(t, resp), tc.wantMsg) {
				t.Fatalf("resp = %v, want code %v msg %q", resp, tc.wantCode, tc.wantMsg)
			}
		})
	}

	// Depth 64 is allowed by the depth check (it only fails later as invalid ping params).
	s.sendRaw([]byte(deep(63)))
	resp := s.read()
	if code := errCode(t, resp); code != -32602 {
		t.Fatalf("depth 64 code = %v, want -32602 from ping params validation", code)
	}

	// The server still serves valid requests after all rejected frames.
	s.send(map[string]any{"jsonrpc": "2.0", "id": "still-alive", "method": "ping"})
	resp = s.read()
	if resp["id"] != "still-alive" || resp["error"] != nil {
		t.Fatalf("ping after invalid frames = %v", resp)
	}
	s.closeInput()
	if err := s.waitDone(3 * time.Second); err != nil {
		t.Fatalf("shutdown error: %v", err)
	}
}

func TestMCPInboundFrameCap(t *testing.T) {
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()

	// Exactly 2 MiB payload (excluding newline) is accepted and reaches validation.
	const padding = maxFrameBytes
	prefix := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"`
	suffix := `"}}`
	exact := make([]byte, 0, maxFrameBytes)
	exact = append(exact, prefix...)
	exact = append(exact, bytes.Repeat([]byte("a"), padding-len(prefix)-len(suffix))...)
	exact = append(exact, suffix...)
	if len(exact) != maxFrameBytes {
		t.Fatalf("exact frame = %d", len(exact))
	}
	s.sendRaw(exact)
	resp := s.read()
	if errCode(t, resp) != -32602 {
		t.Fatalf("2 MiB frame should be accepted then rejected as invalid ping params, got %v", resp)
	}

	// One byte over the cap is rejected with a framed error response.
	over := make([]byte, 0, maxFrameBytes+1)
	over = append(over, prefix...)
	over = append(over, bytes.Repeat([]byte("a"), maxFrameBytes+1-len(prefix)-len(suffix))...)
	over = append(over, suffix...)
	s.sendRaw(over)
	resp = s.read()
	if errCode(t, resp) != -32600 || !strings.Contains(errMsg(t, resp), "frame exceeds") {
		t.Fatalf("oversized frame response = %v", resp)
	}
	s.send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "ping"})
	resp = s.read()
	if resp["id"].(float64) != 2 || resp["error"] != nil {
		t.Fatalf("ping after oversized frame = %v", resp)
	}
	s.closeInput()
	_ = s.waitDone(3 * time.Second)
}

func TestMCPToolCallsAndHonesty(t *testing.T) {
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()

	// Paro: suppression honesty, source attribution, structured content parity.
	resp := toolCall(s, 20, "sepe_paro_municipios", map[string]any{"year": 2026, "municipio": "Abla", "mes": "202601"})
	payload, isErr := toolCallText(t, resp)
	if isErr {
		t.Fatalf("paro tool returned isError: %v", payload)
	}
	result := resp["result"].(map[string]any)
	if _, present := result["structuredContent"]; present {
		t.Fatalf("unexpected structuredContent (payload is delivered as JSON text only): %v", result)
	}
	if payload["dataset"] != "paro_por_municipios" || payload["returned_rows"].(float64) != 1 {
		t.Fatalf("paro payload = %v", payload)
	}
	rows := payload["rows"].([]any)
	row := rows[0].(map[string]any)
	if row["municipality"] != "Abla" || row["province"] != "Almería" {
		t.Fatalf("paro row = %v", row)
	}
	industry := row["sector_industry"].(map[string]any)
	if industry["suppressed_lt5"] != true || industry["value"] != nil {
		t.Fatalf("suppressed cell = %v", industry)
	}
	supp := payload["suppression"].(map[string]any)
	if supp["marker"] != "<5" || supp["aggregate_totals_exact"] != false {
		t.Fatalf("suppression = %v", supp)
	}
	src := payload["source"].(map[string]any)
	if src["attribution"] != "Servicio Público de Empleo Estatal - SEPE" || src["license"] != "CC-BY 4.0" {
		t.Fatalf("source = %v", src)
	}

	// Contratos by province.
	resp = toolCall(s, 21, "sepe_contratos_municipios", map[string]any{"year": 2026, "provincia": "almeria"})
	payload, isErr = toolCallText(t, resp)
	if isErr || payload["dataset"] != "contratos_por_municipios" || payload["returned_rows"].(float64) != 1 {
		t.Fatalf("contratos payload = %v isErr=%v", payload, isErr)
	}
	if payload["rows"].([]any)[0].(map[string]any)["total_contracts"].(map[string]any)["value"].(float64) != 42 {
		t.Fatalf("contratos row = %v", payload["rows"])
	}

	// Gastos preserves comma decimals and TOTAL rows.
	resp = toolCall(s, 22, "sepe_gastos_prestaciones", map[string]any{"year": 2026})
	payload, isErr = toolCallText(t, resp)
	if isErr || payload["returned_rows"].(float64) != 2 {
		t.Fatalf("gastos payload = %v", payload)
	}
	gRows := payload["rows"].([]any)
	total := gRows[1].(map[string]any)
	if total["is_total"] != true || total["total_benefit_expenditure"].(map[string]any)["raw"] != "82866,05" {
		t.Fatalf("gastos TOTAL row = %v", total)
	}

	hitsBeforeCatalog := fx.hits.Load()
	resp = toolCall(s, 23, "sepe_catalog", nil)
	payload, isErr = toolCallText(t, resp)
	if isErr {
		t.Fatalf("catalog returned isError: %v", payload)
	}
	if payload["license"].(map[string]any)["name"] != "CC-BY 4.0" {
		t.Fatalf("catalog license = %v", payload["license"])
	}
	if len(payload["datasets"].([]any)) != 3 {
		t.Fatalf("catalog datasets = %v", payload["datasets"])
	}
	if fx.hits.Load() != hitsBeforeCatalog {
		t.Fatalf("catalog tool performed network I/O")
	}

	s.closeInput()
	if err := s.waitDone(3 * time.Second); err != nil {
		t.Fatalf("shutdown error: %v", err)
	}
}

func TestMCPToolValidationErrorsBeforeIO(t *testing.T) {
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()

	cases := []struct {
		name     string
		tool     string
		args     map[string]any
		wantCode string
		wantMsg  string
	}{
		{"unexpected argument", "sepe_paro_municipios", map[string]any{"year": 2026, "bogus": true}, "validation_error", "unexpected argument"},
		{"municipio on gastos", "sepe_gastos_prestaciones", map[string]any{"municipio": "Abla"}, "validation_error", "unexpected argument"},
		{"catalog rejects arguments", "sepe_catalog", map[string]any{"x": 1}, "validation_error", "unexpected argument"},
		{"year below first", "sepe_paro_municipios", map[string]any{"year": 2005}, "validation_error", "between"},
		{"gastos year below first", "sepe_gastos_prestaciones", map[string]any{"year": 2009}, "validation_error", "between"},
		{"year above bound", "sepe_paro_municipios", map[string]any{"year": 2101}, "validation_error", "between"},
		{"year not yet available", "sepe_paro_municipios", map[string]any{"year": 2027}, "validation_error", "latest allowed year"},
		{"year wrong type", "sepe_paro_municipios", map[string]any{"year": "2026"}, "validation_error", "exact integer"},
		{"year float", "sepe_paro_municipios", map[string]any{"year": 2026.5}, "validation_error", "exact integer"},
		{"municipio wrong type", "sepe_paro_municipios", map[string]any{"municipio": 4001}, "validation_error", "must be a string"},
		{"empty folding municipio", "sepe_paro_municipios", map[string]any{"municipio": "---"}, "validation_error", "letter or digit"},
		{"empty string filter", "sepe_paro_municipios", map[string]any{"provincia": ""}, "validation_error", "must not be empty"},
		{"control rune filter", "sepe_paro_municipios", map[string]any{"ccaa": "Andaluc\u202eia"}, "validation_error", "control or formatting"},
		{"invalid mes", "sepe_paro_municipios", map[string]any{"mes": "foo"}, "validation_error", "Spanish month name"},
		{"limit zero", "sepe_paro_municipios", map[string]any{"limit": 0}, "validation_error", "between 1 and 1000"},
		{"limit too large", "sepe_paro_municipios", map[string]any{"limit": 1001}, "validation_error", "between 1 and 1000"},
		{"offset negative", "sepe_paro_municipios", map[string]any{"offset": -1}, "validation_error", "between 0"},
		{"offset too large", "sepe_paro_municipios", map[string]any{"offset": 1_000_001}, "validation_error", "between 0"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := toolCall(s, 100+i, tc.tool, tc.args)
			payload, isErr := toolCallText(t, resp)
			if !isErr {
				t.Fatalf("expected isError=true, got %v", payload)
			}
			errObj := payload["error"].(map[string]any)
			if errObj["code"] != tc.wantCode || !strings.Contains(errObj["message"].(string), tc.wantMsg) {
				t.Fatalf("error = %v, want %s containing %q", errObj, tc.wantCode, tc.wantMsg)
			}
		})
	}

	// Argument shape problems are JSON-RPC invalid params errors.
	shapeCases := []struct {
		name   string
		params map[string]any
		msg    string
	}{
		{"arguments not object", map[string]any{"name": "sepe_catalog", "arguments": []any{1}}, "arguments must be a JSON object"},
		{"missing name", map[string]any{"arguments": map[string]any{}}, "missing name"},
		{"unexpected params field", map[string]any{"name": "sepe_catalog", "extra": 1}, "unexpected field"},
	}
	for i, tc := range shapeCases {
		t.Run(tc.name, func(t *testing.T) {
			s.send(map[string]any{"jsonrpc": "2.0", "id": 200 + i, "method": "tools/call", "params": tc.params})
			resp := s.read()
			if errCode(t, resp) != -32602 || !strings.Contains(errMsg(t, resp), tc.msg) {
				t.Fatalf("resp = %v", resp)
			}
		})
	}
	// Duplicate keys inside arguments are rejected by whole-frame validation.
	s.sendRaw([]byte(`{"jsonrpc":"2.0","id":250,"method":"tools/call","params":{"name":"sepe_paro_municipios","arguments":{"year":2026,"year":2025}}}`))
	resp := s.read()
	if errCode(t, resp) != -32600 || !strings.Contains(errMsg(t, resp), "duplicate key") {
		t.Fatalf("duplicate argument key = %v", resp)
	}

	// Unknown tool is an invalid-params error, not a tool result.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 251, "method": "tools/call", "params": map[string]any{"name": "sepe_nope"}})
	resp = s.read()
	if errCode(t, resp) != -32602 || !strings.Contains(errMsg(t, resp), "unknown tool") {
		t.Fatalf("unknown tool = %v", resp)
	}
	// Missing params entirely.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 252, "method": "tools/call"})
	resp = s.read()
	if errCode(t, resp) != -32602 || !strings.Contains(errMsg(t, resp), "missing params") {
		t.Fatalf("missing params = %v", resp)
	}

	if fx.hits.Load() != 0 {
		t.Fatalf("validation errors issued %d HTTP requests, want 0", fx.hits.Load())
	}
	s.closeInput()
	_ = s.waitDone(3 * time.Second)
}

func TestMCPToolRuntimeErrors(t *testing.T) {
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()

	resp := toolCall(s, 1, "sepe_paro_municipios", map[string]any{"year": 2025})
	payload, isErr := toolCallText(t, resp)
	if !isErr {
		t.Fatalf("expected error result, got %v", payload)
	}
	errObj := payload["error"].(map[string]any)
	if errObj["code"] != "not_found" || errObj["status_code"].(float64) != 404 {
		t.Fatalf("not found error = %v", errObj)
	}

	resp = toolCall(s, 2, "sepe_paro_municipios", map[string]any{"year": 2024})
	payload, isErr = toolCallText(t, resp)
	if !isErr {
		t.Fatalf("expected format error result, got %v", payload)
	}
	if payload["error"].(map[string]any)["code"] != "data_format_error" {
		t.Fatalf("format error = %v", payload)
	}
	s.closeInput()
	_ = s.waitDone(3 * time.Second)
}

func TestMCPActiveIDCollisionAndRelease(t *testing.T) {
	// Gate the HTTP fetch so the first tool call stays in flight deterministically.
	routes := mcpRoutes()
	gate := make(chan struct{})
	var gateOnce sync.Once
	release := func() { gateOnce.Do(func() { close(gate) }) }
	started := make(chan struct{}, 1)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-gate
		if body, ok := routes[r.URL.Path]; ok {
			_, _ = w.Write(body)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	defer release()
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	client := sepe.NewClient(sepe.WithBaseURL(srv.URL), sepe.WithRetryDelay(0), sepe.WithNowFunc(func() time.Time { return fixedNow }))
	s := startSession(t, client)
	s.handshake()
	// Drain the initialize response already read; now start the slow call.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 77, "method": "tools/call", "params": map[string]any{
		"name": "sepe_paro_municipios", "arguments": map[string]any{"year": 2026},
	}})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatalf("slow tool call never reached the upstream server")
	}

	// Duplicate numeric id collides while the first call is active.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 77, "method": "ping"})
	resp := s.read()
	if resp["id"] != nil || errCode(t, resp) != -32600 || !strings.Contains(errMsg(t, resp), "duplicate in-flight request id") {
		t.Fatalf("duplicate id response = %v", resp)
	}
	// A string id "77" is distinct from numeric 77 and must be served.
	s.send(map[string]any{"jsonrpc": "2.0", "id": "77", "method": "ping"})
	resp = s.read()
	if resp["id"] != "77" || resp["error"] != nil {
		t.Fatalf("string id 77 = %v", resp)
	}
	// Release the slow call and receive its response.
	release()
	resp = s.read()
	if resp["id"].(float64) != 77 || resp["error"] != nil {
		t.Fatalf("slow call response = %v", resp)
	}
	// The writer releases the reservation immediately after stdout.Write returns.
	time.Sleep(50 * time.Millisecond)

	// After the response was written, the id becomes reusable.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 77, "method": "ping"})
	resp = s.read()
	if resp["id"].(float64) != 77 || resp["error"] != nil {
		t.Fatalf("reused id after completion = %v", resp)
	}
	s.closeInput()
	_ = s.waitDone(3 * time.Second)
}

func TestMCPIDReservedUntilStdoutWriteCompletes(t *testing.T) {
	fx := newMCPFixture(t)
	inR, inW := io.Pipe()
	defer inW.Close()

	w := newBlockingWriter()
	done := make(chan error, 1)
	go func() {
		done <- serveStdio(context.Background(), fx.client, "test-version", inR, w, defaultServeOptions())
	}()
	write := func(v any) {
		b, _ := json.Marshal(v)
		if _, err := inW.Write(append(b, '\n')); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	readWrite := func() []byte {
		select {
		case b := <-w.writes:
			return b
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for stdout write")
			return nil
		}
	}

	// Handshake: release the initialize response write.
	write(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": initializeParams("2025-06-18")})
	initFrame := readWrite()
	if !bytes.Contains(initFrame, []byte(`"serverInfo"`)) {
		t.Fatalf("initialize frame = %s", initFrame)
	}
	w.releaseOne(t)
	write(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})

	// Send ping id 5; the writer blocks inside stdout.Write so the response is not complete.
	write(map[string]any{"jsonrpc": "2.0", "id": 5, "method": "ping"})
	first := readWrite()
	if !bytes.Contains(first, []byte(`"id":5`)) {
		t.Fatalf("first blocked write = %s", first)
	}
	// While stdout.Write for id 5 is still blocked, id 5 is still reserved.
	write(map[string]any{"jsonrpc": "2.0", "id": 5, "method": "ping"})
	time.Sleep(50 * time.Millisecond)
	w.releaseOne(t)

	// The duplicate-id error frame is written next with id null.
	second := readWrite()
	if !bytes.Contains(second, []byte(`"id":null`)) || !bytes.Contains(second, []byte("duplicate in-flight request id")) {
		t.Fatalf("duplicate frame = %s", second)
	}
	w.releaseOne(t)

	// After the first stdout.Write completed, id 5 is free again.
	write(map[string]any{"jsonrpc": "2.0", "id": 5, "method": "ping"})
	third := readWrite()
	if !bytes.Contains(third, []byte(`"id":5`)) || bytes.Contains(third, []byte(`"error"`)) {
		t.Fatalf("reused id frame = %s", third)
	}
	w.releaseOne(t)
	// Clean shutdown: input EOF with no pending work.
	_ = inW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("server error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("server did not stop")
	}
}

type blockingWriter struct {
	gate   chan struct{}
	writes chan []byte
}

func newBlockingWriter() *blockingWriter {
	return &blockingWriter{gate: make(chan struct{}, 1), writes: make(chan []byte, 16)}
}

func (b *blockingWriter) Write(p []byte) (int, error) {
	copied := append([]byte(nil), p...)
	b.writes <- copied
	<-b.gate
	return len(p), nil
}

func (b *blockingWriter) releaseOne(t *testing.T) {
	t.Helper()
	select {
	case b.gate <- struct{}{}:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out releasing writer")
	}
}

func TestMCPEscapeWireC1AndBiDi(t *testing.T) {
	// Unit-level escape buffer behavior.
	eb := &boundedEscapeBuffer{limit: 100}
	if _, err := eb.Write([]byte("ok\u0085\u202e\x7f")); err != nil {
		t.Fatalf("escape write error: %v", err)
	}
	got := eb.buf.String()
	want := "ok\\u0085\\u202e\\u007f"
	if got != want {
		t.Fatalf("escaped = %q, want %q", got, want)
	}
	for _, r := range got {
		if r > 0x7e {
			t.Fatalf("escaped output contains non-ASCII rune %U", r)
		}
	}
	tiny := &boundedEscapeBuffer{limit: 3}
	if _, err := tiny.Write([]byte("abcd")); err == nil {
		t.Fatalf("expected frame-too-large error")
	}
	if _, err := tiny.Write([]byte("\u202e\u202e\u202e")); err == nil {
		t.Fatalf("escape expansion must respect the cap")
	}

	// Wire-level: a request id containing literal C1/BiDi runes is re-escaped on output.
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()
	id := "a\u0085b\u202ec"
	s.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": "ping"})
	select {
	case raw := <-s.lines:
		if !utf8.Valid(raw) {
			t.Fatalf("wire frame invalid UTF-8")
		}
		if bytes.ContainsRune(raw, '\u0085') || bytes.ContainsRune(raw, '\u202e') {
			t.Fatalf("raw frame contains unescaped C1/BiDi: %q", string(raw))
		}
		if !bytes.Contains(raw, []byte(`\u0085`)) || !bytes.Contains(raw, []byte(`\u202e`)) {
			t.Fatalf("frame missing escaped C1/BiDi: %s", string(raw))
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timeout")
	}
	s.closeInput()
	_ = s.waitDone(3 * time.Second)
}

func TestMCPOutboundFrameCapFallbackAndNewlineExclusion(t *testing.T) {
	fx := newMCPFixture(t)
	opts := defaultServeOptions()
	opts.maxResponseFrame = 1600
	s := startSessionWithClient(t, fx.client, opts)
	s.handshake()

	resp := toolCall(s, 1, "sepe_paro_municipios", map[string]any{"year": 2026})
	payload, isErr := toolCallText(t, resp)
	if !isErr {
		t.Fatalf("oversized tool payload should degrade to isError, got %v", payload)
	}
	if payload["error"].(map[string]any)["code"] != "response_too_large" {
		t.Fatalf("fallback payload = %v", payload)
	}
	// Every observed line was within the configured payload cap (newline excluded).
	s.closeInput()
	_ = s.waitDone(3 * time.Second)
	for {
		select {
		case b := <-s.lines:
			if len(b) > opts.maxResponseFrame {
				t.Fatalf("frame length %d exceeds cap %d", len(b), opts.maxResponseFrame)
			}
			continue
		default:
		}
		break
	}
}

func TestMCPIngressQueueHandoffAndNoBypass(t *testing.T) {
	// Unit: queued bytes never exceed maxBytes and oversized events use direct handoff.
	// Each event accounts len(line)+64 overhead; 30-byte lines account 94 bytes each,
	// so a 160-byte budget admits one queued event and makes the second wait.
	q := newIngressQueue(160)
	ctx := context.Background()
	if !q.push(ctx, readEvent{line: bytes.Repeat([]byte("a"), 30)}) {
		t.Fatalf("first push failed")
	}
	// Second push of the same size must wait until the first event is popped.
	pushed := make(chan bool, 1)
	go func() {
		pushed <- q.push(ctx, readEvent{line: bytes.Repeat([]byte("b"), 30)})
	}()
	select {
	case <-pushed:
		t.Fatalf("push bypassed the byte budget while queue was non-empty")
	case <-time.After(80 * time.Millisecond):
	}
	q.mu.Lock()
	if q.queuedBytes > 160 {
		q.mu.Unlock()
		t.Fatalf("queuedBytes = %d exceeds budget", q.queuedBytes)
	}
	q.mu.Unlock()
	ev, ok, canceled := q.pop(ctx)
	if !ok || canceled || len(ev.line) != 30 {
		t.Fatalf("pop = %+v ok=%v canceled=%v", ev, ok, canceled)
	}
	select {
	case okPush := <-pushed:
		if !okPush {
			t.Fatalf("second push failed")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("second push did not complete after space freed")
	}
	if ev2, ok2, _ := q.pop(ctx); !ok2 || len(ev2.line) != 30 {
		t.Fatalf("second pop = %+v ok=%v", ev2, ok2)
	}

	// Oversized event (> maxBytes) waits for an empty queue and hands off directly.
	directDone := make(chan readEvent, 1)
	go func() {
		ev, ok, _ := q.pop(ctx)
		if ok {
			directDone <- ev
		}
	}()
	big := readEvent{line: bytes.Repeat([]byte("z"), 200)}
	go func() { q.push(ctx, big) }()
	select {
	case ev := <-directDone:
		if len(ev.line) != 200 {
			t.Fatalf("direct handoff length = %d", len(ev.line))
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("direct handoff timed out")
	}
	q.closeWriter()

	// Integration: a valid ~1.2 MiB frame (above the 1 MiB ingress budget, below 2 MiB cap)
	// is still served through the direct handoff path.
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()
	bigArg := strings.Repeat("a", (1<<20)+200_000)
	frame := `{"jsonrpc":"2.0","id":31,"method":"tools/call","params":{"name":"sepe_catalog","arguments":{"bogus":"` + bigArg + `"}}}`
	s.sendRaw([]byte(frame))
	resp := s.read()
	payload, isErr := toolCallText(t, resp)
	if !isErr || payload["error"].(map[string]any)["code"] != "validation_error" {
		t.Fatalf("large frame response = %v", payload)
	}
	s.closeInput()
	_ = s.waitDone(3 * time.Second)
}

func TestMCPEOFWithNoPendingReturnsCleanly(t *testing.T) {
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()
	s.closeInput()
	if err := s.waitDone(3 * time.Second); err != nil {
		t.Fatalf("clean EOF shutdown error: %v", err)
	}
}

func TestMCPEOFDrainTimeoutAndLateCompletionNoPanic(t *testing.T) {
	block := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(block) }) }
	defer release()
	started := make(chan struct{}, 1)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-block
		_, _ = w.Write(mcpCSV(mcpParoBanner, mcpParoHeader,
			"202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;04001;Abla;65;0;10;24;0;10;21;10;<5;5;45;<5"))
	}))
	defer srv.Close()
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	client := sepe.NewClient(sepe.WithBaseURL(srv.URL), sepe.WithRetryDelay(0), sepe.WithNowFunc(func() time.Time { return fixedNow }))
	opts := defaultServeOptions()
	opts.eofDrainTimeout = 120 * time.Millisecond
	opts.writeShutdownTimeout = 60 * time.Millisecond
	s := startSessionWithClient(t, client, opts)
	s.handshake()
	s.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": "sepe_paro_municipios", "arguments": map[string]any{"year": 2026},
	}})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatalf("tool call never started")
	}
	s.closeInput()
	err := s.waitDone(3 * time.Second)
	if err == nil || !strings.Contains(err.Error(), "EOF drain timed out") {
		t.Fatalf("EOF drain error = %v, want bounded drain timeout error", err)
	}
	// No tool response may be delivered after the bounded drain expired.
	select {
	case b := <-s.lines:
		t.Fatalf("unexpected frame after drain timeout: %s", string(b))
	case <-time.After(200 * time.Millisecond):
	}
	// Late completion of the abandoned worker must not panic.
	release()
	time.Sleep(150 * time.Millisecond)
}

func TestMCPFastEOFDrainDeliversResponse(t *testing.T) {
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()
	s.send(map[string]any{"jsonrpc": "2.0", "id": 9, "method": "tools/call", "params": map[string]any{
		"name": "sepe_catalog",
	}})
	s.closeInput()
	resp := s.read()
	if resp["id"].(float64) != 9 || resp["error"] != nil {
		t.Fatalf("response = %v", resp)
	}
	if err := s.waitDone(3 * time.Second); err != nil {
		t.Fatalf("fast EOF drain error: %v", err)
	}
}

func TestMCPNotificationsCancelled(t *testing.T) {
	routes := mcpRoutes()
	block := make(chan struct{})
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-block
		_, _ = w.Write(routes[r.URL.Path])
	}))
	defer srv.Close()
	var blockOnce sync.Once
	releaseBlock := func() { blockOnce.Do(func() { close(block) }) }
	defer releaseBlock()
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	client := sepe.NewClient(sepe.WithBaseURL(srv.URL), sepe.WithRetryDelay(0), sepe.WithNowFunc(func() time.Time { return fixedNow }))
	s := startSession(t, client)
	s.handshake()
	s.send(map[string]any{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": map[string]any{
		"name": "sepe_paro_municipios", "arguments": map[string]any{"year": 2026},
	}})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatalf("tool call never started")
	}
	s.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": 5, "reason": "test"}})
	time.Sleep(150 * time.Millisecond)
	releaseBlock()
	// The canceled request must not produce a response; a subsequent ping must.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 6, "method": "ping"})
	resp := s.read()
	if resp["id"].(float64) != 6 {
		t.Fatalf("expected ping response id 6 (canceled call must stay silent), got %v", resp)
	}
	// The canceled id must be released so it can be reused.
	s.send(map[string]any{"jsonrpc": "2.0", "id": 5, "method": "ping"})
	resp = s.read()
	if resp["id"].(float64) != 5 || resp["error"] != nil {
		t.Fatalf("id 5 reuse = %v", resp)
	}
	s.closeInput()
	_ = s.waitDone(3 * time.Second)
}

func TestMCPToolCallNotificationIgnored(t *testing.T) {
	fx := newMCPFixture(t)
	s := startSession(t, fx.client)
	s.handshake()
	// notifications/cancelled with unknown id is ignored; unknown notification is ignored.
	s.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": map[string]any{"requestId": 999}})
	s.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/other"})
	s.send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"})
	resp := s.read()
	if resp["id"].(float64) != 1 {
		t.Fatalf("notification produced a response: %v", resp)
	}
	s.closeInput()
	_ = s.waitDone(3 * time.Second)
}

func TestMCPMaxToolLimitWorstCaseFitsUnderFrameCap(t *testing.T) {
	// Build a dataset where every count cell in 1000 rows is suppressed: the largest
	// realistic response for the maximum tool limit (1000) must still fit under 2 MiB.
	var rows []string
	allMasked := strings.TrimSuffix(strings.Repeat("<5;", 12), ";")
	for i := 1; i <= 1000; i++ {
		rows = append(rows, fmt.Sprintf("202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;%05d;Abl\xedta%05d;%s", i, i, allMasked))
	}
	payload := mcpCSV(mcpParoBanner, mcpParoHeader, rows...)
	routes := map[string][]byte{
		sepe.DatasetPathPrefix + "Paro_por_municipios_2026_csv.csv": payload,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := routes[r.URL.Path]; ok {
			_, _ = w.Write(body)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	client := sepe.NewClient(sepe.WithBaseURL(srv.URL), sepe.WithRetryDelay(0), sepe.WithNowFunc(func() time.Time { return fixedNow }))
	s := startSession(t, client)
	s.handshake()

	resp := toolCall(s, 1, "sepe_paro_municipios", map[string]any{"year": 2026, "limit": 1000})
	payloadMap, isErr := toolCallText(t, resp)
	if isErr {
		t.Fatalf("max limit response degraded to error: %v", payloadMap)
	}
	if payloadMap["returned_rows"].(float64) != 1000 {
		t.Fatalf("returned_rows = %v", payloadMap["returned_rows"])
	}
	if payloadMap["suppressed_cells"].(float64) != 12000 {
		t.Fatalf("suppressed_cells = %v, want 12000", payloadMap["suppressed_cells"])
	}
	s.closeInput()
	if err := s.waitDone(5 * time.Second); err != nil {
		t.Fatalf("shutdown error: %v", err)
	}
}

func TestMCPMarshalBoundedExcludesNewline(t *testing.T) {
	resp := rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("1"), Error: &rpcError{Code: -32000, Message: strings.Repeat("m", 100)}}
	encode := func(limit int) ([]byte, error) {
		eb := &boundedEscapeBuffer{limit: limit}
		enc := json.NewEncoder(eb)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(resp); err != nil {
			return nil, err
		}
		return bytes.TrimSuffix(eb.buf.Bytes(), []byte("\n")), nil
	}
	payload, err := encode(1 << 20)
	if err != nil {
		t.Fatalf("baseline encode: %v", err)
	}
	limit := len(payload)

	// Encoding with limit = payload length fails because the encoder appends '\n'.
	if _, err := encode(limit); !errors.Is(err, errFrameTooLarge) {
		t.Fatalf("limit without newline allowance error = %v, want errFrameTooLarge", err)
	}
	// Encoding with limit = payload + 1 (the server's +1 newline allowance) succeeds and
	// trims back to exactly the payload cap.
	got, err := encode(limit + 1)
	if err != nil {
		t.Fatalf("encode at exact payload cap failed: %v", err)
	}
	if len(got) != limit {
		t.Fatalf("trimmed payload = %d, want %d", len(got), limit)
	}
}

func TestMCPPlaceFiltersOnEveryTool(t *testing.T) {
	f := newMCPFixture(t)
	s := startSession(t, f.client)
	s.handshake()
	id := 100
	for _, tool := range []string{"sepe_paro_municipios", "sepe_contratos_municipios", "sepe_gastos_prestaciones"} {
		for _, key := range []string{"provincia", "ccaa"} {
			id++
			payload, isErr := toolCallText(t, toolCall(s, id, tool, map[string]any{"year": 2026, key: "Narnia", "mes": "12"}))
			body, _ := payload["error"].(map[string]any)
			msg, _ := body["message"].(string)
			if !isErr || body["code"] != "validation_error" || !strings.Contains(msg, "unknown "+key) {
				t.Fatalf("%s %s: isError = %v, payload = %v", tool, key, isErr, payload)
			}
		}
		id++
		payload, isErr := toolCallText(t, toolCall(s, id, tool, map[string]any{"year": 2026, "ccaa": "Andalusia"}))
		if matched, _ := payload["matched_rows"].(float64); isErr || matched < 1 {
			t.Fatalf("%s alias: isError = %v, payload = %v", tool, isErr, payload)
		}
		if _, ok := payload["fetched_at"].(string); !ok {
			t.Fatalf("%s: fetched_at missing: %v", tool, payload)
		}
	}
	payload, isErr := toolCallText(t, toolCall(s, 200, "sepe_paro_municipios", map[string]any{"year": 2026, "municipio": "Rivendel"}))
	if warnings := fmt.Sprint(payload["warnings"]); isErr || !strings.Contains(warnings, "Unknown municipio") {
		t.Fatalf("unknown municipality: isError = %v, payload = %v", isErr, payload)
	}
}
