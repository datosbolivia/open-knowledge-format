package domain

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBijectiveTranslation_CKAN_OKF_DCAT_RoundTrip(t *testing.T) {
	ckanInput := `{
		"name": "censo-2024",
		"title": "Censo de Población 2024",
		"description": "Resultados oficiales INE",
		"license_id": "CC-BY-4.0",
		"private": false,
		"organization_id": "ine-bolivia",
		"maintainer_email": "datos@ine.gob.bo",
		"keywords": ["demografia", "censo"],
		"resources": [
			{"name": "poblacion", "url": "https://ine.gob.bo/pob.parquet", "format": "PARQUET", "bytes": 4096}
		]
	}`

	okfMD, err := TranslateManifestBytes([]byte(ckanInput), "ckan", "okf", "censo-2024")
	if err != nil {
		t.Fatalf("ckan -> okf failed: %v", err)
	}
	if !strings.Contains(string(okfMD), "_extras:") || !strings.Contains(string(okfMD), "organization_id: ine-bolivia") {
		t.Fatalf("expected _extras.ckan preserved in OKF markdown, got:\n%s", string(okfMD))
	}

	// Cross-translate OKF -> W3C DCAT v3 JSON-LD -> OKF -> CKAN
	dcatJSON, err := TranslateManifestBytes(okfMD, "okf", "dcat", "censo-2024")
	if err != nil {
		t.Fatalf("okf -> dcat failed: %v", err)
	}
	if !strings.Contains(string(dcatJSON), `"@type": "dcat:Dataset"`) || !strings.Contains(string(dcatJSON), `"organization_id": "ine-bolivia"`) {
		t.Fatalf("expected DCAT v3 JSON-LD with preserved _extras, got:\n%s", string(dcatJSON))
	}

	ckanRoundTrip, err := TranslateManifestBytes(dcatJSON, "dcat", "ckan", "censo-2024")
	if err != nil {
		t.Fatalf("dcat -> ckan roundtrip failed: %v", err)
	}
	var outMap map[string]interface{}
	if err := json.Unmarshal(ckanRoundTrip, &outMap); err != nil {
		t.Fatalf("invalid roundtrip JSON: %v", err)
	}
	if outMap["organization_id"] != "ine-bolivia" || outMap["maintainer_email"] != "datos@ine.gob.bo" {
		t.Fatalf("lost CKAN _extras fields during CKAN -> OKF -> DCAT -> CKAN round-trip: %v", outMap)
	}
}

func TestBijectiveTranslation_CKANActionAPIv3_RoundTrip(t *testing.T) {
	ckanActionInput := `{
		"name": "pge-ejecucion-2026",
		"title": "Ejecución Presupuestaria PGE 2026",
		"notes": "Ejecución mensual por entidad y objeto del gasto",
		"license_id": "CC-BY-4.0",
		"private": true,
		"organization_id": "mefp-dgp",
		"tags": [{"name": "presupuesto"}, {"name": "mefp"}],
		"resources": [
			{"name": "ejecucion", "url": "https://datos.economiayfinanzas.gob.bo/pge.parquet", "format": "PARQUET", "size": 1024}
		],
		"extras": [
			{"key": "okf:policy", "value": "zero_microdata"},
			{"key": "unidad_ejecutora", "value": "MEFP"}
		]
	}`

	okfMD, err := TranslateManifestBytes([]byte(ckanActionInput), "ckan-action", "okf", "pge-ejecucion-2026")
	if err != nil {
		t.Fatalf("ckan-action -> okf failed: %v", err)
	}
	if !strings.Contains(string(okfMD), "zero_microdata") || !strings.Contains(string(okfMD), "unidad_ejecutora: MEFP") {
		t.Fatalf("expected okf:policy and CKAN extra preserved in OKF markdown:\n%s", string(okfMD))
	}

	dcatJSON, err := TranslateManifestBytes(okfMD, "okf", "dcat", "pge-ejecucion-2026")
	if err != nil {
		t.Fatalf("okf -> dcat failed: %v", err)
	}
	if strings.Contains(string(dcatJSON), "dcat.jsonld") {
		t.Fatalf("DCAT output must not reference dead external dcat.jsonld URL:\n%s", string(dcatJSON))
	}
	var dcatMap map[string]interface{}
	if err := json.Unmarshal(dcatJSON, &dcatMap); err != nil {
		t.Fatalf("invalid DCAT JSON: %v", err)
	}
	if _, isMap := dcatMap["@context"].(map[string]interface{}); !isMap {
		t.Fatalf("expected self-contained inline @context map, got: %T", dcatMap["@context"])
	}

	ckanRoundTrip, err := TranslateManifestBytes(dcatJSON, "dcat", "ckan-action", "pge-ejecucion-2026")
	if err != nil {
		t.Fatalf("dcat -> ckan-action roundtrip failed: %v", err)
	}
	var outMap map[string]interface{}
	if err := json.Unmarshal(ckanRoundTrip, &outMap); err != nil {
		t.Fatalf("invalid roundtrip CKAN Action JSON: %v", err)
	}
	if outMap["organization_id"] != "mefp-dgp" || outMap["private"] != true || outMap["license_id"] != "CC-BY-4.0" {
		t.Fatalf("lost root CKAN Action fields during roundtrip: %v", outMap)
	}
	extrasList, ok := outMap["extras"].([]interface{})
	if !ok {
		t.Fatalf("expected CKAN Action extras array of {key,value}, got %T", outMap["extras"])
	}
	found := map[string]string{}
	for _, item := range extrasList {
		m, _ := item.(map[string]interface{})
		if k, okK := m["key"].(string); okK {
			vStr, okV := m["value"].(string)
			if !okV {
				t.Fatalf("CKAN Action extra '%s' value must be string, got %T", k, m["value"])
			}
			found[k] = vStr
		}
	}
	if found["okf:policy"] != "zero_microdata" || found["unidad_ejecutora"] != "MEFP" {
		t.Fatalf("expected okf:policy=zero_microdata and unidad_ejecutora=MEFP in extras[], got %v", found)
	}
}

