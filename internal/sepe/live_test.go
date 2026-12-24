package sepe

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveSEPEOpenData performs exactly two polite GET requests against the production
// SEPE portal. It is opt-in: set SEPE_LIVE=1 to run it.
func TestLiveSEPEOpenData(t *testing.T) {
	if os.Getenv("SEPE_LIVE") != "1" {
		t.Skip("set SEPE_LIVE=1 to run live SEPE Open Data checks")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	c := NewClient()
	if c.IsLoopbackOverride() {
		t.Fatalf("live test must not use a loopback override")
	}
	if c.BaseURL() != DefaultBaseURL {
		t.Fatalf("live base URL = %q, want %q", c.BaseURL(), DefaultBaseURL)
	}

	// Request 1: Paro_por_municipios_2026_csv.csv (~9.2 MB, Latin-1 bytes declared UTF-8).
	// Filter by the unambiguous municipality code 04001 (Abla, Almería) so substring
	// name matches (e.g. Villablanca, Ablanque) do not blur the assertion.
	paro, err := c.QueryParo(ctx, SearchFilter{Year: 2026, Municipio: "04001", Mes: "202601"})
	if err != nil {
		t.Fatalf("live QueryParo: %v", err)
	}
	if len(paro.Rows) != 1 {
		t.Fatalf("live Abla 202601 rows = %d, want 1", len(paro.Rows))
	}
	row := paro.Rows[0]
	if row.MunicipalityName != "Abla" || row.ProvinceName != "Almería" || row.CCAAName != "Andalucía" {
		t.Fatalf("live Latin-1 decoding failed: %+v", row)
	}
	if row.TotalRegisteredUnemployment.Value == nil {
		t.Fatalf("live total cell is missing a value: %+v", row.TotalRegisteredUnemployment)
	}
	if !row.Industry.SuppressedLT5 || row.Industry.Value != nil {
		t.Fatalf("live Abla industry cell should be masked as '<5' with nil value: %+v", row.Industry)
	}
	if paro.SuppressedCells < 1 || paro.Suppression == nil || paro.Suppression.AggregateTotalsExact {
		t.Fatalf("live suppression metadata missing: %+v", paro.Suppression)
	}
	if paro.DatasetRows < 80000 {
		t.Fatalf("live dataset rows = %d, want a full-year municipal dataset", paro.DatasetRows)
	}
	if len(paro.Months) < 11 {
		t.Fatalf("live months = %d, want at least 11", len(paro.Months))
	}
	if paro.Source.DatasetURL != PortalURL+"Paro_por_municipios_2026_csv.csv" {
		t.Fatalf("live dataset URL = %q", paro.Source.DatasetURL)
	}
	if paro.Source.LicenseURL != LicenseURL || paro.Source.Attribution != Attribution {
		t.Fatalf("live license metadata = %+v", paro.Source)
	}

	// Second call for the same dataset/year is served from the in-process cache (no new GET).
	again, err := c.QueryParo(ctx, SearchFilter{Year: 2026, Municipio: "52001", Mes: "202611"})
	if err != nil {
		t.Fatalf("live cached QueryParo: %v", err)
	}
	if len(again.Rows) != 1 || again.Rows[0].MunicipalityName != "Melilla" {
		t.Fatalf("live cached query rows = %+v", again.Rows)
	}

	// Request 2: Gastos_Prestaciones_2026_csv.csv (~45 KB, comma-decimal thousands of euros).
	gastos, err := c.QueryGastos(ctx, SearchFilter{Year: 2026, Mes: "202610"})
	if err != nil {
		t.Fatalf("live QueryGastos: %v", err)
	}
	if len(gastos.Rows) < 50 {
		t.Fatalf("live gastos rows for 202610 = %d, want all provinces plus TOTAL", len(gastos.Rows))
	}
	foundTotal := false
	for _, r := range gastos.Rows {
		if r.IsTotal {
			foundTotal = true
			if r.TotalBenefitExpenditure.Value == nil || *r.TotalBenefitExpenditure.Value < 1_000_000 {
				t.Fatalf("live TOTAL row value looks wrong: %+v", r.TotalBenefitExpenditure)
			}
			if !strings.Contains(r.TotalBenefitExpenditure.Raw, ",") {
				t.Fatalf("live TOTAL raw should keep the comma decimal separator: %q", r.TotalBenefitExpenditure.Raw)
			}
		}
	}
	if !foundTotal {
		t.Fatalf("live gastos dataset did not contain a TOTAL row")
	}
	if len(gastos.Months) < 10 {
		t.Fatalf("live gastos months = %d, want at least 10", len(gastos.Months))
	}
}
