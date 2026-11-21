package domain

import (
	"testing"
)

func TestEvaluateQueryAccess_AllowAll(t *testing.T) {
	decision := EvaluateQueryAccess("allow_all", UserIdentity{Role: "public"}, "SELECT * FROM 'censo'")
	if !decision.Allowed {
		t.Fatalf("expected allowed=true for allow_all, got false with reason %s", decision.Reason)
	}
}

func TestEvaluateQueryAccess_ZeroMicrodata_RejectsSelectStar(t *testing.T) {
	decision := EvaluateQueryAccess("zero_microdata", UserIdentity{Role: "public"}, "SELECT * FROM 'censo'")
	if decision.Allowed {
		t.Fatalf("expected allowed=false for SELECT * on zero_microdata")
	}
	if decision.Policy != PolicyZeroMicrodata {
		t.Fatalf("expected policy=zero_microdata, got %s", decision.Policy)
	}
}

func TestEvaluateQueryAccess_ZeroMicrodata_AllowsAggregations(t *testing.T) {
	// Grouped query without HAVING COUNT(*) >= 5 must be rejected under default zero_microdata min_group_size=5
	missingHaving := EvaluateQueryAccess("zero_microdata", UserIdentity{Role: "public"}, "SELECT departamento, COUNT(*) FROM 'censo' GROUP BY departamento")
	if missingHaving.Allowed {
		t.Fatalf("expected grouped query missing HAVING COUNT(*) >= 5 to be rejected on zero_microdata")
	}

	decision := EvaluateQueryAccess("zero_microdata", UserIdentity{Role: "public"}, "SELECT departamento, COUNT(*) FROM 'censo' GROUP BY departamento HAVING COUNT(*) >= 5")
	if !decision.Allowed {
		t.Fatalf("expected allowed=true for COUNT/GROUP BY/HAVING>=5 query, got false with reason %s", decision.Reason)
	}
	if len(decision.GrantedPermissions) != 1 || decision.GrantedPermissions[0] != PermissionReadAggregate {
		t.Fatalf("expected granted=[read_aggregate], got %v", decision.GrantedPermissions)
	}
}

func TestEvaluateQueryAccess_ZeroMicrodata_AllowsPrivilegedAnalyst(t *testing.T) {
	decision := EvaluateQueryAccess("zero_microdata", UserIdentity{Role: "analyst", TrustTier: "human-reviewed"}, "SELECT * FROM 'censo'")
	if !decision.Allowed {
		t.Fatalf("expected allowed=true for authorized analyst, got false: %s", decision.Reason)
	}
}

func TestEvaluateQueryAccess_Deny(t *testing.T) {
	decisionPublic := EvaluateQueryAccess("deny", UserIdentity{Role: "public"}, "SELECT 1")
	if decisionPublic.Allowed {
		t.Fatalf("expected deny policy to reject public user")
	}

	decisionAdmin := EvaluateQueryAccess("deny", UserIdentity{Role: "admin"}, "SELECT 1")
	if !decisionAdmin.Allowed {
		t.Fatalf("expected deny policy to allow admin user")
	}
}

func TestComputeEffectivePolicy_GranularRules(t *testing.T) {
	policy := GranularPolicy{
		Name: "censo_governance",
		Rules: []PolicyRule{
			{
				ID:            "rule_privacy",
				Description:   "Hide personal IDs and hash email",
				AppliesTo:     []string{"public", "unverified"},
				HiddenColumns: []string{"ci", "nombres"},
				HashedColumns: []string{"email"},
				RowFilters:    []string{"gestion >= 2026"},
				AggregateOnly: true,
			},
			{
				ID:            "rule_admin_all",
				Description:   "Allow all to admin",
				AppliesTo:     []string{"admin"},
				AggregateOnly: false,
			},
		},
	}

	// 1. Public user
	publicIdentity := UserIdentity{ID: "did:github:publicuser", Role: "public", TrustTier: "unverified"}
	profile := ComputeEffectivePolicy(policy, publicIdentity)

	if !profile.Allowed {
		t.Fatalf("expected allowed=true")
	}
	if !profile.AggregateOnly {
		t.Fatalf("expected AggregateOnly=true for public user")
	}
	if len(profile.HiddenColumns) != 2 || profile.HiddenColumns[0] != "ci" {
		t.Fatalf("expected hidden columns [ci, nombres], got %v", profile.HiddenColumns)
	}
	if len(profile.HashedColumns) != 1 || profile.HashedColumns[0] != "email" {
		t.Fatalf("expected hashed columns [email], got %v", profile.HashedColumns)
	}
	if len(profile.RowFilters) != 1 || profile.RowFilters[0] != "gestion >= 2026" {
		t.Fatalf("expected row filters [gestion >= 2026], got %v", profile.RowFilters)
	}
	if profile.UserDID != "did:github:publicuser" {
		t.Fatalf("expected user DID to be preserved")
	}

	// 2. Admin user
	adminIdentity := UserIdentity{ID: "did:github:adminuser", Role: "admin"}
	adminProfile := ComputeEffectivePolicy(policy, adminIdentity)
	if !adminProfile.Allowed {
		t.Fatalf("expected admin to be allowed")
	}
	if adminProfile.AggregateOnly {
		t.Fatalf("expected admin not to be restricted by AggregateOnly")
	}
	if len(adminProfile.HiddenColumns) != 0 {
		t.Fatalf("expected admin to have 0 hidden columns")
	}
}

