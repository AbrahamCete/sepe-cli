// Package sepe implements a strictly read-only client, decoder, and query layer for
// the Spanish Public State Employment Service (SEPE) official Open Data CSV portal.
package sepe

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// DefaultBaseURL is the production SEPE portal origin.
	DefaultBaseURL = "https://sede.sepe.gob.es"
	// DatasetPathPrefix is the public directory that hosts the yearly CSV files.
	DatasetPathPrefix = "/es/portaltrabaja/resources/sede/datos_abiertos/datos/"
	// PortalURL is the human-facing Open Data directory URL.
	PortalURL = DefaultBaseURL + DatasetPathPrefix

	// Attribution is the exact attribution string required by CC-BY 4.0.
	Attribution = "Servicio Público de Empleo Estatal - SEPE"
	// LicenseName is the SPDX-compatible license label declared by datos.gob.es.
	LicenseName = "CC-BY 4.0"
	// LicenseURL is the official EU Publications Office license authority URI.
	LicenseURL = "http://publications.europa.eu/resource/authority/licence/CC_BY_4_0"

	// SuppressionMarker is the literal cell value SEPE uses to mask counts below 5.
	SuppressionMarker = "<5"

	// MaxFilterLen bounds user-supplied text filters in Unicode code points.
	MaxFilterLen = 120
	// MaxLimit bounds the page size accepted by queries.
	MaxLimit = 1_000_000
	// MaxOffset bounds pagination offsets.
	MaxOffset = 1_000_000

	// DefaultCLILimit is the default page size for CLI dataset commands. It covers a full
	// year of the province-level dataset; 0 must be requested explicitly for all rows.
	DefaultCLILimit = 1000
	// DefaultMCPLimit is the default page size for MCP tool calls.
	DefaultMCPLimit = 100
	// MaxMCPToolLimit is the maximum page size accepted by MCP tool calls.
	MaxMCPToolLimit = 1000
)

// Error types. Each maps to a stable CLI exit code and MCP tool error code.
type (
	// ValidationError reports invalid user input, flags, filters, or configuration (exit 2).
	ValidationError struct{ Message string }
	// NotFoundError reports an upstream 404 for a dataset or year (exit 3).
	NotFoundError struct{ Message string }
	// FormatError reports an unexpected upstream CSV layout or cell value (exit 1).
	FormatError struct{ Message string }
	// UpstreamError reports HTTP, TLS, network, or body-cap failures (exit 1).
	UpstreamError struct {
		StatusCode int
		RetryAfter string
		Blocked    bool
		Message    string
	}
)

func (e *ValidationError) Error() string { return e.Message }
func (e *NotFoundError) Error() string   { return e.Message }
func (e *FormatError) Error() string     { return e.Message }
func (e *UpstreamError) Error() string   { return e.Message }

// CountCell preserves SEPE's statistical suppression marker instead of fabricating zeros.
// Value is nil when SuppressedLT5 is true; Raw always keeps the exact upstream token.
type CountCell struct {
	Raw           string `json:"raw"`
	Value         *int   `json:"value"`
	SuppressedLT5 bool   `json:"suppressed_lt5"`
}

// DecimalCell preserves a comma-decimal expenditure value in thousands of euros.
type DecimalCell struct {
	Raw   string   `json:"raw"`
	Value *float64 `json:"value"`
}

// SourceInfo records provenance and license attribution for a fetched dataset.
type SourceInfo struct {
	Name        string `json:"name"`
	PortalURL   string `json:"portal_url"`
	DatasetURL  string `json:"dataset_url"`
	FileName    string `json:"file_name"`
	License     string `json:"license"`
	LicenseURL  string `json:"license_url"`
	Attribution string `json:"attribution"`
}

// LicenseInfo describes the dataset license for the offline catalog.
type LicenseInfo struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Attribution string `json:"attribution"`
	PortalURL   string `json:"portal_url"`
}

