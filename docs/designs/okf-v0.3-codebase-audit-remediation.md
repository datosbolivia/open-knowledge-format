# Open Knowledge Format (OKF) v0.3 W3C Meta-Specification, Tool Dispatch & Codebase Remediation

*   **Author:** andreschirinos
*   **Status:** Approved
*   **Date:** 2026-11-18

--------------------------------------------------------------------------------

## Overview

Open Knowledge Format ([`SPEC.md`](../../SPEC.md) v0.3) extends Google's core Markdown-and-YAML knowledge container (Part I, §1–13) into an open **meta-specification and universal knowledge entrypoint** (Part II, §14–18). Its reference Go core ([`src/`](../../src/README.md)) must remain pure Go with minimal external dependencies (`gopkg.in/yaml.v3` only), represent knowledge natively using **W3C Recommendations** (`DCAT v3`, `PROV-O`, `SKOS`, `ODRL 2.2`, `DPV`, `DQV`, `QUDT`, `dcterms`), translate external metadata standards bijectively without data loss via **`W3C + _extras`**, and interact with multimodal data and specialized software by dispatching declarative **CLI, API, and MCP tool contracts** rather than embedding heavy query runtimes.

This design unifies the normative updates to [`SPEC.md`](../../SPEC.md) Part II with the structural remediation of the Go codebase ([`src/`](../../src/README.md)), [`connectors/`](../../connectors/README.md), and documentation. It eliminates duplicated bundle walkers, ZIP extractors, and cross-adapter couplings while wiring cryptographic verification (`eddsa-jcs-2022`), W3C ODRL/DPV governance, lossless multi-standard translation, declarative tool execution, and a single unified `okf` CLI/MCP entrypoint.

## Background & Context

An architectural and codebase audit of [`SPEC.md`](../../SPEC.md) v0.3 and [`src/`](../../src/README.md) identified two root tensions:

1.  **Meta-Specification Identity Drift (`SPEC.md` Part II & `src/domain/`)**:
    *   **Ad-Hoc YAML vs. W3C Native**: Although `SPEC.md` §16.4 names W3C standards as its baseline, §14.2 uses ad-hoc keys (`lineage.sources` duplicating Part I `sources`, `freshness.expires` duplicating `stale_after`, `concept_id` vs `concept_ref`) without a normative JSON-LD/YAML-LD `@context`.
    *   **Broken Lossless Round-Trip (`_extras`)**: `SPEC.md` §16.2.6 promises lossless `FormatTranslatorPort` round-tripping, yet defines no canonical `_extras` container. [`Manifest`](../../src/domain/dataproduct.go) silently drops unrecognized YAML keys on parse, and [`knowledge_export.go`](../../src/domain/knowledge_export.go) exports one-way to CKAN/DCAT while dropping `SKOS`, `Policy`, `Signatures`, `SemanticFields`, and `Lineage.Transformations`.
    *   **Tabular Bias & Missing Tool Dispatch**: `SPEC.md` §14.5 (`OE2`, `OE3`) and `QueryEnginePort` (§16.2.4) assume data interaction means SQL over tables, leaving `okf-cli` ([`dataproduct.go`](../../src/domain/dataproduct.go)) undocumented in `SPEC.md` and tempting the Go core to embed SQL parsers instead of dispatching specialized CLIs (`duckdb`, `gdal`, `Rscript`, `opa`) and APIs (`openapi`, `sparql`, `flight_sql`).
    *   **Split Entrypoints**: Users face two separate binaries—`okf` ([`src/cmd/okf/`](../../src/cmd/okf/README.md)) for authoring/validation and `datamesh` (`src/adapters/inbound/cli/`) for discovery, querying, and MCP serving.

