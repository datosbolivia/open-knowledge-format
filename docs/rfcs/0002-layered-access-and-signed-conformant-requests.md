# RFC 0002: OKF Layered Access & Signed Conformant Requests (L0–L3)

* **Status:** Normative Draft (Target: `v0.4.0`)
* **Date:** 2026-11-21
* **Target Profile:** `level-1-contracts`, `level-2-sovereign`
* **Supersedes / Extends:** OKF/ODKF v0.3 `SPEC.md §11`, `§14`, `§15`
* **Dependencies:** RFC 8785 (JCS), RFC 9421 (HTTP Message Signatures), RFC 9530 (Digest Fields), RFC 9449 (DPoP), RFC 8705 (mTLS), RFC 5280 (X.509 PKI), RFC 5652 (CMS), RFC 7515/7516 (JWS/JWE), W3C ODRL 2.2, W3C DPV, MCP `2025-03-26`.

---

## 1. Motivation & Scope

Existing sovereign dataspace protocols (e.g., IDSA Dataspace Protocol / Eclipse EDC) require multi-party contract negotiation across 4–7 network round-trips and bidirectional webhooks, forcing every data consumer to deploy and operate a persistent public connector. While suited for industrial B2B consortia, this architecture creates prohibitive operational barriers for public-sector, scientific, journalistic, and Global South data ecosystems where usage policies are **public, version-pinned contracts of adhesion**.

This RFC defines:
1. A progressive **4-Layer Access Architecture (`L0`–`L3`)** allowing zero-infrastructure static consumption at `L0`, attested parameterized access at `L1`, governed analytical queries at `L2`, and sovereign clean-room / G2G nominal compute-to-data at `L3`.
2. The **2-Step Signed Conformant Request Protocol**, collapsing authentication, legal policy acceptance (`policy_jcs_sha256` + `dpv:Purpose`), and authorization into a single cryptographically auditable flow with zero PIN fatigue and zero autonomous signing by LLMs.
3. Strict **Authentication vs. Authorization Orthogonality**, **Audit Escrow** (protecting researchers and journalists from node-operator surveillance), **Fail-Closed PKI Revocation**, and **External LLM Context Isolation** (`allow_external_llm_context: false`).

---

## 2. Layered Access Matrix (`L0`–`L3`)

Every OKF dataset, resource, or service endpoint MUST declare its minimum required access layer (`access_layer: L0 | L1 | L2 | L3`, default `L0` for static open files).

| Layer | Name | Required `LoA` | Transport & Protocols | Compute / Query Modality | Policy & Evidence |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`L0`** | Open Static | `LoA-0` (Anonymous) | HTTP/2 + HTTP/3 `GET`/`HEAD`, RFC 7233 `Range`, `ETag`/`304`, Git/CDN/S3, `llms.txt`, `/.well-known/okf.json` | Direct client-side reads (`Parquet`, `GeoParquet`, `COG`, `PMTiles`, `ZIP#fragment`). Zero dynamic server required. | `allow_all` (`CC0`/`CC-BY`). Integrity via `sha256` + `eddsa-jcs-2022`. |
| **`L1`** | Attributed & Attested Computations *(default MCP / academia / press)* | `LoA-1+` (GitHub immutable `databaseId` + SSH/OIDC, or ORCID OIDC) | HTTP/2 `POST` (TLS 1.3), RFC 9421 + RFC 9530 + DPoP, OpenAPI 3.1, `okf-cli` (discrete-`argv`), MCP (`stdio` / Streamable HTTP `2025-03-26`) | **Free-text SQL PROHIBITED.** Only sanctioned OpenAPI/CLI contracts and **`Attested Computations` (`okf attest`)** encapsulating survey weights and unweighted $k$-anonymity. | Signed `PolicyGrant` (`policy_jcs_sha256`). Returns `AttestationVerdict` + `OKF-Receipt`. |
| **`L2`** | Governed Aggregate Analytics | `LoA-2` / `LoA-3` anti-Sybil (`did:web` institutional, mTLS X.509, or `firmadigital.bo` / eIDAS) | `POST /api/query` (JSON / Arrow IPC; `GET /api/sql` returns `405`), optional Arrow Flight SQL, delegated domain protocols (OGC API, SPARQL 1.1, SDMX REST) | Isolated DuckDB (`READ_ONLY`, `enable_external_access=false`, `lock_configuration=true`) + **AST SQL allowlist** enforcing `HAVING COUNT(DISTINCT subject_id) >= k` and blocking window/string-concat/CTE leaks. | ODRL 2.2 + `dpv:Purpose` + root-subject quota + chained `OKF-Receipt`. |
| **`L3`** | Sovereign Clean-Room / G2G Nominal | `LoA-3` strict (RFC 5280 QES: `firmadigital.bo` ADSIB/ATT Ley 164, eIDAS QES, ICP-Brasil, FirmaEC, AGESIC, DNIe) + explicit Custodian ACL | Asynchronous Compute-to-Data (`POST /api/jobs` -> `202 Accepted` + `GET /api/jobs/{id}` / HMAC webhook), mTLS (RFC 8705), E2E JWE (RFC 7516) / CMS `EnvelopedData` (RFC 5652) | Ephemeral network-isolated sandbox (`--network=none`, read-only rootfs) running signed `okf run` + `OKF_PROVENANCE_OUT`. **`allow_external_llm_context: false` MANDATORY.** | `dpv:LegalBasis` + encrypted Audit Escrow + fail-closed CRL/OCSP + `OKF-Receipt` (+ optional RFC 3161 TSA). |

