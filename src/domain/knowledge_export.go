package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// FrictionlessResource mirrors a CKAN/Frictionless datapackage resource entry (ADR 0012).
type FrictionlessResource struct {
	Name        string                 `json:"name"`
	Path        string                 `json:"path,omitempty"`
	Format      string                 `json:"format,omitempty"`
	Mediatype   string                 `json:"mediatype,omitempty"`
	Description string                 `json:"description,omitempty"`
	Bytes       int64                  `json:"bytes,omitempty"`
	SHA256      string                 `json:"hash,omitempty"`
	Custom      map[string]interface{} `json:"custom,omitempty"`
}

// CKANDataPackageJSON mirrors the CKAN / Frictionless DataPackage serialization bridge,
// preserving standard fields alongside bijective ODKF / source _extras.
type CKANDataPackageJSON struct {
	Name        string                 `json:"name"`
	Title       string                 `json:"title,omitempty"`
	Description string                 `json:"description,omitempty"`
	License     string                 `json:"license,omitempty"`
	Version     string                 `json:"version,omitempty"`
	Keywords    []string               `json:"keywords,omitempty"`
	Resources   []FrictionlessResource `json:"resources"`
	Extras      map[string]interface{} `json:"extras,omitempty"`
	Custom      map[string]interface{} `json:"custom,omitempty"`
}

// DCATDistribution mirrors a W3C DCAT v3 dataset distribution.
type DCATDistribution struct {
	Type        string `json:"@type"`
	Title       string `json:"dcterms:title,omitempty"`
	Description string `json:"dcterms:description,omitempty"`
	Format      string `json:"dct:format,omitempty"`
	MediaType   string `json:"dcat:mediaType,omitempty"`
	AccessURL   string `json:"dcat:accessURL,omitempty"`
	ByteSize    int64  `json:"dcat:byteSize,omitempty"`
	Checksum    string `json:"spdx:checksum,omitempty"`
}

// DCATDatasetJSON mirrors a W3C DCAT v3 + PROV-O + SKOS + ODRL JSON-LD document.
type DCATDatasetJSON struct {
	Context         interface{}                       `json:"@context"`
	Type            string                            `json:"@type"`
	ID              string                            `json:"@id,omitempty"`
	Title           string                            `json:"dct:title"`
	Description     string                            `json:"dct:description,omitempty"`
	License         string                            `json:"dct:license,omitempty"`
	Issued          string                            `json:"dct:issued,omitempty"`
	Modified        string                            `json:"dct:modified,omitempty"`
	Version         string                            `json:"owl:versionInfo,omitempty"`
	Keywords        []string                          `json:"dcat:keyword,omitempty"`
	Theme           []string                          `json:"dcat:theme,omitempty"`
	ExactMatch      []string                          `json:"skos:exactMatch,omitempty"`
	CloseMatch      []string                          `json:"skos:closeMatch,omitempty"`
	Broader         []string                          `json:"skos:broader,omitempty"`
	ConformsTo      []Contract                        `json:"dct:conformsTo,omitempty"`
	WasDerivedFrom  []interface{}                     `json:"prov:wasDerivedFrom,omitempty"`
	Generated       *GeneratedSpec                    `json:"prov:qualifiedGeneration,omitempty"`
	Verified        []VerificationRecord              `json:"prov:wasAttributedTo,omitempty"`
	HasPolicy       interface{}                       `json:"odrl:hasPolicy,omitempty"`
	Policies        []PolicySpec                      `json:"okf:policies,omitempty"`
	Nature          string                            `json:"okf:nature,omitempty"`
	Status          string                            `json:"okf:status,omitempty"`
	StaleAfter      string                            `json:"okf:staleAfter,omitempty"`
	Dimensions      []string                          `json:"okf:dimensions,omitempty"`
	SemanticFields  []SemanticFieldMapping            `json:"okf:semanticFields,omitempty"`
	Spatial         *SpatialCoverage                  `json:"dct:spatial,omitempty"`
	Temporal        *TemporalCoverage                 `json:"dct:temporal,omitempty"`
	Quality         *QualityProfile                   `json:"dqv:hasQualityMeasurement,omitempty"`
	Transformations []LineageTransformation           `json:"prov:wasGeneratedBy,omitempty"`
	Signatures      []Signature                       `json:"okf:signatures,omitempty"`
	Distribution    []DCATDistribution                `json:"dcat:distribution,omitempty"`
	Extras          map[string]map[string]interface{} `json:"_extras,omitempty"`
	CustomFields    map[string]interface{}            `json:"okf:customFields,omitempty"`
}

const (
	// CKANDataPackageProfile identifies the Frictionless/cross-storage bridge serialization.
	CKANDataPackageProfile = "ckan-datapackage"
)

func dcatInlineContext() map[string]interface{} {
	ctx := map[string]interface{}{"@version": 1.1}
	for k, v := range W3CStandardNamespaces() {
		ctx[k] = v
	}
	return ctx
}