func TestBijectiveTranslation_STAC_And_W3CCURIEFrontmatter(t *testing.T) {
	stacInput := `{
		"stac_version": "1.0.0",
		"type": "Feature",
		"id": "sentinel2-lapaz",
		"bbox": [-68.2, -16.6, -68.0, -16.4],
		"properties": {
			"title": "Sentinel-2 La Paz",
			"datetime": "2026-05-01T12:00:00Z",
			"eo:cloud_cover": 8.5,
			"proj:epsg": 32719
		},
		"assets": {
			"visual": {"href": "https://geo.gob.bo/s2.tif", "type": "image/tiff"}
		}
	}`

	dp, err := ImportDataProduct([]byte(stacInput), "stac", "")
	if err != nil {
		t.Fatalf("stac import failed: %v", err)
	}
	if dp.Manifest.Nature != "geospatial" {
		t.Fatalf("expected nature=geospatial, got %s", dp.Manifest.Nature)
	}
	stacOut, err := ExportDataProduct(dp, "stac")
	if err != nil {
		t.Fatalf("stac export failed: %v", err)
	}
	if !strings.Contains(string(stacOut), `"eo:cloud_cover": 8.5`) || !strings.Contains(string(stacOut), `"proj:epsg": 32719`) {
		t.Fatalf("expected STAC extension properties preserved, got:\n%s", string(stacOut))
	}

	w3cMD := "---\n\"@type\": dcat:Dataset\ndcterms:title: Catálogo Hidrológico\nprov:wasDerivedFrom:\n  - https://senamhi.gob.bo/raw.csv\ncustom_producer_key: preserved_value\n---\n\n# Hidrología\n"
	dpMD, err := ParseOKFMarkdownToDataProduct(w3cMD, "hidro")
	if err != nil {
		t.Fatalf("W3C CURIE markdown parse failed: %v", err)
	}
	if dpMD.Manifest.Title != "Catálogo Hidrológico" || dpMD.Manifest.CustomFields["custom_producer_key"] != "preserved_value" {
		t.Fatalf("expected W3C CURIE normalization and inline custom field preservation, got %+v", dpMD.Manifest)
	}
}

