# Open Knowledge Format (OKF)

### 📖 [Read the Open Knowledge Format specification → SPEC.md](SPEC.md) · [Changelog (v0.4.1)](CHANGELOG.md) · [Roadmap](ROADMAP.md)

> **This repository is primarily about the [Open Knowledge Format
> (OKF)](SPEC.md).**
>
> OKF is a **universal, vendor-neutral format** for representing knowledge
> as plain markdown files with YAML frontmatter. It is **not tied to any
> particular agent, framework, model provider, or serving system**. The
> goal is simple:
>
> - **Anyone can produce** OKF — humans authoring by hand, agents built on
>   any framework (Google ADK, LangChain, custom), export pipelines from
>   existing catalogs (Dataplex, Unity Catalog, Collibra, …), or scripts
>   walking a database.
> - **Anyone can serve and consume** OKF — a static file server, a
>   knowledge-management UI (Obsidian, Notion, MkDocs), an LLM loading
>   files into context, a search index, or a graph viewer like the one
>   bundled in this repo.
>
> The specification is complemented by a **pure-Go, W3C-native Domain-Driven Design (DDD) core**
> in [`src/`](src/) (`gopkg.in/yaml.v3` as sole external dependency, `CGO_ENABLED=0`, clean `js/wasm`), providing:
> - **RFC-0002 Layered Access (`L0`–`L3`) & Cryptographic Runtime (`v0.4.1`)**: Ephemeral `PolicyGrant` issuance (`POST /okf/v1/grants`) backed by persistent `GovernanceStorePort` (`FileGovernanceStore`), `CustodianACLPort`, Step 2 RFC 9449 `DPoP` + RFC 7638 `cnf.jkt` + RFC 9530 `Content-Digest`, multi-CA `CRLCache` with Root CA SHA-256 pinning, and HKDF-SHA256 (RFC 5869) `AuditEscrow`.
> - **W3C YAML-LD (`urn:okf:ns:v0.4`) & Lossless `_extras` Translation (`okf translate`)**: Self-contained embedded [`ns/v0.4.jsonld`](ns/v0.4.jsonld) (`//go:embed`) + [`schemas/okf-concept.v0.4.schema.json`](schemas/okf-concept.v0.4.schema.json), `Accept: application/ld+json` catalog negotiation, and bijective conversion across OKF Markdown, W3C DCAT-AP v3 JSON-LD, CKAN Action API v3, Frictionless Data Package v2, STAC, and Schema.org Dataset without losing foreign attributes.
> - **Hexagonal SearchPort (`/api/search`)**: Typesense and fail-closed in-memory full-text & knowledge-graph search adapters excluding `L3` nodes.
> - **Multimodal Tool & API Dispatch (`okf exec` & MCP `2025-03-26` `/mcp`)**: Safe discrete-argv execution of specialized domain CLIs (`okf-cli`) and HTTP/OpenAPI/SPARQL endpoints with `netguard` SSRF egress checks, stripped child env, local OpenAPI specs, `secret_ref`, and Streamable HTTP (`Mcp-Session-Id`, SSE, `DELETE`, `Origin`).
> - **High-performance validation, bundle auditing, and self-contained Cytoscape.js visualization** without external cloud or framework dependencies.
>
> **See OKF in practice** — three ready-to-browse bundles produced by this
> agent, checked into [`bundles/`](bundles/):
>
> - [`bundles/ga4/`](bundles/ga4/) — GA4 e-commerce dataset
>   ([viz.html](bundles/ga4/viz.html))
> - [`bundles/stackoverflow/`](bundles/stackoverflow/) — Stack Overflow
>   public dataset ([viz.html](bundles/stackoverflow/viz.html))
> - [`bundles/crypto_bitcoin/`](bundles/crypto_bitcoin/) — Bitcoin
>   blocks/transactions ([viz.html](bundles/crypto_bitcoin/viz.html))
> - [`bundles/acme_retail/`](bundles/acme_retail/) — Acme Retail
>   ([viz.html](bundles/acme_retail/viz.html))
> - [`bundles/air_quality_bolivia/`](bundles/air_quality_bolivia/) — Red MoniCA Calidad del Aire Bolivia (Parquet + CSV + SKOS)
> - [`bundles/cndc_despacho_electrico/`](bundles/cndc_despacho_electrico/) — Despacho Eléctrico Dinámico SIN CNDC (DataService + PROV-O)
> - [`bundles/censo_2024_cartografia/`](bundles/censo_2024_cartografia/) — Cartografía Censal INE 2024 (Recurso Compuesto ZIP + Fragment Identifiers)
> - [`bundles/udabol_salud_syndicated/`](bundles/udabol_salud_syndicated/) — Vigilancia Epidemiológica Dengue UDABOL (Sindicación Multicatálogo + DNS Soberano)

