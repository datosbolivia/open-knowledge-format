# Open Knowledge Format (OKF) v0.3 Codebase Audit & Enforcement Remediation

*   **Author:** andreschirinos
*   **Status:** Draft
*   **Date:** 2026-11-18

--------------------------------------------------------------------------------

## Overview

Open Knowledge Format (`SPEC.md` v0.3) and its Go reference core (`src/`) define a Markdown-and-YAML convention for datasets, schema contracts, access governance, provenance tracking, cryptographic authorship verification, and static SQL computation attestation. An audit of the Go codebase (`src/`), connectors (`connectors/`), and root documentation shows that several domain primitives exist as isolated functions in `src/domain/` without being connected to active validation, query execution, CLI, and visualization paths, and that existing policy checks rely on bypassable regular expressions rather than a SQL AST and W3C policy evaluator.

By author decision, this design adopts a third-party pure-Go SQL AST parser (`github.com/xwb1989/sqlparser` added to `src/go.mod`, preserving `GOOS=js GOARCH=wasm` and C-Shared compatibility while superseding the single-dependency constraint) paired with a full **W3C ODRL 2.2 + W3C DPV JSON-LD Policy Evaluator** and a **Relational Algebra AST Policy Validator** (`ValidateSQLASTAgainstODRL`) in `src/domain/` (superseding the `concepts_brief.md` decision to downgrade ODRL/DPV). This closes the gap between what the specification and documentation claim and what the Go runtime executes.

## The Problem

Ten verified discrepancies exist between the documented specification/contracts and the implemented Go code:

1.  **Unconnected and Regex-Based Query Policy Enforcement (`src/usecases/query_dataproduct.go`, `src/domain/policy.go`, `src/adapters/inbound/cli/serve.go`)**: `domain.EvaluateQueryAccess` and `domain.EvaluateQueryWithProfile` are exported only through the C-Shared FFI function `DataMeshEvaluatePolicy` and are never called by `QueryDataProductUseCase.ExecuteSQL`, `ExecuteSQLWithOptions`, `Query`, `GET|POST /api/sql`, or MCP tools (`datamesh_sql_query`, `datamesh_query_resource`). Furthermore, `src/domain/policy.go` relies on brittle regular expressions (`aggregateFuncRegex`, `groupByRegex`, `selectStarRegex`, `havingPattern`, word-boundary column checks) that can be bypassed via ungrouped column projections (`SELECT ssn, COUNT(*) FROM users`), scalar subqueries, disjunctive `HAVING` tautologies (`HAVING COUNT(*) >= 5 OR 1=1`), and string literals (`WHERE note = 'COUNT(*) HAVING COUNT(*) >= 5'`). `ParseGranularPolicy("zero_microdata")` also leaves `MinGroupSize: 0` instead of `5` (`SPEC.md` §14.5 `OE3`), and W3C ODRL 2.2 (`http://www.w3.org/ns/odrl.jsonld`) and W3C DPV (`https://w3id.org/dpv#`) policies declared in `PolicySpec` (`type: odrl`, `type: dpv`) are ignored during evaluation.
2.  **Unconnected Signature Verification & Unauthenticated Trust Tiers (`src/domain/validator.go`, `src/domain/dataproduct.go`, `src/usecases/visualize.go`)**: `domain.Signature` retains a `Verified bool` field even though `SPEC.md` §7 removed producer-supplied `verified: true`. `ValidateConceptContent` checks only `sig.Signer` actor format and `sig.SignedAt` timestamp; it never computes the canonical RFC 8785 JCS frontmatter (excluding `signatures`) + `\n` + raw body SHA-256 payload and never invokes `VerifyEd25519Signature` or `ParseOpenSSHEd25519PublicKey`. Meanwhile, `VisualizeUseCase.Generate` sets `trust_tier = "human-reviewed"` solely by checking whether `verified[].by` begins with the unauthenticated string `"human:"`.
3.  **Defective SQL Canonicalization in `okf attest` (`src/usecases/diff_and_attest.go`)**: `NormalizeSQLCanonical` does not remove `--` line comments or `/* ... */` block comments and runs `strings.ToUpper` across the entire query text, mutating case-sensitive single-quoted string literals (`'active'` becomes `'ACTIVE'`).
4.  **Incomplete `OE6` URL Scheme & `OE7` Containment / Zip Slip Guards (`src/domain/validator.go`, `src/usecases/query_dataproduct.go`, `src/adapters/outbound/engine/csv_query_engine.go`)**: `ValidateConceptContent` does not reject `file://`, `ftp://`, `gopher://`, or `javascript:` schemes in `contracts[].ref`, `policies[].ref`, or `sources` (`OE6`). In `RULE-05 / PE5`, `ValidateConceptContent` reads and hashes `filepath.Join(baseDir, t.Tool)` without checking `IsPathWithinRoot(bundleRoot, toolFile)` (`OE7`). In archive query execution, `extractFromZipBytes` and `extractZipEntryInMem` do not reject `#fragment` strings or ZIP member paths containing `..` segments or leading `/`.
5.  **Spanish-Only `LLMSTxtCatalogResolver` (`src/adapters/outbound/resolvers/llmstxt_resolver.go`)**: `discover`, `datamesh catalog`, `datamesh search`, `/api/catalog`, and MCP catalog tools route through `LLMSTxtCatalogResolver`, which hardcodes Spanish-only `\(Dominio:` and `Recursos:` regexes and therefore drops `Domain` and `Resources` metadata from English `/llms.txt` catalogs (including the root `llms.txt` in this repository).
6.  **Triad Validation & Six-Form Drift (`src/usecases/validate.go`, `src/domain/validator.go`, `src/domain/triad.go`)**: `ValidateUseCase.Validate` falls back to `domain.ValidateTriad` only when the target contains `:` or `/`, rejecting Sovereign DNS (`dataset.resource@catalog`) and two-part dot (`dataset.resource`) triads. At the same time, `triadRegex` in `validator.go` rejects two-part dot triads accepted by `domain.ParseTriad`.
7.  **Silent Empty Join SQL (`src/usecases/publish_and_semantic_usecase.go`)**: `GenerateCrossDatasetJoinSQL` returns an empty string `""` instead of failing with an explicit error when zero exact or `skos_anchor` correspondences remain after filtering out `skos:closeMatch`.
8.  **`okf run` Flag Hoisting & Connector Invocation Drift (`src/cmd/okf/main.go`, `connectors/README.md`)**: `parseFlexibleFlags` scans all arguments and hoists every `-` prefixed token into the command's `FlagSet` without stopping at `--` or after `<script_path>`. Passing child flags such as `--url` or `--limit` to `okf run` causes `flag.NewFlagSet("run", flag.ExitOnError)` to fail. Separately, `connectors/README.md` shows `./bin/okf run python3 connectors/ckan/read_ckan.py ...`, which fails because `ExecuteScript` expects `<script_path>` as the first argument.
9.  **Audit, Bundle Validation & Viewer Inconsistencies (`src/usecases/audit.go`, `src/usecases/graph.go`, `src/usecases/visualize.go`, `src/usecases/assets/viz.js`, `src/domain/validator.go`)**: `AuditBundle` checks only 2-node bidirectional cycles (`A <-> B`) rather than general multi-hop directed cycles (`A -> B -> C -> A`), treats `http(s)://...md` links as local paths, and ignores top-level `stale_after`. `VisualizeUseCase` ignores root-relative `/path.md` links when constructing edges, whereas `viz.js` (`rewriteInternalLinks`) intercepts only root-relative `/path.md` links and treats standard relative links (`../computations/revenue-ytd.md`, `blocks.md`) as external links; `VisualizeUseCase` also includes `log.md`/`README.md` as nodes and ignores date-only `stale_after` and `freshness.expires`. `ValidateBundle` fails to exempt `README.md` alongside `index.md` and `log.md`.
10. **Documentation & Export Citation Drift (`README.md`, `src/usecases/README.md`)**: `README.md` instructs installing and running a nonexistent `reference_agent` Python package and lists an unimplemented `TrustVerifierPort` interface. `src/usecases/README.md` omits explicit `[file:symbol]` citations for `AsIsIngestUseCase.ExportCKANDataPackage`, `AuditIssue`, and `AuditSeverity`.

