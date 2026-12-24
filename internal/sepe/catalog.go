package sepe

import (
	"fmt"
	"time"
)

// DatasetKind identifies one SEPE Open Data CSV family.
type DatasetKind string

// Supported dataset kinds.
const (
	KindParo      DatasetKind = "paro_por_municipios"
	KindContratos DatasetKind = "contratos_por_municipios"
	KindGastos    DatasetKind = "gastos_prestaciones"
)

// VerifiedOn is the date the bundled dataset schemas and byte sizes were last checked live.
const VerifiedOn = "2026-12-24"

// DatasetDef is the internal schema definition for one dataset family.
type DatasetDef struct {
	Kind             DatasetKind
	FileName         string
	FileFmt          string
	FirstYear        int
	LastVerifiedYear int
	Geometry         string
	Headers          []string
	Columns          []ColumnInfo
	Notes            []string
}

var paroHeaders = []string{
	"Código mes ",
	"mes",
	"Código de CA",
	"Comunidad Autónoma",
	"Codigo Provincia",
	"Provincia",
	"Codigo Municipio",
	" Municipio",
	"total Paro Registrado",
	"Paro hombre edad < 25",
	"Paro hombre edad 25 -45 ",
	"Paro hombre edad >=45",
	"Paro mujer edad < 25",
	"Paro mujer edad 25 -45 ",
	"Paro mujer edad >=45",
	"Paro Agricultura",
	"Paro Industria",
	"Paro Construcción",
	"Paro Servicios",
	"Paro Sin empleo Anterior",
}

var contratosHeaders = []string{
	"Código mes ",
	"mes",
	"Código de CA",
	"Comunidad Autónoma",
	"Codigo Provincia",
	"Provincia",
	"Codigo Municipio",
	" Municipio",
	"Total Contratos",
	"Contratos iniciales indefinidos hombres",
	"Contratos iniciales temporales hombres",
	"Contratos convertidos en indefinidos hombres",
	"Contratos iniciales indefinidos mujeres",
	"Contratos iniciales temporales mujeres",
	"Contratos convertidos en indefinidos mujeres",
	"Contratos  Agricultura",
	"Contratos  Industria",
	"Contratos Construcción",
	"Contratos  Servicios",
}

var gastosHeaders = []string{
	"Código mes ",
	"mes",
	"Código de CA",
	"Comunidad Autónoma",
	"Codigo Provincia",
	"Provincia",
	"Gasto Total Prestación",
	"Gasto Prestación Contributiva",
	"Gasto Subsidio Desempleo",
	"Gasto Renta Activa Inserción",
	"Gasto Subsidio Eventuales Agrarios",
}

func geometryColumns(headers []string) []ColumnInfo {
	return []ColumnInfo{
		{Key: "month_code", Header: headers[0], Type: "string", Description: "Month code YYYYMM."},
		{Key: "month_name", Header: headers[1], Type: "string", Description: "Spanish month label, e.g. 'Enero de 2026'."},
		{Key: "ccaa_code", Header: headers[2], Type: "string", Description: "Autonomous Community code (1..19)."},
		{Key: "ccaa", Header: headers[3], Type: "string", Description: "Autonomous Community name."},
		{Key: "province_code", Header: headers[4], Type: "string", Description: "Province code (1..52)."},
		{Key: "province", Header: headers[5], Type: "string", Description: "Province name."},
		{Key: "municipality_code", Header: headers[6], Type: "string", Description: "Municipality code (5 digits, zero padded)."},
		{Key: "municipality", Header: headers[7], Type: "string", Description: "Municipality name."},
	}
}

func buildParoColumns() []ColumnInfo {
	cols := geometryColumns(paroHeaders)
	defs := []struct {
		key  string
		idx  int
		desc string
	}{
		{"total_registered_unemployment", 8, "Total registered unemployment."},
		{"men_under_25", 9, "Registered unemployed men under 25."},
		{"men_25_to_45", 10, "Registered unemployed men aged 25 to 45."},
		{"men_45_plus", 11, "Registered unemployed men aged 45 or older."},
		{"women_under_25", 12, "Registered unemployed women under 25."},
		{"women_25_to_45", 13, "Registered unemployed women aged 25 to 45."},
		{"women_45_plus", 14, "Registered unemployed women aged 45 or older."},
		{"sector_agriculture", 15, "Agriculture sector."},
		{"sector_industry", 16, "Industry sector."},
		{"sector_construction", 17, "Construction sector."},
		{"sector_services", 18, "Services sector."},
		{"sector_no_previous_employment", 19, "No previous employment."},
	}
	for _, d := range defs {
		cols = append(cols, ColumnInfo{Key: d.key, Header: paroHeaders[d.idx], Type: "count", Description: d.desc})
	}
	return cols
}

