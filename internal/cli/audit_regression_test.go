package cli

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/AbrahamCete/sepe-cli/internal/sepe"
)

func manyParoRows(n int) []byte {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf("202601;Enero de 2026;1;Andaluc\xeda;4;Almer\xeda;%05d;Abla;65;0;10;24;0;10;21;10;<5;5;45;<5", i+1)
	}
	return cliCSV(cliParoBanner, cliParoHeader, rows...)
}

// maxWriteRecorder records the largest single write it receives.
type maxWriteRecorder struct {
	bytes.Buffer
	max int
}

func (r *maxWriteRecorder) Write(p []byte) (int, error) {
	r.max = max(r.max, len(p))
	return r.Buffer.Write(p)
}

func TestYearZeroIsRejected(t *testing.T) {
	h := newCLIHarness(t, cliRoutes())
	for _, cmd := range []string{"paro", "contratos", "prestaciones"} {
		if code := h.run(cmd, "--year", "0"); code != ExitValidation {
			t.Fatalf("%s --year 0: exit = %d, want %d", cmd, code, ExitValidation)
		}
		if h.out.Len() != 0 || !strings.Contains(h.err.String(), "--year") {
			t.Fatalf("stdout=%q stderr=%q", h.out.String(), h.err.String())
		}
	}
	if h.hits.Load() != 0 {
		t.Fatalf("requests = %d, want 0", h.hits.Load())
	}
}

func TestDefaultLimitAndStreaming(t *testing.T) {
	const total = 1200
	h := newCLIHarness(t, map[string][]byte{
		sepe.DatasetPathPrefix + "Paro_por_municipios_2026_csv.csv": manyParoRows(total),
	})

	if code := h.run("paro", "--year", "2026"); code != ExitOK {
		t.Fatalf("exit = %d: %s", code, h.err.String())
	}
	m := decodeJSON(t, h.out.Bytes())
	if len(m["rows"].([]any)) != 1000 || m["limit"].(float64) != 1000 || m["truncated"] != true || m["matched_rows"].(float64) != total {
		t.Fatalf("rows=%d limit=%v truncated=%v matched=%v", len(m["rows"].([]any)), m["limit"], m["truncated"], m["matched_rows"])
	}

	for _, args := range [][]string{{}, {"--human"}} {
		rec := &maxWriteRecorder{}
		h.app.Stdout = rec
		if code := h.app.Run(t.Context(), append([]string{"paro", "--year", "2026", "--limit", "0"}, args...)); code != ExitOK {
			t.Fatalf("exit = %d: %s", code, h.err.String())
		}
		if got := strings.Count(rec.String(), "Almería"); got != total {
			t.Fatalf("%v: rows = %d, want %d", args, got, total)
		}
		if rec.max > 128<<10 {
			t.Fatalf("%v: largest write = %d bytes, want chunks", args, rec.max)
		}
	}
}

func TestHelpMatchesPublishedData(t *testing.T) {
	h := newCLIHarness(t, nil)
	h.run("help")
	if strings.Contains(h.out.String(), "JSON GET") {
		t.Fatal("root help describes CSV downloads as JSON requests")
	}
	h.run("help", "prestaciones")
	if out := h.out.String(); !strings.Contains(out, "Since 2019") || !strings.Contains(out, "default 1000; 0 = unlimited") {
		t.Fatalf("prestaciones help = %s", out)
	}
}
