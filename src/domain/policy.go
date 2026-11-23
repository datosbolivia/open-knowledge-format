package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// PolicyType represents static access governance policies on datasets or resources.
type PolicyType string

const (
	PolicyAllowAll      PolicyType = "allow_all"
	PolicyZeroMicrodata PolicyType = "zero_microdata"
	PolicyDeny          PolicyType = "deny"
)

// Permission represents specific data access capabilities.
type Permission string

const (
	PermissionReadRaw       Permission = "read_raw"
	PermissionReadAggregate Permission = "read_aggregate"
	PermissionExport        Permission = "export"
	PermissionAdmin         Permission = "admin"
)

// ODRL action URIs / CURIEs per W3C ODRL 2.2 (§14.2, §14.3.2).
const (
	ODRLActionRead      = "odrl:read"
	ODRLActionAggregate = "odrl:aggregate"
	ODRLActionUse       = "odrl:use"
)

// UserIdentity models an authenticated or public caller with cryptographic credentials.
type UserIdentity struct {
	ID        string `json:"id"`
	Role      string `json:"role"`       // public, analyst, auditor, admin
	PublicKey string `json:"public_key"` // ed25519 hex or ssh-ed25519 public key
	Signature string `json:"signature"`  // cryptographic challenge signature
	TrustTier string `json:"trust_tier"` // unverified, machine-confirmed, human-reviewed, official
}

// PolicyDecision encapsulates the access enforcement outcome.
type PolicyDecision struct {
	Allowed            bool         `json:"allowed"`
	Policy             PolicyType   `json:"policy"`
	Reason             string       `json:"reason,omitempty"`
	GrantedPermissions []Permission `json:"granted_permissions"`
	RequiresSignature  bool         `json:"requires_signature"`
}

var (
	// ErrUnenforceablePolicyConstraint indicates a PolicySpec/ODRL/DPV constraint cannot be enforced locally (HTTP 422 fail-closed).
	ErrUnenforceablePolicyConstraint = errors.New("unenforceable policy constraint")

	aggregateFuncRegex    = regexp.MustCompile(`(?i)\b(COUNT|SUM|AVG|MIN|MAX|MEDIAN|STDDEV|VARIANCE|APPROX_COUNT_DISTINCT)\s*\(`)
	groupByRegex          = regexp.MustCompile(`(?i)\bGROUP\s+BY\b`)
	selectStarRegex       = regexp.MustCompile(`(?i)\bSELECT\s+(?:DISTINCT\s+)?\*`)
	windowFuncRegex       = regexp.MustCompile(`(?i)\bOVER\s*\(`)
	microdataLeakAggRegex = regexp.MustCompile(`(?i)\b(STRING_AGG|GROUP_CONCAT|ARRAY_AGG|LIST|LISTAGG|JSON_GROUP_ARRAY|JSON_AGG|FIRST|LAST|ANY_VALUE|ARG_MIN|ARG_MAX)\s*\(`)
	subqueryOrCTERegex    = regexp.MustCompile(`(?i)(?:^\s*WITH\b|\(\s*SELECT\b|\bUNION\b)`)
	selectFromSpanRegex   = regexp.MustCompile(`(?is)\bSELECT\s+(?:DISTINCT\s+)?(.*?)\bFROM\b`)
	pureNumericLitRegex   = regexp.MustCompile(`^\s*[+-]?\d+(?:\.\d+)?(?:\s+AS\s+[a-zA-Z_][a-zA-Z0-9_]*)?\s*$`)
)

func splitTopLevelCommas(exprList string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(exprList); i++ {
		switch exprList[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(exprList[start:i]))
				start = i + 1
			}
		}
	}
	if tail := strings.TrimSpace(exprList[start:]); tail != "" {
		parts = append(parts, tail)
	}
	return parts
}

// ClassifyQueryIntent inspects a SQL statement (after stripping comments and string literals)
// to determine whether it requests aggregate statistics only vs raw row projections.
func ClassifyQueryIntent(sqlQuery string) (isAggregateOnly bool, selectsRawRows bool) {
	sanitized := stripSQLCommentsAndStringLiterals(sqlQuery)
	cleanSQL := strings.TrimSpace(sanitized)
	if cleanSQL == "" {
		return false, true
	}

	if selectStarRegex.MatchString(cleanSQL) ||
		windowFuncRegex.MatchString(cleanSQL) ||
		microdataLeakAggRegex.MatchString(cleanSQL) ||
		subqueryOrCTERegex.MatchString(cleanSQL) {
		return false, true
	}

	hasAggFunc := aggregateFuncRegex.MatchString(cleanSQL)
	hasGroupBy := groupByRegex.MatchString(cleanSQL)

	if !hasAggFunc && !hasGroupBy {
		return false, true
	}

	// Without GROUP BY, every projected SELECT expression must be an allowed scalar aggregate (or pure literal).
	if !hasGroupBy {
		if m := selectFromSpanRegex.FindStringSubmatch(cleanSQL); len(m) >= 2 {
			for _, proj := range splitTopLevelCommas(m[1]) {
				if proj == "" {
					continue
				}
				if !aggregateFuncRegex.MatchString(proj) && !pureNumericLitRegex.MatchString(proj) {
					return false, true
				}
			}
		}
	}

	return true, false
}

