package sepe

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// parsedParo is the decoded representation of one yearly registered-unemployment CSV.
type parsedParo struct {
	rows       []ParoRow
	months     []MonthInfo
	suppressed int
}

// parsedContratos is the decoded representation of one yearly contracts CSV.
type parsedContratos struct {
	rows       []ContratosRow
	months     []MonthInfo
	suppressed int
}

// parsedGastos is the decoded representation of one yearly benefit-expenditure CSV.
type parsedGastos struct {
	rows   []GastosRow
	months []MonthInfo
}

func splitPayloadLines(body []byte, def *DatasetDef) ([]string, error) {
	if len(body) == 0 {
		return nil, &FormatError{Message: fmt.Sprintf("%s: empty CSV payload", def.Kind)}
	}
	text := DecodeText(body)
	rawLines := strings.Split(text, "\n")
	lines := make([]string, len(rawLines))
	for i, l := range rawLines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) < 2 {
		return nil, &FormatError{Message: fmt.Sprintf("%s: CSV payload must contain a banner line and a header line", def.Kind)}
	}
	if !strings.HasPrefix(lines[0], ";;;;") {
		return nil, &FormatError{Message: fmt.Sprintf("%s: unexpected banner on line 1 (expected SEPE banner starting with ';;;;')", def.Kind)}
	}
	if err := validateHeaderLine(lines[1], def); err != nil {
		return nil, err
	}
	return lines[2:], nil
}

