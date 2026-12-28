# sepe-cli

Standalone, zero-dependency Go 1.24 CLI and hardened read-only stdio MCP server for Spain's
Public State Employment Service (SEPE) official Open Data CSV portal
(`https://sede.sepe.gob.es/es/portaltrabaja/resources/sede/datos_abiertos/datos/`):

- **Registered unemployment by municipality** (`Paro_por_municipios_<year>_csv.csv`) — monthly rows by sex, age band, and economic sector (2006 onward; ~89,485 rows / ~9.2 MB for 2026).
- **Registered contracts by municipality** (`Contratos_por_municipios_<year>_csv.csv`) — monthly rows by sex, contract type, and economic sector (2006 onward; ~89,485 rows / ~8.8 MB for 2026).
- **Unemployment benefit expenditure by province** (`Gastos_Prestaciones_<year>_csv.csv`) — monthly rows in thousands of euros (2010 onward; ~530 rows / ~45 KB for 2026).

The datasets are published by SEPE under **CC-BY 4.0**
(`http://publications.europa.eu/resource/authority/licence/CC_BY_4_0`), attribution
**Servicio Público de Empleo Estatal - SEPE**. This project is not affiliated with SEPE.

## Features

- **Zero external dependencies**: Go 1.24 standard library only (`CGO_ENABLED=0`, embedded `time/tzdata`, zero `require` lines in `go.mod`).
- **Strictly read-only**: performs keyless HTTP `GET` requests only; **zero disk writes** (no download command, no cache directory, no cookies or sessions).
- **Honest Latin-1 decoding**: SEPE declares `text/csv;charset=UTF-8` while the bytes are Latin-1/Windows-1252; `sepe-cli` decodes them to UTF-8 without external dependencies, validates the exact column headers on line 2 (line 1 is SEPE's banner), and parses semicolon-delimited rows.
- **Statistical suppression honesty**: SEPE masks small counts below 5 as the literal string `"<5"`. Masked cells are never converted to `0`; they keep `raw: "<5"`, `value: null`, and `suppressed_lt5: true`, with an explicit warning and `suppression` metadata (`aggregate_totals_exact: false`).
- **Accent/case-insensitive search**: municipality, province, CCAA, and month filters fold Spanish accents and case (`almeria` matches `Almería`, `febrero` matches `Febrero de 2026`). Names published with the article or qualifier last also match in natural order: `A Coruña` matches `Coruña, A` and `Comunidad de Madrid` matches `Madrid, Comunidad de`. Results keep SEPE's labels unchanged.
- **Common place names**: names that SEPE does not publish are accepted, such as `Vizcaya` (`Bizkaia`), `Euskadi` (`País Vasco`), or `Villarreal` (`Vila-real`). An unknown province or community is an error instead of an empty result, and a municipality filter that matches several towns lists them in a warning.
- **JSON-first CLI with sanitized `--human` mode**: JSON by default; `--human` renders ANSI/C1/BiDi-sanitized output with a `Source:` footer and a loopback notice when `SEPE_BASE_URL` is active; stable exit codes (`0/1/2/3`).
- **Hardened stdio MCP server (`sepe mcp`)**: 4 read-only tools with all four boolean annotations explicit, strict 3-phase handshake, symmetric 2 MiB frame caps, byte-accounted queues, active request-ID reservation through `stdout.Write` completion, whole-frame JSON validation (surrogates, depth 64, duplicate keys, hybrid envelopes), and wire C1/BiDi escaping.

## Installation

Build from source (Go 1.24+):

```bash
CGO_ENABLED=0 go build -o sepe ./cmd/sepe
```

Prebuilt `linux`, `darwin`, and `windows` (`amd64`/`arm64`) binaries are published via GoReleaser.

## CLI Usage

```bash
# Registered unemployment by municipality (JSON by default)
sepe paro --year 2026 --municipio Almeria --mes enero
sepe paro --year 2026 --municipio 04001 --human

# Registered contracts by municipality
sepe contratos --year 2026 --provincia "A Coruña" --limit 20

# Unemployment benefit expenditure by province (thousands of euros; TOTAL rows flagged is_total)
sepe prestaciones --year 2026 --provincia 28
sepe prestaciones --year 2026 --mes 202610 --human

# Offline catalog: schemas, years, URL templates, license metadata (no network I/O)
sepe catalog

# MCP server, version, and help
sepe mcp
sepe version
sepe help paro
```

Dataset commands accept `--year YYYY`, `--provincia TEXT`, `--ccaa TEXT`, `--mes MONTH`,
`--limit N` (default 1000; 0 = unlimited), `--offset N`, and `--human`. `paro` and `contratos` also accept
`--municipio TEXT` (exact numeric code or accent/case-insensitive name substring).
`--mes` accepts a `YYYYMM` code (which must belong to the requested year), a month number
`1..12`, or a Spanish month name.
When more rows match than `--limit` allows, the result has `truncated: true` and a warning;
`matched_rows` always holds the full count, so continue with `--offset`.
`prestaciones` is province-level and rejects `--municipio`.

### Exit Codes

| Code | Meaning |
|---:|---|
| `0` | Success |
| `1` | Upstream, network, TLS, body-cap, data-format, or output write error (or canceled) |
| `2` | Usage, flag, filter, or configuration error (including an unknown province or community and an invalid `SEPE_BASE_URL`) |
| `3` | Dataset or year not found upstream (HTTP 404) |

## MCP Server (`sepe mcp`)

Configure your MCP client to launch the binary over stdio:

```json
{
  "command": "sepe",
  "args": ["mcp"]
}
```

Exposed read-only tools:

- `sepe_paro_municipios` — Query municipal registered unemployment (`year`, `municipio`, `provincia`, `ccaa`, `mes`, `limit`, `offset`).
- `sepe_contratos_municipios` — Query municipal registered contracts (`year`, `municipio`, `provincia`, `ccaa`, `mes`, `limit`, `offset`).
- `sepe_gastos_prestaciones` — Query provincial benefit expenditure in thousands of euros (`year`, `provincia`, `ccaa`, `mes`, `limit`, `offset`).
- `sepe_catalog` — Offline dataset catalog and license metadata (no arguments, no network I/O).

Annotations are explicit booleans: the three data tools declare `readOnlyHint: true`,
`destructiveHint: false`, `idempotentHint: true`, `openWorldHint: true`; `sepe_catalog`
declares `openWorldHint: false`. MCP tool defaults: `limit` 100 (1..1000), `offset` 0.
Successful tool results return one JSON text content block; execution and validation errors
return `isError: true` with a safe `error.code` (`validation_error`, `not_found`,
`data_format_error`, `upstream_blocked`, `upstream_error`, `timeout`, `canceled`).

## Data Source Notes and Limits

- Files are semicolon-delimited yearly bulk CSVs. **Line 1 is a banner** (ignored after a `;;;;` sanity check) and **line 2 is the header** (validated strictly, including SEPE's spacing quirks such as `"Código mes "` and `"Contratos  Agricultura"`).
- Schemas verified live on 2026-12-24: 20 columns for paro, 19 for contratos, 11 for gastos. Live sizes range up to ~10.1 MB (2025 paro), well inside the 32 MiB response cap.
- `Gastos_Prestaciones` values are in **thousands of euros**; older years use integers (`44045`) and recent years a comma decimal separator (`38821,05`). Both `raw` and a parsed numeric `value` are returned.
- Since 2019, `Gastos_Prestaciones` has one `TOTAL` aggregate row per month with empty CA/province codes; it is preserved and flagged `is_total: true`. Files for 2010-2018 have no `TOTAL` rows.
- `Gastos_Prestaciones_2013` carries one extra column. Its March rows split the CCAA name over two columns; the label is rebuilt from other rows of the same file and a warning says so. The file also publishes some wrong codes (Madrid has province code 27 in January and February; La Rioja and Ceuta swap CCAA codes 17 and 18). They are kept as published, so filter 2013 by name; code filters add a warning.
- **Some years are incomplete**: 2013 has only January-April (January-March for gastos), and 2020 stops in November (October for gastos). Any year with fewer than 12 months, including the current one, carries a warning that lists the missing months.
- A file with no data rows, invalid month codes, or months from another year is rejected (exit `1`).
- `--municipio` / `municipio` matches a numeric code (zero padding optional) or a case/accent-insensitive name **substring**; combine with `--mes` to narrow results (for example `Abla` also matches `Villablanca`). When the matching rows belong to several municipalities, a warning lists them with their codes (at most 15), so their counts are not added together by mistake.
- Well-known alternative names select exactly one place, by INE code for municipalities: `Villarreal` returns `Vila-real`, not `Villarreal de Huerva`. When other municipalities contain the same text, a warning names the ones left out; use the full name or the code to get them. `Palma` is not an alias because SEPE publishes `Palma de Mallorca` and 11 other names that contain it.
- An unknown `provincia` or `ccaa` (name or code) is a `validation_error` (exit `2`), even when the requested month is not published either. An unknown `municipio` returns no rows and a specific warning.
- `fetched_at` is the UTC time when the CSV was downloaded. In `sepe mcp` it can be up to 30 minutes old because of the cache.
- Default year is the current year in Europe/Madrid (embedded `time/tzdata`). If SEPE has not published that file yet, as happens every January, the previous year is used and a warning says so. An explicit `--year` never falls back (exit `3`). Available years: paro/contratos 2006+, gastos 2010+, up to the current year.
- Live-verified quirks: `robots.txt` does not disallow the CSV directory; the server sets session cookies that `sepe-cli` never stores or resends.

## Network, Caching, and Security

- Honest `User-Agent: sepe-cli/0.1 (+https://github.com/AbrahamCete/sepe-cli)`; no credentials are ever sent or accepted.
- `SEPE_BASE_URL` is restricted strictly to loopback **origins** (`localhost` in any letter case, `127.0.0.1`, `[::1]`) for local testing; when set it disables proxies (`Proxy: nil`), enforces a `net/netip` loopback-only dialer, and fails closed (exit `2`) when blank, malformed, or non-loopback.
- Bounded in-process CSV cache: **30-minute TTL, max 6 entries, 48 MiB cap**, with singleflight coalescing that shares outcomes without caching errors or canceled owners.
- Redirect guard: strict same-origin (scheme/host/port), exact escaped path, and canonical query parity; at most 4 redirects.
- Rows are parsed one line at a time (4 KiB per line) and only the requested page is kept; CLI output is written in chunks.
- SEPE's front cache sometimes serves a partial copy (HTTP 206) to ordinary requests. It is rejected as a temporary error; try again in about 10 minutes.
- Response body cap: 32 MiB per CSV (applied to decompressed bytes).
- Retry policy: **zero retries** on `403`, `429`, `404`, `500`, `502`, `504`, TLS errors, and decompression errors; **at most one** bounded retry on `503` with a strict `Retry-After` (absent header uses the default delay; blank, conflicting, unparseable, overflow, or `> 5s` fails closed) or transient network errors.
- Diagnostics strip BiDi/control runes first, then redact URLs, credentials, and `Bearer` tokens. The MCP wire encoder escapes C1 controls, BiDi formatting runes, and U+2028/U+2029 as `\uXXXX`.

## Testing

```bash
gofmt -l .
go vet ./...
go test -race -cover -count=1 ./...

# Windows test binaries for every package (hosted CI runs the same loop):
for pkg in ./cmd/sepe ./internal/cli ./internal/mcp ./internal/sepe; do
  name=$(printf '%s' "${pkg#./}" | tr '/' '_')
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o "/tmp/${name}.test.exe" "$pkg"
done

# Opt-in live integration verification against sede.sepe.gob.es (two polite GETs):
SEPE_LIVE=1 go test -v -count=1 -run TestLive ./...
```

## License

MIT License. Copyright (c) 2026 AbrahamCete. Data: Servicio Público de Empleo Estatal - SEPE,
CC-BY 4.0 (`http://publications.europa.eu/resource/authority/licence/CC_BY_4_0`).
