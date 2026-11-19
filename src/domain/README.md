# Package `domain` — Open Knowledge Format (OKF / ODKF v0.3) W3C-Native Core Domain Model (`src/domain`)

## Overview & Role

Pure Domain-Driven Design (DDD) core package (`github.com/datosbolivia/open-knowledge-format/src/domain`) implementing the W3C-native YAML-LD entities, `_extras` bijective translators, 6-form addressing grammars, RFC 8785 JCS + Ed25519 / `did:key` cryptography, W3C ODRL 2.2 / DPV access governance, and conformance validation rules for Open Knowledge Format (`OKF / ODKF v0.3`).

- **Layer**: Innermost Hexagonal Domain Core (`src/domain`).
- **Inbound Dependents**: Consumed by [`src/ports/inbound`](../ports/inbound/README.md), [`src/ports/outbound`](../ports/outbound/README.md), [`src/usecases`](../usecases/README.md), and [`src/adapters`](../adapters/README.md).
- **Outbound Dependencies**: Zero internal project imports. Depends exclusively on the Go standard library and `gopkg.in/yaml.v3`.

```mermaid
flowchart TD
    subgraph Domain["src/domain (Pure DDD Core)"]
        DP["DataProduct & Manifest (dataproduct.go, package.go)"]
        PROV["ETL Provenance & Drift (provenance.go)"]
        TR["ResourceTriad & Addressing (triad.go)"]
        VAL["Rule Engine & Bundle Validator (validator.go)"]
        POL["Governance & k-Anonymity Policy (policy.go)"]
        CRY["Ed25519, SHA-256 & GitHub DID (crypto.go)"]
        LIN["Lineage DAG & PROV-O (lineage.go)"]
        EXP["Standard Exporters (knowledge_export.go)"]
        CAT["Catalog & .well-known Discovery (catalog.go, wellknown.go, config.go)"]
        SQL["Query Models & Fallback SQL Parser (query.go, sqlsubset.go)"]
    end

    Ports["src/ports (Inbound & Outbound)"] --> Domain
    Usecases["src/usecases"] --> Domain
    Adapters["src/adapters (CLI, C-ABI, WASM, Outbound)"] --> Domain
```

## Interface

### 1. Data Product Aggregate, Provenance & Semantic Manifest ([`dataproduct.go`](./dataproduct.go), [`package.go`](./package.go), [`provenance.go`](./provenance.go))
- **`[dataproduct.go:NewDataProduct]`**: `NewDataProduct(id string, manifest Manifest, description string, resources []Resource) (*DataProduct, error)` — Instantiates and validates a `DataProduct` aggregate root.
- **`[dataproduct.go:DataProduct.Validate]`**: `(*DataProduct).Validate() error` — Enforces non-empty `Manifest.Title` (`[dataproduct.go:ErrEmptyTitle]`) and `Manifest.Type` (`[dataproduct.go:ErrInvalidType]`, `[dataproduct.go:ErrMissingDimension]`).
- **`[dataproduct.go:ConformanceProfile]`**: Modular conformance profiles `ProfileLevel0Core` (`level-0-core`), `ProfileLevel1Contracts` (`level-1-contracts`), and `ProfileLevel2Sovereign` (`level-2-sovereign`).
- **Core Manifest & Epistemic Types (`[dataproduct.go:Manifest]`, `[dataproduct.go:Resource]`)**: Includes `SKOS`, `ExactMatch`, `CloseMatch`, and `Broader` (`StringList`), plus `[dataproduct.go:Contract]`, `[dataproduct.go:CLIInputParam]`, `[dataproduct.go:CLIOutputSpec]`, `[dataproduct.go:ResourceField]`, `[dataproduct.go:GeneratedSpec]`, `[dataproduct.go:VerificationRecord]`, `[dataproduct.go:FreshnessSpec]`, `[dataproduct.go:EpistemicActor]`, `[dataproduct.go:Lineage]`, `[dataproduct.go:SpatialCoverage]`, `[dataproduct.go:TemporalCoverage]`, `[dataproduct.go:QualityProfile]`, `[dataproduct.go:QualityCheckRule]`, `[dataproduct.go:Signature]`, `[dataproduct.go:AttestationVerdict]`, `[dataproduct.go:PublicationTargetResult]`.
- **ETL Provenance & Drift Models ([`provenance.go`](./provenance.go))**: `[provenance.go:ProvenanceEvent]`, `[provenance.go:DriftAlert]`, and `[provenance.go:ProvenanceReport]` representing language-agnostic `OKF_PROVENANCE_OUT` JSONL telemetry and schema/quality drift alerts.
- **`[dataproduct.go:ConceptNodeSKOS]`**, **`[dataproduct.go:ValueLabelConceptEntry]`**, **`[dataproduct.go:ConceptCorrespondence]`**, **`[dataproduct.go:SemanticFieldMapping]`**: Semantic `ValueLabel -> Concept -> SKOS` correspondence models.
- **`[package.go:PackageManifest]`**, **`[package.go:PackageFormat]`**, **`[package.go:Slugify]`** & **`[package.go:PackageManifest.FindResource]`**: Normalized package container (`PackageFormatDataPackageJSON`, `PackageFormatDataPackageYAML`, `PackageFormatOKFMarkdown`, `PackageFormatLLMSTxt`, `PackageFormatCustom`), ASCII slug normalization, and fuzzy resource lookup.