2.  **Disconnected Domain Primitives & Duplicated Subsystems in `src/`**:
    *   **Unconnected Governance & Spoofable Identity**: Query paths (`QueryDataProductUseCase`, `/api/sql`, MCP tools) bypass policy checks; `zero_microdata` sets `MinGroupSize: 0` instead of `5`; and caller JSON DTOs risk unauthenticated privilege escalation if identity fields are deserialized from untrusted input.
    *   **Unverified Signatures & Conflated Trust Tiers**: `ValidateConceptContent` never verifies `signatures[]` over `SHA-256(RFC 8785 JCS(frontmatter \ signatures) + "\n" + raw body)`, while `Signature.Verified` allows producer self-attestation.
    *   **Duplicated Walkers, ZIP Guards, SQL Tokenizer & Adapter Coupling**: Four separate `.md` bundle walkers (`validator.go`, `audit.go`, `graph.go`, `visualize.go`) diverge on `/root.md` links, `README.md` exemptions, `yaml.v3` `time.Time` decoding, and 3-color DFS cycle detection; two ZIP extractors lack pre-trim `..` / `\` / `/` Zip Slip and `io.LimitReader` bounds; `NormalizeSQLCanonical` corrupts string literals and comments; `LLMSTxtCatalogResolver` hardcodes Spanish-only regexes; `GenerateCrossDatasetJoinSQL` swallows empty-match errors; and `parseFlexibleFlags` hoists child script flags in `okf run`.

## Goals & Non-Goals

### Goals

*   **G1 — W3C YAML-LD Canonical Core**: Define an implicit OKF v0.3 JSON-LD `@context` in [`SPEC.md`](../../SPEC.md) mapping readable YAML keys (`title`, `sources`, `generated`, `verified`, `stale_after`, `policy`, `quality`, `skos`, `contracts`) 1:1 to W3C IRIs (`dcterms`, `dcat`, `prov`, `skos`, `odrl`, `dpv`, `dqv`, `qudt`), accepting explicit W3C CURIEs and treating v0.2 duplicates as deprecated aliases.
*   **G2 — Bijective `W3C + _extras` Translation**: Formalize `_extras.<namespace>` plus inline unknown-key preservation (`yaml:",inline"`), and implement pure-Go bidirectional translators (`W3C JSON-LD`, `OKF Markdown`, `Frictionless DataPackage`, `CKAN JSON`, `STAC JSON`, `Schema.org Dataset`, `llms.txt`) plus a `stdin`/`stdout` JSON-LD CLI plugin bridge for XML/binary formats (`ISO 19115`, `SDMX`, `DDI`, `Parquet`).
*   **G3 — Multimodal Data & Declarative Tool Dispatch (`InteractionPort`)**: Support multimodal resource natures (`tabular`, `multidimensional`, `geospatial`, `document`, `graph`, `service_api`, `model`) and specify `okf-cli` / `cwl` / `openapi` contracts dispatched safely without shell interpolation and projected dynamically as MCP tools and `okf exec` commands.
*   **G4 — Single-Dependency Go Core & W3C ODRL 2.2 / DPV Governance**: Keep `gopkg.in/yaml.v3` as the sole external module in [`src/go.mod`](../../src/go.mod); evaluate W3C ODRL 2.2 + DPV natively on actions and contracts, blocking unprivileged raw reads and free-text SQL fail-closed on `zero_microdata` while serving aggregates through sanctioned parameterized contracts (`Attested Computation` §10 / `okf-cli` / API) or external engines (`opa`, `duckdb`).
*   **G5 — Orthogonal Epistemic Trust & Cryptographic Authenticity**: Preserve Part I's three canonical `trust_tier` slugs (`unverified`, `machine-confirmed`, `human-reviewed`) while computing `authenticity_status` (`unsigned`, `self-signed`, `trusted-signer`, `invalid`) via Ed25519 over `SHA-256(RFC 8785 JCS(frontmatter \ signatures) + "\n" + raw UTF-8 body)`.
*   **G6 — Unified `okf` CLI/MCP Entrypoint & DRY Domain Helpers**: Consolidate `translate`, `exec`, `catalog`, `search`, `query`, and `serve` (HTTP + MCP) into `okf` (retaining `datamesh` as a compatibility wrapper), and extract shared pure-Go helpers for bundle graph loading, bounded ZIP member extraction (`OE7`), URL scheme validation (`OE6`), bilingual `llms.txt` parsing, quote-safe SQL canonicalization, 6-form triad validation, strict join SQL errors, and `okf run` flag forwarding.

### Non-Goals

*   Adding CGO dependencies, third-party SQL AST parsers (`xwb1989/sqlparser`), or embedded analytical/GIS engines inside `src/go.mod`.
*   Modifying Part I (Core OKF §1–13) keys or breaking `level-0-core` Markdown bundles.
*   Performing implicit network fetches to `github.com/<user>.keys` during offline `okf validate` (offline validation verifies inline `public_key`, `did:key`, `ssh-ed25519`, and local `trust.yaml` anchors).
*   Rewriting external language SDKs outside this repository.

### Non-Functional Requirements

*   **Security (Fail-Closed)**: Unprivileged `zero_microdata` raw reads and free-text SQL return `ErrPolicyViolation` (`HTTP 403` in `serve.go`); caller `UserIdentity` is never deserialized from untrusted query JSON; CLI tool dispatch uses `exec.CommandContext` argv slices (zero `sh -c` injection); `OE6` blocks non-`http(s)` remote schemes; `OE7` enforces symlink-aware containment and `io.LimitReader` (64 MiB default ceiling) on ZIP members.
*   **Portability & Footprint**: `src/go.mod` retains exclusively `gopkg.in/yaml.v3`; `cmd/okf`, `adapters/inbound/cli`, `cshared`, and `GOOS=js GOARCH=wasm` compile cleanly with zero CGO.
*   **Lossless Fidelity**: Translating $S_1 \rightarrow \text{OKF (W3C + \_extras)} \rightarrow S_1$ across supported JSON/YAML formats preserves 100% of mapped W3C semantics and unmapped source attributes under `_extras.<s1>`.
*   **Backward Compatibility**: Valid `level-0-core` bundles without `signatures[]`, `_extras`, or `contracts[]` produce zero validation errors; `README.md` files inside bundle directories are exempted from `PE1-SYNTAX`.

## Core User Journeys (CUJs)

### CUJ 1: Bijective Multi-Standard Translation (`CKAN` / `STAC` $\leftrightarrow$ `OKF W3C + _extras` $\leftrightarrow$ `DCAT v3` / `Frictionless`)

*   **Given**: A CKAN dataset JSON containing domain fields (`private`, `organization_id`) or a STAC item with `eo:cloud_cover` and `proj:epsg`.
*   **When**: A user or agent runs `okf translate input_ckan.json --from ckan --to okf -o index.md`, then exports `--to dcat` and round-trips `--to ckan`.
*   **Then**: `okf` maps core metadata/paradata into canonical W3C YAML-LD fields, stores unmapped source keys under `_extras.ckan`, emits valid W3C DCAT v3 JSON-LD (preserving extras in extension envelopes), and reconstructs the original CKAN attributes without loss on round-trip.

### CUJ 2: W3C ODRL/DPV `zero_microdata` Governance & Parameterized Tool Dispatch via CLI and MCP

*   **Given**: A bundle dataset declaring `policy: zero_microdata` (or W3C ODRL 2.2 / DPV JSON-LD) alongside a sanctioned `Attested Computation` (§10) or `okf-cli` DuckDB aggregation contract (`odrl:aggregate`, `min_group_size: 5`).
*   **When**: An unauthenticated MCP client or CLI user attempts raw table access / free-text `SELECT *`, and subsequently invokes the sanctioned parameterized contract `okf exec censo:poblacion_por_depto --param anio=2024` (or its projected MCP tool in `okf serve`).
*   **Then**: Raw access and free-text SQL fail closed with `ErrPolicyViolation` (`HTTP 403`), whereas `okf exec` validates parameter types and ODRL `odrl:aggregate` permission, executes the target binary with typed argv flags, and returns the aggregate result with provenance metadata.

### CUJ 3: Orthogonal Cryptographic Verification (`eddsa-jcs-2022`) & Quote-Safe Attestation

*   **Given**: A signed concept (`signatures[]` with `did:key` or `ssh-ed25519`) and an `Attested Computation` containing SQL comments (`--`, `/* ... */`), backtick identifiers, and case-sensitive string literals (`WHERE status = 'delivered'`).
*   **When**: A maintainer runs `okf validate`, `okf visualize`, and `okf attest computations/revenue-ytd.md --sql "..."`.
*   **Then**: `okf validate` verifies the Ed25519 signature over `SHA-256(JCS(frontmatter \ signatures) + "\n" + body)`, `okf visualize` renders both canonical `trust_tier` (`human-reviewed`) and cryptographic `authenticity_status` (`self-signed` or `trusted-signer`), and `okf attest` strips comments without altering `'delivered'`.

### CUJ 4: Child Script Flag Forwarding in `okf run` & Pre-Resolved Graph Navigation in `viz.html`

*   **Given**: An analyst running `okf run connectors/ckan/read_ckan.py --url https://datos.gob.bo --limit 5` and opening a generated `viz.html` containing `/tables/orders.md` and `../computations/revenue-ytd.md#section` links.
*   **When**: `okf run` parses arguments and the user clicks internal Markdown links inside `viz.html`.
*   **Then**: `okf run` forwards `--url` and `--limit` untouched to `read_ckan.py`, and `viz.js` navigates directly to the pre-resolved target concept node in the viewer sidebar.

