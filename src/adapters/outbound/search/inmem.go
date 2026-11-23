package search

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// InMemSearchAdapter provides a zero-dependency, thread-safe in-memory SearchPort
// supporting weighted fields, Spanish diacritic folding, Levenshtein<=1 typo tolerance,
// facet aggregation, and RFC-0002 L0-L2 layer filtering.
type InMemSearchAdapter struct {
	mu   sync.RWMutex
	docs map[string]domain.SearchDocument
}

// NewInMemSearchAdapter creates an initialized InMemSearchAdapter.
func NewInMemSearchAdapter() *InMemSearchAdapter {
	return &InMemSearchAdapter{
		docs: make(map[string]domain.SearchDocument),
	}
}

func (a *InMemSearchAdapter) Name() string { return "inmem" }

func (a *InMemSearchAdapter) Health(_ context.Context) error { return nil }

func (a *InMemSearchAdapter) Index(_ context.Context, docs []domain.SearchDocument) (int, error) {
	validated := make([]domain.SearchDocument, len(docs))
	copy(validated, docs)
	for i := range validated {
		if err := domain.ValidateSearchDocument(&validated[i]); err != nil {
			return 0, err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range validated {
		a.docs[d.ID] = d
	}
	return len(validated), nil
}

func (a *InMemSearchAdapter) Delete(_ context.Context, ids []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, id := range ids {
		delete(a.docs, strings.TrimSpace(id))
	}
	return nil
}

func stringSliceContainsFold(haystack []string, needle string) bool {
	if len(haystack) == 0 {
		return true
	}
	n := domain.NormalizeSearchText(needle)
	for _, item := range haystack {
		if domain.NormalizeSearchText(item) == n {
			return true
		}
	}
	return false
}

func tagsIntersect(docTags, filterTags []string) bool {
	if len(filterTags) == 0 {
		return true
	}
	set := make(map[string]bool, len(docTags))
	for _, t := range docTags {
		set[domain.NormalizeSearchText(t)] = true
	}
	for _, f := range filterTags {
		if set[domain.NormalizeSearchText(f)] {
			return true
		}
	}
	return false
}

func scoreFieldTokens(tok string, fieldText string, weight float64, typoTolerance bool) float64 {
	normField := domain.NormalizeSearchText(fieldText)
	if normField == "" {
		return 0
	}
	if strings.Contains(normField, tok) {
		return weight
	}
	if !typoTolerance || len([]rune(tok)) < 4 {
		return 0
	}
	for _, word := range strings.FieldsFunc(normField, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	}) {
		if len([]rune(word)) >= 4 && domain.EditDistanceLevenshtein(tok, word) <= 1 {
			return weight * 0.6
		}
	}
	return 0
}

func buildSnippet(text string, tokens []string) string {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) <= 180 {
		return trimmed
	}
	norm := domain.NormalizeSearchText(trimmed)
	for _, tok := range tokens {
		if idx := strings.Index(norm, tok); idx > 0 {
			start := idx - 40
			if start < 0 {
				start = 0
			}
			end := start + 180
			if end > len(trimmed) {
				end = len(trimmed)
			}
			return trimmed[start:end]
		}
	}
	return trimmed[:180]
}

func addFacetValues(facets map[string]map[string]int, facetBy []string, doc domain.SearchDocument) {
	for _, f := range facetBy {
		key := strings.ToLower(strings.TrimSpace(f))
		if facets[key] == nil {
			facets[key] = make(map[string]int)
		}
		switch key {
		case "doc_kind":
			if doc.DocKind != "" {
				facets[key][doc.DocKind]++
			}
		case "domain":
			if doc.Domain != "" {
				facets[key][doc.Domain]++
			}
		case "nature":
			if doc.Nature != "" {
				facets[key][doc.Nature]++
			}
		case "access_layer":
			if doc.AccessLayer != "" {
				facets[key][doc.AccessLayer]++
			}
		case "tags":
			for _, t := range doc.Tags {
				if t != "" {
					facets[key][t]++
				}
			}
		case "skos_concepts":
			for _, s := range doc.SKOSConcepts {
				if s != "" {
					facets[key][s]++
				}
			}
		}
	}
}

