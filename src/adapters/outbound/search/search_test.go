package search

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/usecases"
)

func TestInMemSearchAdapter_KG_Corpus_Accents_Typos_Facets_And_Layers(t *testing.T) {
	ctx := context.Background()
	adapter := NewInMemSearchAdapter()
	uc := usecases.NewSearchKnowledgeUseCase(adapter)

	if err := uc.Health(ctx); err != nil {
		t.Fatalf("expected nil health error, got %v", err)
	}

	// L3 must fail closed without polluting index
	_, err := uc.IndexDocuments(ctx, []domain.SearchDocument{
		{ID: "secret-g2g", Title: "Registro Nominal L3", AccessLayer: "L3"},
	})
	if !errors.Is(err, domain.ErrL3IndexingProhibited) {
		t.Fatalf("expected ErrL3IndexingProhibited on L3 doc, got %v", err)
	}

	docs := []domain.SearchDocument{
		{
			ID:           "ley-164",
			DocKind:      "law",
			Title:        "Ley N.° 164 de Telecomunicaciones y Firma Digital",
			Content:      "Artículo 78 garantiza la validez jurídica de la firma digital y certificados de la Constitución.",
			Domain:       "Legal",
			Nature:       "document",
			AccessLayer:  "L0",
			Tags:         []string{"firmadigital", "telecomunicaciones", "adsib"},
			SKOSConcepts: []string{"skos:bo_ley164"},
			PublishedAt:  "2011-08-08",
		},
		{
			ID:           "news-2026-crl",
			DocKind:      "news",
			Title:        "Actualización de infraestructura firmadigital.bo por AGETIC",
			Content:      "Se publicaron las nuevas listas CRL cada 15 minutos bajo DS 5519.",
			Domain:       "Gobierno Digital",
			Nature:       "document",
			AccessLayer:  "L0",
			Tags:         []string{"agetic", "crl", "ocsp"},
			PublishedAt:  "2026-03-01",
		},
		{
			ID:           "kg-dataset-censo",
			DocKind:      "dataset",
			Title:        "Censo Nacional de Población y Vivienda",
			Content:      "Indicadores municipales y cobertura territorial del Estado Plurinacional.",
			Domain:       "Demografía",
			Nature:       "tabular",
			AccessLayer:  "L0",
			Tags:         []string{"censo", "ine"},
			SKOSConcepts: []string{"skos:municipio"},
		},
		{
			ID:          "l2-restricted-audit",
			DocKind:     "document",
			Title:       "Informe Reservado L2 sobre Constitución y Telecomunicaciones",
			Content:     "Acceso restringido a analistas LoA-2.",
			Domain:      "Legal",
			AccessLayer: "L2",
		},
	}

	n, err := uc.IndexDocuments(ctx, docs)
	if err != nil || n != 4 {
		t.Fatalf("IndexDocuments failed: n=%d err=%v", n, err)
	}

	// 1. Accent-insensitive search + default L0-only visibility (L2 hidden)
	res, err := uc.Search(ctx, domain.SearchQuery{
		Query:   "constitucion",
		FacetBy: []string{"doc_kind", "domain"},
	})
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if res.Total != 1 || res.Hits[0].Document.ID != "ley-164" {
		t.Fatalf("expected only ley-164 at default L0, got total=%d hits=%+v", res.Total, res.Hits)
	}
	if res.Facets["doc_kind"]["law"] != 1 {
		t.Fatalf("expected facet doc_kind[law]=1, got %+v", res.Facets)
	}

	// 2. Typo tolerance (firmadigitl -> firmadigital)
	typoRes, err := uc.Search(ctx, domain.SearchQuery{
		Query: "firmadigitl",
	})
	if err != nil {
		t.Fatalf("Search typo failed: %v", err)
	}
	if typoRes.Total < 1 {
		t.Fatalf("expected typo-tolerant match for 'firmadigitl', got 0 hits")
	}

	// 3. Explicit L2 permission reveals L2 doc + facets across L0+L2
	l2Res, err := uc.Search(ctx, domain.SearchQuery{
		Query:         "constitucion",
		AllowedLayers: []string{"L0", "L2"},
		FacetBy:       []string{"access_layer"},
	})
	if err != nil {
		t.Fatalf("Search L2 failed: %v", err)
	}
	if l2Res.Total != 2 || l2Res.Facets["access_layer"]["L2"] != 1 {
		t.Fatalf("expected 2 results across L0+L2, got total=%d facets=%+v", l2Res.Total, l2Res.Facets)
	}

	// 4. Delete
	if err := uc.Delete(ctx, []string{"news-2026-crl"}); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	allRes, _ := uc.Search(ctx, domain.SearchQuery{Query: "*"})
	if allRes.Total != 2 {
		t.Fatalf("expected 2 L0 docs after delete, got %d", allRes.Total)
	}
}

