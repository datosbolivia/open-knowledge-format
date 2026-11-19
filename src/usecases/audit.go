package usecases

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"gopkg.in/yaml.v3"
)

type AuditSeverity string

const (
	SeverityError   AuditSeverity = "ERROR"
	SeverityWarning AuditSeverity = "WARNING"
	SeverityInfo    AuditSeverity = "INFO"
)

type AuditIssue struct {
	File     string        `json:"file"`
	Severity AuditSeverity `json:"severity"`
	Rule     string        `json:"rule"`
	Message  string        `json:"message"`
}

type AuditReport struct {
	BundleDir    string       `json:"bundle_dir"`
	TotalFiles   int          `json:"total_files"`
	BrokenLinks  int          `json:"broken_links"`
	OrphanNodes  int          `json:"orphan_nodes"`
	CircularRefs int          `json:"circular_references"`
	StaleNodes   int          `json:"stale_nodes"`
	Issues       []AuditIssue `json:"issues"`
	Passed       bool         `json:"passed"`
}

// AuditBundle validates internal consistency, integrity of cross-references, freshness, and absence of broken links or cycles.
func AuditBundle(bundleDir string) (*AuditReport, error) {
	info, err := os.Stat(bundleDir)
	if err != nil {
		return nil, fmt.Errorf("bundle directory error: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("target '%s' is not a directory", bundleDir)
	}

	cleanBundleDir, err := filepath.Abs(bundleDir)
	if err != nil {
		cleanBundleDir = filepath.Clean(bundleDir)
	}

	type fileInfo struct {
		relPath   string
		fullPath  string
		body      string
		fm        *domain.ConceptFrontmatter
		hasFM     bool
		outLinks  map[string]bool
		inDegrees int
	}

	files := make(map[string]*fileInfo)

	err = filepath.Walk(cleanBundleDir, func(path string, fi os.FileInfo, walkErr error) error {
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
		if !strings.HasSuffix(strings.ToLower(baseName), ".md") {
			return nil
		}

		relPath, relErr := filepath.Rel(cleanBundleDir, path)
		if relErr != nil {
			relPath = path
		}
		relPath = filepath.ToSlash(relPath)

		contentBytes, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		content := string(contentBytes)

		fiObj := &fileInfo{
			relPath:  relPath,
			fullPath: path,
			body:     content,
			outLinks: make(map[string]bool),
		}

		if fmText, bodyText, ok := domain.SplitConceptDocument(content); ok {
			fiObj.body = bodyText
			var rawMap map[string]interface{}
			if yaml.Unmarshal([]byte(fmText), &rawMap) == nil {
				normMap := domain.NormalizeW3CFrontmatterMap(rawMap)
				if normYAML, mErr := yaml.Marshal(domain.NormalizeYAMLValue(normMap)); mErr == nil {
					var fm domain.ConceptFrontmatter
					if yaml.Unmarshal(normYAML, &fm) == nil {
						fiObj.fm = &fm
						fiObj.hasFM = true
					}
				}
			}
		}

		files[relPath] = fiObj
		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed scanning bundle files: %w", err)
	}

	report := &AuditReport{
		BundleDir:  filepath.Clean(bundleDir),
		TotalFiles: len(files),
		Passed:     true,
	}

	relKeys := make([]string, 0, len(files))
	for k := range files {
		relKeys = append(relKeys, k)
	}
	sort.Strings(relKeys)

	// 1. Analyze Links and Build Graph (supporting /root.md and relative .md#frag while skipping http(s)://)
	for _, relPath := range relKeys {
		f := files[relPath]
		for _, rawHref := range domain.ExtractMarkdownLinkTargets(f.body) {
			if domain.IsExternalLinkScheme(rawHref) {
				continue
			}
			pathPart := strings.SplitN(strings.SplitN(rawHref, "#", 2)[0], "?", 2)[0]
			if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(pathPart)), ".md") {
				continue
			}

			resolvedAbs, _, _, ok := domain.ResolveBundleMarkdownLink(cleanBundleDir, f.fullPath, rawHref)
			if !ok {
				report.BrokenLinks++
				report.Issues = append(report.Issues, AuditIssue{
					File:     relPath,
					Severity: SeverityError,
					Rule:     "BROKEN-LINK",
					Message:  fmt.Sprintf("Link escapes bundle root or is invalid: '%s'", rawHref),
				})
				report.Passed = false
				continue
			}

			targetRel, rErr := filepath.Rel(cleanBundleDir, resolvedAbs)
			if rErr != nil {
				targetRel = resolvedAbs
			}
			targetRel = filepath.ToSlash(targetRel)

			if _, exists := files[targetRel]; !exists {
				if _, statErr := os.Stat(resolvedAbs); statErr != nil {
					report.BrokenLinks++
					report.Issues = append(report.Issues, AuditIssue{
						File:     relPath,
						Severity: SeverityError,
						Rule:     "BROKEN-LINK",
						Message:  fmt.Sprintf("Link points to non-existent target '%s'", rawHref),
					})
					report.Passed = false
					continue
				}
			}

			f.outLinks[targetRel] = true
			if targetObj, exists := files[targetRel]; exists && targetRel != relPath {
				targetObj.inDegrees++
			}
		}
	}

	// 2. Detect Self-loops (RULE-12-SELF-REF) and General Multi-Hop Directed Cycles (RULE-12-CIRCULAR-REF)
	adj := make(map[string][]string, len(files))
	for _, srcRel := range relKeys {
		f := files[srcRel]
		for dstRel := range f.outLinks {
			if srcRel == dstRel {
				report.CircularRefs++
				report.Issues = append(report.Issues, AuditIssue{
					File:     srcRel,
					Severity: SeverityWarning,
					Rule:     "RULE-12-SELF-REF",
					Message:  "Concept has direct self-referential link to itself",
				})
				continue
			}
			adj[srcRel] = append(adj[srcRel], dstRel)
		}
	}

	for _, cycle := range domain.DetectGraphCycles(adj) {
		report.CircularRefs++
		report.Issues = append(report.Issues, AuditIssue{
			File:     cycle[0],
			Severity: SeverityWarning,
			Rule:     "RULE-12-CIRCULAR-REF",
			Message:  fmt.Sprintf("Directed circular link cycle detected: %s", strings.Join(cycle, " -> ")),
		})
	}

	// 3. Detect Orphan Nodes, Missing Frontmatter & Stale Nodes (stale_after + deprecated freshness.expires without double counting)
	now := time.Now().UTC()
	for _, relPath := range relKeys {
		f := files[relPath]
		baseName := filepath.Base(relPath)
		isSystemFile := domain.IsSystemBundleMarkdown(baseName)

		if !isSystemFile && !f.hasFM {
			report.Issues = append(report.Issues, AuditIssue{
				File:     relPath,
				Severity: SeverityWarning,
				Rule:     "MISSING-FRONTMATTER",
				Message:  "Concept document missing valid YAML frontmatter with delimiters '---'",
			})
		}

		if !isSystemFile {
			nonSelfOut := 0
			for dst := range f.outLinks {
				if dst != relPath {
					nonSelfOut++
				}
			}
			if nonSelfOut == 0 && f.inDegrees == 0 {
				report.OrphanNodes++
				report.Issues = append(report.Issues, AuditIssue{
					File:     relPath,
					Severity: SeverityWarning,
					Rule:     "ORPHAN-NODE",
					Message:  "Concept is completely disconnected (0 incoming links, 0 outgoing links)",
				})
			}
		}

		if f.fm != nil {
			var candidates []string
			if strings.TrimSpace(f.fm.StaleAfter) != "" {
				candidates = append(candidates, strings.TrimSpace(f.fm.StaleAfter))
			}
			if f.fm.Freshness != nil && strings.TrimSpace(f.fm.Freshness.Expires) != "" {
				candidates = append(candidates, strings.TrimSpace(f.fm.Freshness.Expires))
			}
			for _, expStr := range candidates {
				if parsedTime, ok := domain.ParseFlexibleTimestamp(expStr); ok && !now.Before(parsedTime) {
					report.StaleNodes++
					report.Issues = append(report.Issues, AuditIssue{
						File:     relPath,
						Severity: SeverityWarning,
						Rule:     "STALE-EXPIRED",
						Message:  fmt.Sprintf("Concept marked stale/expired on %s", expStr),
					})
					break
				}
			}
		}
	}

	sort.Slice(report.Issues, func(i, j int) bool {
		if report.Issues[i].File == report.Issues[j].File {
			return report.Issues[i].Rule < report.Issues[j].Rule
		}
		return report.Issues[i].File < report.Issues[j].File
	})

	return report, nil
}
