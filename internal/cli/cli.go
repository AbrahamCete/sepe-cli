// Package cli implements the sepe command-line interface.
package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/AbrahamCete/sepe-cli/internal/sepe"
)

// App wires dependencies for CLI command execution.
type App struct {
	Version string
	Client  *sepe.Client
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	RunMCP  func(ctx context.Context, client *sepe.Client, stdin io.Reader, stdout io.Writer) error
}

// Run executes the CLI command and returns a stable exit code (0/1/2/3).
func (a *App) Run(ctx context.Context, args []string) int {
	if a.Client == nil {
		a.Client = sepe.NewClient()
	}
	if a.Version == "" {
		a.Version = "dev"
	}

	if len(args) == 0 {
		if err := writeContext(ctx, a.Stdout, []byte(rootUsage())); err != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", err))
		}
		return ExitOK
	}

	for _, arg := range args {
		if sepe.HasControlChars(arg) {
			return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), &sepe.ValidationError{Message: "arguments must not contain control or formatting characters"})
		}
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "-h", "--help":
		if len(rest) > 0 {
			return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), &sepe.ValidationError{Message: "unexpected arguments after --help; use 'sepe help [command]'"})
		}
		if err := writeContext(ctx, a.Stdout, []byte(rootUsage())); err != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", err))
		}
		return ExitOK

	case "help":
		return a.runHelp(ctx, rest)

	case "version", "--version":
		return a.runVersion(ctx, rest)

	case "paro":
		return a.runDataset(ctx, sepe.KindParo, rest)

	case "contratos":
		return a.runDataset(ctx, sepe.KindContratos, rest)

	case "prestaciones":
		return a.runDataset(ctx, sepe.KindGastos, rest)

	case "catalog":
		return a.runCatalog(ctx, rest)

	case "mcp":
		return a.runMCP(ctx, rest)

	default:
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), &sepe.ValidationError{
			Message: fmt.Sprintf("unknown command %q; run 'sepe help' for usage", sanitizeText(cmd)),
		})
	}
}

type flagSpec struct {
	isBool bool
}

type parsedFlags struct {
	values     map[string]string
	boolValues map[string]bool
	seen       map[string]bool
	positional []string
	wantHelp   bool
}

func parseStrictFlags(args []string, specs map[string]flagSpec) (*parsedFlags, error) {
	pf := &parsedFlags{
		values:     make(map[string]string),
		boolValues: make(map[string]bool),
		seen:       make(map[string]bool),
	}
	endOfFlags := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !endOfFlags && a == "--" {
			endOfFlags = true
			continue
		}
		if endOfFlags || !strings.HasPrefix(a, "-") || a == "-" {
			pf.positional = append(pf.positional, a)
			continue
		}
		if a == "-h" || a == "--help" {
			pf.wantHelp = true
			continue
		}
		if !strings.HasPrefix(a, "--") {
			return nil, &sepe.ValidationError{Message: fmt.Sprintf("unknown flag %q", sanitizeText(a))}
		}

		name := a[2:]
		var val string
		hasEq := false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			val = name[eq+1:]
			name = name[:eq]
			hasEq = true
		}

		spec, ok := specs[name]
		if !ok {
			return nil, &sepe.ValidationError{Message: fmt.Sprintf("unknown flag --%s", sanitizeText(name))}
		}
		if pf.seen[name] {
			return nil, &sepe.ValidationError{Message: fmt.Sprintf("flag --%s must not be repeated", name)}
		}
		pf.seen[name] = true

		if spec.isBool {
			if !hasEq {
				pf.boolValues[name] = true
				continue
			}
			b, err := strconv.ParseBool(val)
			if err != nil {
				return nil, &sepe.ValidationError{Message: fmt.Sprintf("flag --%s expects a boolean value (true or false)", name)}
			}
			pf.boolValues[name] = b
			continue
		}

		if !hasEq {
			if i+1 >= len(args) {
				return nil, &sepe.ValidationError{Message: fmt.Sprintf("flag --%s requires a value", name)}
			}
			i++
			val = args[i]
		}
		if strings.TrimSpace(val) == "" {
			return nil, &sepe.ValidationError{Message: fmt.Sprintf("flag --%s must not be empty", name)}
		}
		pf.values[name] = val
	}
	return pf, nil
}

