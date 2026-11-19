# `okf` CLI Entrypoint (`src/cmd/okf`)

## Purpose & Architectural Role

Package `main` ([`main.go`](./main.go)) is the primary command-line entrypoint for the **Open Knowledge Format (OKF/ODKF v0.2) Engine & CLI** (`v0.3.0-dev.2`). It acts as an inbound CLI driving adapter that parses flexible POSIX/Go flags, dispatches subcommands to application use cases in [`src/usecases`](../../usecases/README.md), and formats human-readable or JSON reports to `stdout`/`stderr`.

## Interface

Binary invocation:

```bash
okf <command> [arguments]
```

| Subcommand | Handler (`[file:symbol]`) | Flags | Arguments | Delegated Use Case / Adapter | Description |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `init` | `[main.go:runInit]` | `-title`, `-desc` | `[target_dir]` (default `.`) | `usecases.InitBundle` | Initialize a new OKF v0.2 bundle directory structure (`index.md`, `log.md`, `concepts/sample_dataset.md`). |
| `add` | `[main.go:runAdd]` | `-type` (`concept`), `-title`, `-desc`, `-author`, `-cadence` (`P1M`) | `<concept_path>` | `usecases.AddConcept` | Create a new concept Markdown document with frontmatter template. |
| `link` | `[main.go:runLink]` | `-rel` | `<source.md> <target.md>` | `usecases.LinkConcepts` | Insert a semantic link between two concepts in the knowledge graph. |
| `run` | `[main.go:runRun]` | `-target`, `-json`, `-bundle`, `-report`, `-no-sync`, `-param` (`k=v,...`) | `<script_path> [script_args...]` | `usecases.ExecuteScript` | Execute a pipeline script/notebook, capture `OKF_PROVENANCE_OUT` telemetry, compute SHA-256 provenance, sync `datapackage.yaml` distributions (unless `-no-sync`), optionally write a Markdown report (`-report`), and record execution in `log.md`. |
| `audit` | `[main.go:runAudit]` | `-json` | `[target_dir]` (default `.`) | `usecases.AuditBundle` | Audit bundle for broken links, orphan nodes, circular references, and concept staleness. |
| `graph` | `[main.go:runGraph]` | *(none)* | `[target_dir]` (default `.`) | `usecases.BuildGraphAdjacency` | Extract directed adjacency graph of concepts and semantic relations as indented JSON. |
| `index` | `[main.go:runIndex]` | `-json` | `[target_dir]` (default `.`) | `usecases.GenerateIndex` | Scan bundle and generate/update `index.md` for progressive disclosure. |
| `validate` | `[main.go:runValidate]` | `-json`, `-timeout` (`5`s) | `<target...>` (file, dir, or URL) | `usecases.NewValidateUseCase` | Validate one or more concept documents, bundle directories, or URLs against OKF v0.2 rules. |
| `diff` | `[main.go:runDiff]` | `-json` | `<bundle_v1> <bundle_v2>` | `usecases.DiffBundles` | Classify schema and concept changes between two bundle versions (`PATCH`/`MINOR`/`MAJOR`). |
| `attest` | `[main.go:runAttest]` | `-receipt`, `-sql`, `-param` (`k=v,...`) | `<concept_file.md>` | `usecases.AttestComputation` | Verify an Attested Computation receipt or SQL query and emit a JSON `AttestationVerdict`. |
| `visualize` | `[main.go:runVisualize]` | `-bundle`, `-out`, `-name` | `[bundle_dir]` | `usecases.NewVisualizeUseCase` | Generate a self-contained interactive HTML graph visualization (defaults to `<bundle>/viz.html`). |
| `inspect` | `[main.go:runInspect]` | `-json` | `<target_path>` | `manifests.NewUnifiedMetadataReader`, `domain.ValidateConceptContent`, `usecases.NewValidateUseCase` | Display parsed W3C frontmatter, `authenticity_status`, `_extras` namespaces, SKOS anchors, contracts, resources, and validation status. |
| `translate` | `[main.go:runTranslate]` | `-from` (`auto`), `-to` (`dcat`), `-via`, `-out` | `<input_file_or_->` | `usecases.NewTranslateUseCase` | Bijectively translate manifests across OKF Markdown, W3C DCAT JSON-LD, CKAN, Frictionless, STAC, and Schema.org preserving `_extras` (or via external CLI translator `--via`). |
| `exec` | `[main.go:runExec]` | `-contract`, `-param` (`k=v,...`), `-json` | `<concept_or_triad>` | `usecases.NewInteractUseCase` | Execute a declarative `okf-cli` or `openapi`/`http`/`sparql` contract under W3C ODRL 2.2 / DPV governance. |
| `catalog` | `[main.go:runCatalog]` | *(none)* | `[catalog_url]` | `usecases.NewDiscoverCatalogUseCase` | Discover federated sovereign catalogs (`llms.txt` / W3C DCAT). |
| `search` | `[main.go:runSearch]` | *(none)* | `<keyword> [catalog_url]` | `usecases.NewDiscoverCatalogUseCase` | Search data products across sovereign catalogs by keyword. |
| `query` | `[main.go:runQuery]` | `-filter` (`k=v,...`), `-limit` | `<resource_uri_or_triad>` | `usecases.NewQueryDataProductUseCase` | Query a tabular CSV/TSV resource or triad with column filters and limits. |
| `sql` | `[main.go:runSQL]` | *(none)* | `"<SELECT ...>"` | `usecases.NewQueryDataProductUseCase` | Execute policy-gated SQL subset over canonical triad URIs. |
| `serve` | `[main.go:runServe]` | `-port` (`8000`), `-host` (`127.0.0.1`), `-bundle` (`.`), `-mcp`, `-cors`, `-proxy` | *(none)* | `httpserver.StartServer` | Launch unified HTTP REST, SSRF-guarded CORS proxy, and MCP JSON-RPC 2.0 server with dynamic bundle contract projection. |
| `version` | `[main.go:main]` | `--version`, `-v` | *(none)* | Constant `[main.go:version]` (`0.3.0`) | Print CLI version and specification engine identifier. |
| `help` | `[main.go:printUsage]` | `--help`, `-h` | *(none)* | Built-in usage printer | Print CLI usage summary to `stderr`. |