// ToCKANActionJSON serializes an ODKF DataProduct into native CKAN Action API v3
// (package_create / package_show) JSON with string-valued extras [{"key": k, "value": v}].
func (dp *DataProduct) ToCKANActionJSON() ([]byte, error) {
	title := strings.TrimSpace(dp.Manifest.Title)
	name := Slugify(title)
	if strings.TrimSpace(dp.ID) != "" && (title == "" || len(dp.Manifest.Extras) > 0) {
		name = strings.TrimSpace(dp.ID)
	}
	ckanExtrasNS := dp.Manifest.Extras["ckan"]
	if rawName, ok := ckanExtrasNS["name"].(string); ok && strings.TrimSpace(rawName) != "" {
		name = strings.TrimSpace(rawName)
	}

	resources := make([]map[string]interface{}, 0, len(dp.Resources))
	for _, r := range dp.Resources {
		resItem := map[string]interface{}{
			"name":   r.Name,
			"url":    r.Path,
			"format": strings.ToUpper(strings.TrimSpace(r.Format)),
		}
		if r.Description != "" {
			resItem["description"] = r.Description
		}
		if r.BytesCount > 0 {
			resItem["size"] = r.BytesCount
		}
		if r.HashSHA256 != "" {
			resItem["hash"] = r.HashSHA256
		}
		resources = append(resources, resItem)
	}

	var tags []map[string]interface{}
	for _, t := range dp.Manifest.Tags {
		if strings.TrimSpace(t) != "" {
			tags = append(tags, map[string]interface{}{"name": strings.TrimSpace(t)})
		}
	}

	encodeExtraVal := func(v interface{}) string {
		if s, ok := v.(string); ok {
			return s
		}
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprintf("%v", v)
		}
		return string(b)
	}

	extrasKV := make(map[string]string)
	setExtraJSON := func(key string, val interface{}) {
		if val == nil {
			return
		}
		extrasKV[key] = encodeExtraVal(val)
	}
	if dp.Manifest.Nature != "" {
		extrasKV["okf:nature"] = dp.Manifest.Nature
	}
	if dp.Manifest.Status != "" {
		extrasKV["okf:status"] = dp.Manifest.Status
	}
	if dp.Manifest.StaleAfter != "" {
		extrasKV["okf:stale_after"] = dp.Manifest.StaleAfter
	}
	if dp.Manifest.Policy != nil {
		setExtraJSON("okf:policy", dp.Manifest.Policy)
	}
	if len(dp.Manifest.Policies) > 0 {
		setExtraJSON("okf:policies", dp.Manifest.Policies)
	}
	if len(dp.Manifest.Signatures) > 0 {
		setExtraJSON("okf:signatures", dp.Manifest.Signatures)
	}
	if len(dp.Manifest.Dimensions) > 0 {
		setExtraJSON("okf:dimensions", []string(dp.Manifest.Dimensions))
	}
	if len(dp.Manifest.SKOS) > 0 {
		setExtraJSON("okf:skos", []string(dp.Manifest.SKOS))
	}
	if dp.Manifest.Spatial != nil {
		setExtraJSON("okf:spatial", dp.Manifest.Spatial)
	}
	if dp.Manifest.Temporal != nil {
		setExtraJSON("okf:temporal", dp.Manifest.Temporal)
	}
	if len(dp.Manifest.Contracts) > 0 {
		setExtraJSON("okf:contracts", dp.Manifest.Contracts)
	}
	if emitter := dp.Manifest.Lineage.Emitter; emitter != nil {
		extrasKV["okf:emitter"] = emitter.By
	} else if dp.Manifest.Emitter != nil {
		extrasKV["okf:emitter"] = dp.Manifest.Emitter.By
	}
	if len(dp.Manifest.CustomFields) > 0 {
		setExtraJSON("okf:custom_fields", dp.Manifest.CustomFields)
	}
	otherExtras := make(map[string]map[string]interface{})
	for ns, kv := range dp.Manifest.Extras {
		if ns != "ckan" && len(kv) > 0 {
			otherExtras[ns] = kv
		}
	}
	if len(otherExtras) > 0 {
		setExtraJSON("okf:extras", otherExtras)
	}

	out := map[string]interface{}{
		"name":      name,
		"resources": resources,
	}
	if title != "" {
		out["title"] = title
	}
	desc := firstNonEmptyString(dp.Description, dp.Manifest.Description)
	if desc != "" {
		out["notes"] = desc
	}
	if dp.Manifest.License != "" {
		out["license_id"] = dp.Manifest.License
	}
	if dp.Manifest.Lineage.Version != "" {
		out["version"] = dp.Manifest.Lineage.Version
	}
	if len(tags) > 0 {
		out["tags"] = tags
	}

	// Rehydrate CKAN extras & root-level CKAN properties from _extras.ckan
	rootReserved := map[string]bool{
		"name": true, "title": true, "notes": true, "license_id": true,
		"version": true, "tags": true, "resources": true, "extras": true,
	}
	if ckanExtrasNS != nil {
		if rawExtrasMap, ok := ckanExtrasNS["ckan_extras"].(map[string]interface{}); ok {
			for k, v := range rawExtrasMap {
				if _, exists := extrasKV[k]; !exists {
					extrasKV[k] = encodeExtraVal(v)
				}
			}
		}
		for k, v := range ckanExtrasNS {
			if k == "ckan_extras" || k == "ckan_extras_list" || rootReserved[k] {
				continue
			}
			out[k] = v
		}
	}

	extraKeys := make([]string, 0, len(extrasKV))
	for k := range extrasKV {
		extraKeys = append(extraKeys, k)
	}
	sort.Strings(extraKeys)
	extrasList := make([]map[string]string, 0, len(extraKeys))
	for _, k := range extraKeys {
		extrasList = append(extrasList, map[string]string{
			"key":   k,
			"value": extrasKV[k],
		})
	}
	if len(extrasList) > 0 {
		out["extras"] = extrasList
	}
	return json.MarshalIndent(out, "", "  ")
}

// ToCKANDataPackageJSON converts an ODKF DataProduct into CKAN/Frictionless JSON,
// rehydrating _extras.ckan to top-level/extras and preserving all OKF paradata without loss.
func (dp *DataProduct) ToCKANDataPackageJSON() ([]byte, error) {
	rawMap, err := dp.buildDataPackageMap("ckan")
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(rawMap, "", "  ")
}

// ToFrictionlessDataPackageJSON converts an ODKF DataProduct into a Frictionless DataPackage v1/v2 JSON,
// rehydrating _extras.frictionless and storing OKF paradata in "custom".
func (dp *DataProduct) ToFrictionlessDataPackageJSON() ([]byte, error) {
	rawMap, err := dp.buildDataPackageMap("frictionless")
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(rawMap, "", "  ")
}

