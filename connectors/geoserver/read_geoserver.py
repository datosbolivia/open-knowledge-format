#!/usr/bin/env python3
"""
read_geoserver.py — Lector y Cosechador Multi-Protocolo de Instancias GeoServer (OGC) a OKF v0.3/v0.4.

Soporta WFS (2.0.0 / 1.1.0 + DescribeFeatureType JSON/XSD), WMS (1.3.0 / 1.1.1 + GetMap/LegendURL),
WCS (2.0.1 + GetCoverage GeoTIFF) y OGC API - Features (/ogc/features/v1/collections), generando
bundles OKF completos (index.md YAML-LD + datapackage.yaml multi-formato con esquemas reales)
e inventario tabular + registro opcional en el catálogo federado.

Usa `owslib` si está disponible o el analizador XML nativo (zero-dependency stdlib) con defensa XXE
y restricción de esquemas HTTP/HTTPS (OE6). Compatible con `okf run`.
"""

from __future__ import annotations

import argparse
import base64
import csv
import datetime
import json
import math
import re
import sys
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Set, Tuple

try:
    import yaml
except ImportError:
    yaml = None

try:
    import owslib  # type: ignore
except ImportError:
    owslib = None

USER_AGENT = "okf-geoserver-reader/0.4.0 (+https://github.com/open-knowledge-format/open-knowledge-format)"

DEFAULT_FORMATS = "geojson,csv,gpkg,shp,kml,gml,geoparquet,geotiff,wms-png"
ALL_PROTOCOLS = ("wfs", "wms", "wcs", "ogc-api")

# Definición de formatos vectoriales WFS y sus alias en Capabilities outputFormat
WFS_FORMAT_SPECS: Dict[str, Dict[str, Any]] = {
    "geojson": {
        "output_format": "application/json",
        "format": "geojson",
        "mediatype": "application/geo+json",
        "aliases": ("application/json", "json", "geojson", "application/geo+json", "application/vnd.geo+json"),
        "description": "Colección vectorial GeoJSON (EPSG:4326)",
    },
    "csv": {
        "output_format": "csv",
        "format": "csv",
        "mediatype": "text/csv",
        "aliases": ("csv", "text/csv"),
        "description": "Tabla CSV exportada vía WFS (consultable por DuckDB/SQL)",
    },
    "gpkg": {
        "output_format": "application/geopackage+sqlite3",
        "format": "gpkg",
        "mediatype": "application/geopackage+sqlite3",
        "aliases": ("application/geopackage+sqlite3", "geopackage", "gpkg"),
        "description": "Base espacial OGC GeoPackage (.gpkg)",
    },
    "shp": {
        "output_format": "shape-zip",
        "format": "shp",
        "mediatype": "application/zip",
        "aliases": ("shape-zip", "shapefile"),
        "description": "Archivo comprimido ESRI Shapefile (ZIP)",
    },
    "kml": {
        "output_format": "application/vnd.google-earth.kml+xml",
        "format": "kml",
        "mediatype": "application/vnd.google-earth.kml+xml",
        "aliases": ("application/vnd.google-earth.kml+xml", "kml", "application/vnd.google-earth.kmz"),
        "description": "Capa geográfica KML",
    },
    "gml": {
        "output_format": "gml32",
        "format": "gml",
        "mediatype": "application/gml+xml",
        "aliases": ("gml32", "application/gml+xml; version=3.2", "text/xml; subtype=gml/3.2", "gml3", "text/xml; subtype=gml/3.1.1"),
        "description": "Documento OGC Geography Markup Language (GML)",
    },
    "geoparquet": {
        "output_format": "application/vnd.apache.parquet",
        "format": "parquet",
        "mediatype": "application/vnd.apache.parquet",
        "aliases": ("application/vnd.apache.parquet", "geoparquet", "parquet", "application/x-parquet"),
        "description": "Columna espacial GeoParquet",
    },
}

DEFAULT_NO_CAP_WFS_FORMATS = ("geojson", "csv", "gpkg", "shp", "kml", "gml")


def slugify(text: str) -> str:
    """Normaliza un texto a slug alfanumérico ASCII con guiones bajos."""
    norm = unicodedata.normalize("NFKD", text or "").encode("ASCII", "ignore").decode("utf-8")
    cleaned = re.sub(r"[^a-zA-Z0-9]+", "_", norm.strip().lower())
    return cleaned.strip("_") or "geoserver_layer"


def validate_http_url(raw_url: str) -> str:
    """Enforce OE6: solo se permiten URLs HTTP/HTTPS con host explícito."""
    cleaned = (raw_url or "").strip()
    parsed = urllib.parse.urlparse(cleaned)
    if parsed.scheme.lower() not in ("http", "https") or not parsed.netloc:
        raise ValueError(f"OE6-INVALID-URL: URL inválida o esquema no permitido '{raw_url}'")
    return cleaned


def _local(tag: str) -> str:
    """Extrae el nombre local de una etiqueta XML con o sin namespace."""
    if "}" in tag:
        return tag.split("}", 1)[1]
    if ":" in tag:
        return tag.split(":", 1)[1]
    return tag


def _attr_href(elem: ET.Element) -> str:
    """Obtiene atributos xlink:href o href de un elemento XML."""
    for k, v in elem.attrib.items():
        if k == "href" or k.endswith("}href") or k.endswith(":href"):
            return str(v).strip()
    return (elem.text or "").strip()


def _child_text(parent: ET.Element, *names: str) -> str:
    """Busca texto del primer hijo directo que coincida por nombre local."""
    wanted = set(names)
    for child in parent:
        if _local(child.tag) in wanted and child.text:
            val = child.text.strip()
            if val:
                return val
    return ""


def _parse_xml_safe(raw_xml: str) -> ET.Element:
    """Parsea XML rechazando DOCTYPE/ENTITY para prevenir ataques XXE."""
    upper = raw_xml.upper()
    if "<!DOCTYPE" in upper or "<!ENTITY" in upper:
        raise ValueError("XXE-REJECTED: el documento XML contiene declaraciones DOCTYPE o ENTITY prohibidas")
    return ET.fromstring(raw_xml)


def build_auth_headers(token: str = "", user: str = "", password: str = "") -> Dict[str, str]:
    """Construye cabeceras de autenticación HTTP Bearer o Basic opcionales."""
    headers: Dict[str, str] = {"User-Agent": USER_AGENT}
    if token:
        headers["Authorization"] = f"Bearer {token.strip()}"
    elif user:
        raw_creds = f"{user}:{password}".encode("utf-8")
        b64 = base64.b64encode(raw_creds).decode("ascii")
        headers["Authorization"] = f"Basic {b64}"
    return headers


def fetch_text(
    url: str,
    headers: Optional[Dict[str, str]] = None,
    timeout: int = 20,
    accept: str = "application/xml, text/xml, application/json;q=0.9, */*;q=0.8",
) -> str:
    """Ejecuta GET HTTP(S) validando esquema OE6."""
    clean_url = validate_http_url(url)
    req_headers = {"Accept": accept, "User-Agent": USER_AGENT}
    if headers:
        req_headers.update(headers)
    req = urllib.request.Request(clean_url, headers=req_headers, method="GET")
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        if resp.status != 200:
            raise RuntimeError(f"HTTP {resp.status} al consultar {clean_url}")
        charset = resp.headers.get_content_charset() or "utf-8"
        return resp.read().decode(charset, errors="replace")


