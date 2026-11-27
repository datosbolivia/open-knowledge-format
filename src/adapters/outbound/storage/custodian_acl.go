package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"gopkg.in/yaml.v3"
)

// CustodianACLRule scopes a subject's authorization to optional layers and resource URI patterns.
type CustodianACLRule struct {
	SubjectID string   `yaml:"subject_id" json:"subject_id"`
	Role      string   `yaml:"role" json:"role"`
	Layers    []string `yaml:"layers,omitempty" json:"layers,omitempty"`
	Resources []string `yaml:"resources,omitempty" json:"resources,omitempty"`
}

// FileCustodianACL implements outbound.CustodianACLPort with fail-closed semantics
// loaded from a JSON or YAML policy file.
type FileCustodianACL struct {
	AllowedSubjects map[string]string  `yaml:"allowed_subjects" json:"allowed_subjects"`
	Rules           []CustodianACLRule `yaml:"rules" json:"rules"`
}

// LoadCustodianACLFile loads and validates a JSON/YAML Custodian ACL file.
// Fails closed if the file cannot be read, parsed, or defines zero authorization entries.
func LoadCustodianACLFile(path string) (*FileCustodianACL, error) {
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		return nil, errors.New("custodian ACL file path cannot be empty")
	}
	raw, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("failed reading custodian ACL file %q: %w", cleanPath, err)
	}

	var cfg FileCustodianACL
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("failed parsing custodian ACL file %q: %w", cleanPath, err)
	}

	// Support flat {"subject_id": "role"} JSON/YAML maps as a shorthand when structured keys are absent.
	if len(cfg.AllowedSubjects) == 0 && len(cfg.Rules) == 0 {
		var flat map[string]string
		if err := yaml.Unmarshal(raw, &flat); err == nil && len(flat) > 0 {
			cfg.AllowedSubjects = flat
		}
	}

	normalized := make(map[string]string, len(cfg.AllowedSubjects))
	for k, v := range cfg.AllowedSubjects {
		sid := strings.TrimSpace(k)
		if sid == "" {
			continue
		}
		role := strings.TrimSpace(v)
		if role == "" {
			role = "authorized"
		}
		normalized[sid] = role
	}
	cfg.AllowedSubjects = normalized

	var cleanRules []CustodianACLRule
	for _, r := range cfg.Rules {
		sid := strings.TrimSpace(r.SubjectID)
		if sid == "" {
			continue
		}
		role := strings.TrimSpace(r.Role)
		if role == "" {
			role = "authorized"
		}
		cleanLayers := make([]string, 0, len(r.Layers))
		for _, l := range r.Layers {
			parsed, err := domain.ParseAccessLayer(l)
			if err != nil {
				return nil, fmt.Errorf("invalid layer %q in custodian ACL rule for %q: %w", l, sid, err)
			}
			cleanLayers = append(cleanLayers, string(parsed))
		}
		cleanRules = append(cleanRules, CustodianACLRule{
			SubjectID: sid,
			Role:      role,
			Layers:    cleanLayers,
			Resources: r.Resources,
		})
	}
	cfg.Rules = cleanRules

	if len(cfg.AllowedSubjects) == 0 && len(cfg.Rules) == 0 {
		return nil, fmt.Errorf("custodian ACL file %q contains no authorization rules (fail-closed)", cleanPath)
	}
	return &cfg, nil
}

// Authorize checks whether subjectID is permitted to access resourceURI at layer.
// Always fails closed when the ACL is nil, empty, or lacks a matching rule.
func (a *FileCustodianACL) Authorize(_ context.Context, subjectID, resourceURI string, layer domain.AccessLayer) (string, bool, error) {
	if a == nil || (len(a.AllowedSubjects) == 0 && len(a.Rules) == 0) {
		return "", false, nil
	}
	sid := strings.TrimSpace(subjectID)
	if sid == "" {
		return "", false, nil
	}
	res := strings.TrimSpace(resourceURI)

	for _, rule := range a.Rules {
		if rule.SubjectID != sid && rule.SubjectID != "*" {
			continue
		}
		if len(rule.Layers) > 0 && !containsLayer(rule.Layers, layer) {
			continue
		}
		if len(rule.Resources) > 0 && !matchesResourcePattern(rule.Resources, res) {
			continue
		}
		return rule.Role, true, nil
	}

	if role, ok := a.AllowedSubjects[sid]; ok {
		return role, true, nil
	}
	if role, ok := a.AllowedSubjects["*"]; ok {
		return role, true, nil
	}
	return "", false, nil
}

func containsLayer(allowed []string, target domain.AccessLayer) bool {
	for _, l := range allowed {
		if strings.EqualFold(strings.TrimSpace(l), string(target)) {
			return true
		}
	}
	return false
}

func matchesResourcePattern(patterns []string, resourceURI string) bool {
	if resourceURI == "" {
		return false
	}
	for _, p := range patterns {
		pat := strings.TrimSpace(p)
		if pat == "" {
			continue
		}
		if pat == "*" || pat == resourceURI {
			return true
		}
		if strings.HasSuffix(pat, "*") {
			prefix := strings.TrimSuffix(pat, "*")
			if strings.HasPrefix(resourceURI, prefix) {
				return true
			}
		}
	}
	return false
}
