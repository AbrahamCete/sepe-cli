package sepe

import (
	"context"
	"errors"
	"fmt"
	"strconv"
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

func (m *monthMatcher) matches(code string) bool {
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
	trimmed = strings.TrimSpace(stripInvisible(trimmed))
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

	// A name listed as an alias selects one published place instead of a substring.
	aliasName string // published label; empty when the filter is not an alias
	aliasCode int    // INE code, for municipalities only

	// Consecutive rows usually repeat the same name, so the last outcome is reused.
	lastName  string
	lastMatch bool
}

func newTextMatcher(field, raw string) (*textMatcher, error) {
	validated, err := ValidateFilterText(field, raw)
	if err != nil {
		return nil, err
	}
	m := &textMatcher{raw: validated, folded: FoldSearch(validated)}
	if n, perr := ParseStrictBase10Int(strings.TrimSpace(stripInvisible(validated))); perr == nil {
		m.num = n
		m.isNum = true
	}
	return m, nil
}

// newMunicipalityMatcher resolves aliases to INE codes, which do not change between years.
func newMunicipalityMatcher(raw string) (*textMatcher, error) {
	m, err := newTextMatcher("municipio", raw)
	if err != nil {
		return nil, err
	}
	if alias := municipalityAliasIndex[m.folded]; alias != nil {
		if m.aliasCode, err = ParseStrictBase10Int(alias.code); err != nil {
			return nil, err
		}
		m.aliasName = alias.published
	}
	return m, nil
}

// newLabelMatcher resolves aliases to the published label of a province or community.
func newLabelMatcher(field, raw string, aliases map[string]string) (*textMatcher, error) {
	m, err := newTextMatcher(field, raw)
	if err != nil {
		return nil, err
	}
	m.aliasName = aliases[m.folded]
	return m, nil
}

func (m *textMatcher) match(code, name string) bool {
	if m == nil {
		return true
	}
	if m.isNum || m.aliasCode != 0 {
		want := m.num
		if m.aliasCode != 0 {
			want = m.aliasCode
		}
		if cn, err := ParseStrictBase10Int(code); err == nil && cn == want {
			return true
		}
	}
	return m.aliasCode == 0 && m.matchPlaceName(name)
}

// matchPlaceName compares names only: an alias selects its published label, and any other
// text is a substring search.
func (m *textMatcher) matchPlaceName(name string) bool {
	if m.aliasName != "" {
		return name == m.aliasName
	}
	return m.matchName(name)
}

// matchName looks for the filter in the published name and in its natural word order,
// because SEPE publishes names such as "Coruña, A" and "Madrid, Comunidad de".
func (m *textMatcher) matchName(name string) bool {
	if name != m.lastName {
		m.lastName = name
		m.lastMatch = strings.Contains(FoldSearch(name), m.folded) ||
			strings.Contains(foldInvertedName(name), m.folded)
	}
	return m.lastMatch
}

// singleProvinceCCAA lists the published province names of communities made of one
// province, whose community name ("Comunidad de Madrid") also commonly names the province.
// Names are used because the 2013 benefits file publishes wrong province and CCAA codes.
var singleProvinceCCAA = map[string]bool{
	"Asturias": true, "Balears, Illes": true, "Cantabria": true, "Madrid": true,
	"Murcia": true, "Navarra": true, "Rioja, La": true,
}

// provinceMatcher applies the provincia filter.
type provinceMatcher struct {
	province  *textMatcher
	community *textMatcher
}

func (m *provinceMatcher) match(r *tableRow) bool {
	if m == nil || m.province.match(r.provinceCode, r.provinceName) {
		return true
	}
	return singleProvinceCCAA[r.provinceName] && m.community.matchPlaceName(r.ccaaName)
}

type normalizedFilter struct {
	year      int
	yearGiven bool
	municipio string
	provincia string
	ccaa      string
	mes       string
	limit     int
	offset    int
	month     *monthMatcher
	muni      *textMatcher
	prov      *provinceMatcher
	ccaaM     *textMatcher

	ccaaAsProvince *textMatcher // the ccaa text read as a province, to explain mistakes
}

// filtersByCode reports whether provincia or ccaa was given as a numeric code.
func (nf *normalizedFilter) filtersByCode() bool {
	return (nf.prov != nil && nf.prov.province.isNum) || (nf.ccaaM != nil && nf.ccaaM.isNum)
}

func normalizeFilter(kind DatasetKind, f SearchFilter, now func() time.Time) (*normalizedFilter, error) {
	def, ok := DatasetDefFor(kind)
	if !ok {
		return nil, &ValidationError{Message: fmt.Sprintf("unknown dataset %q", kind)}
	}
	nf := &normalizedFilter{year: f.Year, yearGiven: f.Year != 0, limit: f.Limit, offset: f.Offset}
	if !nf.yearGiven {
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
		m, err := newMunicipalityMatcher(f.Municipio)
		if err != nil {
			return nil, err
		}
		nf.muni = m
		nf.municipio = m.raw
	}
	if strings.TrimSpace(f.Provincia) != "" {
		m, err := newLabelMatcher("provincia", f.Provincia, provinceAliases)
		if err != nil {
			return nil, err
		}
		community, err := newLabelMatcher("provincia", f.Provincia, ccaaAliases)
		if err != nil {
			return nil, err
		}
		nf.prov = &provinceMatcher{province: m, community: community}
		nf.provincia = m.raw
	}
	if strings.TrimSpace(f.CCAA) != "" {
		m, err := newLabelMatcher("ccaa", f.CCAA, ccaaAliases)
		if err != nil {
			return nil, err
		}
		if nf.ccaaAsProvince, err = newLabelMatcher("ccaa", f.CCAA, provinceAliases); err != nil {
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
		if m.code != "" && m.code[:4] != strconv.Itoa(nf.year) {
			return nil, &ValidationError{Message: fmt.Sprintf("mes %s does not belong to year %d; set year to %s or use a month number or name", m.code, nf.year, m.code[:4])}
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

// coverageWarnings reports months that SEPE has not published in the yearly file.
func coverageWarnings(nf *normalizedFilter, months []MonthInfo) (monthMissing bool, warnings []string) {
	published := make(map[string]bool, len(months))
	codes := make([]string, 0, len(months))
	for _, m := range months {
		published[m.Code] = true
		codes = append(codes, m.Code)
	}
	var missing []string
	for mm := 1; mm <= 12; mm++ {
		code := fmt.Sprintf("%d%02d", nf.year, mm)
		if published[code] {
			continue
		}
		missing = append(missing, code)
		if nf.month != nil && nf.month.matches(code) {
			monthMissing = true
			warnings = append(warnings, fmt.Sprintf("Month %s is not published in the %d file (published: %s); the empty result does not mean zero.", code, nf.year, strings.Join(codes, ", ")))
		}
	}
	if len(missing) > 0 {
		warnings = append(warnings, fmt.Sprintf("Year %d is incomplete: SEPE publishes %d of 12 months (missing: %s); do not treat it as a full-year series.", nf.year, len(months), strings.Join(missing, ", ")))
	}
	return monthMissing, warnings
}

func buildMeta[T any](def *DatasetDef, nf *normalizedFilter, source SourceInfo, loopback bool, page *resultPage[T]) ResultMeta {
	returned := len(page.rows)
	_, _, truncated := pageBounds(page.matched, nf.offset, nf.limit)
	meta := ResultMeta{
		Dataset:          string(def.Kind),
		Year:             nf.year,
		FetchedAt:        page.fetchedAt.Truncate(time.Second),
		Source:           source,
		Query:            nf.queryInfo(),
		LoopbackOverride: loopback,
		DatasetRows:      page.info.rows,
		MatchedRows:      page.matched,
		ReturnedRows:     returned,
		Offset:           nf.offset,
		Limit:            nf.limit,
		Truncated:        truncated,
		Months:           page.info.months,
		SuppressedCells:  page.suppressed,
		Suppression:      suppressionFor(page.suppressed),
		Columns:          def.Columns,
	}
	var warnings []string
	if page.suppressed > 0 {
		warnings = append(warnings, fmt.Sprintf("%d count cell(s) in the returned rows are masked by SEPE as '<5' (value=null, suppressed_lt5=true); do not interpret them as zero or as exact totals.", page.suppressed))
	}
	warnings = append(warnings, page.places.municipalityWarnings(nf)...)
	monthMissing, coverage := coverageWarnings(nf, page.info.months)
	switch {
	case page.matched == 0 && !monthMissing && page.places.municipality:
		warnings = append(warnings, "No rows matched the supplied filters.")
	case page.matched > 0 && nf.offset >= page.matched:
		warnings = append(warnings, fmt.Sprintf("Offset %d is past the last result: %d rows matched; use an offset below %d.", nf.offset, page.matched, page.matched))
	case truncated:
		warnings = append(warnings, fmt.Sprintf("Results truncated: %d rows matched, showing %d from offset %d; increase limit or continue with offset.", page.matched, returned, nf.offset))
	}
	if page.realigned > 0 {
		warnings = append(warnings, fmt.Sprintf("%d matching row(s) had their CCAA name split over two columns by SEPE; the name was rebuilt from other rows of the same file.", page.realigned))
	}
	if def.Kind == KindGastos && nf.year == 2013 && nf.filtersByCode() {
		warnings = append(warnings, "SEPE's 2013 benefits file mixes up some province and CCAA codes (Madrid has code 27 in January and February; La Rioja and Ceuta swap 17 and 18); filter by name instead of code.")
	}
	meta.Warnings = append(warnings, coverage...)
	return meta
}

// fetchPage downloads (or reuses) one yearly file and collects the requested rows.
func fetchPage[T any](ctx context.Context, c *Client, def *DatasetDef, nf *normalizedFilter, build rowBuilder[T]) (*resultPage[T], error) {
	fileName := fmt.Sprintf(def.FileFmt, nf.year)
	var page *resultPage[T]
	fetchedAt, _, err := c.fetchSnapshot(ctx, DatasetPathPrefix+fileName, fileName, func(body []byte) error {
		var perr error
		page, perr = collectPage(body, def, nf, build)
		return perr
	})
	if err != nil {
		return nil, err
	}
	// Checked after the snapshot is cached: a bad filter says nothing about the file.
	if err := page.places.unknownPlaceError(nf); err != nil {
		return nil, err
	}
	page.fetchedAt = fetchedAt
	return page, nil
}

// queryDataset runs one filtered query. When the caller gave no year and SEPE has not
// published the current year yet, it falls back once to the previous year and says so.
func queryDataset[T any](ctx context.Context, c *Client, kind DatasetKind, f SearchFilter, build rowBuilder[T]) (ResultMeta, []T, error) {
	nf, err := normalizeFilter(kind, f, c.nowFunc)
	if err != nil {
		return ResultMeta{}, nil, err
	}
	def, _ := DatasetDefFor(kind)
	fallbackWarning := ""
	page, err := fetchPage(ctx, c, def, nf, build)
	var notFound *NotFoundError
	// A YYYYMM filter pins the year, so it never falls back.
	pinned := nf.yearGiven || (nf.month != nil && nf.month.code != "")
	if errors.As(err, &notFound) && !pinned && nf.year > def.FirstYear {
		current := nf.year
		nf.year--
		page, err = fetchPage(ctx, c, def, nf, build)
		if errors.As(err, &notFound) {
			err = &NotFoundError{Message: fmt.Sprintf("%s; the default year %d is not published either", notFound.Message, current)}
		}
		fallbackWarning = fmt.Sprintf("SEPE has not published %d yet, so this result is for %d; pass the year explicitly to avoid this fallback.", current, nf.year)
	}
	if err != nil {
		return ResultMeta{}, nil, err
	}
	fileName := fmt.Sprintf(def.FileFmt, nf.year)
	meta := buildMeta(def, nf, c.sourceInfo(kind, nf.year, fileName), c.IsLoopbackOverride(), page)
	if fallbackWarning != "" {
		meta.Warnings = append([]string{fallbackWarning}, meta.Warnings...)
	}
	return meta, page.rows, nil
}

// QueryParo fetches, validates, and filters one yearly registered-unemployment dataset.
func (c *Client) QueryParo(ctx context.Context, f SearchFilter) (*ParoResult, error) {
	meta, rows, err := queryDataset(ctx, c, KindParo, f, buildParoRow)
	if err != nil {
		return nil, err
	}
	return &ParoResult{ResultMeta: meta, Rows: rows}, nil
}

// QueryContratos fetches, validates, and filters one yearly contracts dataset.
func (c *Client) QueryContratos(ctx context.Context, f SearchFilter) (*ContratosResult, error) {
	meta, rows, err := queryDataset(ctx, c, KindContratos, f, buildContratosRow)
	if err != nil {
		return nil, err
	}
	return &ContratosResult{ResultMeta: meta, Rows: rows}, nil
}

// QueryGastos fetches, validates, and filters one yearly benefit-expenditure dataset.
func (c *Client) QueryGastos(ctx context.Context, f SearchFilter) (*GastosResult, error) {
	meta, rows, err := queryDataset(ctx, c, KindGastos, f, buildGastosRow)
	if err != nil {
		return nil, err
	}
	return &GastosResult{ResultMeta: meta, Rows: rows}, nil
}

// Catalog returns the offline dataset inventory with CC-BY 4.0 attribution.
func (c *Client) Catalog() CatalogResult {
	return BuildCatalog()
}