### 2. Universal Resource Addressing ([`triad.go`](./triad.go))
- **`[triad.go:ParseTriad]`** & **`[triad.go:NormalizeTriadSegment]`** (`[triad.go:ErrInvalidTriadFormat]`): Parses all 6 addressing forms — `okf://`/`datamesh://`/`odkf://` URIs, Sovereign DNS (`<dataset>.<resource>@<catalog>[#fragment]` with leading-quote dot disambiguation via `unwrapOuterQuotes`, e.g., `"censo.2024".votos@bolivia`), HTTP/HTTPS/file URLs, colon-separated (`[catalog:]dataset:resource[#fragment]`), slash-separated (`[catalog/]dataset/resource[#fragment]`), and two-part dot-separated `<dataset>.<resource>` (when `<resource>` is not in `knownFileExtensions`) — into a normalized `ResourceTriad` (`[triad.go:ResolvedResource]`).
- **`[triad.go:ResourceTriad.String]`**, **`[triad.go:ResourceTriad.FullURI]`**, **`[triad.go:ResourceTriad.OKFURI]`**, **`[triad.go:ResourceTriad.SovereignDNS]`**: Projects a triad into canonical colon format, `datamesh://`, `okf://`, or `<dataset>.<resource>@<catalog>` format (quoting dotted dataset segments) while preserving RFC 3986 `#fragment` identifiers.
- **`[triad.go:ExtractTriadsFromSQL]`**: Scans `FROM`/`JOIN` clauses and quoted string literals in SQL statements to extract deduplicated `ResourceTriad` references.

### 3. Conformance Validation Engine ([`validator.go`](./validator.go))
- **`[validator.go:StringList.UnmarshalYAML]`** & **`[validator.go:VerificationList.UnmarshalYAML]`**: Custom YAML unmarshalers for `[validator.go:ConceptFrontmatter]` (`[validator.go:ContractSpec]`, `[validator.go:LineageSpec]`, `[validator.go:TransformationSpec]`, `[validator.go:RelationSpec]`) supporting YAML sequences, scalars, and mapping nodes (`skos: {prefLabel: ...}`).
- **`[validator.go:ResolveBundleRoot]`** & **`[validator.go:IsPathWithinRoot]`**: `ResolveBundleRoot(startPath string) string` and `IsPathWithinRoot(rootDir string, targetPath string) bool` resolve the enclosing OKF bundle root (`index.md`, `okf.yaml`, or `.git`) and enforce lexical and symlink-resolved (`filepath.EvalSymlinks`) path containment.
- **`[validator.go:ValidateConceptContent]`**, **`[validator.go:ValidateBundle]`**, **`[validator.go:ValidateTriad]`**: Validate Markdown concepts, bundle directories, and triad syntax, returning `*ValidationReport` (`[validator.go:ValidationReport]`, `[validator.go:ValidationReport.AddIssue]`, `[validator.go:ValidationReport.ToJSON]`, `[validator.go:ValidationIssue]`, `[validator.go:Severity]`).