### 2.1 Normative Layer Rules

- **L1 Free-Text SQL Prohibition (`OE8-L1-NO-RAW-SQL`):** A node serving an `L1` resource MUST reject free-text SQL queries (`POST /api/query` / `POST /api/sql`) with `403 Forbidden` (`error_code: "L1_RAW_SQL_PROHIBITED"`) and direct callers to sanctioned `POST /api/attest` or `okf-cli` contracts.
- **L2 Isolation (`OE8-L2-SANDBOX`):** Any `L2` analytical worker MUST execute against pre-materialized or pre-validated views with `enable_external_access = false` and `lock_configuration = true`, and MUST reject any query failing the AST SQL allowlist with `403 Forbidden`.
- **Fail-Closed Policy Compiler (`OE8-FAIL-CLOSED`):** Any unrecognized `PolicySpec.type`, `Profile`, ODRL `leftOperand`, `operator`, `duty`, or unimplemented privacy mechanism (e.g., `dpv:DifferentialPrivacy` with `epsilon > 0` without a calibrated DP engine) MUST fail closed with `HTTP 422 Unprocessable Entity` (`error_code: "UNENFORCEABLE_POLICY_CONSTRAINT"`).

---

## 3. Levels of Assurance (`LoA`) & Orthogonal Authorization

### 3.1 Identity Tiers

| `LoA` | Canonical Subject Format | Verification Mechanism | Anti-Sybil Grade |
| :--- | :--- | :--- | :--- |
| `LoA-0` | `anonymous` | None | None |
| `LoA-1` | `urn:okf:github:<numeric_databaseId>` / `https://orcid.org/<id>` | GitHub SSH/OIDC (pinned to immutable numeric `databaseId`, never mutable login handle) or ORCID OIDC JWT | Low (attributed) |
| `LoA-2` | `did:web:<domain>` / `urn:okf:x509:<issuer_hash>:<serial>` | `did:web` TLS-verified DID Document + Ed25519 or organizational mTLS X.509 (RFC 8705) | Medium (institutional) |
| `LoA-3` | `urn:okf:qes:<country>:<profile>:<subject_id_hash>` | RFC 5280 X.509 chain validated against trust anchors in `pki_profiles.yaml` + OID check + fail-closed CRL/OCSP | High (legally binding QES) |

### 3.2 Authentication != Authorization

Presenting a cryptographically valid `LoA-3` certificate (e.g., `firmadigital.bo` ADSIB/ATT) **NEVER** grants implicit access to any dataset. Every protected request MUST satisfy:

```text
Authorized(req) :=
    LoA(subject) >= required_loa(resource)
    ∧ RevocationStatus(credential) == VALID
    ∧ PolicyAdhesionHash(grant) == SHA256(JCS(current_policy))
    ∧ CustodianACL(subject, resource, access_layer, dpv_purpose) == ALLOW
```

### 3.3 International PKI & National OIDC Profiles (`pki_profiles.yaml`)

Trust anchors, certificate policy OIDs, and national OIDC / Digital Approval providers are externalized in `schemas/pki_profiles.yaml` (zero hardcoded CAs in Go Core):
- **`bo-adsib-ley164`** (`firmadigital.bo`, AGETIC/ADSIB/ATT Bolivia, Ley N.º 164 & DS 5519): 3 active CRL v2 generations (`firmadigital_bo.crl`, `firmadigital_bo2.crl`, `firmadigital_bo3.crl`, updated every 15 min) + 3 OCSP responders (`/ocsp/`, `/ocsp2/`, `/ocsp3/`) + OIDs for `hardware_token`, `software`, `public_official`, `legal_entity`, and `natural_person`.
- **`bo-ciudadania-digital`** (`developer.ciudadaniadigital.bo`, AGETIC Bolivia, Ley N.º 1080 — `LoA-2`): standard OIDC (`/.well-known/openid-configuration`, `openid profile`) plus **Aprobación de Documentos JSON** (chronological integrity registry), enabling legally binding Step-1 `PolicyAdhesionPayload` consent without requiring a hardware token.
- **`eu-eidas-qes`**: EU LOTL / ETSI EN 319 411-2 QES profiles.
- **`br-icp-brasil`**, **`ec-firmaec`**, **`uy-agesic`**, **`pe-reniec-dnie`**: Regional Latin American RFC 5280 trust profiles using the identical Go `crypto/x509` verifier, plus `orcid-oidc` and `github-oidc` at `LoA-1`.

