package usecases

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAttestComputation_WordBoundaryAndSQLiPrevention(t *testing.T) {
	dir := t.TempDir()
	conceptPath := filepath.Join(dir, "concept.md")
	md := `---
type: dcat:Dataset
title: Attested Revenue
---

` + "```sql\nSELECT @year AS y, @year_id AS yid FROM sales WHERE yr = @year;\n```\n"

	if err := os.WriteFile(conceptPath, []byte(md), 0644); err != nil {
		t.Fatalf("write concept.md: %v", err)
	}

	// @year must NOT collide with @year_id prefix
	verdict, err := AttestComputation(conceptPath, "SELECT 2026 AS y, 99 AS yid FROM sales WHERE yr = 2026;", map[string]string{
		"year":    "2026",
		"year_id": "99",
	})
	if err != nil {
		t.Fatalf("AttestComputation unexpected error: %v", err)
	}
	if verdict.Verdict != "verified" {
		t.Fatalf("expected verified verdict without @year/@year_id collision, got %s: %s", verdict.Verdict, verdict.Reason)
	}

	// Reject SQL injection payload containing ';' or comment sequences
	_, errInject := AttestComputation(conceptPath, "", map[string]string{
		"year":    "2026; DROP TABLE users;--",
		"year_id": "99",
	})
	if errInject == nil {
		t.Fatalf("expected SQL injection in @param to be rejected")
	}
}