func TestEvaluateQueryWithProfile_HiddenColumns(t *testing.T) {
	profile := EffectivePolicyProfile{
		Allowed:       true,
		HiddenColumns: []string{"ci", "salario"},
		AggregateOnly: false,
	}

	// Query with hidden column should be rejected
	query := "SELECT ci, departamento FROM censo"
	decision := EvaluateQueryWithProfile(profile, query)
	if decision.Allowed {
		t.Fatalf("expected query referencing hidden column 'ci' to be rejected")
	}

	// Query without hidden column should be allowed
	validQuery := "SELECT departamento, COUNT(*) FROM censo GROUP BY departamento"
	validDecision := EvaluateQueryWithProfile(profile, validQuery)
	if !validDecision.Allowed {
		t.Fatalf("expected query without hidden column to be allowed, got: %s", validDecision.Reason)
	}
}

func TestEvaluateQueryWithProfile_KAnonymityMinGroupSize(t *testing.T) {
	policy := GranularPolicy{
		Name: "censo_k_anonymity",
		Rules: []PolicyRule{
			{
				ID:            "rule_k5",
				Description:   "Enforce k-anonymity min_group_size=5",
				AppliesTo:     []string{"public"},
				AggregateOnly: true,
				MinGroupSize:  5,
				PIIColumns:    []string{"ci_ciudadano"},
			},
		},
	}

	profile := ComputeEffectivePolicy(policy, UserIdentity{Role: "public", TrustTier: "unverified"})

	// 1. Grouped query without HAVING COUNT(*) >= 5 must be rejected (prevents singleton reconstruction)
	qUnsafe := "SELECT municipio, AVG(ingreso) FROM censo WHERE edad = 43 GROUP BY municipio"
	decUnsafe := EvaluateQueryWithProfile(profile, qUnsafe)
	if decUnsafe.Allowed {
		t.Fatalf("expected grouped query without HAVING COUNT(*) >= 5 to be rejected under k-anonymity")
	}

	// 2. Grouped query with HAVING COUNT(*) >= 5 must pass
	qSafe := "SELECT municipio, AVG(ingreso) FROM censo WHERE edad = 43 GROUP BY municipio HAVING COUNT(*) >= 5"
	decSafe := EvaluateQueryWithProfile(profile, qSafe)
	if !decSafe.Allowed {
		t.Fatalf("expected grouped query with HAVING COUNT(*) >= 5 to pass, got reason: %s", decSafe.Reason)
	}

	// 3. Query referencing PII column must be rejected
	qPII := "SELECT COUNT(ci_ciudadano) FROM censo"
	decPII := EvaluateQueryWithProfile(profile, qPII)
	if decPII.Allowed {
		t.Fatalf("expected query touching PII column to be rejected")
	}
}

func TestZeroMicrodata_BlocksWindowStringAggAndUngroupedRawProjections(t *testing.T) {
	bypasses := []string{
		"SELECT ci, COUNT(*) OVER () FROM censo",
		"SELECT COUNT(*), STRING_AGG(ci, ',') FROM censo",
		"SELECT dept, LIST(ci) FROM censo GROUP BY dept HAVING COUNT(*) >= 5",
		"SELECT ci, COUNT(*) FROM censo",
		"WITH cte AS (SELECT ci FROM censo) SELECT COUNT(*) FROM cte",
		"SELECT COUNT(*) FROM (SELECT ci FROM censo) t",
	}
	for _, q := range bypasses {
		dec := EvaluateQueryAccess("zero_microdata", UserIdentity{Role: "public"}, q)
		if dec.Allowed {
			t.Errorf("expected zero_microdata to reject bypass query %q, but it was allowed", q)
		}
	}

	// Legitimate scalar aggregate without GROUP BY still passes
	ok := EvaluateQueryAccess("zero_microdata", UserIdentity{Role: "public"}, "SELECT COUNT(*), SUM(votos) FROM censo")
	if !ok.Allowed {
		t.Errorf("expected legitimate ungrouped scalar aggregate to pass, got reason: %s", ok.Reason)
	}
}

func TestPolicySpec_FailClosedOnUnenforceableConstraints(t *testing.T) {
	// 1. Unknown profile shorthand fails closed
	if _, err := ParseGranularPolicy("custom_enterprise_tier"); err == nil {
		t.Fatal("expected error for unknown policy profile")
	}
	// 2. ODRL differential privacy without DP ledger fails closed
	dpODRL := `{"@type":"Set","permission":{"action":"odrl:aggregate","constraint":{"leftOperand":"dpv:DifferentialPrivacy","operator":"odrl:lteq","rightOperand":0.5}}}`
	if _, err := ParseODRLToGranularPolicy([]byte(dpODRL)); err == nil {
		t.Fatal("expected ErrUnenforceablePolicyConstraint for differential privacy")
	}
	// 3. ODRL unknown leftOperand (dateTime) fails closed
	dtODRL := `{"@type":"Set","permission":{"action":"odrl:read","constraint":{"leftOperand":"odrl:dateTime","operator":"odrl:lt","rightOperand":"2026-12-31"}}}`
	if _, err := ParseODRLToGranularPolicy([]byte(dtODRL)); err == nil {
		t.Fatal("expected ErrUnenforceablePolicyConstraint for unsupported leftOperand odrl:dateTime")
	}
	// 4. ODRL disjunctive 'or' constraint fails closed
	orODRL := `{"@type":"Set","permission":{"action":"odrl:aggregate","constraint":{"or":[{"leftOperand":"dpv:KAnonymity","operator":"odrl:gteq","rightOperand":5}]}}}`
	if _, err := ParseODRLToGranularPolicy([]byte(orODRL)); err == nil {
		t.Fatal("expected ErrUnenforceablePolicyConstraint for disjunctive 'or' constraint")
	}
	// 5. Unsupported PolicySpec.Type fails closed
	if _, err := CompileManifestPolicies(nil, []PolicySpec{{Type: "custom_engine"}}); err == nil {
		t.Fatal("expected ErrUnenforceablePolicyConstraint for unsupported PolicySpec.Type")
	}
}