def normalize_geoserver_base(url: str, workspace: str = "") -> Dict[str, str]:
    """Normaliza una URL de GeoServer hacia endpoints OGC WFS, WMS, WCS y OGC API."""
    clean = validate_http_url(url).split("?", 1)[0].rstrip("/")
    suffixes = (
        "/ogc/features/v1/collections",
        "/ogc/features/v1",
        "/wfs",
        "/wms",
        "/wcs",
        "/ows",
    )
    lower = clean.lower()
    for suf in suffixes:
        if lower.endswith(suf):
            clean = clean[: -len(suf)]
            break

    ws = (workspace or "").strip().strip("/")
    root_url = clean
    service_base = clean
    if ws and not clean.lower().endswith(f"/{ws.lower()}"):
        service_base = f"{clean}/{ws}"

    return {
        "root": root_url,
        "service_base": service_base,
        "wfs": f"{service_base}/wfs",
        "wms": f"{service_base}/wms",
        "wcs": f"{service_base}/wcs",
        "ogc_api": f"{service_base}/ogc/features/v1",
    }


def append_query(base_url: str, params: Dict[str, Any]) -> str:
    """Anexa parámetros URL de forma segura sin duplicar '?'."""
    sep = "&" if "?" in base_url else "?"
    qs = urllib.parse.urlencode(params)
    return f"{base_url}{sep}{qs}"


def _valid_bbox(coords: Sequence[Any]) -> Optional[List[float]]:
    """Valida que el bbox tenga exactamente 4 flotantes finitos ordenados [minX, minY, maxX, maxY]."""
    if len(coords) != 4:
        return None
    try:
        vals = [float(c) for c in coords]
    except (TypeError, ValueError):
        return None
    if not all(math.isfinite(v) for v in vals):
        return None
    minx, miny, maxx, maxy = vals
    if minx > maxx or miny > maxy:
        minx, maxx = min(minx, maxx), max(minx, maxx)
        miny, maxy = min(miny, maxy), max(miny, maxy)
    return [round(minx, 6), round(miny, 6), round(maxx, 6), round(maxy, 6)]


def _parse_wgs84_bbox_elem(parent: ET.Element) -> Optional[List[float]]:
    """Extrae WGS84BoundingBox / LatLonBoundingBox / EX_GeographicBoundingBox."""
    for elem in parent.iter():
        lname = _local(elem.tag)
        if lname in ("WGS84BoundingBox", "BoundingBox"):
            lc = _child_text(elem, "LowerCorner")
            uc = _child_text(elem, "UpperCorner")
            if lc and uc:
                lp = lc.split()
                up = uc.split()
                if len(lp) >= 2 and len(up) >= 2:
                    bbox = _valid_bbox([lp[0], lp[1], up[0], up[1]])
                    if bbox:
                        return bbox
        elif lname == "EX_GeographicBoundingBox":
            west = _child_text(elem, "westBoundLongitude")
            south = _child_text(elem, "southBoundLatitude")
            east = _child_text(elem, "eastBoundLongitude")
            north = _child_text(elem, "northBoundLatitude")
            bbox = _valid_bbox([west, south, east, north])
            if bbox:
                return bbox
        elif lname == "LatLonBoundingBox":
            bbox = _valid_bbox([
                elem.attrib.get("minx"),
                elem.attrib.get("miny"),
                elem.attrib.get("maxx"),
                elem.attrib.get("maxy"),
            ])
            if bbox:
                return bbox
    return None


def map_xsd_to_frictionless(raw_type: str) -> str:
    """Mapea tipos XSD/GML/GeoServer a tipos normativos Frictionless sin advertencias."""
    t = (raw_type or "").strip().lower()
    if ":" in t:
        t = t.split(":", 1)[1]
    if any(k in t for k in ("point", "polygon", "linestring", "geometry", "surface", "curve", "multisurface")):
        return "geojson"
    if t in ("int", "integer", "long", "short", "byte", "nonnegativeinteger", "positiveinteger", "biginteger"):
        return "integer"
    if t in ("double", "float", "decimal", "number", "real", "bigdecimal"):
        return "number"
    if t in ("bool", "boolean"):
        return "boolean"
    if t in ("datetime", "timestamp", "date-time"):
        return "datetime"
    if t == "date":
        return "date"
    if t == "time":
        return "time"
    if t in ("string", "varchar", "char", "text", "uuid", "anyuri"):
        return "string"
    return "string" if t else "any"


def parse_wfs_capabilities(xml_text: str) -> Tuple[List[Dict[str, Any]], List[str]]:
    """Analiza un WFS GetCapabilities (2.0.0 o 1.1.0) extrayendo capas y outputFormats anunciados."""
    root = _parse_xml_safe(xml_text)

    # Extraer outputFormats de GetFeature en OperationsMetadata o Capability/Request/GetFeature
    advertised_formats: List[str] = []
    seen_fmts: Set[str] = set()
    for op in root.iter():
        if _local(op.tag) == "Operation" and op.attrib.get("name", "").lower() == "getfeature":
            for param in op.iter():
                if _local(param.tag) == "Parameter" and param.attrib.get("name", "").lower() == "outputformat":
                    for val_el in param.iter():
                        if _local(val_el.tag) == "Value" and val_el.text:
                            v = val_el.text.strip()
                            if v and v not in seen_fmts:
                                seen_fmts.add(v)
                                advertised_formats.append(v)

    layers: List[Dict[str, Any]] = []
    for ft in root.iter():
        if _local(ft.tag) != "FeatureType":
            continue
        name = _child_text(ft, "Name")
        if not name:
            continue
        workspace = name.split(":", 1)[0] if ":" in name else ""
        title = _child_text(ft, "Title") or name
        abstract = _child_text(ft, "Abstract")
        crs = _child_text(ft, "DefaultCRS", "DefaultSRS", "SRS") or "EPSG:4326"

        other_crs: List[str] = []
        keywords: List[str] = []
        metadata_urls: List[Dict[str, str]] = []
        for child in ft:
            cl = _local(child.tag)
            if cl in ("OtherCRS", "OtherSRS") and child.text:
                v = child.text.strip()
                if v and v not in other_crs:
                    other_crs.append(v)
            elif cl == "Keywords":
                for kw in child:
                    if _local(kw.tag) == "Keyword" and kw.text:
                        val = kw.text.strip()
                        if val and val not in keywords:
                            keywords.append(val)
            elif cl == "MetadataURL":
                href = _attr_href(child)
                if href:
                    metadata_urls.append({
                        "url": href,
                        "type": child.attrib.get("type", ""),
                        "format": child.attrib.get("format", ""),
                    })

        bbox = _parse_wgs84_bbox_elem(ft)
        layers.append({
            "layer_name": name,
            "local_name": name.split(":", 1)[-1],
            "workspace": workspace,
            "title": title,
            "abstract": abstract,
            "keywords": keywords,
            "crs": crs,
            "other_crs": other_crs,
            "bbox": bbox,
            "metadata_urls": metadata_urls,
            "advertised_wfs_formats": advertised_formats,
            "protocols": ["wfs"],
        })

    return layers, advertised_formats