func buildContratosColumns() []ColumnInfo {
	cols := geometryColumns(contratosHeaders)
	defs := []struct {
		key  string
		idx  int
		desc string
	}{
		{"total_contracts", 8, "Total registered contracts."},
		{"permanent_contracts_men", 9, "Initial permanent contracts for men."},
		{"temporary_contracts_men", 10, "Initial temporary contracts for men."},
		{"converted_permanent_contracts_men", 11, "Temporary contracts converted to permanent for men."},
		{"permanent_contracts_women", 12, "Initial permanent contracts for women."},
		{"temporary_contracts_women", 13, "Initial temporary contracts for women."},
		{"converted_permanent_contracts_women", 14, "Temporary contracts converted to permanent for women."},
		{"sector_agriculture", 15, "Agriculture sector."},
		{"sector_industry", 16, "Industry sector."},
		{"sector_construction", 17, "Construction sector."},
		{"sector_services", 18, "Services sector."},
	}
	for _, d := range defs {
		cols = append(cols, ColumnInfo{Key: d.key, Header: contratosHeaders[d.idx], Type: "count", Description: d.desc})
	}
	return cols
}

func buildGastosColumns() []ColumnInfo {
	cols := geometryColumns(gastosHeaders)
	cols = cols[:6]
	const decType = "decimal_thousand_eur"
	cols = append(cols,
		ColumnInfo{Key: "total_benefit_expenditure", Header: gastosHeaders[6], Type: decType, Description: "Total unemployment benefit expenditure in thousands of euros."},
		ColumnInfo{Key: "contributory_benefit_expenditure", Header: gastosHeaders[7], Type: decType, Description: "Contributory benefit expenditure in thousands of euros."},
		ColumnInfo{Key: "unemployment_subsidy_expenditure", Header: gastosHeaders[8], Type: decType, Description: "Unemployment subsidy expenditure in thousands of euros."},
		ColumnInfo{Key: "active_insertion_income_expenditure", Header: gastosHeaders[9], Type: decType, Description: "Active insertion income expenditure in thousands of euros."},
		ColumnInfo{Key: "agricultural_casual_subsidy_expenditure", Header: gastosHeaders[10], Type: decType, Description: "Agricultural casual workers subsidy expenditure in thousands of euros."},
	)
	return cols
}

var datasetDefs = []DatasetDef{
	{
		Kind:             KindParo,
		FileFmt:          "Paro_por_municipios_%d_csv.csv",
		FirstYear:        2006,
		LastVerifiedYear: 2026,
		Geometry:         "municipality",
		Headers:          paroHeaders,
		Columns:          buildParoColumns(),
		Notes: []string{
			"20 semicolon-delimited columns after the banner and header rows.",
			"Count values below 5 are masked by SEPE as the literal '<5'; they are never converted to 0.",
		},
	},
	{
		Kind:             KindContratos,
		FileFmt:          "Contratos_por_municipios_%d_csv.csv",
		FirstYear:        2006,
		LastVerifiedYear: 2026,
		Geometry:         "municipality",
		Headers:          contratosHeaders,
		Columns:          buildContratosColumns(),
		Notes: []string{
			"19 semicolon-delimited columns after the banner and header rows.",
			"Count values below 5 are masked by SEPE as the literal '<5'; they are never converted to 0.",
		},
	},
	{
		Kind:             KindGastos,
		FileFmt:          "Gastos_Prestaciones_%d_csv.csv",
		FirstYear:        2010,
		LastVerifiedYear: 2026,
		Geometry:         "province",
		Headers:          gastosHeaders,
		Columns:          buildGastosColumns(),
		Notes: []string{
			"11 semicolon-delimited columns after the banner and header rows; figures are in thousands of euros.",
			"Older years use integer values; recent years use a comma decimal separator (e.g. 38821,05).",
			"Since 2019, SEPE adds one TOTAL aggregate row per month with empty CA/province codes; it is flagged with is_total=true (derived field, not a CSV column). Files for 2010-2018 have no TOTAL rows.",
			"The 2013 file carries one extra column; its March rows split the CCAA name over two columns and are realigned, with a warning. Some of its province and CCAA codes are wrong upstream; filter 2013 by name.",
		},
	},
}

// DatasetDefFor returns the schema definition for kind.
func DatasetDefFor(kind DatasetKind) (*DatasetDef, bool) {
	for i := range datasetDefs {
		if datasetDefs[i].Kind == kind {
			return &datasetDefs[i], true
		}
	}
	return nil, false
}

// FileNameFor returns the upstream CSV filename for a dataset kind and year.
func FileNameFor(kind DatasetKind, year int) (string, bool) {
	def, ok := DatasetDefFor(kind)
	if !ok {
		return "", false
	}
	return fmt.Sprintf(def.FileFmt, year), true
}

