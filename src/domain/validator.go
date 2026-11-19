package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type Severity string

const (
	SeverityError   Severity = "ERROR"
	SeverityWarning Severity = "WARNING"
	SeverityInfo    Severity = "INFO"
)

type ValidationIssue struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Path     string   `json:"path,omitempty"`
	Line     int      `json:"line,omitempty"`
}

type ValidationReport struct {
	Valid         bool              `json:"valid"`
	Target        string            `json:"target"`
	TotalErrors   int               `json:"total_errors"`
	TotalWarnings int               `json:"total_warnings"`
	Issues        []ValidationIssue `json:"issues"`
}

func (r *ValidationReport) AddIssue(code string, sev Severity, msg string, path string, line int) {
	r.Issues = append(r.Issues, ValidationIssue{
		Code:     code,
		Severity: sev,
		Message:  msg,
		Path:     path,
		Line:     line,
	})
	if sev == SeverityError {
		r.TotalErrors++
		r.Valid = false
	} else if sev == SeverityWarning {
		r.TotalWarnings++
	}
}

var (
	sha256Regex      = regexp.MustCompile(`^sha256:[a-fA-F0-9]{64}$`)
	actorRegex       = regexp.MustCompile(`^([^<]+<[^>]+@[\w\.-]+>|https?://[^\s]+|[a-zA-Z0-9_\-\.]+/[a-zA-Z0-9_\-\.]+|(agent|user|process|human|team|did):[a-zA-Z0-9_\-\.@/:]+)$`)
	isoDurationRegex = regexp.MustCompile(`^P(?:\d+Y)?(?:\d+M)?(?:\d+W)?(?:\d+D)?(?:T(?:\d+H)?(?:\d+M)?(?:\d+S)?)?$`)
	uriSchemeRegex   = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+\-.]*):`)

	validPolicies = map[string]bool{
		"allow_all":      true,
		"zero_microdata": true,
		"deny":           true,
	}
	validContractTypes = map[string]bool{
		"datapackage":  true,
		"frictionless": true,
		"dcat":         true,
		"openapi":      true,
		"asyncapi":     true,
		"cwl":          true,
		"cli_tool":     true,
		"json_schema":  true,
		"sdmx":         true,
		"ddi":          true,
		"iso19115":     true,
		"stac":         true,
		"graphql":      true,
		"sparql":       true,
		"flight_sql":   true,
		"odrl":         true,
		"opa":          true,
		"dpv":          true,
		"owl-cli":      true,
		"okf-cli":      true,
		"owl":          true,
		"rdf":          true,
		"ckan":         true,
		"schema-org":   true,
	}
	validStatusMap = map[string]bool{
		"draft":      true,
		"proposed":   true,
		"active":     true,
		"deprecated": true,
		"retired":    true,
		"superseded": true,
		"stable":     true,
		"verified":   true,
		"refuted":    true,
	}
)

type StringList []string

func (s *StringList) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.SequenceNode {
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}
		*s = list
		return nil
	}
	if value.Kind == yaml.ScalarNode {
		var raw string
		if err := value.Decode(&raw); err != nil {
			return err
		}
		var list []string
		for _, part := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				list = append(list, trimmed)
			}
		}
		*s = list
		return nil
	}
	if value.Kind == yaml.MappingNode {
		var m map[string]interface{}
		if err := value.Decode(&m); err == nil {
			var list []string
			for _, v := range m {
				switch tv := v.(type) {
				case string:
					if trimmed := strings.TrimSpace(tv); trimmed != "" {
						list = append(list, trimmed)
					}
				case []interface{}:
					for _, item := range tv {
						if strItem, ok := item.(string); ok && strings.TrimSpace(strItem) != "" {
							list = append(list, strings.TrimSpace(strItem))
						}
					}
				}
			}
			*s = list
			return nil
		}
	}
	return nil
}

type VerificationList []VerificationRecord

func (v *VerificationList) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.SequenceNode {
		var list []VerificationRecord
		if err := value.Decode(&list); err != nil {
			return err
		}
		*v = list
		return nil
	}
	if value.Kind == yaml.MappingNode {
		var single VerificationRecord
		if err := value.Decode(&single); err != nil {
			return err
		}
		*v = []VerificationRecord{single}
		return nil
	}
	return nil
}

type RelationSpec struct {
	Rel    string `yaml:"rel" json:"rel"`       // derived_from, supersedes, foreign_key, references, in_catalog
	Target string `yaml:"target" json:"target"` // Path or URI
}

type ContractSpec struct {
	Type       string                 `yaml:"type" json:"type"`
	Path       string                 `yaml:"path" json:"path"`
	Ref        string                 `yaml:"ref" json:"ref"`
	Binary     string                 `yaml:"binary,omitempty" json:"binary,omitempty"`
	Subcommand string                 `yaml:"subcommand,omitempty" json:"subcommand,omitempty"`
	Action     string                 `yaml:"action,omitempty" json:"action,omitempty"`
	Inputs     []CLIInputParam        `yaml:"inputs,omitempty" json:"inputs,omitempty"`
	Outputs    *CLIOutputSpec         `yaml:"outputs,omitempty" json:"outputs,omitempty"`
	Inline     map[string]interface{} `yaml:"inline" json:"inline"`
}

type LineageSpec struct {
	Source          []interface{}        `yaml:"source" json:"source"`
	Sources         []interface{}        `yaml:"sources" json:"sources"`
	Transformations []TransformationSpec `yaml:"transformations" json:"transformations"`
	Version         string               `yaml:"version" json:"version"`
	UpdatedAt       string               `yaml:"updated_at" json:"updated_at"`
}

type TransformationSpec struct {
	Step string `yaml:"step" json:"step"`
	Tool string `yaml:"tool" json:"tool"`
	Hash string `yaml:"hash" json:"hash"`
}

type ConceptFrontmatter struct {
	Type         string                            `yaml:"type"`
	Title        string                            `yaml:"title"`
	Description  string                            `yaml:"description"`
	Resource     string                            `yaml:"resource"`
	License      string                            `yaml:"license"`
	Nature       string                            `yaml:"nature"`
	Tags         StringList                        `yaml:"tags"`
	Timestamp    string                            `yaml:"timestamp"`
	Status       string                            `yaml:"status"`
	Supersedes   string                            `yaml:"supersedes"`
	SupersededBy string                            `yaml:"superseded_by"`
	StaleAfter   string                            `yaml:"stale_after"`
	Sources      []interface{}                     `yaml:"sources"`
	Relations    []RelationSpec                    `yaml:"relations"`
	Generated    *GeneratedSpec                    `yaml:"generated"`
	Verified     VerificationList                  `yaml:"verified"`
	Freshness    *FreshnessSpec                    `yaml:"freshness"`
	SKOS         StringList                        `yaml:"skos"`
	ExactMatch   StringList                        `yaml:"exact_match"`
	CloseMatch   StringList                        `yaml:"close_match"`
	Broader      StringList                        `yaml:"broader"`
	Dimensions   StringList                        `yaml:"dimensions"`
	Contracts    []ContractSpec                    `yaml:"contracts"`
	Lineage      *LineageSpec                      `yaml:"lineage"`
	Policy       interface{}                       `yaml:"policy"`
	Policies     []PolicySpec                      `yaml:"policies"`
	Signatures   []Signature                       `yaml:"signatures"`
	Extras       map[string]map[string]interface{} `yaml:"_extras"`
	Extra        map[string]interface{}            `yaml:",inline"`
}

func parseFlexibleTimestamp(ts string) bool {
	_, ok := ParseFlexibleTimestamp(ts)
	return ok
}

// ValidateRemoteURLScheme enforces OE6 (§14.5): remote URI references must use http:// or https://
// (allowing sovereign okf:// / odkf:// / datamesh:// triads where appropriate), rejecting file://, ftp://, gopher://, javascript:, data:.
func ValidateRemoteURLScheme(rawRef string, allowSovereignTriad bool) (hasExplicitScheme bool, err error) {
	trimmed := strings.TrimSpace(rawRef)
	if trimmed == "" {
		return false, nil
	}
	m := uriSchemeRegex.FindStringSubmatch(trimmed)
	if len(m) < 2 {
		return false, nil
	}
	scheme := strings.ToLower(m[1])
	// Exclude Windows drive letters ("c:\...") or bare colon triads ("bolivia:censo:votos" without "://")
	if !strings.Contains(trimmed, "://") && scheme != "javascript" && scheme != "data" && scheme != "mailto" && scheme != "file" && scheme != "gopher" && scheme != "ftp" {
		return false, nil
	}
	switch scheme {
	case "http", "https":
		return true, nil
	case "okf", "odkf", "datamesh":
		if allowSovereignTriad {
			return true, nil
		}
		return true, fmt.Errorf("scheme '%s://' is not permitted in direct HTTP reference '%s'", scheme, trimmed)
	default:
		return true, fmt.Errorf("disallowed URI scheme '%s:' in '%s' (only http:// and https:// are permitted)", scheme, trimmed)
	}
}

// ResolveBundleRoot walks upward from startPath to find the enclosing OKF bundle root
// (marked by index.md, okf.yaml, or .git), falling back to the directory of startPath.
func ResolveBundleRoot(startPath string) string {
	absPath, err := filepath.Abs(startPath)
	if err != nil {
		absPath = filepath.Clean(startPath)
	}
	dir := absPath
	if info, statErr := os.Stat(absPath); statErr != nil || !info.IsDir() {
		dir = filepath.Dir(absPath)
	}

	curr := dir
	gitFallback := ""
	for depth := 0; depth < 6; depth++ {
		if _, err := os.Stat(filepath.Join(curr, "index.md")); err == nil {
			return curr
		}
		if _, err := os.Stat(filepath.Join(curr, "okf.yaml")); err == nil {
			return curr
		}
		if gitFallback == "" {
			if _, err := os.Stat(filepath.Join(curr, ".git")); err == nil {
				gitFallback = curr
			}
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			break
		}
		curr = parent
	}
	if gitFallback != "" {
		return gitFallback
	}
	return dir
}

// IsPathWithinRoot verifies that targetPath stays lexically and (when present) physically
// through symlinks inside rootDir.
func IsPathWithinRoot(rootDir string, targetPath string) bool {
	absRoot, err1 := filepath.Abs(rootDir)
	absTarget, err2 := filepath.Abs(targetPath)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, relErr := filepath.Rel(absRoot, absTarget)
	if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	if evalTarget, err := filepath.EvalSymlinks(absTarget); err == nil {
		evalRoot := absRoot
		if r, errR := filepath.EvalSymlinks(absRoot); errR == nil {
			evalRoot = r
		}
		evalRel, evalRelErr := filepath.Rel(evalRoot, evalTarget)
		if evalRelErr != nil || evalRel == ".." || strings.HasPrefix(evalRel, ".."+string(filepath.Separator)) || filepath.IsAbs(evalRel) {
			return false
		}
	}
	return true
}

func isLocalFilesystemTarget(filePath string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(filePath))
	if trimmed == "" || strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return false
	}
	return true
}

func validateLocalPathContainment(targetRef string, filePath string, report *ValidationReport, missingCode string, label string) bool {
	normSlash := strings.ReplaceAll(strings.TrimSpace(targetRef), "\\", "/")
	if filepath.IsAbs(targetRef) || strings.HasPrefix(normSlash, "/") {
		report.AddIssue("OE7-PATH-TRAVERSAL", SeverityError, fmt.Sprintf("%s '%s' uses an absolute path outside bundle root", label, targetRef), filePath, 1)
		return false
	}
	if !isLocalFilesystemTarget(filePath) {
		for _, seg := range strings.Split(normSlash, "/") {
			if seg == ".." {
				report.AddIssue("OE7-PATH-TRAVERSAL", SeverityError, fmt.Sprintf("%s '%s' contains '..' traversal outside bundle root", label, targetRef), filePath, 1)
				return false
			}
		}
		return true
	}
	baseDir := filepath.Dir(filePath)
	bundleRoot := ResolveBundleRoot(filePath)
	targetFile := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(normSlash)))
	if !IsPathWithinRoot(bundleRoot, targetFile) {
		report.AddIssue("OE7-PATH-TRAVERSAL", SeverityError, fmt.Sprintf("%s '%s' escapes bundle root '%s'", label, targetRef, bundleRoot), filePath, 1)
		return false
	}
	if missingCode != "" {
		if _, err := os.Stat(targetFile); os.IsNotExist(err) {
			report.AddIssue(missingCode, SeverityWarning, fmt.Sprintf("%s '%s' not found at '%s'", label, targetRef, targetFile), filePath, 1)
		}
	}
	return true
}

// ValidateConceptContent validates an in-memory concept string against OKF/ODKF v0.3 rules.
func ValidateConceptContent(content string, filePath string) *ValidationReport {
	report := &ValidationReport{
		Valid:  true,
		Target: filePath,
		Issues: make([]ValidationIssue, 0),
	}

	frontmatterText, _, hasFM := SplitConceptDocument(content)
	if !hasFM {
		lines := strings.Split(content, "\n")
		if len(lines) == 0 || strings.TrimRight(lines[0], "\r \t") != "---" {
			report.AddIssue("PE1-SYNTAX", SeverityError, "Document must begin with YAML frontmatter delimiter '---'", filePath, 1)
		} else {
			report.AddIssue("PE1-SYNTAX", SeverityError, "Unclosed YAML frontmatter: missing ending delimiter '---'", filePath, len(lines))
		}
		return report
	}

	var rawMap map[string]interface{}
	if err := yaml.Unmarshal([]byte(frontmatterText), &rawMap); err != nil {
		report.AddIssue("RULE-01-YAML", SeverityError, fmt.Sprintf("YAML frontmatter parse error: %v", err), filePath, 1)
		return report
	}
	normMap := NormalizeW3CFrontmatterMap(rawMap)
	normYAML, err := yaml.Marshal(NormalizeYAMLValue(normMap))
	if err != nil {
		report.AddIssue("RULE-01-YAML", SeverityError, fmt.Sprintf("YAML frontmatter normalization error: %v", err), filePath, 1)
		return report
	}

	var fm ConceptFrontmatter
	if err := yaml.Unmarshal(normYAML, &fm); err != nil {
		report.AddIssue("RULE-01-YAML", SeverityError, fmt.Sprintf("YAML frontmatter decode error: %v", err), filePath, 1)
		return report
	}

	// RULE-02 / PE2: Mandatory type
	if strings.TrimSpace(fm.Type) == "" {
		report.AddIssue("PE2-TYPE-REQUIRED", SeverityError, "Field 'type' is required in concept frontmatter", filePath, 1)
	}

	// OE6 on sources (handles strings and mapping entries {resource, url, ref})
	checkSourceURI := func(rawVal string, label string) {
		if _, sErr := ValidateRemoteURLScheme(rawVal, true); sErr != nil {
			report.AddIssue("OE6-INVALID-SCHEME", SeverityError, fmt.Sprintf("%s: %v", label, sErr), filePath, 1)
		}
	}
	for idx, src := range fm.Sources {
		switch sv := src.(type) {
		case string:
			checkSourceURI(sv, fmt.Sprintf("sources[%d]", idx))
		case map[string]interface{}:
			for _, k := range []string{"resource", "url", "ref"} {
				if strVal, ok := sv[k].(string); ok && strings.TrimSpace(strVal) != "" {
					checkSourceURI(strVal, fmt.Sprintf("sources[%d].%s", idx, k))
				}
			}
		}
	}

	// RULE-03: Semantic Anchors
	normType := strings.ToLower(strings.TrimSpace(fm.Type))
	isDataset := normType == "dataset" || normType == "dcat:dataset"
	if isDataset && len(fm.SKOS) == 0 {
		report.AddIssue("RULE-03-SKOS-MISSING", SeverityWarning, "Dataset concept should define at least one ontological anchor in 'skos'", filePath, 1)
	}
	for _, s := range fm.SKOS {
		u, err := url.ParseRequestURI(s)
		if err != nil || u.Scheme == "" || u.Host == "" {
			report.AddIssue("RULE-03-SKOS-INVALID", SeverityError, fmt.Sprintf("Invalid URI in skos anchor: '%s'", s), filePath, 1)
		} else if _, sErr := ValidateRemoteURLScheme(s, false); sErr != nil {
			report.AddIssue("OE6-INVALID-SCHEME", SeverityError, fmt.Sprintf("skos anchor: %v", sErr), filePath, 1)
		}
	}

	// RULE-04 / PE4: Syntactic & Meta-Specification Contracts
	if isDataset && len(fm.Contracts) == 0 {
		report.AddIssue("PE4-CONTRACT-MISSING", SeverityWarning, "Dataset concept defines no syntactic contract in 'contracts'", filePath, 1)
	}
	for idx, c := range fm.Contracts {
		if strings.TrimSpace(c.Type) == "" {
			report.AddIssue("PE4-CONTRACT-TYPE", SeverityError, fmt.Sprintf("Contract[%d] is missing 'type'", idx), filePath, 1)
		} else if !validContractTypes[strings.ToLower(strings.TrimSpace(c.Type))] {
			report.AddIssue("PE4-CONTRACT-UNKNOWN", SeverityInfo, fmt.Sprintf("Contract[%d] uses custom/extensible specification type '%s'", idx, c.Type), filePath, 1)
		}

		cPath := strings.TrimSpace(c.Path)
		cRef := strings.TrimSpace(c.Ref)

		if strings.HasPrefix(cPath, "http://") || strings.HasPrefix(cPath, "https://") {
			report.AddIssue("PE4-REMOTE-IN-PATH", SeverityWarning, fmt.Sprintf("Contract[%d] places remote URL '%s' in 'path'; use 'ref' for remote HTTP/HTTPS URIs", idx, cPath), filePath, 1)
		}
		if cPath != "" {
			if hasScheme, sErr := ValidateRemoteURLScheme(cPath, false); sErr != nil {
				report.AddIssue("OE6-INVALID-SCHEME", SeverityError, fmt.Sprintf("Contract[%d].path: %v", idx, sErr), filePath, 1)
			} else if !hasScheme {
				validateLocalPathContainment(cPath, filePath, report, "PE4-CONTRACT-LOCAL-NOT-FOUND", "Local contract path")
			}
		}
		if cRef != "" {
			if hasScheme, sErr := ValidateRemoteURLScheme(cRef, true); sErr != nil {
				report.AddIssue("OE6-INVALID-SCHEME", SeverityError, fmt.Sprintf("Contract[%d].ref: %v", idx, sErr), filePath, 1)
			} else if !hasScheme {
				validateLocalPathContainment(cRef, filePath, report, "PE4-CONTRACT-LOCAL-NOT-FOUND", "Local contract ref")
			}
		}

		if cPath == "" && cRef == "" && len(c.Inline) == 0 && strings.TrimSpace(c.Binary) == "" && len(c.Inputs) == 0 {
			report.AddIssue("PE4-CONTRACT-PATH", SeverityError, fmt.Sprintf("Contract[%d] must specify 'path', 'ref', 'inline', or 'binary'", idx), filePath, 1)
		}
	}

	// RULE-05 / PE5 & OE7: Cryptographic Hash Integrity & Tool Containment
	if fm.Lineage != nil {
		for idx, t := range fm.Lineage.Transformations {
			toolPath := strings.TrimSpace(t.Tool)
			if toolPath != "" && (strings.Contains(toolPath, "/") || strings.Contains(toolPath, "\\") || strings.Contains(toolPath, "..")) {
				if hasScheme, sErr := ValidateRemoteURLScheme(toolPath, false); sErr != nil {
					report.AddIssue("OE6-INVALID-SCHEME", SeverityError, fmt.Sprintf("Transformation[%d].tool: %v", idx, sErr), filePath, 1)
					continue
				} else if !hasScheme {
					if !validateLocalPathContainment(toolPath, filePath, report, "", fmt.Sprintf("Transformation[%d].tool", idx)) {
						continue
					}
				}
			}

			if strings.TrimSpace(t.Hash) != "" {
				if !sha256Regex.MatchString(strings.TrimSpace(t.Hash)) {
					report.AddIssue("PE5-HASH-FORMAT", SeverityError, fmt.Sprintf("Transformation[%d] hash '%s' does not match format 'sha256:<hex64>'", idx, t.Hash), filePath, 1)
				} else if toolPath != "" && isLocalFilesystemTarget(filePath) {
					if !validateLocalPathContainment(toolPath, filePath, report, "", fmt.Sprintf("Transformation[%d].tool", idx)) {
						continue
					}
					baseDir := filepath.Dir(filePath)
					toolFile := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(toolPath)))
					if fi, err := os.Stat(toolFile); err == nil && !fi.IsDir() {
						computed, err := computeFileSHA256(toolFile)
						if err == nil {
							expected := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t.Hash), "sha256:"))
							if computed != expected {
								report.AddIssue("PE5-HASH-MISMATCH", SeverityError, fmt.Sprintf("Computed SHA-256 ('%s') of tool '%s' does not match declared hash ('%s')", computed, t.Tool, expected), filePath, 1)
							}
						}
					}
				}
			}
		}
	}

	// RULE-06: Policy Governance (Shorthand Profiles & External W3C ODRL / DPV / Meta-Spec Policies)
	validatePolicyEntry := func(p PolicySpec, label string) {
		if strings.TrimSpace(p.Profile) != "" {
			pNorm := strings.ToLower(strings.TrimSpace(p.Profile))
			if !validPolicies[pNorm] && !strings.Contains(pNorm, "://") && !strings.HasPrefix(pNorm, "urn:") {
				report.AddIssue("RULE-06-POLICY-INVALID", SeverityError, fmt.Sprintf("%s profile '%s' is invalid. Must be allow_all, zero_microdata, deny, or a policy URI", label, p.Profile), filePath, 1)
			}
		}
		pPath := strings.TrimSpace(p.Path)
		pRef := strings.TrimSpace(p.Ref)
		if strings.TrimSpace(p.Type) == "" && strings.TrimSpace(p.Profile) == "" && pPath == "" && pRef == "" && len(p.Rules) == 0 && len(p.Inline) == 0 {
			report.AddIssue("RULE-06-POLICY-EMPTY", SeverityError, fmt.Sprintf("%s must define 'type', 'profile', 'path', 'ref', 'rules', or 'inline'", label), filePath, 1)
		}
		if pPath != "" {
			if hasScheme, sErr := ValidateRemoteURLScheme(pPath, false); sErr != nil {
				report.AddIssue("OE6-INVALID-SCHEME", SeverityError, fmt.Sprintf("%s.path: %v", label, sErr), filePath, 1)
			} else if !hasScheme {
				validateLocalPathContainment(pPath, filePath, report, "RULE-06-POLICY-LOCAL-NOT-FOUND", "Local policy path")
			}
		}
		if pRef != "" {
			if hasScheme, sErr := ValidateRemoteURLScheme(pRef, true); sErr != nil {
				report.AddIssue("OE6-INVALID-SCHEME", SeverityError, fmt.Sprintf("%s.ref: %v", label, sErr), filePath, 1)
			} else if !hasScheme {
				validateLocalPathContainment(pRef, filePath, report, "RULE-06-POLICY-LOCAL-NOT-FOUND", "Local policy ref")
			}
		}
	}

	if fm.Policy != nil {
		switch pv := fm.Policy.(type) {
		case string:
			trimmed := strings.TrimSpace(pv)
			if trimmed != "" {
				pNorm := strings.ToLower(trimmed)
				isURI := strings.Contains(pNorm, "://") || strings.HasPrefix(pNorm, "urn:") || strings.HasPrefix(pNorm, "{")
				if !validPolicies[pNorm] && !isURI {
					report.AddIssue("RULE-06-POLICY-INVALID", SeverityError, fmt.Sprintf("Policy '%s' is invalid. Must be allow_all, zero_microdata, deny, a policy URI, or a structured policy specification", pv), filePath, 1)
				}
			}
		case map[string]interface{}:
			rawBytes, err := yaml.Marshal(pv)
			if err == nil {
				if _, oErr := ParseODRLToGranularPolicy(rawBytes); oErr != nil {
					var ps PolicySpec
					if err := yaml.Unmarshal(rawBytes, &ps); err == nil {
						validatePolicyEntry(ps, "policy")
					}
				}
			}
		case []interface{}:
			rawBytes, err := yaml.Marshal(pv)
			if err == nil {
				var psList []PolicySpec
				if err := yaml.Unmarshal(rawBytes, &psList); err == nil {
					for i, ps := range psList {
						validatePolicyEntry(ps, fmt.Sprintf("policy[%d]", i))
					}
				}
			}
		}
	}
	for idx, ps := range fm.Policies {
		validatePolicyEntry(ps, fmt.Sprintf("policies[%d]", idx))
	}

	// RULE-09: Actor Format (§7)
	if fm.Generated != nil && strings.TrimSpace(fm.Generated.By) != "" {
		if !actorRegex.MatchString(strings.TrimSpace(fm.Generated.By)) {
			report.AddIssue("RULE-09-ACTOR-FORMAT", SeverityWarning, fmt.Sprintf("generated.by '%s' does not match actor format ('Name <email>', URL, or actor URI prefix)", fm.Generated.By), filePath, 1)
		}
	}
	for idx, v := range fm.Verified {
		if strings.TrimSpace(v.By) != "" && !actorRegex.MatchString(strings.TrimSpace(v.By)) {
			report.AddIssue("RULE-09-ACTOR-FORMAT", SeverityWarning, fmt.Sprintf("verified[%d].by '%s' does not match actor format ('Name <email>', URL, or actor URI prefix)", idx, v.By), filePath, 1)
		}
	}
	for idx, sig := range fm.Signatures {
		if strings.TrimSpace(sig.Signer) != "" && !actorRegex.MatchString(strings.TrimSpace(sig.Signer)) {
			report.AddIssue("RULE-09-ACTOR-FORMAT", SeverityWarning, fmt.Sprintf("signatures[%d].signer '%s' does not match actor format ('Name <email>', URL, or actor URI prefix)", idx, sig.Signer), filePath, 1)
		}
	}

	// Cryptographic Signature Verification (W3C eddsa-jcs-2022 / §7 / §14.2)
	if len(fm.Signatures) > 0 {
		sigErrs := VerifyConceptSignatures(content, fm.Signatures)
		for _, sErr := range sigErrs {
			report.AddIssue("PE5-SIGNATURE-INVALID", SeverityError, sErr.Error(), filePath, 1)
		}
	}

	// RULE-10: Status Enum & Superseded (§5.4)
	if strings.TrimSpace(fm.Status) != "" {
		stNorm := strings.ToLower(strings.TrimSpace(fm.Status))
		if !validStatusMap[stNorm] {
			report.AddIssue("RULE-10-STATUS-UNKNOWN", SeverityWarning, fmt.Sprintf("status '%s' is not in canonical enum (draft, proposed, active, stable, deprecated, retired, superseded)", fm.Status), filePath, 1)
		}
		if stNorm == "superseded" && strings.TrimSpace(fm.SupersededBy) == "" {
			report.AddIssue("RULE-10-SUPERSEDED-TARGET", SeverityError, "Concept marked as 'superseded' MUST define 'superseded_by' with target path or URI", filePath, 1)
		}
	}

	// RULE-11: ISO 8601 Timestamps & Durations (§5.2, §5.5)
	if strings.TrimSpace(fm.StaleAfter) != "" && !parseFlexibleTimestamp(fm.StaleAfter) {
		report.AddIssue("RULE-11-EXPIRES-SYNTAX", SeverityWarning, fmt.Sprintf("stale_after '%s' must be a valid ISO 8601 date or timestamp", fm.StaleAfter), filePath, 1)
	}
	if fm.Freshness != nil {
		if strings.TrimSpace(fm.Freshness.Cadence) != "" {
			if !isoDurationRegex.MatchString(strings.TrimSpace(fm.Freshness.Cadence)) {
				report.AddIssue("RULE-11-CADENCE-SYNTAX", SeverityWarning, fmt.Sprintf("freshness.cadence '%s' must follow ISO 8601 duration format (e.g. P1D, P1W, P1M)", fm.Freshness.Cadence), filePath, 1)
			}
		}
		if strings.TrimSpace(fm.Freshness.Expires) != "" && !parseFlexibleTimestamp(fm.Freshness.Expires) {
			report.AddIssue("RULE-11-EXPIRES-SYNTAX", SeverityWarning, fmt.Sprintf("freshness.expires '%s' must be a valid ISO 8601 date or timestamp", fm.Freshness.Expires), filePath, 1)
		}
	}
	if fm.Generated != nil && strings.TrimSpace(fm.Generated.At) != "" && !parseFlexibleTimestamp(fm.Generated.At) {
		report.AddIssue("RULE-11-GENERATED-AT-SYNTAX", SeverityWarning, fmt.Sprintf("generated.at '%s' must be a valid ISO 8601 timestamp", fm.Generated.At), filePath, 1)
	}
	for idx, v := range fm.Verified {
		if strings.TrimSpace(v.At) != "" && !parseFlexibleTimestamp(v.At) {
			report.AddIssue("RULE-11-VERIFIED-AT-SYNTAX", SeverityWarning, fmt.Sprintf("verified[%d].at '%s' must be a valid ISO 8601 timestamp", idx, v.At), filePath, 1)
		}
	}
	for idx, sig := range fm.Signatures {
		if strings.TrimSpace(sig.SignedAt) != "" && !parseFlexibleTimestamp(sig.SignedAt) {
			report.AddIssue("RULE-11-SIGNED-AT-SYNTAX", SeverityWarning, fmt.Sprintf("signatures[%d].signed_at '%s' must be a valid ISO 8601 timestamp", idx, sig.SignedAt), filePath, 1)
		}
	}

	if strings.TrimSpace(fm.Timestamp) != "" && !parseFlexibleTimestamp(fm.Timestamp) {
		report.AddIssue("RULE-01-TIMESTAMP", SeverityWarning, fmt.Sprintf("Timestamp '%s' does not follow ISO 8601", fm.Timestamp), filePath, 1)
	}

	return report
}

// ValidateTriad validates canonical triad addressing syntax across all 6 forms supported by ParseTriad,
// while rejecting prohibited schemes (such as file://) under OE6 / RULE-08.
func ValidateTriad(triad string) *ValidationReport {
	report := &ValidationReport{
		Valid:  true,
		Target: triad,
		Issues: make([]ValidationIssue, 0),
	}

	clean := unwrapOuterQuotes(triad)
	if clean == "" {
		report.AddIssue("RULE-08-TRIAD-SYNTAX", SeverityError, "Triad cannot be empty", "", 0)
		return report
	}
	if _, sErr := ValidateRemoteURLScheme(clean, true); sErr != nil {
		report.AddIssue("RULE-08-TRIAD-SYNTAX", SeverityError, sErr.Error(), "", 0)
		return report
	}
	if _, err := ParseTriad(clean); err != nil {
		report.AddIssue("RULE-08-TRIAD-SYNTAX", SeverityError, fmt.Sprintf("Triad '%s' does not match canonical OKF triad forms: %v", clean, err), "", 0)
	}

	return report
}

// ValidateBundle recursively validates an OKF/ODKF bundle directory, checking all concepts and detecting cyclic references.
func ValidateBundle(bundleDir string) (*ValidationReport, error) {
	report := &ValidationReport{
		Valid:  true,
		Target: bundleDir,
		Issues: make([]ValidationIssue, 0),
	}

	info, err := os.Stat(bundleDir)
	if err != nil {
		return nil, fmt.Errorf("bundle directory error: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("target '%s' is not a directory", bundleDir)
	}

	conceptContents := make(map[string]string)
	conceptCount := 0

	err = filepath.Walk(bundleDir, func(path string, fi os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if fi.IsDir() {
			return nil
		}

		baseName := fi.Name()
		if !strings.HasSuffix(strings.ToLower(baseName), ".md") {
			return nil
		}
		// Repository/package README.md files inside bundle directories are exempt from concept validation
		if strings.EqualFold(baseName, "readme.md") {
			return nil
		}

		contentBytes, err := os.ReadFile(path)
		if err != nil {
			report.AddIssue("IO-READ-ERROR", SeverityError, fmt.Sprintf("Could not read file: %v", err), path, 0)
			return nil
		}
		content := string(contentBytes)

		// Check reserved files: index.md and log.md (case-insensitive)
		if strings.EqualFold(baseName, "index.md") || strings.EqualFold(baseName, "log.md") {
			if fmText, _, ok := SplitConceptDocument(content); ok {
				var fm ConceptFrontmatter
				_ = yaml.Unmarshal([]byte(fmText), &fm)
				if fm.Type == "dataset" || fm.Type == "service" {
					report.AddIssue("PE3-RESERVED-FILE", SeverityWarning, fmt.Sprintf("Reserved file '%s' defines a concept type '%s'", baseName, fm.Type), path, 1)
				}
				if strings.EqualFold(baseName, "index.md") && strings.TrimSpace(fm.Type) != "" {
					conceptCount++
					conceptContents[path] = content
					docReport := ValidateConceptContent(content, path)
					if !docReport.Valid {
						report.Valid = false
					}
					report.TotalErrors += docReport.TotalErrors
					report.TotalWarnings += docReport.TotalWarnings
					report.Issues = append(report.Issues, docReport.Issues...)
				}
			}
			return nil
		}

		conceptCount++
		conceptContents[path] = content

		docReport := ValidateConceptContent(content, path)
		if !docReport.Valid {
			report.Valid = false
		}
		report.TotalErrors += docReport.TotalErrors
		report.TotalWarnings += docReport.TotalWarnings
		report.Issues = append(report.Issues, docReport.Issues...)

		return nil
	})

	if err != nil {
		return nil, err
	}

	if conceptCount == 0 {
		report.AddIssue("RULE-07-EMPTY-BUNDLE", SeverityError, "Bundle directory contains no concept markdown (.md) documents", bundleDir, 0)
		return report, nil
	}

	navGraph := make(map[string][]string)
	dagGraph := make(map[string][]string)
	for path, content := range conceptContents {
		fmText, body, hasFM := SplitConceptDocument(content)
		for _, rawHref := range ExtractMarkdownLinkTargets(body) {
			if cleanTarget, _, _, ok := ResolveBundleMarkdownLink(bundleDir, path, rawHref); ok {
				if _, exists := conceptContents[cleanTarget]; exists && cleanTarget != path {
					navGraph[path] = append(navGraph[path], cleanTarget)
				}
			}
		}

		if hasFM {
			var fm ConceptFrontmatter
			if err := yaml.Unmarshal([]byte(fmText), &fm); err == nil {
				addDAGEdge := func(ref string) {
					if cleanTarget, _, _, ok := ResolveBundleMarkdownLink(bundleDir, path, ref); ok {
						if _, exists := conceptContents[cleanTarget]; exists && cleanTarget != path {
							dagGraph[path] = append(dagGraph[path], cleanTarget)
						}
					}
				}
				addDAGEdge(fm.Supersedes)
				addDAGEdge(fm.SupersededBy)
				for _, rel := range fm.Relations {
					rNorm := strings.ToLower(strings.TrimSpace(rel.Rel))
					if rNorm == "derived_from" || rNorm == "supersedes" || rNorm == "in_catalog" || rNorm == "dcat:incatalog" {
						addDAGEdge(rel.Target)
					}
				}
			}
		}
	}

	for _, cycle := range DetectGraphCycles(dagGraph) {
		names := make([]string, len(cycle))
		for i, p := range cycle {
			names[i] = filepath.Base(p)
		}
		report.AddIssue("RULE-12-DAG-CYCLE", SeverityError, fmt.Sprintf("Acyclic DAG violation (lineage/supersession cycle) detected between concepts: %s", strings.Join(names, " -> ")), cycle[0], 1)
	}
	for _, cycle := range DetectGraphCycles(navGraph) {
		names := make([]string, len(cycle))
		for i, p := range cycle {
			names[i] = filepath.Base(p)
		}
		report.AddIssue("RULE-12-CIRCULAR-REFERENCE", SeverityWarning, fmt.Sprintf("Circular dependency detected between concepts: %s", strings.Join(names, " -> ")), cycle[0], 1)
	}

	return report, nil
}

func computeFileSHA256(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ToJSON serializes report to JSON string.
func (r *ValidationReport) ToJSON() (string, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}