def parse_describe_feature_type_json(raw_json: str) -> List[Dict[str, Any]]:
    """Extrae fields Frictionless desde DescribeFeatureType en formato application/json."""
    data = json.loads(raw_json)
    feature_types = data.get("featureTypes") or []
    if not feature_types:
        return []
    props = feature_types[0].get("properties") or []
    fields: List[Dict[str, Any]] = []
    for prop in props:
        fname = str(prop.get("name") or "").strip()
        if not fname:
            continue
        raw_type = str(prop.get("localType") or prop.get("type") or "string")
        ftype = map_xsd_to_frictionless(raw_type)
        entry: Dict[str, Any] = {
            "name": fname,
            "type": ftype,
            "description": f"Atributo {fname} (tipo origen: {raw_type})",
        }
        if prop.get("nillable") is False:
            entry["constraints"] = {"required": True}
        fields.append(entry)
    return fields


def parse_describe_feature_type_xsd(xml_text: str) -> List[Dict[str, Any]]:
    """Fallback XSD XML parser para WFS DescribeFeatureType."""
    root = _parse_xml_safe(xml_text)
    fields: List[Dict[str, Any]] = []
    seen: Set[str] = set()
    for ctype in root.iter():
        if _local(ctype.tag) == "complexType":
            for el in ctype.iter():
                if _local(el.tag) == "element":
                    fname = str(el.attrib.get("name") or "").strip()
                    if not fname or fname in seen:
                        continue
                    seen.add(fname)
                    raw_type = str(el.attrib.get("type") or "xsd:string")
                    ftype = map_xsd_to_frictionless(raw_type)
                    entry: Dict[str, Any] = {
                        "name": fname,
                        "type": ftype,
                        "description": f"Atributo {fname} (tipo XSD: {raw_type})",
                    }
                    if el.attrib.get("nillable") == "false" or el.attrib.get("minOccurs") == "1":
                        entry["constraints"] = {"required": True}
                    fields.append(entry)
    return fields


def fetch_wfs_schema(
    wfs_url: str,
    layer_name: str,
    headers: Optional[Dict[str, str]] = None,
    timeout: int = 20,
) -> List[Dict[str, Any]]:
    """Consulta DescribeFeatureType (JSON preferido, XSD fallback) para obtener el schema real."""
    json_url = append_query(wfs_url, {
        "service": "WFS",
        "version": "2.0.0",
        "request": "DescribeFeatureType",
        "typeNames": layer_name,
        "outputFormat": "application/json",
    })
    try:
        raw = fetch_text(json_url, headers=headers, timeout=timeout, accept="application/json")
        if raw.lstrip().startswith("{"):
            fields = parse_describe_feature_type_json(raw)
            if fields:
                return fields
    except Exception:
        pass

    xsd_url = append_query(wfs_url, {
        "service": "WFS",
        "version": "1.1.0",
        "request": "DescribeFeatureType",
        "typeName": layer_name,
    })
    try:
        raw_xml = fetch_text(xsd_url, headers=headers, timeout=timeout)
        return parse_describe_feature_type_xsd(raw_xml)
    except Exception:
        return []


def _parse_temporal_dimension(layer_el: ET.Element) -> Optional[Dict[str, str]]:
    """Extrae dimensión temporal ISO-8601 si WMS anuncia Dimension name='time'."""
    for child in layer_el:
        if _local(child.tag) in ("Dimension", "Extent") and child.attrib.get("name", "").lower() == "time":
            val = (child.text or "").strip()
            if not val:
                continue
            if "/" in val:
                parts = [p.strip() for p in val.split("/") if p.strip()]
                if len(parts) >= 2:
                    out: Dict[str, str] = {}
                    if re.match(r"^\d{4}-\d{2}-\d{2}", parts[0]):
                        out["start"] = parts[0]
                    if re.match(r"^\d{4}-\d{2}-\d{2}", parts[1]):
                        out["end"] = parts[1]
                    if out:
                        return out
    return None


def parse_wms_capabilities(xml_text: str) -> Dict[str, Any]:
    """Analiza WMS GetCapabilities (1.3.0 / 1.1.1) incluyendo estilos, LegendURL y bboxes."""
    root = _parse_xml_safe(xml_text)

    service_fees = ""
    service_constraints = ""
    for svc in root.iter():
        if _local(svc.tag) == "Service":
            service_fees = _child_text(svc, "Fees")
            service_constraints = _child_text(svc, "AccessConstraints")
            break

    layers: List[Dict[str, Any]] = []

    def walk_layer(
        el: ET.Element,
        parent_crs: List[str],
        parent_attribution: str,
        parent_bbox: Optional[List[float]],
    ) -> None:
        own_crs: List[str] = list(parent_crs)
        own_attribution = parent_attribution
        own_bbox = parent_bbox
        for child in el:
            cl = _local(child.tag)
            if cl in ("CRS", "SRS") and child.text:
                v = child.text.strip()
                if v and v not in own_crs:
                    own_crs.append(v)
            elif cl == "Attribution":
                atitle = _child_text(child, "Title")
                if atitle:
                    own_attribution = atitle
            elif cl in ("EX_GeographicBoundingBox", "LatLonBoundingBox"):
                parsed_b = _parse_wgs84_bbox_elem(el)
                if parsed_b:
                    own_bbox = parsed_b

        name = _child_text(el, "Name")
        if name:
            title = _child_text(el, "Title") or name
            abstract = _child_text(el, "Abstract")
            keywords: List[str] = []
            styles: List[Dict[str, str]] = []
            legend_url = ""
            metadata_urls: List[Dict[str, str]] = []

            for child in el:
                cl = _local(child.tag)
                if cl == "KeywordList":
                    for kw in child:
                        if _local(kw.tag) == "Keyword" and kw.text:
                            v = kw.text.strip()
                            if v and v not in keywords:
                                keywords.append(v)
                elif cl == "Style":
                    st_name = _child_text(child, "Name")
                    st_title = _child_text(child, "Title") or st_name
                    st_legend = ""
                    for sub in child:
                        if _local(sub.tag) == "LegendURL":
                            for ol in sub:
                                if _local(ol.tag) == "OnlineResource":
                                    st_legend = _attr_href(ol)
                                    if st_legend and not legend_url:
                                        legend_url = st_legend
                                    break
                    if st_name:
                        styles.append({"name": st_name, "title": st_title, "legend_url": st_legend})
                elif cl == "MetadataURL":
                    fmt = _child_text(child, "Format")
                    href = ""
                    for ol in child:
                        if _local(ol.tag) == "OnlineResource":
                            href = _attr_href(ol)
                            break
                    if href:
                        metadata_urls.append({
                            "url": href,
                            "type": child.attrib.get("type", ""),
                            "format": fmt,
                        })

            workspace = name.split(":", 1)[0] if ":" in name else ""
            layers.append({
                "layer_name": name,
                "local_name": name.split(":", 1)[-1],
                "workspace": workspace,
                "title": title,
                "abstract": abstract,
                "keywords": keywords,
                "crs": own_crs[0] if own_crs else "EPSG:4326",
                "other_crs": own_crs[1:],
                "bbox": own_bbox,
                "styles": styles,
                "legend_url": legend_url,
                "metadata_urls": metadata_urls,
                "temporal": _parse_temporal_dimension(el),
                "attribution": own_attribution,
                "fees": service_fees,
                "access_constraints": service_constraints,
                "protocols": ["wms"],
            })

        for child in el:
            if _local(child.tag) == "Layer":
                walk_layer(child, own_crs, own_attribution, own_bbox)

    for cap in root.iter():
        if _local(cap.tag) == "Capability":
            for child in cap:
                if _local(child.tag) == "Layer":
                    walk_layer(child, [], "", None)
            break

    return {
        "layers": layers,
        "fees": service_fees,
        "access_constraints": service_constraints,
    }