## Invariants

1. **Flexible Flag Ordering (`[main.go:parseFlexibleFlags]`, `[main.go:isFlagBoolOnSet]`)**: Flags and positional arguments may be interleaved in any order, querying `fs.Lookup(name)` (`IsBoolFlag()`) dynamically instead of a hardcoded list, honoring explicit `--` separators, and stopping flag extraction after `<script_path>` in `okf run` (`stopAfterFirstPositional = true`) so child connector flags (`--url`, `--help`) pass through untouched.
2. **Exit Code Determinism**:
   - Missing required arguments, unknown commands, or failed use case invocations exit with status `1` (`os.Exit(1)`).
   - `okf audit` (`[main.go:runAudit]`) exits `1` when `!report.Passed` (including in `-json` mode).
   - `okf validate` (`[main.go:runValidate]`) iterates across all provided targets and exits `1` if any target errors or reports `!report.Valid`.
   - `okf run` (`[main.go:runRun]`) propagates the underlying script's non-zero exit code (`os.Exit(res.ExitCode)`).
   - `okf attest` (`[main.go:runAttest]`) always emits JSON to `stdout` and exits `1` on error or when `verdict.Verdict` is `"refuted"` or `"error"`.

## Side Effects

- **Process I/O (`[main.go:main]`)**: Reads CLI arguments from `os.Args`; writes structured JSON and standard reports to `os.Stdout`; writes usage text (`[main.go:printUsage]`), `visualize` summary metrics, and error diagnostics to `os.Stderr`; terminates the process via `os.Exit(1)` or `os.Exit(res.ExitCode)`.
- **Filesystem & Subprocess Delegation**: Mutates local bundle files via delegated use cases during `init`, `add`, `link`, `index`, `run`, and `visualize`; spawns external script subprocesses in `run`; performs local file reads or outbound HTTP requests (with configurable `-timeout`, default `5s`) during `validate` and `inspect`.

## Verification

```bash
cd src && go test ./...
cd src && go build ./cmd/okf
```