func (a *InMemSearchAdapter) Search(_ context.Context, rawQuery domain.SearchQuery) (*domain.SearchResult, error) {
	start := time.Now()
	q := domain.NormalizeSearchQuery(rawQuery)
	typo := *q.TypoTolerance

	qTrim := strings.TrimSpace(q.Query)
	matchAll := qTrim == "" || qTrim == "*"
	tokens := strings.Fields(domain.NormalizeSearchText(qTrim))

	useField := make(map[string]bool, len(q.QueryBy))
	for _, qb := range q.QueryBy {
		useField[strings.ToLower(strings.TrimSpace(qb))] = true
	}

	a.mu.RLock()
	allDocs := make([]domain.SearchDocument, 0, len(a.docs))
	for _, d := range a.docs {
		allDocs = append(allDocs, d)
	}
	a.mu.RUnlock()

	var matched []domain.SearchHit
	facets := make(map[string]map[string]int)

	for _, d := range allDocs {
		if !stringSliceContainsFold(q.AllowedLayers, d.AccessLayer) {
			continue
		}
		if !stringSliceContainsFold(q.DocKinds, d.DocKind) {
			continue
		}
		if !stringSliceContainsFold(q.Domains, d.Domain) {
			continue
		}
		if !stringSliceContainsFold(q.Natures, d.Nature) {
			continue
		}
		if !tagsIntersect(d.Tags, q.Tags) {
			continue
		}

		score := 1.0
		if !matchAll {
			score = 0
			tagsJoined := strings.Join(d.Tags, " ")
			skosJoined := strings.Join(d.SKOSConcepts, " ")
			refsJoined := strings.Join(d.References, " ")
			allTokensMatched := true

			for _, tok := range tokens {
				tokScore := 0.0
				if useField["title"] {
					tokScore += scoreFieldTokens(tok, d.Title, 3.0, typo)
				}
				if useField["tags"] {
					tokScore += scoreFieldTokens(tok, tagsJoined, 2.0, typo)
				}
				if useField["skos_concepts"] {
					tokScore += scoreFieldTokens(tok, skosJoined, 2.0, typo)
				}
				if useField["domain"] {
					tokScore += scoreFieldTokens(tok, d.Domain, 1.5, typo)
				}
				if useField["content"] {
					tokScore += scoreFieldTokens(tok, d.Content, 1.0, typo)
				}
				if useField["references"] {
					tokScore += scoreFieldTokens(tok, refsJoined, 1.0, typo)
				}
				if tokScore == 0 {
					allTokensMatched = false
					break
				}
				score += tokScore
			}
			if !allTokensMatched {
				continue
			}
		}

		if len(q.FacetBy) > 0 {
			addFacetValues(facets, q.FacetBy, d)
		}

		hl := map[string]string{}
		if d.Title != "" {
			hl["title"] = d.Title
		}
		if d.Content != "" {
			hl["content"] = buildSnippet(d.Content, tokens)
		}
		matched = append(matched, domain.SearchHit{
			Document:   d,
			Score:      score,
			Highlights: hl,
		})
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].Score != matched[j].Score {
			return matched[i].Score > matched[j].Score
		}
		return matched[i].Document.ID < matched[j].Document.ID
	})

	total := len(matched)
	end := q.Offset + q.Limit
	if q.Offset >= total {
		matched = nil
	} else {
		if end > total {
			end = total
		}
		matched = matched[q.Offset:end]
	}

	if len(q.FacetBy) == 0 {
		facets = nil
	}

	return &domain.SearchResult{
		Query:  q.Query,
		Engine: a.Name(),
		Total:  total,
		Hits:   matched,
		Facets: facets,
		TookMs: time.Since(start).Milliseconds(),
	}, nil
}
