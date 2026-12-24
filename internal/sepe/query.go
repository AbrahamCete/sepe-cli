package sepe

import (
	"context"
	"fmt"
	"strings"
	"time"
)

var spanishMonthNumbers = map[string]int{
	"enero":      1,
	"febrero":    2,
	"marzo":      3,
	"abril":      4,
	"mayo":       5,
	"junio":      6,
	"julio":      7,
	"agosto":     8,
	"septiembre": 9,
	"setiembre":  9,
	"octubre":    10,
	"noviembre":  11,
	"diciembre":  12,
}

type monthMatcher struct {
	code     string
	monthNum int
}

func (m *monthMatcher) matches(code, name string) bool {
	if m == nil {
		return true
	}
	if m.code != "" {
		return code == m.code
	}
	if len(code) >= 6 {
		return code[4:6] == fmt.Sprintf("%02d", m.monthNum)
	}
	return false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseMonthFilter(raw string) (*monthMatcher, error) {
	trimmed, err := ValidateFilterText("mes", raw)
	if err != nil {
		return nil, err
	}
	if allDigits(trimmed) {
		switch len(trimmed) {
		case 6:
			mm := trimmed[4:6]
			mmNum, perr := ParseStrictBase10Int(mm)
			if perr != nil || mmNum < 1 || mmNum > 12 {
				return nil, &ValidationError{Message: "mes must be YYYYMM with a month between 01 and 12"}
			}
			return &monthMatcher{code: trimmed}, nil
		case 1, 2:
			n, perr := ParseStrictBase10Int(trimmed)
			if perr != nil || n < 1 || n > 12 {
				return nil, &ValidationError{Message: "mes must be a month number between 1 and 12, a YYYYMM code, or a Spanish month name"}
			}
			return &monthMatcher{monthNum: n}, nil
		default:
			return nil, &ValidationError{Message: "mes must be a YYYYMM code, a month number 1..12, or a Spanish month name"}
		}
	}
	folded := FoldSearch(trimmed)
	if n, ok := spanishMonthNumbers[folded]; ok {
		return &monthMatcher{monthNum: n}, nil
	}
	return nil, &ValidationError{Message: "mes must be a YYYYMM code, a month number 1..12, or a Spanish month name (enero..diciembre)"}
}

type textMatcher struct {
	raw    string
	folded string
	num    int
	isNum  bool
}

func newTextMatcher(field, raw string) (*textMatcher, error) {
	validated, err := ValidateFilterText(field, raw)
	if err != nil {
		return nil, err
	}
	m := &textMatcher{raw: validated, folded: FoldSearch(validated)}
	if n, perr := ParseStrictBase10Int(validated); perr == nil {
		m.num = n
		m.isNum = true
	}
	return m, nil
}

func (m *textMatcher) match(code, name string) bool {
	if m == nil {
		return true
	}
	if m.isNum {
		if cn, err := ParseStrictBase10Int(strings.TrimSpace(code)); err == nil && cn == m.num {
			return true
		}
	}
	return strings.Contains(FoldSearch(name), m.folded)
}

type normalizedFilter struct {
	year      int
	municipio string
	provincia string
	ccaa      string
	mes       string
	limit     int
	offset    int
	month     *monthMatcher
	muni      *textMatcher
	prov      *textMatcher
	ccaaM     *textMatcher
}

func normalizeFilter(kind DatasetKind, f SearchFilter, now func() time.Time) (*normalizedFilter, error) {
	def, ok := DatasetDefFor(kind)
	if !ok {
		return nil, &ValidationError{Message: fmt.Sprintf("unknown dataset %q", kind)}
	}
	nf := &normalizedFilter{year: f.Year, limit: f.Limit, offset: f.Offset}
	if nf.year == 0 {
		nf.year = currentYearMadrid(now())
	}
	if err := ValidateYear(def, nf.year, currentYearMadrid(now())); err != nil {
		return nil, err
	}
	if f.Limit < 0 || f.Limit > MaxLimit {
		return nil, &ValidationError{Message: fmt.Sprintf("limit must be between 0 and %d", MaxLimit)}
	}
	if f.Offset < 0 || f.Offset > MaxOffset {
		return nil, &ValidationError{Message: fmt.Sprintf("offset must be between 0 and %d", MaxOffset)}
	}
	if strings.TrimSpace(f.Municipio) != "" {
		if def.Geometry != "municipality" {
			return nil, &ValidationError{Message: fmt.Sprintf("municipio filter is not supported by %s (province-level dataset); use provincia or ccaa", kind)}
		}
		m, err := newTextMatcher("municipio", f.Municipio)
		if err != nil {
			return nil, err
		}
		nf.muni = m
		nf.municipio = m.raw
	}
	if strings.TrimSpace(f.Provincia) != "" {
		m, err := newTextMatcher("provincia", f.Provincia)
		if err != nil {
			return nil, err
		}
		nf.prov = m
		nf.provincia = m.raw
	}
	if strings.TrimSpace(f.CCAA) != "" {
		m, err := newTextMatcher("ccaa", f.CCAA)
		if err != nil {
			return nil, err
		}
		nf.ccaaM = m
		nf.ccaa = m.raw
	}
	if strings.TrimSpace(f.Mes) != "" {
		m, err := parseMonthFilter(f.Mes)
		if err != nil {
			return nil, err
		}
		nf.month = m
		nf.mes = strings.TrimSpace(f.Mes)
	}
	return nf, nil
}

func (nf *normalizedFilter) queryInfo() QueryInfo {
	return QueryInfo{
		Year:      nf.year,
		Municipio: nf.municipio,
		Provincia: nf.provincia,
		CCAA:      nf.ccaa,
		Mes:       nf.mes,
		Offset:    nf.offset,
		Limit:     nf.limit,
	}
}

// pageBounds computes the [start, end) slice window and whether the result is truncated.
func pageBounds(total, offset, limit int) (start, end int, truncated bool) {
	if offset >= total {
		return total, total, false
	}
	start = offset
	end = total
	if limit > 0 && start+limit < end {
		end = start + limit
		truncated = true
	}
	return start, end, truncated
}

func (c *Client) sourceInfo(kind DatasetKind, year int, fileName string) SourceInfo {
	return SourceInfo{
		Name:        Attribution,
		PortalURL:   PortalURL,
		DatasetURL:  c.baseURL + DatasetPathPrefix + fileName,
		FileName:    fileName,
		License:     LicenseName,
		LicenseURL:  LicenseURL,
		Attribution: Attribution,
	}
}

func suppressionFor(suppressed int) *SuppressionInfo {
	if suppressed <= 0 {
		return nil
	}
	return &SuppressionInfo{
		Marker:               SuppressionMarker,
		Note:                 "SEPE masks cells with counts below 5 as the literal '<5'. Masked cells are returned with value=null and suppressed_lt5=true; they must never be treated as zero, and any aggregate that includes them is not exact.",
		AggregateTotalsExact: false,
	}
}

func buildMeta(def *DatasetDef, nf *normalizedFilter, source SourceInfo, loopback bool, datasetRows, matched, returned, suppressed int, months []MonthInfo, truncated bool) ResultMeta {
	meta := ResultMeta{
		Dataset:          string(def.Kind),
		Year:             nf.year,
		Source:           source,
		Query:            nf.queryInfo(),
		LoopbackOverride: loopback,
		DatasetRows:      datasetRows,
		MatchedRows:      matched,
		ReturnedRows:     returned,
		Offset:           nf.offset,
		Limit:            nf.limit,
		Truncated:        truncated,
		Months:           months,
		SuppressedCells:  suppressed,
		Suppression:      suppressionFor(suppressed),
		Columns:          def.Columns,
	}
	if meta.Months == nil {
		meta.Months = []MonthInfo{}
	}
	var warnings []string
	if suppressed > 0 {
		warnings = append(warnings, fmt.Sprintf("%d count cell(s) in the returned rows are masked by SEPE as '<5' (value=null, suppressed_lt5=true); do not interpret them as zero or as exact totals.", suppressed))
	}
	if matched == 0 {
		warnings = append(warnings, "No rows matched the supplied filters.")
	} else if truncated {
		warnings = append(warnings, fmt.Sprintf("Results truncated: %d rows matched, showing %d from offset %d; increase limit or continue with offset.", matched, returned, nf.offset))
	}
	if len(warnings) > 0 {
		meta.Warnings = warnings
	}
	return meta
}

// QueryParo fetches, validates, and filters one yearly registered-unemployment dataset.
func (c *Client) QueryParo(ctx context.Context, f SearchFilter) (*ParoResult, error) {
	def, _ := DatasetDefFor(KindParo)
	nf, err := normalizeFilter(KindParo, f, c.nowFunc)
	if err != nil {
		return nil, err
	}
	fileName := fmt.Sprintf(def.FileFmt, nf.year)
	path := DatasetPathPrefix + fileName
	var parsed *parsedParo
	if _, _, err := c.fetchSnapshot(ctx, path, fileName, func(body []byte) error {
		p, perr := ParseParoCSV(body)
		if perr != nil {
			return perr
		}
		parsed = p
		return nil
	}); err != nil {
		return nil, err
	}
	if parsed == nil {
		return nil, &FormatError{Message: fmt.Sprintf("%s: parsed dataset was unexpectedly empty", def.Kind)}
	}

	matchedIdx := make([]int, 0)
	for i := range parsed.rows {
		r := &parsed.rows[i]
		if !nf.month.matches(r.MonthCode, r.MonthName) {
			continue
		}
		if !nf.muni.match(r.MunicipalityCode, r.MunicipalityName) {
			continue
		}
		if !nf.prov.match(r.ProvinceCode, r.ProvinceName) {
			continue
		}
		if !nf.ccaaM.match(r.CCAACode, r.CCAAName) {
			continue
		}
		matchedIdx = append(matchedIdx, i)
	}
	start, end, truncated := pageBounds(len(matchedIdx), nf.offset, nf.limit)
	rows := make([]ParoRow, 0, end-start)
	suppressed := 0
	for _, idx := range matchedIdx[start:end] {
		row := parsed.rows[idx]
		suppressed += row.SuppressedCells
		rows = append(rows, row)
	}
	meta := buildMeta(def, nf, c.sourceInfo(KindParo, nf.year, fileName), c.IsLoopbackOverride(), len(parsed.rows), len(matchedIdx), len(rows), suppressed, parsed.months, truncated)
	return &ParoResult{ResultMeta: meta, Rows: rows}, nil
}

// QueryContratos fetches, validates, and filters one yearly contracts dataset.
func (c *Client) QueryContratos(ctx context.Context, f SearchFilter) (*ContratosResult, error) {
	def, _ := DatasetDefFor(KindContratos)
	nf, err := normalizeFilter(KindContratos, f, c.nowFunc)
	if err != nil {
		return nil, err
	}
	fileName := fmt.Sprintf(def.FileFmt, nf.year)
	path := DatasetPathPrefix + fileName
	var parsed *parsedContratos
	if _, _, err := c.fetchSnapshot(ctx, path, fileName, func(body []byte) error {
		p, perr := ParseContratosCSV(body)
		if perr != nil {
			return perr
		}
		parsed = p
		return nil
	}); err != nil {
		return nil, err
	}
	if parsed == nil {
		return nil, &FormatError{Message: fmt.Sprintf("%s: parsed dataset was unexpectedly empty", def.Kind)}
	}

	matchedIdx := make([]int, 0)
	for i := range parsed.rows {
		r := &parsed.rows[i]
		if !nf.month.matches(r.MonthCode, r.MonthName) {
			continue
		}
		if !nf.muni.match(r.MunicipalityCode, r.MunicipalityName) {
			continue
		}
		if !nf.prov.match(r.ProvinceCode, r.ProvinceName) {
			continue
		}
		if !nf.ccaaM.match(r.CCAACode, r.CCAAName) {
			continue
		}
		matchedIdx = append(matchedIdx, i)
	}
	start, end, truncated := pageBounds(len(matchedIdx), nf.offset, nf.limit)
	rows := make([]ContratosRow, 0, end-start)
	suppressed := 0
	for _, idx := range matchedIdx[start:end] {
		row := parsed.rows[idx]
		suppressed += row.SuppressedCells
		rows = append(rows, row)
	}
	meta := buildMeta(def, nf, c.sourceInfo(KindContratos, nf.year, fileName), c.IsLoopbackOverride(), len(parsed.rows), len(matchedIdx), len(rows), suppressed, parsed.months, truncated)
	return &ContratosResult{ResultMeta: meta, Rows: rows}, nil
}

// QueryGastos fetches, validates, and filters one yearly benefit-expenditure dataset.
func (c *Client) QueryGastos(ctx context.Context, f SearchFilter) (*GastosResult, error) {
	def, _ := DatasetDefFor(KindGastos)
	nf, err := normalizeFilter(KindGastos, f, c.nowFunc)
	if err != nil {
		return nil, err
	}
	fileName := fmt.Sprintf(def.FileFmt, nf.year)
	path := DatasetPathPrefix + fileName
	var parsed *parsedGastos
	if _, _, err := c.fetchSnapshot(ctx, path, fileName, func(body []byte) error {
		p, perr := ParseGastosCSV(body)
		if perr != nil {
			return perr
		}
		parsed = p
		return nil
	}); err != nil {
		return nil, err
	}
	if parsed == nil {
		return nil, &FormatError{Message: fmt.Sprintf("%s: parsed dataset was unexpectedly empty", def.Kind)}
	}

	matchedIdx := make([]int, 0)
	for i := range parsed.rows {
		r := &parsed.rows[i]
		if !nf.month.matches(r.MonthCode, r.MonthName) {
			continue
		}
		if !nf.prov.match(r.ProvinceCode, r.ProvinceName) {
			continue
		}
		if !nf.ccaaM.match(r.CCAACode, r.CCAAName) {
			continue
		}
		matchedIdx = append(matchedIdx, i)
	}
	start, end, truncated := pageBounds(len(matchedIdx), nf.offset, nf.limit)
	rows := make([]GastosRow, 0, end-start)
	for _, idx := range matchedIdx[start:end] {
		rows = append(rows, parsed.rows[idx])
	}
	meta := buildMeta(def, nf, c.sourceInfo(KindGastos, nf.year, fileName), c.IsLoopbackOverride(), len(parsed.rows), len(matchedIdx), len(rows), 0, parsed.months, truncated)
	return &GastosResult{ResultMeta: meta, Rows: rows}, nil
}

// Catalog returns the offline dataset inventory with CC-BY 4.0 attribution.
func (c *Client) Catalog() CatalogResult {
	return BuildCatalog()
}
