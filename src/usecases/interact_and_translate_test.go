package usecases

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/engine"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/manifests"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/ports/inbound"
)

func TestInteractUseCase_ZeroMicrodata_AllowsAggregateContract_BlocksReadContract(t *testing.T) {
	bundleDir := t.TempDir()
	nodeMD := `---
type: dcat:Dataset
title: Censo Protegido
policy: zero_microdata
contracts:
  - type: okf-cli
    subcommand: raw_dump
    binary: echo
    action: odrl:read
    inputs:
      - { name: msg, position: 1, type: string, required: true }
  - type: okf-cli
    subcommand: agg_summary
    binary: echo
    action: odrl:aggregate
    inputs:
      - { name: anio, flag: "-n", type: integer, required: true }
---

# Censo
`
	if err := os.WriteFile(filepath.Join(bundleDir, "index.md"), []byte(nodeMD), 0644); err != nil {
		t.Fatalf("write index.md: %v", err)
	}

	reader := manifests.NewUnifiedMetadataReader("", 5*time.Second)
	interactUC := NewInteractUseCase(reader)

	// 1. Public caller invoking odrl:read contract on zero_microdata MUST fail closed
	_, errRead := interactUC.ExecuteContract(context.Background(), inbound.ContractExecutionRequest{
		Target:       bundleDir,
		ContractName: "raw_dump",
		Params:       map[string]string{"msg": "hello"},
	})
	if !errors.Is(errRead, domain.ErrPolicyViolation) {
		t.Fatalf("expected ErrPolicyViolation on odrl:read contract under zero_microdata, got: %v", errRead)
	}

	// 2. Public caller invoking sanctioned odrl:aggregate parameterized contract MUST succeed
	resAgg, errAgg := interactUC.ExecuteContract(context.Background(), inbound.ContractExecutionRequest{
		Target:       bundleDir,
		ContractName: "agg_summary",
		Params:       map[string]string{"anio": "2024"},
	})
	if errAgg != nil {
		t.Fatalf("expected odrl:aggregate contract to succeed, got: %v", errAgg)
	}
	if !strings.Contains(resAgg.Output, "2024") {
		t.Fatalf("expected output containing parameter '2024', got %q", resAgg.Output)
	}

	// 3. Type validation rejects non-integer parameter
	_, errBadType := interactUC.ExecuteContract(context.Background(), inbound.ContractExecutionRequest{
		Target:       bundleDir,
		ContractName: "agg_summary",
		Params:       map[string]string{"anio": "2024; rm -rf /"},
	})
	if errBadType == nil {
		t.Fatalf("expected integer parameter validation to reject non-integer string")
	}
}

func TestQueryDataProductUseCase_ZeroMicrodataFailClosed_And_ZipSlipGuard(t *testing.T) {
	bundleDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(bundleDir, "index.md"), []byte("---\ntype: dcat:Dataset\ntitle: Microdata\npolicy: zero_microdata\n---\n# Microdata\n"), 0644)
	csvPath := filepath.Join(bundleDir, "rows.csv")
	_ = os.WriteFile(csvPath, []byte("ci,ingreso\n123,5000\n"), 0644)

	eng := engine.NewInMemTabularQueryEngine()
	reader := manifests.NewUnifiedMetadataReader("", 5*time.Second)
	queryUC := NewQueryDataProductUseCase(eng, nil, reader)

	// Unprivileged raw Query() must fail closed
	_, errQ := queryUC.Query(context.Background(), domain.QueryRequest{ResourceURI: csvPath})
	if !errors.Is(errQ, domain.ErrPolicyViolation) {
		t.Fatalf("expected ErrPolicyViolation on unprivileged Query() against zero_microdata bundle, got: %v", errQ)
	}

	// Unprivileged ExecuteSQLWithOptions via TableMapping must fail closed
	_, errSQL := queryUC.ExecuteSQLWithOptions(context.Background(), "SELECT * FROM secret", domain.QueryOptions{
		TableMapping: map[string]string{"secret": csvPath},
	})
	if !errors.Is(errSQL, domain.ErrPolicyViolation) {
		t.Fatalf("expected ErrPolicyViolation on unprivileged ExecuteSQLWithOptions, got: %v", errSQL)
	}

	// Trusted analyst identity succeeds
	resOK, errOK := queryUC.Query(context.Background(), domain.QueryRequest{
		ResourceURI:     csvPath,
		TrustedIdentity: &domain.UserIdentity{Role: "analyst", TrustTier: "official"},
	})
	if errOK != nil || resOK.RowCount != 1 {
		t.Fatalf("expected trusted analyst Query() to succeed with 1 row, err=%v res=%+v", errOK, resOK)
	}

	// Zip Slip '#/evil.csv' fragment rejected before prefix trimming
	openDir := t.TempDir()
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	zf, _ := zw.Create("evil.csv")
	_, _ = zf.Write([]byte("x\n1\n"))
	_ = zw.Close()
	zipPath := filepath.Join(openDir, "archive.zip")
	_ = os.WriteFile(zipPath, zbuf.Bytes(), 0644)

	_, errZip := queryUC.Query(context.Background(), domain.QueryRequest{ResourceURI: zipPath + "#/evil.csv"})
	if !errors.Is(errZip, domain.ErrZipSlipViolation) {
		t.Fatalf("expected ErrZipSlipViolation on '#/evil.csv' fragment, got: %v", errZip)
	}
}

func TestAuditAndVisualize_MultiHopCycles_UnquotedTime_And_InternalLinks(t *testing.T) {
	bundleDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(bundleDir, "sub"), 0755)
	_ = os.WriteFile(filepath.Join(bundleDir, "README.md"), []byte("---\n# Readme with HR\n---\nNot a concept.\n"), 0644)
	_ = os.WriteFile(filepath.Join(bundleDir, "a.md"), []byte("---\ntype: Metric\ntitle: Node A\nstale_after: 2020-01-01T00:00:00Z\n---\nSee [B](sub/b.md) and [Ext](https://example.org/doc.md).\n"), 0644)
	_ = os.WriteFile(filepath.Join(bundleDir, "sub", "b.md"), []byte("---\ntype: Metric\ntitle: Node B\n---\nSee [C](/c.md).\n"), 0644)
	_ = os.WriteFile(filepath.Join(bundleDir, "c.md"), []byte("---\ntype: Metric\ntitle: Node C\n---\nSee [A](a.md#top).\n"), 0644)

	auditRep, err := AuditBundle(bundleDir)
	if err != nil {
		t.Fatalf("AuditBundle failed: %v", err)
	}
	if auditRep.BrokenLinks != 0 {
		t.Fatalf("expected 0 broken links (root /c.md and https:// doc.md handled), got %d: %+v", auditRep.BrokenLinks, auditRep.Issues)
	}
	if auditRep.CircularRefs != 1 {
		t.Fatalf("expected 1 multi-hop circular reference (a -> sub/b -> c -> a), got %d: %+v", auditRep.CircularRefs, auditRep.Issues)
	}
	if auditRep.StaleNodes != 1 {
		t.Fatalf("expected 1 stale node (unquoted stale_after), got %d", auditRep.StaleNodes)
	}

	outHTML := filepath.Join(t.TempDir(), "viz.html")
	stats, err := NewVisualizeUseCase().Generate(bundleDir, outHTML, "test")
	if err != nil {
		t.Fatalf("VisualizeUseCase failed: %v", err)
	}
	if stats.ConceptsCount != 3 || stats.EdgesCount != 3 {
		t.Fatalf("expected 3 concepts (README excluded) and 3 edges (including /c.md and sub/b.md), got %+v", stats)
	}
}