// PolicyRule defines a fine-grained access constraint on a dataset, its rows, or specific columns.
// Supports k-anonymity minimum cohort thresholds (W3C DPV dpv:KAnonymity) and differential privacy budgets.
type PolicyRule struct {
	ID            string   `json:"id" yaml:"id"`
	Description   string   `json:"description,omitempty" yaml:"description,omitempty"`
	AppliesTo     []string `json:"applies_to,omitempty" yaml:"applies_to,omitempty"` // Roles or trust tiers affected (e.g. ["public", "unverified"])
	AggregateOnly bool     `json:"aggregate_only,omitempty" yaml:"aggregate_only,omitempty"`
	MinGroupSize  int      `json:"min_group_size,omitempty" yaml:"min_group_size,omitempty"` // k-Anonymity minimum cohort threshold (default 5 for zero_microdata)
	Epsilon       float64  `json:"epsilon,omitempty" yaml:"epsilon,omitempty"`               // Declarative differential privacy budget metadata
	PIIColumns    []string `json:"pii_columns,omitempty" yaml:"pii_columns,omitempty"`       // dpv:PersonalData columns subject to suppression
	HiddenColumns []string `json:"hidden_columns,omitempty" yaml:"hidden_columns,omitempty"`
	HashedColumns []string `json:"hashed_columns,omitempty" yaml:"hashed_columns,omitempty"`
	RowFilters    []string `json:"row_filters,omitempty" yaml:"row_filters,omitempty"`
	DenyAccess    bool     `json:"deny_access,omitempty" yaml:"deny_access,omitempty"`
}

// GranularPolicy represents an extensible policy comprising multiple rules.
type GranularPolicy struct {
	Name  string       `json:"name" yaml:"name"`
	Rules []PolicyRule `json:"rules" yaml:"rules"`
}

// PolicySpec models the meta-specification governance contract per OKF/ODKF v0.3 (§14.2, §14.3).
type PolicySpec struct {
	Type         string                 `json:"type,omitempty" yaml:"type,omitempty"`                   // "odrl", "dpv", "opa", "rego", "xacml", "okf_builtin"
	Profile      string                 `json:"profile,omitempty" yaml:"profile,omitempty"`             // "allow_all", "zero_microdata", "deny", or profile URI
	MinGroupSize int                    `json:"min_group_size,omitempty" yaml:"min_group_size,omitempty"` // Shorthand k-anonymity override
	Path         string                 `json:"path,omitempty" yaml:"path,omitempty"`                   // Local path to policy specification file
	Ref          string                 `json:"ref,omitempty" yaml:"ref,omitempty"`                    // Remote URI to policy specification
	Rules        []PolicyRule           `json:"rules,omitempty" yaml:"rules,omitempty"`                 // Optional inline granular rules
	Inline       map[string]interface{} `json:"inline,omitempty" yaml:"inline,omitempty"`               // Inline W3C ODRL 2.2 / DPV JSON-LD payload
}

// EffectivePolicyProfile is the canonical evaluation IR that applies to a specific caller.
type EffectivePolicyProfile struct {
	DatasetID     string   `json:"dataset_id,omitempty"`
	UserDID       string   `json:"user_did,omitempty"`
	Role          string   `json:"role"`
	TrustTier     string   `json:"trust_tier"`
	Allowed       bool     `json:"allowed"`
	Reason        string   `json:"reason,omitempty"`
	AggregateOnly bool     `json:"aggregate_only"`
	MinGroupSize  int      `json:"min_group_size,omitempty"`
	Epsilon       float64  `json:"epsilon,omitempty"`
	PIIColumns    []string `json:"pii_columns,omitempty"`
	HiddenColumns []string `json:"hidden_columns"`
	HashedColumns []string `json:"hashed_columns"`
	RowFilters    []string `json:"row_filters"`
	ActiveRuleIDs []string `json:"active_rule_ids"`
}

// ParseGranularPolicy parses a JSON/YAML string (including polymorphic W3C ODRL 2.2 + DPV JSON-LD)
// or resolves standard policy shorthand keywords ("allow_all", "zero_microdata", "deny").
func ParseGranularPolicy(policyStr string) (GranularPolicy, error) {
	trimmed := strings.TrimSpace(policyStr)
	if strings.HasPrefix(trimmed, "{") || strings.Contains(trimmed, "permission:") || strings.Contains(trimmed, "prohibition:") {
		odrlGP, oErr := ParseODRLToGranularPolicy([]byte(trimmed))
		if oErr == nil && (len(odrlGP.Rules) > 0 || odrlGP.Name != "") {
			return odrlGP, nil
		}
		if errors.Is(oErr, ErrUnenforceablePolicyConstraint) {
			return GranularPolicy{}, oErr
		}
		var gp GranularPolicy
		if err := json.Unmarshal([]byte(trimmed), &gp); err == nil && (len(gp.Rules) > 0 || gp.Name != "") {
			return gp, nil
		}
		return GranularPolicy{}, fmt.Errorf("%w: %w: invalid structured policy definition", ErrPolicyViolation, ErrUnenforceablePolicyConstraint)
	}

	norm := strings.ToLower(trimmed)
	switch norm {
	case "zero_microdata":
		return GranularPolicy{
			Name: "zero_microdata",
			Rules: []PolicyRule{
				{
					ID:            "rule_zero_microdata",
					Description:   "Zero-microdata protection (W3C ODRL/DPV): raw row access prohibited; k-anonymity min_group_size=5",
					AppliesTo:     []string{"public", "unverified"},
					AggregateOnly: true,
					MinGroupSize:  5,
				},
			},
		}, nil
	case "deny":
		return GranularPolicy{
			Name: "deny",
			Rules: []PolicyRule{
				{
					ID:          "rule_deny_access",
					Description: "General dataset access restriction",
					AppliesTo:   []string{"public", "unverified", "analyst"},
					DenyAccess:  true,
				},
			},
		}, nil
	case "", "allow_all":
		return GranularPolicy{
			Name:  "allow_all",
			Rules: []PolicyRule{},
		}, nil
	default:
		return GranularPolicy{}, fmt.Errorf("%w: %w: unknown policy profile '%s'", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, trimmed)
	}
}

