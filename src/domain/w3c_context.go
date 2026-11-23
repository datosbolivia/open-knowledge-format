package domain

import (
	_ "embed"
	"strings"
)

//go:embed ns_v04.jsonld
var EmbeddedContextV04 []byte

// OKFImplicitContextURI is the sovereign, offline-safe W3C JSON-LD @context URN for OKF/ODKF v0.4 (§14.2, §16.4).
// Nodes serve the embedded JSON-LD 1.1 document locally at /.well-known/okf-context.jsonld.
const OKFImplicitContextURI = "urn:okf:ns:v0.4"

// OKFLocalContextPath is the node-local HTTP path serving the dereferenceable JSON-LD 1.1 @context document.
const OKFLocalContextPath = "/.well-known/okf-context.jsonld"

// W3CStandardNamespaces enumerates the canonical W3C and allied vocabularies in the OKF v0.4 @context.
func W3CStandardNamespaces() map[string]string {
	return map[string]string{
		"@vocab":  "urn:okf:ns:v0.4#",
		"okf":     "urn:okf:ns:v0.4#",
		"dcat":    "http://www.w3.org/ns/dcat#",
		"dcterms": "http://purl.org/dc/terms/",
		"dct":     "http://purl.org/dc/terms/",
		"prov":    "http://www.w3.org/ns/prov#",
		"skos":    "http://www.w3.org/2004/02/skos/core#",
		"odrl":    "http://www.w3.org/ns/odrl/2/",
		"dpv":     "https://w3id.org/dpv#",
		"dqv":     "http://www.w3.org/ns/dqv#",
		"qudt":    "http://qudt.org/schema/qudt/",
		"owl":     "http://www.w3.org/2002/07/owl#",
		"schema":  "https://schema.org/",
		"spdx":    "http://spdx.org/rdf/terms#",
	}
}

var w3cKeyToOKFKey = map[string]string{
	"@type":                                  "type",
	"@id":                                    "resource",
	"dcterms:title":                          "title",
	"dct:title":                              "title",
	"http://purl.org/dc/terms/title":         "title",
	"https://schema.org/name":                "title",
	"schema:name":                            "title",
	"dcterms:description":                    "description",
	"dct:description":                        "description",
	"http://purl.org/dc/terms/description":   "description",
	"https://schema.org/description":         "description",
	"schema:description":                     "description",
	"dcterms:license":                        "license",
	"dct:license":                            "license",
	"http://purl.org/dc/terms/license":       "license",
	"schema:license":                         "license",
	"dcat:keyword":                           "tags",
	"schema:keywords":                        "tags",
	"dcat:theme":                             "skos",
	"dcat:conformsTo":                        "contracts",
	"dcterms:conformsTo":                     "contracts",
	"dct:conformsTo":                         "contracts",
	"prov:wasDerivedFrom":                    "sources",
	"http://www.w3.org/ns/prov#wasDerivedFrom": "sources",
	"prov:qualifiedGeneration":               "generated",
	"prov:wasGeneratedBy":                    "generated",
	"prov:wasAttributedTo":                   "verified",
	"odrl:hasPolicy":                         "policy",
	"http://www.w3.org/ns/odrl/2/hasPolicy":  "policy",
	"dqv:hasQualityMeasurement":              "quality",
	"okf:staleAfter":                         "stale_after",
	"skos:exactMatch":                        "exact_match",
	"skos:closeMatch":                        "close_match",
	"skos:broader":                           "broader",
	"dcterms:spatial":                        "spatial",
	"dct:spatial":                            "spatial",
	"dcterms:temporal":                       "temporal",
	"dct:temporal":                           "temporal",
}

// NormalizeW3CFrontmatterMap maps explicit W3C CURIE/IRI keys and deprecated v0.2 aliases
// into canonical OKF v0.3 YAML-LD keys while keeping unknown producer keys intact.
func NormalizeW3CFrontmatterMap(raw map[string]interface{}) map[string]interface{} {
	if raw == nil {
		return map[string]interface{}{}
	}
	out := make(map[string]interface{}, len(raw))
	for k, v := range raw {
		if k == "@context" {
			continue
		}
		if mapped, ok := w3cKeyToOKFKey[strings.TrimSpace(k)]; ok {
			if _, exists := raw[mapped]; !exists {
				out[mapped] = v
				continue
			}
		}
		out[k] = v
	}

	// Normalize type aliases (e.g. "http://www.w3.org/ns/dcat#Dataset" -> "dcat:Dataset")
	if tRaw, ok := out["type"].(string); ok {
		tTrim := strings.TrimSpace(tRaw)
		switch tTrim {
		case "http://www.w3.org/ns/dcat#Dataset":
			out["type"] = "dcat:Dataset"
		case "http://www.w3.org/ns/dcat#DataService":
			out["type"] = "dcat:DataService"
		case "http://www.w3.org/ns/dcat#Catalog":
			out["type"] = "dcat:Catalog"
		case "http://www.w3.org/2004/02/skos/core#Concept":
			out["type"] = "skos:Concept"
		}
	}

	// Deprecated v0.2 alias: freshness.expires -> stale_after
	if _, hasStale := out["stale_after"]; !hasStale {
		if freshMap, ok := toStringKeyMap(out["freshness"]); ok {
			if exp, okExp := freshMap["expires"]; okExp && exp != nil {
				out["stale_after"] = exp
			}
		}
	}

	// Deprecated v0.2 alias: lineage.sources / lineage.source -> sources
	if _, hasSources := out["sources"]; !hasSources {
		if linMap, ok := toStringKeyMap(out["lineage"]); ok {
			if srcs, okS := linMap["sources"]; okS && srcs != nil {
				out["sources"] = srcs
			} else if src, okSingle := linMap["source"]; okSingle && src != nil {
				out["sources"] = src
			}
		}
	}

	return out
}

func toStringKeyMap(v interface{}) (map[string]interface{}, bool) {
	switch m := v.(type) {
	case map[string]interface{}:
		return m, true
	case map[interface{}]interface{}:
		res := make(map[string]interface{}, len(m))
		for k, val := range m {
			if ks, ok := k.(string); ok {
				res[ks] = val
			}
		}
		return res, true
	default:
		return nil, false
	}
}

// EnsureExtrasNamespace initializes and returns the _extras[namespace] map on a Manifest.
func EnsureExtrasNamespace(extras *map[string]map[string]interface{}, namespace string) map[string]interface{} {
	if *extras == nil {
		*extras = make(map[string]map[string]interface{})
	}
	ns := strings.ToLower(strings.TrimSpace(namespace))
	if (*extras)[ns] == nil {
		(*extras)[ns] = make(map[string]interface{})
	}
	return (*extras)[ns]
}

// CloneExtras deep-copies top-level _extras namespaces.
func CloneExtras(src map[string]map[string]interface{}) map[string]map[string]interface{} {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]map[string]interface{}, len(src))
	for ns, kv := range src {
		if len(kv) == 0 {
			continue
		}
		inner := make(map[string]interface{}, len(kv))
		for k, v := range kv {
			inner[k] = v
		}
		dst[ns] = inner
	}
	if len(dst) == 0 {
		return nil
	}
	return dst
}