func (dp *DataProduct) buildDataPackageMap(targetNS string) (map[string]interface{}, error) {
	title := strings.TrimSpace(dp.Manifest.Title)
	name := Slugify(title)
	if strings.TrimSpace(dp.ID) != "" && (title == "" || len(dp.Manifest.Extras) > 0) {
		name = strings.TrimSpace(dp.ID)
	}
	if nsExtras, ok := dp.Manifest.Extras[targetNS]; ok {
		if rawName, ok := nsExtras["name"].(string); ok && strings.TrimSpace(rawName) != "" {
			name = strings.TrimSpace(rawName)
		}
	}
	resources := make([]FrictionlessResource, 0, len(dp.Resources))
	for _, r := range dp.Resources {
		resources = append(resources, FrictionlessResource{
			Name:        r.Name,
			Path:        r.Path,
			Format:      strings.ToLower(strings.TrimSpace(r.Format)),
			Description: r.Description,
			Bytes:       r.BytesCount,
			SHA256:      r.HashSHA256,
		})
	}

	envelope := make(map[string]interface{})
	if len(dp.Manifest.Dimensions) > 0 {
		envelope["dimensions"] = []string(dp.Manifest.Dimensions)
	}
	if len(dp.Manifest.SKOS) > 0 {
		envelope["skos"] = []string(dp.Manifest.SKOS)
	}
	if dp.Manifest.Spatial != nil {
		envelope["spatial"] = dp.Manifest.Spatial
	}
	if dp.Manifest.Temporal != nil {
		envelope["temporal"] = dp.Manifest.Temporal
	}
	if dp.Manifest.Status != "" {
		envelope["status"] = dp.Manifest.Status
	}
	if dp.Manifest.StaleAfter != "" {
		envelope["stale_after"] = dp.Manifest.StaleAfter
	}
	if dp.Manifest.Nature != "" {
		envelope["nature"] = dp.Manifest.Nature
	}
	if dp.Manifest.Generated != nil {
		envelope["generated"] = dp.Manifest.Generated
	}
	if len(dp.Manifest.Verified) > 0 {
		envelope["verified"] = dp.Manifest.Verified
	}
	if dp.Manifest.Policy != nil {
		envelope["policy"] = dp.Manifest.Policy
	}
	if len(dp.Manifest.Policies) > 0 {
		envelope["policies"] = dp.Manifest.Policies
	}
	if len(dp.Manifest.Signatures) > 0 {
		envelope["signatures"] = dp.Manifest.Signatures
	}
	if emitter := dp.Manifest.Lineage.Emitter; emitter != nil {
		envelope["emitter"] = emitter.By
	} else if dp.Manifest.Emitter != nil {
		envelope["emitter"] = dp.Manifest.Emitter.By
	}
	if len(dp.Manifest.CustomFields) > 0 {
		envelope["okf_custom_fields"] = dp.Manifest.CustomFields
	}

	// Preserve foreign namespaces inside _extras
	otherExtras := make(map[string]map[string]interface{})
	for ns, kv := range dp.Manifest.Extras {
		if ns != targetNS && len(kv) > 0 {
			otherExtras[ns] = kv
		}
	}
	if len(otherExtras) > 0 {
		envelope["_extras"] = otherExtras
	}

	out := map[string]interface{}{
		"name":      name,
		"resources": resources,
	}
	if title != "" {
		out["title"] = title
	}
	desc := dp.Description
	if desc == "" {
		desc = dp.Manifest.Description
	}
	if desc != "" {
		out["description"] = desc
	}
	if dp.Manifest.License != "" {
		out["license"] = dp.Manifest.License
	}
	if dp.Manifest.Lineage.Version != "" {
		out["version"] = dp.Manifest.Lineage.Version
	}
	if len(dp.Manifest.Tags) > 0 {
		out["keywords"] = []string(dp.Manifest.Tags)
	}

	// Rehydrate targetNS extras directly onto root (without overwriting core canonical fields unless native to targetNS)
	if nsExtras, ok := dp.Manifest.Extras[targetNS]; ok {
		for k, v := range nsExtras {
			out[k] = v
		}
	}

	if targetNS == "ckan" {
		out["extras"] = envelope
	} else {
		out["custom"] = envelope
	}

	return out, nil
}

// FromCKANJSON parses a CKAN package JSON payload into a canonical DataProduct while storing
// unmapped CKAN-specific keys inside Manifest.Extras["ckan"].
func FromCKANJSON(data []byte) (*DataProduct, error) {
	return parseDataPackageLikeJSON(data, "ckan")
}

// FromFrictionlessDataPackage parses a Frictionless datapackage.json / .yaml payload into a DataProduct,
// storing unmapped Frictionless keys inside Manifest.Extras["frictionless"].
func FromFrictionlessDataPackage(data []byte) (*DataProduct, error) {
	return parseDataPackageLikeJSON(data, "frictionless")
}

