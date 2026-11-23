#!/usr/bin/env python3
"""
read_ckan.py — Lector y Cosechador de Instancias CKAN a Paquetes OKF v0.3/v0.4.

Permite consultar, filtrar y exportar paquetes desde cualquier portal CKAN (Action API v3)
hacia la estructura estándar de Open Knowledge Format (index.md YAML-LD + datapackage.yaml),
respetando la regla fail-closed de visibilidad/políticas (`private: true` -> `policy: deny`).

Compatible con 'okf run' para seguimiento de procedencia y linaje criptográfico.
"""

from __future__ import annotations

import argparse
import csv
import json
import os
import re
import sys
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any, Dict, List, Optional, Tuple

try:
    import yaml
except ImportError:
    yaml = None

try:
    import ckanapi
except ImportError:
    ckanapi = None

USER_AGENT = "okf-ckan-reader/0.4.0 (+https://github.com/open-knowledge-format/open-knowledge-format)"


def slugify(text: str) -> str:
    """Normaliza un texto a slug alfanumérico ASCII."""
    norm = unicodedata.normalize("NFKD", text).encode("ASCII", "ignore").decode("utf-8")
    cleaned = re.sub(r"[^a-zA-Z0-9]+", "_", norm.strip().lower())
    return cleaned.strip("_") or "dataset"