### 3.4 Custodian-Governed Pluggable Auth (`auth_governance`)

OKF/ODKF does **not** mandate a single authentication technology or external IdP/PKI across institutions. Every auth mechanism is **optative** and governed per node or dataset via `auth_governance`:
- `allowed_methods`: explicit allowlist from `none`, `api_key`, `oauth2`, `oidc`, `ed25519`, `ssh_key`, `mtls`, `digital_signature_x509`, `document_approval`.
- `allowed_providers`: optional allowlist of approved IdP/PKI profile IDs (e.g., `["bo-ciudadania-digital", "keycloak-institucional"]` or `["bo-adsib-ley164"]`).
- `allowed_public_keys`: optional operator-pinned allowlist of trusted machine/user keys (`ssh-ed25519 ...`, `did:key:z6Mk...`, or 64-char hex Ed25519), enabling 100% self-sovereign zero-IdP machine-to-machine or analyst access.
- `require_signature`: boolean controlling whether cryptographic request/adhesion signatures are mandatory or whether institutional OAuth 2.0 / OIDC bearer tokens suffice under internal governance.
- `min_loa`: minimum `LoA` enforced by the custodian.

Nodes advertise their active `auth_governance` rules in `/.well-known/okf.json` and in `428 POLICY_CONSENT_REQUIRED` (`allowed_auth_methods`, `allowed_providers`). Requests using a disallowed method, unapproved provider, or unlisted public key fail closed with `403 AUTH_METHOD_NOT_ALLOWED` / `AUTH_PROVIDER_NOT_ALLOWED` / `PUBLIC_KEY_NOT_ALLOWED`.

---

## 4. Two-Step Signed Conformant Request Protocol

