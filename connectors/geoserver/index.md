---
type: dcat:DataService
id: geoserver-reader-service
nature: geospatial
title: Servicio Lector y Cosechador Multi-Protocolo GeoServer (OGC)
description: Conector ejecutable para descubrir, fusionar y cosechar capas vectoriales y raster desde servidores GeoServer (WFS, WMS, WCS y OGC API - Features) hacia bundles OKF v0.3/v0.4 multi-formato.
conformsTo: https://openknowledge.org/okf/v0.4
publisher:
  name: Open Knowledge Format & DataMesh Core
dimensions:
  - geoserver_url
  - workspace
  - layer_name
  - crs
  - format
skos:
  - https://www.wikidata.org/wiki/Q1503516
  - https://www.wikidata.org/wiki/Q483130
contracts:
  - type: owl-cli
    path: ./owl-cli.yaml
  - type: openapi
    path: ./openapi.yaml
---

# Servicio Lector y Cosechador Multi-Protocolo GeoServer

Este conector integra servidores **GeoServer** y nodos **OGC (WFS / WMS / WCS / OGC API - Features)** directamente como ciudadanos de primera clase en catálogos OKF, preservando en cada capa cosechada:

- **Descarga Multi-Formato WFS (`GetFeature`):** GeoJSON (`application/geo+json`), CSV tabular (`text/csv`, consultable directo con DuckDB), GeoPackage (`.gpkg`), Shapefile ZIP (`shape-zip`), KML, GML 3.2 y GeoParquet (cuando es anunciado en `OperationsMetadata`).
- **Esquemas de Atributos Reales (`DescribeFeatureType`):** Introspección JSON o XSD mapeada automáticamente a `schema.fields` Frictionless en `datapackage.yaml`.
- **Mapas, Leyendas y Raster (`WMS` & `WCS`):** Envolvente espacial (`spatial.bbox` WGS84 + CRS), dimensión temporal ISO-8601, estilos SLD/`LegendURL`, vista previa `GetMap` PNG y descarga raster GeoTIFF (`GetCoverage`).
- **Registro Directo en Catálogo:** Escritura automática en `knowledge/nodes/<slug>/` y registro idempotente en `knowledge/index.md`.

## 1. Ejecución Local Monitoreada (`okf run`)

```bash
# Cosechar capas desde GeoServer público hacia bundles OKF e inventario CSV
okf run -target "geoserver:geobolivia" connectors/geoserver/read_geoserver.py \
  --url https://geobolivia.presidencia.gob.bo/geoserver \
  --limit 5 \
  --out ./bundles/geoserver \
  --inventory ./bundles/geoserver_inventario.csv
```

Para publicar e indexar directamente dentro de un portal como `catalogo-datamesh`:

```bash
python3 connectors/geoserver/read_geoserver.py \
  --url https://geobolivia.presidencia.gob.bo/geoserver \
  --query "municipios" \
  --out ../catalogo-datamesh/knowledge/nodes \
  --catalog-index ../catalogo-datamesh/knowledge/index.md \
  --category "Transversales"
```

## 2. Parámetros Principales

| Parámetro | Flag CLI | Concepto Semántico | Descripción |
| :--- | :--- | :--- | :--- |
| `url` | `--url` / `-u` | `wd:Q1503516` (GeoServer) | URL base del GeoServer o endpoint OGC |
| `workspace` | `--workspace` / `-w` | `okf:namespace` | Workspace específico a cosechar |
| `layer` | `--layer` / `-L` | `okf:dataset_id` | Nombre exacto de capa (ej. `adsib:nodos`) |
| `query` | `--query` / `-q` | `okf:search_query` | Filtro textual sobre título, resumen o keywords |
| `protocols` | `--protocols` | `okf:protocol_list` | `auto` o lista (`wfs,wms,wcs,ogc-api`) |
| `formats` | `--formats` | `okf:output_formats` | Subconjunto de formatos a generar |
| `out` | `--out` / `-o` | `okf:output_directory` | Directorio destino para exportar los bundles OKF |
| `catalog_index` | `--catalog-index` | `okf:catalog_index` | Archivo Markdown del índice federado para registrar nodos |

## 3. Salida Producida

- **Manifiesto de Datos (`datapackage.yaml`):** Todos los formatos descargables de la capa como recursos individuales con `mediatype`, enlace completo y esquema Frictionless de columnas.
- **Documento Semántico (`index.md`):** Frontmatter OKF v0.3/v0.4 con `nature: geospatial`, `spatial.bbox`, `contracts` normativos (`datapackage`, `iso19115`, `openapi`), `skos` y trazabilidad completa en `_extras.geoserver`.
- **Inventario Tabular (`--inventory`):** Archivo CSV consolidado con todas las capas y formatos detectados.