## Goals

*   Replace regex query policy matching in `src/domain/policy.go` with a pure-Go SQL AST parser (`github.com/xwb1989/sqlparser`) and a W3C ODRL 2.2 + W3C DPV JSON-LD policy evaluator (`ValidateSQLASTAgainstODRL`) enforcing relational algebra invariants ($\mathcal{R}_1$–$\mathcal{R}_5$), and wire enforcement into `QueryDataProductUseCase` across CLI, HTTP REST, and MCP servers.
*   Connect Ed25519 signature verification over RFC 8785 JCS canonical frontmatter + body bytes in `ValidateConceptContent`, remove unauthenticated `Signature.Verified` trust flags, and gate elevated viewer trust badges on verified cryptographic signatures.
*   Implement a quote-aware SQL canonicalizer in `NormalizeSQLCanonical` that removes SQL comments without corrupting string literals.
*   Enforce `OE6` remote URL scheme checks (`http`/`https`) and `OE7` bundle-root path containment across `lineage.transformations[].tool` and ZIP archive extraction (`..` and leading `/` rejection).
*   Unify bilingual (`Domain`/`Dominio`, `Resources`/`Recursos`) `/llms.txt` parsing across `manifests` and `resolvers`.
*   Align `ValidateTriad` and `ValidateUseCase.Validate` with all six triad forms supported by `ParseTriad`, and return an explicit error when `GenerateCrossDatasetJoinSQL` has no exact correspondences.
*   Fix `parseFlexibleFlags` in `cmd/okf` to respect `--` and stop hoisting flags after `<script_path>` in `okf run`, and fix `connectors/README.md` invocation examples.
*   Fix multi-hop cycle detection, `http(s)://` link filtering, `stale_after` expiration checks, `README.md` system-file exemption, and relative link resolution in `AuditBundle`, `BuildGraphAdjacency`, `ValidateBundle`, `VisualizeUseCase`, and `viz.js`.
*   Remove legacy `reference_agent` and unimplemented `TrustVerifierPort` claims from `README.md` and add missing symbol citations in `src/usecases/README.md`.

## Non-Goals

*   Adding CGO dependencies or an external DuckDB binary inside `src/` (all Go changes remain pure Go and compatible with `GOOS=js GOARCH=wasm`).
*   Implementing remote GitHub key fetching (`https://github.com/<user>.keys`) inside offline `ValidateConceptContent`; network key retrieval remains optional or explicit while in-band public keys (`public_key` hex or `ssh-ed25519`) verify offline.
*   Rewriting the Python `datamesh-sdk` repository in this plan; scope stays strictly inside `open-knowledge-format`.

## Critical User Journeys (CUJs)

### CUJ 1: W3C ODRL 2.2 / DPV AST-Validated SQL & Tabular Queries via CLI, HTTP, and MCP

*   **Given**: A local or catalog dataset declaring `policy: zero_microdata` (compiling to W3C ODRL 2.2 with `dpv:KAnonymity >= 5`), granular `PIIColumns`/`HiddenColumns` rules, or an explicit W3C ODRL 2.2 / DPV JSON-LD policy.
*   **When**: An unauthenticated user or MCP client runs `datamesh sql`, `POST /api/sql`, `datamesh_sql_query`, or `datamesh_query_resource` submitting `SELECT *`, `SELECT ssn, COUNT(*) FROM t`, a scalar subquery leak, or `GROUP BY dept HAVING COUNT(*) >= 5 OR 1=1`.
*   **Then**: `QueryDataProductUseCase` resolves the dataset's policy into an `ODRLPolicy`, rewrites triad tokens into SQL AST placeholders, parses the query via `github.com/xwb1989/sqlparser`, runs `ValidateSQLASTAgainstODRL`, and rejects the query with `ErrPolicyViolation` before any data leaves the engine.

### CUJ 2: Cryptographic Authorship Validation & Quote-Safe SQL Attestation

*   **Given**: A concept document signed with an Ed25519 key (`signatures[]`) and an Attested Computation containing `--` / `/* ... */` comments and lowercase string literals (`WHERE status = 'delivered'`).
*   **When**: A maintainer runs `okf validate` and `okf attest computations/revenue-ytd.md -sql "..."`.
*   **Then**: `ValidateConceptContent` canonicalizes frontmatter (excluding `signatures`) via RFC 8785 JCS plus `\n` and body bytes, verifies each signature with `VerifyEd25519Signature`, and `NormalizeSQLCanonical` strips comments while keeping `'delivered'` lowercase so attestation matches the sanctioned computation deterministically.

### CUJ 3: Child Flag Forwarding in `okf run` & Working Relative Links in `viz.html`

*   **Given**: An analyst running `./bin/okf run connectors/ckan/read_ckan.py --url https://datos.gob.bo --limit 5` and viewing `bundles/acme_retail/viz.html`.
*   **When**: `okf run` parses flags and `VisualizeUseCase` compiles links into `viz.html`.
*   **Then**: `parseFlexibleFlags` stops hoisting flags at `<script_path>`, forwarding `--url` and `--limit` intact to `read_ckan.py`, and clicking relative links like `../computations/revenue-ytd.md` inside `viz.html` opens the target node in the viewer sidebar rather than opening a broken tab.

## Technical Plan (Architecture)

The remediation adds pure-Go SQL AST parsing (`github.com/xwb1989/sqlparser`) and W3C ODRL 2.2 / DPV policy evaluation into `src/domain/`, connects domain enforcement into the active CLI, HTTP/MCP, query, validation, and visualization workflows, and resolves parser, canonicalizer, and graph-traversal defects.