// ColumnInfo describes one CSV column and its JSON key.
type ColumnInfo struct {
	Key         string `json:"key"`
	Header      string `json:"header"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
}

// DatasetInfo describes one dataset family in the offline catalog.
type DatasetInfo struct {
	ID               string       `json:"id"`
	Name             string       `json:"name"`
	Command          string       `json:"command"`
	MCPTool          string       `json:"mcp_tool"`
	Description      string       `json:"description"`
	FileTemplate     string       `json:"file_template"`
	URLTemplate      string       `json:"url_template"`
	FirstYear        int          `json:"first_year"`
	LastVerifiedYear int          `json:"last_verified_year"`
	Years            []int        `json:"years"`
	Geometry         string       `json:"geometry"`
	Encoding         string       `json:"encoding"`
	Delimiter        string       `json:"delimiter"`
	BannerLine       int          `json:"banner_line"`
	HeaderLine       int          `json:"header_line"`
	Columns          []ColumnInfo `json:"columns"`
	Notes            []string     `json:"notes,omitempty"`
}

// CatalogResult is the offline dataset inventory (no network I/O).
type CatalogResult struct {
	Source    string        `json:"source"`
	PortalURL string        `json:"portal_url"`
	License   LicenseInfo   `json:"license"`
	Datasets  []DatasetInfo `json:"datasets"`
	MCPTools  []string      `json:"mcp_tools"`
	Notes     []string      `json:"notes,omitempty"`
}

// QueryInfo echoes the applied query parameters.
type QueryInfo struct {
	Year      int    `json:"year"`
	Municipio string `json:"municipio,omitempty"`
	Provincia string `json:"provincia,omitempty"`
	CCAA      string `json:"ccaa,omitempty"`
	Mes       string `json:"mes,omitempty"`
	Offset    int    `json:"offset"`
	Limit     int    `json:"limit"`
}

// MonthInfo identifies a month present in a dataset.
type MonthInfo struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// SuppressionInfo explains how masked counts are represented in the response.
type SuppressionInfo struct {
	Marker               string `json:"marker"`
	Note                 string `json:"note"`
	AggregateTotalsExact bool   `json:"aggregate_totals_exact"`
}

// ResultMeta is the shared metadata block of every dataset result.
type ResultMeta struct {
	Dataset          string           `json:"dataset"`
	Year             int              `json:"year"`
	FetchedAt        time.Time        `json:"fetched_at"` // download time (UTC); the cache may be up to 30 minutes old
	Source           SourceInfo       `json:"source"`
	Query            QueryInfo        `json:"query"`
	LoopbackOverride bool             `json:"loopback_override,omitempty"`
	DatasetRows      int              `json:"dataset_rows"`
	MatchedRows      int              `json:"matched_rows"`
	ReturnedRows     int              `json:"returned_rows"`
	Offset           int              `json:"offset"`
	Limit            int              `json:"limit"`
	Truncated        bool             `json:"truncated"`
	Months           []MonthInfo      `json:"months"`
	SuppressedCells  int              `json:"suppressed_cells"`
	Suppression      *SuppressionInfo `json:"suppression,omitempty"`
	Warnings         []string         `json:"warnings,omitempty"`
	Columns          []ColumnInfo     `json:"columns"`
}

// ParoRow is one municipal registered-unemployment row.
type ParoRow struct {
	MonthCode                   string    `json:"month_code"`
	MonthName                   string    `json:"month_name"`
	CCAACode                    string    `json:"ccaa_code"`
	CCAAName                    string    `json:"ccaa"`
	ProvinceCode                string    `json:"province_code"`
	ProvinceName                string    `json:"province"`
	MunicipalityCode            string    `json:"municipality_code"`
	MunicipalityName            string    `json:"municipality"`
	TotalRegisteredUnemployment CountCell `json:"total_registered_unemployment"`
	MenUnder25                  CountCell `json:"men_under_25"`
	Men25To45                   CountCell `json:"men_25_to_45"`
	Men45Plus                   CountCell `json:"men_45_plus"`
	WomenUnder25                CountCell `json:"women_under_25"`
	Women25To45                 CountCell `json:"women_25_to_45"`
	Women45Plus                 CountCell `json:"women_45_plus"`
	Agriculture                 CountCell `json:"sector_agriculture"`
	Industry                    CountCell `json:"sector_industry"`
	Construction                CountCell `json:"sector_construction"`
	Services                    CountCell `json:"sector_services"`
	NoPreviousEmployment        CountCell `json:"sector_no_previous_employment"`
	SuppressedCells             int       `json:"suppressed_cells"`
}

// ContratosRow is one municipal contracts row.
type ContratosRow struct {
	MonthCode               string    `json:"month_code"`
	MonthName               string    `json:"month_name"`
	CCAACode                string    `json:"ccaa_code"`
	CCAAName                string    `json:"ccaa"`
	ProvinceCode            string    `json:"province_code"`
	ProvinceName            string    `json:"province"`
	MunicipalityCode        string    `json:"municipality_code"`
	MunicipalityName        string    `json:"municipality"`
	TotalContracts          CountCell `json:"total_contracts"`
	PermanentContractsMen   CountCell `json:"permanent_contracts_men"`
	TemporaryContractsMen   CountCell `json:"temporary_contracts_men"`
	ConvertedPermanentMen   CountCell `json:"converted_permanent_contracts_men"`
	PermanentContractsWomen CountCell `json:"permanent_contracts_women"`
	TemporaryContractsWomen CountCell `json:"temporary_contracts_women"`
	ConvertedPermanentWomen CountCell `json:"converted_permanent_contracts_women"`
	Agriculture             CountCell `json:"sector_agriculture"`
	Industry                CountCell `json:"sector_industry"`
	Construction            CountCell `json:"sector_construction"`
	Services                CountCell `json:"sector_services"`
	SuppressedCells         int       `json:"suppressed_cells"`
}

// GastosRow is one provincial unemployment-benefit expenditure row (thousands of euros).
type GastosRow struct {
	MonthCode                 string      `json:"month_code"`
	MonthName                 string      `json:"month_name"`
	CCAACode                  string      `json:"ccaa_code"`
	CCAAName                  string      `json:"ccaa"`
	ProvinceCode              string      `json:"province_code"`
	ProvinceName              string      `json:"province"`
	IsTotal                   bool        `json:"is_total"`
	TotalBenefitExpenditure   DecimalCell `json:"total_benefit_expenditure"`
	ContributoryBenefit       DecimalCell `json:"contributory_benefit_expenditure"`
	UnemploymentSubsidy       DecimalCell `json:"unemployment_subsidy_expenditure"`
	ActiveInsertionIncome     DecimalCell `json:"active_insertion_income_expenditure"`
	AgriculturalCasualSubsidy DecimalCell `json:"agricultural_casual_subsidy_expenditure"`
}

// ParoResult is the response for a registered-unemployment query.
type ParoResult struct {
	ResultMeta
	Rows []ParoRow `json:"rows"`
}

// ContratosResult is the response for a contracts query.
type ContratosResult struct {
	ResultMeta
	Rows []ContratosRow `json:"rows"`
}

// GastosResult is the response for a benefit expenditure query.
type GastosResult struct {
	ResultMeta
	Rows []GastosRow `json:"rows"`
}

// SearchFilter carries validated query parameters for a dataset lookup.
type SearchFilter struct {
	Year      int // 0 selects the current year, or the previous one if not yet published
	Municipio string
	Provincia string
	CCAA      string
	Mes       string
	Limit     int
	Offset    int
}

// HasControlChars reports whether s contains ASCII controls, C1 controls, BiDi overrides,
// BiDi isolates/marks, or Unicode line/paragraph separators.
func HasControlChars(s string) bool {
	for _, r := range s {
		if isControlOrFormatRune(r) {
			return true
		}
	}
	return false
}

func isControlOrFormatRune(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
		r == 0x061c || r == 0x200e || r == 0x200f ||
		(r >= 0x202a && r <= 0x202e) ||
		(r >= 0x2066 && r <= 0x2069) ||
		r == 0x2028 || r == 0x2029
}

// StripControlAndBiDi removes ASCII/C1 controls, BiDi formatting runes, and line separators.
func StripControlAndBiDi(s string) string {
	if !HasControlChars(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if isControlOrFormatRune(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

var (
	reURL        = regexp.MustCompile(`(?i)\bhttps?://[^\s"'<>]+`)
	reAuth       = regexp.MustCompile(`(?i)\bauthorization\s*[:=]\s*[^\r\n,;]+`)
	reBareBearer = regexp.MustCompile(`(?i)\bbearer\s+[^\s,;]+`)
	reBearer     = regexp.MustCompile(`(?i)\b(bearer|token|apikey|api_key|password|secret)\s*[:=]\s*[^\s,;]+`)
)