--------------------------------------------------------------------------------

## Technical Plan (Architecture)

```mermaid
flowchart TD
    subgraph Inbound["Driving Adapters (Unified Entrypoints)"]
        CLI["cmd/okf (Unified CLI: init, validate, audit, diff, attest, translate, exec, catalog, search, query, serve, run)"]
        COMPAT["adapters/inbound/cli (datamesh Compatibility Wrapper + HTTP/MCP Server)"]
        FFI["cshared & wasm (Pure-Go FFI / Browser Bindings)"]
    end

    subgraph App["Application Use Cases (src/usecases/)"]
        INTERACT["Interact & Query UseCases (ODRL Gate + Parameterized Tool/API Dispatch + CSV Preview)"]
        TRANS_UC["Translate UseCase (Bijective W3C + _extras + CLI Translator Bridge)"]
        BUNDLE_UC["Validate, Audit, Graph, Visualize, Diff & Attest UseCases"]
    end

    subgraph Domain["Pure-Go W3C Domain Core (src/domain/ — stdlib + yaml.v3 ONLY)"]
        W3C["W3C YAML-LD Model & Implicit @context (DCAT3, PROV-O, SKOS, DQV, _extras + inline)"]
        ODRL["W3C ODRL 2.2 / DPV Evaluator -> EffectivePolicyProfile"]
        CRYPTO["RFC 8785 JCS + SHA-256 + Ed25519 / did:key / ssh-ed25519 + trust.yaml"]
        SHARED["Shared Primitives: LoadBundleGraph, ExtractZIPMember, ParseLLMSTxtCatalog, TokenizeSQL, ParseTriad"]
        TRANS_DOM["Pure-Go Translators: W3C JSON-LD <-> OKF MD <-> Frictionless <-> CKAN <-> STAC <-> Schema.org"]
    end

    subgraph Outbound["Driven Adapters & External Specialized Software"]
        READERS["Manifests, Resolvers & File/HTTP Storage (OE6/OE7 Enforced)"]
        EXT["External CLIs & APIs (duckdb, gdal, Rscript, opa, OpenAPI, SPARQL, XML/Binary Translators)"]
    end

    CLI --> App
    COMPAT --> App
    FFI --> App
    App --> Domain
    App --> READERS
    INTERACT -->|"Safe argv / HTTP (No Shell)"| EXT
    TRANS_UC -->|"stdin/stdout JSON-LD"| EXT
    READERS --> Domain
```

### 1. Normative `SPEC.md` Part II Evolution (W3C YAML-LD, `_extras`, Multimodal Tool Dispatch)

*   **Implicit `@context` & Vocabulary Unification**: Specify the normative OKF v0.3 JSON-LD context (`https://openknowledgeformat.org/ns/v0.3.jsonld`) in `SPEC.md` §14.2 & §16.4 mapping readable YAML keys (`type` $\rightarrow$ `@type`, `id`/`resource` $\rightarrow$ `@id`, `title` $\rightarrow$ `dcterms:title`, `description` $\rightarrow$ `dcterms:description`, `license` $\rightarrow$ `dcterms:license`, `sources` $\rightarrow$ `prov:wasDerivedFrom`, `generated` $\rightarrow$ `prov:qualifiedGeneration`, `verified` $\rightarrow$ `prov:wasAttributedTo`, `stale_after` $\rightarrow$ `okf:staleAfter`, `policy`/`policies` $\rightarrow$ `odrl:hasPolicy`, `quality` $\rightarrow$ `dqv:hasQualityMeasurement`, `skos`/`exact_match`/`close_match`/`broader` $\rightarrow$ `skos:*`, `contracts` $\rightarrow$ `dcat:conformsTo`). Deprecate `lineage.sources` (in favor of `sources`) and `freshness.expires` (in favor of `stale_after`) while retaining read-time fallback compatibility.
*   **Normative `_extras` Bijective Container**: Define `_extras.<namespace>` in `SPEC.md` §4.1 & §16.4 alongside root-level unknown key preservation so translations across standards preserve unmapped source fields losslessly.
*   **Multimodal Resource Natures & `InteractionPort` (§14.3, §14.5, §16.2)**: Generalize `OE2`/`OE3` and §16.2.4 from SQL-only assumptions to multimodal resource natures (`tabular`, `multidimensional`, `geospatial`, `document`, `graph`, `service_api`, `model`) and specify `okf-cli` / `cwl` / `openapi` / `mcp` tool contracts (`binary`, `subcommand`, typed `inputs`, `outputs`, `action: odrl:read | odrl:aggregate`).

### 2. Bijective `W3C + _extras` Domain Model & Translators

*   **Lossless YAML/JSON-LD Domain Capture**: Extend `Manifest` and `ConceptFrontmatter` in `src/domain/` with `Extras map[string]map[string]interface{}` (`_extras`) and `CustomFields map[string]interface{}` (`yaml:",inline"`) plus W3C CURIE alias normalization on unmarshal/marshal so zero producer or foreign-standard keys are dropped.
*   **Bidirectional Pure-Go Translators & CLI Plugin Protocol**: Implement symmetric `ImportFormat` / `ExportFormat` / `Translate` functions in `src/domain/` for `okf-markdown`, `w3c-jsonld` (DCAT v3 + PROV-O + SKOS + ODRL), `datapackage` (Frictionless), `ckan`, `stac`, `schema-org`, and `llms-txt`. For external XML/binary formats (`iso19115`, `sdmx`, `ddi`, `parquet`), `TranslateUseCase` invokes configured external translator CLIs passing canonical `W3C JSON-LD + _extras` over `stdin`/`stdout`.

