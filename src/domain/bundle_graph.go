package domain

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// DefaultMaxZIPMemberBytes caps in-memory subfile decompression at 64 MiB to prevent Zip-bomb memory exhaustion.
const DefaultMaxZIPMemberBytes int64 = 64 * 1024 * 1024

var (
	ErrZipSlipViolation  = errors.New("OE7-PATH-TRAVERSAL: archive fragment or member path contains illegal '..' or leading '/'")
	ErrZipMemberTooLarge = errors.New("OE7-ARCHIVE-LIMIT: archive member exceeds maximum permitted decompression size")
	ErrZipMemberNotFound = errors.New("requested archive subfile fragment not found in ZIP archive")

	sharedMarkdownLinkRe = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)
)

// SplitConceptDocument splits a UTF-8 Markdown document into its YAML frontmatter text
// (without '---' lines) and exact raw Markdown body bytes following the closing '---' line.
// Only a '---' line on line 1 opens frontmatter, preventing horizontal rules inside the body from corrupting splits.
func SplitConceptDocument(rawContent string) (frontmatter string, body string, hasFrontmatter bool) {
	if rawContent == "" {
		return "", "", false
	}

	// Check first line is "---" (allowing optional trailing spaces/CR)
	firstNL := strings.IndexByte(rawContent, '\n')
	if firstNL == -1 {
		return "", rawContent, false
	}
	firstLine := strings.TrimRight(rawContent[:firstNL], "\r \t")
	if firstLine != "---" {
		return "", rawContent, false
	}

	cursor := firstNL + 1
	for cursor <= len(rawContent) {
		nextNL := strings.IndexByte(rawContent[cursor:], '\n')
		var line string
		var lineEnd int
		var bodyStart int
		if nextNL == -1 {
			line = rawContent[cursor:]
			lineEnd = cursor
			bodyStart = len(rawContent)
		} else {
			line = rawContent[cursor : cursor+nextNL]
			lineEnd = cursor
			bodyStart = cursor + nextNL + 1
		}

		if strings.TrimRight(line, "\r \t") == "---" {
			fm := rawContent[firstNL+1 : lineEnd]
			fm = strings.TrimSuffix(fm, "\r")
			fm = strings.TrimSuffix(fm, "\n")
			return fm, rawContent[bodyStart:], true
		}

		if nextNL == -1 {
			break
		}
		cursor = bodyStart
	}

	return "", rawContent, false
}

// NormalizeYAMLValue recursively converts yaml.v3 decoded values (such as time.Time and
// map[interface{}]interface{}) into deterministic JSON-compatible Go primitives.
func NormalizeYAMLValue(v interface{}) interface{} {
	switch val := v.(type) {
	case time.Time:
		return val.UTC().Format(time.RFC3339)
	case map[string]interface{}:
		out := make(map[string]interface{}, len(val))
		for k, elem := range val {
			out[k] = NormalizeYAMLValue(elem)
		}
		return out
	case map[interface{}]interface{}:
		out := make(map[string]interface{}, len(val))
		for k, elem := range val {
			out[fmt.Sprint(k)] = NormalizeYAMLValue(elem)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(val))
		for i, elem := range val {
			out[i] = NormalizeYAMLValue(elem)
		}
		return out
	default:
		return val
	}
}

// ParseFlexibleTimestamp parses ISO 8601 / RFC3339 timestamps and YYYY-MM-DD dates,
// also handling time.Time values produced directly by gopkg.in/yaml.v3.
func ParseFlexibleTimestamp(v interface{}) (time.Time, bool) {
	switch tv := v.(type) {
	case time.Time:
		if tv.IsZero() {
			return time.Time{}, false
		}
		return tv, true
	case string:
		clean := strings.TrimSpace(tv)
		if clean == "" {
			return time.Time{}, false
		}
		formats := []string{
			time.RFC3339,
			time.RFC3339Nano,
			"2006-01-02T15:04:05Z07:00",
			"2006-01-02T15:04:05",
			"2006-01-02",
		}
		for _, f := range formats {
			if parsed, err := time.Parse(f, clean); err == nil {
				return parsed, true
			}
		}
	}
	return time.Time{}, false
}

// FormatFlexibleTimestamp extracts a canonical string representation from a YAML string or time.Time field.
func FormatFlexibleTimestamp(v interface{}) string {
	switch tv := v.(type) {
	case time.Time:
		if tv.IsZero() {
			return ""
		}
		return tv.UTC().Format(time.RFC3339)
	case string:
		return strings.TrimSpace(tv)
	default:
		if v == nil {
			return ""
		}
		s := strings.TrimSpace(fmt.Sprint(v))
		if s == "<nil>" {
			return ""
		}
		return s
	}
}

// IsNonConceptBundleFile reports whether baseName is a system documentation file (README.md, log.md)
// that should never be treated as a generic concept node.
func IsNonConceptBundleFile(baseName string) bool {
	return strings.EqualFold(baseName, "readme.md") || strings.EqualFold(baseName, "log.md")
}

