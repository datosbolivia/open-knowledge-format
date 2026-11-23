#!/usr/bin/env python3
"""Tests unitarios e integración con `okf validate` para el conector GeoServer y mejoras simétricas CKAN."""

import csv
import http.server
import json
import subprocess
import sys
import threading
from pathlib import Path
from typing import Dict, Tuple

import pytest
import yaml

REPO_ROOT = Path(__file__).resolve().parents[2]
GEOSERVER_DIR = Path(__file__).resolve().parent
CKAN_DIR = REPO_ROOT / "connectors" / "ckan"
OKF_BIN = REPO_ROOT / "bin" / "okf"

sys.path.insert(0, str(GEOSERVER_DIR))
sys.path.insert(0, str(CKAN_DIR))

import read_geoserver as gs  # noqa: E402
import read_ckan as ck  # noqa: E402


WFS_CAPABILITIES_XML = """<?xml version="1.0" encoding="UTF-8"?>
<wfs:WFS_Capabilities version="2.0.0"
  xmlns:wfs="http://www.opengis.net/wfs/2.0"
  xmlns:ows="http://www.opengis.net/ows/1.1"
  xmlns:xlink="http://www.w3.org/1999/xlink">
  <ows:OperationsMetadata>
    <ows:Operation name="GetFeature">
      <ows:Parameter name="outputFormat">
        <ows:AllowedValues>
          <ows:Value>application/json</ows:Value>
          <ows:Value>csv</ows:Value>
          <ows:Value>application/geopackage+sqlite3</ows:Value>
          <ows:Value>shape-zip</ows:Value>
          <ows:Value>application/vnd.google-earth.kml+xml</ows:Value>
          <ows:Value>gml32</ows:Value>
          <ows:Value>application/vnd.apache.parquet</ows:Value>
        </ows:AllowedValues>
      </ows:Parameter>
    </ows:Operation>
  </ows:OperationsMetadata>
  <wfs:FeatureTypeList>
    <wfs:FeatureType>
      <wfs:Name>ide:municipios_bolivia</wfs:Name>
      <wfs:Title>Límites Municipales de Bolivia</wfs:Title>
      <wfs:Abstract>División político-administrativa municipal actualizada.</wfs:Abstract>
      <ows:Keywords>
        <ows:Keyword>municipios</ows:Keyword>
        <ows:Keyword>limites</ows:Keyword>
      </ows:Keywords>
      <wfs:DefaultCRS>urn:ogc:def:crs:EPSG::4326</wfs:DefaultCRS>
      <wfs:OtherCRS>EPSG:32719</wfs:OtherCRS>
      <ows:WGS84BoundingBox>
        <ows:LowerCorner>-69.64 -22.90</ows:LowerCorner>
        <ows:UpperCorner>-57.45 -9.67</ows:UpperCorner>
      </ows:WGS84BoundingBox>
      <wfs:MetadataURL xlink:href="https://geo.example.bo/geonetwork/iso19115/municipios.xml" type="ISO19115:2003"/>
    </wfs:FeatureType>
  </wfs:FeatureTypeList>
</wfs:WFS_Capabilities>
"""

DESCRIBE_JSON = json.dumps({
    "elementFormDefault": "qualified",
    "featureTypes": [{
        "typeName": "municipios_bolivia",
        "properties": [
            {"name": "cod_mun", "localType": "string", "nillable": False},
            {"name": "nombre", "localType": "string", "nillable": False},
            {"name": "poblacion", "localType": "int", "nillable": True},
            {"name": "superficie_km2", "localType": "double", "nillable": True},
            {"name": "geom", "localType": "MultiPolygonPropertyType", "nillable": True},
        ],
    }],
})

DESCRIBE_XSD_XML = """<?xml version="1.0" encoding="UTF-8"?>
<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema" xmlns:gml="http://www.opengis.net/gml/3.2">
  <xsd:complexType name="riosType">
    <xsd:complexContent>
      <xsd:extension base="gml:AbstractFeatureType">
        <xsd:sequence>
          <xsd:element name="id_rio" type="xsd:long" nillable="false"/>
          <xsd:element name="nombre_rio" type="xsd:string" nillable="true"/>
          <xsd:element name="caudal_m3" type="xsd:decimal" nillable="true"/>
          <xsd:element name="activo" type="xsd:boolean" nillable="true"/>
          <xsd:element name="fecha_obs" type="xsd:dateTime" nillable="true"/>
          <xsd:element name="the_geom" type="gml:MultiLineStringPropertyType" nillable="true"/>
        </xsd:sequence>
      </xsd:extension>
    </xsd:complexContent>
  </xsd:complexType>
</xsd:schema>
"""