### 3. W3C ODRL 2.2 / DPV Governance & Declarative Tool Dispatch (`zero_microdata`)

*   **Single Policy IR (`EffectivePolicyProfile`)**: Compile built-in shorthands (`allow_all`, `zero_microdata` with `MinGroupSize: 5`, `deny`), `GranularPolicy`, and polymorphic W3C ODRL 2.2 / DPV JSON-LD/YAML documents into `EffectivePolicyProfile`. Unresolvable external `PolicySpec.Path`/`Ref` or unsupported engines (`opa`, `xacml` when no external evaluator CLI is configured) fail closed.
*   **Trusted Identity & Action-Level `zero_microdata` Enforcement**: Exclude `UserIdentity` from untrusted caller JSON deserialization (`json:"-"` on public request payloads; identity injected only via trusted host context or verified against `trust.yaml`). On `zero_microdata`, unprivileged callers (`public` / `unverified`) are denied `odrl:read` (raw resource reads, previews, and arbitrary free-text `ExecuteSQL`) fail-closed with `ErrPolicyViolation`, and are permitted `odrl:aggregate` exclusively via sanctioned parameterized contracts (`Attested Computation` §10, `okf-cli`, or `openapi` aggregate operations) or configured external policy/query engines.
*   **Safe Tool & API Dispatcher**: `InteractUseCase` validates declared `CLIInputParam` types (`string`, `integer`, `number`, `boolean`) against contract definitions, binds flags/positional arguments as discrete argv elements into `exec.CommandContext` (never invoking `sh -c`), enforces `OE6` on HTTP service contracts, and exposes bundle contracts as typed MCP tools in `serve.go`.

### 4. Orthogonal Cryptographic Authenticity (`eddsa-jcs-2022`) & Trust Tiers

*   **RFC 8785 JCS + SHA-256 Signing Payload**: Remove `Signature.Verified`. Normalize `yaml.v3`-decoded frontmatter maps (converting `time.Time` to RFC3339 strings and `map[interface{}]interface{}` to `map[string]interface{}`), strip `"signatures"`, serialize via `encoding/json` with `SetEscapeHTML(false)` and UTF-16/lexicographic key sorting + ES6 number formatting, concatenate `"\n"` + exact raw UTF-8 Markdown body bytes after the closing `---` line, and hash with `SHA-256`.
*   **Key Formats & Two-Axis Status**: Support hex public keys, OpenSSH `ssh-ed25519`, and `did:key:z6Mk...` (multibase base58btc Ed25519) with hex or base64 signatures. Keep `trust_tier` strictly in `{unverified, machine-confirmed, human-reviewed}` per Part I §5.3, and compute `authenticity_status` in `{unsigned, self-signed, trusted-signer, invalid}` (matching `trust.yaml` anchors when present; `invalid` or malformed/unverifiable `signatures[]` entries emit validation errors/warnings).

### 5. Shared Domain Primitives, Security Guards & Unified `okf` CLI

*   **Shared Bundle Graph Loader**: Extract pure-Go `SplitConceptDocument`, `ParseFlexibleTimestamp` (handling `time.Time`, RFC3339, and `YYYY-MM-DD`), `ResolveBundleMarkdownLink` (resolving both `/root.md` and relative `../b.md#frag` while skipping `http(s)://`/`mailto:`), and deterministic sorted 3-color DFS `DetectGraphCycles` in `src/domain/`, consumed uniformly by `ValidateBundle`, `AuditBundle`, `BuildGraphAdjacency`, and `VisualizeUseCase` (with `strings.EqualFold` exemption for `index.md`, `log.md`, `README.md`, and Go-side link target pre-resolution for `viz.js`).
*   **Shared Safe ZIP Extractor & `OE6`/`OE7` Guards**: Extract `domain.ExtractZIPMember(zipBytes, rawFragment, maxBytes)` normalizing `\` to `/` *before* prefix trimming, rejecting leading `/` or `..` segments in both `#fragment` and archive entries, and bounding reads via `io.LimitReader`. Enforce `OE6` (`http`/`https` only) before local-path checks in `ValidateConceptContent` (skipping local `os.Stat` when validating remote HTTP URLs) and in runtime HTTP fetchers; enforce `IsPathWithinRoot` on `lineage.transformations[].tool`.
*   **Shared Bilingual `llms.txt` Parser, SQL Tokenizer, Strict Join & CLI Unification**: Move bilingual `ParseLLMSTxtCatalog` (English + Spanish section/parenthetical markers) to `src/domain/catalog.go`; implement quote/backtick/comment-aware `NormalizeSQLCanonical` in `src/domain/sqlsubset.go`; update `GenerateCrossDatasetJoinSQL` to `(string, error)` returning `ErrNoExactCorrespondences`; fix `ValidateTriad` / `ValidateUseCase` missing-file vs `RULE-08` triad disambiguation; update `parseFlexibleFlags` via `fs.Lookup` (`IsBoolFlag()`) and proper `--` / `stopAfterFirstPositional` handling; and mount `translate`, `exec`, `catalog`, `search`, `query`, and `serve` subcommands directly on `cmd/okf`.

## Alternatives Considered

| Criterion | **Chosen: Pure-Go W3C + `_extras` + Declarative Tool Dispatch** | Alt A: Embedded `xwb1989/sqlparser` AST Engine in Go | Alt B: Passive Metadata Spec Only (Zero Tool/MCP Dispatch) | Alt C: Hardcoded Go Adapters per External Software |
| :--- | :--- | :--- | :--- | :--- |
| **`src/go.mod` Dependencies** | **1 (`gopkg.in/yaml.v3`)** | 2+ (adds unmaintained MySQL Vitess fork) | 1 (`gopkg.in/yaml.v3`) | Multiple SDKs / drivers (often CGO) |
| **`WASM` / `C-Shared` Portability** | **100% pure Go, minimal binary** | Larger WASM binary, MySQL dialect mismatch | 100% pure Go | Breaks WASM/C-Shared when CGO drivers enter |
| **Multimodal Data Coverage** | **Tabular, Geo, Docs, Graphs, APIs, Cubes** | Tabular SQL only | Passive links only | Limited to hardcoded Go adapters |
| **`zero_microdata` Safety** | **Fail-closed + parameterized §10 / `opa` / `duckdb`** | Vulnerable to SQL dialect gaps & ungrouped leaks; deadlocks `inmem` | Relies entirely on caller | Uneven per-adapter enforcement |
| **Lossless Standards Bridge** | **Bijective (`W3C + _extras` + CLI plugins)** | Ad-hoc one-way exports | Manual external scripts | High maintenance per format |