def parse_wcs_capabilities(xml_text: str) -> List[Dict[str, Any]]:
    """Analiza WCS 2.0.1 GetCapabilities extrayendo coberturas raster GeoTIFF."""
    root = _parse_xml_safe(xml_text)
    coverages: List[Dict[str, Any]] = []
    for cs in root.iter():
        if _local(cs.tag) != "CoverageSummary":
            continue
        cov_id = _child_text(cs, "CoverageId", "Identifier")
        if not cov_id:
            continue
        # WCS 2.0 usa '__' a veces en lugar de ':' para workspace
        norm_name = cov_id.replace("__", ":", 1) if "__" in cov_id and ":" not in cov_id else cov_id
        workspace = norm_name.split(":", 1)[0] if ":" in norm_name else ""
        title = _child_text(cs, "Title") or norm_name
        abstract = _child_text(cs, "Abstract")
        bbox = _parse_wgs84_bbox_elem(cs)
        cov_subtype = _child_text(cs, "CoverageSubtype")
        coverages.append({
            "layer_name": norm_name,
            "wcs_coverage_id": cov_id,
            "local_name": norm_name.split(":", 1)[-1],
            "workspace": workspace,
            "title": title,
            "abstract": abstract,
            "crs": "EPSG:4326",
            "bbox": bbox,
            "coverage_subtype": cov_subtype,
            "protocols": ["wcs"],
        })
    return coverages


def parse_ogc_api_collections(raw_json: str, ogc_api_url: str) -> List[Dict[str, Any]]:
    """Analiza respuesta JSON de OGC API - Features (/ogc/features/v1/collections?f=json)."""
    data = json.loads(raw_json)
    collections = data.get("collections") or []
    layers: List[Dict[str, Any]] = []
    for col in collections:
        cid = str(col.get("id") or "").strip()
        if not cid:
            continue
        workspace = cid.split(":", 1)[0] if ":" in cid else ""
        title = str(col.get("title") or cid).strip()
        abstract = str(col.get("description") or "").strip()

        bbox = None
        temporal = None
        extent = col.get("extent") or {}
        sp_bboxes = ((extent.get("spatial") or {}).get("bbox")) or []
        if sp_bboxes and isinstance(sp_bboxes[0], (list, tuple)) and len(sp_bboxes[0]) >= 4:
            bbox = _valid_bbox(sp_bboxes[0][:4])
        tm_intervals = ((extent.get("temporal") or {}).get("interval")) or []
        if tm_intervals and isinstance(tm_intervals[0], (list, tuple)) and len(tm_intervals[0]) >= 2:
            t_out: Dict[str, str] = {}
            if tm_intervals[0][0]:
                t_out["start"] = str(tm_intervals[0][0])
            if tm_intervals[0][1]:
                t_out["end"] = str(tm_intervals[0][1])
            if t_out:
                temporal = t_out

        items_url = ""
        api_url = ""
        for link in col.get("links") or []:
            rel = str(link.get("rel") or "").lower()
            href = str(link.get("href") or "").strip()
            if not href:
                continue
            ltype = str(link.get("type") or "").lower()
            if rel == "items" and ("geo+json" in ltype or "json" in ltype or not items_url):
                items_url = href
            elif rel in ("service-desc", "service"):
                api_url = href
        if not items_url:
            items_url = f"{ogc_api_url.rstrip('/')}/collections/{urllib.parse.quote(cid, safe='')}/items?f=json"

        layers.append({
            "layer_name": cid,
            "local_name": cid.split(":", 1)[-1],
            "workspace": workspace,
            "title": title,
            "abstract": abstract,
            "crs": "EPSG:4326",
            "bbox": bbox,
            "temporal": temporal,
            "ogc_items_url": items_url,
            "ogc_api_doc_url": api_url,
            "protocols": ["ogc-api"],
        })
    return layers


def merge_layer_records(layers_list: List[Dict[str, Any]]) -> List[Dict[str, Any]]:
    """Fusiona metadatos provenientes de WFS, WMS, WCS y OGC API para una misma capa."""
    merged: Dict[str, Dict[str, Any]] = {}
    local_index: Dict[str, List[str]] = {}

    def find_target_key(rec: Dict[str, Any]) -> str:
        full_key = rec["layer_name"].lower()
        if full_key in merged:
            return full_key
        loc = rec.get("local_name", "").lower()
        candidates = local_index.get(loc, [])
        if len(candidates) == 1:
            return candidates[0]
        return full_key

    for rec in layers_list:
        key = find_target_key(rec)
        if key not in merged:
            copy_rec = dict(rec)
            copy_rec["keywords"] = list(rec.get("keywords") or [])
            copy_rec["other_crs"] = list(rec.get("other_crs") or [])
            copy_rec["metadata_urls"] = list(rec.get("metadata_urls") or [])
            copy_rec["styles"] = list(rec.get("styles") or [])
            copy_rec["protocols"] = list(rec.get("protocols") or [])
            merged[key] = copy_rec
            loc = copy_rec.get("local_name", "").lower()
            local_index.setdefault(loc, []).append(key)
        else:
            cur = merged[key]
            for proto in rec.get("protocols") or []:
                if proto not in cur["protocols"]:
                    cur["protocols"].append(proto)
            if not cur.get("title") or cur["title"] == cur["layer_name"]:
                if rec.get("title"):
                    cur["title"] = rec["title"]
            if not cur.get("abstract") and rec.get("abstract"):
                cur["abstract"] = rec["abstract"]
            if not cur.get("bbox") and rec.get("bbox"):
                cur["bbox"] = rec["bbox"]
            if not cur.get("temporal") and rec.get("temporal"):
                cur["temporal"] = rec["temporal"]
            if not cur.get("crs") and rec.get("crs"):
                cur["crs"] = rec["crs"]
            for oc in rec.get("other_crs") or []:
                if oc != cur.get("crs") and oc not in cur["other_crs"]:
                    cur["other_crs"].append(oc)
            for kw in rec.get("keywords") or []:
                if kw not in cur["keywords"]:
                    cur["keywords"].append(kw)
            seen_m = {m.get("url") for m in cur["metadata_urls"]}
            for m in rec.get("metadata_urls") or []:
                if m.get("url") and m["url"] not in seen_m:
                    seen_m.add(m["url"])
                    cur["metadata_urls"].append(m)
            seen_s = {s.get("name") for s in cur["styles"]}
            for s in rec.get("styles") or []:
                if s.get("name") and s["name"] not in seen_s:
                    seen_s.add(s["name"])
                    cur["styles"].append(s)
            for scalar in (
                "legend_url",
                "attribution",
                "fees",
                "access_constraints",
                "wcs_coverage_id",
                "coverage_subtype",
                "ogc_items_url",
                "ogc_api_doc_url",
                "advertised_wfs_formats",
            ):
                if not cur.get(scalar) and rec.get(scalar):
                    cur[scalar] = rec[scalar]

    return list(merged.values())