### 4. W3C ODRL 2.2 / DPV Access Governance ([`policy.go`](./policy.go))
- **`[policy.go:ParseGranularPolicy]`**, **`[policy.go:ParseODRLToGranularPolicy]`**, **`[policy.go:ToODRLJSONLD]`**, **`[policy.go:CompileManifestPolicies]`**: Compiles built-in shorthands (`allow_all`, `zero_microdata` defaulting to `MinGroupSize: 5`, `deny`), JSON granular policies, and W3C ODRL 2.2 / DPV rule sets into `GranularPolicy`.
- **`[policy.go:ComputeEffectivePolicy]`** (`[policy.go:UserIdentity]`, `[policy.go:EffectivePolicyProfile]`): Evaluates rules matching caller `Role` (`public`, `analyst`, `auditor`, `admin`) and canonical `TrustTier` (`unverified`, `machine-confirmed`, `human-reviewed`).
- **`[policy.go:EvaluateActionAccess]`**, **`[policy.go:EvaluateQueryWithProfile]`**, **`[policy.go:EvaluateQueryAccess]`** (`[policy.go:PolicyDecision]`): Enforces action-level ODRL gating (`odrl:read`, `odrl:aggregate`, `odrl:execute`), comment/literal-stripped SQL classification, `HAVING COUNT(*) >= k` without `OR` bypasses, and column-level `HiddenColumns`/`PIIColumns` isolation.

### 5. Orthogonal Epistemic vs Cryptographic Trust ([`crypto.go`](./crypto.go))
- **`[crypto.go:CanonicalizeJCS]`** & **`[crypto.go:ComputeConceptSigningDigest]`**: Deterministic RFC 8785 JSON Canonicalization Scheme (`SetEscapeHTML(false)`, UTF-16 code-unit key ordering) computing `SHA-256(JCS(frontmatter \ "signatures") + "\n" + rawBody)`.
- **`[crypto.go:ParseDIDKeyEd25519]`**, **`[crypto.go:EncodeDIDKeyEd25519]`**, **`[crypto.go:ParseOpenSSHEd25519PublicKey]`**, **`[crypto.go:ResolveSignaturePublicKey]`**: Resolves raw hex, `ssh-ed25519`, `did:key:z6Mk...` (multibase base58btc `0xed01`), and `trust.yaml` registries.
- **`[crypto.go:VerifyEd25519Signature]`**, **`[crypto.go:VerifyConceptSignatures]`**, **`[crypto.go:EvaluateAuthenticityStatus]`**: Verifies hex and base64 Ed25519 signatures and derives orthogonal `authenticity_status` (`unsigned`, `self-signed`, `trusted-signer`, `invalid`).
- **`[crypto.go:ComputeSHA256]`**, **`[crypto.go:VerifySHA256]`**, **`[crypto.go:VerifyGitHubDID]`**, **`[crypto.go:MatchesGitHubSSHKey]`**: Content hash verification and GitHub SSH identity matching.