*   **Alternative A (Add `github.com/xwb1989/sqlparser` for Free-Text SQL AST Validation)**: Rejected because `xwb1989/sqlparser` parses MySQL dialect (breaking ANSI `"col"` identifiers, DuckDB syntax, and existing `FROM 'censo'` tests), cannot execute aggregates inside `InMemTabularQueryEngine`, and expands `go.mod` while leaving non-tabular data unaddressed. Parameterized contracts (§10 / `okf-cli`) + ODRL action gating enforce `zero_microdata` with zero external libraries.
*   **Alternative B (Passive Specification Without `okf exec` / MCP Projection)**: Rejected because forcing every human or AI agent to manually parse CLI flags and API schemas from prose defeats the goal of making OKF an operational entrypoint to knowledge and tools.
*   **Alternative C (Dedicated Go Adapter Packages per External Tool/Standard)**: Rejected because hardcoding Go packages for GDAL, R, DuckDB, SDMX, and ISO 19115 violates minimalism and couples releases to external tool versions; declarative `okf-cli` contracts and `stdin`/`stdout` JSON-LD translator plugins achieve open extensibility without touching Go core.
*   **Alternative D (Fuse `trust_tier` and `signatures[]` Into One Field)**: Rejected because downgrading unsigned `level-0-core` bundles breaks Google OKF Part I §5.3 compatibility and `viz.js` CSS selectors, whereas trusting self-signed keys as verified human identity conflates payload integrity with signer authority.

## Risks & Limits

*   **External Tool Availability on Host**: `okf exec` and CLI translator plugins (`--via`) depend on the target binary (`duckdb`, `gdalinfo`, `opa`) being installed in `PATH` or declared container/venv. *Mitigation*: Validate binary existence via `exec.LookPath` before execution, return structured `ErrToolNotInstalled` diagnostics with contract metadata, and disallow `okf exec` in WASM builds cleanly.
*   **Breaking Change on Unprivileged `zero_microdata` Free-Text Queries**: Existing callers attempting unauthenticated raw `ExecuteSQL` without `HAVING COUNT(*) >= 5` or against `InMemTabularQueryEngine` on `zero_microdata` datasets will receive `ErrPolicyViolation`. *Mitigation*: Document transition in `SPEC.md` §14.5 `OE3`, provide clear error messages pointing to declared parameterized contracts (`Attested Computation` / `okf-cli`), and update unit tests explicitly.
*   **Archive Memory Exhaustion (Zip Bomb DoS)**: In-memory ZIP extraction can exhaust RAM on crafted archives. *Mitigation*: Enforce a 64 MiB default `io.LimitReader` cap per extracted member in `domain.ExtractZIPMember`.
*   **Base58 `did:key` Decoding Without External Crypto Libs**: `SPEC.md` §14.2 allows `did:key:z6Mk...` multicodec Ed25519 keys. *Mitigation*: Implement a compact (~45-line) pure-Go Base58BTC decoder + `0xed 0x01` multicodec prefix check in `src/domain/crypto.go` tested against standard W3C `did:key` vectors.

--------------------------------------------------------------------------------

## Detailed Implementation Plan

Work is partitioned into **five incremental, buildable, and testable phases**. Every phase leaves `cd src && go test ./...` green.

### Target Scope & File Allowlist

*   **Specification**: [`SPEC.md`](../../SPEC.md) (Modify Part II §14–18)
*   **Domain (`src/domain/`)**:
    *   [`src/domain/w3c_context.go`](../../src/domain/w3c_context.go) (Create — normative `@context` mappings, CURIE normalizer, `_extras` merge/extract helpers)
    *   [`src/domain/bundle_graph.go`](../../src/domain/bundle_graph.go) (Create — `SplitConceptDocument`, `ParseFlexibleTimestamp`, `ResolveBundleMarkdownLink`, deterministic `DetectGraphCycles`, `ExtractZIPMember`)
    *   [`src/domain/dataproduct.go`](../../src/domain/dataproduct.go) (Modify — remove `Signature.Verified`, add `Nature`/`Modality`, `Extras`, `CustomFields` `yaml:",inline"`, `Action` on `Contract`, `AuthenticityStatus`)
    *   [`src/domain/knowledge_export.go`](../../src/domain/knowledge_export.go) (Modify — bijective `TranslateManifest`, `FromDCATJSON`, `ToDCATJSON`, `FromCKANJSON`, `ToCKANDataPackageJSON`, `FromDataPackage`, `ToDataPackage`, `FromSTACJSON`, `ToSTACJSON`, `FromSchemaOrgJSON`, `ToSchemaOrgJSON` preserving `_extras`)
    *   [`src/domain/crypto.go`](../../src/domain/crypto.go) & [`src/domain/crypto_test.go`](../../src/domain/crypto_test.go) (Modify — `CanonicalizeJCS`, `ComputeConceptSigningDigest`, `ParseDIDKeyEd25519`, base64+hex signature support, `VerifyConceptSignatures`, `EvaluateAuthenticityStatus`)
    *   [`src/domain/policy.go`](../../src/domain/policy.go) & [`src/domain/policy_test.go`](../../src/domain/policy_test.go) (Modify — polymorphic W3C ODRL 2.2 / DPV parser & exporter `ParseODRLPolicy` / `ToODRLJSONLD`, `zero_microdata` `MinGroupSize: 5`, action/contract evaluation `EvaluateActionAccess`)
    *   [`src/domain/validator.go`](../../src/domain/validator.go) & [`src/domain/validator_test.go`](../../src/domain/validator_test.go) (Modify — `OE6` before `OE7`, HTTP `filePath` guard, `RULE-05` tool containment, JCS signature check, strict `ValidateTriad` excluding `file://`, `README.md` case-insensitive bundle exemption, shared graph helpers)
    *   [`src/domain/triad.go`](../../src/domain/triad.go) (Modify — attach resolved `Policies` / `EffectivePolicy` metadata on `ResolvedResource`, quote-aware `ExtractTriadsFromSQL`)
    *   [`src/domain/catalog.go`](../../src/domain/catalog.go) (Modify — shared bilingual `ParseLLMSTxtCatalog` covering English & Spanish headings, parentheticals, and hierarchical bullets)
    *   [`src/domain/sqlsubset.go`](../../src/domain/sqlsubset.go) & [`src/domain/query.go`](../../src/domain/query.go) (Modify — quote/backtick/comment-aware `NormalizeSQLCanonical`; `TrustedIdentity` excluded from JSON `json:"-"`)