func (a *App) runHelp(ctx context.Context, args []string) int {
	if len(args) == 0 {
		if err := writeContext(ctx, a.Stdout, []byte(rootUsage())); err != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", err))
		}
		return ExitOK
	}
	if len(args) > 1 {
		return WriteError(ctx, a.Stderr, false, &sepe.ValidationError{Message: "help accepts at most one command name"})
	}
	text, ok := commandUsage(args[0])
	if !ok {
		return WriteError(ctx, a.Stderr, false, &sepe.ValidationError{Message: fmt.Sprintf("unknown help topic %q", sanitizeText(args[0]))})
	}
	if err := writeContext(ctx, a.Stdout, []byte(text)); err != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", err))
	}
	return ExitOK
}

func (a *App) runVersion(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{
		"human": {isBool: true},
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("version")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, pf.boolValues["human"], &sepe.ValidationError{Message: "version accepts no positional arguments"})
	}
	if pf.boolValues["human"] {
		if werr := writeContext(ctx, a.Stdout, []byte(fmt.Sprintf("sepe %s\n", sanitizeText(a.Version)))); werr != nil {
			return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	payload := map[string]string{
		"name":    "sepe",
		"version": a.Version,
	}
	if werr := writeJSON(ctx, a.Stdout, payload); werr != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
	}
	return ExitOK
}

func parseLimitOffsetFlags(pf *parsedFlags) (int, int, error) {
	limit := sepe.DefaultCLILimit
	if pf.seen["limit"] {
		v, err := sepe.ParseStrictBase10Int(pf.values["limit"])
		if err != nil {
			return 0, 0, &sepe.ValidationError{Message: "flag --limit must be a non-negative integer"}
		}
		limit = v
	}
	offset := 0
	if pf.seen["offset"] {
		v, err := sepe.ParseStrictBase10Int(pf.values["offset"])
		if err != nil {
			return 0, 0, &sepe.ValidationError{Message: "flag --offset must be a non-negative integer"}
		}
		offset = v
	}
	return limit, offset, nil
}

func (a *App) runDataset(ctx context.Context, kind sepe.DatasetKind, args []string) int {
	specs := map[string]flagSpec{
		"year":      {},
		"provincia": {},
		"ccaa":      {},
		"mes":       {},
		"limit":     {},
		"offset":    {},
		"human":     {isBool: true},
	}
	supportsMunicipio := kind != sepe.KindGastos
	if supportsMunicipio {
		specs["municipio"] = flagSpec{}
	}
	pf, err := parseStrictFlags(args, specs)
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	cmdName := commandForKind(kind)
	if pf.wantHelp {
		text, _ := commandUsage(cmdName)
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	human := pf.boolValues["human"]
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, human, &sepe.ValidationError{Message: fmt.Sprintf("%s accepts no positional arguments", cmdName)})
	}

	filter := sepe.SearchFilter{
		Municipio: pf.values["municipio"],
		Provincia: pf.values["provincia"],
		CCAA:      pf.values["ccaa"],
		Mes:       pf.values["mes"],
	}
	if pf.seen["year"] {
		year, yerr := sepe.ParseStrictBase10Int(pf.values["year"])
		if yerr != nil {
			return WriteError(ctx, a.Stderr, human, &sepe.ValidationError{Message: "flag --year must be a non-negative integer (YYYY)"})
		}
		if year == 0 {
			// Zero is the library's "use the current year" value, never a real year.
			return WriteError(ctx, a.Stderr, human, &sepe.ValidationError{Message: "flag --year must be a calendar year (YYYY); omit it to use the current year"})
		}
		filter.Year = year
	}
	limit, offset, lerr := parseLimitOffsetFlags(pf)
	if lerr != nil {
		return WriteError(ctx, a.Stderr, human, lerr)
	}
	filter.Limit = limit
	filter.Offset = offset

	switch kind {
	case sepe.KindParo:
		res, qerr := a.Client.QueryParo(ctx, filter)
		if qerr != nil {
			return WriteError(ctx, a.Stderr, human, qerr)
		}
		if human {
			if werr := renderParoHuman(ctx, a.Stdout, res); werr != nil {
				return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
			}
			return ExitOK
		}
		if werr := writeResultJSON(ctx, a.Stdout, &res.ResultMeta, res.Rows); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK

	case sepe.KindContratos:
		res, qerr := a.Client.QueryContratos(ctx, filter)
		if qerr != nil {
			return WriteError(ctx, a.Stderr, human, qerr)
		}
		if human {
			if werr := renderContratosHuman(ctx, a.Stdout, res); werr != nil {
				return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
			}
			return ExitOK
		}
		if werr := writeResultJSON(ctx, a.Stdout, &res.ResultMeta, res.Rows); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK

	case sepe.KindGastos:
		res, qerr := a.Client.QueryGastos(ctx, filter)
		if qerr != nil {
			return WriteError(ctx, a.Stderr, human, qerr)
		}
		if human {
			if werr := renderGastosHuman(ctx, a.Stdout, res); werr != nil {
				return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
			}
			return ExitOK
		}
		if werr := writeResultJSON(ctx, a.Stdout, &res.ResultMeta, res.Rows); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK

	default:
		return WriteError(ctx, a.Stderr, human, &sepe.ValidationError{Message: fmt.Sprintf("unsupported dataset %q", kind)})
	}
}