## Why OKF?

OKF represents catalog knowledge as plain markdown files with YAML
frontmatter, organized in a directory hierarchy. That choice unlocks a few
properties that are hard to get from a service-owned metadata store:

- **Human- and agent-readable.** No SDK or query language stands between a
  reader and the content. An engineer can `cat` a concept; an LLM can ingest
  it verbatim into context.
- **Version-controllable out of the box.** Bundles live in git. Pull
  requests, line-by-line diffs, blame, and review workflows just work —
  knowledge curation becomes a normal software-engineering activity.
- **Portable and lock-in free.** A bundle is a directory. Ship it as a
  tarball, host it in any repo, mount it from any filesystem, or sync it to
  any system that speaks files. No proprietary API stands between you and
  your metadata.
- **Mixes structured and unstructured data deliberately.** Use frontmatter
  for the few fields you want to query, filter, or index on (`type`,
  `resource`, `tags`, `generated`, `status`); use the markdown body for the
  prose, schemas, and example queries that LLMs and humans actually read.
- **Trust, provenance, and freshness are first-class.** v0.2 puts queryable
  signals in frontmatter — where a concept came from (`sources` with per-source
  credibility signals), who produced and confirmed it (`generated`, `verified`,
  from which consumers derive a trust tier), and whether it is still current
  (`status`, `stale_after`) — so an agent-maintained corpus stays trustable
  without any bespoke runtime.
- **Minimally opinionated, freely extensible.** A small set of required
  keys ensures interoperability, but bundles can carry arbitrary extra
  frontmatter keys and arbitrary body sections without breaking
  consumers.
- **Composes with existing tooling.** Many knowledge tools — Notion,
  Obsidian, MkDocs, Hugo, Jekyll — already speak markdown plus YAML
  frontmatter, so bundles can be browsed, edited, or rendered without
  custom UI.
- **Progressive disclosure built in.** Auto-generated `index.md` files
  let an agent or human navigate the hierarchy one level at a time
  instead of loading the entire bundle into context.
- **Graph-shaped, not just tree-shaped.** Concepts link to each other via
  normal markdown links, expressing relationships richer than the
  parent/child implied by the directory layout.

The net effect is that reference agents, consumption agents, and humans
collaborate on the same artifacts in the same way they already collaborate
on source code.

## Build & Quickstart (`okf` Unified CLI)

Build the zero-CGO unified Go engine (`Go 1.22+`):

```bash
cd src
go build -o ../bin/okf ./cmd/okf
cd ..
```

Common workflows:

```bash
# 1. Validate an OKF bundle, concept, or canonical triad
./bin/okf validate ./bundles/acme_retail

# 2. Bijectively translate metadata across standards (preserving foreign keys in _extras)
./bin/okf translate ./bundles/acme_retail/tables/orders.md -to dcat
./bin/okf translate ./bundles/acme_retail/tables/orders.md -to ckan

# 3. Execute a governed CLI or API contract declared on a concept
./bin/okf exec ./connectors/ckan/index.md -contract owl-cli

# 4. Harvest external catalogs with SHA-256 provenance recorded in log.md
./bin/okf run -target "ckan:datos_gob_bo" connectors/ckan/read_ckan.py \
    --url https://datos.gob.bo --limit 5 --out ./bundles/cosecha_ckan/

# 5. Launch unified HTTP REST, SSRF-guarded CORS proxy, and MCP JSON-RPC 2.0 server
./bin/okf serve -port 8000 -bundle ./bundles/acme_retail
```

> **Note on `samples/` Recipes:** The recipes under [`samples/`](samples/) record the historical two-pass BigQuery + web enrichment prompts/commands originally used to seed the public `ga4`, `stackoverflow`, and `crypto_bitcoin` bundles; all active validation, translation, governance, MCP serving, and visualization live in the Go engine under [`src/`](src/) and executable connectors under [`connectors/`](connectors/).

## Samples

Each sample pairs a **recipe** (`samples/<name>/`, with the seed URLs and
exact `enrich` command) with the **produced bundle** (`bundles/<name>/`)
that the recipe generated. Open the recipe to reproduce; open the bundle
to browse the result directly.

- **GA4 Google Merchandise Store** — public e-commerce dataset, seeded
  with canonical GA4 BigQuery Export documentation URLs.
  · [recipe](samples/ga4_merch_store/README.md)
  · [bundle](bundles/ga4/)
  · [viz.html](bundles/ga4/viz.html)
