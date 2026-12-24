package cli

import (
	"bytes"
	"context"
	"testing"

	"github.com/AbrahamCete/sepe-cli/internal/sepe"
)

func TestWriteResultJSONMatchesWriteJSON(t *testing.T) {
	client := newCLIHarness(t, cliRoutes()).app.Client
	for name, f := range map[string]sepe.SearchFilter{
		"no rows":      {Year: 2026, Municipio: "Nowhere"},
		"one row":      {Year: 2026, Municipio: "Abla"},
		"several rows": {Year: 2026},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := client.QueryParo(context.Background(), f)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Rows) > 0 {
				res.Rows[0].MunicipalityName = "A & <B>\u2028\u200f\u0085"
			}
			var want, got bytes.Buffer
			if err := writeJSON(context.Background(), &want, res); err != nil {
				t.Fatal(err)
			}
			if err := writeResultJSON(context.Background(), &got, &res.ResultMeta, res.Rows); err != nil {
				t.Fatal(err)
			}
			if got.String() != want.String() {
				t.Fatalf("streamed output differs:\n%s\n---\n%s", got.String(), want.String())
			}
		})
	}
}