func validateHeaderLine(line string, def *DatasetDef) error {
	fields := strings.Split(line, ";")
	if len(fields) != len(def.Headers) {
		return &FormatError{Message: fmt.Sprintf("%s: header on line 2 has %d columns, expected %d", def.Kind, len(fields), len(def.Headers))}
	}
	for i, want := range def.Headers {
		got := strings.TrimSpace(fields[i])
		if got != strings.TrimSpace(want) {
			return &FormatError{Message: fmt.Sprintf("%s: header mismatch at column %d: got %q, expected %q", def.Kind, i+1, truncateForError(got), truncateForError(strings.TrimSpace(want)))}
		}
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

func isSixDigitMonthCode(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseCountCell(field string, def *DatasetDef, lineNo, col int) (CountCell, error) {
	raw := strings.TrimSpace(field)
	if raw == "" {
		return CountCell{}, &FormatError{Message: fmt.Sprintf("%s: line %d column %d: empty numeric cell", def.Kind, lineNo, col)}
	}
	if raw == SuppressionMarker {
		return CountCell{Raw: raw, Value: nil, SuppressedLT5: true}, nil
	}
	n, err := ParseStrictBase10Int(raw)
	if err != nil {
		return CountCell{}, &FormatError{Message: fmt.Sprintf("%s: line %d column %d: unexpected count value %q", def.Kind, lineNo, col, truncateForError(raw))}
	}
	return CountCell{Raw: raw, Value: intPtr(n)}, nil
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
	if strings.Count(raw, ",") > 1 || strings.Count(raw, ".") > 1 || (strings.Contains(raw, ",") && strings.Contains(raw, ".")) {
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

// ParseParoCSV decodes and validates a Paro_por_municipios CSV payload.
func ParseParoCSV(body []byte) (*parsedParo, error) {
	def, _ := DatasetDefFor(KindParo)
	dataLines, err := splitPayloadLines(body, def)
	if err != nil {
		return nil, err
	}
	out := &parsedParo{rows: make([]ParoRow, 0, estRowsFromLines(dataLines))}
	seenMonths := map[string]string{}
	for idx, line := range dataLines {
		lineNo := idx + 3
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, ";")
		if len(fields) != len(def.Headers) {
			return nil, &FormatError{Message: fmt.Sprintf("%s: line %d has %d columns, expected %d", def.Kind, lineNo, len(fields), len(def.Headers))}
		}
		row := ParoRow{
			MonthCode:        cleanTextField(fields[0]),
			MonthName:        cleanTextField(fields[1]),
			CCAACode:         cleanTextField(fields[2]),
			CCAAName:         cleanTextField(fields[3]),
			ProvinceCode:     cleanTextField(fields[4]),
			ProvinceName:     cleanTextField(fields[5]),
			MunicipalityCode: cleanTextField(fields[6]),
			MunicipalityName: cleanTextField(fields[7]),
		}
		if err := validateGeography(def, lineNo, row.MonthCode, row.MonthName, row.CCAACode, row.CCAAName, row.ProvinceCode, row.ProvinceName, row.MunicipalityCode, row.MunicipalityName); err != nil {
			return nil, err
		}
		seenMonths[row.MonthCode] = row.MonthName
		cellTargets := []*CountCell{
			&row.TotalRegisteredUnemployment, &row.MenUnder25, &row.Men25To45, &row.Men45Plus,
			&row.WomenUnder25, &row.Women25To45, &row.Women45Plus,
			&row.Agriculture, &row.Industry, &row.Construction, &row.Services, &row.NoPreviousEmployment,
		}
		for i, target := range cellTargets {
			cell, cerr := parseCountCell(fields[8+i], def, lineNo, 9+i)
			if cerr != nil {
				return nil, cerr
			}
			*target = cell
			if cell.SuppressedLT5 {
				row.SuppressedCells++
			}
		}
		out.suppressed += row.SuppressedCells
		out.rows = append(out.rows, row)
	}
	out.months = sortedMonths(seenMonths)
	return out, nil
}

// ParseContratosCSV decodes and validates a Contratos_por_municipios CSV payload.
func ParseContratosCSV(body []byte) (*parsedContratos, error) {
	def, _ := DatasetDefFor(KindContratos)
	dataLines, err := splitPayloadLines(body, def)
	if err != nil {
		return nil, err
	}
	out := &parsedContratos{rows: make([]ContratosRow, 0, estRowsFromLines(dataLines))}
	seenMonths := map[string]string{}
	for idx, line := range dataLines {
		lineNo := idx + 3
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, ";")
		if len(fields) != len(def.Headers) {
			return nil, &FormatError{Message: fmt.Sprintf("%s: line %d has %d columns, expected %d", def.Kind, lineNo, len(fields), len(def.Headers))}
		}
		row := ContratosRow{
			MonthCode:        cleanTextField(fields[0]),
			MonthName:        cleanTextField(fields[1]),
			CCAACode:         cleanTextField(fields[2]),
			CCAAName:         cleanTextField(fields[3]),
			ProvinceCode:     cleanTextField(fields[4]),
			ProvinceName:     cleanTextField(fields[5]),
			MunicipalityCode: cleanTextField(fields[6]),
			MunicipalityName: cleanTextField(fields[7]),
		}
		if err := validateGeography(def, lineNo, row.MonthCode, row.MonthName, row.CCAACode, row.CCAAName, row.ProvinceCode, row.ProvinceName, row.MunicipalityCode, row.MunicipalityName); err != nil {
			return nil, err
		}
		seenMonths[row.MonthCode] = row.MonthName
		cellTargets := []*CountCell{
			&row.TotalContracts, &row.PermanentContractsMen, &row.TemporaryContractsMen, &row.ConvertedPermanentMen,
			&row.PermanentContractsWomen, &row.TemporaryContractsWomen, &row.ConvertedPermanentWomen,
			&row.Agriculture, &row.Industry, &row.Construction, &row.Services,
		}
		for i, target := range cellTargets {
			cell, cerr := parseCountCell(fields[8+i], def, lineNo, 9+i)
			if cerr != nil {
				return nil, cerr
			}
			*target = cell
			if cell.SuppressedLT5 {
				row.SuppressedCells++
			}
		}
		out.suppressed += row.SuppressedCells
		out.rows = append(out.rows, row)
	}
	out.months = sortedMonths(seenMonths)
	return out, nil
}

func validateGeography(def *DatasetDef, lineNo int, monthCode, monthName, ccaaCode, ccaaName, provinceCode, provinceName, muniCode, muniName string) error {
	if !isSixDigitMonthCode(monthCode) {
		return &FormatError{Message: fmt.Sprintf("%s: line %d: invalid month code %q (expected YYYYMM)", def.Kind, lineNo, truncateForError(monthCode))}
	}
	if monthName == "" {
		return &FormatError{Message: fmt.Sprintf("%s: line %d: empty month name", def.Kind, lineNo)}
	}
	if ccaaCode == "" || ccaaName == "" {
		return &FormatError{Message: fmt.Sprintf("%s: line %d: missing Comunidad Autónoma code or name", def.Kind, lineNo)}
	}
	if provinceCode == "" || provinceName == "" {
		return &FormatError{Message: fmt.Sprintf("%s: line %d: missing province code or name", def.Kind, lineNo)}
	}
	if def.Geometry == "municipality" && (muniCode == "" || muniName == "") {
		return &FormatError{Message: fmt.Sprintf("%s: line %d: missing municipality code or name", def.Kind, lineNo)}
	}
	return nil
}

// ParseGastosCSV decodes and validates a Gastos_Prestaciones CSV payload.
func ParseGastosCSV(body []byte) (*parsedGastos, error) {
	def, _ := DatasetDefFor(KindGastos)
	dataLines, err := splitPayloadLines(body, def)
	if err != nil {
		return nil, err
	}
	out := &parsedGastos{rows: make([]GastosRow, 0, estRowsFromLines(dataLines))}
	seenMonths := map[string]string{}
	for idx, line := range dataLines {
		lineNo := idx + 3
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, ";")
		if len(fields) != len(def.Headers) {
			return nil, &FormatError{Message: fmt.Sprintf("%s: line %d has %d columns, expected %d", def.Kind, lineNo, len(fields), len(def.Headers))}
		}
		row := GastosRow{
			MonthCode:    cleanTextField(fields[0]),
			MonthName:    cleanTextField(fields[1]),
			CCAACode:     cleanTextField(fields[2]),
			CCAAName:     cleanTextField(fields[3]),
			ProvinceCode: cleanTextField(fields[4]),
			ProvinceName: cleanTextField(fields[5]),
		}
		if !isSixDigitMonthCode(row.MonthCode) {
			return nil, &FormatError{Message: fmt.Sprintf("%s: line %d: invalid month code %q (expected YYYYMM)", def.Kind, lineNo, truncateForError(row.MonthCode))}
		}
		if row.MonthName == "" {
			return nil, &FormatError{Message: fmt.Sprintf("%s: line %d: empty month name", def.Kind, lineNo)}
		}
		row.IsTotal = strings.EqualFold(row.CCAAName, "TOTAL")
		if row.IsTotal {
			if row.ProvinceCode != "" || row.ProvinceName != "" {
				return nil, &FormatError{Message: fmt.Sprintf("%s: line %d: TOTAL row must not carry province fields", def.Kind, lineNo)}
			}
		} else if err := validateGeography(def, lineNo, row.MonthCode, row.MonthName, row.CCAACode, row.CCAAName, row.ProvinceCode, row.ProvinceName, "", ""); err != nil {
			return nil, err
		}
		seenMonths[row.MonthCode] = row.MonthName
		cellTargets := []*DecimalCell{
			&row.TotalBenefitExpenditure, &row.ContributoryBenefit, &row.UnemploymentSubsidy,
			&row.ActiveInsertionIncome, &row.AgriculturalCasualSubsidy,
		}
		for i, target := range cellTargets {
			cell, cerr := parseDecimalCell(fields[6+i], def, lineNo, 7+i)
			if cerr != nil {
				return nil, cerr
			}
			*target = cell
		}
		out.rows = append(out.rows, row)
	}
	out.months = sortedMonths(seenMonths)
	return out, nil
}

func estRowsFromLines(lines []string) int {
	if len(lines) > 1000000 {
		return 0
	}
	return len(lines)
}
