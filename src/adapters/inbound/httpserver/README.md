# Shared HTTP, Proxy & MCP Server Adapter (`src/adapters/inbound/httpserver`)

## Overview & Role

Importable inbound adapter package providing the unified HTTP REST API, SSRF-guarded CORS proxy, and Model Context Protocol (MCP) JSON-RPC 2.0 server shared by both [`cmd/okf`](../../cmd/okf/README.md) (`okf serve`) and [`adapters/inbound/cli`](../cli/README.md) (`datamesh serve`).

## Interface

- **Server Construction (`[server.go:ServerConfig]`, `[server.go:Dependencies]`, `[server.go:NewMux]`, `[server.go:StartServer]`)**:
  - `GET /health`: Service health and version (`0.4.1`).
  - `GET /.well-known/okf.json`, `GET /.well-known/datamesh.json`, `GET /.well-known/okf-context.jsonld`: Sovereign node discovery (`schema_version: "0.4.1"`, `auth.type: "layered"`, `context_urn: "urn:okf:ns:v0.4"`) and embedded W3C JSON-LD 1.1 `@context` (`domain.EmbeddedContextV04`).
  - `POST /okf/v1/grants` & Step 2 DPoP (`[grants.go:grantRegistry]`): Backed by `outbound.GovernanceStorePort` (default `storage.NewFileGovernanceStore("")`) and `outbound.CustodianACLPort`, verifying Ed25519 adhesion signatures, atomic 428 challenge nonces, RFC 9449 `DPoP` + RFC 7638 `cnf.jkt` + `jti` replay protection, RFC 9530 `Content-Digest`, hash-chained `OKF-Receipt`, and optional HKDF-SHA256 `AuditEscrow`.
  - `GET /proxy?url=<target_url>`: Optional CORS proxy gated by `EnableProxy` and `[security.go:ValidateOutboundURL]` (`netguard`).
  - `GET /api/catalog?url=<optional_url>`: Federated or targeted catalog discovery with `Accept: application/ld+json` (`dcat:Catalog`) negotiation.
  - `GET|POST /api/search`: `SearchPort` endpoint filtering out `L3` resources for unauthenticated callers.
  - `POST /api/query` (deprecated `/api/sql` alias): Layered (`L0`–`L3`) query endpoint enforcing `403 L1_RAW_SQL_PROHIBITED`, `428 POLICY_CONSENT_REQUIRED`, and `401 DPoP` proof-of-possession; `POST /api/attest` returns `501 L1_ATTEST_NOT_ENABLED` (`v0.5.0`).
  - `GET|POST|DELETE /mcp`: Streamable HTTP MCP (`2025-03-26`) endpoint supporting `Origin` validation, `Mcp-Session-Id`, `GET` SSE (`SetWriteDeadline` cleared), `DELETE` (`204`), `ping -> {}`, `L3` `okf.context_isolation`, and `_meta.okf_conformant_request` / `_meta.okf_receipt` / `_meta.okf_policy_challenge`.
- **Network & Path Guards ([`security.go`](./security.go) -> `adapters/outbound/netguard`)**:
  - `[security.go:HostIsBlocked]`: Delegates to `netguard.HostIsBlocked` blocking empty hosts, `localhost`, loopback, RFC1918 private, link-local (`169.254.0.0/16`, `fe80::/10`), multicast, and unspecified (`0.0.0.0/8`) IP addresses.
  - `[security.go:ValidateOutboundURL]`: Enforces `OE6` (`http`/`https` schemes only) and SSRF host validation via `netguard.ValidateOutboundURL`.
  - `[security.go:IsRemoteOrTriad]` & `[security.go:IsForbiddenLocalRef]`: Rejects `file://`, UNC paths, absolute paths, drive-letter paths, and `..` traversal segments on remote calls.

## Invariants

- **Structured JSON Error Encoding**: All HTTP error responses serialize via `json.NewEncoder` (`writeJSONError`), preventing broken JSON when upstream error strings contain quotes or control characters.
- **Policy Enforcement Mapping**: `domain.ErrPolicyViolation` maps deterministically to HTTP `403 Forbidden` on `/api/sql` and `isError: true` in MCP `tools/call`.
- **Explicit Feature Flags**: `EnableCors`, `EnableProxy`, and `EnableMcp` strictly control CORS header emission and `/proxy` / `/mcp` availability.

## Verification

```bash
cd src && go test ./adapters/inbound/httpserver/...
```
