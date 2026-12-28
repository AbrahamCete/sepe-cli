package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/AbrahamCete/sepe-cli/internal/sepe"
)

// sanitizeText removes ANSI escape sequences (CSI/OSC/ESC), ASCII/C1 control chars,
// Unicode BiDi overrides/isolates/marks, and Unicode line/paragraph separators.
func sanitizeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == 0x1b {
			if i+1 < len(runes) {
				next := runes[i+1]
				if next == '[' {
					i += 2
					for i < len(runes) && (runes[i] < 0x40 || runes[i] > 0x7e) {
						i++
					}
					continue
				}
				if next == ']' {
					i += 2
					for i < len(runes) {
						if runes[i] == 0x07 {
							break
						}
						if runes[i] == 0x1b && i+1 < len(runes) && runes[i+1] == '\\' {
							i++
							break
						}
						i++
					}
					continue
				}
				i++
			}
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			if r == '\t' || r == '\n' || r == '\r' {
				b.WriteByte(' ')
			}
			continue
		}
		if r == 0x061c || r == 0x200e || r == 0x200f ||
			(r >= 0x202a && r <= 0x202e) ||
			(r >= 0x2066 && r <= 0x2069) ||
			r == 0x2028 || r == 0x2029 {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// writeContext writes data to w while honoring ctx cancellation so a CLI command
// blocked on an unread stdout/stderr pipe terminates promptly on SIGTERM/SIGINT.
func writeContext(ctx context.Context, w io.Writer, data []byte) error {
	if ctx == nil || ctx.Done() == nil {
		_, err := w.Write(data)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := w.Write(data)
		errCh <- err
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// streamFlushBytes is the pending output size that triggers a write.
const streamFlushBytes = 64 << 10

// streamWriter writes large outputs in chunks so that memory use does not grow with the
// number of rows. The first error is kept and returned by flush.
type streamWriter struct {
	ctx context.Context
	w   io.Writer
	buf []byte
	err error
}

func newStreamWriter(ctx context.Context, w io.Writer) *streamWriter {
	return &streamWriter{ctx: ctx, w: w}
}

func (sw *streamWriter) Write(p []byte) (int, error) {
	if sw.err != nil {
		return 0, sw.err
	}
	sw.buf = append(sw.buf, p...)
	if len(sw.buf) >= streamFlushBytes {
		if err := sw.flush(); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (sw *streamWriter) flush() error {
	if sw.err == nil && len(sw.buf) > 0 {
		sw.err = writeContext(sw.ctx, sw.w, sw.buf)
		sw.buf = sw.buf[:0]
	}
	return sw.err
}

// writeResultJSON writes a dataset result one row at a time. Its output is identical to
// writeJSON applied to the whole result.
func writeResultJSON[T any](ctx context.Context, w io.Writer, meta *sepe.ResultMeta, rows []T) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(struct {
		*sepe.ResultMeta
		Rows []T `json:"rows"`
	}{meta, []T{}}); err != nil {
		return err
	}
	out := newStreamWriter(ctx, w)
	if len(rows) == 0 {
		_, _ = out.Write(escapeJSONDisplayControls(buf.Bytes()))
		return out.flush()
	}
	const emptyTail = "]\n}\n"
	_, _ = out.Write(escapeJSONDisplayControls(bytes.TrimSuffix(buf.Bytes(), []byte(emptyTail))))
	enc.SetIndent("    ", "  ")
	for i := range rows {
		sep := ",\n    "
		if i == 0 {
			sep = "\n    "
		}
		buf.Reset()
		if err := enc.Encode(&rows[i]); err != nil {
			return err
		}
		_, _ = io.WriteString(out, sep)
		if _, err := out.Write(escapeJSONDisplayControls(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))); err != nil {
			return err
		}
	}
	_, _ = io.WriteString(out, "\n  "+emptyTail)
	return out.flush()
}

func writeJSON(ctx context.Context, w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return writeContext(ctx, w, escapeJSONDisplayControls(buf.Bytes()))
}

func fallbackDash(s string) string {
	c := sanitizeText(strings.TrimSpace(s))
	if c == "" {
		return "-"
	}
	return c
}

func formatCountCell(c sepe.CountCell) string {
	if c.SuppressedLT5 {
		return sepe.SuppressionMarker
	}
	if c.Value != nil {
		return strconv.Itoa(*c.Value)
	}
	if strings.TrimSpace(c.Raw) != "" {
		return sanitizeText(c.Raw)
	}
	return "-"
}

func formatDecimalCell(c sepe.DecimalCell) string {
	raw := sanitizeText(strings.TrimSpace(c.Raw))
	if raw == "" {
		return "-"
	}
	return raw
}

func formatLimit(limit int) string {
	if limit == 0 {
		return "unlimited"
	}
	return strconv.Itoa(limit)
}

func writeResultFooter(buf io.Writer, meta *sepe.ResultMeta) {
	if meta.SuppressedCells > 0 {
		fmt.Fprintf(buf, "Suppressed cells: %d (SEPE masks values below %s; value=null, suppressed_lt5=true; never zero; aggregates are not exact)\n", meta.SuppressedCells, sepe.SuppressionMarker)
	}
	for _, w := range meta.Warnings {
		fmt.Fprintf(buf, "Warning: %s\n", sanitizeText(w))
	}
	if meta.LoopbackOverride {
		fmt.Fprintln(buf, "Note: loopback override in effect (SEPE_BASE_URL); data is served locally for testing.")
	}
	fmt.Fprintf(buf, "License: %s (%s)\n", sanitizeText(meta.Source.License), sanitizeText(meta.Source.LicenseURL))
	fmt.Fprintf(buf, "Fetched: %s\n", meta.FetchedAt.Format(time.RFC3339))
	fmt.Fprintf(buf, "Source: %s — %s\n", sanitizeText(meta.Source.Name), sanitizeText(meta.Source.DatasetURL))
}

func writeCommonHeader(buf io.Writer, title string, meta *sepe.ResultMeta) {
	fmt.Fprintf(buf, "%s — %d\n", sanitizeText(title), meta.Year)
	fmt.Fprintf(buf, "Rows: showing %d of %d matched (%d rows in dataset; offset %d; limit %s)\n",
		meta.ReturnedRows, meta.MatchedRows, meta.DatasetRows, meta.Offset, formatLimit(meta.Limit))
	if meta.Truncated {
		fmt.Fprintln(buf, "Status: truncated (more matched rows are available)")
	}
	fmt.Fprintln(buf, strings.Repeat("-", 72))
}

func renderParoHuman(ctx context.Context, w io.Writer, res *sepe.ParoResult) error {
	buf := newStreamWriter(ctx, w)
	writeCommonHeader(buf, "SEPE — Registered unemployment by municipality", &res.ResultMeta)
	if len(res.Rows) == 0 {
		fmt.Fprintln(buf, "(no rows)")
	}
	for _, r := range res.Rows {
		fmt.Fprintf(buf, "%s | %s (%s) | %s (%s) | %s (%s) | total=%s | men<25=%s men25-45=%s men45+=%s | women<25=%s women25-45=%s women45+=%s | agric=%s industry=%s constr=%s services=%s no-prev=%s\n",
			sanitizeText(r.MonthCode),
			sanitizeText(r.MunicipalityName), sanitizeText(r.MunicipalityCode),
			sanitizeText(r.ProvinceName), sanitizeText(r.ProvinceCode),
			sanitizeText(r.CCAAName), sanitizeText(r.CCAACode),
			formatCountCell(r.TotalRegisteredUnemployment),
			formatCountCell(r.MenUnder25), formatCountCell(r.Men25To45), formatCountCell(r.Men45Plus),
			formatCountCell(r.WomenUnder25), formatCountCell(r.Women25To45), formatCountCell(r.Women45Plus),
			formatCountCell(r.Agriculture), formatCountCell(r.Industry), formatCountCell(r.Construction),
			formatCountCell(r.Services), formatCountCell(r.NoPreviousEmployment))
	}
	fmt.Fprintln(buf, strings.Repeat("-", 72))
	writeResultFooter(buf, &res.ResultMeta)
	return buf.flush()
}

func renderContratosHuman(ctx context.Context, w io.Writer, res *sepe.ContratosResult) error {
	buf := newStreamWriter(ctx, w)
	writeCommonHeader(buf, "SEPE — Registered contracts by municipality", &res.ResultMeta)
	if len(res.Rows) == 0 {
		fmt.Fprintln(buf, "(no rows)")
	}
	for _, r := range res.Rows {
		fmt.Fprintf(buf, "%s | %s (%s) | %s (%s) | %s (%s) | total=%s | perm-men=%s temp-men=%s conv-perm-men=%s | perm-women=%s temp-women=%s conv-perm-women=%s | agric=%s industry=%s constr=%s services=%s\n",
			sanitizeText(r.MonthCode),
			sanitizeText(r.MunicipalityName), sanitizeText(r.MunicipalityCode),
			sanitizeText(r.ProvinceName), sanitizeText(r.ProvinceCode),
			sanitizeText(r.CCAAName), sanitizeText(r.CCAACode),
			formatCountCell(r.TotalContracts),
			formatCountCell(r.PermanentContractsMen), formatCountCell(r.TemporaryContractsMen), formatCountCell(r.ConvertedPermanentMen),
			formatCountCell(r.PermanentContractsWomen), formatCountCell(r.TemporaryContractsWomen), formatCountCell(r.ConvertedPermanentWomen),
			formatCountCell(r.Agriculture), formatCountCell(r.Industry), formatCountCell(r.Construction), formatCountCell(r.Services))
	}
	fmt.Fprintln(buf, strings.Repeat("-", 72))
	writeResultFooter(buf, &res.ResultMeta)
	return buf.flush()
}

func renderGastosHuman(ctx context.Context, w io.Writer, res *sepe.GastosResult) error {
	buf := newStreamWriter(ctx, w)
	writeCommonHeader(buf, "SEPE — Unemployment benefit expenditure by province (thousands of euros)", &res.ResultMeta)
	if len(res.Rows) == 0 {
		fmt.Fprintln(buf, "(no rows)")
	}
	for _, r := range res.Rows {
		scope := "province"
		provName := sanitizeText(r.ProvinceName)
		provCode := sanitizeText(r.ProvinceCode)
		ccaaName := sanitizeText(r.CCAAName)
		ccaaCode := sanitizeText(r.CCAACode)
		if r.IsTotal {
			scope = "TOTAL"
			provName = "(all)"
			provCode = "-"
			ccaaName = "TOTAL"
			ccaaCode = "-"
		}
		fmt.Fprintf(buf, "%s | %s (%s) | %s (%s) | %s | total=%s | contributory=%s | subsidy=%s | active-insertion=%s | agrarian=%s\n",
			sanitizeText(r.MonthCode),
			fallbackDash(provName), fallbackDash(provCode),
			fallbackDash(ccaaName), fallbackDash(ccaaCode),
			scope,
			formatDecimalCell(r.TotalBenefitExpenditure),
			formatDecimalCell(r.ContributoryBenefit),
			formatDecimalCell(r.UnemploymentSubsidy),
			formatDecimalCell(r.ActiveInsertionIncome),
			formatDecimalCell(r.AgriculturalCasualSubsidy))
	}
	fmt.Fprintln(buf, "Values are in thousands of euros (miles de euros); decimal comma preserved as published.")
	fmt.Fprintln(buf, strings.Repeat("-", 72))
	writeResultFooter(buf, &res.ResultMeta)
	return buf.flush()
}

func renderCatalogHuman(ctx context.Context, w io.Writer, res *sepe.CatalogResult) error {
	var buf bytes.Buffer
	fmt.Fprintln(&buf, "SEPE Open Data catalog (offline metadata; no network I/O)")
	fmt.Fprintf(&buf, "Portal: %s\n", sanitizeText(res.PortalURL))
	fmt.Fprintf(&buf, "License: %s (%s)\n", sanitizeText(res.License.Name), sanitizeText(res.License.URL))
	for _, ds := range res.Datasets {
		fmt.Fprintln(&buf, strings.Repeat("-", 72))
		fmt.Fprintf(&buf, "Dataset: %s\n", sanitizeText(ds.ID))
		fmt.Fprintf(&buf, "  Name: %s\n", sanitizeText(ds.Name))
		fmt.Fprintf(&buf, "  Description: %s\n", sanitizeText(ds.Description))
		fmt.Fprintf(&buf, "  CLI command: sepe %s\n", sanitizeText(ds.Command))
		fmt.Fprintf(&buf, "  MCP tool: %s\n", sanitizeText(ds.MCPTool))
		fmt.Fprintf(&buf, "  File template: %s\n", sanitizeText(ds.FileTemplate))
		fmt.Fprintf(&buf, "  URL template: %s\n", sanitizeText(ds.URLTemplate))
		fmt.Fprintf(&buf, "  Years: %d..%d (verified through %d)\n", ds.FirstYear, ds.LastVerifiedYear, ds.LastVerifiedYear)
		fmt.Fprintf(&buf, "  Geometry: %s | delimiter: %q | banner line: %d | header line: %d\n", sanitizeText(ds.Geometry), ds.Delimiter, ds.BannerLine, ds.HeaderLine)
		fmt.Fprintf(&buf, "  Encoding: %s\n", sanitizeText(ds.Encoding))
		fmt.Fprintf(&buf, "  Columns (%d):\n", len(ds.Columns))
		for _, c := range ds.Columns {
			fmt.Fprintf(&buf, "    %s <- %q (%s)\n", sanitizeText(c.Key), sanitizeText(c.Header), sanitizeText(c.Type))
		}
		for _, n := range ds.Notes {
			fmt.Fprintf(&buf, "  Note: %s\n", sanitizeText(n))
		}
	}
	fmt.Fprintln(&buf, strings.Repeat("-", 72))
	fmt.Fprintf(&buf, "MCP tools: %s\n", sanitizeText(strings.Join(res.MCPTools, ", ")))
	for _, n := range res.Notes {
		fmt.Fprintf(&buf, "Note: %s\n", sanitizeText(n))
	}
	fmt.Fprintf(&buf, "Source: %s — %s\n", sanitizeText(res.Source), sanitizeText(res.PortalURL))
	fmt.Fprintf(&buf, "License: %s (%s)\n", sanitizeText(res.License.Name), sanitizeText(res.License.URL))
	return writeContext(ctx, w, buf.Bytes())
}
