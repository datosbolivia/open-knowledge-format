package usecases

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"gopkg.in/yaml.v3"
)

type GraphEdge struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Relation string `json:"relation"`
}

type GraphAdjacencyReport struct {
	BundleDir string           `json:"bundle_dir"`
	Nodes     []ConceptSummary `json:"nodes"`
	Edges     []GraphEdge      `json:"edges"`
}

var graphLinkWithLabelRegex = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)\)`)

// BuildGraphAdjacency extracts nodes and directed edges between concepts in the bundle,
// supporting both root-relative (/path.md) and relative (../path.md#frag) links while skipping external URLs.
func BuildGraphAdjacency(bundleDir string) (*GraphAdjacencyReport, error) {
	cleanDir := filepath.Clean(bundleDir)
	absDir, err := filepath.Abs(cleanDir)
	if err != nil {
		absDir = cleanDir
	}
	info, err := os.Stat(absDir)
	if err != nil {
		return nil, fmt.Errorf("bundle directory error: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("target '%s' is not a directory", cleanDir)
	}

	report := &GraphAdjacencyReport{
		BundleDir: cleanDir,
		Nodes:     []ConceptSummary{},
		Edges:     []GraphEdge{},
	}

	nodeMap := make(map[string]ConceptSummary)

	err = filepath.Walk(absDir, func(path string, fi os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if fi.IsDir() {
			if strings.HasPrefix(fi.Name(), ".") && fi.Name() != "." {
				return filepath.SkipDir
			}
			return nil
		}

		baseName := fi.Name()
		if !strings.HasSuffix(strings.ToLower(baseName), ".md") || domain.IsNonConceptBundleFile(baseName) {
			return nil
		}

		relPath, rErr := filepath.Rel(absDir, path)
		if rErr != nil {
			relPath = path
		}
		relPath = filepath.ToSlash(relPath)

		contentBytes, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		content := string(contentBytes)

		var fm domain.ConceptFrontmatter
		body := content
		if fmText, bodyText, ok := domain.SplitConceptDocument(content); ok {
			body = bodyText
			var rawMap map[string]interface{}
			if yaml.Unmarshal([]byte(fmText), &rawMap) == nil {
				normMap := domain.NormalizeW3CFrontmatterMap(rawMap)
				if normYAML, mErr := yaml.Marshal(domain.NormalizeYAMLValue(normMap)); mErr == nil {
					_ = yaml.Unmarshal(normYAML, &fm)
				}
			}
		}

		title := strings.TrimSpace(fm.Title)
		if title == "" {
			title = strings.TrimSuffix(baseName, filepath.Ext(baseName))
		}

		cType := strings.TrimSpace(fm.Type)
		if cType == "" {
			if strings.EqualFold(baseName, "index.md") {
				cType = "index"
			} else {
				cType = "concept"
			}
		}

		status := strings.TrimSpace(fm.Status)
		if status == "" {
			status = "active"
		}

		nodeMap[relPath] = ConceptSummary{
			RelativePath: relPath,
			Type:         cType,
			Title:        title,
			Description:  strings.TrimSpace(fm.Description),
			Status:       status,
			Tags:         fm.Tags,
		}

		inFence := false
		for _, line := range strings.Split(body, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			for _, m := range graphLinkWithLabelRegex.FindAllStringSubmatch(line, -1) {
				if len(m) < 3 {
					continue
				}
				label := strings.TrimSpace(m[1])
				rawTarget := strings.TrimSpace(m[2])
				resolvedAbs, _, _, ok := domain.ResolveBundleMarkdownLink(absDir, path, rawTarget)
				if !ok {
					continue
				}
				targetRel, errRel := filepath.Rel(absDir, resolvedAbs)
				if errRel != nil {
					targetRel = resolvedAbs
				}
				report.Edges = append(report.Edges, GraphEdge{
					Source:   relPath,
					Target:   filepath.ToSlash(targetRel),
					Relation: label,
				})
			}
		}

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed walking graph: %w", err)
	}

	for _, node := range nodeMap {
		report.Nodes = append(report.Nodes, node)
	}

	sort.Slice(report.Nodes, func(i, j int) bool {
		return report.Nodes[i].RelativePath < report.Nodes[j].RelativePath
	})

	sort.Slice(report.Edges, func(i, j int) bool {
		if report.Edges[i].Source == report.Edges[j].Source {
			return report.Edges[i].Target < report.Edges[j].Target
		}
		return report.Edges[i].Source < report.Edges[j].Source
	})

	return report, nil
}