// ParseODRLToGranularPolicy compiles a polymorphic W3C ODRL 2.2 + W3C DPV JSON-LD or YAML policy
// (supporting @graph, Set/Offer/Agreement, singleton or array permission/prohibition/constraint,
// and IRI or CURIE actions/operands) into the single canonical GranularPolicy IR.
func ParseODRLToGranularPolicy(raw []byte) (GranularPolicy, error) {
	var doc map[string]interface{}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return GranularPolicy{}, err
	}
	normAny := NormalizeYAMLValue(doc)
	root, ok := normAny.(map[string]interface{})
	if !ok {
		return GranularPolicy{}, errors.New("ODRL policy must be an object")
	}

	// Detect whether this is actually an ODRL / DPV document
	_, hasPerm := root["permission"]
	_, hasProhib := root["prohibition"]
	_, hasODRLPerm := root["odrl:permission"]
	_, hasODRLProhib := root["odrl:prohibition"]
	_, hasType := root["@type"]
	_, hasGraph := root["@graph"]
	if !hasPerm && !hasProhib && !hasODRLPerm && !hasODRLProhib && !hasType && !hasGraph {
		return GranularPolicy{}, errors.New("not an ODRL document")
	}

	policyNodes := []map[string]interface{}{root}
	if graphSlice, okG := root["@graph"].([]interface{}); okG {
		policyNodes = nil
		for _, item := range graphSlice {
			if m, okM := item.(map[string]interface{}); okM {
				policyNodes = append(policyNodes, m)
			}
		}
	}

	gp := GranularPolicy{
		Name:  firstNonEmptyString(root["uid"], root["@id"], "odrl_policy"),
		Rules: make([]PolicyRule, 0),
	}

	for _, pNode := range policyNodes {
		prohibs := append(asObjectSlice(pNode["prohibition"]), asObjectSlice(pNode["odrl:prohibition"])...)
		for idx, pr := range prohibs {
			rule := PolicyRule{
				ID:          firstNonEmptyString(pr["uid"], fmt.Sprintf("odrl_prohibition_%d", idx)),
				AppliesTo:   extractODRLAssignee(pr),
				Description: "W3C ODRL prohibition rule",
			}
			actions := extractODRLActions(pr["action"])
			targets := extractODRLStrings(pr["target"])
			if cErr := extractODRLConstraints(&rule, pr["constraint"]); cErr != nil {
				return GranularPolicy{}, cErr
			}

			prohibitsRead := false
			prohibitsAll := false
			for _, a := range actions {
				na := normalizeODRLToken(a)
				if na == "read" || na == "select" {
					prohibitsRead = true
				}
				if na == "use" || na == "all" {
					prohibitsAll = true
				}
			}

			if len(targets) > 0 && !isDatasetTarget(targets, pNode) {
				rule.HiddenColumns = appendUniqueStrings(rule.HiddenColumns, targets...)
			} else if prohibitsAll {
				rule.DenyAccess = true
			} else if prohibitsRead {
				rule.AggregateOnly = true
				if rule.MinGroupSize == 0 {
					rule.MinGroupSize = 5
				}
			}
			gp.Rules = append(gp.Rules, rule)
		}

		perms := append(asObjectSlice(pNode["permission"]), asObjectSlice(pNode["odrl:permission"])...)
		for idx, pm := range perms {
			rule := PolicyRule{
				ID:          firstNonEmptyString(pm["uid"], fmt.Sprintf("odrl_permission_%d", idx)),
				AppliesTo:   extractODRLAssignee(pm),
				Description: "W3C ODRL permission constraints",
			}
			actions := extractODRLActions(pm["action"])
			for _, a := range actions {
				if normalizeODRLToken(a) == "aggregate" {
					rule.AggregateOnly = true
				}
			}
			if cErr := extractODRLConstraints(&rule, pm["constraint"]); cErr != nil {
				return GranularPolicy{}, cErr
			}
			duties := append(asObjectSlice(pm["duty"]), asObjectSlice(pm["odrl:duty"])...)
			for _, d := range duties {
				for _, da := range extractODRLActions(d["action"]) {
					nda := normalizeODRLToken(da)
					if nda == "anonymize" || nda == "pseudonymise" {
						rule.HashedColumns = appendUniqueStrings(rule.HashedColumns, extractODRLStrings(d["target"])...)
					} else if nda != "" {
						return GranularPolicy{}, fmt.Errorf("%w: %w: unsupported ODRL duty action '%s'", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, da)
					}
				}
			}
			if rule.AggregateOnly || rule.MinGroupSize > 0 || len(rule.PIIColumns) > 0 || len(rule.HiddenColumns) > 0 || len(rule.HashedColumns) > 0 || len(rule.RowFilters) > 0 {
				gp.Rules = append(gp.Rules, rule)
			}
		}
	}

	return gp, nil
}