*   **Ports (`src/ports/`)**:
    *   [`src/ports/inbound/interact.go`](../../src/ports/inbound/interact.go) (Create — `InteractionServicePort` & `TranslationServicePort`)
*   **Use Cases (`src/usecases/`)**:
    *   [`src/usecases/interact_and_translate.go`](../../src/usecases/interact_and_translate.go) & [`src/usecases/interact_and_translate_test.go`](../../src/usecases/interact_and_translate_test.go) (Create — `TranslateUseCase` with `--via` CLI JSON-LD plugin support; `InteractUseCase` safe `exec.CommandContext` argv CLI & `OE6`-checked HTTP/API contract dispatch with ODRL gating)
    *   [`src/usecases/query_dataproduct.go`](../../src/usecases/query_dataproduct.go) & [`src/usecases/multi_catalog_and_query_test.go`](../../src/usecases/multi_catalog_and_query_test.go) (Modify — ODRL policy enforcement across resolved triads, `TableMapping`, and bundle CSVs; fail-closed on unprivileged `zero_microdata` raw/SQL reads; shared `domain.ExtractZIPMember`)
    *   [`src/usecases/diff_and_attest.go`](../../src/usecases/diff_and_attest.go) (Modify — delegate `NormalizeSQLCanonical` to `domain.NormalizeSQLCanonical`)
    *   [`src/usecases/publish_and_semantic_usecase.go`](../../src/usecases/publish_and_semantic_usecase.go) & [`src/usecases/publish_and_semantic_usecase_test.go`](../../src/usecases/publish_and_semantic_usecase_test.go) (Modify — evolve `GenerateCrossDatasetJoinSQL` to `(string, error)` returning `ErrNoExactCorrespondences`)
    *   [`src/usecases/validate.go`](../../src/usecases/validate.go) (Modify — reject missing file-like paths before 6-form triad fallback; preserve `RULE-08-TRIAD-SYNTAX` report on malformed triads)
    *   [`src/usecases/audit.go`](../../src/usecases/audit.go), [`src/usecases/graph.go`](../../src/usecases/graph.go), [`src/usecases/visualize.go`](../../src/usecases/visualize.go), [`src/usecases/assets/viz.js`](../../src/usecases/assets/viz.js), [`src/usecases/assets/viz.css`](../../src/usecases/assets/viz.css), [`src/usecases/add_link_audit_test.go`](../../src/usecases/add_link_audit_test.go), [`src/usecases/visualize_test.go`](../../src/usecases/visualize_test.go) (Modify — shared bundle walker/link/timestamp/DFS helpers, `time.Time` YAML handling, orthogonal `trust_tier` + `authenticity_status` badge, Go-side pre-resolved `internal_links` map for `viz.js`)
*   **Adapters & Entrypoints (`src/adapters/`, `src/cmd/`)**:
    *   [`src/adapters/outbound/manifests/okf_markdown_parser.go`](../../src/adapters/outbound/manifests/okf_markdown_parser.go), [`src/adapters/outbound/manifests/llmstxt_parser.go`](../../src/adapters/outbound/manifests/llmstxt_parser.go), [`src/adapters/outbound/manifests/unified_reader.go`](../../src/adapters/outbound/manifests/unified_reader.go) (Modify — preserve `Policy`/`Policies`/`Extras`, delegate to `domain.ParseLLMSTxtCatalog`, populate `ResolvedResource` policies with `OE6`/`OE7` checks)
    *   [`src/adapters/outbound/resolvers/llmstxt_resolver.go`](../../src/adapters/outbound/resolvers/llmstxt_resolver.go) & [`src/adapters/outbound/resolvers/llmstxt_resolver_test.go`](../../src/adapters/outbound/resolvers/llmstxt_resolver_test.go) (Modify — delegate to `domain.ParseLLMSTxtCatalog` with zero cross-adapter imports)
    *   [`src/adapters/outbound/engine/csv_query_engine.go`](../../src/adapters/outbound/engine/csv_query_engine.go) & [`src/adapters/outbound/engine/csv_query_engine_test.go`](../../src/adapters/outbound/engine/csv_query_engine_test.go) (Modify — delegate ZIP extraction to `domain.ExtractZIPMember`)
    *   [`src/adapters/inbound/cli/serve.go`](../../src/adapters/inbound/cli/serve.go) & [`src/adapters/inbound/cli/main.go`](../../src/adapters/inbound/cli/main.go) (Modify — HTTP `403` + `json.NewEncoder` on `ErrPolicyViolation`, dynamic MCP tool registration for bundle `contracts[]` / `Attested Computation`, export reusable CLI/server handlers for `cmd/okf`)
    *   [`src/adapters/inbound/cshared/exports.go`](../../src/adapters/inbound/cshared/exports.go) & [`src/adapters/inbound/wasm/main_wasm.go`](../../src/adapters/inbound/wasm/main_wasm.go) (Modify — strip untrusted caller identity JSON, handle `(string, error)` on `GenerateCrossDatasetJoinSQL`, expose `DataMeshTranslateManifest`)
    *   [`src/cmd/okf/main.go`](../../src/cmd/okf/main.go) (Modify — `fs.Lookup` boolean detection + `--` / `stopAfterFirstPositional` in `parseFlexibleFlags`; add unified `translate`, `exec`, `catalog`, `search`, `query`, and `serve` subcommands)