WMS_CAPABILITIES_XML = """<?xml version="1.0" encoding="UTF-8"?>
<WMS_Capabilities version="1.3.0" xmlns="http://www.opengis.net/wms" xmlns:xlink="http://www.w3.org/1999/xlink">
  <Service>
    <Name>WMS</Name>
    <Fees>no conditions apply</Fees>
    <AccessConstraints>CC-BY-4.0</AccessConstraints>
  </Service>
  <Capability>
    <Layer>
      <Title>Capas GeoBolivia</Title>
      <CRS>EPSG:4326</CRS>
      <Layer queryable="1">
        <Name>ide:municipios_bolivia</Name>
        <Title>Límites Municipales de Bolivia</Title>
        <EX_GeographicBoundingBox>
          <westBoundLongitude>-69.64</westBoundLongitude>
          <eastBoundLongitude>-57.45</eastBoundLongitude>
          <southBoundLatitude>-22.90</southBoundLatitude>
          <northBoundLatitude>-9.67</northBoundLatitude>
        </EX_GeographicBoundingBox>
        <Dimension name="time" units="ISO8601">2020-01-01T00:00:00Z/2025-12-31T23:59:59Z/P1Y</Dimension>
        <MetadataURL type="TC211">
          <Format>text/xml</Format>
          <OnlineResource xlink:href="https://geo.example.bo/geonetwork/iso19115/municipios.xml"/>
        </MetadataURL>
        <Style>
          <Name>polygon_azul</Name>
          <Title>Polígono Azul</Title>
          <LegendURL>
            <OnlineResource xlink:href="https://geo.example.bo/geoserver/wms?request=GetLegendGraphic&amp;layer=ide:municipios_bolivia"/>
          </LegendURL>
        </Style>
      </Layer>
      <Layer queryable="1">
        <Name>raster:elevacion_dem</Name>
        <Title>Modelo Digital de Elevación</Title>
        <Abstract>Modelo raster SRTM 30m.</Abstract>
        <EX_GeographicBoundingBox>
          <westBoundLongitude>-69.7</westBoundLongitude>
          <eastBoundLongitude>-57.4</eastBoundLongitude>
          <southBoundLatitude>-23.0</southBoundLatitude>
          <northBoundLatitude>-9.6</northBoundLatitude>
        </EX_GeographicBoundingBox>
      </Layer>
    </Layer>
  </Capability>
</WMS_Capabilities>
"""

WCS_CAPABILITIES_XML = """<?xml version="1.0" encoding="UTF-8"?>
<wcs:Capabilities version="2.0.1" xmlns:wcs="http://www.opengis.net/wcs/2.0" xmlns:ows="http://www.opengis.net/ows/2.0">
  <wcs:Contents>
    <wcs:CoverageSummary>
      <wcs:CoverageId>raster__elevacion_dem</wcs:CoverageId>
      <ows:Title>Modelo Digital de Elevación</ows:Title>
      <wcs:CoverageSubtype>RectifiedGridCoverage</wcs:CoverageSubtype>
      <ows:WGS84BoundingBox>
        <ows:LowerCorner>-69.7 -23.0</ows:LowerCorner>
        <ows:UpperCorner>-57.4 -9.6</ows:UpperCorner>
      </ows:WGS84BoundingBox>
    </wcs:CoverageSummary>
  </wcs:Contents>
</wcs:Capabilities>
"""