def fetch_json(
    url: str,
    headers: Optional[Dict[str, str]] = None,
    payload: Optional[Dict[str, Any]] = None,
    timeout: int = 15,
) -> Dict[str, Any]:
    """Realiza una petición HTTP POST JSON (con fallback GET para CKAN <2.11)."""
    parsed = urllib.parse.urlparse(url)
    if parsed.scheme not in ("http", "https"):
        raise ValueError(f"Esquema no permitido: {parsed.scheme}")

    req_headers = {
        "Accept": "application/json",
        "User-Agent": "okf-ckan-reader/0.4.0 (+https://github.com/open-knowledge-format/open-knowledge-format)",
    }
    if headers:
        req_headers.update(headers)

    body_bytes: Optional[bytes] = None
    method = "GET"
    if payload is not None:
        method = "POST"
        req_headers["Content-Type"] = "application/json"
        body_bytes = json.dumps(payload).encode("utf-8")

    req = urllib.request.Request(url, data=body_bytes, headers=req_headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            if resp.status != 200:
                raise RuntimeError(f"HTTP {resp.status} al consultar {url}")
            body = resp.read().decode("utf-8")
            return json.loads(body)
    except urllib.error.HTTPError as he:
        if payload is not None and he.code in (400, 404, 405):
            qs = urllib.parse.urlencode(payload)
            sep = "&" if "?" in url else "?"
            return fetch_json(f"{url}{sep}{qs}", headers=headers, payload=None, timeout=timeout)
        raise


def ckan_package_to_okf(pkg: Dict[str, Any], base_url: str, prefix: str = "") -> Tuple[Dict[str, Any], str]:
    """
    Transforma un paquete crudo de CKAN Action API v3 en:
    1. Manifiesto Frictionless DataPackage (dict para datapackage.yaml)
    2. Documento de concepto OKF v0.3/v0.4 (texto Markdown para index.md)
    """
    pkg_id = pkg.get("id", "")
    raw_name = pkg.get("name") or pkg.get("title") or "ckan_package"
    pkg_name = slugify(f"{prefix}{raw_name}" if prefix else raw_name)
    title = (pkg.get("title") or pkg.get("name") or "Dataset CKAN").strip()
    notes = (pkg.get("notes") or "Sin descripción provista por el portal CKAN.").strip()

    # Extraer extras como metadatos extendidos
    extras_dict: Dict[str, Any] = {}
    for extra in pkg.get("extras", []):
        if isinstance(extra, dict) and "key" in extra and "value" in extra:
            k = extra["key"]
            v = extra["value"]
            try:
                extras_dict[k] = json.loads(v)
            except Exception:
                extras_dict[k] = v

    # Procesar recursos tabulares / distribuciones con metadatos enriquecidos
    resources: List[Dict[str, Any]] = []
    for idx, res in enumerate(pkg.get("resources", [])):
        orig_r_name = (res.get("name") or f"recurso_{idx + 1}").strip()
        r_name = slugify(orig_r_name)
        r_format = (res.get("format") or "csv").strip().lower()
        r_url = res.get("url") or ""
        r_desc = res.get("description") or f"Recurso {orig_r_name} del dataset {title}"

        res_entry: Dict[str, Any] = {
            "name": r_name,
            "title": orig_r_name,
            "path": r_url,
            "format": r_format,
            "description": r_desc,
        }
        if res.get("size"):
            res_entry["bytes"] = res["size"]
        if res.get("mimetype"):
            res_entry["mediatype"] = res["mimetype"]
        if res.get("created"):
            res_entry["created"] = res["created"]
        if res.get("last_modified"):
            res_entry["last_modified"] = res["last_modified"]
        if res.get("hash"):
            res_entry["hash"] = res["hash"]

        resources.append(res_entry)

    # 1. Manifiesto Frictionless DataPackage
    manifest: Dict[str, Any] = {
        "name": pkg_name,
        "title": title,
        "description": notes,
        "version": pkg.get("version") or "1.0.0",
        "resources": resources,
    }

    if pkg.get("organization") and isinstance(pkg["organization"], dict):
        manifest["sources"] = [{
            "name": pkg["organization"].get("title") or pkg["organization"].get("name"),
            "path": f"{base_url.rstrip('/')}/organization/{pkg['organization'].get('name', '')}",
        }]

    # 2. Documento OKF index.md (YAML-LD OKF v0.3/v0.4)
    lic_val = pkg.get("license_id") or pkg.get("license_title") or ""
    tag_names: List[str] = []
    skos_anchors: List[str] = []
    raw_skos = extras_dict.get("okf:skos", extras_dict.get("skos"))
    if isinstance(raw_skos, list):
        skos_anchors.extend(str(s) for s in raw_skos if str(s).strip())
    elif isinstance(raw_skos, str) and raw_skos.strip():
        skos_anchors.append(raw_skos.strip())

    for tag in pkg.get("tags", []):
        if isinstance(tag, dict) and "name" in tag:
            tag_name = str(tag["name"]).strip()
            if tag_name.startswith("http://") or tag_name.startswith("https://"):
                skos_anchors.append(tag_name)
            elif tag_name:
                tag_names.append(tag_name)
    if not skos_anchors:
        skos_anchors.append("https://www.wikidata.org/wiki/Q1172284")

    # Fail-closed policy & access_layer derivation (never downgrade private datasets to allow_all)
    is_private = bool(pkg.get("private", False))
    explicit_policy = (
        extras_dict.get("okf:policy")
        or extras_dict.get("x-policy")
        or extras_dict.get("policy")
    )

    frontmatter_dict: Dict[str, Any] = {
        "type": "dcat:Dataset",
        "id": pkg_name,
        "nature": str(extras_dict.get("okf:nature") or "tabular"),
        "title": title,
        "description": notes.split("\n")[0][:160],
    }
    if pkg.get("metadata_modified"):
        frontmatter_dict["timestamp"] = str(pkg["metadata_modified"])
    if lic_val:
        frontmatter_dict["license"] = lic_val

    group_names = [
        str(g.get("name") or g.get("title") or "").strip()
        for g in (pkg.get("groups") or [])
        if isinstance(g, dict) and (g.get("name") or g.get("title"))
    ]
    raw_dims = extras_dict.get("okf:dimensions", extras_dict.get("dimensions"))
    if isinstance(raw_dims, list) and raw_dims:
        frontmatter_dict["dimensions"] = [str(d) for d in raw_dims if str(d).strip()]
    else:
        derived_dims = group_names or tag_names[:5] or [r["name"] for r in resources[:5]]
        if derived_dims:
            frontmatter_dict["dimensions"] = derived_dims

    if tag_names:
        frontmatter_dict["tags"] = tag_names
    if explicit_policy:
        frontmatter_dict["policy"] = explicit_policy
        frontmatter_dict["access_layer"] = str(
            extras_dict.get("okf:access_layer") or ("L2" if is_private else "L1")
        )
    elif is_private:
        frontmatter_dict["policy"] = "deny"
        frontmatter_dict["access_layer"] = "L2"
    else:
        frontmatter_dict["access_layer"] = "L0"

    if pkg.get("version") or pkg.get("metadata_modified"):
        lineage_obj: Dict[str, Any] = {}
        if pkg.get("version"):
            lineage_obj["version"] = str(pkg["version"])
        if pkg.get("metadata_modified"):
            lineage_obj["updated_at"] = str(pkg["metadata_modified"])
        frontmatter_dict["lineage"] = lineage_obj

    frontmatter_dict["contracts"] = [
        {
            "type": "datapackage",
            "path": "./datapackage.yaml" if yaml else "./datapackage.json",
        }
    ]
    frontmatter_dict["sources"] = [
        {
            "name": f"Portal CKAN ({base_url})",
            "url": f"{base_url.rstrip('/')}/dataset/{pkg.get('name', pkg_id)}",
        }
    ]
    frontmatter_dict["skos"] = skos_anchors

    spatial_val = extras_dict.get("okf:spatial", extras_dict.get("spatial"))
    if spatial_val:
        frontmatter_dict["spatial"] = spatial_val
    temporal_val = extras_dict.get("okf:temporal", extras_dict.get("temporal"))
    if temporal_val:
        frontmatter_dict["temporal"] = temporal_val

    # Preservar metadatos nativos CKAN sin pérdida bajo _extras.ckan
    reserved_extra_keys = {
        "okf:policy", "x-policy", "policy", "okf:nature", "okf:access_layer",
        "okf:skos", "skos", "okf:spatial", "spatial", "okf:temporal", "temporal",
        "okf:dimensions", "dimensions",
    }
    ckan_extra_meta: Dict[str, Any] = {
        "ckan_id": pkg_id,
        "private": is_private,
    }
    org_obj = pkg.get("organization")
    if isinstance(org_obj, dict) and (org_obj.get("name") or org_obj.get("id")):
        ckan_extra_meta["organization"] = org_obj.get("name") or org_obj.get("id")
        if org_obj.get("title"):
            ckan_extra_meta["organization_title"] = org_obj["title"]
    if pkg.get("author"):
        ckan_extra_meta["author"] = pkg["author"]
    if pkg.get("maintainer"):
        ckan_extra_meta["maintainer"] = pkg["maintainer"]
    if group_names:
        ckan_extra_meta["groups"] = group_names
    unmapped_extras = {k: v for k, v in extras_dict.items() if k not in reserved_extra_keys}
    if unmapped_extras:
        ckan_extra_meta["extras"] = unmapped_extras
    frontmatter_dict["_extras"] = {"ckan": ckan_extra_meta}

    # Renderizar Markdown con yaml.safe_dump limpio (o JSON fallback)
    if yaml:
        fm_yaml = yaml.safe_dump(frontmatter_dict, allow_unicode=True, sort_keys=False).strip()
        fm_block = f"---\n{fm_yaml}\n---\n"
    else:
        fm_lines = ["---"]
        for k, v in frontmatter_dict.items():
            if isinstance(v, (dict, list)):
                fm_lines.append(f"{k}: {json.dumps(v, ensure_ascii=False)}")
            else:
                fm_lines.append(f"{k}: {v}")
        fm_block = "\n".join(fm_lines) + "\n---\n"

    md_body = [
        f"# {title}\n",
        f"{notes}\n",
        "## Recursos del Dataset\n",
    ]
    for r in resources:
        md_body.append(f"- **`{r['name']}`** (`{r['format']}`): [{r['path']}]({r['path']}) — {r.get('description', '')}")

    md_body.append("\n## Procedencia y Cosecha\n")
    md_body.append(f"- **Origen CKAN**: [{base_url}]({base_url})")
    md_body.append(f"- **ID CKAN**: `{pkg_id}`")
    md_body.append("- **Cosechado por**: `okf run connectors/ckan/read_ckan.py`\n")

    index_md = fm_block + "\n".join(md_body)
    return manifest, index_md


def register_in_catalog_index(
    catalog_index_path: str,
    entries: List[Tuple[str, str]],
    category: str = "Institucionales y Gubernamentales",
) -> int:
    """Registra idempotemente entradas `/nodes/<slug>/index.md` en `knowledge/index.md`."""
    idx_file = Path(catalog_index_path)
    if not idx_file.exists():
        raise FileNotFoundError(f"Índice de catálogo no encontrado: {catalog_index_path}")

    content = idx_file.read_text(encoding="utf-8")
    lines = content.splitlines()

    new_links: List[str] = []
    for slug, title in entries:
        if f"/nodes/{slug}/" in content:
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


def write_ckan_inventory_csv(csv_path: str, rows: List[Dict[str, Any]]) -> None:
    """Escribe un inventario CSV consolidado de los paquetes CKAN cosechados."""
    out_p = Path(csv_path)
    out_p.parent.mkdir(parents=True, exist_ok=True)
    fieldnames = [
        "id", "name", "title", "organization", "license_id",
        "num_resources", "formats", "metadata_modified", "url",
    ]
    with open(out_p, "w", encoding="utf-8", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=fieldnames)
        writer.writeheader()
        for r in rows:
            writer.writerow(r)


def harvest_ckan(
    base_url: str,
    query: str = "",
    package_id: str = "",
    limit: int = 10,
    token: str = "",
    out_dir: Optional[str] = None,
    prefix: str = "",
    catalog_index: str = "",
    category: str = "Institucionales y Gubernamentales",
    inventory_path: str = "",
) -> List[Dict[str, Any]]:
    """Consulta una instancia CKAN usando la librería oficial `ckanapi` (con fallback urllib)."""
    parsed_base = urllib.parse.urlparse(base_url.strip())
    if parsed_base.scheme not in ("http", "https") or not parsed_base.netloc:
        raise ValueError(f"OE6-INVALID-URL: URL CKAN inválida o esquema no permitido '{base_url}'")

    clean_base = base_url.strip().rstrip("/")
    headers = {}
    if token:
        headers["Authorization"] = token
        headers["X-CKAN-API-Key"] = token

    packages: List[Dict[str, Any]] = []

    if ckanapi is not None:
        ckan = ckanapi.RemoteCKAN(clean_base, apikey=token or None, user_agent=USER_AGENT)
        if package_id:
            pkg = ckan.action.package_show(id=package_id)
            if isinstance(pkg, dict):
                packages.append(pkg)
        else:
            search_kwargs: Dict[str, Any] = {"rows": limit}
            if query:
                search_kwargs["q"] = query
            res = ckan.action.package_search(**search_kwargs)
            if isinstance(res, dict):
                packages = res.get("results", [])
    else:
        if package_id:
            endpoint = f"{clean_base}/api/3/action/package_show"
            resp = fetch_json(endpoint, headers=headers, payload={"id": package_id})
            if resp.get("success") and "result" in resp:
                packages.append(resp["result"])
        else:
            payload: Dict[str, Any] = {"rows": limit}
            if query:
                payload["q"] = query
            endpoint = f"{clean_base}/api/3/action/package_search"
            resp = fetch_json(endpoint, headers=headers, payload=payload)
            if resp.get("success") and "result" in resp:
                packages = resp["result"].get("results", [])

    results: List[Dict[str, Any]] = []
    inventory_rows: List[Dict[str, Any]] = []
    catalog_entries: List[Tuple[str, str]] = []
    target_path = Path(out_dir).resolve() if out_dir else None
    if target_path:
        target_path.mkdir(parents=True, exist_ok=True)

    for pkg in packages:
        manifest, index_md = ckan_package_to_okf(pkg, clean_base, prefix=prefix)
        pkg_slug = manifest["name"]
        fmt_list = []
        for r in manifest["resources"]:
            rf = str(r.get("format") or "")
            if rf and rf not in fmt_list:
                fmt_list.append(rf)
        org_obj = pkg.get("organization") if isinstance(pkg.get("organization"), dict) else {}

        results.append({
            "name": pkg_slug,
            "title": manifest["title"],
            "resources_count": len(manifest["resources"]),
            "ckan_id": pkg.get("id"),
        })
        inventory_rows.append({
            "id": pkg.get("id") or "",
            "name": pkg_slug,
            "title": manifest["title"],
            "organization": org_obj.get("title") or org_obj.get("name") or "",
            "license_id": pkg.get("license_id") or pkg.get("license_title") or "",
            "num_resources": len(manifest["resources"]),
            "formats": ",".join(fmt_list),
            "metadata_modified": pkg.get("metadata_modified") or "",
            "url": f"{clean_base}/dataset/{pkg.get('name', pkg.get('id', ''))}",
        })
        catalog_entries.append((pkg_slug, manifest["title"]))

        if target_path:
            pkg_dir = target_path / pkg_slug
            pkg_dir.mkdir(parents=True, exist_ok=True)

            # Escribir datapackage
            if yaml:
                dp_file = pkg_dir / "datapackage.yaml"
                with open(dp_file, "w", encoding="utf-8") as f:
                    yaml.dump(manifest, f, allow_unicode=True, sort_keys=False)
            else:
                dp_file = pkg_dir / "datapackage.json"
                with open(dp_file, "w", encoding="utf-8") as f:
                    json.dump(manifest, f, indent=2, ensure_ascii=False)

            # Escribir index.md
            with open(pkg_dir / "index.md", "w", encoding="utf-8") as f:
                f.write(index_md)

    if inventory_path:
        write_ckan_inventory_csv(inventory_path, inventory_rows)

    if catalog_index and target_path:
        register_in_catalog_index(catalog_index, catalog_entries, category=category)

    return results


def main():
    parser = argparse.ArgumentParser(
        description="Lector y Cosechador de Instancias CKAN a Paquetes OKF v0.3/v0.4",
    )
    parser.add_argument("--url", "-u", required=True, help="URL base de la instancia CKAN (ej. https://datos.gob.bo)")
    parser.add_argument("--query", "-q", default="", help="Filtro de búsqueda de datasets")
    parser.add_argument("--package-id", "-p", default="", help="Identificador o slug de un dataset específico")
    parser.add_argument("--limit", "-l", type=int, default=10, help="Límite de datasets a consultar")
    parser.add_argument("--token", "-t", default="", help="Token o API Key de autenticación")
    parser.add_argument("--out", "-o", default="", help="Directorio destino para guardar los bundles OKF")
    parser.add_argument("--prefix", default="", help="Prefijo opcional para el slug del paquete")
    parser.add_argument("--catalog-index", default="", help="Ruta a knowledge/index.md para registrar automáticamente los nodos")
    parser.add_argument("--category", default="Institucionales y Gubernamentales", help="Categoría destino en catalog-index")
    parser.add_argument("--inventory", default="", help="Ruta CSV de inventario consolidado")

    args = parser.parse_args()

    try:
        results = harvest_ckan(
            base_url=args.url,
            query=args.query,
            package_id=args.package_id,
            limit=args.limit,
            token=args.token,
            out_dir=args.out or None,
            prefix=args.prefix,
            catalog_index=args.catalog_index,
            category=args.category,
            inventory_path=args.inventory,
        )
        report = {
            "status": "success",
            "client": "ckanapi" if ckanapi is not None else "urllib",
            "ckan_url": args.url,
            "total_packages": len(results),
            "packages": results,
            "output_directory": args.out or "(stdout)",
        }
        print(json.dumps(report, indent=2, ensure_ascii=False))
    except Exception as e:
        err_report = {
            "status": "error",
            "error": str(e),
            "ckan_url": args.url,
        }
        print(json.dumps(err_report, indent=2, ensure_ascii=False), file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