// ToODRLJSONLD serializes a GranularPolicy into a W3C ODRL 2.2 + W3C DPV JSON-LD policy document.
func ToODRLJSONLD(gp GranularPolicy, targetURI string) ([]byte, error) {
	if targetURI == "" {
		targetURI = "urn:okf:dataset:" + Slugify(gp.Name)
	}
	var permissions []map[string]interface{}
	var prohibitions []map[string]interface{}

	for _, r := range gp.Rules {
		assignee := interface{}("public")
		if len(r.AppliesTo) == 1 {
			assignee = r.AppliesTo[0]
		} else if len(r.AppliesTo) > 1 {
			assignee = r.AppliesTo
		}

		if r.DenyAccess {
			prohibitions = append(prohibitions, map[string]interface{}{
				"uid":      r.ID,
				"target":   targetURI,
				"assignee": assignee,
				"action":   "odrl:use",
			})
			continue
		}
		if len(r.HiddenColumns) > 0 || len(r.PIIColumns) > 0 {
			cols := appendUniqueStrings(append([]string{}, r.HiddenColumns...), r.PIIColumns...)
			prohibitions = append(prohibitions, map[string]interface{}{
				"uid":      r.ID + "_columns",
				"target":   cols,
				"assignee": assignee,
				"action":   "odrl:read",
			})
		}
		if r.AggregateOnly {
			prohibitions = append(prohibitions, map[string]interface{}{
				"uid":      r.ID + "_no_raw",
				"target":   targetURI,
				"assignee": assignee,
				"action":   "odrl:read",
			})
			minK := r.MinGroupSize
			if minK <= 0 {
				minK = 5
			}
			permissions = append(permissions, map[string]interface{}{
				"uid":      r.ID + "_aggregate",
				"target":   targetURI,
				"assignee": assignee,
				"action":   "odrl:aggregate",
				"constraint": []map[string]interface{}{
					{
						"leftOperand":  "dpv:KAnonymity",
						"operator":     "odrl:gteq",
						"rightOperand": minK,
					},
				},
			})
		}
	}

	doc := map[string]interface{}{
		"@context": []interface{}{
			"http://www.w3.org/ns/odrl.jsonld",
			map[string]string{
				"dpv": "https://w3id.org/dpv#",
				"okf": "urn:okf:ns:v0.4#",
			},
		},
		"@type": "Set",
		"uid":   "urn:okf:policy:" + Slugify(gp.Name),
	}
	if len(permissions) > 0 {
		doc["permission"] = permissions
	}
	if len(prohibitions) > 0 {
		doc["prohibition"] = prohibitions
	}
	return json.MarshalIndent(doc, "", "  ")
}