```text
+-----------------------------------------------------------------------------+
| Driving Adapters (cmd/okf, adapters/inbound/cli, cshared, wasm)             |
| - cmd/okf/main.go: parseFlexibleFlags stops at "--" and after <script_path> |
| - serve.go & cli/main.go: surface ErrPolicyViolation over /api/sql & /mcp   |
+-------------------------------------+---------------------------------------+
                                      |
                                      v
+-----------------------------------------------------------------------------+
| Application Use Cases (src/usecases/)                                       |
| - query_dataproduct.go: enforce EvaluateQueryWithProfile + Zip Slip check   |
| - diff_and_attest.go: quote-aware SQL lexer in NormalizeSQLCanonical        |
| - publish_and_semantic_usecase.go: error on empty exact join correspondences  |
| - validate.go, audit.go, graph.go, visualize.go, assets/viz.js              |
+-------------------------------------+---------------------------------------+
                                      |
          +---------------------------+---------------------------+
          v                                                       v
+-----------------------------------+   +-------------------------------------+
| Pure-Go Domain Core (src/domain/) |   | Outbound Adapters (src/adapters/)   |
| - go.mod: +xwb1989/sqlparser      |   | - engine/csv_query_engine.go:       |
| - odrl_ast_validator.go:          |   |   reject ".." & "/" in ZIP fragments|
|   ODRL 2.2/DPV JSON-LD + AST R1-R5|   | - resolvers/llmstxt_resolver.go:    |
| - policy.go: MinGroupSize=5       |   |   delegate to bilingual LLMSTxtParser|
| - crypto.go: JCS + body payload   |   +-------------------------------------+
| - validator.go: OE6, OE7, JCS sig,|
|   6-form triad, README exempt     |
+-----------------------------------+
```

### 1. W3C ODRL 2.2 / DPV JSON-LD Evaluator & SQL AST Algebraic Policy Validator (`src/go.mod`, `src/domain/odrl_ast_validator.go`, `src/domain/policy.go`, `src/domain/query.go`, `src/usecases/query_dataproduct.go`)

*   **Pre-Parse OKF Triad Placeholder Rewrite (`rewriteTriadsForAST`)**: Before passing SQL to `sqlparser.Parse`, extract OKF triad table tokens (`[catalog:]dataset:resource[#fragment]`, `okf://...`, `<dataset>.<resource>@<catalog>`, quoted `'catalog:dataset:resource'`) via `ExtractTriadsFromSQL` and replace each token with a deterministic SQL identifier placeholder (`__okf_triad_0__`, `__okf_triad_1__`), recording a reverse map `map[string]ResourceTriad`. This allows standard ANSI/MySQL-dialect `github.com/xwb1989/sqlparser` to build an AST without rejecting `:`, `@`, or `#` tokens.
*   **W3C ODRL 2.2 + W3C DPV Policy Model (`src/domain/odrl_ast_validator.go`, `src/domain/policy.go`)**:
    *   Define W3C ODRL 2.2 JSON-LD structures: `ODRLPolicy` (`@context`: `"http://www.w3.org/ns/odrl.jsonld"`, `@type`: `"Set" | "Offer" | "Agreement"`, `uid`, `profile`, `target`, `permission []ODRLRule`, `prohibition []ODRLRule`, `obligation []ODRLRule`), `ODRLRule` (`target`, `assigner`, `assignee`, `action`, `constraint []ODRLConstraint`, `duty []ODRLRule`), and `ODRLConstraint` (`leftOperand`, `operator`, `rightOperand`, `and []ODRLConstraint`, `or []ODRLConstraint`).
    *   Support W3C ODRL 2.2 actions (`odrl:read`, `odrl:aggregate`, `odrl:use`, `odrl:anonymize`) and W3C DPV / OKF constraint operands (`dpv:KAnonymity` / `okf:minGroupSize`, `dpv:DifferentialPrivacy` / `okf:epsilon`, `dpv:PersonalData`, `okf:hiddenColumns`, `okf:hashedColumns`, `okf:rowFilter`, `okf:role`, `okf:trustTier`).
    *   Update `ParseGranularPolicy("zero_microdata")` to default `MinGroupSize: 5`, and compile OKF shorthands (`allow_all`, `zero_microdata`, `deny`), `GranularPolicy`, and external/inline `PolicySpec` (`type: odrl`, `type: dpv`, `path`, `inline`) into a canonical `ODRLPolicy` (`zero_microdata` compiles to an `odrl:Policy` prohibiting `odrl:read` for unprivileged assignees and permitting `odrl:aggregate` constrained by `{leftOperand: "dpv:KAnonymity", operator: "odrl:gteq", rightOperand: 5}`).
*   **Five Relational Algebra AST Invariants (`ValidateSQLASTAgainstODRL`)**:
    *   $\mathcal{R}_1$ (**Read-Only Statement Class**): The parsed `sqlparser.Statement` and all nested statements MUST be `*sqlparser.Select` or `*sqlparser.Union`; any DML/DDL statement (`Insert`, `Update`, `Delete`, `DDL`) is rejected.
    *   $\mathcal{R}_2$ (**Prohibited Attribute & `dpv:PersonalData` Projection/Selection Guard**): Walk every `*sqlparser.ColName` node across `SelectExprs` ($\pi$), `Where` ($\sigma$), `GroupBy` ($\gamma_G$), `Having` ($\sigma_{\text{having}}$), `OrderBy`, `JoinCondition` ($\bowtie$), and `*sqlparser.Subquery` nodes. Reject with `PolicyDeny` if any column matches an `odrl:prohibition` target (`HiddenColumns` or `dpv:PersonalData` / `PIIColumns`). For columns governed by an `odrl:anonymize` / `dpv:Pseudonymisation` duty (`HashedColumns`), verify the `*sqlparser.ColName` appears strictly inside a hash `*sqlparser.FuncExpr` (`SHA256`, `SHA2`, `MD5`, `HASH`).
    *   $\mathcal{R}_3$ (**Aggregation Algebra Invariant under `odrl:aggregate` / `zero_microdata`**): For every `*sqlparser.Select` node (including `UNION` branches and subqueries), reject `*sqlparser.StarExpr` (`SELECT *`), partition `SelectExprs` into aggregate function expressions $F$ (`COUNT`, `SUM`, `AVG`, `MIN`, `MAX`, `MEDIAN`, `STDDEV`, `VARIANCE`, `APPROX_COUNT_DISTINCT`) and non-aggregated column projections $\pi_{\text{raw}}$, require $|F| \ge 1$, and verify $\pi_{\text{raw}} \subseteq G$ where $G$ is the set of grouping columns in `Select.GroupBy` (blocking `SELECT ssn, COUNT(*) FROM users` and scalar subquery leaks).
    *   $\mathcal{R}_4$ (**Conjunctive $k$-Anonymity Cohort Invariant under `dpv:KAnonymity` / `min_group_size` $k > 1$**): Whenever `len(Select.GroupBy) > 0` and $k > 1$, require `Select.Having != nil`, decompose `Select.Having.Expr` across `*sqlparser.AndExpr` conjuncts (rejecting top-level `*sqlparser.OrExpr` unless every disjunct independently satisfies the cohort bound), and verify that at least one conjunct is a `*sqlparser.ComparisonExpr` matching `COUNT(*) >= N` or `COUNT(col) >= N` (or `N <= COUNT(*)`) with integer literal $N \ge k$.
    *   $\mathcal{R}_5$ (**Mandatory Row Filter Invariant**): When an `odrl:constraint` specifies `okf:rowFilter`, verify that each required filter predicate appears as a top-level conjunct in `Select.Where.Expr`.
    *   **Deontic Duties**: Computational duties (`odrl:anonymize`, `odrl:verify` requiring `UserIdentity.Signature`) are enforced on the AST/identity; non-computational ODRL duties (such as `odrl:attribute` or `odrl:compensate`) are returned in `PolicyDecision.Obligations []string` and fail closed when `StrictDuties` is enabled and unacknowledged.