func parseDataPackageLikeJSON(data []byte, sourceNS string) (*DataProduct, error) {
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("failed parsing %s manifest: %w", sourceNS, err)
	}
	norm := NormalizeYAMLValue(raw)
	rawMap, ok := norm.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("expected JSON/YAML object for %s manifest", sourceNS)
	}

	knownKeys := map[string]bool{
		"name": true, "id": true, "title": true, "notes": true, "description": true,
		"license": true, "license_id": true, "version": true, "keywords": true, "tags": true,
		"resources": true, "extras": true, "custom": true,
	}

	id := firstNonEmptyString(rawMap["name"], rawMap["id"])
	title := firstNonEmptyString(rawMap["title"], id)
	desc := firstNonEmptyString(rawMap["description"], rawMap["notes"])
	license := firstNonEmptyString(rawMap["license"], rawMap["license_id"])
	version := firstNonEmptyString(rawMap["version"])

	mf := Manifest{
		Type:        "dcat:Dataset",
		Nature:      "tabular",
		Title:       title,
		Description: desc,
		License:     license,
		Lineage: Lineage{
			Version: version,
		},
	}

	// Extract tags/keywords
	if kw, ok := rawMap["keywords"].([]interface{}); ok {
		for _, item := range kw {
			if s, isStr := item.(string); isStr && strings.TrimSpace(s) != "" {
				mf.Tags = append(mf.Tags, strings.TrimSpace(s))
			}
		}
	} else if tList, ok := rawMap["tags"].([]interface{}); ok {
		for _, item := range tList {
			switch tv := item.(type) {
			case string:
				mf.Tags = append(mf.Tags, tv)
			case map[string]interface{}:
				if n, okN := tv["name"].(string); okN {
					mf.Tags = append(mf.Tags, n)
				}
			}
		}
	}

	// Rehydrate OKF paradata from extras / custom envelope
	for _, envKey := range []string{"extras", "custom"} {
		if envMap, ok := rawMap[envKey].(map[string]interface{}); ok {
			restoreOKFEnvelope(&mf, envMap, sourceNS)
		} else if envList, ok := rawMap[envKey].([]interface{}); ok {
			// Native CKAN Action API v3 uses [{"key": "...", "value": "..."}]
			ckanActionEnv := make(map[string]interface{})
			rawCKANExtras := make(map[string]interface{})
			for _, item := range envList {
				entry, okE := item.(map[string]interface{})
				if !okE {
					continue
				}
				k := strings.TrimSpace(fmt.Sprintf("%v", entry["key"]))
				if k == "" || k == "<nil>" {
					continue
				}
				rawVal := entry["value"]
				decodedVal := rawVal
				if vs, okStr := rawVal.(string); okStr {
					tr := strings.TrimSpace(vs)
					if (strings.HasPrefix(tr, "{") && strings.HasSuffix(tr, "}")) ||
						(strings.HasPrefix(tr, "[") && strings.HasSuffix(tr, "]")) ||
						tr == "true" || tr == "false" {
						var parsedJSON interface{}
						if json.Unmarshal([]byte(tr), &parsedJSON) == nil {
							decodedVal = parsedJSON
						}
					}
				}
				switch {
				case strings.HasPrefix(k, "okf:"):
					subKey := strings.TrimPrefix(k, "okf:")
					if subKey == "extras" {
						ckanActionEnv["_extras"] = decodedVal
					} else if subKey == "custom_fields" {
						ckanActionEnv["okf_custom_fields"] = decodedVal
					} else {
						ckanActionEnv[subKey] = decodedVal
					}
				case k == "x-policy":
					ckanActionEnv["policy"] = decodedVal
				default:
					rawCKANExtras[k] = rawVal
				}
			}
			if len(ckanActionEnv) > 0 {
				restoreOKFEnvelope(&mf, ckanActionEnv, sourceNS)
			}
			if len(rawCKANExtras) > 0 {
				nsMap := EnsureExtrasNamespace(&mf.Extras, sourceNS)
				nsMap["ckan_extras"] = rawCKANExtras
			}
		}
	}

	// Capture all unmapped source-standard keys into _extras[sourceNS]
	for k, v := range rawMap {
		if !knownKeys[k] {
			nsMap := EnsureExtrasNamespace(&mf.Extras, sourceNS)
			nsMap[k] = v
		}
	}
	if notes, hasNotes := rawMap["notes"]; hasNotes && rawMap["description"] == nil {
		nsMap := EnsureExtrasNamespace(&mf.Extras, sourceNS)
		nsMap["notes"] = notes
	}

	// Extract resources
	var resources []Resource
	if resList, ok := rawMap["resources"].([]interface{}); ok {
		for idx, item := range resList {
			rm, okM := item.(map[string]interface{})
			if !okM {
				continue
			}
			rName := firstNonEmptyString(rm["name"], fmt.Sprintf("resource_%d", idx))
			rPath := firstNonEmptyString(rm["path"], rm["url"])
			rFmt := strings.ToLower(firstNonEmptyString(rm["format"]))
			rHash := firstNonEmptyString(rm["hash"], rm["sha256"])
			var rBytes int64
			for _, bField := range []interface{}{rm["bytes"], rm["size"]} {
				switch bv := bField.(type) {
				case int:
					rBytes = int64(bv)
				case int64:
					rBytes = bv
				case float64:
					rBytes = int64(bv)
				}
				if rBytes > 0 {
					break
				}
			}
			resources = append(resources, Resource{
				Name:        rName,
				Path:        rPath,
				Format:      rFmt,
				Description: firstNonEmptyString(rm["description"]),
				HashSHA256:  rHash,
				BytesCount:  rBytes,
			})
		}
	}

	if id == "" {
		id = Slugify(title)
	}
	return &DataProduct{
		ID:          id,
		Manifest:    mf,
		Description: desc,
		Resources:   resources,
	}, nil
}

func restoreOKFEnvelope(mf *Manifest, env map[string]interface{}, defaultNS string) {
	envelopeKnown := map[string]bool{
		"dimensions": true, "skos": true, "spatial": true, "temporal": true,
		"status": true, "stale_after": true, "nature": true, "generated": true,
		"verified": true, "policy": true, "policies": true, "contracts": true,
		"signatures": true, "emitter": true, "okf_custom_fields": true, "_extras": true,
	}
	rawBytes, err := json.Marshal(env)
	if err == nil {
		var partial struct {
			Dimensions   StringList                        `json:"dimensions"`
			SKOS         StringList                        `json:"skos"`
			Spatial      *SpatialCoverage                  `json:"spatial"`
			Temporal     *TemporalCoverage                 `json:"temporal"`
			Status       string                            `json:"status"`
			StaleAfter   string                            `json:"stale_after"`
			Nature       string                            `json:"nature"`
			Generated    *GeneratedSpec                    `json:"generated"`
			Verified     []VerificationRecord              `json:"verified"`
			Policy       interface{}                       `json:"policy"`
			Policies     []PolicySpec                      `json:"policies"`
			Contracts    []Contract                        `json:"contracts"`
			Signatures   []Signature                       `json:"signatures"`
			CustomFields map[string]interface{}            `json:"okf_custom_fields"`
			Extras       map[string]map[string]interface{} `json:"_extras"`
		}
		if json.Unmarshal(rawBytes, &partial) == nil {
			if len(partial.Dimensions) > 0 {
				mf.Dimensions = partial.Dimensions
			}
			if len(partial.SKOS) > 0 {
				mf.SKOS = partial.SKOS
			}
			if partial.Spatial != nil {
				mf.Spatial = partial.Spatial
			}
			if partial.Temporal != nil {
				mf.Temporal = partial.Temporal
			}
			if partial.Status != "" {
				mf.Status = partial.Status
			}
			if partial.StaleAfter != "" {
				mf.StaleAfter = partial.StaleAfter
			}
			if partial.Nature != "" {
				mf.Nature = partial.Nature
			}
			if partial.Generated != nil {
				mf.Generated = partial.Generated
			}
			if len(partial.Verified) > 0 {
				mf.Verified = partial.Verified
			}
			if partial.Policy != nil {
				mf.Policy = partial.Policy
			}
			if len(partial.Policies) > 0 {
				mf.Policies = partial.Policies
			}
			if len(partial.Contracts) > 0 {
				mf.Contracts = partial.Contracts
			}
			if len(partial.Signatures) > 0 {
				mf.Signatures = partial.Signatures
			}
			if len(partial.CustomFields) > 0 {
				mf.CustomFields = partial.CustomFields
			}
			for ns, kv := range partial.Extras {
				target := EnsureExtrasNamespace(&mf.Extras, ns)
				for k, v := range kv {
					target[k] = v
				}
			}
		}
	}
	for k, v := range env {
		if !envelopeKnown[k] {
			nsMap := EnsureExtrasNamespace(&mf.Extras, defaultNS)
			nsMap[k] = v
		}
	}
}

