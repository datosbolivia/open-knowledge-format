# Conectores y Servicios de Integración OKF

Este directorio contiene los conectores y servicios ejecutables para la ingesta, cosecha y sincronización bidireccional entre el estándar **Open Knowledge Format (OKF v0.2)** y plataformas externas de catalogación y almacenamiento de datos.

## Conectores Disponibles

| Conector / Servicio | Tipo | Protocolos / Contratos | Descripción |
| :--- | :--- | :--- | :--- |
| [`ckan`](./ckan/index.md) | `dcat:DataService` | `openapi` (v3.1), `owl-cli` (`read_ckan.py`) | Lector y cosechador de instancias CKAN. Convierte paquetes de Action API v3 en bundles OKF (`index.md` + `datapackage.yaml`). |
| [`gcp-knowledge-catalog`](./gcp-knowledge-catalog.md) | Guía & Tooling | Google Cloud Dataplex / `kcmd` | Publicación e ingesta bidireccional entre bundles OKF y Google Cloud Knowledge Catalog EntryGroups. |

---

## 1. Conector CKAN (`connectors/ckan/`)

El conector CKAN está modelado como un nodo ciudadano de primera clase dentro del grafo de conocimiento OKF bajo la especificación **SPEC.md §14.3**:

- **Declaración Semántica:** [`connectors/ckan/index.md`](./ckan/index.md)
- **Contrato CLI Local:** [`connectors/ckan/owl-cli.yaml`](./ckan/owl-cli.yaml)
- **Contrato OpenAPI Remoto:** [`connectors/ckan/openapi.yaml`](./ckan/openapi.yaml)
- **Script Ejecutor:** [`connectors/ckan/read_ckan.py`](./ckan/read_ckan.py)

### Ejecución Directa con `okf run` y Traducción Biyectiva con `okf translate`

Para rastrear la ejecución con linaje criptográfico (SHA-256 del script `.py`) en `log.md`, pasa las banderas de `okf` antes de `<script_path>` (`okf run` invoca `python3` automáticamente para scripts `.py` y reenvía los argumentos posteriores intactos al conector):

```bash
# Cosechar datasets de un portal CKAN público
./bin/okf run -target "ckan:datos_gob_bo" connectors/ckan/read_ckan.py --url https://datos.gob.bo --limit 5 --out ./bundles/cosecha_ckan/

# Cosechar un dataset específico por slug o ID
./bin/okf run -target "ckan:datos_gob_bo" connectors/ckan/read_ckan.py --url https://datos.gob.bo --package-id presupuesto-general-2024 --out ./bundles/

# Traducción biyectiva sin pérdida de un paquete JSON CKAN a OKF Markdown (preservando _extras.ckan)
./bin/okf translate ckan_package.json -from ckan -to okf
```

### Inspección Sintetizada

El motor de metadatos unificado de OKF sintetiza los contratos OpenAPI y CLI en una vista unificada para agentes y humanos:

```bash
./bin/okf inspect connectors/ckan/index.md
```

---

## Interface

- **`[ckan/read_ckan.py:slugify]`**: `slugify(text: str) -> str` — Normalizes arbitrary Unicode strings to lowercase ASCII alphanumeric slugs (default `"dataset"`).
- **`[ckan/read_ckan.py:fetch_json]`**: `fetch_json(url: str, headers: Optional[Dict[str, str]] = None, timeout: int = 15) -> Dict[str, Any]` — Executes HTTP/HTTPS `GET` requests against CKAN Action API v3 JSON endpoints.
- **`[ckan/read_ckan.py:ckan_package_to_okf]`**: `ckan_package_to_okf(pkg: Dict[str, Any], base_url: str) -> Tuple[Dict[str, Any], str]` — Transforms a CKAN package dictionary into a Frictionless DataPackage manifest (`datapackage.yaml` / `datapackage.json`) and an OKF `index.md` document with `skos` anchors (default `https://www.wikidata.org/wiki/Q1172284`).
- **`[ckan/read_ckan.py:harvest_ckan]`**: `harvest_ckan(base_url: str, query: str = "", package_id: str = "", limit: int = 10, token: str = "", out_dir: Optional[str] = None) -> List[Dict[str, Any]]` — Queries `/api/3/action/package_show` or `/api/3/action/package_search` and writes `<out_dir>/<pkg_slug>/datapackage.{yaml,json}` + `index.md`.
- **`[ckan/read_ckan.py:main]`**: CLI entrypoint parsing `--url`/`-u`, `--query`/`-q`, `--package-id`/`-p`, `--limit`/`-l` (`10`), `--token`/`-t`, and `--out`/`-o`.
- **Service Contracts**: [`./ckan/index.md`](./ckan/index.md) (`type: dcat:DataService`, `id: ckan-reader-service`), [`./ckan/owl-cli.yaml`](./ckan/owl-cli.yaml), [`./ckan/openapi.yaml`](./ckan/openapi.yaml), and [`./gcp-knowledge-catalog.md`](./gcp-knowledge-catalog.md).

## Invariants

- **URL Scheme Restriction (`[ckan/read_ckan.py:fetch_json]`)**: Rejects any URL scheme other than `http` or `https` with `ValueError`.
- **Semantic Anchor Fallback (`[ckan/read_ckan.py:ckan_package_to_okf]`)**: Guarantees at least one `skos` URI on generated `dataset` manifests, defaulting to `https://www.wikidata.org/wiki/Q1172284` when CKAN `extras` and `tags` contain no HTTP(S) URIs.
- **Optional PyYAML Fallback (`[ckan/read_ckan.py:harvest_ckan]`)**: Emits `datapackage.yaml` when `yaml` (`PyYAML`) is available and falls back to `datapackage.json` otherwise.

## Side Effects

- **Outbound Network & Filesystem I/O (`[ckan/read_ckan.py:fetch_json]`, `[ckan/read_ckan.py:harvest_ckan]`, `[ckan/read_ckan.py:main]`)**: Issues HTTP(S) `GET` requests to remote CKAN portals, creates `<out_dir>/<pkg_slug>/` directories and writes `datapackage.{yaml,json}` and `index.md` when `--out` is set, prints JSON reports to `stdout`/`stderr`, and exits `1` on failure.

## Verification

```bash
cd src && go run ./cmd/okf validate ../connectors/ckan
```
