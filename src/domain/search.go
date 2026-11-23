package domain

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrL3IndexingProhibited enforces RFC-0002 §6 fail-closed isolation: L3 clean-room
// data must never be copied into a shared search index.
var ErrL3IndexingProhibited = errors.New("L3_INDEXING_PROHIBITED")

// SearchDocument is the canonical OKF document indexed into any SearchPort engine
// (Typesense, SQLite FTS5, InMem), unifying Knowledge Graph nodes and textual corpora
// such as laws, decrees, news, and policy records.
type SearchDocument struct {
	ID           string                 `json:"id"`
	DocKind      string                 `json:"doc_kind"` // kg_node, dataset, resource, concept, document, law, news, service, cli_tool
	Title        string                 `json:"title"`
	Content      string                 `json:"content"`
	URI          string                 `json:"uri,omitempty"`
	Domain       string                 `json:"domain,omitempty"`
	Nature       string                 `json:"nature,omitempty"`
	AccessLayer  string                 `json:"access_layer"` // L0, L1, L2 (L3 forbidden fail-closed)
	Tags         []string               `json:"tags,omitempty"`
	SKOSConcepts []string               `json:"skos_concepts,omitempty"`
	References   []string               `json:"references,omitempty"`
	PublishedAt  string                 `json:"published_at,omitempty"`
	Metadata     map[string]interface{} `json:"metadata,omitempty"`
}