def _is_wfs_format_supported(
    fmt_key: str,
    advertised_formats: Optional[List[str]],
    explicit_formats: bool = False,
) -> bool:
    """Determina si un formato WFS debe emitirse según lo anunciado en GetCapabilities."""
    spec = WFS_FORMAT_SPECS[fmt_key]
    if advertised_formats:
        adv_lower = [a.lower() for a in advertised_formats]
        for alias in spec["aliases"]:
            if any(alias in adv or adv == alias for adv in adv_lower):
                return True
        return False
    if fmt_key == "geoparquet":
        return explicit_formats
    return fmt_key in DEFAULT_NO_CAP_WFS_FORMATS


def _meaningful_license(fees: str, access_constraints: str) -> str:
    """Extrae una licencia o condiciones de uso significativas (evita ruido vacío o 'none')."""
    for candidate in (access_constraints, fees):
        val = (candidate or "").strip()
        if not val:
            continue
        if val.lower() in ("none", "ninguna", "no conditions apply", "unknown"):
            continue
        return val.splitlines()[0][:120]
    return ""


def geoserver_layer_to_okf(
    layer: Dict[str, Any],
    endpoints: Dict[str, str],
    requested_formats: Optional[Sequence[str]] = None,
    explicit_formats: bool = False,
    auth_required: bool = False,
    prefix: str = "",
) -> Tuple[Dict[str, Any], str]:
    """
    Transforma una capa fusionada de GeoServer en un bundle OKF v0.3/v0.4:
    1. Manifiesto Frictionless DataPackage (`datapackage.yaml`) con todos los formatos y schema real
    2. Documento `index.md` con frontmatter YAML-LD normativo
    """
    layer_name = layer["layer_name"]
    slug = slugify(f"{prefix}{layer_name}" if prefix else layer_name)
    title = (layer.get("title") or layer_name).strip()
    abstract = (layer.get("abstract") or f"Capa geoespacial publicada en GeoServer ({layer_name}).").strip()
    protocols: List[str] = list(layer.get("protocols") or [])
    fields: List[Dict[str, Any]] = list(layer.get("fields") or [])
    bbox: Optional[List[float]] = layer.get("bbox")
    crs: str = layer.get("crs") or "EPSG:4326"
    workspace: str = layer.get("workspace") or ""

    wanted = [f.strip().lower() for f in (requested_formats or DEFAULT_FORMATS.split(",")) if f.strip()]
    wanted_set = set(wanted)

    resources: List[Dict[str, Any]] = []
    supported_format_names: List[str] = []

    # Recursos WFS multi-formato
    if "wfs" in protocols:
        adv = layer.get("advertised_wfs_formats") or []
        wfs_ep = endpoints["wfs"]
        for fmt_key, spec in WFS_FORMAT_SPECS.items():
            if fmt_key not in wanted_set:
                continue
            if not _is_wfs_format_supported(fmt_key, adv, explicit_formats=explicit_formats):
                continue
            dl_url = append_query(wfs_ep, {
                "service": "WFS",
                "version": "1.1.0",
                "request": "GetFeature",
                "typeName": layer_name,
                "outputFormat": spec["output_format"],
                "srsName": "EPSG:4326",
            })
            res_entry: Dict[str, Any] = {
                "name": f"{slug}_{fmt_key}",
                "title": f"{title} ({spec['format'].upper()})",
                "path": dl_url,
                "format": spec["format"],
                "mediatype": spec["mediatype"],
                "description": spec["description"],
            }
            if fields and fmt_key in ("csv", "geojson", "gpkg", "geoparquet"):
                res_entry["schema"] = {"fields": fields}
            resources.append(res_entry)
            supported_format_names.append(spec["format"])

    # Recurso OGC API - Features
    if "ogc-api" in protocols and layer.get("ogc_items_url") and ("geojson" in wanted_set or "ogc-api" in wanted_set):
        resources.append({
            "name": f"{slug}_ogc_api_items",
            "title": f"{title} (OGC API Features GeoJSON)",
            "path": layer["ogc_items_url"],
            "format": "geojson",
            "mediatype": "application/geo+json",
            "description": "Colección de elementos vía OGC API - Features (JSON/GeoJSON)",
            **({"schema": {"fields": fields}} if fields else {}),
        })
        if "geojson" not in supported_format_names:
            supported_format_names.append("geojson")

    # Recurso WCS GeoTIFF (coberturas raster)
    if "wcs" in protocols and ("geotiff" in wanted_set or "tiff" in wanted_set):
        cov_id = layer.get("wcs_coverage_id") or layer_name
        wcs_url = append_query(endpoints["wcs"], {
            "service": "WCS",
            "version": "2.0.1",
            "request": "GetCoverage",
            "coverageId": cov_id,
            "format": "image/tiff",
        })
        resources.append({
            "name": f"{slug}_geotiff",
            "title": f"{title} (GeoTIFF)",
            "path": wcs_url,
            "format": "geotiff",
            "mediatype": "image/tiff",
            "description": "Cobertura raster descargable en formato GeoTIFF vía WCS 2.0.1",
        })
        supported_format_names.append("geotiff")

    # Recursos WMS (vista previa PNG + leyenda)
    if "wms" in protocols and ("wms-png" in wanted_set or "png" in wanted_set):
        wms_ep = endpoints["wms"]
        if bbox:
            bbox_str = f"{bbox[0]},{bbox[1]},{bbox[2]},{bbox[3]}"
            preview_url = append_query(wms_ep, {
                "service": "WMS",
                "version": "1.1.1",
                "request": "GetMap",
                "layers": layer_name,
                "srs": "EPSG:4326",
                "bbox": bbox_str,
                "width": 1024,
                "height": 768,
                "format": "image/png",
                "transparent": "true",
            })
        else:
            preview_url = append_query(wms_ep, {
                "service": "WMS",
                "version": "1.3.0",
                "request": "GetCapabilities",
            })
        resources.append({
            "name": f"{slug}_wms_preview",
            "title": f"{title} (Vista Previa WMS PNG)",
            "path": preview_url,
            "format": "png",
            "mediatype": "image/png",
            "description": "Renderizado cartográfico PNG vía OGC WMS GetMap",
        })
        if "png" not in supported_format_names:
            supported_format_names.append("png")

        if layer.get("legend_url"):
            resources.append({
                "name": f"{slug}_wms_legend",
                "title": f"{title} (Leyenda WMS)",
                "path": layer["legend_url"],
                "format": "png",
                "mediatype": "image/png",
                "description": "Leyenda cartográfica SLD/WMS",
            })

    # Si no se generó ningún recurso específico, emitir enlace a GetCapabilities como respaldo válido
    if not resources:
        fallback_ep = endpoints["wms"] if "wms" in protocols else endpoints["wfs"]
        fallback_svc = "WMS" if "wms" in protocols else "WFS"
        resources.append({
            "name": f"{slug}_capabilities",
            "title": f"{title} ({fallback_svc} Capabilities)",
            "path": append_query(fallback_ep, {"service": fallback_svc, "request": "GetCapabilities"}),
            "format": "xml",
            "mediatype": "application/xml",
            "description": f"Documento de capacidades OGC {fallback_svc}",
        })

    # Construcción de Sources y Contracts normativos
    sources: List[Dict[str, Any]] = [
        {
            "name": f"GeoServer OGC ({endpoints['service_base']})",
            "url": endpoints["service_base"],
        }
    ]
    contracts: List[Dict[str, Any]] = [
        {
            "type": "datapackage",
            "path": "./datapackage.yaml" if yaml else "./datapackage.json",
        }
    ]
    for meta in layer.get("metadata_urls") or []:
        murl = str(meta.get("url") or "").strip()
        if murl.startswith("http://") or murl.startswith("https://"):
            sources.append({"name": f"Metadato ({meta.get('type') or 'OGC'})", "url": murl})
            mtype = str(meta.get("type") or "").lower()
            if "19115" in mtype or "tc211" in mtype or "iso" in mtype:
                contracts.append({"type": "iso19115", "ref": murl})

    if layer.get("ogc_api_doc_url"):
        api_doc = str(layer["ogc_api_doc_url"])
        if api_doc.startswith("http://") or api_doc.startswith("https://"):
            contracts.append({"type": "openapi", "ref": api_doc})

    # Anclas SKOS y tags
    tags: List[str] = ["geoserver"]
    skos_anchors: List[str] = []
    for cand in ([workspace] + protocols + list(layer.get("keywords") or [])):
        c = str(cand or "").strip()
        if not c:
            continue
        if c.startswith("http://") or c.startswith("https://"):
            if c not in skos_anchors:
                skos_anchors.append(c)
        elif c not in tags:
            tags.append(c)

    if not skos_anchors:
        skos_anchors = [
            "https://www.wikidata.org/wiki/Q1172284",  # Dataset
            "https://www.wikidata.org/wiki/Q483130",   # Geographic information system
        ]

    # Dimensions a partir de los atributos del schema real
    non_geom_fields = [f["name"] for f in fields if f.get("type") != "geojson"]
    dimensions = non_geom_fields[:12] if non_geom_fields else ["workspace", "crs", "format"]

    now_iso = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    lic_val = _meaningful_license(layer.get("fees", ""), layer.get("access_constraints", ""))

    # 1. Manifiesto Frictionless DataPackage
    manifest: Dict[str, Any] = {
        "name": slug,
        "title": title,
        "description": abstract,
        "version": "1.0.0",
        "sources": [{"name": s["name"], "path": s["url"]} for s in sources],
        "resources": resources,
    }
    if bbox:
        manifest["spatial"] = {"bbox": bbox, "crs": crs}
    if layer.get("temporal"):
        manifest["temporal"] = layer["temporal"]

    # 2. Frontmatter OKF YAML-LD v0.3/v0.4
    frontmatter: Dict[str, Any] = {
        "type": "dcat:Dataset",
        "id": slug,
        "nature": "geospatial",
        "title": title,
        "description": abstract.replace("\n", " ").strip()[:200],
        "timestamp": now_iso,
    }
    if lic_val:
        frontmatter["license"] = lic_val
    frontmatter["dimensions"] = dimensions
    frontmatter["tags"] = tags
    if auth_required:
        frontmatter["policy"] = "deny"
        frontmatter["access_layer"] = "L2"
    else:
        frontmatter["access_layer"] = "L0"

    frontmatter["skos"] = skos_anchors
    if bbox:
        frontmatter["spatial"] = {"bbox": bbox, "crs": crs}
    if layer.get("temporal"):
        frontmatter["temporal"] = layer["temporal"]
    frontmatter["contracts"] = contracts
    frontmatter["sources"] = sources

    geoserver_extras: Dict[str, Any] = {
        "layer_name": layer_name,
        "workspace": workspace,
        "crs": crs,
        "protocols": protocols,
        "supported_formats": supported_format_names,
        "client": "owslib" if owslib is not None else "stdlib-xml",
    }
    if layer.get("other_crs"):
        geoserver_extras["other_crs"] = layer["other_crs"]
    if layer.get("styles"):
        geoserver_extras["styles"] = [s.get("name") for s in layer["styles"] if s.get("name")]
    if layer.get("legend_url"):
        geoserver_extras["legend_url"] = layer["legend_url"]
    if layer.get("metadata_urls"):
        geoserver_extras["metadata_urls"] = [m["url"] for m in layer["metadata_urls"] if m.get("url")]
    if "wfs" in protocols:
        geoserver_extras["wfs_url"] = endpoints["wfs"]
    if "wms" in protocols:
        geoserver_extras["wms_url"] = endpoints["wms"]
    if "wcs" in protocols:
        geoserver_extras["wcs_url"] = endpoints["wcs"]
    if "ogc-api" in protocols:
        geoserver_extras["ogc_api_url"] = endpoints["ogc_api"]
    if layer.get("attribution"):
        geoserver_extras["attribution"] = layer["attribution"]

    frontmatter["_extras"] = {"geoserver": geoserver_extras}

    if yaml:
        fm_yaml = yaml.safe_dump(frontmatter, allow_unicode=True, sort_keys=False).strip()
        fm_block = f"---\n{fm_yaml}\n---\n"
    else:
        fm_lines = ["---"]
        for k, v in frontmatter.items():
            if isinstance(v, (dict, list)):
                fm_lines.append(f"{k}: {json.dumps(v, ensure_ascii=False)}")
            else:
                fm_lines.append(f"{k}: {v}")
        fm_block = "\n".join(fm_lines) + "\n---\n"

    # Cuerpo Markdown informativo
    md_lines: List[str] = [
        f"# {title}\n",
        f"{abstract}\n",
        "## Metadatos Geoespaciales\n",
        f"- **Capa GeoServer:** `{layer_name}`",
        f"- **Sistema de Referencia (CRS):** `{crs}`",
        f"- **Protocolos OGC Activos:** `{', '.join(p.upper() for p in protocols)}`",
    ]
    if workspace:
        md_lines.append(f"- **Workspace:** `{workspace}`")
    if bbox:
        md_lines.append(f"- **Caja Envolvente (WGS84 `[minX, minY, maxX, maxY]`):** `{bbox}`")
    if layer.get("legend_url"):
        md_lines.append(f"- **Leyenda WMS:** [{layer['legend_url']}]({layer['legend_url']})")

    md_lines.append("\n## Formatos y Descargas Disponibles\n")
    md_lines.append("| Recurso | Formato | Tipo MIME | Enlace |")
    md_lines.append("| :--- | :--- | :--- | :--- |")
    for r in resources:
        md_lines.append(f"| `{r['name']}` | `{r['format']}` | `{r.get('mediatype', '-')}` | [Descargar / Consultar]({r['path']}) |")

    if fields:
        md_lines.append("\n## Esquema de Atributos (`DescribeFeatureType`)\n")
        md_lines.append("| Campo | Tipo Frictionless | Descripción |")
        md_lines.append("| :--- | :--- | :--- |")
        for f in fields:
            md_lines.append(f"| `{f['name']}` | `{f['type']}` | {f.get('description', '')} |")

    md_lines.append("\n## Procedencia y Cosecha\n")
    md_lines.append(f"- **Servicio GeoServer:** [{endpoints['service_base']}]({endpoints['service_base']})")
    md_lines.append("- **Cosechado por:** `okf run connectors/geoserver/read_geoserver.py`\n")

    index_md = fm_block + "\n".join(md_lines)
    return manifest, index_md