// ToDCATJSON converts an ODKF DataProduct into a W3C DCAT v3 + PROV-O + SKOS + ODRL JSON-LD document,
// preserving all metadata, paradata, contracts, and _extras losslessly.
func (dp *DataProduct) ToDCATJSON() ([]byte, error) {
	dcatType := strings.TrimSpace(dp.Manifest.Type)
	if dcatType == "" || strings.EqualFold(dcatType, "dataset") {
		dcatType = "dcat:Dataset"
	} else if strings.EqualFold(dcatType, "service") {
		dcatType = "dcat:DataService"
	}
	desc := dp.Description
	if desc == "" {
		desc = dp.Manifest.Description
	}
	keywords := []string(dp.Manifest.Tags)
	if len(keywords) == 0 && len(dp.Manifest.Dimensions) > 0 {
		keywords = []string(dp.Manifest.Dimensions)
	}
	theme := []string(dp.Manifest.SKOS)
	if len(theme) == 0 && len(dp.Manifest.Dimensions) > 0 {
		theme = []string(dp.Manifest.Dimensions)
	}

	out := DCATDatasetJSON{
		Context:         dcatInlineContext(),
		Type:            dcatType,
		ID:              firstNonEmptyString(dp.Manifest.Resource, dp.ID),
		Title:           dp.Manifest.Title,
		Description:     desc,
		License:         dp.Manifest.License,
		Version:         dp.Manifest.Lineage.Version,
		Keywords:        keywords,
		Theme:           theme,
		ExactMatch:      dp.Manifest.ExactMatch,
		CloseMatch:      dp.Manifest.CloseMatch,
		Broader:         dp.Manifest.Broader,
		ConformsTo:      dp.Manifest.Contracts,
		WasDerivedFrom:  dp.Manifest.Sources,
		Generated:       dp.Manifest.Generated,
		Verified:        dp.Manifest.Verified,
		HasPolicy:       dp.Manifest.Policy,
		Policies:        dp.Manifest.Policies,
		Nature:          dp.Manifest.Nature,
		Status:          dp.Manifest.Status,
		StaleAfter:      dp.Manifest.StaleAfter,
		Dimensions:      dp.Manifest.Dimensions,
		SemanticFields:  dp.Manifest.SemanticFields,
		Spatial:         dp.Manifest.Spatial,
		Temporal:        dp.Manifest.Temporal,
		Quality:         dp.Manifest.Quality,
		Transformations: dp.Manifest.Lineage.Transformations,
		Signatures:      dp.Manifest.Signatures,
		Extras:          CloneExtras(dp.Manifest.Extras),
		CustomFields:    dp.Manifest.CustomFields,
	}
	if !dp.Manifest.Lineage.UpdatedAt.IsZero() {
		out.Modified = dp.Manifest.Lineage.UpdatedAt.Format(time.RFC3339)
	}
	if dp.Manifest.Lineage.Emitter != nil && !dp.Manifest.Lineage.Emitter.At.IsZero() {
		out.Issued = dp.Manifest.Lineage.Emitter.At.Format(time.RFC3339)
	}

	out.Distribution = make([]DCATDistribution, 0, len(dp.Resources))
	for _, r := range dp.Resources {
		out.Distribution = append(out.Distribution, DCATDistribution{
			Type:        "dcat:Distribution",
			Title:       r.Name,
			Description: r.Description,
			Format:      strings.ToLower(strings.TrimSpace(r.Format)),
			AccessURL:   r.Path,
			ByteSize:    r.BytesCount,
			Checksum:    r.HashSHA256,
		})
	}
	return json.MarshalIndent(out, "", "  ")
}