*   **Query Path Wiring (`src/domain/query.go`, `src/usecases/query_dataproduct.go`)**: Add optional `Identity *UserIdentity` and `StrictDuties bool` to `QueryOptions` and `QueryRequest` (defaulting `Identity` to `UserIdentity{Role: "public", TrustTier: "unverified"}` when `nil`). In `QueryDataProductUseCase`, if `triadResolver` implements `outbound.UnifiedMetadataReaderPort` (as `UnifiedMetadataReader` already does), resolve each queried dataset's `DataProduct` before executing the engine (`ExecuteSQLWithOptions` and `Query`) and evaluate `Manifest.Policy` / `Manifest.Policies` under most-restrictive-wins (`deny > zero_microdata > allow_all`) via `ValidateSQLASTAgainstODRL`. For structured `QueryRequest` calls lacking raw SQL, synthesize a SQL projection reflecting `Select`, `Filters`, and `Limit` so `odrl:aggregate` (`zero_microdata`) and `dpv:PersonalData` / `HiddenColumns` protections apply uniformly to `Query()` and `ExecuteSQL()`. Return `fmt.Errorf("%w: %s", domain.ErrPolicyViolation, decision.Reason)` on denial.

### 2. RFC 8785 JCS Frontmatter + Body Signature Verification & Trust Tiers

*   **Schema Cleanup (`src/domain/dataproduct.go`)**: Remove `Verified bool` from `domain.Signature` so producers cannot assert pre-verified status inside frontmatter.
*   **Canonical Signing Payload (`src/domain/crypto.go`)**: Add `CanonicalizeJCS(v interface{}) ([]byte, error)` implementing RFC 8785 deterministic JSON serialization (lexicographically sorted object keys, no extra whitespace, recursive map normalization) and `ComputeConceptSigningPayload(rawContent string) ([]byte, error)`, which splits YAML frontmatter and body, unmarshals frontmatter into `map[string]interface{}`, deletes the `"signatures"` key, canonicalizes the remaining map via `CanonicalizeJCS`, and appends `"\n"` followed by the raw UTF-8 Markdown body bytes. Add `VerifyConceptSignatures(rawContent string, sigs []Signature) []error` supporting hex Ed25519 keys (`VerifyEd25519Signature`) and OpenSSH `ssh-ed25519` public keys (`ParseOpenSSHEd25519PublicKey`).
*   **Validator & Viewer Integration (`src/domain/validator.go`, `src/usecases/visualize.go`)**: Inside `ValidateConceptContent`, when `fm.Signatures` is non-empty and `sig.PublicKey` + `sig.Signature` are provided, call `VerifyConceptSignatures(content, fm.Signatures)` and emit `PE5-SIGNATURE-INVALID` (`SeverityError`) if verification fails. Update `VisualizeUseCase.Generate` so `"human-reviewed"` is assigned only when a `verified` entry exists AND either at least one cryptographically valid `signatures[]` entry is present or the verification record explicitly records an offline cryptographic/peer-review check, downgrading unauthenticated `human:` strings to `"unverified"` or `"machine-confirmed (unauthenticated claim)"` with an explicit warning badge.

### 3. Quote-Aware Lexer in `NormalizeSQLCanonical` (`src/usecases/diff_and_attest.go`)

*   Replace the naive `strings.Fields` + `strings.ToUpper` pipeline in `NormalizeSQLCanonical` with a single-pass character state machine:
    *   Outside quotes: skip `-- ...` until `\n` (or EOF) and `/* ... */` block comments (emitting a single space separator where needed); collapse runs of whitespace to a single ASCII space; uppercase ASCII identifier/keyword characters.
    *   Inside `'...'` single-quoted string literals (handling SQL `''` escaped quotes) and `"..."` delimited identifiers (handling `""` escapes): preserve exact characters, whitespace, and case verbatim.
    *   Trim leading/trailing whitespace and any trailing `;` after scanning.

### 4. `OE6` URL Scheme Guard & `OE7` Tool Containment / Zip Slip Prevention

*   **Remote Scheme Guard (`src/domain/validator.go`)**: Add `validateRemoteScheme(rawURL, filePath, fieldLabel string, report *ValidationReport)` permitting only `https` and `http` schemes for remote URLs in `contracts[].ref`, `policies[].ref`, and `sources` entries, emitting `OE6-INVALID-SCHEME` (`SeverityError`) on `file://`, `ftp://`, `gopher://`, or `javascript:`.
*   **Tool Path Containment (`src/domain/validator.go`)**: In `RULE-05 / PE5` (`ValidateConceptContent`), check `validateLocalPathContainment(t.Tool, filePath, report, "PE5-TOOL-NOT-FOUND", "Transformation tool")` and ensure `IsPathWithinRoot(bundleRoot, toolFile)` holds before opening and hashing `toolFile`.
*   **Zip Slip Prevention (`src/usecases/query_dataproduct.go`, `src/adapters/outbound/engine/csv_query_engine.go`)**: Add a shared guard rejecting any `#fragment` or ZIP archive `f.Name` whose slash-normalized path begins with `/` or contains `..` as a path segment before matching or extracting archive members.

### 5. Unified Bilingual `llms.txt` Parsing (`src/adapters/outbound/resolvers/llmstxt_resolver.go`)

*   Replace the duplicated Spanish-only `parseLLMSTxt` parser in `LLMSTxtCatalogResolver` with a call to `manifests.NewLLMSTxtParser().ParseCatalog([]byte(content), sourceURL)` (note `resolvers` imports `domain` and stdlib while `manifests` imports `domain` and `ports/outbound`, so importing `manifests` introduces zero package cycles). This ensures `(Dominio|Domain)` and `(Recursos|Resources)` extraction and cleaning behave identically across `DiscoverCatalogUseCase`, `UnifiedMetadataReader`, CLI, and MCP.

### 6. Six-Form Triad Validation (`src/domain/validator.go`, `src/usecases/validate.go`)

*   Update `ValidateTriad` in `src/domain/validator.go` to delegate directly to `ParseTriad` (after `unwrapOuterQuotes`) combined with checking `!knownFileExtensions[triad.Resource]` for bare two-part dot references, aligning validation with all 6 forms in `src/domain/triad.go`.
*   Update `ValidateUseCase.Validate` in `src/usecases/validate.go` so that whenever `os.Stat(trimmed)` fails for a non-HTTP target, if `domain.ParseTriad(trimmed)` succeeds (covering `:`, `/`, `@`, `okf://`, `odkf://`, `datamesh://`, and `dataset.resource`), it returns `domain.ValidateTriad(trimmed)` rather than checking only `:` or `/`.