def register_in_catalog_index(
    catalog_index_path: str,
    entries: List[Tuple[str, str]],
    category: str = "Clima, Medio Ambiente y Geociencias",
) -> int:
    """Registra idempotemente entradas `/nodes/<slug>/index.md` en `knowledge/index.md`."""
    idx_file = Path(catalog_index_path)
    if not idx_file.exists():
        raise FileNotFoundError(f"Índice de catálogo no encontrado: {catalog_index_path}")

    content = idx_file.read_text(encoding="utf-8")
    lines = content.splitlines()

    new_links: List[str] = []
    for slug, title in entries:
        marker = f"/nodes/{slug}/"
        if marker in content:
            continue
        safe_title = title.replace("[", "(").replace("]", ")")
        new_links.append(f"- [{safe_title}](/nodes/{slug}/index.md)")

    if not new_links:
        return 0

    section_header = f"### {category.strip()}"
    insert_idx: Optional[int] = None
    in_section = False
    for i, line in enumerate(lines):
        stripped = line.strip()
        if stripped == section_header:
            in_section = True
            insert_idx = i + 1
        elif in_section:
            if stripped.startswith("### ") or stripped.startswith("## "):
                break
            if stripped:
                insert_idx = i + 1

    if in_section and insert_idx is not None:
        lines = lines[:insert_idx] + new_links + lines[insert_idx:]
    else:
        if lines and lines[-1].strip():
            lines.append("")
        lines.append(section_header)
        lines.append("")
        lines.extend(new_links)

    trailing = "\n" if content.endswith("\n") else ""
    idx_file.write_text("\n".join(lines) + trailing, encoding="utf-8")
    return len(new_links)