- **Stack Overflow** — public dataset (mirror of the Stack Exchange Data
  Dump), seeded with the community's canonical schema references.
  Exercises multi-concept enrichment from cross-cutting docs pages.
  · [recipe](samples/stackoverflow/README.md)
  · [bundle](bundles/stackoverflow/)
  · [viz.html](bundles/stackoverflow/viz.html)
- **Bitcoin (crypto)** — public dataset (blocks, transactions, inputs,
  outputs) from the `bitcoin-etl` pipeline. Exercises cross-table
  foreign-key relationships in prose.
  · [recipe](samples/crypto_bitcoin/README.md)
  · [bundle](bundles/crypto_bitcoin/)
  · [viz.html](bundles/crypto_bitcoin/viz.html)

## Visualize

The `visualize` subcommand renders any OKF bundle as a **self-contained
interactive HTML file** — one file, no backend, no install on the
viewing side. Open it in any modern browser, share it as an artifact,
host it on a static file server, or commit it next to the bundle (as
this repo does).

The viewer is itself a proof-of-concept *consumer* of OKF, mirroring
the way the reference agent is a proof-of-concept *producer*. OKF
bundles can be consumed by anything that reads markdown; this is just
one shape.

### What it shows

- A **force-directed graph** of every concept in the bundle, with
  colored nodes by type (datasets, tables, references, …) and directed
  edges drawn from each cross-link in the markdown bodies.
- A **detail panel** for the selected concept showing its frontmatter
  (description, resource link, tags, epistemic trust tier, cryptographic
  `authenticity_status`) and its rendered markdown body —
  with internal relative (`../tables/orders.md`) and root-relative
  (`/tables/orders.md`) links rewired to navigate within the viewer.
- A **"Cited by" backlinks** list under each concept (computed from the
  reverse of the link graph).
- A **search box** (matches title, concept id, and tags), a **type
  filter**, and switchable graph layouts (cose / concentric /
  breadth-first / circle / grid).

### Generate

```
./bin/okf visualize -bundle ./bundles/<name>
```

That writes `bundles/<name>/viz.html`. Flags:

| Flag           | Default                | Description                                 |
|----------------|------------------------|---------------------------------------------|
| `--bundle`     | *(required)*           | Bundle root directory.                      |
| `--out`        | `<bundle>/viz.html`    | Output HTML path.                           |
| `--name`       | bundle directory name  | Display name shown in the viewer header.    |

Example, writing the output somewhere else and overriding the header:

```
./bin/okf visualize \
    -bundle ./bundles/crypto_bitcoin \
    -out /tmp/btc.html \
    -name "Bitcoin OKF"
```

### How it's built

