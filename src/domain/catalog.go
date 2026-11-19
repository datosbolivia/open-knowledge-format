package domain

import (
	"bufio"
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// CatalogEntry represents a reference to a federated OKF Data Product in llms.txt.
type CatalogEntry struct {
	Title         string   `json:"title"`
	URI           string   `json:"uri"`
	ResolvedURL   string   `json:"resolved_url"`
	Description   string   `json:"description"`
	Domain        string   `json:"domain"`
	Resources     []string `json:"resources"`
	CatalogSource string   `json:"catalog_source,omitempty"`
}

// Catalog represents a collection of Data Products discovered from one or more sovereign catalogs.
type Catalog struct {
	Title          string         `json:"title"`
	Description    string         `json:"description"`
	SourceURL      string         `json:"source_url"`
	SourceCatalogs []string       `json:"source_catalogs,omitempty"`
	Entries        []CatalogEntry `json:"entries"`
}

var (
	llmsEntryRegex      = regexp.MustCompile(`^-\s*\[([^\]]+)\]\(([^)\s]+)\)(?:\s*(?::|-|—)\s*(.*))?$`)
	llmsDomainRegex     = regexp.MustCompile(`(?i)\((?:Dominio|Domain):\s*([^)]*?)(?:\.|\)|(?:Recursos|Resources):)`)
	llmsRecRegex        = regexp.MustCompile(`(?i)(?:Recursos|Resources):\s*([^)]+)\)`)
	llmsReqHeaderRegex  = regexp.MustCompile(`^###\s*\[(.*?)\]\s*(.*?)(?:\s*\((?:Instituci[oó]n|Agencia|Institution|Agency):\s*([^)]+)\))?$`)
	llmsBulletItemRegex = regexp.MustCompile(`^\s*[*+-]\s*\[(.*?)\]\s*(.*)`)

	searchDiacriticsReplacer = strings.NewReplacer(
		"á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u",
		"à", "a", "è", "e", "ì", "i", "ò", "o", "ù", "u",
		"ä", "a", "ë", "e", "ï", "i", "ö", "o", "ü", "u",
		"â", "a", "ê", "e", "î", "i", "ô", "o", "û", "u",
		"ñ", "n", "ç", "c",
	)
)

// ParseLLMSTxtCatalog deterministically parses bilingual (English & Spanish) llms.txt / index.md catalogs
// per SPEC.md §14.6, avoiding cross-adapter imports between manifests and resolvers.
func ParseLLMSTxtCatalog(data []byte, sourceURL string) (*Catalog, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	catalog := &Catalog{
		SourceURL: sourceURL,
		Entries:   make([]CatalogEntry, 0),
	}

	parsedBase, _ := url.Parse(sourceURL)

	type currentReqInfo struct {
		id          string
		title       string
		institution string
		domain      string
		specURI     string
	}
	var currentReq *currentReqInfo

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if strings.HasPrefix(line, "# ") && catalog.Title == "" {
			catalog.Title = strings.TrimSpace(strings.TrimPrefix(line, "# "))
			continue
		}

		if strings.HasPrefix(line, "> ") && catalog.Description == "" {
			catalog.Description = strings.TrimSpace(strings.TrimPrefix(line, "> "))
			continue
		}

		if rm := llmsReqHeaderRegex.FindStringSubmatch(line); len(rm) > 2 {
			inst := ""
			if len(rm) > 3 {
				inst = strings.TrimSpace(rm[3])
			}
			currentReq = &currentReqInfo{
				id:          strings.TrimSpace(rm[1]),
				title:       strings.TrimSpace(rm[2]),
				institution: inst,
			}
			continue
		}

		if currentReq != nil {
			lowerLine := strings.ToLower(line)
			if strings.HasPrefix(lowerLine, "- dominio temático:") || strings.HasPrefix(lowerLine, "- dominio tematico:") || strings.HasPrefix(lowerLine, "- thematic domain:") || strings.HasPrefix(lowerLine, "- domain:") {
				parts := strings.SplitN(line, ":", 2)
				if len(parts) == 2 {
					currentReq.domain = strings.TrimSpace(parts[1])
				}
				continue
			}
			if strings.HasPrefix(lowerLine, "- especificación técnica:") || strings.HasPrefix(lowerLine, "- especificacion tecnica:") || strings.HasPrefix(lowerLine, "- technical specification:") {
				parts := strings.SplitN(line, ":", 2)
				if len(parts) == 2 {
					currentReq.specURI = strings.TrimSpace(parts[1])
				}
				continue
			}

			if (strings.HasPrefix(line, "* [") || strings.HasPrefix(line, "- [")) && strings.Contains(line, ":") && !llmsEntryRegex.MatchString(line) {
				lastColon := strings.LastIndex(line, ":")
				compURI := strings.TrimSpace(line[lastColon+1:])
				if strings.HasPrefix(compURI, "/") || strings.HasPrefix(compURI, "http://") || strings.HasPrefix(compURI, "https://") || strings.HasSuffix(compURI, ".md") {
					prefix := strings.TrimSpace(line[:lastColon])
					if bm := llmsBulletItemRegex.FindStringSubmatch(prefix); len(bm) > 2 {
						compID := strings.TrimSpace(bm[1])
						rest := strings.TrimSpace(bm[2])

						titleClean := rest
						metaClean := ""
						if idx := firstLLMSMetaMarker(rest, "(Tríada:", "(Triada:", "(Triad:", "(Dominio:", "(Domain:"); idx != -1 {
							titleClean = strings.TrimSpace(rest[:idx])
							metaClean = strings.TrimSuffix(strings.TrimSpace(rest[idx+1:]), ")")
						}

						resolvedURL := resolveCatalogURL(parsedBase, compURI)
						fullTitle := fmt.Sprintf("[%s] %s", currentReq.id, titleClean)
						desc := fmt.Sprintf("%s (%s). %s", titleClean, currentReq.title, metaClean)

						catalog.Entries = append(catalog.Entries, CatalogEntry{
							Title:       fullTitle,
							URI:         compURI,
							ResolvedURL: resolvedURL,
							Description: strings.TrimSpace(desc),
							Domain:      currentReq.domain,
							Resources:   []string{strings.ToLower(compID)},
						})
						continue
					}
				}
			}
		}

		if matches := llmsEntryRegex.FindStringSubmatch(line); len(matches) > 2 {
			title := strings.TrimSpace(matches[1])
			rawURI := strings.TrimSpace(matches[2])
			descText := ""
			if len(matches) > 3 {
				descText = strings.TrimSpace(matches[3])
			}

			resolvedURL := resolveCatalogURL(parsedBase, rawURI)

			domainName := ""
			if dMatches := llmsDomainRegex.FindStringSubmatch(descText); len(dMatches) > 1 {
				domainName = strings.TrimSpace(dMatches[1])
			}

			var resources []string
			if rMatches := llmsRecRegex.FindStringSubmatch(descText); len(rMatches) > 1 {
				for _, rec := range strings.Split(rMatches[1], ",") {
					if tr := strings.TrimSpace(rec); tr != "" {
						resources = append(resources, tr)
					}
				}
			}

			cleanDesc := descText
			if idx := firstLLMSMetaMarker(cleanDesc, "(Dominio:", "(Domain:", "(dominio:", "(domain:"); idx != -1 {
				cleanDesc = strings.TrimSpace(cleanDesc[:idx])
			}

			catalog.Entries = append(catalog.Entries, CatalogEntry{
				Title:       title,
				URI:         rawURI,
				ResolvedURL: resolvedURL,
				Description: cleanDesc,
				Domain:      domainName,
				Resources:   resources,
			})
		}
	}

	return catalog, scanner.Err()
}