// RedactSensitive strips control/BiDi runes first so injected formatting cannot split
// secret patterns, then redacts URLs, credentials, and Bearer tokens from diagnostics.
func RedactSensitive(s string) string {
	clean := StripControlAndBiDi(s)
	clean = reURL.ReplaceAllString(clean, "[redacted-url]")
	clean = reAuth.ReplaceAllString(clean, "Authorization=[redacted]")
	clean = reBareBearer.ReplaceAllString(clean, "Bearer=[redacted]")
	clean = reBearer.ReplaceAllString(clean, "$1=[redacted]")
	return strings.TrimSpace(clean)
}

// FoldSearch normalizes Spanish/Latin text for accent- and case-insensitive matching
// (for example "A Coruña" and "a coruna" fold identically). Combining marks and invisible
// format runes are dropped, so decomposed and precomposed accents fold to the same text.
func FoldSearch(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		if unicode.In(r, unicode.Mn, unicode.Cf) {
			continue
		}
		r = foldLatinRune(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// foldInvertedName folds an official name published with its article or qualifier after
// a comma in natural order: "Coruña, A" becomes "a coruna" and "Fondó de les Neus, el/Hondón
// de las Nieves" becomes "el fondo de les neus hondon de las nieves". It returns "" when no
// part of the name is inverted.
func foldInvertedName(name string) string {
	if !strings.Contains(name, ",") {
		return ""
	}
	parts := strings.Split(name, "/")
	for i, part := range parts {
		if head, tail, ok := strings.Cut(part, ","); ok {
			parts[i] = tail + " " + head
		}
	}
	return FoldSearch(strings.Join(parts, "/"))
}

func foldLatinRune(r rune) rune {
	switch r {
	case 'á', 'à', 'ä', 'â', 'ã', 'å':
		return 'a'
	case 'é', 'è', 'ë', 'ê':
		return 'e'
	case 'í', 'ì', 'ï', 'î':
		return 'i'
	case 'ó', 'ò', 'ö', 'ô', 'õ', 'ø':
		return 'o'
	case 'ú', 'ù', 'ü', 'û':
		return 'u'
	case 'ñ':
		return 'n'
	case 'ç':
		return 'c'
	case 'ý', 'ÿ':
		return 'y'
	default:
		return r
	}
}

// ValidateFilterText checks that an optional user filter is valid UTF-8, free of
// control/BiDi characters, bounded in length, and does not fold to an empty string.
func ValidateFilterText(name, val string) (string, error) {
	if !utf8.ValidString(val) {
		return "", &ValidationError{Message: fmt.Sprintf("%s must be valid UTF-8", name)}
	}
	if HasControlChars(val) {
		return "", &ValidationError{Message: fmt.Sprintf("%s must not contain control or formatting characters", name)}
	}
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return "", &ValidationError{Message: fmt.Sprintf("%s must not be empty", name)}
	}
	if utf8.RuneCountInString(trimmed) > MaxFilterLen {
		return "", &ValidationError{Message: fmt.Sprintf("%s exceeds maximum length of %d characters", name, MaxFilterLen)}
	}
	if FoldSearch(trimmed) == "" {
		return "", &ValidationError{Message: fmt.Sprintf("%s must contain at least one letter or digit", name)}
	}
	return trimmed, nil
}

// ParseStrictBase10Int parses an unsigned ASCII base-10 integer (no sign, whitespace,
// hex, or underscores).
func ParseStrictBase10Int(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty integer")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("must be a non-negative base-10 integer")
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 || v > math.MaxInt {
		return 0, errors.New("integer out of range")
	}
	return int(v), nil
}

// ParseExactJSONInt64 parses an exact JSON integer token without accepting floats,
// scientific notation, leading zeros, or leading plus signs.
func ParseExactJSONInt64(raw []byte) (int64, error) {
	b := bytes.Trim(raw, " \t\r\n")
	if len(b) == 0 {
		return 0, errors.New("empty JSON number")
	}
	i := 0
	if b[0] == '-' {
		i = 1
		if len(b) == 1 {
			return 0, errors.New("invalid JSON integer")
		}
	}
	if len(b)-i > 1 && b[i] == '0' {
		return 0, errors.New("leading zeros are not allowed")
	}
	for ; i < len(b); i++ {
		if b[i] < '0' || b[i] > '9' {
			return 0, errors.New("expected exact integer")
		}
	}
	return strconv.ParseInt(string(b), 10, 64)
}

// stripInvisible removes zero-width and other invisible format runes.
func stripInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

func intPtr(n int) *int { return &n }