### 7. Fail-Fast Cross-Dataset Join SQL (`src/usecases/publish_and_semantic_usecase.go`, `src/adapters/inbound/cshared/exports.go`)

*   Add `ErrNoExactCorrespondences` in `src/usecases/publish_and_semantic_usecase.go`. Add `GenerateCrossDatasetJoinSQLStrict(...) (string, error)` returning `ErrNoExactCorrespondences` whenever zero non-`closeMatch` correspondences remain after filtering, and return that error through FFI `DataMeshGenerateCrossDatasetJoinSQL` so callers never receive an empty string silently. Keep `GenerateCrossDatasetJoinSQL` calling the strict helper (or returning empty only if explicitly deprecated) after updating `publish_and_semantic_usecase_test.go`.

### 8. `okf run` Argument Forwarding & Connector Examples (`src/cmd/okf/main.go`, `connectors/README.md`)

*   Update `parseFlexibleFlags(fs *flag.FlagSet, args []string, stopAfterFirstPositional bool)`:
    *   Stop scanning for flags upon encountering `"--"` and pass all tokens after `"--"` as positional arguments.
    *   For `okf run`, set `stopAfterFirstPositional = true` so the first non-flag token (`<script_path>`) terminates `okf` flag hoisting and all trailing flags (`--url`, `--limit`, `--package-id`, `--out`) flow unchanged into `params.Args`.
*   Update `connectors/README.md` examples from `./bin/okf run python3 connectors/ckan/read_ckan.py ...` to `./bin/okf run connectors/ckan/read_ckan.py --url ...`.

### 9. Graph Cycle Detection, `stale_after`, `README.md` Exemption & Viewer Link Resolution

*   **General Directed Cycles & HTTP Filtering (`src/usecases/audit.go`, `src/usecases/graph.go`)**: Skip `http://`, `https://`, and `mailto:` targets inside `AuditBundle` and `BuildGraphAdjacency` link extraction. Replace the 2-node `A <-> B` check in `AuditBundle` with a standard 3-color DFS across `files` to detect arbitrary-length cycles (`A -> B -> C -> A`). Check both `fm.Freshness.Expires` and top-level `fm.StaleAfter` in `AuditBundle`.
*   **Viewer Parity (`src/usecases/visualize.go`, `src/usecases/assets/viz.js`)**: Exclude `log.md` and `README.md` alongside `index.md` in `VisualizeUseCase.Generate`. Parse `stale_after` and `freshness.expires` using both `time.RFC3339` and `"2006-01-02"`. In `VisualizeUseCase`, resolve both relative links (`../computations/revenue-ytd.md`, `blocks.md`) and root-relative links (`/tables/orders.md`) to bundle-relative concept IDs when emitting `Edges`, and store `dirPath` on each `ConceptNode` (or normalize links relative to `conceptId` inside `viz.js` `rewriteInternalLinks`) so clicking relative links in `viz.html` navigates inside Cytoscape instead of opening broken tabs.
*   **Bundle Validation (`src/domain/validator.go`)**: Exempt `README.md` alongside `index.md` and `log.md` when iterating bundle Markdown files in `ValidateBundle` so EGM package contracts inside bundle directories do not trigger `PE1-SYNTAX` failures.

### 10. Documentation & Export Citation Alignment (`README.md`, `src/usecases/README.md`)

*   Replace the legacy `reference_agent` Python `Install` / `How the reference agent works` / `Run` sections in `README.md` with accurate Go CLI (`bin/okf`, `bin/datamesh`) and connector (`connectors/ckan/read_ckan.py`) instructions, and remove the unimplemented `TrustVerifierPort` entry from the SDD section (noting `src/domain/crypto.go` functions instead).
*   Add `[ingest_as_is.go:AsIsIngestUseCase.ExportCKANDataPackage]`, `[audit.go:AuditIssue]`, and `[audit.go:AuditSeverity]` citations to `src/usecases/README.md`.

--------------------------------------------------------------------------------

## Alternatives Considered

### Alternative A: Enforce Access Policies Only in External Gateways and FFI Bindings

*   **Pros**: Keeps `QueryDataProductUseCase` decoupled from `Manifest.Policy` lookup and requires no metadata read during query execution.
*   **Cons**: Leaves `datamesh sql`, `datamesh query`, `/api/sql`, and MCP tools (`datamesh_sql_query`, `datamesh_query_resource`) unprotected against `SELECT *` and unaggregated `GROUP BY` queries on `zero_microdata` and `deny` datasets, requiring every inbound adapter to duplicate policy resolution and arbitration.
*   **Reason for Rejection**: Rejected by author: centralizing enforcement inside `QueryDataProductUseCase` using the already-injected `UnifiedMetadataReader` guarantees identical `zero_microdata`, `min_group_size`, `HiddenColumns`, `dpv:PersonalData`, and `deny` checks across CLI, HTTP REST, MCP, C-Shared, and WASM entrypoints.

### Alternative B: Custom Zero-Dependency Recursive-Descent SQL Parser in `src/domain` Without W3C ODRL 2.2 JSON-LD Evaluation

*   **Pros**: Avoids adding any third-party Go SQL parser dependency to `src/go.mod`.
*   **Cons**: Requires building and maintaining a custom SQL AST parser for subqueries, `UNION`, expressions, and joins, while leaving `type: odrl` and `type: dpv` JSON-LD policies unparsed and unenforced in `src/domain/`.
*   **Reason for Rejection**: Rejected by author: adding pure-Go `github.com/xwb1989/sqlparser` and a W3C ODRL 2.2 / DPV JSON-LD evaluator provides complete SQL AST coverage and standards-based policy interoperability while keeping CGO disabled for WASM builds.

### Alternative C: Keep Regex or Token-Scanner Policy Checks in `src/domain`

*   **Pros**: Minimal code churn inside `src/domain/policy.go`.
*   **Cons**: Regex and flat token checks cannot prevent ungrouped column projections alongside aggregates (`SELECT ssn, COUNT(*) FROM users`), scalar subquery leaks, or `HAVING COUNT(*) >= 5 OR 1=1` tautologies.
*   **Reason for Rejection**: Rejected by author: relational algebra AST invariants ($\mathcal{R}_1$–$\mathcal{R}_5$) eliminate structural SQL bypasses rather than relying on pattern matching.

### Alternative D: Rewrite All Bundle Concept Links to Root-Relative `/path.md` Paths for `viz.html`

*   **Pros**: Would allow `src/usecases/assets/viz.js` (`rewriteInternalLinks`) to work without path resolution changes.
*   **Cons**: Breaks standard Markdown relative navigation across all existing bundles (`bundles/acme_retail`, `bundles/crypto_bitcoin`, `bundles/ga4`, `bundles/stackoverflow`) when viewed in GitHub, Obsidian, or `AuditBundle`, and diverges from `LinkConcepts` (`okf link`), which explicitly writes relative links.
*   **Reason for Rejection**: Rejected by author: resolving both relative and root-relative paths in `VisualizeUseCase` and `viz.js` keeps bundle Markdown portable across editors, git hosts, and the Cytoscape viewer.

--------------------------------------------------------------------------------

## Non-Functional Requirements