// IsSystemBundleMarkdown reports whether baseName is index.md, log.md, or README.md (case-insensitive).
func IsSystemBundleMarkdown(baseName string) bool {
	return strings.EqualFold(baseName, "index.md") ||
		strings.EqualFold(baseName, "log.md") ||
		strings.EqualFold(baseName, "readme.md")
}

// IsExternalLinkScheme reports whether rawHref begins with an external URI scheme or pure fragment.
func IsExternalLinkScheme(rawHref string) bool {
	trimmed := strings.TrimSpace(rawHref)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, prefix := range []string{"http://", "https://", "mailto:", "tel:", "javascript:", "data:", "okf://", "odkf://", "datamesh://", "urn:", "did:"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// ExtractMarkdownLinkTargets extracts raw link hrefs from Markdown body text, ignoring fenced code blocks.
func ExtractMarkdownLinkTargets(body string) []string {
	var targets []string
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
		matches := sharedMarkdownLinkRe.FindAllStringSubmatch(line, -1)
		for _, m := range matches {
			if len(m) >= 2 {
				targets = append(targets, strings.TrimSpace(m[1]))
			}
		}
	}
	return targets
}

// ResolveBundleMarkdownLink resolves an internal .md link (root-relative "/tables/orders.md" or
// directory-relative "../computations/rev.md#section") within bundleDir.
func ResolveBundleMarkdownLink(bundleDir string, sourceFilePath string, rawHref string) (resolvedPath string, conceptID string, fragment string, ok bool) {
	trimmed := strings.TrimSpace(rawHref)
	if IsExternalLinkScheme(trimmed) {
		return "", "", "", false
	}

	pathPart := trimmed
	if hashIdx := strings.IndexByte(trimmed, '#'); hashIdx != -1 {
		pathPart = trimmed[:hashIdx]
		fragment = trimmed[hashIdx+1:]
	}
	if qIdx := strings.IndexByte(pathPart, '?'); qIdx != -1 {
		pathPart = pathPart[:qIdx]
	}
	pathPart = strings.TrimSpace(pathPart)
	if pathPart == "" || !strings.HasSuffix(strings.ToLower(pathPart), ".md") {
		return "", "", "", false
	}

	absBundle, err := filepath.Abs(bundleDir)
	if err != nil {
		absBundle = filepath.Clean(bundleDir)
	}

	var candidate string
	if strings.HasPrefix(pathPart, "/") {
		candidate = filepath.Clean(filepath.Join(absBundle, filepath.FromSlash(strings.TrimPrefix(pathPart, "/"))))
	} else {
		baseDir := filepath.Dir(sourceFilePath)
		absBase, errBase := filepath.Abs(baseDir)
		if errBase != nil {
			absBase = filepath.Clean(baseDir)
		}
		candidate = filepath.Clean(filepath.Join(absBase, filepath.FromSlash(pathPart)))
	}

	if !IsPathWithinRoot(absBundle, candidate) {
		return "", "", "", false
	}

	rel, relErr := filepath.Rel(absBundle, candidate)
	if relErr != nil {
		return "", "", "", false
	}
	relSlash := filepath.ToSlash(rel)
	id := relSlash
	if len(id) > 3 && strings.EqualFold(id[len(id)-3:], ".md") {
		id = id[:len(id)-3]
	}
	return candidate, id, fragment, true
}

// DetectGraphCycles runs a deterministic 3-color DFS over adjacency lists, returning
// deduplicated directed cycles (e.g., [A, B, C, A]) in deterministic lexicographic order.
func DetectGraphCycles(adjacency map[string][]string) [][]string {
	nodesSet := make(map[string]bool, len(adjacency))
	for u, neighbors := range adjacency {
		nodesSet[u] = true
		for _, v := range neighbors {
			nodesSet[v] = true
		}
	}
	nodes := make([]string, 0, len(nodesSet))
	for n := range nodesSet {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)

	sortedAdj := make(map[string][]string, len(adjacency))
	for u, neighbors := range adjacency {
		seen := make(map[string]bool, len(neighbors))
		dedup := make([]string, 0, len(neighbors))
		for _, v := range neighbors {
			if !seen[v] {
				seen[v] = true
				dedup = append(dedup, v)
			}
		}
		sort.Strings(dedup)
		sortedAdj[u] = dedup
	}

	color := make(map[string]int, len(nodes)) // 0=unvisited, 1=visiting, 2=visited
	stack := make([]string, 0, len(nodes))
	stackPos := make(map[string]int, len(nodes))
	seenCycles := make(map[string]bool)
	var cycles [][]string

	var dfs func(u string)
	dfs = func(u string) {
		color[u] = 1
		stackPos[u] = len(stack)
		stack = append(stack, u)

		for _, v := range sortedAdj[u] {
			if color[v] == 1 {
				startIdx := stackPos[v]
				cycle := make([]string, 0, len(stack)-startIdx+1)
				cycle = append(cycle, stack[startIdx:]...)
				cycle = append(cycle, v)
				sig := canonicalCycleKey(cycle[:len(cycle)-1])
				if !seenCycles[sig] {
					seenCycles[sig] = true
					cycles = append(cycles, cycle)
				}
			} else if color[v] == 0 {
				dfs(v)
			}
		}

		stack = stack[:len(stack)-1]
		delete(stackPos, u)
		color[u] = 2
	}

	for _, n := range nodes {
		if color[n] == 0 {
			dfs(n)
		}
	}
	return cycles
}

func canonicalCycleKey(ring []string) string {
	if len(ring) == 0 {
		return ""
	}
	minIdx := 0
	for i := 1; i < len(ring); i++ {
		if ring[i] < ring[minIdx] {
			minIdx = i
		}
	}
	rotated := make([]string, 0, len(ring))
	rotated = append(rotated, ring[minIdx:]...)
	rotated = append(rotated, ring[:minIdx]...)
	return strings.Join(rotated, "->")
}

// ValidateArchiveMemberPath checks a raw #fragment or ZIP member path for Zip Slip ('..' or leading '/').
// Normalizes Windows backslashes ('\') to '/' BEFORE checking segments so Linux hosts are protected too.
func ValidateArchiveMemberPath(rawPath string) (string, error) {
	norm := strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/")
	if norm == "" {
		return "", fmt.Errorf("%w: empty archive path", ErrZipSlipViolation)
	}
	if strings.HasPrefix(norm, "/") {
		return "", fmt.Errorf("%w: path '%s' starts with '/'", ErrZipSlipViolation, rawPath)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: path '%s' contains '..' traversal segment", ErrZipSlipViolation, rawPath)
		}
	}
	cleaned := path.Clean(norm)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: invalid cleaned archive path '%s'", ErrZipSlipViolation, rawPath)
	}
	return cleaned, nil
}