func TestODRL22_And_ActionGovernance(t *testing.T) {
	odrlJSON := `{
		"@context": "http://www.w3.org/ns/odrl.jsonld",
		"@type": "Set",
		"uid": "urn:okf:policy:censo",
		"prohibition": [
			{"action": {"@id": "odrl:read"}, "assignee": "public"},
			{"action": "odrl:read", "target": ["ci", "telefono"], "assignee": "public"}
		],
		"permission": {
			"action": "odrl:aggregate",
			"assignee": "public",
			"constraint": {
				"leftOperand": "dpv:KAnonymity",
				"operator": "odrl:gteq",
				"rightOperand": 10
			}
		}
	}`

	gp, err := ParseODRLToGranularPolicy([]byte(odrlJSON))
	if err != nil {
		t.Fatalf("ParseODRLToGranularPolicy failed: %v", err)
	}
	prof := ComputeEffectivePolicy(gp, UserIdentity{Role: "public", TrustTier: "unverified"})
	if !prof.AggregateOnly || prof.MinGroupSize != 10 {
		t.Fatalf("expected AggregateOnly=true and MinGroupSize=10, got %+v", prof)
	}

	// Raw read blocked fail-closed
	readDec := EvaluateActionAccess(prof, ODRLActionRead, nil)
	if readDec.Allowed {
		t.Fatalf("expected odrl:read to be denied on zero_microdata")
	}

	// Parameterized aggregate contract allowed when not touching restricted columns
	aggDec := EvaluateActionAccess(prof, ODRLActionAggregate, []string{"departamento"})
	if !aggDec.Allowed {
		t.Fatalf("expected odrl:aggregate on safe column to be allowed, got: %s", aggDec.Reason)
	}

	// Aggregate referencing prohibited PII column rejected
	piiDec := EvaluateActionAccess(prof, ODRLActionAggregate, []string{"ci"})
	if piiDec.Allowed {
		t.Fatalf("expected odrl:aggregate touching prohibited column 'ci' to be denied")
	}

	// SQL string-literal spoofing and HAVING OR tautology blocked
	spoofSQL := "SELECT * FROM t WHERE note = 'COUNT(*) GROUP BY x HAVING COUNT(*) >= 10'"
	if EvaluateQueryWithProfile(prof, spoofSQL).Allowed {
		t.Fatalf("expected SQL string-literal spoof to be rejected")
	}
	orBypassSQL := "SELECT depto, COUNT(*) FROM t GROUP BY depto HAVING COUNT(*) >= 10 OR 1=1"
	if EvaluateQueryWithProfile(prof, orBypassSQL).Allowed {
		t.Fatalf("expected disjunctive HAVING OR 1=1 tautology to be rejected")
	}
}

func TestConceptJCSSignature_DIDKey_And_OrthogonalAuthenticity(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen failed: %v", err)
	}
	didKey, err := EncodeDIDKeyEd25519(pub)
	if err != nil {
		t.Fatalf("EncodeDIDKeyEd25519 failed: %v", err)
	}

	unsignedDoc := "---\ntype: Metric\ntitle: Ingresos <Netos> & Brutos\ngenerated:\n  by: human:alice\n  at: 2026-06-20T22:53:05Z\n---\n\n# Definición\n\nCuerpo con regla horizontal:\n\n---\n\nTexto final.\n"
	digest, jcsPayload, err := ComputeConceptSigningDigest(unsignedDoc)
	if err != nil {
		t.Fatalf("ComputeConceptSigningDigest failed: %v", err)
	}
	if strings.Contains(string(jcsPayload), `\u003c`) {
		t.Fatalf("JCS must not HTML-escape '<' or '&', got: %s", string(jcsPayload))
	}

	sigB64 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, digest[:]))
	signedDoc := "---\ntype: Metric\ntitle: Ingresos <Netos> & Brutos\ngenerated:\n  by: human:alice\n  at: 2026-06-20T22:53:05Z\nsignatures:\n  - signer: human:alice\n    key_id: " + didKey + "\n    algorithm: eddsa-jcs-2022\n    signature: " + sigB64 + "\n---\n\n# Definición\n\nCuerpo con regla horizontal:\n\n---\n\nTexto final.\n"

	rep := ValidateConceptContent(signedDoc, "")
	if !rep.Valid {
		t.Fatalf("expected valid signed concept, got issues: %+v", rep.Issues)
	}

	sigs := []Signature{{Signer: "human:alice", KeyID: didKey, Algorithm: "eddsa-jcs-2022", Signature: sigB64}}
	statusSelf, errs := EvaluateAuthenticityStatus(signedDoc, sigs, nil)
	if len(errs) != 0 || statusSelf != AuthSelfSigned {
		t.Fatalf("expected self-signed status, got %s (%v)", statusSelf, errs)
	}
	statusTrusted, errs := EvaluateAuthenticityStatus(signedDoc, sigs, []string{didKey})
	if len(errs) != 0 || statusTrusted != AuthTrustedSigner {
		t.Fatalf("expected trusted-signer status, got %s (%v)", statusTrusted, errs)
	}

	tamperedDoc := strings.Replace(signedDoc, "Texto final.", "Texto adulterado.", 1)
	if ValidateConceptContent(tamperedDoc, "").Valid {
		t.Fatalf("expected tampered document to fail signature verification")
	}
}