The HTML embeds the bundle as a JSON blob and uses
[Cytoscape.js](https://js.cytoscape.org/) for the graph and
[marked](https://marked.js.org/) for in-browser markdown rendering,
both loaded from a CDN. No data leaves the page; the bundle is parsed
once at generation time and serialized into the file.

## Specification-Driven Design (SDD) & Formal Architecture

The Open Knowledge Format follows a strict **Specification-Driven Design (SDD)** methodology:
* **Normative SDD Document:** [`docs/SPECIFICATION_DRIVEN_DESIGN.md`](docs/SPECIFICATION_DRIVEN_DESIGN.md)
* **Formal Grammars (EBNF):** Reverse Sovereign DNS (`<dataset>.<resource>@<catalog>`), Canonical URIs (`okf://`), Triads, and Archive Fragment Identifiers (`#subpath`).
* **Abstract Hexagonal Ports:** `StoragePort` (RFC 7233 Range-reads), `CatalogResolverPort`, `DataProductResolverPort`, `QueryEnginePort`, `InteractionServicePort`, `TranslationServicePort`, and `TrustVerifierPort` (realized directly in pure Go by [`src/domain/crypto.go`](src/domain/crypto.go) over RFC 8785 JCS + Ed25519 / `did:key`).
* **State Machines (FSM):** Formal state transitions for recursive catalog crawling ($MAX\_DEPTH=8$), HTTP Range zip extraction, and dynamic DataService failover.
* **Executable Conformance Test Suite (ECTS):** Golden test vectors to certify downstream client runtimes (e.g. `datamesh-sdk`).
* **Problem Specifications:** Detailed RFC-style technical specs in [`docs/problemas/`](docs/problemas/README.md).

## Core Go CLI & Testing

The format engine and CLI are built with Go 1.22+:

```bash
cd src
go build -o ../bin/okf ./cmd/okf
go build -o ../bin/datamesh ./adapters/inbound/cli

# Run all domain and use case tests
go test -v ./...

# Validate an OKF concept or bundle
../bin/okf validate ../bundles/air_quality_bolivia/index.md

# Generate interactive visualization
../bin/okf visualize -bundle ../bundles/air_quality_bolivia -out /tmp/air_viz.html
```

---

## Architecture & Subtree Index (EGM Blueprint)

```mermaid
flowchart LR
    SPEC["SPEC.md & schemas/ (OKF / ODKF v0.2 Specification)"] --> SRC["src/ (Hexagonal Go Core Engine)"]
    SPEC --> CONN["connectors/ (Executable Service Connectors: CKAN, GCP Knowledge Catalog)"]
    SRC --> CMD["src/cmd/okf (okf CLI)"]
    SRC --> ADAPTERS["src/adapters (CLI, HTTP/MCP, C-ABI, WASM, Storage, Manifests, Engine)"]
    SRC --> USECASES["src/usecases (Application Orchestration & Embedded Viewer)"]
    SRC --> PORTS["src/ports (Inbound & Outbound Hexagonal Interfaces)"]
    SRC --> DOMAIN["src/domain (Pure DDD Core, Triads, Validator, Policy, Crypto)"]
```

| Directory | Contract Document | Architectural Role |
| :--- | :--- | :--- |
| [`connectors/`](./connectors/README.md) | [`./connectors/README.md`](./connectors/README.md) | Executable service connectors & integrations (`ckan` via `read_ckan.py`, `openapi.yaml`, `owl-cli.yaml`; `gcp-knowledge-catalog.md`). |
| [`src/`](./src/README.md) | [`./src/README.md`](./src/README.md) | Hexagonal Go Core Engine (`github.com/datosbolivia/open-knowledge-format/src`) implementing OKF/ODKF v0.3 W3C YAML-LD validation, bijective `_extras` translation, multimodal tool dispatch, ODRL governance, and lineage. |
| [`src/domain/`](./src/domain/README.md) | [`./src/domain/README.md`](./src/domain/README.md) | Pure DDD core entities (`DataProduct`, `Manifest`, `PackageManifest`, `ProvenanceReport`, `DriftAlert`), implicit W3C `@context` & `_extras` translators (`w3c_context.go`, `knowledge_export.go`), shared bundle/graph helpers (`bundle_graph.go`), 6-form `ResourceTriad` addressing, validation rule engine (`PE1`–`PE5`, `OE6`–`OE7`), W3C ODRL 2.2 / DPV policy engine (`policy.go`), and RFC 8785 JCS + Ed25519 / `did:key` / `did:github` crypto (`crypto.go`). |
| [`src/ports/`](./src/ports/README.md) | [`./src/ports/README.md`](./src/ports/README.md) | Technology-agnostic hexagonal boundaries split into [`./src/ports/inbound/README.md`](./src/ports/inbound/README.md) (including `InteractionServicePort` and `TranslationServicePort`) and [`./src/ports/outbound/README.md`](./src/ports/outbound/README.md). |
| [`src/usecases/`](./src/usecases/README.md) | [`./src/usecases/README.md`](./src/usecases/README.md) | Application orchestration (`InitBundle`, `AddConcept`, `LinkConcepts`, `GenerateIndex`, `AuditBundle`, `BuildGraphAdjacency`, `DiffBundles`, `AttestComputation`, `ExecuteScript`, `TranslateUseCase`, `InteractUseCase`, `ValidateUseCase`, `VisualizeUseCase` with [`./src/usecases/assets/README.md`](./src/usecases/assets/README.md)). |
| [`src/adapters/`](./src/adapters/README.md) | [`./src/adapters/README.md`](./src/adapters/README.md) | Inbound adapters ([`./src/adapters/inbound/README.md`](./src/adapters/inbound/README.md): [`httpserver`](./src/adapters/inbound/httpserver/README.md), [`cli`](./src/adapters/inbound/cli/README.md), [`cshared`](./src/adapters/inbound/cshared/README.md), [`wasm`](./src/adapters/inbound/wasm/README.md)) and outbound adapters ([`./src/adapters/outbound/README.md`](./src/adapters/outbound/README.md): [`config`](./src/adapters/outbound/config/README.md), [`engine`](./src/adapters/outbound/engine/README.md), [`manifests`](./src/adapters/outbound/manifests/README.md), [`resolvers`](./src/adapters/outbound/resolvers/README.md), [`storage`](./src/adapters/outbound/storage/README.md)). |
| [`src/cmd/`](./src/cmd/README.md) | [`./src/cmd/README.md`](./src/cmd/README.md) | Unified `okf` CLI & MCP server entrypoint ([`./src/cmd/okf/README.md`](./src/cmd/okf/README.md)). |

## Interface

- **Normative Specification, Changelog & Schemas**: [`SPEC.md`](./SPEC.md), [`CHANGELOG.md`](./CHANGELOG.md), [`ROADMAP.md`](./ROADMAP.md), [`ns/v0.4.jsonld`](./ns/v0.4.jsonld), [`schemas/okf-concept.v0.4.schema.json`](./schemas/okf-concept.v0.4.schema.json), and [`schemas/okf-concept.schema.json`](./schemas/okf-concept.schema.json).
- **CLI Entrypoints**:
  - `okf` ([`./src/cmd/okf/README.md`](./src/cmd/okf/README.md)): `init`, `add`, `link`, `run`, `audit`, `graph`, `index`, `validate`, `diff`, `attest`, `visualize`, `inspect`, `translate`, `exec`, `catalog`, `search`, `query`, `sql`, `serve`, `version`, `help`.
  - `datamesh` ([`./src/adapters/inbound/cli/README.md`](./src/adapters/inbound/cli/README.md)): compatibility CLI exposing `catalog`, `search`, `get`, `translate`, `exec`, `validate`, `sql`, `query`, `lineage`, `serve`, `config`.
- **FFI & WebAssembly Bridges**:
  - C-Shared ABI ([`./src/adapters/inbound/cshared/README.md`](./src/adapters/inbound/cshared/README.md)): `DataMeshInit`, `DataMeshDiscoverCatalog`, `DataMeshSearchCatalog`, `DataMeshResolveDataProduct`, `DataMeshQueryResource`, `DataMeshExecuteSQL`, `DataMeshValidate`, `DataMeshGetLineage`, `DataMeshLineageGraph`, `DataMeshEvaluatePolicy`, `DataMeshComputeEffectivePolicy`, `DataMeshVerifySignature`, `DataMeshParseOpenSSHKey`, `DataMeshVerifyGitHubIdentity`, `DataMeshResolveConceptCorrespondences`, `DataMeshGenerateCrossDatasetJoinSQL`, `DataMeshTranslateManifest`, `DataMeshDiffBundles`, `DataMeshAttestComputation`, `DataMeshFreeString`.
  - WebAssembly ([`./src/adapters/inbound/wasm/README.md`](./src/adapters/inbound/wasm/README.md)): `globalThis.OKF` / `globalThis.DataMesh` (`discover`, `search`, `resolve`, `get`, `query`, `executeSQL`, `validate`, `translate`, `getConfig`).

## Invariants

1. **Hexagonal Isolation**: Domain rules in [`./src/domain/README.md`](./src/domain/README.md) have zero internal dependencies and depend only on the Go standard library and `gopkg.in/yaml.v3`.
2. **Conformance Profiles (`level-0-core`, `level-1-contracts`, `level-2-sovereign`)**: Every concept document requires YAML frontmatter delimiters (`PE1-SYNTAX`) and a non-empty open-taxonomy `type` (`PE2-TYPE-REQUIRED`); frontmatter provenance relations (`supersedes`, `superseded_by`, `derived_from`, `in_catalog`) form a strict acyclic DAG (`RULE-12-DAG-CYCLE`); local contract/policy paths enforce bundle root containment (`OE7-PATH-TRAVERSAL` via `ResolveBundleRoot`/`IsPathWithinRoot`).
3. **Sovereign Security, Privacy & Semantic Guards**: Outbound HTTP/MCP requests block private/loopback/link-local hosts (`validateOutboundURL`) and local filesystem traversal (`isForbiddenLocalRef`, `FileStorage.resolveSafePath`); `zero_microdata` policies enforce aggregate-only SQL and $k$-anonymity (`MinGroupSize`); `skos:closeMatch` stays strictly non-transitive (excluded from automatic `JOIN` SQL); ETL synchronization (`SyncDataPackageDistributions`) is additive-only and emits `DriftAlert` instead of mutating curated columns.

## Side Effects

- Delegates CLI I/O, HTTP/MCP server listening (`127.0.0.1:8000` default), outbound HTTP `GET` fetches, C-heap allocations, WASM global binding, script subprocess execution (`okf run`), and local bundle/cache filesystem writes through [`./src/README.md`](./src/README.md).

## Verification

```bash
cd src && go test ./...
```