*   **Security & Privacy**:
    *   Default `UserIdentity` in `QueryDataProductUseCase` is `Role: "public"`, `TrustTier: "unverified"`, enforcing fail-closed behavior on `zero_microdata`, `deny`, and W3C ODRL/DPV restricted datasets unless privileged credentials are supplied.
    *   `ValidateSQLASTAgainstODRL` rejects unparsed SQL statements, DML/DDL queries, ungrouped column projections, scalar subquery leaks, and disjunctive `HAVING` tautologies.
    *   `ValidateConceptContent` blocks unsafe remote URL schemes (`OE6`) and path escapes in `lineage.transformations[].tool` (`OE7`), while ZIP archive extractors reject `..` segments and leading `/`.
    *   Cryptographic authorship verification in `ValidateConceptContent` runs offline over deterministic RFC 8785 JCS frontmatter + raw body bytes without trusting producer-supplied `verified: true` flags.
*   **Portability & Backward Compatibility**:
    *   `github.com/xwb1989/sqlparser` is pure Go with zero CGO requirements, preserving `GOOS=js GOARCH=wasm` and C-Shared library builds.
    *   OKF shorthands (`allow_all`, `zero_microdata`, `deny`) and `GranularPolicy` JSON definitions continue to parse by compiling into canonical `ODRLPolicy` models.
    *   Bundles without `signatures[]` continue to validate without errors, while signed bundles with invalid Ed25519 signatures fail with `PE5-SIGNATURE-INVALID`.
    *   Existing bundles with `README.md` or relative `.md` links pass `ValidateBundle` and navigate inside `viz.html`.
    *   `okf` subcommands other than `okf run` retain position-independent flag parsing before `--`.

--------------------------------------------------------------------------------

## Detailed Implementation Plan

All changes apply inside `open-knowledge-format`, adding pure-Go `github.com/xwb1989/sqlparser` to `src/go.mod` with zero CGO dependencies.

### Target Files to Create/Modify

#### 1. [`src/go.mod`](./src/go.mod), [`src/domain/odrl_ast_validator.go`](./src/domain/odrl_ast_validator.go) (Create), [`src/domain/policy.go`](./src/domain/policy.go) & [`src/domain/policy_test.go`](./src/domain/policy_test.go) (Modify)

*   **Type / Scope**: Go Module Dependency, W3C ODRL 2.2 / DPV JSON-LD Evaluator, SQL AST Algebraic Validator & Unit Tests
*   **Rationale**: Replace bypassable regex policy validation with a W3C ODRL 2.2 / W3C DPV JSON-LD policy model and relational algebra AST invariants ($\mathcal{R}_1$–$\mathcal{R}_5$), and default `zero_microdata` to `min_group_size: 5` (`SPEC.md` §14.5 `OE3`).
*   **Proposed Changes**:
    *   Add `github.com/xwb1989/sqlparser` to `src/go.mod` (running `go get github.com/xwb1989/sqlparser` / `go mod tidy` during implementation).
    *   Create `src/domain/odrl_ast_validator.go` defining:
        *   W3C ODRL 2.2 / DPV JSON-LD structures (`ODRLPolicy`, `ODRLRule`, `ODRLConstraint`) supporting `odrl:read`, `odrl:aggregate`, `odrl:use`, `odrl:anonymize`, `dpv:KAnonymity` / `okf:minGroupSize`, `dpv:DifferentialPrivacy` / `okf:epsilon`, `dpv:PersonalData`, `okf:hiddenColumns`, `okf:hashedColumns`, `okf:rowFilter`, `okf:role`, and `okf:trustTier`.
        *   `ParseODRLPolicy(raw string) (*ODRLPolicy, error)` and `CompilePolicySpecToODRL(spec PolicySpec) (*ODRLPolicy, error)`, compiling `allow_all`, `zero_microdata` (`dpv:KAnonymity >= 5`), `deny`, and `GranularPolicy` into canonical `ODRLPolicy` graphs.
        *   `rewriteTriadsForAST(sqlQuery string) (rewrittenSQL string, triadMap map[string]ResourceTriad)` replacing OKF triad tokens (`ExtractTriadsFromSQL`) with `__okf_triad_N__` placeholders before calling `sqlparser.Parse`.
        *   `ValidateSQLASTAgainstODRL(policy *ODRLPolicy, identity UserIdentity, sqlQuery string) PolicyDecision` enforcing invariants $\mathcal{R}_1$ (read-only `Select`/`Union`), $\mathcal{R}_2$ (recursive `*sqlparser.ColName` guard against `odrl:prohibition` / `dpv:PersonalData` / `HiddenColumns`, plus hash wrapping for `HashedColumns`), $\mathcal{R}_3$ (rejecting `StarExpr` and requiring $\pi_{\text{raw}} \subseteq G$ and $|F| \ge 1$ across all `Select` and subquery nodes under `odrl:aggregate`), $\mathcal{R}_4$ (conjunctive `AND`-only `HAVING COUNT(...) >= k` check rejecting `OR` tautologies), and $\mathcal{R}_5$ (mandatory `okf:rowFilter` conjuncts in `WHERE`), plus populating `PolicyDecision.Obligations []string` for deontic duties.
    *   Update `src/domain/policy.go`: add `Obligations []string` to `PolicyDecision`, set `MinGroupSize: 5` in `ParseGranularPolicy("zero_microdata")`, and update `EvaluateQueryWithProfile` and `EvaluateQueryAccess` to compile policies into `ODRLPolicy` and execute `ValidateSQLASTAgainstODRL`.
    *   Add unit tests in `src/domain/policy_test.go` verifying W3C ODRL 2.2 JSON-LD policy evaluation (`dpv:KAnonymity`, `dpv:PersonalData`, `odrl:anonymize`, obligations) and rejection of ungrouped raw projections (`SELECT ssn, COUNT(*) FROM t`), scalar subquery leaks, comment/string-literal spoofing, and `HAVING COUNT(*) >= 5 OR 1=1`.

#### 2. [`src/domain/query.go`](./src/domain/query.go), [`src/usecases/query_dataproduct.go`](./src/usecases/query_dataproduct.go) & [`src/usecases/multi_catalog_and_query_test.go`](./src/usecases/multi_catalog_and_query_test.go) (Modify)

*   **Type / Scope**: Go Query Models, Query Use Case & Integration Tests
*   **Rationale**: Connect declared dataset `policy` / `policies` (including W3C ODRL 2.2 / DPV definitions) and Zip Slip containment into active SQL and tabular queries.
*   **Proposed Changes**:
    *   Add `Identity *UserIdentity` (`json:"identity,omitempty"`) and `StrictDuties bool` (`json:"strict_duties,omitempty"`) to `domain.QueryRequest` and `domain.QueryOptions` in `src/domain/query.go`.
    *   In `QueryDataProductUseCase` (`src/usecases/query_dataproduct.go`), evaluate resolved `DataProduct.Manifest.Policy` and `Manifest.Policies` (via type assertion of `triadResolver` to `outbound.UnifiedMetadataReaderPort`) in `ExecuteSQLWithOptions` and `Query`, defaulting nil `Identity` to `domain.UserIdentity{Role: "public", TrustTier: "unverified"}` and returning `domain.ErrPolicyViolation` on denial.
    *   Synthesize an equivalent SQL projection for structured `QueryRequest` calls (`SELECT <cols>` or `SELECT *`) so `ValidateSQLASTAgainstODRL` enforces `odrl:aggregate` (`zero_microdata`) and `dpv:PersonalData` / `HiddenColumns` constraints uniformly across `Query()` and `ExecuteSQL()`.
    *   Reject any `#fragment` or ZIP archive entry in `extractFromZipBytes` whose normalized path starts with `/` or contains `..` segments.
    *   Add test cases in `multi_catalog_and_query_test.go` covering `zero_microdata` blocking `SELECT *` and `SELECT ssn, COUNT(*)`, ODRL JSON-LD policy enforcement, `deny` blocking public callers, and Zip Slip fragment rejection.