OGC_API_JSON = json.dumps({
    "collections": [{
        "id": "ide:municipios_bolivia",
        "title": "Límites Municipales de Bolivia",
        "description": "División municipal OGC API.",
        "extent": {
            "spatial": {"bbox": [[-69.64, -22.90, -57.45, -9.67]]},
            "temporal": {"interval": [["2020-01-01T00:00:00Z", "2025-12-31T23:59:59Z"]]},
        },
        "links": [
            {"rel": "items", "type": "application/geo+json", "href": "https://geo.example.bo/geoserver/ogc/features/v1/collections/ide:municipios_bolivia/items?f=json"},
            {"rel": "service-desc", "type": "application/vnd.oai.openapi+json", "href": "https://geo.example.bo/geoserver/ogc/features/v1/api"},
        ],
    }]
})


class _MockGeoServerHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, format: str, *args) -> None:  # noqa: A002
        return

    def do_GET(self) -> None:
        p = self.path.lower()
        if "/wfs" in p and "request=getcapabilities" in p:
            body, ctype = WFS_CAPABILITIES_XML, "application/xml"
        elif "/wfs" in p and "request=describefeaturetype" in p:
            body, ctype = DESCRIBE_JSON, "application/json"
        elif "/wms" in p and "request=getcapabilities" in p:
            body, ctype = WMS_CAPABILITIES_XML, "application/xml"
        elif "/wcs" in p and "request=getcapabilities" in p:
            body, ctype = WCS_CAPABILITIES_XML, "application/xml"
        elif "/ogc/features/v1/collections" in p:
            body, ctype = OGC_API_JSON, "application/json"
        else:
            self.send_response(404)
            self.end_headers()
            return
        raw = body.encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)


def _start_mock_server() -> Tuple[http.server.ThreadingHTTPServer, str]:
    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _MockGeoServerHandler)
    port = srv.server_address[1]
    t = threading.Thread(target=srv.serve_forever, daemon=True)
    t.start()
    return srv, f"http://127.0.0.1:{port}/geoserver"


def test_security_oe6_and_xxe():
    with pytest.raises(ValueError, match="OE6-INVALID-URL"):
        gs.validate_http_url("file:///etc/passwd")
    with pytest.raises(ValueError, match="OE6-INVALID-URL"):
        gs.normalize_geoserver_base("gopher://evil.local/geoserver")
    with pytest.raises(ValueError, match="XXE-REJECTED"):
        gs.parse_wfs_capabilities('<?xml version="1.0"?><!DOCTYPE foo [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><root/>')


def test_xsd_fallback_schema_mapping():
    fields = gs.parse_describe_feature_type_xsd(DESCRIBE_XSD_XML)
    by_name = {f["name"]: f["type"] for f in fields}
    assert by_name == {
        "id_rio": "integer",
        "nombre_rio": "string",
        "caudal_m3": "number",
        "activo": "boolean",
        "fecha_obs": "datetime",
        "the_geom": "geojson",
    }
    assert fields[0]["constraints"] == {"required": True}


def test_multi_protocol_harvest_and_okf_validate(tmp_path: Path):
    srv, base_url = _start_mock_server()
    try:
        out_dir = tmp_path / "nodes"
        inv_csv = tmp_path / "inventory.csv"
        cat_index = tmp_path / "index.md"
        cat_index.write_text("---\ntype: catalog\ntitle: Test\n---\n\n### Transversales\n\n", encoding="utf-8")

        results = gs.harvest_geoserver(
            base_url=base_url,
            out_dir=str(out_dir),
            catalog_index=str(cat_index),
            category="Transversales",
            inventory_path=str(inv_csv),
        )
        assert len(results) == 2

        mun_dir = out_dir / "ide_municipios_bolivia"
        assert (mun_dir / "index.md").exists()
        assert (mun_dir / "datapackage.yaml").exists()

        dp = yaml.safe_load((mun_dir / "datapackage.yaml").read_text(encoding="utf-8"))
        formats = {r["format"] for r in dp["resources"]}
        assert {"geojson", "csv", "gpkg", "shp", "kml", "gml", "parquet", "png"}.issubset(formats)

        csv_res = next(r for r in dp["resources"] if r["format"] == "csv")
        assert [f["name"] for f in csv_res["schema"]["fields"]] == [
            "cod_mun", "nombre", "poblacion", "superficie_km2", "geom"
        ]
        assert csv_res["schema"]["fields"][-1]["type"] == "geojson"

        # Raster WCS + WMS
        dem_dir = out_dir / "raster_elevacion_dem"
        dem_dp = yaml.safe_load((dem_dir / "datapackage.yaml").read_text(encoding="utf-8"))
        assert {"geotiff", "png"}.issubset({r["format"] for r in dem_dp["resources"]})

        # Registro idempotente en catalog-index
        gs.register_in_catalog_index(str(cat_index), [("ide_municipios_bolivia", "Límites")], category="Transversales")
        idx_text = cat_index.read_text(encoding="utf-8")
        assert idx_text.count("/nodes/ide_municipios_bolivia/index.md") == 1
        assert "/nodes/raster_elevacion_dem/index.md" in idx_text

        # Inventario CSV
        with open(inv_csv, encoding="utf-8") as f:
            rows = list(csv.DictReader(f))
        assert len(rows) == 2
        assert "parquet" in rows[0]["formats"]

        # Validación real con binario Go ./bin/okf (0 errors, 0 warnings)
        if OKF_BIN.exists():
            for target in (GEOSERVER_DIR, mun_dir, dem_dir):
                proc = subprocess.run(
                    [str(OKF_BIN), "validate", "-json", str(target)],
                    cwd=str(REPO_ROOT),
                    capture_output=True,
                    text=True,
                    check=True,
                )
                rep = json.loads(proc.stdout)
                assert rep["valid"] is True, rep
                assert rep["total_errors"] == 0, rep
                assert rep["total_warnings"] == 0, rep
    finally:
        srv.shutdown()