func commandForKind(kind sepe.DatasetKind) string {
	switch kind {
	case sepe.KindParo:
		return "paro"
	case sepe.KindContratos:
		return "contratos"
	case sepe.KindGastos:
		return "prestaciones"
	default:
		return string(kind)
	}
}

func (a *App) runCatalog(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{
		"human": {isBool: true},
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("catalog")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, pf.boolValues["human"], &sepe.ValidationError{Message: "catalog accepts no positional arguments"})
	}
	res := a.Client.Catalog()
	if pf.boolValues["human"] {
		if werr := renderCatalogHuman(ctx, a.Stdout, &res); werr != nil {
			return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if werr := writeJSON(ctx, a.Stdout, res); werr != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
	}
	return ExitOK
}

func (a *App) runMCP(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("mcp")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, false, &sepe.ValidationError{Message: "mcp accepts no positional arguments"})
	}
	if a.RunMCP == nil {
		return WriteError(ctx, a.Stderr, false, &sepe.ValidationError{Message: "mcp server is not configured"})
	}
	if err := a.RunMCP(ctx, a.Client, a.Stdin, a.Stdout); err != nil {
		return WriteError(ctx, a.Stderr, false, err)
	}
	return ExitOK
}

func rootUsage() string {
	return `sepe — SEPE Open Data CLI (read-only)

Usage:
  sepe <command> [flags]

Commands:
  paro           Registered unemployment by municipality
  contratos      Registered contracts by municipality
  prestaciones   Unemployment benefit expenditure by province (thousands of euros)
  catalog        Offline dataset catalog, schemas, and license metadata
  mcp            Hardened read-only stdio MCP server
  version        Print version
  help [command] Show help for a command

Notes:
  - JSON output is the default; pass --human for sanitized human-readable output.
  - Data: Servicio Público de Empleo Estatal - SEPE, license CC-BY 4.0
    (http://publications.europa.eu/resource/authority/licence/CC_BY_4_0).
  - Counts masked by SEPE as '<5' are never converted to 0.
  - Place names match in published or natural order ("Coruña, A" or "A Coruña").
  - Exit codes: 0 ok, 1 runtime/upstream/data error, 2 usage/config error, 3 not found.
  - Strictly read-only: zero disk writes; HTTP GET requests for CSV files only.
`
}