// ExtractZIPMember safely extracts a single member matching rawFragment (or the first tabular/regular entry
// when rawFragment is empty) from an in-memory ZIP archive, enforcing OE7 Zip Slip checks on both rawFragment
// and all archive entries plus an io.LimitReader byte ceiling.
func ExtractZIPMember(zipBytes []byte, rawFragment string, maxBytes int64) ([]byte, string, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxZIPMemberBytes
	}
	trimmedFrag := strings.TrimSpace(rawFragment)
	cleanFrag := ""
	if trimmedFrag != "" {
		var err error
		cleanFrag, err = ValidateArchiveMemberPath(trimmedFrag)
		if err != nil {
			return nil, "", err
		}
	}

	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, "", fmt.Errorf("invalid ZIP archive: %w", err)
	}

	var matched *zip.File
	var fallbackAny *zip.File
	allowBaseFallback := cleanFrag != "" && !strings.Contains(cleanFrag, "/")

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		cleanEntry, entryErr := ValidateArchiveMemberPath(f.Name)
		if entryErr != nil {
			return nil, "", entryErr
		}
		if cleanFrag != "" {
			if strings.EqualFold(cleanEntry, cleanFrag) || strings.HasSuffix(strings.ToLower(cleanEntry), "/"+strings.ToLower(cleanFrag)) {
				matched = f
				break
			}
			if allowBaseFallback && matched == nil && strings.EqualFold(path.Base(cleanEntry), cleanFrag) {
				matched = f
			}
		} else {
			if fallbackAny == nil {
				fallbackAny = f
			}
			ext := strings.ToLower(path.Ext(cleanEntry))
			if matched == nil && (ext == ".csv" || ext == ".tsv" || ext == ".parquet" || ext == ".json") {
				matched = f
			}
		}
	}
	if matched == nil && cleanFrag == "" {
		matched = fallbackAny
	}

	if matched == nil {
		return nil, "", fmt.Errorf("%w: '%s'", ErrZipMemberNotFound, rawFragment)
	}
	if matched.UncompressedSize64 > uint64(maxBytes) {
		return nil, "", fmt.Errorf("%w: '%s' declares %d bytes (limit %d)", ErrZipMemberTooLarge, matched.Name, matched.UncompressedSize64, maxBytes)
	}

	rc, err := matched.Open()
	if err != nil {
		return nil, "", fmt.Errorf("failed opening ZIP member '%s': %w", matched.Name, err)
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("failed reading ZIP member '%s': %w", matched.Name, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("%w: '%s' exceeded %d bytes", ErrZipMemberTooLarge, matched.Name, maxBytes)
	}

	ext := strings.TrimPrefix(strings.ToLower(path.Ext(matched.Name)), ".")
	if ext == "" {
		ext = "csv"
	}
	return data, ext, nil
}
