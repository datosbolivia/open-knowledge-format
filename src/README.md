# Open Knowledge Format (OKF / ODKF v0.3) Go Core Engine (`src`)

## Overview & Architectural Role

`src` is the Hexagonal Architecture / Domain-Driven Design (DDD) Go module root ([`go.mod`](./go.mod): `module github.com/datosbolivia/open-knowledge-format/src`, Go `1.22`, sole external dependency `gopkg.in/yaml.v3`) for the W3C-native Open Knowledge Format (OKF / ODKF v0.3) meta-specification engine and DataMesh runtime (`v0.3.0`).

```mermaid
flowchart TD
    subgraph Driving["Inbound Driving Adapters"]
        OKFCLI["cmd/okf (Unified okf CLI)"]
        HTTPSRV["adapters/inbound/httpserver (HTTP REST, Proxy & MCP Server)"]
        DMCLI["adapters/inbound/cli (datamesh Compatibility CLI)"]
        CSHARED["adapters/inbound/cshared (C-ABI Shared Library)"]
        WASM["adapters/inbound/wasm (WebAssembly Runtime)"]
    end

    subgraph Core["Hexagonal Core"]
        INPORT["ports/inbound (Service, Translation & Interaction Interfaces)"]
        UC["usecases (Application Orchestration & Embedded Viewer)"]
        DOM["domain (Pure W3C DDD Entities, _extras Translators, ODRL Policy, JCS Crypto)"]
        OUTPORT["ports/outbound (Infrastructure Interfaces)"]
    end

    subgraph Driven["Outbound Driven Adapters"]
        CFG["adapters/outbound/config (Env & File Loader)"]
        ENG["adapters/outbound/engine (InMem CSV/ZIP SQL Engine)"]
        MAN["adapters/outbound/manifests (DataPackage, OKF, OpenAPI, OWL-CLI, llms.txt)"]
        RES["adapters/outbound/resolvers (Catalog & Node Resolvers)"]
        STO["adapters/outbound/storage (Sandboxed FileStorage)"]
    end

    OKFCLI --> HTTPSRV
    DMCLI --> HTTPSRV
    OKFCLI --> UC
    HTTPSRV --> UC
    DMCLI --> UC
    CSHARED --> UC
    WASM --> UC
    INPORT -. implemented by .-> UC
    UC --> DOM
    UC --> OUTPORT
    OUTPORT -. implemented by .-> CFG
    OUTPORT -. implemented by .-> ENG
    OUTPORT -. implemented by .-> MAN
    OUTPORT -. implemented by .-> RES
    OUTPORT -. implemented by .-> STO
```

## Subtree Index