*   **Documentation & Contracts**:
    *   [`README.md`](../../README.md), [`connectors/README.md`](../../connectors/README.md), [`connectors/ckan/index.md`](../../connectors/ckan/index.md), [`src/README.md`](../../src/README.md), [`src/domain/README.md`](../../src/domain/README.md), [`src/ports/inbound/README.md`](../../src/ports/inbound/README.md), [`src/usecases/README.md`](../../src/usecases/README.md), [`src/usecases/assets/README.md`](../../src/usecases/assets/README.md), [`src/adapters/outbound/resolvers/README.md`](../../src/adapters/outbound/resolvers/README.md), [`src/adapters/inbound/cli/README.md`](../../src/adapters/inbound/cli/README.md), [`src/cmd/okf/README.md`](../../src/cmd/okf/README.md)

---

### Phase 1: Normative Specification Update (`SPEC.md` Part II)

1.  Update [`SPEC.md`](../../SPEC.md) §14.1–14.3 to define:
    *   The implicit OKF v0.3 JSON-LD `@context` table (`dcterms`, `dcat`, `prov`, `skos`, `odrl`, `dpv`, `dqv`, `qudt`), marking `lineage.sources` and `freshness.expires` as deprecated compatibility aliases for `sources` and `stale_after`.
    *   The normative `_extras.<namespace>` container and root inline extension preservation rule.
    *   Multimodal resource `nature` (`tabular`, `multidimensional`, `geospatial`, `document`, `graph`, `service_api`, `model`) and the normative `okf-cli` / `cwl` / `openapi` Tool & Service Contract schema (`binary`, `subcommand`, `action`, `inputs[]`, `outputs`).
2.  Update [`SPEC.md`](../../SPEC.md) §7, §14.2, §14.5 (`OE2`, `OE3`, `OE6`, `OE7`), §16.2 (`InteractionPort`, `FormatTranslatorPort` CLI plugin protocol), §16.4, and §17.1 (`okf` unified CLI commands & `okf run <script_path> [args...]`).

---

### Phase 2: Pure-Go Domain Core (`W3C + _extras`, Crypto JCS, ODRL/DPV, Shared Helpers)

1.  **W3C Context & `_extras` (`w3c_context.go`, `dataproduct.go`, `knowledge_export.go`)**:
    *   Remove `Signature.Verified`; add `AuthenticityStatus` constants (`AuthUnsigned`, `AuthSelfSigned`, `AuthTrustedSigner`, `AuthInvalid`), `Extras map[string]map[string]interface{}`, and `CustomFields map[string]interface{}` (`yaml:",inline"`).
    *   Normalize W3C CURIE keys (`dcterms:title`, `dcat:distribution`, `prov:wasDerivedFrom`, `odrl:hasPolicy`, etc.) on YAML/JSON decode and implement bijective importers/exporters for `w3c-jsonld`, `okf-markdown`, `datapackage`, `ckan`, `stac`, and `schema-org` preserving `_extras`.
2.  **RFC 8785 JCS + `did:key` + Ed25519 (`crypto.go`)**:
    *   Implement `NormalizeYAMLForJSON`, `CanonicalizeJCS` (`SetEscapeHTML(false)`, sorted keys), `ComputeConceptSigningDigest` returning `sha256.Sum256(append(append(jcsBytes, '\n'), rawBodyBytes...))` (plus raw-payload fallback check only if explicitly flagged, defaulting strictly to `SPEC.md` §7 SHA-256 digest), `ParseDIDKeyEd25519` (Base58BTC + `0xed01`), base64 + hex signature decoding, `VerifyConceptSignatures`, and `EvaluateAuthenticityStatus` against optional trusted keys.
3.  **W3C ODRL 2.2 / DPV Evaluator (`policy.go`)**:
    *   Support polymorphic JSON-LD/YAML unmarshaling for `odrl:Set|Offer|Agreement` (singleton or array `permission`/`prohibition`/`constraint`, string or `{"@id":...}` actions, `dpv:KAnonymity`, `dpv:PersonalData`, `dpv:Purpose`), compiling into `GranularPolicy` / `EffectivePolicyProfile`.
    *   Set `MinGroupSize: 5` on `ParseGranularPolicy("zero_microdata")`. Add `EvaluateActionAccess(profile EffectivePolicyProfile, action string, requestedCols []string)` blocking `odrl:read` and raw SQL on `zero_microdata` for unprivileged identities while allowing `odrl:aggregate` on sanctioned contracts. Update `EvaluateQueryWithProfile` to enforce `MinGroupSize` and quote-aware column/star checks for FFI compatibility.