#### 3. [`src/domain/dataproduct.go`](./src/domain/dataproduct.go), [`src/domain/crypto.go`](./src/domain/crypto.go) & [`src/domain/crypto_test.go`](./src/domain/crypto_test.go) (Modify)

*   **Type / Scope**: Go Core Epistemic Models, Cryptography & Unit Tests
*   **Rationale**: Remove unauthenticated producer `verified` flags and implement RFC 8785 JCS deterministic payload generation and Ed25519 signature checks over frontmatter and Markdown body.
*   **Proposed Changes**:
    *   Remove `Verified bool` from `domain.Signature` in `src/domain/dataproduct.go`.
    *   Add `CanonicalizeJCS(v interface{}) ([]byte, error)`, `ComputeConceptSigningPayload(rawContent string) ([]byte, error)`, and `VerifyConceptSignatures(rawContent string, sigs []Signature) []error` to `src/domain/crypto.go`. Canonicalization strips `"signatures"` from the parsed YAML frontmatter map, serializes keys in deterministic sorted order, and appends `"\n"` plus raw UTF-8 body bytes before calling `VerifyEd25519Signature` (decoding `ssh-ed25519` keys via `ParseOpenSSHEd25519PublicKey` when needed).
    *   Add tests in `crypto_test.go` validating `ComputeConceptSigningPayload` and `VerifyConceptSignatures` across valid signatures, tampered body content, tampered frontmatter, and mismatched keys.

#### 4. [`src/domain/validator.go`](./src/domain/validator.go), [`src/domain/triad.go`](./src/domain/triad.go) & [`src/domain/validator_test.go`](./src/domain/validator_test.go) (Modify)

*   **Type / Scope**: Go Core Validator, Triad Grammar & Unit Tests
*   **Rationale**: Enforce `OE6`, `OE7` on transformation tools, JCS Ed25519 signature verification, 6-form triad validation parity, and `README.md` system-file exemption in bundles.
*   **Proposed Changes**:
    *   In `ValidateConceptContent` (`src/domain/validator.go`), add `validateRemoteScheme` (`OE6-INVALID-SCHEME` error on non-`http`/`https` URIs in `contracts[].ref`, `policies[].ref`, and `sources`), validate `lineage.transformations[].tool` with `validateLocalPathContainment` (`OE7-PATH-TRAVERSAL` before hashing), and invoke `VerifyConceptSignatures(content, fm.Signatures)` (`PE5-SIGNATURE-INVALID` error on failure).
    *   Update `ValidateTriad` in `src/domain/validator.go` to validate via `ParseTriad` (plus verifying `!knownFileExtensions[triad.Resource]` for two-part dot triads, exporting `IsKnownFileExtension` or helper in `src/domain/triad.go`), aligning `ValidateTriad` with all six forms in `ParseTriad`.
    *   In `ValidateBundle` (`src/domain/validator.go`), skip `README.md` (case-insensitive) alongside `index.md` and `log.md`.
    *   Add unit tests in `validator_test.go` for `OE6-INVALID-SCHEME`, `OE7-PATH-TRAVERSAL` on `lineage.transformations[].tool`, `PE5-SIGNATURE-INVALID`, two-part dot triad validation, and `README.md` exemption inside bundles.

#### 5. [`src/usecases/diff_and_attest.go`](./src/usecases/diff_and_attest.go), [`src/usecases/publish_and_semantic_usecase.go`](./src/usecases/publish_and_semantic_usecase.go) & [`src/usecases/publish_and_semantic_usecase_test.go`](./src/usecases/publish_and_semantic_usecase_test.go) (Modify)

*   **Type / Scope**: Go Attestation, Semantic Alignment Use Cases & Unit Tests
*   **Rationale**: Eliminate SQL canonicalization corruption on comments/string literals and fail fast on empty exact join correspondences.
*   **Proposed Changes**:
    *   Rewrite `NormalizeSQLCanonical` (`src/usecases/diff_and_attest.go`) using a single-pass quote-aware lexer that skips `-- ...` and `/* ... */` comments outside quotes, collapses unquoted whitespace, uppercases unquoted SQL keywords/identifiers, preserves exact text inside `'...'` and `"..."` literals, and strips trailing `;`.
    *   Define `ErrNoExactCorrespondences` and `GenerateCrossDatasetJoinSQLStrict(...) (string, error)` in `src/usecases/publish_and_semantic_usecase.go`, returning `ErrNoExactCorrespondences` when zero exact/`skos_anchor` correspondences remain after filtering `skos:closeMatch`; update `GenerateCrossDatasetJoinSQL` callers and FFI bindings accordingly.
    *   Add tests in `publish_and_semantic_usecase_test.go` verifying comment stripping, lowercase string literal preservation in `AttestComputation`, and `ErrNoExactCorrespondences` on `closeMatch`-only mappings.

#### 6. [`src/usecases/validate.go`](./src/usecases/validate.go), [`src/usecases/audit.go`](./src/usecases/audit.go), [`src/usecases/graph.go`](./src/usecases/graph.go), [`src/usecases/visualize.go`](./src/usecases/visualize.go), [`src/usecases/assets/viz.js`](./src/usecases/assets/viz.js), [`src/usecases/add_link_audit_test.go`](./src/usecases/add_link_audit_test.go) & [`src/usecases/visualize_test.go`](./src/usecases/visualize_test.go) (Modify)

*   **Type / Scope**: Go Validation/Audit/Graph/Visualization Use Cases, Frontend Viewer & Unit Tests
*   **Rationale**: Align triad fallback, general cycle detection, `http(s)://` filtering, expiration parsing, cryptographic trust badges, and clickable viewer link navigation.
*   **Proposed Changes**:
    *   In `ValidateUseCase.Validate` (`src/usecases/validate.go`), invoke `domain.ValidateTriad(trimmed)` whenever `os.Stat` fails and `domain.ParseTriad(trimmed)` succeeds (covering `@` and two-part `.` triads).
    *   In `AuditBundle` (`src/usecases/audit.go`) and `BuildGraphAdjacency` (`src/usecases/graph.go`), skip `http://`, `https://`, and `mailto:` targets. Replace the 2-node pair check in `AuditBundle` with 3-color DFS cycle detection across multi-hop directed paths (`A -> B -> C -> A`), and check both `fm.Freshness.Expires` and `fm.StaleAfter`.
    *   In `VisualizeUseCase.Generate` (`src/usecases/visualize.go`), skip `log.md` and `README.md` alongside `index.md`, parse both `stale_after` and `freshness.expires` (`time.RFC3339` and `"2006-01-02"`), check valid `signatures[]` before assigning `"human-reviewed"` trust tier, and resolve both relative and `/path.md` links into `Edges`.
    *   In `src/usecases/assets/viz.js` (`rewriteInternalLinks`), resolve relative `.md` links (such as `../computations/revenue-ytd.md` or `blocks.md`) against the active `conceptId` directory (stripping `#fragment` anchors) and navigate in-viewer whenever `nodeIndex[resolvedId]` exists.
    *   Add unit tests in `add_link_audit_test.go` and `visualize_test.go` for 3-node cycles, `http(s)://` links, `stale_after` dates, trust-tier gating, and relative link resolution.

