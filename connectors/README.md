# Conectores y Servicios de Integración OKF

Este directorio contiene los conectores y servicios ejecutables para la ingesta, cosecha y sincronización bidireccional entre el estándar **Open Knowledge Format (OKF v0.2)** y plataformas externas de catalogación y almacenamiento de datos.

## Conectores Disponibles

| Conector / Servicio | Tipo | Protocolos / Contratos | Descripción |
| :--- | :--- | :--- | :--- |
| [`ckan`](./ckan/index.md) | `dcat:DataService` | `openapi` (v3.1), `owl-cli` (`read_ckan.py`) | Lector y cosechador de instancias CKAN. Convierte paquetes de Action API v3 en bundles OKF (`index.md` + `datapackage.yaml`). |
| [`geoserver`](./geoserver/index.md) | `dcat:DataService` | `openapi` (v3.1), `owl-cli` (`read_geoserver.py`) | Lector multi-protocolo GeoServer/OGC (WFS, WMS, WCS, OGC API - Features). Exporta capas con esquemas `DescribeFeatureType`, bbox WGS84 y descargas multi-formato a OKF. |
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

## 2. Conector GeoServer (`connectors/geoserver/`)

El conector GeoServer cosecha servicios OGC (**WFS 2.0/1.1**, **WMS 1.3.0/1.1.1**, **WCS 2.0.1** y **OGC API - Features**) y genera bundles OKF completos con esquemas reales (`DescribeFeatureType`), cajas envolventes WGS84 (`spatial.bbox`), descargas multi-formato (`geojson`, `csv`, `gpkg`, `shp`, `kml`, `gml`, `geoparquet`, `geotiff`, `png`) y registro directo en catálogos federados:

- **Declaración Semántica:** [`connectors/geoserver/index.md`](./geoserver/index.md)
- **Contrato CLI Local:** [`connectors/geoserver/owl-cli.yaml`](./geoserver/owl-cli.yaml)
- **Contrato OpenAPI Remoto:** [`connectors/geoserver/openapi.yaml`](./geoserver/openapi.yaml)
- **Script Ejecutor:** [`connectors/geoserver/read_geoserver.py`](./geoserver/read_geoserver.py)

```bash
# Cosechar capas con trazabilidad criptográfica okf run
./bin/okf run -target "geoserver:geobolivia" connectors/geoserver/read_geoserver.py \
  --url https://geobolivia.presidencia.gob.bo/geoserver --limit 5 --out ./bundles/geoserver/ --inventory ./bundles/geoserver_inv.csv

# Registrar capas directamente en un catálogo OKF (ej. catalogo-datamesh)
python3 connectors/geoserver/read_geoserver.py \
  --url https://geobolivia.presidencia.gob.bo/geoserver --query "limites" \
  --out ../catalogo-datamesh/knowledge/nodes --catalog-index ../catalogo-datamesh/knowledge/index.md
```

---

## Interface

- **`[ckan/read_ckan.py:slugify]`**: `slugify(text: str) -> str` — Normalizes arbitrary Unicode strings to lowercase ASCII alphanumeric slugs (default `"dataset"`).
- **`[ckan/read_ckan.py:fetch_json]`**: `fetch_json(url: str, headers: Optional[Dict[str, str]] = None, payload: Optional[Dict[str, Any]] = None, timeout: int = 15) -> Dict[str, Any]` — Executes HTTP/HTTPS `POST` JSON requests (with `GET` fallback) against CKAN Action API v3 endpoints.
- **`[ckan/read_ckan.py:ckan_package_to_okf]`**: `ckan_package_to_okf(pkg: Dict[str, Any], base_url: str, prefix: str = "") -> Tuple[Dict[str, Any], str]` — Transforms a CKAN package dictionary into a Frictionless DataPackage manifest (`datapackage.yaml`) and an OKF `index.md` document preserving `lineage`, `timestamp`, `dimensions`, and `_extras.ckan`.
- **`[ckan/read_ckan.py:harvest_ckan]`**: `harvest_ckan(...) -> List[Dict[str, Any]]` — Queries `package_show` / `package_search`, writes bundles, optional CSV inventory, and idempotently registers nodes via `--catalog-index`.
- **`[geoserver/read_geoserver.py:normalize_geoserver_base]`**: `normalize_geoserver_base(url: str, workspace: str = "") -> Dict[str, str]` — Normalizes GeoServer base or OGC service URLs into `wfs`, `wms`, `wcs`, and `ogc_api` endpoints.
- **`[geoserver/read_geoserver.py:harvest_geoserver]`**: `harvest_geoserver(...) -> List[Dict[str, Any]]` — Queries WFS (`GetCapabilities` + `DescribeFeatureType`), WMS (`GetCapabilities` + `LegendURL`), WCS (`GetCapabilities`), and OGC API - Features, merges layer metadata, and exports OKF v0.3/v0.4 multi-format bundles, CSV inventories, and catalog index entries.
- **Service Contracts**: [`./ckan/index.md`](./ckan/index.md) (`ckan-reader-service`), [`./geoserver/index.md`](./geoserver/index.md) (`geoserver-reader-service`), and [`./gcp-knowledge-catalog.md`](./gcp-knowledge-catalog.md).

## Invariants

- **URL Scheme Restriction (`OE6`)**: Rejects any URL scheme other than `http` or `https` with `ValueError`.
- **XML XXE Defense (`[geoserver/read_geoserver.py:_parse_xml_safe]`)**: Rejects any XML payload containing `<!DOCTYPE` or `<!ENTITY` before `ElementTree` parsing.
- **Fail-Closed Visibility (`ckan` & `geoserver`)**: Sets `access_layer: L2` and `policy: deny` whenever CKAN `private: true` or GeoServer `--auth-required` / credentials are present.
- **Semantic Anchor Fallback**: Guarantees valid `skos` URIs on generated `dcat:Dataset` manifests (Wikidata `Q1172284` / `Q483130`) and emits only normative `contracts` (`datapackage`, `iso19115`, `openapi`).
- **Optional Dependency Fallbacks**: `read_ckan.py` prefers `ckanapi` with stdlib `urllib` fallback; `read_geoserver.py` works 100% with stdlib XML parsing when `owslib` is absent; both fall back to `datapackage.json` when `PyYAML` is absent.

## Side Effects

- **Outbound Network & Filesystem I/O**: Issues HTTP(S) requests to CKAN or GeoServer endpoints, creates `<out_dir>/<slug>/` directories (`datapackage.{yaml,json}` + `index.md`), optionally writes CSV inventory files and updates `knowledge/index.md`, prints JSON reports to `stdout`/`stderr`, and exits `1` on failure.

## Verification

```bash
./bin/okf validate connectors/ckan
./bin/okf validate connectors/geoserver
pytest connectors/geoserver/test_read_geoserver.py
```
