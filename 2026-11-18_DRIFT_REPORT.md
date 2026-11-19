# EGM Contract & Codebase Drift Report (2026-11-18)

## README.md

- **Legacy Python `reference_agent` Packaging & CLI (`README.md` §§ "Install", "How the reference agent works", "Run")**: `README.md` instructs running `.venv/bin/pip install -e .[dev]` and `.venv/bin/python -m reference_agent enrich --source bq --dataset <project>.<dataset> --web-seed-file <path/to/seeds.txt> --out ./bundles/<name>` (referencing a `fetch_url` crawler tool), but the repository contains no `pyproject.toml`, `setup.py`, or `reference_agent` Python package; ingestion and bundle operations are implemented in the Go engine (`src/`) and `connectors/`.
- **Unimplemented `TrustVerifierPort` Interface (`README.md` § "Specification-Driven Design (SDD) & Formal Architecture")**: `README.md` lists `TrustVerifierPort` under "Abstract Hexagonal Ports", whereas `src/ports/outbound/` defines no `TrustVerifierPort` interface; Ed25519 signature, OpenSSH key, SHA-256, and `did:github` verification are implemented directly as pure functions in `src/domain/crypto.go` (`VerifyEd25519Signature`, `ParseOpenSSHEd25519PublicKey`, `VerifySHA256`, `VerifyGitHubDID`).

## connectors/README.md

- **`okf run` Invocation Syntax Divergence (`connectors/README.md` § "1. Conector CKAN — Ejecución Directa con `okf run`")**: Examples invoke `./bin/okf run python3 connectors/ckan/read_ckan.py --url ... --limit 5 --out ...`, whereas `usecases.ExecuteScript` (`src/usecases/run.go:59-103`) requires `<script_path>` (`connectors/ckan/read_ckan.py`) as the first positional argument (it automatically invokes `python3` for `.py` scripts and fails with `script not found at 'python3'` if `python3` is passed as `<script_path>`). Additionally, `parseFlexibleFlags` (`src/cmd/okf/main.go:440-455`) hoists all `-` prefixed tokens to the `okf run` `FlagSet` without stopping at `--`, causing unrecognized child script flags (`--url`, `--limit`, `--package-id`, `--out`) to be rejected by `flag.NewFlagSet("run", flag.ExitOnError)`.

## src/README.md

No drift detected.

## src/domain/README.md

No drift detected.

## src/usecases/README.md

- **Missing Explicit Export Citations (`src/usecases/audit.go`, `src/usecases/ingest_as_is.go`)**:
  - `src/usecases/ingest_as_is.go:88` exports `(*AsIsIngestUseCase).ExportCKANDataPackage(ctx context.Context, dp *domain.DataProduct) ([]byte, error)` (implementing `inbound.InteroperabilityServicePort.ExportCKANDataPackage`), which is omitted from the `[ingest_as_is.go:AsIsIngestUseCase]` method list in `src/usecases/README.md` (only `Ingest`, `DiscoverWellKnown`, `ExportFrictionlessDataPackage`, and `ExportDCAT` are listed).
  - `src/usecases/audit.go:15-31` exports `AuditSeverity` (`AuditError`, `AuditWarning`, `AuditInfo`) and `AuditIssue`, which are used by `AuditReport` but not explicitly cited with `[audit.go:symbol]` notation in `src/usecases/README.md`.

## src/adapters/outbound/manifests/README.md

No drift detected.

## src/cmd/okf/README.md

No drift detected.