| Subtree | Classification | Role & Contract Summary |
| :--- | :--- | :--- |
| [`domain/`](./domain/README.md) | Component Package (Peanut) | Pure DDD core entities (`DataProduct`, `Manifest`, `PackageManifest`), implicit W3C YAML-LD `@context` & `_extras` normalization (`w3c_context.go`), bijective translators (`knowledge_export.go`: OKF, DCAT, CKAN, Frictionless, STAC, Schema.org), shared bundle/graph/ZIP utilities (`bundle_graph.go`), 6-form `ResourceTriad` addressing (`triad.go`), conformance validator (`PE1`–`PE5`, `OE6`–`OE7` in `validator.go`), W3C ODRL 2.2 / DPV governance (`policy.go`), and RFC 8785 JCS + Ed25519 / `did:key` / `did:github` crypto (`crypto.go`). |
| [`ports/`](./ports/README.md) | Intermediate Blueprint (Hay) | Pure Go interface boundaries divided into [`ports/inbound`](./ports/inbound/README.md) (11 driving service ports including `InteractionServicePort` and `TranslationServicePort`) and [`ports/outbound`](./ports/outbound/README.md) (12 driven infrastructure ports). |
| [`usecases/`](./usecases/README.md) | Component Package (Peanut) | Application orchestration implementing `ports/inbound` (`TranslateUseCase`, `InteractUseCase`, `QueryDataProductUseCase`, `SemanticAlignmentUseCase`, etc.) plus OKF bundle lifecycle workflows (`InitBundle`, `AddConcept`, `LinkConcepts`, `GenerateIndex`, `AuditBundle`, `BuildGraphAdjacency`, `DiffBundles`, `AttestComputation`, `ExecuteScript`, `SyncDataPackageDistributions`, `ValidateUseCase`, `VisualizeUseCase` with embedded [`usecases/assets`](./usecases/assets/README.md)). |
| [`adapters/`](./adapters/README.md) | Intermediate Blueprint (Hay) | Driving adapters in [`adapters/inbound`](./adapters/inbound/README.md) ([`httpserver`](./adapters/inbound/httpserver/README.md), [`cli`](./adapters/inbound/cli/README.md), [`cshared`](./adapters/inbound/cshared/README.md), [`wasm`](./adapters/inbound/wasm/README.md)) and driven adapters in [`adapters/outbound`](./adapters/outbound/README.md) ([`config`](./adapters/outbound/config/README.md), [`engine`](./adapters/outbound/engine/README.md), [`manifests`](./adapters/outbound/manifests/README.md), [`resolvers`](./adapters/outbound/resolvers/README.md), [`storage`](./adapters/outbound/storage/README.md)). |
| [`cmd/`](./cmd/README.md) | Intermediate Blueprint (Hay) | Unified `okf` CLI & MCP server entrypoint in [`cmd/okf`](./cmd/okf/README.md). |

## Interface

- **Module Manifest ([`go.mod`](./go.mod))**:
  - Module path: `github.com/datosbolivia/open-knowledge-format/src`
  - External dependency: `gopkg.in/yaml.v3 v3.0.1`
- **Executable & Library Targets**:
  - [`./cmd/okf/README.md`](./cmd/okf/README.md): `go build -o ../bin/okf ./cmd/okf`
  - [`./adapters/inbound/cli/README.md`](./adapters/inbound/cli/README.md): `go build -o ../bin/datamesh ./adapters/inbound/cli`
  - [`./adapters/inbound/cshared/README.md`](./adapters/inbound/cshared/README.md): `go build -buildmode=c-shared -o libdatamesh.so ./adapters/inbound/cshared`
  - [`./adapters/inbound/wasm/README.md`](./adapters/inbound/wasm/README.md): `GOOS=js GOARCH=wasm go build -o datamesh.wasm ./adapters/inbound/wasm`

## Invariants

1. **Strict Hexagonal Dependency Direction**: [`./domain/README.md`](./domain/README.md) has zero internal imports; [`./ports/README.md`](./ports/README.md) imports only `context` and `domain`; [`./usecases/README.md`](./usecases/README.md) imports only `domain` and `ports`; [`./adapters/outbound/README.md`](./adapters/outbound/README.md) imports only `domain` and `ports/outbound`.
2. **Deterministic Conformance & Governance**: Validation (`ValidateConceptContent`, `ValidateBundle`, `ValidateTriad`), SemVer diffing (`DiffBundles`), attestation (`AttestComputation`), policy evaluation (`EvaluateQueryWithProfile`), and SKOS SQL generation (`GenerateCrossDatasetJoinSQL`) produce deterministic outputs for identical inputs.
3. **SSRF & Traversal Confinement**: HTTP/MCP adapters enforce `validateOutboundURL` and `isForbiddenLocalRef`; `FileStorage` confines paths to `baseDir` via `resolveSafePath`.

## Side Effects

- Delegates CLI I/O, HTTP server binding, outbound HTTP requests, C-heap allocations, WASM global registration, subprocess script execution, and local filesystem reads/writes through [`./cmd/README.md`](./cmd/README.md), [`./usecases/README.md`](./usecases/README.md), and [`./adapters/README.md`](./adapters/README.md).

## Verification

```bash
cd src && go test ./...
```