func resolveCatalogURL(base *url.URL, ref string) string {
	if base == nil {
		return ref
	}
	refURL, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return base.ResolveReference(refURL).String()
}

func firstLLMSMetaMarker(s string, markers ...string) int {
	earliest := -1
	for _, m := range markers {
		if idx := strings.Index(s, m); idx != -1 && (earliest == -1 || idx < earliest) {
			earliest = idx
		}
	}
	return earliest
}

func normalizeSearchText(s string) string {
	return searchDiacriticsReplacer.Replace(strings.ToLower(strings.TrimSpace(s)))
}

// FindByKeyword searches catalog entries matching all tokens (accent-insensitive) in title, description, domain, URI, or resources.
func (c *Catalog) FindByKeyword(keyword string) []CatalogEntry {
	if strings.TrimSpace(keyword) == "" {
		return c.Entries
	}
	tokens := strings.Fields(normalizeSearchText(keyword))
	if len(tokens) == 0 {
		return c.Entries
	}
	var matches []CatalogEntry

	for _, entry := range c.Entries {
		haystack := normalizeSearchText(strings.Join([]string{
			entry.Title,
			entry.Description,
			entry.Domain,
			entry.URI,
			entry.ResolvedURL,
			strings.Join(entry.Resources, " "),
		}, " "))
		allMatched := true
		for _, tok := range tokens {
			if !strings.Contains(haystack, tok) {
				allMatched = false
				break
			}
		}
		if allMatched {
			matches = append(matches, entry)
		}
	}
	return matches
}

// FindByDomain returns catalog entries belonging to an exact or partial domain category.
func (c *Catalog) FindByDomain(domainCategory string) []CatalogEntry {
	dc := normalizeSearchText(domainCategory)
	var matches []CatalogEntry

	for _, entry := range c.Entries {
		if strings.Contains(normalizeSearchText(entry.Domain), dc) {
			matches = append(matches, entry)
		}
	}
	return matches
}