// FromDCATJSON parses a W3C DCAT v3 / JSON-LD dataset document into a canonical DataProduct,
// preserving unmapped JSON-LD properties under _extras.dcat.
func FromDCATJSON(data []byte) (*DataProduct, error) {
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid DCAT JSON-LD: %w", err)
	}
	var parsed DCATDatasetJSON
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("failed decoding DCAT dataset fields: %w", err)
	}

	knownDCAT := map[string]bool{
		"@context": true, "@type": true, "@id": true, "dct:title": true, "dcterms:title": true,
		"dct:description": true, "dcterms:description": true, "dct:license": true, "dcterms:license": true,
		"dct:issued": true, "dct:modified": true, "owl:versionInfo": true, "dcat:keyword": true,
		"dcat:theme": true, "skos:exactMatch": true, "skos:closeMatch": true, "skos:broader": true,
		"dct:conformsTo": true, "dcterms:conformsTo": true, "dcat:conformsTo": true,
		"prov:wasDerivedFrom": true, "prov:qualifiedGeneration": true,
		"prov:wasAttributedTo": true, "odrl:hasPolicy": true, "okf:policies": true, "okf:nature": true,
		"okf:status": true, "okf:staleAfter": true, "okf:dimensions": true, "okf:semanticFields": true,
		"dct:spatial": true, "dct:temporal": true, "dqv:hasQualityMeasurement": true,
		"prov:wasGeneratedBy": true, "prov:wasGeneratedByActivity": true,
		"okf:signatures": true, "dcat:distribution": true,
		"_extras": true, "okf:customFields": true,
	}

	title := firstNonEmptyString(parsed.Title, raw["dcterms:title"], raw["title"], parsed.ID)
	desc := firstNonEmptyString(parsed.Description, raw["dcterms:description"], raw["description"])
	license := firstNonEmptyString(parsed.License, raw["dcterms:license"], raw["license"])
	typ := firstNonEmptyString(parsed.Type, "dcat:Dataset")

	contracts := parsed.ConformsTo
	if len(contracts) == 0 {
		for _, legacyKey := range []string{"dcterms:conformsTo", "dcat:conformsTo"} {
			if rawC, okC := raw[legacyKey]; okC && rawC != nil {
				if cb, errC := json.Marshal(rawC); errC == nil {
					var legacyContracts []Contract
					if json.Unmarshal(cb, &legacyContracts) == nil && len(legacyContracts) > 0 {
						contracts = legacyContracts
						break
					}
				}
			}
		}
	}
	transformations := parsed.Transformations
	if len(transformations) == 0 {
		if rawT, okT := raw["prov:wasGeneratedByActivity"]; okT && rawT != nil {
			if tb, errT := json.Marshal(rawT); errT == nil {
				var legacyTrans []LineageTransformation
				if json.Unmarshal(tb, &legacyTrans) == nil && len(legacyTrans) > 0 {
					transformations = legacyTrans
				}
			}
		}
	}

	mf := Manifest{
		Type:           typ,
		Title:          title,
		Description:    desc,
		Resource:       parsed.ID,
		License:        license,
		Tags:           parsed.Keywords,
		SKOS:           parsed.Theme,
		ExactMatch:     parsed.ExactMatch,
		CloseMatch:     parsed.CloseMatch,
		Broader:        parsed.Broader,
		Contracts:      contracts,
		Sources:        parsed.WasDerivedFrom,
		Generated:      parsed.Generated,
		Verified:       parsed.Verified,
		Policy:         parsed.HasPolicy,
		Policies:       parsed.Policies,
		Nature:         parsed.Nature,
		Status:         parsed.Status,
		StaleAfter:     parsed.StaleAfter,
		Dimensions:     parsed.Dimensions,
		SemanticFields: parsed.SemanticFields,
		Spatial:        parsed.Spatial,
		Temporal:       parsed.Temporal,
		Quality:        parsed.Quality,
		Signatures:     parsed.Signatures,
		Extras:         CloneExtras(parsed.Extras),
		CustomFields:   parsed.CustomFields,
		Lineage: Lineage{
			Version:         parsed.Version,
			Transformations: transformations,
		},
	}
	if parsed.Modified != "" {
		if ts, ok := ParseFlexibleTimestamp(parsed.Modified); ok {
			mf.Lineage.UpdatedAt = ts
		}
	}

	for k, v := range raw {
		if !knownDCAT[k] {
			ns := EnsureExtrasNamespace(&mf.Extras, "dcat")
			ns[k] = v
		}
	}

	resources := make([]Resource, 0, len(parsed.Distribution))
	for idx, dist := range parsed.Distribution {
		rName := dist.Title
		if rName == "" {
			rName = fmt.Sprintf("dist_%d", idx)
		}
		resources = append(resources, Resource{
			Name:        rName,
			Path:        dist.AccessURL,
			Format:      dist.Format,
			Description: dist.Description,
			BytesCount:  dist.ByteSize,
			HashSHA256:  dist.Checksum,
		})
	}

	id := Slugify(firstNonEmptyString(parsed.ID, title))
	return &DataProduct{
		ID:          id,
		Manifest:    mf,
		Description: desc,
		Resources:   resources,
	}, nil
}

// FromSTACJSON parses a SpatioTemporal Asset Catalog (STAC) Item or Collection JSON into a DataProduct,
// preserving geospatial properties (such as eo:cloud_cover, proj:epsg, stac_extensions) under _extras.stac.
func FromSTACJSON(data []byte) (*DataProduct, error) {
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid STAC JSON: %w", err)
	}
	id := firstNonEmptyString(raw["id"])
	props, _ := raw["properties"].(map[string]interface{})
	title := firstNonEmptyString(raw["title"], props["title"], id)
	desc := firstNonEmptyString(raw["description"], props["description"])
	license := firstNonEmptyString(raw["license"], props["license"])

	mf := Manifest{
		Type:        "dcat:Dataset",
		Nature:      "geospatial",
		Title:       title,
		Description: desc,
		License:     license,
	}

	if bboxRaw, ok := raw["bbox"].([]interface{}); ok {
		var bbox []float64
		for _, n := range bboxRaw {
			if f, isF := n.(float64); isF {
				bbox = append(bbox, f)
			}
		}
		if len(bbox) >= 4 {
			mf.Spatial = &SpatialCoverage{BBox: bbox}
		}
	}
	if props != nil {
		if dt := firstNonEmptyString(props["datetime"], props["start_datetime"]); dt != "" {
			mf.Temporal = &TemporalCoverage{
				Start: dt,
				End:   firstNonEmptyString(props["end_datetime"], dt),
			}
		}
		stacProps := make(map[string]interface{})
		for k, v := range props {
			if k != "title" && k != "description" && k != "license" && k != "datetime" && k != "start_datetime" && k != "end_datetime" {
				stacProps[k] = v
			}
		}
		if len(stacProps) > 0 {
			EnsureExtrasNamespace(&mf.Extras, "stac")["properties"] = stacProps
		}
	}
	for k, v := range raw {
		if k != "id" && k != "title" && k != "description" && k != "license" && k != "bbox" && k != "properties" && k != "assets" {
			EnsureExtrasNamespace(&mf.Extras, "stac")[k] = v
		}
	}

	var resources []Resource
	if assets, ok := raw["assets"].(map[string]interface{}); ok {
		for assetKey, val := range assets {
			am, okM := val.(map[string]interface{})
			if !okM {
				continue
			}
			resources = append(resources, Resource{
				Name:        assetKey,
				Path:        firstNonEmptyString(am["href"]),
				Format:      firstNonEmptyString(am["type"]),
				Description: firstNonEmptyString(am["title"], am["description"]),
			})
		}
	}

	return &DataProduct{
		ID:          firstNonEmptyString(id, Slugify(title)),
		Manifest:    mf,
		Description: desc,
		Resources:   resources,
	}, nil
}

