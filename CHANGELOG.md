# Changelog — Open Knowledge Format (`open-knowledge-format`)

Todos los cambios notables en la rama `feat/rfc0002-layered-protocol-v0.4` están documentados aquí.

## [v0.4.1] — 2026-11-23

Hardening criptográfico RFC-0002, conformidad W3C JSON-LD 1.1 `v0.4`, buscador hexagonal (`SearchPort`) y MCP Streamable HTTP `2025-03-26`, manteniendo `src/go.mod` con una sola dependencia externa (`gopkg.in/yaml.v3`, `CGO_ENABLED=0` y compilación `js/wasm` limpia).

### Seguridad y Gobernanza RFC-0002
- **Paso 2 con DPoP y Content-Digest (`RES-P0-01`, `RES-P0-02`):** Exige `Authorization: DPoP <grant_id>`, prueba EdDSA `DPoP` JWT (`VerifyDPoPProof`, RFC 9449), thumbprint RFC 7638 (`ComputeEd25519JKT`), `Content-Digest` RFC 9530 y anti-replay de nonces de desafío `428` y `jti` DPoP en `src/domain/layers.go`, `src/adapters/inbound/httpserver/grants.go` y `src/adapters/inbound/httpserver/server.go`. Rechaza portadores planos `X-OKF-Grant-ID` en capas `L2`/`L3`.
- **Persistencia, ACL y AuditEscrow (`RES-P0-04`):** Añade puertos `GovernanceStorePort` (`src/ports/outbound/governance_store.go`) y `CustodianACLPort` (`src/ports/outbound/auth.go`), implementados en `FileGovernanceStore` (`src/adapters/outbound/storage/file_governance_store.go`) y `FileCustodianACL` (`src/adapters/outbound/storage/custodian_acl.go`, reglas YAML/JSON por `subject_id`, `layers` y `resources` probadas en `storage_test.go`), `consumeGrantWithACL` (`httpserver/grants.go`), `AccessLayerMeets` y carga de llave oversight X25519 (`ParseOversightX25519PublicKey` / `LoadOversightX25519PublicKey` en `src/domain/layers.go`), flags de gobernanza/ACL/oversight en `okf serve` (`cmd/okf/main.go`, `main_test.go`), cadena hash de `OKF-Receipt`, `ComputeActorPseudonym` y `AuditEscrowEnvelope` (X25519 + HKDF-SHA256 RFC 5869 + AES-256-GCM).
- **PKI Multi-CA y Pinning (`RES-P0-03`):** Reindexa `CRLCache` por `(profileID, issuerCertHash)` en `src/domain/pki.go`, falla cerrado ante `NextUpdate.IsZero()`, y añade `RootCASHA256` (`VerifyRootCAPin`) + `RequireOCSP`.
- **SSRF Netguard y Hardening de Contratos (`RES-P0-06`, `RES-P0-08`):** Extrae `src/adapters/outbound/netguard/safedialer.go` (`EgressPolicy`, bloqueo incondicional de `169.254.0.0/16`, `fe80::/10`, `0.0.0.0/8`), delega `httpserver/security.go`, endurece `usecases/interact_and_translate.go` (`method`, `body_template`, `headers`, `secret_ref`, specs OpenAPI locales en `bundleRoot`, `workdir`, `env_allowlist`, timeout) y `usecases/run.go` (sin `os.Environ()`, `exec.CommandContext`), y corrige colisiones/SQLi `@<k>\b` en `usecases/diff_and_attest.go`. Expone `POST /api/attest` (`501 L1_ATTEST_NOT_ENABLED`).

### Conformidad W3C, SearchPort y MCP `2025-03-26`
- **Contexto W3C v0.4 autocontenido (`RES-P0-09`):** Publica `ns/v0.4.jsonld` embebido en `src/domain/ns_v04.jsonld` (`EmbeddedContextV04`, `urn:okf:ns:v0.4`), `schemas/okf-concept.v0.4.schema.json`, aceptación retrocompatible de `v0.3#` y `v0.4#` en `policy.go`, y negociación `Accept: application/ld+json` (`dcat:Catalog`) en `/api/catalog`.
- **SearchPort (`feat(search)`):** Define `SearchPort`, adaptadores Typesense / InMem (`src/adapters/outbound/search/`) con filtro fail-closed de capa `L3` vía `Manifest.AccessLayer`, caso de uso `SearchKnowledgeUseCase` y endpoint `/api/search`.
- **MCP `2025-03-26` (`RES-P0-10`, `RES-P2-03`):** Añade `Mcp-Session-Id`, `GET /mcp` SSE (`SetWriteDeadline` limpio), `DELETE /mcp` (`204`), guard `Origin`, `ping -> {}`, `capabilities.experimental.okf`, `_meta.okf_conformant_request` / `_meta.okf_policy_challenge` / `_meta.okf_receipt`, `auth.type: "layered"` y versión `0.4.1` en `cmd/okf/main.go`, `/health` y `/.well-known/okf.json`.
- **Hoja de ruta, Especificación y Benchmarks (`ROADMAP.md`, `SPEC.md`, `docs/proyecto-grado/`):** Registra auditoría arquitectónica `v0.4.1 → v1.0.0`, benchmarks de dominio/motor (`src/domain/bench_test.go`, `src/adapters/outbound/engine/bench_test.go`), dictamen técnico y documentación de tesis en `docs/proyecto-grado/`.

## [v0.4.0] — 2026-11-21

- Introduce protocolo por capas RFC-0002 (`L0`–`L3`), niveles `LoA-0`..`LoA-3`, desafíos `428 POLICY_CONSENT_REQUIRED`, recibos `OKF-Receipt`, `AuditEscrow`, perfiles PKI (`schemas/pki_profiles.yaml`), verificador X.509 (`firmadigital.bo` CRL/OCSP / Ciudadanía Digital OIDC) y conectividad de conectores externos.
