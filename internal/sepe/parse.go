package sepe

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// maxLineBytes bounds one CSV line; live SEPE lines stay well under 1 KiB.
	maxLineBytes = 4096
	// geoColumns is the number of leading columns shared by the province-level layout.
	geoColumns = 6
)

// tableRow is one decoded data line. The value is reused between visits, so visitors
// must copy whatever they keep.
type tableRow struct {
	lineNo           int
	monthCode        string
	monthName        string
	ccaaCode         string
	ccaaName         string
	provinceCode     string
	provinceName     string
	municipalityCode string
	municipalityName string
	isTotal          bool
	realigned        bool     // the CCAA label was split over two columns upstream
	cells            []string // value columns that follow the geography columns
	firstCellCol     int      // 1-based column number of cells[0]
}

// tableInfo summarizes a fully validated CSV payload.
type tableInfo struct {
	rows   int
	months []MonthInfo
}

// lineReader iterates over CSV lines without splitting or copying the payload.
type lineReader struct {
	rest   []byte
	lineNo int
}

func (lr *lineReader) next() ([]byte, bool) {
	if len(lr.rest) == 0 {
		return nil, false
	}
	lr.lineNo++
	line := lr.rest
	if i := bytes.IndexByte(lr.rest, '\n'); i >= 0 {
		line, lr.rest = lr.rest[:i], lr.rest[i+1:]
	} else {
		lr.rest = nil
	}
	return bytes.TrimSuffix(line, []byte("\r")), true
}