func asObjectSlice(v interface{}) []map[string]interface{} {
	switch val := v.(type) {
	case map[string]interface{}:
		return []map[string]interface{}{val}
	case []interface{}:
		var out []map[string]interface{}
		for _, item := range val {
			if m, ok := item.(map[string]interface{}); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func extractODRLActions(v interface{}) []string {
	switch val := v.(type) {
	case string:
		return []string{val}
	case map[string]interface{}:
		if id := firstNonEmptyString(val["@id"], val["rdf:value"], val["value"]); id != "" {
			return []string{id}
		}
	case []interface{}:
		var out []string
		for _, item := range val {
			out = append(out, extractODRLActions(item)...)
		}
		return out
	}
	return nil
}

func extractODRLStrings(v interface{}) []string {
	switch val := v.(type) {
	case string:
		if strings.TrimSpace(val) != "" {
			return []string{strings.TrimSpace(val)}
		}
	case []interface{}:
		var out []string
		for _, item := range val {
			out = append(out, extractODRLStrings(item)...)
		}
		return out
	}
	return nil
}

func extractODRLAssignee(ruleMap map[string]interface{}) []string {
	assignees := extractODRLStrings(ruleMap["assignee"])
	if len(assignees) == 0 {
		return []string{"public", "unverified"}
	}
	return assignees
}

func isDatasetTarget(targets []string, pNode map[string]interface{}) bool {
	pTarget := firstNonEmptyString(pNode["target"])
	for _, t := range targets {
		if t == pTarget || strings.Contains(t, "://") || strings.Contains(t, ":") {
			return true
		}
	}
	return false
}

func normalizeODRLToken(s string) string {
	clean := strings.TrimSpace(s)
	for _, prefix := range []string{
		"http://www.w3.org/ns/odrl/2/",
		"https://www.w3.org/ns/odrl/2/",
		"https://w3id.org/dpv#",
		"urn:okf:ns:v0.4#",
		"urn:okf:ns:v0.3#",
		"https://raw.githubusercontent.com/open-knowledge-format/open-knowledge-format/main/ns/v0.3.jsonld#",
		"https://openknowledgeformat.org/ns/v0.3#",
		"odrl:", "dpv:", "okf:",
	} {
		if strings.HasPrefix(strings.ToLower(clean), strings.ToLower(prefix)) {
			clean = clean[len(prefix):]
			break
		}
	}
	return strings.ToLower(clean)
}

func extractODRLConstraints(rule *PolicyRule, raw interface{}) error {
	for _, c := range asObjectSlice(raw) {
		if andList := c["and"]; andList != nil {
			if err := extractODRLConstraints(rule, andList); err != nil {
				return err
			}
		}
		if c["or"] != nil || c["xone"] != nil {
			return fmt.Errorf("%w: %w: disjunctive ODRL logical constraints ('or'/'xone') are not enforceable locally", ErrPolicyViolation, ErrUnenforceablePolicyConstraint)
		}
		opRaw := firstNonEmptyString(c["operator"])
		op := normalizeODRLToken(opRaw)
		switch op {
		case "", "eq", "gteq", "gt", "isanyof", "ispartof", "isallof":
		default:
			return fmt.Errorf("%w: %w: unsupported ODRL constraint operator '%s'", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, opRaw)
		}

		leftRaw := firstNonEmptyString(c["leftOperand"])
		left := normalizeODRLToken(leftRaw)
		right := c["rightOperand"]
		switch left {
		case "":
			continue
		case "kanonymity", "mingroupsize", "min_group_size", "count":
			if n := parseIntValue(right); n > rule.MinGroupSize {
				rule.MinGroupSize = n
			}
		case "differentialprivacy", "epsilon":
			if f := parseFloatValue(right); f > 0 {
				return fmt.Errorf("%w: %w: differential privacy constraint ('%s'=%v) requires dedicated DP budget ledger engine", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, leftRaw, f)
			}
		case "personaldata", "piicolumns", "pii_columns":
			rule.PIIColumns = appendUniqueStrings(rule.PIIColumns, extractODRLStrings(right)...)
		case "hiddencolumns", "hidden_columns":
			rule.HiddenColumns = appendUniqueStrings(rule.HiddenColumns, extractODRLStrings(right)...)
		case "hashedcolumns", "hashed_columns":
			rule.HashedColumns = appendUniqueStrings(rule.HashedColumns, extractODRLStrings(right)...)
		case "rowfilter", "row_filter", "rowfilters":
			rule.RowFilters = appendUniqueStrings(rule.RowFilters, extractODRLStrings(right)...)
		case "role", "trusttier", "trust_tier":
			rule.AppliesTo = appendUniqueStrings(rule.AppliesTo, extractODRLStrings(right)...)
		default:
			return fmt.Errorf("%w: %w: unsupported ODRL/DPV leftOperand '%s'", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, leftRaw)
		}
	}
	return nil
}

func parseIntValue(v interface{}) int {
	switch tv := v.(type) {
	case int:
		return tv
	case int64:
		return int(tv)
	case float64:
		return int(tv)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(tv))
		return n
	default:
		return 0
	}
}

func parseFloatValue(v interface{}) float64 {
	switch tv := v.(type) {
	case float64:
		return tv
	case int:
		return float64(tv)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(tv), 64)
		return f
	default:
		return 0
	}
}

// CompileManifestPolicies combines Manifest.Policy and Manifest.Policies into a single GranularPolicy
// enforcing most-restrictive-wins (deny > zero_microdata > allow_all) and failing closed on unsupported engines.
func CompileManifestPolicies(primary interface{}, specs []PolicySpec) (GranularPolicy, error) {
	combined := GranularPolicy{
		Name:  "combined_manifest_policy",
		Rules: make([]PolicyRule, 0),
	}

	allSpecs := make([]PolicySpec, 0, len(specs)+1)
	if primary != nil {
		switch pv := primary.(type) {
		case string:
			gp, err := ParseGranularPolicy(pv)
			if err != nil {
				return GranularPolicy{}, err
			}
			combined.Rules = append(combined.Rules, gp.Rules...)
		case PolicySpec:
			allSpecs = append(allSpecs, pv)
		default:
			rawB, err := yaml.Marshal(pv)
			if err == nil {
				if odrlGP, oErr := ParseODRLToGranularPolicy(rawB); oErr == nil && len(odrlGP.Rules) > 0 {
					combined.Rules = append(combined.Rules, odrlGP.Rules...)
				} else {
					var ps PolicySpec
					if yaml.Unmarshal(rawB, &ps) == nil {
						allSpecs = append(allSpecs, ps)
					}
				}
			}
		}
	}
	allSpecs = append(allSpecs, specs...)

	for _, ps := range allSpecs {
		pType := strings.ToLower(strings.TrimSpace(ps.Type))
		switch pType {
		case "", "okf_builtin", "odrl", "dpv":
		default:
			return GranularPolicy{}, fmt.Errorf("%w: %w: external or unsupported policy engine '%s'", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, ps.Type)
		}
		if strings.TrimSpace(ps.Profile) != "" {
			gp, err := ParseGranularPolicy(ps.Profile)
			if err != nil {
				return GranularPolicy{}, err
			}
			for i := range gp.Rules {
				if ps.MinGroupSize > gp.Rules[i].MinGroupSize {
					gp.Rules[i].MinGroupSize = ps.MinGroupSize
				}
			}
			combined.Rules = append(combined.Rules, gp.Rules...)
		}
		if len(ps.Rules) > 0 {
			for _, r := range ps.Rules {
				if r.Epsilon > 0 {
					return GranularPolicy{}, fmt.Errorf("%w: %w: rule '%s' declares differential privacy epsilon=%v without DP ledger engine", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, r.ID, r.Epsilon)
				}
			}
			combined.Rules = append(combined.Rules, ps.Rules...)
		}
		if len(ps.Inline) > 0 {
			inlineBytes, err := json.Marshal(ps.Inline)
			if err != nil {
				return GranularPolicy{}, fmt.Errorf("%w: %w: failed serializing inline policy: %v", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, err)
			}
			odrlGP, oErr := ParseODRLToGranularPolicy(inlineBytes)
			if oErr != nil {
				if errors.Is(oErr, ErrUnenforceablePolicyConstraint) {
					return GranularPolicy{}, oErr
				}
				var gp GranularPolicy
				if uErr := json.Unmarshal(inlineBytes, &gp); uErr != nil || (len(gp.Rules) == 0 && gp.Name == "") {
					return GranularPolicy{}, fmt.Errorf("%w: %w: unenforceable inline policy payload: %v", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, oErr)
				}
				combined.Rules = append(combined.Rules, gp.Rules...)
			} else {
				combined.Rules = append(combined.Rules, odrlGP.Rules...)
			}
		}
		if (ps.Path != "" || ps.Ref != "") && len(ps.Inline) == 0 && len(ps.Rules) == 0 && ps.Profile == "" {
			// External path/ref was not hydrated into Inline by the outbound adapter -> fail closed
			return GranularPolicy{}, fmt.Errorf("%w: %w: external policy '%s%s' could not be resolved", ErrPolicyViolation, ErrUnenforceablePolicyConstraint, ps.Path, ps.Ref)
		}
	}

	return combined, nil
}

// ComputeEffectivePolicy evaluates which rules in a policy apply to the specific UserIdentity.
func ComputeEffectivePolicy(policy GranularPolicy, identity UserIdentity) EffectivePolicyProfile {
	profile := EffectivePolicyProfile{
		UserDID:       identity.ID,
		Role:          identity.Role,
		TrustTier:     identity.TrustTier,
		Allowed:       true,
		HiddenColumns: make([]string, 0),
		HashedColumns: make([]string, 0),
		RowFilters:    make([]string, 0),
		ActiveRuleIDs: make([]string, 0),
	}

	normRole := strings.ToLower(strings.TrimSpace(identity.Role))
	if normRole == "" {
		normRole = "public"
	}
	normTrust := strings.ToLower(strings.TrimSpace(identity.TrustTier))
	if normTrust == "" {
		normTrust = "unverified"
	}

	isAdmin := normRole == "admin"
	isPrivileged := isAdmin || normRole == "analyst" || normTrust == "official" || normTrust == "human-reviewed"

	for _, rule := range policy.Rules {
		applies := false
		if len(rule.AppliesTo) == 0 {
			applies = true
		} else {
			for _, target := range rule.AppliesTo {
				nt := strings.ToLower(strings.TrimSpace(target))
				if nt == "all" || nt == "*" || nt == normRole || nt == normTrust {
					applies = true
					break
				}
			}
		}

		if !applies {
			continue
		}

		profile.ActiveRuleIDs = append(profile.ActiveRuleIDs, rule.ID)

		if rule.DenyAccess {
			if !isAdmin {
				profile.Allowed = false
				profile.Reason = fmt.Sprintf("Access denied by rule '%s': %s", rule.ID, rule.Description)
				return profile
			}
		}

		if rule.AggregateOnly && !isPrivileged {
			profile.AggregateOnly = true
		}

		if !isAdmin {
			if rule.AggregateOnly && !isPrivileged {
				if rule.MinGroupSize > profile.MinGroupSize {
					profile.MinGroupSize = rule.MinGroupSize
				}
			} else if !rule.AggregateOnly && rule.MinGroupSize > profile.MinGroupSize {
				profile.MinGroupSize = rule.MinGroupSize
			}
			if rule.Epsilon > 0 && (profile.Epsilon == 0 || rule.Epsilon < profile.Epsilon) {
				profile.Epsilon = rule.Epsilon
			}
			profile.PIIColumns = appendUniqueStrings(profile.PIIColumns, rule.PIIColumns...)
			profile.HiddenColumns = appendUniqueStrings(profile.HiddenColumns, rule.HiddenColumns...)
			profile.HashedColumns = appendUniqueStrings(profile.HashedColumns, rule.HashedColumns...)
			profile.RowFilters = appendUniqueStrings(profile.RowFilters, rule.RowFilters...)
		}
	}

	return profile
}

func appendUniqueStrings(existing []string, items ...string) []string {
	seen := make(map[string]bool, len(existing))
	for _, s := range existing {
		seen[s] = true
	}
	for _, item := range items {
		clean := strings.TrimSpace(item)
		if clean != "" && !seen[clean] {
			existing = append(existing, clean)
			seen[clean] = true
		}
	}
	return existing
}

// EvaluateActionAccess enforces W3C ODRL 2.2 / DPV action-level governance ("odrl:read" vs "odrl:aggregate")
// across parameterized contracts, raw resource queries, and tool dispatch (§14.3.2, §14.5 OE3).
func EvaluateActionAccess(profile EffectivePolicyProfile, action string, requestedCols []string) PolicyDecision {
	if !profile.Allowed {
		return PolicyDecision{
			Allowed: false,
			Policy:  PolicyDeny,
			Reason:  profile.Reason,
		}
	}

	restrictedCols := appendUniqueStrings(append([]string{}, profile.HiddenColumns...), profile.PIIColumns...)
	if len(restrictedCols) > 0 {
		if len(requestedCols) == 0 {
			// Empty projection ("SELECT *" / full row read) exposes restricted columns
			if normalizeODRLToken(action) == "read" {
				return PolicyDecision{
					Allowed: false,
					Policy:  PolicyDeny,
					Reason:  fmt.Sprintf("Unprojected read rejected: dataset restricts columns %v; specify allowed columns or invoke a sanctioned contract.", restrictedCols),
				}
			}
		}
		for _, reqCol := range requestedCols {
			for _, rc := range restrictedCols {
				if strings.EqualFold(strings.TrimSpace(reqCol), strings.TrimSpace(rc)) {
					return PolicyDecision{
						Allowed: false,
						Policy:  PolicyDeny,
						Reason:  fmt.Sprintf("Access rejected: column '%s' is restricted/PII under dataset policy.", rc),
					}
				}
			}
		}
	}

	normAction := normalizeODRLToken(action)
	if profile.AggregateOnly && normAction != "aggregate" {
		return PolicyDecision{
			Allowed:           false,
			Policy:            PolicyZeroMicrodata,
			Reason:            "Dataset governed by 'zero_microdata' (W3C ODRL/DPV): unprivileged raw row reads and unverified free-text SQL are prohibited. Invoke a sanctioned parameterized contract (Attested Computation / okf-cli with action 'odrl:aggregate') or authenticate via trusted credentials.",
			RequiresSignature: true,
		}
	}

	if profile.AggregateOnly {
		return PolicyDecision{
			Allowed:            true,
			Policy:             PolicyZeroMicrodata,
			GrantedPermissions: []Permission{PermissionReadAggregate},
		}
	}

	return PolicyDecision{
		Allowed:            true,
		Policy:             PolicyAllowAll,
		GrantedPermissions: []Permission{PermissionReadAggregate, PermissionReadRaw},
	}
}

// EvaluateQueryWithProfile validates whether an SQL query complies with an EffectivePolicyProfile
// (used by external DuckDB FFI callers via DataMeshEvaluatePolicy). Strips comments and string literals first.
func EvaluateQueryWithProfile(profile EffectivePolicyProfile, sqlQuery string) PolicyDecision {
	if !profile.Allowed {
		return PolicyDecision{
			Allowed: false,
			Policy:  PolicyDeny,
			Reason:  profile.Reason,
		}
	}

	sanitized := stripSQLCommentsAndStringLiterals(sqlQuery)

	restrictedCols := append([]string{}, profile.HiddenColumns...)
	restrictedCols = append(restrictedCols, profile.PIIColumns...)
	if len(restrictedCols) > 0 && selectStarRegex.MatchString(sanitized) {
		return PolicyDecision{
			Allowed: false,
			Policy:  PolicyDeny,
			Reason:  "Query rejected: SELECT * is prohibited when hidden or PII columns are configured.",
		}
	}
	for _, col := range restrictedCols {
		if col == "" {
			continue
		}
		pattern := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(col) + `\b`)
		if pattern.MatchString(sanitized) {
			return PolicyDecision{
				Allowed: false,
				Policy:  PolicyDeny,
				Reason:  fmt.Sprintf("Query rejected: Column '%s' is hidden/restricted or marked as PII for your identity tier.", col),
			}
		}
	}

	if profile.AggregateOnly {
		isAggOnly, selectsRaw := ClassifyQueryIntent(sanitized)
		if !isAggOnly || selectsRaw {
			return PolicyDecision{
				Allowed:           false,
				Policy:            PolicyZeroMicrodata,
				Reason:            "Dataset access restricted under 'zero_microdata' policy. Raw individual row access (e.g. SELECT *) is prohibited. Query must contain statistical aggregations (COUNT, SUM, AVG, MIN, MAX, GROUP BY) or provide authorized digital signature/credentials.",
				RequiresSignature: true,
			}
		}
	}

	if profile.MinGroupSize > 1 && groupByRegex.MatchString(sanitized) {
		// Reject disjunctive HAVING ... OR ... bypasses unless every branch enforces COUNT(*) >= k
		havingIdx := regexp.MustCompile(`(?i)\bHAVING\b`).FindStringIndex(sanitized)
		if havingIdx == nil {
			return PolicyDecision{
				Allowed:           false,
				Policy:            PolicyZeroMicrodata,
				Reason:            fmt.Sprintf("Query rejected under k-anonymity protection (min_group_size=%d): grouped queries must enforce 'HAVING COUNT(*) >= %d' to prevent singleton reconstruction attacks.", profile.MinGroupSize, profile.MinGroupSize),
				RequiresSignature: true,
			}
		}
		havingTail := sanitized[havingIdx[1]:]
		orBranches := regexp.MustCompile(`(?i)\bOR\b`).Split(havingTail, -1)
		havingPattern := regexp.MustCompile(`(?i)\bCOUNT\s*\(\s*(?:\*|1|[a-zA-Z0-9_\.]+)\s*\)\s*>=\s*(\d+)`)
		for _, branch := range orBranches {
			matches := havingPattern.FindStringSubmatch(branch)
			if len(matches) < 2 {
				return PolicyDecision{
					Allowed:           false,
					Policy:            PolicyZeroMicrodata,
					Reason:            fmt.Sprintf("Query rejected under k-anonymity protection (min_group_size=%d): every HAVING branch must enforce 'COUNT(*) >= %d'.", profile.MinGroupSize, profile.MinGroupSize),
					RequiresSignature: true,
				}
			}
			var declaredK int
			_, _ = fmt.Sscanf(matches[1], "%d", &declaredK)
			if declaredK < profile.MinGroupSize {
				return PolicyDecision{
					Allowed:           false,
					Policy:            PolicyZeroMicrodata,
					Reason:            fmt.Sprintf("Query rejected under k-anonymity protection: HAVING COUNT(*) >= %d is below required min_group_size=%d.", declaredK, profile.MinGroupSize),
					RequiresSignature: true,
				}
			}
		}
	}

	return PolicyDecision{
		Allowed:            true,
		Policy:             PolicyAllowAll,
		GrantedPermissions: []Permission{PermissionReadAggregate, PermissionReadRaw},
	}
}