def test_fail_closed_auth_required():
    endpoints = gs.normalize_geoserver_base("https://geo.example.bo/geoserver")
    layer = {
        "layer_name": "priv:predios",
        "workspace": "priv",
        "title": "Predios Privados",
        "abstract": "Capa protegida",
        "protocols": ["wfs"],
        "crs": "EPSG:4326",
        "bbox": [-68.2, -16.6, -68.0, -16.4],
    }
    _, md = gs.geoserver_layer_to_okf(layer, endpoints, auth_required=True)
    fm = yaml.safe_load(md.split("---", 2)[1])
    assert fm["policy"] == "deny"
    assert fm["access_layer"] == "L2"
    assert fm["nature"] == "geospatial"


def test_ckan_enriched_metadata_and_idempotent_index(tmp_path: Path):
    pkg = {
        "id": "uuid-123",
        "name": "ejecucion-mefp-2025",
        "title": "Ejecución Presupuestaria MEFP",
        "notes": "Detalle anual de ejecución.",
        "version": "2.1.0",
        "metadata_modified": "2026-05-01T12:00:00Z",
        "author": "MEFP",
        "private": False,
        "organization": {"name": "mefp", "title": "Ministerio de Economía"},
        "groups": [{"name": "finanzas", "title": "Finanzas Públicas"}],
        "resources": [
            {
                "name": "Gasto Corriente CSV",
                "format": "CSV",
                "url": "https://datos.gob.bo/dataset/1/gasto.csv",
                "mimetype": "text/csv",
                "hash": "sha256:" + "a" * 64,
            }
        ],
    }
    manifest, index_md = ck.ckan_package_to_okf(pkg, "https://datos.gob.bo", prefix="bo_")
    assert manifest["name"] == "bo_ejecucion_mefp_2025"
    assert manifest["resources"][0]["title"] == "Gasto Corriente CSV"
    assert manifest["resources"][0]["hash"] == "sha256:" + "a" * 64

    fm = yaml.safe_load(index_md.split("---", 2)[1])
    assert fm["timestamp"] == "2026-05-01T12:00:00Z"
    assert fm["lineage"]["version"] == "2.1.0"
    assert fm["dimensions"] == ["finanzas"]
    assert fm["_extras"]["ckan"]["organization_title"] == "Ministerio de Economía"

    cat = tmp_path / "index.md"
    cat.write_text("---\ntype: catalog\n---\n\n### Institucionales y Gubernamentales\n", encoding="utf-8")
    added1 = ck.register_in_catalog_index(str(cat), [(manifest["name"], manifest["title"])])
    added2 = ck.register_in_catalog_index(str(cat), [(manifest["name"], manifest["title"])])
    assert added1 == 1
    assert added2 == 0