#### 7. [`src/adapters/outbound/engine/csv_query_engine.go`](./src/adapters/outbound/engine/csv_query_engine.go), [`src/adapters/outbound/engine/csv_query_engine_test.go`](./src/adapters/outbound/engine/csv_query_engine_test.go), [`src/adapters/outbound/resolvers/llmstxt_resolver.go`](./src/adapters/outbound/resolvers/llmstxt_resolver.go) & [`src/adapters/outbound/resolvers/llmstxt_resolver_test.go`](./src/adapters/outbound/resolvers/llmstxt_resolver_test.go) (Modify)

*   **Type / Scope**: Go Outbound Engine & Catalog Resolver Adapters
*   **Rationale**: Close Zip Slip fragment paths in the fallback query engine and eliminate Spanish-only parsing divergence in catalog resolution.
*   **Proposed Changes**:
    *   In `extractZipEntryInMem` (`csv_query_engine.go`), reject any `fragment` or `f.Name` whose slash-normalized path begins with `/` or contains `..` segments.
    *   In `LLMSTxtCatalogResolver.parseLLMSTxt` (`llmstxt_resolver.go`), delegate directly to `manifests.NewLLMSTxtParser().ParseCatalog([]byte(content), sourceURL)` so English and Spanish catalog entries parse uniformly.
    *   Add unit tests in `csv_query_engine_test.go` (Zip Slip rejection) and `llmstxt_resolver_test.go` (English `Domain:` and `Resources:` entries).

#### 8. [`src/cmd/okf/main.go`](./src/cmd/okf/main.go) & [`src/adapters/inbound/cshared/exports.go`](./src/adapters/inbound/cshared/exports.go) (Modify)

*   **Type / Scope**: Go CLI & C-Shared FFI Entrypoints
*   **Rationale**: Forward child script flags intact in `okf run` and surface strict cross-dataset join errors over C-ABI.
*   **Proposed Changes**:
    *   Update `parseFlexibleFlags(fs *flag.FlagSet, args []string, stopAfterFirstPositional bool)` in `src/cmd/okf/main.go` to halt flag hoisting at `"--"` (passing trailing tokens directly as positional args) and, when `stopAfterFirstPositional` is `true` (`runRun`), halt flag hoisting at the first non-flag token (`<script_path>`).
    *   In `src/adapters/inbound/cshared/exports.go` (`DataMeshGenerateCrossDatasetJoinSQL`), call `semUC.GenerateCrossDatasetJoinSQLStrict(...)` and return an error JSON envelope when `ErrNoExactCorrespondences` occurs.

#### 9. Documentation & Contract Updates (Modify)

*   [`README.md`](./README.md): Remove nonexistent `reference_agent` Python CLI instructions and unimplemented `TrustVerifierPort` entry; update dependency and governance notes (`github.com/xwb1989/sqlparser`, W3C ODRL 2.2 / DPV AST policy enforcement); document `bin/okf`, `bin/datamesh`, and `connectors/ckan/read_ckan.py` usage.
*   [`connectors/README.md`](./connectors/README.md): Fix `okf run` examples from `./bin/okf run python3 connectors/ckan/read_ckan.py ...` to `./bin/okf run connectors/ckan/read_ckan.py --url ...`.
*   [`src/README.md`](./src/README.md): Update `go.mod` dependency summary (`gopkg.in/yaml.v3` and `github.com/xwb1989/sqlparser`) and `domain/` summary for `odrl_ast_validator.go`.
*   [`src/domain/README.md`](./src/domain/README.md): Document `odrl_ast_validator.go` (`ODRLPolicy`, `ParseODRLPolicy`, `ValidateSQLASTAgainstODRL` $\mathcal{R}_1$–$\mathcal{R}_5$, `rewriteTriadsForAST`), `CanonicalizeJCS`, `ComputeConceptSigningPayload`, `VerifyConceptSignatures`, `OE6-INVALID-SCHEME`, `PE5-SIGNATURE-INVALID`, `UserIdentity` query fields, and `min_group_size: 5` default on `zero_microdata`, updating outbound dependency notes to include `github.com/xwb1989/sqlparser`.
*   [`src/usecases/README.md`](./src/usecases/README.md): Add `[ingest_as_is.go:AsIsIngestUseCase.ExportCKANDataPackage]`, `[audit.go:AuditIssue]`, `[audit.go:AuditSeverity]`, `ErrNoExactCorrespondences`, `GenerateCrossDatasetJoinSQLStrict`, and `QueryDataProductUseCase` W3C ODRL/AST policy enforcement details.
*   [`src/cmd/okf/README.md`](./src/cmd/okf/README.md): Document `--` and `<script_path>` flag boundary behavior in `parseFlexibleFlags`.
*   [`src/adapters/outbound/resolvers/README.md`](./src/adapters/outbound/resolvers/README.md): Document delegation to `manifests.LLMSTxtParser` for bilingual `llms.txt` support.

### Verification Plan

*   **Compilation/Build**:
    *   `cd src && go build ./cmd/okf && go build ./adapters/inbound/cli && go build -buildmode=c-shared -o /tmp/libdatamesh_test.so ./adapters/inbound/cshared && GOOS=js GOARCH=wasm go build -o /tmp/datamesh_test.wasm ./adapters/inbound/wasm`
*   **Unit & Integration Tests**:
    *   `cd src && go test -v -count=1 ./...`
    *   Verify new tests pass across `domain`, `usecases`, `adapters/outbound/engine`, and `adapters/outbound/resolvers` without skipped assertions.
*   **CLI & Bundle End-to-End Checks**:
    *   `cd src && go run ./cmd/okf validate ../bundles/acme_retail ../bundles/air_quality_bolivia ../connectors/ckan`
    *   `cd src && go run ./cmd/okf validate '"censo.2024".votos@bolivia#seccion.csv' 'bolivia.votos'`
    *   `cd src && go run ./cmd/okf audit ../bundles/acme_retail`
    *   Verify `./bin/okf run ../connectors/ckan/read_ckan.py --help` forwards `--help` to `read_ckan.py` without triggering `flag provided but not defined` in `okf`.

--------------------------------------------------------------------------------

<!-- Provenance: Indicates initial structural drafting via EGM. -->

*Drafted with EGM*