// EvaluateQueryAccess performs unified policy arbitration across Go Core, FFI, and Servers.
func EvaluateQueryAccess(policy string, identity UserIdentity, sqlQuery string) PolicyDecision {
	trimmedPolicy := strings.TrimSpace(policy)
	if strings.HasPrefix(trimmedPolicy, "{") {
		if gp, err := ParseGranularPolicy(trimmedPolicy); err == nil && (len(gp.Rules) > 0 || gp.Name != "") {
			profile := ComputeEffectivePolicy(gp, identity)
			return EvaluateQueryWithProfile(profile, sqlQuery)
		}
	}

	normPolicy := PolicyType(strings.ToLower(trimmedPolicy))
	if normPolicy == "" {
		normPolicy = PolicyAllowAll
	}

	switch normPolicy {
	case PolicyAllowAll:
		return PolicyDecision{
			Allowed:            true,
			Policy:             PolicyAllowAll,
			GrantedPermissions: []Permission{PermissionReadRaw, PermissionReadAggregate, PermissionExport},
		}

	case PolicyDeny:
		if strings.EqualFold(identity.Role, "admin") {
			return PolicyDecision{
				Allowed:            true,
				Policy:             PolicyDeny,
				GrantedPermissions: []Permission{PermissionAdmin, PermissionReadRaw, PermissionReadAggregate},
			}
		}
		return PolicyDecision{
			Allowed:            false,
			Policy:             PolicyDeny,
			Reason:             "Access explicitly denied by 'deny' policy. Requires administrative role.",
			GrantedPermissions: []Permission{},
			RequiresSignature:  true,
		}

	case PolicyZeroMicrodata:
		gp, _ := ParseGranularPolicy("zero_microdata")
		profile := ComputeEffectivePolicy(gp, identity)
		if !profile.AggregateOnly {
			return PolicyDecision{
				Allowed:            true,
				Policy:             PolicyZeroMicrodata,
				GrantedPermissions: []Permission{PermissionReadRaw, PermissionReadAggregate},
			}
		}
		dec := EvaluateQueryWithProfile(profile, sqlQuery)
		if dec.Allowed {
			dec.Policy = PolicyZeroMicrodata
			dec.GrantedPermissions = []Permission{PermissionReadAggregate}
		}
		return dec

	default:
		return PolicyDecision{
			Allowed:            false,
			Policy:             normPolicy,
			Reason:             "Unknown or unsupported policy: " + string(normPolicy),
			GrantedPermissions: []Permission{},
		}
	}
}

// stripSQLCommentsAndStringLiterals removes '--' and '/* ... */' comments and replaces single-quoted
// string literal contents with spaces so SQL keywords inside strings/comments cannot spoof policy checks.
func stripSQLCommentsAndStringLiterals(sql string) string {
	var b strings.Builder
	b.Grow(len(sql))
	n := len(sql)
	for i := 0; i < n; {
		if i+1 < n && sql[i] == '-' && sql[i+1] == '-' {
			i += 2
			for i < n && sql[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
			continue
		}
		if i+1 < n && sql[i] == '/' && sql[i+1] == '*' {
			i += 2
			for i+1 < n && !(sql[i] == '*' && sql[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			b.WriteByte(' ')
			continue
		}
		if sql[i] == '\'' {
			b.WriteString("''")
			i++
			for i < n {
				if sql[i] == '\'' {
					if i+1 < n && sql[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}
		b.WriteByte(sql[i])
		i++
	}
	return b.String()
}

// ErrPolicyViolation represents access rejection due to policy invariants.
var ErrPolicyViolation = errors.New("policy violation: unauthorized query on protected resource")