// ToSTACJSON exports a DataProduct into a STAC Collection/Item JSON representation, rehydrating _extras.stac.
func (dp *DataProduct) ToSTACJSON() ([]byte, error) {
	out := map[string]interface{}{
		"stac_version": "1.0.0",
		"type":         "Feature",
		"id":           firstNonEmptyString(dp.ID, Slugify(dp.Manifest.Title)),
	}
	props := map[string]interface{}{
		"title": dp.Manifest.Title,
	}
	desc := firstNonEmptyString(dp.Description, dp.Manifest.Description)
	if desc != "" {
		props["description"] = desc
	}
	if dp.Manifest.License != "" {
		props["license"] = dp.Manifest.License
	}
	if dp.Manifest.Temporal != nil && dp.Manifest.Temporal.Start != "" {
		props["datetime"] = dp.Manifest.Temporal.Start
	} else {
		props["datetime"] = nil
	}
	if dp.Manifest.Spatial != nil && len(dp.Manifest.Spatial.BBox) >= 4 {
		out["bbox"] = dp.Manifest.Spatial.BBox
	}
	if stacNS, ok := dp.Manifest.Extras["stac"]; ok {
		for k, v := range stacNS {
			if k == "properties" {
				if pm, okP := v.(map[string]interface{}); okP {
					for pk, pv := range pm {
						props[pk] = pv
					}
				}
			} else {
				out[k] = v
			}
		}
	}
	otherExtras := make(map[string]map[string]interface{})
	for ns, kv := range dp.Manifest.Extras {
		if ns != "stac" && len(kv) > 0 {
			otherExtras[ns] = kv
		}
	}
	if len(otherExtras) > 0 {
		out["_extras"] = otherExtras
	}
	out["properties"] = props

	assets := make(map[string]interface{}, len(dp.Resources))
	for _, r := range dp.Resources {
		asset := map[string]interface{}{
			"href": r.Path,
		}
		if r.Format != "" {
			asset["type"] = r.Format
		}
		if r.Description != "" {
			asset["description"] = r.Description
		}
		assets[r.Name] = asset
	}
	out["assets"] = assets
	return json.MarshalIndent(out, "", "  ")
}

// FromSchemaOrgJSON parses a Schema.org Dataset JSON-LD document into a DataProduct, storing extras under _extras.schema_org.
func FromSchemaOrgJSON(data []byte) (*DataProduct, error) {
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid Schema.org JSON-LD: %w", err)
	}
	title := firstNonEmptyString(raw["name"], raw["headline"], raw["@id"])
	desc := firstNonEmptyString(raw["description"])
	license := firstNonEmptyString(raw["license"])
	mf := Manifest{
		Type:        "dcat:Dataset",
		Title:       title,
		Description: desc,
		Resource:    firstNonEmptyString(raw["@id"], raw["url"]),
		License:     license,
	}
	if kw, ok := raw["keywords"].([]interface{}); ok {
		for _, item := range kw {
			if s, okS := item.(string); okS {
				mf.Tags = append(mf.Tags, s)
			}
		}
	} else if kwStr, ok := raw["keywords"].(string); ok && kwStr != "" {
		for _, part := range strings.Split(kwStr, ",") {
			if t := strings.TrimSpace(part); t != "" {
				mf.Tags = append(mf.Tags, t)
			}
		}
	}
	known := map[string]bool{
		"@context": true, "@type": true, "@id": true, "url": true, "name": true,
		"description": true, "license": true, "keywords": true, "distribution": true, "_extras": true,
	}
	for k, v := range raw {
		if !known[k] {
			EnsureExtrasNamespace(&mf.Extras, "schema_org")[k] = v
		}
	}
	var resources []Resource
	if dists, ok := raw["distribution"].([]interface{}); ok {
		for idx, item := range dists {
			dm, okM := item.(map[string]interface{})
			if !okM {
				continue
			}
			resources = append(resources, Resource{
				Name:        firstNonEmptyString(dm["name"], fmt.Sprintf("dist_%d", idx)),
				Path:        firstNonEmptyString(dm["contentUrl"], dm["url"]),
				Format:      firstNonEmptyString(dm["encodingFormat"]),
				Description: firstNonEmptyString(dm["description"]),
			})
		}
	}
	return &DataProduct{
		ID:          Slugify(firstNonEmptyString(raw["@id"], title)),
		Manifest:    mf,
		Description: desc,
		Resources:   resources,
	}, nil
}

// ToSchemaOrgJSON exports a DataProduct as a Schema.org Dataset JSON-LD document.
func (dp *DataProduct) ToSchemaOrgJSON() ([]byte, error) {
	out := map[string]interface{}{
		"@context": "https://schema.org/",
		"@type":    "Dataset",
		"name":     dp.Manifest.Title,
	}
	if id := firstNonEmptyString(dp.Manifest.Resource, dp.ID); id != "" {
		out["@id"] = id
	}
	if desc := firstNonEmptyString(dp.Description, dp.Manifest.Description); desc != "" {
		out["description"] = desc
	}
	if dp.Manifest.License != "" {
		out["license"] = dp.Manifest.License
	}
	if len(dp.Manifest.Tags) > 0 {
		out["keywords"] = []string(dp.Manifest.Tags)
	}
	if ns, ok := dp.Manifest.Extras["schema_org"]; ok {
		for k, v := range ns {
			out[k] = v
		}
	}
	if len(dp.Resources) > 0 {
		dists := make([]map[string]interface{}, 0, len(dp.Resources))
		for _, r := range dp.Resources {
			d := map[string]interface{}{
				"@type":      "DataDownload",
				"name":       r.Name,
				"contentUrl": r.Path,
			}
			if r.Format != "" {
				d["encodingFormat"] = r.Format
			}
			dists = append(dists, d)
		}
		out["distribution"] = dists
	}
	return json.MarshalIndent(out, "", "  ")
}

// ParseOKFMarkdownToDataProduct parses an OKF/ODKF Markdown concept document (normalizing W3C YAML-LD keys
// and preserving _extras + inline unknown root keys) into a DataProduct.
func ParseOKFMarkdownToDataProduct(rawContent string, fallbackID string) (*DataProduct, error) {
	fmText, body, ok := SplitConceptDocument(rawContent)
	if !ok {
		return nil, fmt.Errorf("document lacks valid OKF YAML frontmatter delimiters '---'")
	}

	var rawMap map[string]interface{}
	if err := yaml.Unmarshal([]byte(fmText), &rawMap); err != nil {
		return nil, fmt.Errorf("YAML parse error: %w", err)
	}
	normMap := NormalizeW3CFrontmatterMap(rawMap)
	normYAML, err := yaml.Marshal(normMap)
	if err != nil {
		return nil, err
	}

	var mf Manifest
	if err := yaml.Unmarshal(normYAML, &mf); err != nil {
		return nil, fmt.Errorf("manifest decode error: %w", err)
	}
	if mf.Title == "" && fallbackID != "" {
		mf.Title = fallbackID
	}
	id := fallbackID
	if id == "" {
		id = Slugify(mf.Title)
	}

	var resources []Resource
	if resList, ok := normMap["resources"].([]interface{}); ok {
		resBytes, _ := yaml.Marshal(resList)
		_ = yaml.Unmarshal(resBytes, &resources)
		delete(mf.CustomFields, "resources")
	}

	desc := mf.Description
	trimmedBody := strings.TrimSpace(body)
	return &DataProduct{
		ID:          id,
		Manifest:    mf,
		Description: desc,
		Resources:   resources,
		RawContent:  trimmedBody,
	}, nil
}