// SearchQuery defines a typed query against SearchPort with fail-closed layer scoping.
type SearchQuery struct {
	Query         string   `json:"query"`
	QueryBy       []string `json:"query_by,omitempty"`
	DocKinds      []string `json:"doc_kinds,omitempty"`
	Domains       []string `json:"domains,omitempty"`
	Natures       []string `json:"natures,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	AllowedLayers []string `json:"allowed_layers,omitempty"` // defaults to ["L0"] when empty
	FacetBy       []string `json:"facet_by,omitempty"`
	Limit         int      `json:"limit,omitempty"`  // default 20, max 200
	Offset        int      `json:"offset,omitempty"` // default 0
	TypoTolerance *bool    `json:"typo_tolerance,omitempty"`
}

// SearchHit pairs a matched SearchDocument with relevance score and field snippets.
type SearchHit struct {
	Document   SearchDocument    `json:"document"`
	Score      float64           `json:"score"`
	Highlights map[string]string `json:"highlights,omitempty"`
}

// SearchResult captures the full output from a SearchPort backend.
type SearchResult struct {
	Query  string                    `json:"query"`
	Engine string                    `json:"engine"`
	Total  int                       `json:"total"`
	Hits   []SearchHit               `json:"hits"`
	Facets map[string]map[string]int `json:"facets,omitempty"`
	TookMs int64                     `json:"took_ms"`
}

// NormalizeSearchText lowercases text and folds common Spanish/Latin diacritics
// (áéíóúüñç -> aeiouunc) using pure Go stdlib.
func NormalizeSearchText(s string) string {
	lower := strings.ToLower(strings.TrimSpace(s))
	if lower == "" {
		return ""
	}
	return searchDiacriticsReplacer.Replace(lower)
}

// EditDistanceLevenshtein computes the Levenshtein edit distance between two ASCII/rune strings.
func EditDistanceLevenshtein(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := 0; j <= len(rb); j++ {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}

// ValidateSearchDocument normalizes defaults and enforces RFC-0002 L3 indexing prohibition.
func ValidateSearchDocument(doc *SearchDocument) error {
	if doc == nil {
		return errors.New("search document cannot be nil")
	}
	doc.ID = strings.TrimSpace(doc.ID)
	if doc.ID == "" {
		return errors.New("search document id cannot be empty")
	}
	if strings.TrimSpace(doc.DocKind) == "" {
		doc.DocKind = "document"
	} else {
		doc.DocKind = strings.ToLower(strings.TrimSpace(doc.DocKind))
	}
	layerRaw := strings.ToUpper(strings.TrimSpace(doc.AccessLayer))
	if layerRaw == "" {
		layerRaw = string(LayerL0OpenStatic)
	}
	parsedLayer, err := ParseAccessLayer(layerRaw)
	if err != nil {
		return err
	}
	if parsedLayer == LayerL3CleanRoomG2G {
		return fmt.Errorf("%w: document '%s' declares access_layer=L3 and cannot be indexed into shared search engines", ErrL3IndexingProhibited, doc.ID)
	}
	doc.AccessLayer = string(parsedLayer)
	return nil
}

// NormalizeSearchQuery applies safe fail-closed defaults to a SearchQuery.
func NormalizeSearchQuery(q SearchQuery) SearchQuery {
	if len(q.AllowedLayers) == 0 {
		q.AllowedLayers = []string{string(LayerL0OpenStatic)}
	} else {
		clean := make([]string, 0, len(q.AllowedLayers))
		for _, l := range q.AllowedLayers {
			up := strings.ToUpper(strings.TrimSpace(l))
			if up != "" && up != string(LayerL3CleanRoomG2G) {
				clean = append(clean, up)
			}
		}
		if len(clean) == 0 {
			clean = []string{string(LayerL0OpenStatic)}
		}
		q.AllowedLayers = clean
	}
	if len(q.QueryBy) == 0 {
		q.QueryBy = []string{"title", "content", "tags", "skos_concepts", "domain"}
	}
	if q.Limit <= 0 {
		q.Limit = 20
	} else if q.Limit > 200 {
		q.Limit = 200
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.TypoTolerance == nil {
		t := true
		q.TypoTolerance = &t
	}
	return q
}

func inferDocKindFromManifest(m Manifest) string {
	t := strings.ToLower(strings.TrimSpace(m.Type))
	n := strings.ToLower(strings.TrimSpace(m.Nature))
	switch {
	case strings.Contains(t, "service") || n == "service_api":
		return "service"
	case strings.Contains(t, "concept"):
		return "concept"
	case t == "law" || t == "regulation" || t == "decree" || t == "legislation":
		return "law"
	case t == "news" || t == "article":
		return "news"
	case t == "dataset" || strings.Contains(t, "dataset") || n == "tabular":
		return "dataset"
	case len(m.Contracts) > 0:
		for _, c := range m.Contracts {
			ct := strings.ToLower(strings.TrimSpace(c.Type))
			if ct == "okf-cli" || ct == "owl-cli" || ct == "cli_tool" {
				return "cli_tool"
			}
		}
	}
	if n == "document" {
		return "document"
	}
	if t != "" {
		return t
	}
	return "document"
}

func extractDomainAndLayer(m Manifest) (domainName string, accessLayer string, publishedAt string) {
	accessLayer = string(LayerL0OpenStatic)
	if strings.TrimSpace(m.AccessLayer) != "" {
		accessLayer = strings.ToUpper(strings.TrimSpace(m.AccessLayer))
	}
	if m.CustomFields != nil {
		if d, ok := m.CustomFields["domain"].(string); ok {
			domainName = strings.TrimSpace(d)
		}
		if accessLayer == string(LayerL0OpenStatic) {
			if al, ok := m.CustomFields["access_layer"].(string); ok && strings.TrimSpace(al) != "" {
				accessLayer = strings.ToUpper(strings.TrimSpace(al))
			}
		}
		if pa, ok := m.CustomFields["published_at"].(string); ok {
			publishedAt = strings.TrimSpace(pa)
		} else if dt, ok := m.CustomFields["date"].(string); ok {
			publishedAt = strings.TrimSpace(dt)
		}
	}
	if publishedAt == "" && m.Temporal != nil && m.Temporal.Start != "" {
		publishedAt = m.Temporal.Start
	}
	if publishedAt == "" && m.Generated != nil && m.Generated.At != "" {
		publishedAt = m.Generated.At
	}
	return domainName, accessLayer, publishedAt
}

// BuildSearchDocumentsFromBundle walks an OKF bundle directory and extracts indexable
// SearchDocuments (skipping L3 documents safely so bundles with mixed layers still index non-L3 nodes).
func BuildSearchDocumentsFromBundle(bundleDir string) ([]SearchDocument, error) {
	absRoot, err := filepath.Abs(strings.TrimSpace(bundleDir))
	if err != nil {
		return nil, err
	}
	var docs []SearchDocument
	walkErr := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && path != absRoot {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.ToLower(filepath.Ext(d.Name())) != ".md" {
			return nil
		}
		rel, rErr := filepath.Rel(absRoot, path)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if IsSystemBundleMarkdown(filepath.Base(relSlash)) && relSlash != "index.md" {
			return nil
		}
		rawBytes, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		dp, pErr := ParseOKFMarkdownToDataProduct(string(rawBytes), relSlash)
		if pErr != nil || dp == nil {
			return nil
		}
		domainName, accessLayer, publishedAt := extractDomainAndLayer(dp.Manifest)
		if strings.EqualFold(accessLayer, string(LayerL3CleanRoomG2G)) {
			// Fail-closed protection: never add L3 nodes into shared search index
			return nil
		}
		skos := append([]string(nil), dp.Manifest.SKOS...)
		skos = append(skos, dp.Manifest.ExactMatch...)
		var refs []string
		for _, src := range dp.Manifest.Sources {
			if s, ok := src.(string); ok && strings.TrimSpace(s) != "" {
				refs = append(refs, strings.TrimSpace(s))
			} else if sm, ok := src.(map[string]interface{}); ok {
				if u, okU := sm["uri"].(string); okU && u != "" {
					refs = append(refs, u)
				}
			}
		}
		uri := dp.Manifest.Resource
		if uri == "" {
			uri = relSlash
		}
		content := strings.TrimSpace(dp.Manifest.Description + "\n" + dp.Description)
		doc := SearchDocument{
			ID:           dp.ID,
			DocKind:      inferDocKindFromManifest(dp.Manifest),
			Title:        dp.Manifest.Title,
			Content:      content,
			URI:          uri,
			Domain:       domainName,
			Nature:       dp.Manifest.Nature,
			AccessLayer:  accessLayer,
			Tags:         append([]string(nil), dp.Manifest.Tags...),
			SKOSConcepts: skos,
			References:   refs,
			PublishedAt:  publishedAt,
		}
		if err := ValidateSearchDocument(&doc); err == nil {
			docs = append(docs, doc)
		}
		return nil
	})
	return docs, walkErr
}

// BuildSearchDocumentsFromCatalog converts a Catalog's entries into SearchDocuments.
func BuildSearchDocumentsFromCatalog(cat *Catalog) []SearchDocument {
	if cat == nil {
		return nil
	}
	docs := make([]SearchDocument, 0, len(cat.Entries))
	for _, entry := range cat.Entries {
		id := strings.TrimSpace(entry.URI)
		if id == "" {
			id = strings.TrimSpace(entry.ResolvedURL)
		}
		if id == "" {
			id = NormalizeSearchText(entry.Title)
		}
		doc := SearchDocument{
			ID:          id,
			DocKind:     "dataset",
			Title:       entry.Title,
			Content:     entry.Description,
			URI:         entry.ResolvedURL,
			Domain:      entry.Domain,
			AccessLayer: string(LayerL0OpenStatic),
			Tags:        append([]string(nil), entry.Resources...),
		}
		if err := ValidateSearchDocument(&doc); err == nil {
			docs = append(docs, doc)
		}
	}
	return docs
}
