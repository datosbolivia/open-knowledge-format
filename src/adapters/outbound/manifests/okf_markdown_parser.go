package manifests

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"gopkg.in/yaml.v3"
)

// OKFMarkdownParser parses OKF v0.2 Markdown files (such as index.md) with YAML frontmatter.
type OKFMarkdownParser struct{}

func NewOKFMarkdownParser() *OKFMarkdownParser {
	return &OKFMarkdownParser{}
}

func (p *OKFMarkdownParser) Name() string {
	return "okf-markdown"
}

func (p *OKFMarkdownParser) CanParse(filenameOrURL string, data []byte) bool {
	lower := strings.ToLower(filenameOrURL)
	if strings.HasSuffix(lower, ".md") {
		return true
	}
	trimmed := strings.TrimSpace(string(data))
	return strings.HasPrefix(trimmed, "---")
}

func (p *OKFMarkdownParser) ParseManifest(ctx context.Context, data []byte, baseURL string) (*domain.PackageManifest, error) {
	manifest, body, err := ParseOKFFrontmatter(data)
	if err != nil {
		return nil, err
	}

	return &domain.PackageManifest{
		Title:       manifest.Title,
		Description: body,
		Format:      domain.PackageFormatOKFMarkdown,
		Version:     manifest.Lineage.Version,
		Resources:   make([]domain.Resource, 0),
		Metadata: map[string]interface{}{
			"dimensions": manifest.Dimensions,
			"type":       manifest.Type,
			"contracts":  manifest.Contracts,
		},
	}, nil
}

// ParseOKFFrontmatter extracts OKF domain.Manifest and Markdown body from raw markdown content,
// normalizing W3C YAML-LD CURIEs and preserving _extras and custom producer fields.
func ParseOKFFrontmatter(data []byte) (domain.Manifest, string, error) {
	var manifest domain.Manifest
	fmText, body, hasFM := domain.SplitConceptDocument(string(data))
	if !hasFM || strings.TrimSpace(fmText) == "" {
		return manifest, strings.TrimSpace(string(data)), errors.New("no YAML frontmatter found delimited by '---'")
	}

	var rawMap map[string]interface{}
	if err := yaml.Unmarshal([]byte(fmText), &rawMap); err == nil && len(rawMap) > 0 {
		normMap := domain.NormalizeW3CFrontmatterMap(rawMap)
		if normBytes, mErr := yaml.Marshal(domain.NormalizeYAMLValue(normMap)); mErr == nil {
			var parsed domain.Manifest
			if yaml.Unmarshal(normBytes, &parsed) == nil && (parsed.Title != "" || parsed.Type != "" || len(parsed.Contracts) > 0 || parsed.Policy != nil || len(parsed.Policies) > 0) {
				if len(parsed.Dimensions) == 0 {
					parsed.Dimensions = []string{"core"}
				}
				return parsed, strings.TrimSpace(body), nil
			}
		}
	}

	manifest = parseManifestFromYAML(strings.Split(fmText, "\n"))
	return manifest, strings.TrimSpace(body), nil
}

func parseManifestFromYAML(lines []string) domain.Manifest {
	rawYAML := strings.Join(lines, "\n")
	var parsed domain.Manifest
	if err := yaml.Unmarshal([]byte(rawYAML), &parsed); err == nil && (parsed.Title != "" || parsed.Type != "" || len(parsed.Contracts) > 0) {
		if len(parsed.Dimensions) == 0 {
			parsed.Dimensions = []string{"core"}
		}
		return parsed
	}

	var m domain.Manifest
	currentSection := ""
	var currentContract domain.Contract

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if strings.HasSuffix(trimmed, ":") {
			sec := strings.TrimSuffix(trimmed, ":")
			switch sec {
			case "dimensions", "contracts", "lineage":
				currentSection = sec
				continue
			}
		}

		// Handle list items
		if strings.HasPrefix(trimmed, "- ") {
			itemVal := strings.TrimPrefix(trimmed, "- ")
			if currentSection == "dimensions" {
				m.Dimensions = append(m.Dimensions, strings.Trim(itemVal, "\"'"))
				continue
			}
			if currentSection == "contracts" {
				if currentContract.Type != "" || currentContract.Path != "" || currentContract.Ref != "" {
					m.Contracts = append(m.Contracts, currentContract)
					currentContract = domain.Contract{}
				}
				if strings.Contains(itemVal, ":") {
					parts := strings.SplitN(itemVal, ":", 2)
					subK := strings.TrimSpace(parts[0])
					subV := strings.Trim(strings.TrimSpace(parts[1]), "\"'")
					if subK == "type" {
						currentContract.Type = subV
					} else if subK == "path" {
						currentContract.Path = subV
					} else if subK == "ref" {
						currentContract.Ref = subV
					}
				}
				continue
			}
		}

		// Key-Value parsing
		parts := strings.SplitN(trimmed, ":", 2)
		if len(parts) == 2 {
			k := strings.TrimSpace(parts[0])
			v := strings.Trim(strings.TrimSpace(parts[1]), "\"'")

			switch currentSection {
			case "contracts":
				if k == "path" {
					currentContract.Path = v
				} else if k == "ref" {
					currentContract.Ref = v
				} else if k == "type" {
					currentContract.Type = v
				}
			case "lineage":
				if k == "version" {
					m.Lineage.Version = v
				} else if k == "ref" {
					m.Lineage.Ref = v
				} else if k == "updated_at" {
					if t, err := time.Parse(time.RFC3339, v); err == nil {
						m.Lineage.UpdatedAt = t
					}
				}
			default:
				if k == "type" {
					m.Type = v
				} else if k == "title" {
					m.Title = v
				} else if k == "nature" {
					m.Nature = v
				} else if k == "status" {
					m.Status = v
				} else if k == "supersedes" {
					m.Supersedes = v
				} else if k == "domain" || k == "dominio" {
					m.Dimensions = append(m.Dimensions, v)
				}
			}
		}
	}

	if currentContract.Type != "" || currentContract.Path != "" || currentContract.Ref != "" {
		m.Contracts = append(m.Contracts, currentContract)
	}

	if len(m.Dimensions) == 0 {
		m.Dimensions = []string{"core"}
	}

	return m
}