To eliminate hardware-token PIN fatigue (e.g., Jacobitus Total / PKCS#11) while guaranteeing that an autonomous LLM **never** possesses signing keys, protected `L1`–`L3` access uses a 2-step protocol:

### 4.1 Step 1 — Policy Adhesion & Ephemeral Grant (`POST /okf/v1/grants`)

1. **Challenge (`428 Precondition Required`):** When a client requests a protected `L1`–`L3` resource without a valid grant, the node responds with `428 Precondition Required`:
   ```json
   {
     "error_code": "POLICY_CONSENT_REQUIRED",
     "resource_uri": "okf://bolivia/censo/personas",
     "access_layer": "L2",
     "required_loa": "LoA-2",
     "policy_jcs_sha256": "sha256:...",
     "policy_summary": "Zero microdata; k-anonymity >= 5; non-commercial research only.",
     "nonce": "base64url-128bit",
     "expires_at": "2026-11-21T22:15:00Z",
     "grants_endpoint": "/okf/v1/grants"
   }
   ```
2. **Human / Host Consent:**
   - In MCP hosts, the host invokes `elicitation/create` presenting `policy_summary` and `policy_jcs_sha256` to the human operator.
   - The host generates an **ephemeral Ed25519 keypair in RAM** (thumbprint `cnf.jkt`).
   - The human signs the canonical JCS `PolicyAdhesionPayload` (`resource_uri`, `policy_jcs_sha256`, `dpv_purpose`, `nonce`, `ephemeral_jwk`, `iat`, `exp`) using their `LoA-1`..`LoA-3` credential (e.g., SSH agent, OIDC, or Jacobitus Total PKCS#11).
3. **Grant Issuance (`201 Created`):** `POST /okf/v1/grants` verifies the outer signature, `ephemeral_proof_jws`, revocation status, and Custodian ACL, seals an Audit Escrow record (for `L2`/`L3`), and returns a short-lived (15–30 min), DPoP-bound `PolicyGrant`:
   ```json
   {
     "grant_id": "grt_01J...",
     "grant_token": "<JWS compact>",
     "access_layer": "L2",
     "loa": "LoA-3",
     "cnf": { "jkt": "<SHA-256 thumbprint of ephemeral Ed25519 JWK>" },
     "policy_jcs_sha256": "sha256:...",
     "max_queries": 100,
     "expires_at": "2026-11-21T22:30:00Z"
   }
   ```

### 4.2 Step 2 — 1-RTT Signed Queries & Bilateral `OKF-Receipt`

Subsequent queries within the grant window are signed in microseconds by the ephemeral Ed25519 key:
- **HTTP Requests:** Carry `Authorization: DPoP <grant_token>`, `DPoP: <proof-jwt>`, `Content-Digest: sha-256=:<base64>:` (RFC 9530), and `Signature-Input` / `Signature` (RFC 9421) covering `@method`, `@target-uri`, `content-digest`, and `authorization`.
- **MCP Requests:** Carry `_meta.okf_conformant_request` containing `{ grant_id, policy_jcs_sha256, request_digest, ephemeral_signature }`.
- **Bilateral Receipt (`OKF-Receipt`):** Every successful `L1`–`L3` response includes an `OKF-Receipt` header (and JSON/MCP `_meta.okf_receipt`) signed by the node's Ed25519 key containing `receipt_id`, `grant_id`, `policy_jcs_sha256`, `request_digest`, `response_digest`, `prev_receipt_hash` (hash-chained audit log), and `issued_at`.

---

## 5. Audit Escrow & Fail-Closed Revocation

### 5.1 Privacy-Preserving Audit Escrow
- **Operational log (`audit_events` in SQLite WAL `metadata.db`):** Stores ZERO PII. Identifies actors only by rotating `actor_pseudonym = HMAC-SHA256(K_epoch, subject_id)`.
- **Escrow vault (`audit_escrow`, write-only at the node):** Encrypts the full `x5c` certificate chain, `PolicyAdhesionPayload` signature, and CRL/OCSP snapshot using **X25519 + HKDF-SHA256 + AES-256-GCM** under external oversight public keys (e.g., Contraloría / Judiciary). The node operator cannot deanonymize queries without oversight key release.

### 5.2 Fail-Closed Revocation (`metadata.db` WAL)
- Nodes maintain background-synced signed CRLs in `pki_crl_cache` with an O(1) index `pki_revoked_serials` plus optional OCSP Stapling.
- Active `policy_grants` whose certificate serial appears in a newly synced CRL are immediately invalidated.
- If a profile's CRL `nextUpdate` expires and no valid OCSP response is available, `LoA-3` verification MUST fail closed with `503 Service Unavailable` (`error_code: "ERR_REVOCATION_DATA_STALE"`).

---

## 6. External LLM Context Isolation (`allow_external_llm_context`)

Datasets at `L3` (and sensitive `L2` datasets) MUST set `allow_external_llm_context: false` in their policy metadata:
1. HTTP responses include `X-OKF-LLM-Context: local-only`; MCP responses include `_meta.okf.allow_external_llm_context: false`.
2. During MCP `initialize`, hosts capable of enforcing context isolation advertise `capabilities.experimental["okf.context_isolation"] = true`.
3. If a host does **not** advertise `okf.context_isolation`, the server MUST refuse to return `L3` row payloads with `403 Forbidden` (`error_code: "CONTEXT_ISOLATION_REQUIRED"`).
4. Compliant hosts backed by external cloud LLMs MUST withhold raw rows from the LLM prompt and expose only schema summaries, attested aggregates, or opaque local compute handles.

---

## 7. Discovery Schema (`/.well-known/okf.json` v0.4)

Nodes implementing RFC 0002 advertise their supported layers, modalities, auth schemes, and endpoints at `/.well-known/okf.json`:

```json
{
  "schema_version": "0.4.0",
  "protocol": "OKF/ODKF v0.4",
  "rfc_support": ["RFC-0002"],
  "layers": ["L0", "L1", "L2"],
  "modalities": {
    "L0": ["static-http-range", "llms-txt", "dcat-jsonld"],
    "L1": ["attested-computation", "openapi-3.1", "okf-cli", "mcp-streamable-http"],
    "L2": ["governed-sql-post", "ast-allowlist"]
  },
  "auth": {
    "L0": { "type": "none", "required_loa": "LoA-0" },
    "L1": { "type": "signed-conformant-request", "required_loa": "LoA-1", "schemes": ["github-id", "orcid", "ed25519"] },
    "L2": { "type": "signed-conformant-request", "required_loa": "LoA-2", "schemes": ["did:web", "mtls-rfc8705", "x509-qes"] },
    "grants_endpoint": "/okf/v1/grants",
    "receipt_header": "OKF-Receipt"
  },
  "endpoints": {
    "catalog": "/api/catalog",
    "attest": "/api/attest",
    "query": "/api/query",
    "grants": "/okf/v1/grants",
    "mcp": "/mcp",
    "handshake": "/api/v1/handshake"
  },
  "mcp": {
    "transport": "streamable-http",
    "protocol_version": "2025-03-26",
    "supports_elicitation": true,
    "context_isolation_required_layers": ["L3"]
  }
}
```