def write_inventory_csv(csv_path: str, rows: List[Dict[str, Any]]) -> None:
    """Escribe un inventario tabular CSV consolidado de capas GeoServer cosechadas."""
    out_p = Path(csv_path)
    out_p.parent.mkdir(parents=True, exist_ok=True)
    fieldnames = [
        "slug",
        "layer_name",
        "workspace",
        "title",
        "protocols",
        "crs",
        "bbox",
        "num_resources",
        "formats",
        "primary_url",
    ]
    with open(out_p, "w", encoding="utf-8", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=fieldnames)
        writer.writeheader()
        for r in rows:
            writer.writerow(r)


def harvest_geoserver(
    base_url: str,
    workspace: str = "",
    layer: str = "",
    query: str = "",
    protocols: str = "auto",
    formats: str = DEFAULT_FORMATS,
    limit: int = 20,
    token: str = "",
    user: str = "",
    password: str = "",
    auth_required: bool = False,
    out_dir: Optional[str] = None,
    prefix: str = "",
    catalog_index: str = "",
    category: str = "Clima, Medio Ambiente y Geociencias",
    inventory_path: str = "",
    skip_describe: bool = False,
    timeout: int = 20,
    explicit_formats: bool = False,
) -> List[Dict[str, Any]]:
    """Descubre, fusiona y exporta capas de GeoServer hacia bundles OKF v0.3/v0.4."""
    endpoints = normalize_geoserver_base(base_url, workspace=workspace)
    headers = build_auth_headers(token=token, user=user, password=password)
    is_protected = auth_required or bool(token or user)

    proto_raw = (protocols or "auto").strip().lower()
    if proto_raw == "auto":
        active_protos = list(ALL_PROTOCOLS)
    else:
        active_protos = [p.strip().lower() for p in proto_raw.split(",") if p.strip()]

    raw_layers: List[Dict[str, Any]] = []
    errors: List[str] = []

    if "wfs" in active_protos:
        fetched_wfs = False
        for ver in ("2.0.0", "1.1.0"):
            cap_url = append_query(endpoints["wfs"], {"service": "WFS", "version": ver, "request": "GetCapabilities"})
            try:
                xml_text = fetch_text(cap_url, headers=headers, timeout=timeout)
                parsed_layers, _ = parse_wfs_capabilities(xml_text)
                raw_layers.extend(parsed_layers)
                fetched_wfs = True
                break
            except Exception as exc:
                errors.append(f"WFS {ver}: {exc}")
        if not fetched_wfs and proto_raw != "auto" and active_protos == ["wfs"]:
            raise RuntimeError(f"Fallo al consultar WFS GetCapabilities: {'; '.join(errors)}")

    if "wms" in active_protos:
        for ver in ("1.3.0", "1.1.1"):
            cap_url = append_query(endpoints["wms"], {"service": "WMS", "version": ver, "request": "GetCapabilities"})
            try:
                xml_text = fetch_text(cap_url, headers=headers, timeout=timeout)
                wms_data = parse_wms_capabilities(xml_text)
                raw_layers.extend(wms_data["layers"])
                break
            except Exception as exc:
                errors.append(f"WMS {ver}: {exc}")

    if "wcs" in active_protos:
        cap_url = append_query(endpoints["wcs"], {"service": "WCS", "version": "2.0.1", "request": "GetCapabilities"})
        try:
            xml_text = fetch_text(cap_url, headers=headers, timeout=timeout)
            raw_layers.extend(parse_wcs_capabilities(xml_text))
        except Exception as exc:
            errors.append(f"WCS 2.0.1: {exc}")

    if "ogc-api" in active_protos:
        col_url = f"{endpoints['ogc_api']}/collections?f=json"
        try:
            raw_json = fetch_text(col_url, headers=headers, timeout=timeout, accept="application/json")
            if raw_json.lstrip().startswith("{"):
                raw_layers.extend(parse_ogc_api_collections(raw_json, endpoints["ogc_api"]))
        except Exception as exc:
            errors.append(f"OGC API: {exc}")

    if not raw_layers and errors:
        raise RuntimeError(f"No se pudieron obtener capas de GeoServer '{base_url}': {errors[0]}")

    merged = merge_layer_records(raw_layers)

    # Filtrado por workspace, layer y query antes de DescribeFeatureType
    ws_filter = (workspace or "").strip().lower()
    if ws_filter:
        merged = [
            l for l in merged
            if (l.get("workspace") or "").lower() == ws_filter or ":" not in l["layer_name"]
        ]

    layer_filter = (layer or "").strip().lower()
    if layer_filter:
        merged = [
            l for l in merged
            if l["layer_name"].lower() == layer_filter or l.get("local_name", "").lower() == layer_filter
        ]

    q_filter = (query or "").strip().lower()
    if q_filter:
        filtered: List[Dict[str, Any]] = []
        for l in merged:
            haystack = " ".join([
                l["layer_name"],
                l.get("title", ""),
                l.get("abstract", ""),
                l.get("workspace", ""),
                " ".join(l.get("keywords") or []),
            ]).lower()
            if q_filter in haystack:
                filtered.append(l)
        merged = filtered

    if limit and limit > 0:
        merged = merged[:limit]

    req_formats = [f.strip().lower() for f in formats.split(",") if f.strip()]
    target_path = Path(out_dir).resolve() if out_dir else None
    if target_path:
        target_path.mkdir(parents=True, exist_ok=True)

    results: List[Dict[str, Any]] = []
    inventory_rows: List[Dict[str, Any]] = []
    catalog_entries: List[Tuple[str, str]] = []

    for lyr in merged:
        if not skip_describe and "wfs" in (lyr.get("protocols") or []):
            lyr["fields"] = fetch_wfs_schema(endpoints["wfs"], lyr["layer_name"], headers=headers, timeout=timeout)

        manifest, index_md = geoserver_layer_to_okf(
            lyr,
            endpoints=endpoints,
            requested_formats=req_formats,
            explicit_formats=explicit_formats,
            auth_required=is_protected,
            prefix=prefix,
        )
        lyr_slug = manifest["name"]
        fmt_list = []
        for r in manifest["resources"]:
            rf = str(r.get("format") or "")
            if rf and rf not in fmt_list:
                fmt_list.append(rf)

        results.append({
            "name": lyr_slug,
            "layer_name": lyr["layer_name"],
            "title": manifest["title"],
            "protocols": lyr.get("protocols") or [],
            "formats": fmt_list,
            "resources_count": len(manifest["resources"]),
            "fields_count": len(lyr.get("fields") or []),
            "bbox": lyr.get("bbox"),
        })

        inventory_rows.append({
            "slug": lyr_slug,
            "layer_name": lyr["layer_name"],
            "workspace": lyr.get("workspace") or "",
            "title": manifest["title"],
            "protocols": ",".join(lyr.get("protocols") or []),
            "crs": lyr.get("crs") or "EPSG:4326",
            "bbox": json.dumps(lyr["bbox"]) if lyr.get("bbox") else "",
            "num_resources": len(manifest["resources"]),
            "formats": ",".join(fmt_list),
            "primary_url": manifest["resources"][0]["path"] if manifest["resources"] else "",
        })
        catalog_entries.append((lyr_slug, manifest["title"]))

        if target_path:
            pkg_dir = target_path / lyr_slug
            pkg_dir.mkdir(parents=True, exist_ok=True)
            if yaml:
                with open(pkg_dir / "datapackage.yaml", "w", encoding="utf-8") as f:
                    yaml.safe_dump(manifest, f, allow_unicode=True, sort_keys=False)
            else:
                with open(pkg_dir / "datapackage.json", "w", encoding="utf-8") as f:
                    json.dump(manifest, f, indent=2, ensure_ascii=False)
            with open(pkg_dir / "index.md", "w", encoding="utf-8") as f:
                f.write(index_md)

    if inventory_path:
        write_inventory_csv(inventory_path, inventory_rows)

    if catalog_index and target_path:
        register_in_catalog_index(catalog_index, catalog_entries, category=category)

    return results


