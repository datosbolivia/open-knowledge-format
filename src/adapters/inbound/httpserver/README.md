# Shared HTTP, Proxy & MCP Server Adapter (`src/adapters/inbound/httpserver`)

## Overview & Role

Importable inbound adapter package providing the unified HTTP REST API, SSRF-guarded CORS proxy, and Model Context Protocol (MCP) JSON-RPC 2.0 server shared by both [`cmd/okf`](../../cmd/okf/README.md) (`okf serve`) and [`adapters/inbound/cli`](../cli/README.md) (`datamesh serve`).

## Interface

- **Server Construction (`[server.go:ServerConfig]`, `[server.go:Dependencies]`, `[server.go:NewMux]`, `[server.go:StartServer]`)**:
  - `GET /health`: Service health and version (`0.3.0`).
  - `GET /.well-known/okf.json`, `GET /.well-known/datamesh.json`: Sovereign node discovery metadata advertising canonical `@context` (`/.well-known/okf-context.jsonld (URN: urn:okf:ns:v0.3)`) and capabilities (`search`, `sql_query`, `knowledge_graph`, `w3c_translation`, `tool_contracts`, `mcp`, `proxy`).
  - `GET /proxy?url=<target_url>`: Optional CORS proxy gated by `EnableProxy` and `[security.go:ValidateOutboundURL]`.
  - `GET /api/catalog?url=<optional_url>`: Federated or targeted catalog discovery.
  - `GET|POST /api/sql`: Policy-gated SQL subset execution returning HTTP `403 Forbidden` when `errors.Is(err, domain.ErrPolicyViolation)`.
  - `POST /mcp`: JSON-RPC 2.0 MCP endpoint (`initialize`, `tools/list`, `tools/call`, `ping`) exposing built-in tools (`datamesh_discover_catalogs`, `datamesh_search_catalog`, `datamesh_get_dataproduct`, `datamesh_query_resource`, `datamesh_sql_query`, `okf_translate_manifest`, `okf_execute_contract`, `read_resource`) plus dynamically projected `contract_<concept>_<subcommand>` tools discovered from `ServerConfig.BundleDir`.
- **Network & Path Guards ([`security.go`](./security.go))**:
  - `[security.go:HostIsBlocked]`: Blocks empty hosts, `localhost`, loopback, RFC1918 private, link-local, multicast, and unspecified IP addresses.
  - `[security.go:ValidateOutboundURL]`: Enforces `OE6` (`http`/`https` schemes only) and SSRF host validation.
  - `[security.go:IsRemoteOrTriad]` & `[security.go:IsForbiddenLocalRef]`: Rejects `file://`, UNC paths, absolute paths, drive-letter paths, and `..` traversal segments on remote calls.

## Invariants

- **Structured JSON Error Encoding**: All HTTP error responses serialize via `json.NewEncoder` (`writeJSONError`), preventing broken JSON when upstream error strings contain quotes or control characters.
- **Policy Enforcement Mapping**: `domain.ErrPolicyViolation` maps deterministically to HTTP `403 Forbidden` on `/api/sql` and `isError: true` in MCP `tools/call`.
- **Explicit Feature Flags**: `EnableCors`, `EnableProxy`, and `EnableMcp` strictly control CORS header emission and `/proxy` / `/mcp` availability.

## Verification

```bash
cd src && go test ./adapters/inbound/httpserver/...
```