// ToOKFMarkdown renders a DataProduct back into a canonical OKF v0.3 YAML-LD + Markdown document,
// preserving _extras, inline custom fields, and resources losslessly.
func (dp *DataProduct) ToOKFMarkdown() ([]byte, error) {
	mfCopy := dp.Manifest
	if mfCopy.Description == "" && dp.Description != "" {
		mfCopy.Description = dp.Description
	}
	if len(dp.Resources) > 0 {
		if mfCopy.CustomFields == nil {
			mfCopy.CustomFields = make(map[string]interface{})
		}
		mfCopy.CustomFields["resources"] = dp.Resources
	}

	fmBytes, err := yaml.Marshal(mfCopy)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(fmBytes)
	buf.WriteString("---\n")
	if strings.TrimSpace(dp.RawContent) != "" {
		buf.WriteByte('\n')
		buf.WriteString(dp.RawContent)
		buf.WriteByte('\n')
	} else {
		buf.WriteString("\n# ")
		buf.WriteString(firstNonEmptyString(dp.Manifest.Title, dp.ID))
		buf.WriteString("\n\n")
		if desc := firstNonEmptyString(dp.Description, dp.Manifest.Description); desc != "" {
			buf.WriteString(desc)
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes(), nil
}

// DetectManifestFormat infers the standard name ("okf", "dcat", "ckan", "datapackage", "stac", "schema-org")
// from raw bytes when --from is omitted or set to "auto".
func DetectManifestFormat(data []byte) string {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "---") {
		return "okf"
	}
	var raw map[string]interface{}
	if json.Unmarshal(data, &raw) == nil {
		if _, hasSTAC := raw["stac_version"]; hasSTAC {
			return "stac"
		}
		if _, isMapCtx := raw["@context"].(map[string]interface{}); isMapCtx {
			return "dcat"
		}
		if ctx, ok := raw["@context"].(string); ok {
			if strings.Contains(ctx, "schema.org") {
				return "schema-org"
			}
			return "dcat"
		}
		if t, ok := raw["@type"].(string); ok {
			if strings.EqualFold(t, "Dataset") {
				return "schema-org"
			}
			return "dcat"
		}
		if extrasList, hasExtrasArr := raw["extras"].([]interface{}); hasExtrasArr && len(extrasList) >= 0 {
			return "ckan-action"
		}
		if _, hasExtras := raw["extras"]; hasExtras {
			return "ckan"
		}
		if _, hasNotes := raw["notes"]; hasNotes {
			return "ckan"
		}
		if _, hasRes := raw["resources"]; hasRes {
			return "datapackage"
		}
	}
	return "okf"
}

// ImportDataProduct parses raw manifest bytes in sourceFormat ("auto", "okf", "dcat", "w3c-jsonld",
// "ckan", "ckan-action", "datapackage", "frictionless", "stac", "schema-org") into a canonical DataProduct.
func ImportDataProduct(input []byte, sourceFormat string, fallbackID string) (*DataProduct, error) {
	src := strings.ToLower(strings.TrimSpace(sourceFormat))
	if src == "" || src == "auto" {
		src = DetectManifestFormat(input)
	}
	switch src {
	case "okf", "okf-markdown", "md", "markdown":
		return ParseOKFMarkdownToDataProduct(string(input), fallbackID)
	case "dcat", "w3c", "w3c-jsonld", "jsonld":
		return FromDCATJSON(input)
	case "ckan", "ckan-action", "ckan-v3", "ckan-api":
		return FromCKANJSON(input)
	case "datapackage", "frictionless":
		return FromFrictionlessDataPackage(input)
	case "stac":
		return FromSTACJSON(input)
	case "schema-org", "schema.org", "schema":
		return FromSchemaOrgJSON(input)
	default:
		return nil, fmt.Errorf("unsupported source format '%s'", sourceFormat)
	}
}

// ExportDataProduct serializes a canonical DataProduct into targetFormat ("okf", "dcat", "w3c-jsonld",
// "ckan", "ckan-action", "datapackage", "frictionless", "stac", "schema-org").
func ExportDataProduct(dp *DataProduct, targetFormat string) ([]byte, error) {
	tgt := strings.ToLower(strings.TrimSpace(targetFormat))
	switch tgt {
	case "okf", "okf-markdown", "md", "markdown":
		return dp.ToOKFMarkdown()
	case "dcat", "w3c", "w3c-jsonld", "jsonld":
		return dp.ToDCATJSON()
	case "ckan":
		return dp.ToCKANDataPackageJSON()
	case "ckan-action", "ckan-v3", "ckan-api":
		return dp.ToCKANActionJSON()
	case "datapackage", "frictionless":
		return dp.ToFrictionlessDataPackageJSON()
	case "stac":
		return dp.ToSTACJSON()
	case "schema-org", "schema.org", "schema":
		return dp.ToSchemaOrgJSON()
	default:
		return nil, fmt.Errorf("unsupported target format '%s'", targetFormat)
	}
}

// TranslateManifestBytes performs bijective in-memory translation from sourceFormat to targetFormat
// via the canonical OKF W3C + _extras domain aggregate.
func TranslateManifestBytes(input []byte, sourceFormat string, targetFormat string, fallbackID string) ([]byte, error) {
	dp, err := ImportDataProduct(input, sourceFormat, fallbackID)
	if err != nil {
		return nil, err
	}
	return ExportDataProduct(dp, targetFormat)
}

func firstNonEmptyString(vals ...interface{}) string {
	for _, v := range vals {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}