func TestExtractZIPMember_ZipSlipAndLimit(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("sub/data.csv")
	_, _ = w.Write([]byte("a,b\n1,2\n"))
	_ = zw.Close()
	zipBytes := buf.Bytes()

	for _, badFrag := range []string{"/sub/data.csv", "../evil.csv", `..\..\evil.csv`, "sub/../../evil.csv"} {
		if _, _, err := ExtractZIPMember(zipBytes, badFrag, 1024); !errors.Is(err, ErrZipSlipViolation) {
			t.Fatalf("expected ErrZipSlipViolation for fragment %q, got %v", badFrag, err)
		}
	}
	if _, _, err := ExtractZIPMember(zipBytes, "sub/data.csv", 4); !errors.Is(err, ErrZipMemberTooLarge) {
		t.Fatalf("expected ErrZipMemberTooLarge on 4-byte cap, got %v", err)
	}
	data, ext, err := ExtractZIPMember(zipBytes, "sub/data.csv", 1024)
	if err != nil || ext != "csv" || string(data) != "a,b\n1,2\n" {
		t.Fatalf("unexpected valid extraction result: ext=%s err=%v data=%q", ext, err, string(data))
	}
}

func TestNormalizeSQLCanonical_And_BilingualLLMSTxt(t *testing.T) {
	rawSQL := "select/*inline*/ `acme.sales.orders`.total_usd, status FROM \"Sales\" -- trailing comment\n WHERE status = 'delivered' ; "
	gotSQL := NormalizeSQLCanonical(rawSQL)
	wantSQL := "SELECT `acme.sales.orders`.TOTAL_USD, STATUS FROM \"Sales\" WHERE STATUS = 'delivered'"
	if gotSQL != wantSQL {
		t.Fatalf("NormalizeSQLCanonical mismatch:\ngot:  %s\nwant: %s", gotSQL, wantSQL)
	}

	llmsEN := "# Global Open Knowledge\n> Federated English Catalog\n- [Census 2024](/censo/index.md): Population figures. (Domain: Demography. Resources: households, persons)\n"
	cat, err := ParseLLMSTxtCatalog([]byte(llmsEN), "https://example.org/llms.txt")
	if err != nil || len(cat.Entries) != 1 {
		t.Fatalf("ParseLLMSTxtCatalog failed: err=%v entries=%d", err, len(cat.Entries))
	}
	if cat.Entries[0].Domain != "Demography" || len(cat.Entries[0].Resources) != 2 {
		t.Fatalf("expected English Domain & Resources parsed, got %+v", cat.Entries[0])
	}
}

func TestValidator_OE6_OE7_And_READMEExemption(t *testing.T) {
	badSchemeDoc := "---\ntype: dataset\ntitle: Bad\nskos:\n  - https://wikidata.org/entity/Q1\ncontracts:\n  - type: datapackage\n    ref: file:///etc/passwd\n---\n# Bad\n"
	rep := ValidateConceptContent(badSchemeDoc, "")
	if rep.Valid {
		t.Fatalf("expected file:/// scheme in contract ref to fail OE6")
	}

	tmpDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmpDir, "README.md"), []byte("# Package README without frontmatter\n"), 0644)
	_ = os.WriteFile(filepath.Join(tmpDir, "metric.md"), []byte("---\ntype: Metric\ntitle: Valid\n---\n# Valid\n"), 0644)
	bRep, err := ValidateBundle(tmpDir)
	if err != nil || !bRep.Valid {
		t.Fatalf("expected bundle with README.md to validate cleanly, err=%v issues=%+v", err, bRep.Issues)
	}
}

func TestEmbeddedContextV04_MatchesCanonicalNSFile(t *testing.T) {
	nsBytes, err := os.ReadFile(filepath.Join("..", "..", "ns", "v0.4.jsonld"))
	if err != nil {
		t.Fatalf("read ns/v0.4.jsonld: %v", err)
	}
	if !bytes.Equal(EmbeddedContextV04, nsBytes) {
		t.Fatalf("EmbeddedContextV04 diverged from ns/v0.4.jsonld")
	}
	var parsed map[string]interface{}
	if err := json.Unmarshal(EmbeddedContextV04, &parsed); err != nil {
		t.Fatalf("EmbeddedContextV04 invalid JSON: %v", err)
	}
	ctxMap, ok := parsed["@context"].(map[string]interface{})
	if !ok || ctxMap["@vocab"] != "urn:okf:ns:v0.4#" {
		t.Fatalf("unexpected EmbeddedContextV04 @vocab: %+v", parsed["@context"])
	}
}