### 6. W3C YAML-LD Context, Bijective `_extras` Translators & Shared Bundle Graph ([`w3c_context.go`](./w3c_context.go), [`bundle_graph.go`](./bundle_graph.go), [`knowledge_export.go`](./knowledge_export.go), [`lineage.go`](./lineage.go), [`sqlsubset.go`](./sqlsubset.go), [`catalog.go`](./catalog.go))
- **`[w3c_context.go:OKFImplicitContextURI]`**, **`[w3c_context.go:NormalizeW3CFrontmatterMap]`**, **`[w3c_context.go:EnsureExtrasNamespace]`**, **`[w3c_context.go:CloneExtras]`**: Maps W3C JSON-LD CURIEs (`dcat:*`, `dcterms:*`, `prov:*`, `odrl:*`, `dqv:*`) and deprecated v0.2 aliases (`freshness.expires`, `lineage.sources`, `concept_ref`) to canonical OKF keys while preserving foreign namespaces in `_extras`.
- **`[bundle_graph.go:SplitConceptDocument]`**, **`[bundle_graph.go:ParseFlexibleTimestamp]`**, **`[bundle_graph.go:ExtractMarkdownLinkTargets]`**, **`[bundle_graph.go:ResolveBundleMarkdownLink]`**, **`[bundle_graph.go:DetectGraphCycles]`**, **`[bundle_graph.go:ExtractZIPMember]`**: Shared single-source frontmatter splitter, link resolver, deterministic sorted cycle detector, and bounded ZIP-bomb/slip-safe extractor.
- **`[knowledge_export.go:TranslateManifestBytes]`**, **`[knowledge_export.go:ImportDataProduct]`**, **`[knowledge_export.go:ExportDataProduct]`**: Bijective translators across OKF Markdown (`ParseOKFMarkdownToDataProduct` / `ToOKFMarkdown`), W3C DCAT JSON-LD (`FromDCATJSON` / `ToDCATJSON`), CKAN (`FromCKANJSON` / `ToCKANDataPackageJSON`), Frictionless (`FromFrictionlessDataPackage` / `ToFrictionlessDataPackageJSON`), STAC (`FromSTACJSON` / `ToSTACJSON`), and Schema.org (`FromSchemaOrgJSON` / `ToSchemaOrgJSON`).
- **`[sqlsubset.go:ParseSimpleSelect]`** & **`[sqlsubset.go:NormalizeSQLCanonical]`**: Conservative SQL subset parser and quote/comment-preserving canonical SQL normalizer.
- **`[catalog.go:ParseLLMSTxtCatalog]`**, **`[catalog.go:Catalog.FindByKeyword]`**, **`[catalog.go:Catalog.FindByDomain]`**: Unified bilingual (`Datasets`/`Conjuntos de Datos`, `Sub-Catalogs`/`Catálogos Federados`) `llms.txt` parser and multi-token search.
- **`[query.go:NewQueryResult]`** (`[query.go:QueryOptions]` with `TrustedIdentity` tagged `json:"-"`): Tabular and SQL query value objects.

## Invariants

1. **Open Type Taxonomy (`[validator.go:ValidateConceptContent]`, `PE2-TYPE-REQUIRED`)**: Every concept frontmatter and `DataProduct` must declare a non-empty `type`, and `DataProduct` requires a non-empty `title`. Unknown `type` values are never rejected.
2. **YAML Frontmatter Delimiters (`PE1-SYNTAX`, `RULE-01-YAML`)**: Concept Markdown documents must start with `---` on line 1, close with `---`, and contain valid YAML.
3. **Dual-Graph Cycle Detection (`[validator.go:ValidateBundle]`)**:
   - **Strict Acyclic DAG (`RULE-12-DAG-CYCLE`, `SeverityError`)**: Frontmatter relations (`supersedes`, `superseded_by`, `derived_from`, `in_catalog`, `dcat:incatalog`) must form a strict Directed Acyclic Graph.
   - **Navigational Links (`RULE-12-CIRCULAR-REFERENCE`, `SeverityWarning`)**: Cycles in Markdown body links (`[...](target.md)`) emit warnings rather than errors.
4. **Zero-Microdata & $k$-Anonymity Governance (`[policy.go:EvaluateQueryWithProfile]`)**: Unprivileged callers querying a `zero_microdata` dataset are blocked from raw row queries; when `MinGroupSize > 1` and `GROUP BY` is present, the query must include `HAVING COUNT(...) >= k` ($k \ge \text{MinGroupSize}$); queries referencing `HiddenColumns` or `PIIColumns` are rejected with `PolicyDeny`.
5. **Bundle Root Path Containment (`[validator.go:ResolveBundleRoot]`, `[validator.go:IsPathWithinRoot]`, `OE7-PATH-TRAVERSAL`)**: Local contract (`contracts[].path`) and policy (`policy.path`, `policies[].path`) references must be relative paths that resolve lexically and physically (via `filepath.EvalSymlinks`) within the enclosing bundle root (`index.md`, `okf.yaml`, or `.git`).

## Side Effects

- **Read-Only Local Filesystem Verification (`[validator.go:ValidateConceptContent]`, `[validator.go:ValidateBundle]`)**: Performs read-only `os.Stat`, `os.ReadFile`, and `filepath.Walk` operations when a non-empty `filePath` or `bundleDir` is provided to verify referenced local contracts, policy files, and tool SHA-256 digests (`PE5-HASH-MISMATCH`). All other functions in `src/domain` are pure in-memory transformations.

## Verification

```bash
cd src && go test -v ./domain/...
```