def main() -> None:
    parser = argparse.ArgumentParser(
        description="Lector y Cosechador Multi-Protocolo GeoServer (WFS/WMS/WCS/OGC API) a OKF v0.3/v0.4",
    )
    parser.add_argument("--url", "-u", required=True, help="URL base del servidor GeoServer (ej. https://geobolivia.presidencia.gob.bo/geoserver)")
    parser.add_argument("--workspace", "-w", default="", help="Workspace específico de GeoServer")
    parser.add_argument("--layer", "-L", default="", help="Nombre exacto de una capa específica")
    parser.add_argument("--query", "-q", default="", help="Filtro textual sobre nombre, título, resumen o palabras clave")
    parser.add_argument("--protocols", default="auto", help="Protocolos a consultar: auto o lista separada por comas (wfs,wms,wcs,ogc-api)")
    parser.add_argument("--formats", default=None, help="Formatos de descarga a generar (ej. geojson,csv,gpkg,shp,kml,gml,geoparquet,geotiff,wms-png)")
    parser.add_argument("--limit", "-l", type=int, default=20, help="Límite máximo de capas a exportar (0 = sin límite)")
    parser.add_argument("--token", "-t", default="", help="Bearer token para instancias protegidas")
    parser.add_argument("--user", default="", help="Usuario HTTP Basic Auth")
    parser.add_argument("--password", default="", help="Contraseña HTTP Basic Auth")
    parser.add_argument("--auth-required", action="store_true", help="Fuerza política fail-closed (access_layer: L2, policy: deny)")
    parser.add_argument("--out", "-o", default="", help="Directorio destino para exportar bundles OKF")
    parser.add_argument("--prefix", default="", help="Prefijo opcional para el slug del bundle")
    parser.add_argument("--catalog-index", default="", help="Ruta a knowledge/index.md para registrar automáticamente los nodos exportados")
    parser.add_argument("--category", default="Clima, Medio Ambiente y Geociencias", help="Categoría en catalog-index")
    parser.add_argument("--inventory", default="", help="Ruta de salida CSV con el inventario consolidado de capas")
    parser.add_argument("--skip-describe", action="store_true", help="Omite llamadas WFS DescribeFeatureType")
    parser.add_argument("--timeout", type=int, default=20, help="Timeout HTTP en segundos (default: 20)")

    args = parser.parse_args()
    explicit_formats = args.formats is not None
    formats_val = args.formats if args.formats is not None else DEFAULT_FORMATS

    try:
        results = harvest_geoserver(
            base_url=args.url,
            workspace=args.workspace,
            layer=args.layer,
            query=args.query,
            protocols=args.protocols,
            formats=formats_val,
            limit=args.limit,
            token=args.token,
            user=args.user,
            password=args.password,
            auth_required=args.auth_required,
            out_dir=args.out or None,
            prefix=args.prefix,
            catalog_index=args.catalog_index,
            category=args.category,
            inventory_path=args.inventory,
            skip_describe=args.skip_describe,
            timeout=args.timeout,
            explicit_formats=explicit_formats,
        )
        report = {
            "status": "success",
            "client": "owslib" if owslib is not None else "stdlib-xml",
            "geoserver_url": args.url,
            "total_layers": len(results),
            "layers": results,
            "output_directory": args.out or "(stdout)",
        }
        print(json.dumps(report, indent=2, ensure_ascii=False))
    except Exception as exc:
        err_report = {
            "status": "error",
            "error": str(exc),
            "geoserver_url": args.url,
        }
        print(json.dumps(err_report, indent=2, ensure_ascii=False), file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