// madridLocation resolves Europe/Madrid using the embedded timezone database.
func madridLocation() *time.Location {
	if loc, err := time.LoadLocation("Europe/Madrid"); err == nil {
		return loc
	}
	return time.FixedZone("CET", 3600)
}

// currentYearMadrid returns the current year in Europe/Madrid using now as the instant.
func currentYearMadrid(now time.Time) int {
	return now.In(madridLocation()).Year()
}

// ValidateYear checks that year is within the supported, plausibly published range.
func ValidateYear(def *DatasetDef, year, currentYear int) error {
	if year < def.FirstYear {
		return &ValidationError{Message: fmt.Sprintf("year %d is out of range for %s (first available year is %d)", year, def.Kind, def.FirstYear)}
	}
	maxYear := def.LastVerifiedYear
	if currentYear > maxYear {
		maxYear = currentYear
	}
	if year > maxYear {
		return &ValidationError{Message: fmt.Sprintf("year %d is not available for %s (latest allowed year is %d)", year, def.Kind, maxYear)}
	}
	return nil
}

func yearsList(def *DatasetDef) []int {
	years := make([]int, 0, def.LastVerifiedYear-def.FirstYear+1)
	for y := def.FirstYear; y <= def.LastVerifiedYear; y++ {
		years = append(years, y)
	}
	return years
}

// BuildCatalog returns the offline dataset inventory with CC-BY 4.0 attribution.
func BuildCatalog() CatalogResult {
	datasets := make([]DatasetInfo, 0, len(datasetDefs))
	for i := range datasetDefs {
		def := &datasetDefs[i]
		datasets = append(datasets, DatasetInfo{
			ID:               string(def.Kind),
			Name:             datasetDisplayName(def.Kind),
			Command:          datasetCommand(def.Kind),
			MCPTool:          datasetMCPTool(def.Kind),
			Description:      datasetDescription(def.Kind),
			FileTemplate:     def.FileFmt,
			URLTemplate:      PortalURL + def.FileFmt,
			FirstYear:        def.FirstYear,
			LastVerifiedYear: def.LastVerifiedYear,
			Years:            yearsList(def),
			Geometry:         def.Geometry,
			Encoding:         "Latin-1/Windows-1252 bytes declared as text/csv;charset=UTF-8",
			Delimiter:        ";",
			BannerLine:       1,
			HeaderLine:       2,
			Columns:          def.Columns,
			Notes:            def.Notes,
		})
	}
	return CatalogResult{
		Source:    Attribution,
		PortalURL: PortalURL,
		License: LicenseInfo{
			Name:        LicenseName,
			URL:         LicenseURL,
			Attribution: Attribution,
			PortalURL:   PortalURL,
		},
		Datasets: datasets,
		MCPTools: []string{
			"sepe_paro_municipios",
			"sepe_contratos_municipios",
			"sepe_gastos_prestaciones",
			"sepe_catalog",
		},
		Notes: []string{
			fmt.Sprintf("Schemas verified live on %s; newer yearly files may be published later.", VerifiedOn),
			"SEPE masks small counts (<5) as the literal '<5'; masked cells are never turned into 0 and sums that include them are not exact.",
			"Some published years are incomplete (for example 2013 and 2020); results carry a warning that lists the missing months.",
			"Files are semicolon-delimited with a banner on line 1 and column headers on line 2.",
		},
	}
}

func datasetDisplayName(kind DatasetKind) string {
	switch kind {
	case KindParo:
		return "Registered unemployment by municipality"
	case KindContratos:
		return "Registered contracts by municipality"
	case KindGastos:
		return "Unemployment benefit expenditure by province"
	default:
		return string(kind)
	}
}

func datasetCommand(kind DatasetKind) string {
	switch kind {
	case KindParo:
		return "paro"
	case KindContratos:
		return "contratos"
	case KindGastos:
		return "prestaciones"
	default:
		return ""
	}
}

func datasetMCPTool(kind DatasetKind) string {
	switch kind {
	case KindParo:
		return "sepe_paro_municipios"
	case KindContratos:
		return "sepe_contratos_municipios"
	case KindGastos:
		return "sepe_gastos_prestaciones"
	default:
		return ""
	}
}

func datasetDescription(kind DatasetKind) string {
	switch kind {
	case KindParo:
		return "Monthly registered unemployment by municipality, disaggregated by sex, age band, and economic sector."
	case KindContratos:
		return "Monthly registered contracts by municipality, disaggregated by sex, contract type, and economic sector."
	case KindGastos:
		return "Monthly unemployment benefit expenditure by province and benefit type, in thousands of euros."
	default:
		return ""
	}
}