func TestSearchBundleExtraction_SkipsL3(t *testing.T) {
	tmp := t.TempDir()
	l0Doc := "---\ntype: law\ntitle: Decreto Supremo 5519\ntags: [agetic, firmadigital]\n---\nReglamento de certificación digital."
	l3Doc := "---\ntype: dataset\ntitle: Padrón Nominal L3\naccess_layer: L3\n---\nDatos personales."
	if err := os.WriteFile(filepath.Join(tmp, "ds5519.md"), []byte(l0Doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "padron.md"), []byte(l3Doc), 0o600); err != nil {
		t.Fatal(err)
	}

	uc := usecases.NewSearchKnowledgeUseCase(NewInMemSearchAdapter())
	count, err := uc.IndexBundle(context.Background(), tmp)
	if err != nil || count != 1 {
		t.Fatalf("expected 1 indexed bundle doc (L3 skipped), got count=%d err=%v", count, err)
	}
}

func TestTypesenseSearchAdapter_RESTContract(t *testing.T) {
	var seenAPIKey string
	var seenImportBody string
	var seenFilterBy string
	var seenDeletePath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAPIKey = r.Header.Get("X-TYPESENSE-API-KEY")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/collections":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"okf_knowledge"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/documents/import"):
			b, _ := io.ReadAll(r.Body)
			seenImportBody = string(b)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"success":true}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/documents/search"):
			seenFilterBy = r.URL.Query().Get("filter_by")
			w.Header().Set("Content-Type", "application/json")
			resp := map[string]interface{}{
				"found":          1,
				"search_time_ms": 3,
				"hits": []map[string]interface{}{
					{
						"document": map[string]interface{}{
							"id":           "ley-164",
							"doc_kind":     "law",
							"title":        "Ley N.° 164",
							"content":      "Firma digital en Bolivia",
							"access_layer": "L0",
						},
						"text_match": 99.5,
						"highlight": map[string]interface{}{
							"title": map[string]string{"snippet": "<mark>Ley</mark> N.° 164"},
						},
					},
				},
				"facet_counts": []map[string]interface{}{
					{
						"field_name": "doc_kind",
						"counts": []map[string]interface{}{
							{"value": "law", "count": 1},
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/documents/"):
			seenDeletePath = r.URL.Path
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"ley-164"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ts, err := NewTypesenseSearchAdapter(TypesenseConfig{
		BaseURL: srv.URL,
		APIKey:  "test-ts-key",
	})
	if err != nil {
		t.Fatalf("NewTypesenseSearchAdapter: %v", err)
	}

	ctx := context.Background()
	if err := ts.Health(ctx); err != nil {
		t.Fatalf("Health: %v", err)
	}
	if seenAPIKey != "test-ts-key" {
		t.Fatalf("expected X-TYPESENSE-API-KEY header, got %q", seenAPIKey)
	}

	// L3 document MUST be rejected before sending HTTP request
	_, err = ts.Index(ctx, []domain.SearchDocument{{ID: "l3-block", Title: "Secret", AccessLayer: "L3"}})
	if !errors.Is(err, domain.ErrL3IndexingProhibited) {
		t.Fatalf("expected ErrL3IndexingProhibited, got %v", err)
	}
	if seenImportBody != "" {
		t.Fatalf("expected no HTTP call when L3 rejected")
	}

	if err := ts.EnsureCollection(ctx); err != nil {
		t.Fatalf("EnsureCollection: %v", err)
	}

	n, err := ts.Index(ctx, []domain.SearchDocument{
		{ID: "ley-164", DocKind: "law", Title: "Ley N.° 164", Content: "Firma digital"},
	})
	if err != nil || n != 1 || !strings.Contains(seenImportBody, `"id":"ley-164"`) {
		t.Fatalf("Index failed: n=%d err=%v body=%s", n, err, seenImportBody)
	}

	res, err := ts.Search(ctx, domain.SearchQuery{
		Query:    "ley 164",
		DocKinds: []string{"law"},
		FacetBy:  []string{"doc_kind"},
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if !strings.Contains(seenFilterBy, "access_layer:=[L0]") || !strings.Contains(seenFilterBy, "doc_kind:=[law]") {
		t.Fatalf("unexpected filter_by: %s", seenFilterBy)
	}
	if res.Engine != "typesense" || res.Total != 1 || res.Hits[0].Document.ID != "ley-164" || res.Facets["doc_kind"]["law"] != 1 {
		t.Fatalf("unexpected mapped SearchResult: %+v", res)
	}

	if err := ts.Delete(ctx, []string{"ley-164"}); err != nil || !strings.HasSuffix(seenDeletePath, "/documents/ley-164") {
		t.Fatalf("Delete failed: err=%v path=%s", err, seenDeletePath)
	}
}