4.  **Shared Bundle, ZIP, SQL & Catalog Primitives (`bundle_graph.go`, `catalog.go`, `sqlsubset.go`, `validator.go`, `triad.go`)**:
    *   Implement `SplitConceptDocument` (strict line-1 `---` to closing `---` line), `ParseFlexibleTimestamp` (`time.Time`, RFC3339, `2006-01-02`), `ResolveBundleMarkdownLink` (`/root.md` and relative `.md#frag`), sorted 3-color DFS `DetectGraphCycles`, and `ExtractZIPMember` (normalizing `\` -> `/` prior to trimming, rejecting leading `/` and `..`, capping at 64 MiB via `io.LimitReader`).
    *   Implement quote/backtick/comment-aware `NormalizeSQLCanonical` in `sqlsubset.go`.
    *   Move bilingual `ParseLLMSTxtCatalog` (handling English & Spanish headings, `Domain`/`Dominio`, `Resources`/`Recursos`, and hierarchical bullets) into `catalog.go`.
    *   Update `ValidateConceptContent` (`OE6` before `OE7`, skip local `os.Stat` on HTTP `filePath`, `IsPathWithinRoot` on `t.Tool`, `VerifyConceptSignatures` error on invalid/missing-key signatures), `ValidateTriad` (reject `file://` and whitespace violations), and `ValidateBundle` (case-insensitive `README.md` exemption).
    *   *Checkpoint*: `cd src && go test ./domain/...` passes 100%.

---

### Phase 3: Use Cases & Driven Adapters (`Translate`, `Interact`, `Query`, `Audit`, `Visualize`)

1.  **`TranslateUseCase` & `InteractUseCase` (`interact_and_translate.go`)**:
    *   `Translate`: Convert across built-in formats in memory or invoke `--via <plugin_bin>` passing `W3C JSON-LD + _extras` via `stdin`/`stdout` (`exec.CommandContext`).
    *   `Interact`: Resolve target concept/contract, enforce `EvaluateActionAccess` (`odrl:read` vs `odrl:aggregate`), validate typed `CLIInputParam` arguments, and execute either `okf-cli` (`exec.CommandContext` discrete argv, capturing `OKF_PROVENANCE_OUT` when present) or `openapi`/`http` (`OE6`-checked HTTP client).
2.  **`QueryDataProductUseCase` & Outbound Adapters (`query_dataproduct.go`, `unified_reader.go`, `okf_markdown_parser.go`, `llmstxt_resolver.go`, `csv_query_engine.go`)**:
    *   Populate resolved `PolicySpec`s onto `domain.ResolvedResource` inside `UnifiedMetadataReader` (with `OE6`/`OE7` checks, preserving `policy`/`policies`/`_extras` in `okf_markdown_parser.go`). Resolve enclosing bundle `index.md` policies for `TableMapping` and direct local file URIs, failing closed on unresolvable restricted policies or unprivileged `zero_microdata` raw/SQL queries (`ErrPolicyViolation`).
    *   Replace both ZIP extractors with `domain.ExtractZIPMember` (checking raw `#fragment` before trimming `/`).
    *   Update `llmstxt_resolver.go` and `llmstxt_parser.go` to call `domain.ParseLLMSTxtCatalog` directly (zero adapter-to-adapter imports, cleaning unused regex imports).
3.  **`Validate`, `SemanticAlignment`, `Attest`, `Audit`, `Graph`, `Visualize` (`validate.go`, `publish_and_semantic_usecase.go`, `diff_and_attest.go`, `audit.go`, `graph.go`, `visualize.go`, `viz.js`, `viz.css`)**:
    *   `ValidateUseCase.Validate`: Reject missing paths with path hints (`./`, `../`, file extensions) as file-not-found; return `RULE-08-TRIAD-SYNTAX` `ValidationReport` on malformed triad strings.
    *   `GenerateCrossDatasetJoinSQL`: Change signature to `(string, error)` returning `ErrNoExactCorrespondences` when zero `direct_concept_ref` / `skos:exactMatch` / `skos_anchor` correspondences remain.
    *   `AuditBundle` & `BuildGraphAdjacency`: Use `ResolveBundleMarkdownLink`, `ParseFlexibleTimestamp` (avoiding double `StaleNodes` count), and sorted `DetectGraphCycles` (preserving `RULE-12-SELF-REF`).
    *   `VisualizeUseCase` & `viz.js`/`viz.css`: Decode `time.Time` YAML values cleanly, skip `index.md`/`log.md`/`README.md` via `strings.EqualFold`, keep canonical `trust_tier` slugs alongside `authenticity_status` badge styling in `viz.css`, and emit pre-resolved `internal_links: map[string]string` per node so `viz.js` resolves relative and root-relative `.md#frag` links via flat lookup.
    *   *Checkpoint*: `cd src && go test ./usecases/... ./adapters/outbound/...` passes 100%.

---

### Phase 4: Unified `okf` CLI, HTTP/MCP Server & FFI/WASM Adapters

1.  **`serve.go` & `adapters/inbound/cli/main.go`**:
    *   Return HTTP `403 Forbidden` via `json.NewEncoder` when `errors.Is(err, domain.ErrPolicyViolation)` on `/api/sql` and `/mcp`; enforce `OE6` scheme checks on `/proxy` and `read_resource`; dynamically expose bundle `contracts[]` (`okf-cli`, `openapi`) and `Attested Computation` nodes as typed MCP tools (`okf_exec_<slug>`).
2.  **`cmd/okf/main.go`, `cshared/exports.go`, `wasm/main_wasm.go`**:
    *   Update `parseFlexibleFlags` to inspect `fs.Lookup(name)` (`IsBoolFlag()`), consume explicit `"--"` tokens from `nonFlags` while inserting `"--"` between `flags` and `nonFlags`, and honor `stopAfterFirstPositional = true` in `runRun` (updating all 11 callers).
    *   Mount `translate`, `exec`, `catalog`, `search`, `query`, and `serve` subcommands on `cmd/okf/main.go` (keeping `adapters/inbound/cli` `datamesh` as a thin compatibility entrypoint).
    *   Update `cshared/exports.go` and `wasm/main_wasm.go` for `(string, error)` `GenerateCrossDatasetJoinSQL`, untrusted identity stripping, and `DataMeshTranslateManifest`.
    *   *Checkpoint*: Build `okf`, `datamesh`, `cshared`, and `wasm` targets cleanly and pass `cd src && go test ./...`.

---

### Phase 5: Documentation Synchronization & End-to-End Verification

1.  Update [`README.md`](../../README.md), [`connectors/README.md`](../../connectors/README.md), [`connectors/ckan/index.md`](../../connectors/ckan/index.md), and package `README.md` contracts under `src/` to reflect the unified `okf` CLI, `W3C + _extras` translation (`okf translate`), declarative tool dispatch (`okf exec`), orthogonal `authenticity_status` (`TrustVerifierPort` realized via `src/domain/crypto.go`), and `okf run <script_path> [script_args...]`.

### Verification Plan

*   **Unit & Integration Suite**:
    *   `cd src && go test -v -race -count=1 ./...`
    *   Verify bijective round-trips (`CKAN <-> OKF <-> DCAT`, `STAC <-> OKF <-> Frictionless`), Ed25519 + JCS + `did:key` + `ssh-ed25519` verification, ODRL/DPV `zero_microdata` fail-closed raw/SQL rejection + allowed `okf-cli` `odrl:aggregate` execution, Zip Slip/Zip-bomb rejection, `NormalizeSQLCanonical` comment/quote/backtick preservation, and multi-hop cycle / relative link resolution.
*   **Multi-Target Build Matrix**:
    *   `cd src && go build -o ../bin/okf ./cmd/okf && go build -o ../bin/datamesh ./adapters/inbound/cli && go build -buildmode=c-shared -o /tmp/libdatamesh_test.so ./adapters/inbound/cshared && GOOS=js GOARCH=wasm go build -o /tmp/datamesh_test.wasm ./adapters/inbound/wasm`
*   **CLI Smoke Checks (from repo root)**:
    *   `./bin/okf validate bundles/acme_retail`
    *   `./bin/okf validate connectors/ckan`
    *   `./bin/okf translate bundles/acme_retail/tables/orders.md --to dcat`
    *   `./bin/okf run -bundle /tmp/okf_smoke connectors/ckan/read_ckan.py --help`