// scanTable validates a yearly CSV payload and calls visit once per data row. Lines are
// decoded one at a time, so memory use does not depend on the number of lines.
func scanTable(body []byte, def *DatasetDef, year int, visit func(*tableRow) error) (tableInfo, error) {
	var info tableInfo
	if len(body) == 0 {
		return info, &FormatError{Message: fmt.Sprintf("%s: empty CSV payload", def.Kind)}
	}
	body = stripUTF8BOM(body)
	isUTF8 := utf8.Valid(body)
	lr := &lineReader{rest: body}
	banner, okBanner := lr.next()
	header, okHeader := lr.next()
	if !okBanner || !okHeader {
		return info, &FormatError{Message: fmt.Sprintf("%s: CSV payload must contain a banner line and a header line", def.Kind)}
	}
	if !bytes.HasPrefix(banner, []byte(";;;;")) {
		return info, &FormatError{Message: fmt.Sprintf("%s: unexpected banner on line 1 (expected SEPE banner starting with ';;;;')", def.Kind)}
	}
	if len(header) > maxLineBytes {
		return info, lineTooLongError(def, 2)
	}
	extraColumn, err := validateHeaderLine(decodeLine(header, isUTF8), def)
	if err != nil {
		return info, err
	}
	wantFields := len(def.Headers)
	if extraColumn {
		wantFields++
	}

	seenMonths := map[string]string{}
	ccaaLabels := map[string]string{} // label without spaces -> label, to repair split labels
	fields := make([]string, 0, wantFields)
	row := &tableRow{}
	for {
		line, ok := lr.next()
		if !ok {
			break
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if len(line) > maxLineBytes {
			return info, lineTooLongError(def, lr.lineNo)
		}
		if n := bytes.Count(line, []byte{';'}) + 1; n != wantFields {
			return info, &FormatError{Message: fmt.Sprintf("%s: line %d has %d columns, expected %d", def.Kind, lr.lineNo, n, wantFields)}
		}
		fields = splitFields(fields[:0], decodeLine(line, isUTF8))
		realigned := false
		if extraColumn {
			if fields, realigned, err = dropExtraColumn(fields, def, lr.lineNo, ccaaLabels); err != nil {
				return info, err
			}
		}
		fillTableRow(row, fields, def, lr.lineNo)
		row.realigned = realigned
		if err := validateTableRow(row, def, year); err != nil {
			return info, err
		}
		if extraColumn && len(ccaaLabels) < 64 {
			ccaaLabels[strings.ReplaceAll(row.ccaaName, " ", "")] = row.ccaaName
		}
		seenMonths[row.monthCode] = row.monthName
		if err := visit(row); err != nil {
			return info, err
		}
		info.rows++
	}
	if info.rows == 0 {
		return info, &FormatError{Message: fmt.Sprintf("%s: CSV payload contains no data rows", def.Kind)}
	}
	info.months = sortedMonths(seenMonths)
	return info, nil
}

func lineTooLongError(def *DatasetDef, lineNo int) error {
	return &FormatError{Message: fmt.Sprintf("%s: line %d exceeds %d bytes", def.Kind, lineNo, maxLineBytes)}
}

func splitFields(dst []string, line string) []string {
	for {
		i := strings.IndexByte(line, ';')
		if i < 0 {
			return append(dst, line)
		}
		dst = append(dst, line[:i])
		line = line[i+1:]
	}
}

// validateHeaderLine checks the exact column headers. It reports extraColumn when the
// header ends in one additional empty column, as Gastos_Prestaciones_2013 does.
func validateHeaderLine(line string, def *DatasetDef) (extraColumn bool, err error) {
	fields := strings.Split(line, ";")
	if len(fields) == len(def.Headers)+1 && strings.TrimSpace(fields[len(fields)-1]) == "" {
		extraColumn = true
		fields = fields[:len(fields)-1]
	}
	if len(fields) != len(def.Headers) {
		return false, &FormatError{Message: fmt.Sprintf("%s: header on line 2 has %d columns, expected %d", def.Kind, len(fields), len(def.Headers))}
	}
	for i, want := range def.Headers {
		got := strings.TrimSpace(fields[i])
		if got != strings.TrimSpace(want) {
			return false, &FormatError{Message: fmt.Sprintf("%s: header mismatch at column %d: got %q, expected %q", def.Kind, i+1, truncateForError(got), truncateForError(strings.TrimSpace(want)))}
		}
	}
	return extraColumn, nil
}

// dropExtraColumn restores the documented layout of a row that carries one extra column.
//
// Gastos_Prestaciones_2013 uses the extra column in two ways: January and February leave
// it empty at the end, while March splits the CCAA name over two columns at a fixed width
// ("Madrid, Co;munidad de"), which shifts every later column. The split drops spaces, so
// the label is taken from an earlier row of the same file that agrees apart from spaces.
// CCAA codes cannot be used for this: code 17 is Ceuta in January and La Rioja in March.
// Anything else is rejected.
func dropExtraColumn(fields []string, def *DatasetDef, lineNo int, ccaaLabels map[string]string) ([]string, bool, error) {
	last := len(fields) - 1
	if strings.TrimSpace(fields[last]) == "" {
		return fields[:last], false, nil
	}
	if def.Kind == KindGastos {
		joined := cleanTextField(fields[3]) + cleanTextField(fields[4])
		if label, known := ccaaLabels[strings.ReplaceAll(joined, " ", "")]; known {
			fields[3] = label
			copy(fields[4:], fields[5:])
			return fields[:last], true, nil
		}
	}
	return nil, false, &FormatError{Message: fmt.Sprintf("%s: line %d has %d columns, expected %d", def.Kind, lineNo, len(fields), len(def.Headers))}
}

func fillTableRow(row *tableRow, fields []string, def *DatasetDef, lineNo int) {
	*row = tableRow{
		lineNo:       lineNo,
		monthCode:    cleanTextField(fields[0]),
		monthName:    cleanTextField(fields[1]),
		ccaaCode:     cleanTextField(fields[2]),
		ccaaName:     cleanTextField(fields[3]),
		provinceCode: cleanTextField(fields[4]),
		provinceName: cleanTextField(fields[5]),
	}
	first := geoColumns
	if def.Geometry == "municipality" {
		row.municipalityCode = cleanTextField(fields[6])
		row.municipalityName = cleanTextField(fields[7])
		first += 2
	}
	row.cells = fields[first:]
	row.firstCellCol = first + 1
	row.isTotal = def.Kind == KindGastos && strings.EqualFold(row.ccaaName, "TOTAL")
}

func validateTableRow(row *tableRow, def *DatasetDef, year int) error {
	fail := func(format string, args ...any) error {
		return &FormatError{Message: fmt.Sprintf("%s: line %d: ", def.Kind, row.lineNo) + fmt.Sprintf(format, args...)}
	}
	if !isMonthCode(row.monthCode) {
		return fail("invalid month code %q (expected YYYYMM)", truncateForError(row.monthCode))
	}
	if row.monthCode[:4] != strconv.Itoa(year) {
		return fail("month code %q does not belong to the requested year %d", row.monthCode, year)
	}
	if row.monthName == "" {
		return fail("empty month name")
	}
	if row.isTotal {
		if row.provinceCode != "" || row.provinceName != "" {
			return fail("TOTAL row must not carry province fields")
		}
		return nil
	}
	if row.ccaaCode == "" || row.ccaaName == "" {
		return fail("missing Comunidad Autónoma code or name")
	}
	if row.provinceCode == "" || row.provinceName == "" {
		return fail("missing province code or name")
	}
	if def.Geometry == "municipality" && (row.municipalityCode == "" || row.municipalityName == "") {
		return fail("missing municipality code or name")
	}
	return nil
}

func truncateForError(s string) string {
	const maxRunes = 80
	r := []rune(StripControlAndBiDi(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "..."
}

func cleanTextField(s string) string {
	return strings.TrimSpace(StripControlAndBiDi(s))
}

// isMonthCode reports whether s is a YYYYMM code with a month between 01 and 12.
func isMonthCode(s string) bool {
	if len(s) != 6 || !allDigits(s) {
		return false
	}
	mm := s[4:]
	return mm >= "01" && mm <= "12"
}

func parseCount(raw string, def *DatasetDef, lineNo, col int) (n int, suppressed bool, err error) {
	if raw == "" {
		return 0, false, &FormatError{Message: fmt.Sprintf("%s: line %d column %d: empty numeric cell", def.Kind, lineNo, col)}
	}
	if raw == SuppressionMarker {
		return 0, true, nil
	}
	n, perr := ParseStrictBase10Int(raw)
	if perr != nil {
		return 0, false, &FormatError{Message: fmt.Sprintf("%s: line %d column %d: unexpected count value %q", def.Kind, lineNo, col, truncateForError(raw))}
	}
	return n, false, nil
}

// fillCountCells validates every count cell of r and returns how many are masked. Cells
// are only materialized when keep is true, so filtered-out rows allocate nothing here.
func fillCountCells(r *tableRow, def *DatasetDef, keep bool, targets ...*CountCell) (int, error) {
	masked := 0
	for i, target := range targets {
		raw := strings.TrimSpace(r.cells[i])
		n, suppressed, err := parseCount(raw, def, r.lineNo, r.firstCellCol+i)
		if err != nil {
			return 0, err
		}
		if suppressed {
			masked++
		}
		if !keep {
			continue
		}
		*target = CountCell{Raw: raw, SuppressedLT5: suppressed}
		if !suppressed {
			target.Value = intPtr(n)
		}
	}
	return masked, nil
}

func validDecimalToken(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '-' {
		i = 1
		if len(s) == 1 {
			return false
		}
	}
	digits := 0
	dot := false
	fracDigits := 0
	for ; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			if dot {
				fracDigits++
			} else {
				digits++
			}
		case c == '.' && !dot:
			dot = true
		default:
			return false
		}
	}
	if digits == 0 {
		return false
	}
	if dot && fracDigits == 0 {
		return false
	}
	return true
}

func parseDecimalCell(field string, def *DatasetDef, lineNo, col int) (DecimalCell, error) {
	raw := strings.TrimSpace(field)
	if raw == "" {
		return DecimalCell{Raw: ""}, nil
	}
	// SEPE only publishes integers and comma decimals. A dot is ambiguous ("38.821" could
	// be 38.821 or 38,821), so it is rejected instead of guessed.
	if strings.Count(raw, ",") > 1 || strings.Contains(raw, ".") {
		return DecimalCell{}, &FormatError{Message: fmt.Sprintf("%s: line %d column %d: unexpected decimal value %q", def.Kind, lineNo, col, truncateForError(raw))}
	}
	normalized := raw
	if strings.Contains(raw, ",") {
		normalized = strings.Replace(raw, ",", ".", 1)
	}
	if !validDecimalToken(normalized) {
		return DecimalCell{}, &FormatError{Message: fmt.Sprintf("%s: line %d column %d: unexpected decimal value %q", def.Kind, lineNo, col, truncateForError(raw))}
	}
	v, err := strconv.ParseFloat(normalized, 64)
	if err != nil {
		return DecimalCell{}, &FormatError{Message: fmt.Sprintf("%s: line %d column %d: decimal value %q out of range", def.Kind, lineNo, col, truncateForError(raw))}
	}
	return DecimalCell{Raw: raw, Value: &v}, nil
}

func sortedMonths(seen map[string]string) []MonthInfo {
	codes := make([]string, 0, len(seen))
	for code := range seen {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	out := make([]MonthInfo, 0, len(codes))
	for _, code := range codes {
		out = append(out, MonthInfo{Code: code, Name: seen[code]})
	}
	return out
}

// rowBuilder validates the value cells of r and, when keep is true, fills out. It returns
// the number of masked cells in the row.
type rowBuilder[T any] func(r *tableRow, def *DatasetDef, keep bool, out *T) (int, error)

func buildParoRow(r *tableRow, def *DatasetDef, keep bool, out *ParoRow) (int, error) {
	*out = ParoRow{
		MonthCode: r.monthCode, MonthName: r.monthName,
		CCAACode: r.ccaaCode, CCAAName: r.ccaaName,
		ProvinceCode: r.provinceCode, ProvinceName: r.provinceName,
		MunicipalityCode: r.municipalityCode, MunicipalityName: r.municipalityName,
	}
	masked, err := fillCountCells(r, def, keep,
		&out.TotalRegisteredUnemployment, &out.MenUnder25, &out.Men25To45, &out.Men45Plus,
		&out.WomenUnder25, &out.Women25To45, &out.Women45Plus,
		&out.Agriculture, &out.Industry, &out.Construction, &out.Services, &out.NoPreviousEmployment)
	out.SuppressedCells = masked
	return masked, err
}

func buildContratosRow(r *tableRow, def *DatasetDef, keep bool, out *ContratosRow) (int, error) {
	*out = ContratosRow{
		MonthCode: r.monthCode, MonthName: r.monthName,
		CCAACode: r.ccaaCode, CCAAName: r.ccaaName,
		ProvinceCode: r.provinceCode, ProvinceName: r.provinceName,
		MunicipalityCode: r.municipalityCode, MunicipalityName: r.municipalityName,
	}
	masked, err := fillCountCells(r, def, keep,
		&out.TotalContracts, &out.PermanentContractsMen, &out.TemporaryContractsMen, &out.ConvertedPermanentMen,
		&out.PermanentContractsWomen, &out.TemporaryContractsWomen, &out.ConvertedPermanentWomen,
		&out.Agriculture, &out.Industry, &out.Construction, &out.Services)
	out.SuppressedCells = masked
	return masked, err
}

func buildGastosRow(r *tableRow, def *DatasetDef, _ bool, out *GastosRow) (int, error) {
	*out = GastosRow{
		MonthCode: r.monthCode, MonthName: r.monthName,
		CCAACode: r.ccaaCode, CCAAName: r.ccaaName,
		ProvinceCode: r.provinceCode, ProvinceName: r.provinceName,
		IsTotal: r.isTotal,
	}
	for i, target := range []*DecimalCell{
		&out.TotalBenefitExpenditure, &out.ContributoryBenefit, &out.UnemploymentSubsidy,
		&out.ActiveInsertionIncome, &out.AgriculturalCasualSubsidy,
	} {
		cell, err := parseDecimalCell(r.cells[i], def, r.lineNo, r.firstCellCol+i)
		if err != nil {
			return 0, err
		}
		*target = cell
	}
	return 0, nil
}

// resultPage holds the requested window of matching rows plus whole-dataset facts.
type resultPage[T any] struct {
	info       tableInfo
	rows       []T
	matched    int
	realigned  int // matching rows whose split CCAA label was rebuilt
	suppressed int // masked cells within rows
	places     placeFindings
	fetchedAt  time.Time // when the file was downloaded, possibly before this query
}

// collectPage validates the whole payload but retains only the rows inside the
// offset/limit window of nf.
func collectPage[T any](body []byte, def *DatasetDef, nf *normalizedFilter, build rowBuilder[T]) (*resultPage[T], error) {
	page := &resultPage[T]{rows: []T{}, places: newPlaceFindings()}
	var row T
	info, err := scanTable(body, def, nf.year, func(r *tableRow) error {
		match := page.places.observe(nf, r)
		keep := match && page.matched >= nf.offset && (nf.limit == 0 || len(page.rows) < nf.limit)
		masked, err := build(r, def, keep, &row)
		if err != nil {
			return err
		}
		if match {
			page.matched++
			if r.realigned {
				page.realigned++
			}
		}
		if keep {
			page.rows = append(page.rows, row)
			page.suppressed += masked
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	page.info = info
	return page, nil
}