func commandUsage(cmd string) (string, bool) {
	switch cmd {
	case "paro":
		return `Usage: sepe paro [flags]

Fetch Paro_por_municipios_<year>_csv.csv and filter it locally.

Flags:
  --year YYYY        Dataset year (2006..latest published; default: current year,
                     or the previous one, with a warning, if not published yet)
  --municipio TEXT   Municipality code or accent/case-insensitive name substring
  --provincia TEXT   Province code or accent/case-insensitive name substring
  --ccaa TEXT        Autonomous Community code or accent/case-insensitive name substring
  --mes MONTH        YYYYMM, month number 1..12, or Spanish month name (e.g. enero)
  --limit N          Maximum rows to return (default 1000; 0 = unlimited)
  --offset N         Rows to skip before returning results (default 0)
  --human            Render sanitized human-readable output instead of JSON

Common Spanish and co-official place names are accepted (Vizcaya, Euskadi, Villarreal).
An unknown --provincia or --ccaa is an error (exit 2); an unknown --municipio, or one that
matches several municipalities, adds a warning.
Data: Servicio Público de Empleo Estatal - SEPE, CC-BY 4.0.
Counts masked as '<5' are reported with value=null and suppressed_lt5=true.
`, true
	case "contratos":
		return `Usage: sepe contratos [flags]

Fetch Contratos_por_municipios_<year>_csv.csv and filter it locally.

Flags:
  --year YYYY        Dataset year (2006..latest published; default: current year,
                     or the previous one, with a warning, if not published yet)
  --municipio TEXT   Municipality code or accent/case-insensitive name substring
  --provincia TEXT   Province code or accent/case-insensitive name substring
  --ccaa TEXT        Autonomous Community code or accent/case-insensitive name substring
  --mes MONTH        YYYYMM, month number 1..12, or Spanish month name (e.g. enero)
  --limit N          Maximum rows to return (default 1000; 0 = unlimited)
  --offset N         Rows to skip before returning results (default 0)
  --human            Render sanitized human-readable output instead of JSON

Common Spanish and co-official place names are accepted (Vizcaya, Euskadi, Villarreal).
An unknown --provincia or --ccaa is an error (exit 2); an unknown --municipio, or one that
matches several municipalities, adds a warning.
Data: Servicio Público de Empleo Estatal - SEPE, CC-BY 4.0.
Counts masked as '<5' are reported with value=null and suppressed_lt5=true.
`, true
	case "prestaciones":
		return `Usage: sepe prestaciones [flags]

Fetch Gastos_Prestaciones_<year>_csv.csv (province-level, thousands of euros).

Flags:
  --year YYYY        Dataset year (2010..latest published; default: current year,
                     or the previous one, with a warning, if not published yet)
  --provincia TEXT   Province code or accent/case-insensitive name substring
  --ccaa TEXT        Autonomous Community code or accent/case-insensitive name substring
  --mes MONTH        YYYYMM, month number 1..12, or Spanish month name (e.g. enero)
  --limit N          Maximum rows to return (default 1000; 0 = unlimited)
  --offset N         Rows to skip before returning results (default 0)
  --human            Render sanitized human-readable output instead of JSON

Since 2019, SEPE adds one TOTAL aggregate row per month (is_total=true, empty province
fields); files for 2010-2018 have none.
Common Spanish and co-official place names are accepted (Vizcaya, Euskadi). An unknown
--provincia or --ccaa is an error (exit 2).
Data: Servicio Público de Empleo Estatal - SEPE, CC-BY 4.0.
`, true
	case "catalog":
		return `Usage: sepe catalog [flags]

Print the offline dataset catalog (schemas, years, URL templates, CC-BY 4.0 license).
This command performs no network I/O.

Flags:
  --human            Render sanitized human-readable output instead of JSON
`, true
	case "mcp":
		return `Usage: sepe mcp

Run the hardened read-only MCP server over stdio (newline-delimited JSON-RPC 2.0).
Tools: sepe_paro_municipios, sepe_contratos_municipios, sepe_gastos_prestaciones, sepe_catalog.
No flags are accepted; configure your MCP client with {"command":"sepe","args":["mcp"]}.
`, true
	case "version":
		return `Usage: sepe version [--human]

Print the CLI version.
`, true
	case "help":
		return `Usage: sepe help [command]

Show root usage or help for one command (paro, contratos, prestaciones, catalog, mcp, version).
`, true
	default:
		return "", false
	}
}
