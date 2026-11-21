package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/engine"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/manifests"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/usecases"
)

type stubTriadResolver struct {
	policy string
}

func (s stubTriadResolver) ResolveTriad(_ context.Context, triad domain.ResourceTriad) (*domain.ResolvedResource, error) {
	return &domain.ResolvedResource{
		Triad:  triad,
		Format: "csv",
		Policy: s.policy,
	}, nil
}

func TestAPISQL_ZeroMicrodataReturns403ForbiddenJSON(t *testing.T) {
	qUC := usecases.NewQueryDataProductUseCase(
		engine.NewInMemTabularQueryEngine(),
		nil,
		stubTriadResolver{policy: "zero_microdata"},
	)

	mux := NewMux(ServerConfig{
		Port:        "8000",
		Host:        "127.0.0.1",
		EnableProxy: false,
		EnableMcp:   true,
		EnableCors:  true,
	}, Dependencies{
		QueryUC: qUC,
	})

	body := bytes.NewBufferString(`{"query":"SELECT * FROM 'ine:censo:personas'"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/sql", body)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 Forbidden for zero_microdata raw SQL, got %d (%s)", rec.Code, rec.Body.String())
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("expected valid JSON error payload, got %v: %s", err, rec.Body.String())
	}
	if !strings.Contains(payload["error"], "policy") {
		t.Errorf("expected policy violation message, got %q", payload["error"])
	}

	// GET /api/sql must be rejected with 405 Method Not Allowed + Deprecation header
	getReq := httptest.NewRequest(http.MethodGet, "/api/sql?q=SELECT%201", nil)
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET /api/sql, got %d", getRec.Code)
	}
	if getRec.Header().Get("Deprecation") != "true" {
		t.Errorf("expected Deprecation: true header on /api/sql")
	}

	// POST /api/query with unenforceable policy must return 422 Unprocessable Entity
	qUCUnenf := usecases.NewQueryDataProductUseCase(
		engine.NewInMemTabularQueryEngine(),
		nil,
		stubTriadResolver{policy: "unsupported_profile_xyz"},
	)
	mux422 := NewMux(ServerConfig{}, Dependencies{QueryUC: qUCUnenf})
	req422 := httptest.NewRequest(http.MethodPost, "/api/query", bytes.NewBufferString(`{"query":"SELECT COUNT(*) FROM 'ine:censo:personas'"}`))
	rec422 := httptest.NewRecorder()
	mux422.ServeHTTP(rec422, req422)
	if rec422.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected HTTP 422 for unenforceable policy constraint, got %d (%s)", rec422.Code, rec422.Body.String())
	}

	// SafeDialer must reject loopback IP at dial time
	safeClient := NewSafeHTTPClient(0)
	if _, err := safeClient.Get("http://127.0.0.1:1/test"); err == nil || !strings.Contains(err.Error(), "OE6-SAFE-DIAL") {
		t.Errorf("expected OE6-SAFE-DIAL error for loopback target, got %v", err)
	}
}

func TestProxy_DisabledAndSSRFBlocked(t *testing.T) {
	muxDisabled := NewMux(ServerConfig{EnableProxy: false, EnableCors: false}, Dependencies{})
	req := httptest.NewRequest(http.MethodGet, "/proxy?url=http://8.8.8.8/data.csv", nil)
	rec := httptest.NewRecorder()
	muxDisabled.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when proxy disabled, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("expected no CORS header when EnableCors=false, got %q", got)
	}

	muxEnabled := NewMux(ServerConfig{EnableProxy: true, EnableCors: true}, Dependencies{})
	for _, bad := range []string{"file:///etc/passwd", "http://127.0.0.1:8080/secret"} {
		r := httptest.NewRequest(http.MethodGet, "/proxy?url="+bad, nil)
		w := httptest.NewRecorder()
		muxEnabled.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("expected 403 for SSRF/scheme target %q, got %d", bad, w.Code)
		}
	}
}

func TestMCP_TranslateAndDynamicContractTools(t *testing.T) {
	tmpDir := t.TempDir()
	conceptMD := `---
type: dataset
title: Spatial Raster Analysis
description: GDAL/echo CLI contract test
generated: 2026-05-01T00:00:00Z
policy: zero_microdata
contracts:
  - type: okf-cli
    binary: echo
    subcommand: aggregate-stats
    action: odrl:aggregate
    inputs:
      - name: region
        flag: --region
        type: string
        required: true
    outputs:
      format: text
---
# Spatial Raster Analysis
`
	if err := os.WriteFile(filepath.Join(tmpDir, "spatial.md"), []byte(conceptMD), 0644); err != nil {
		t.Fatal(err)
	}

	reader := manifests.NewUnifiedMetadataReader("", 0)
	mux := NewMux(ServerConfig{
		EnableMcp:  true,
		EnableCors: true,
		BundleDir:  tmpDir,
	}, Dependencies{
		TranslateUC: usecases.NewTranslateUseCase(),
		InteractUC:  usecases.NewInteractUseCase(reader),
	})

	// 1. tools/list must include okf_translate_manifest, okf_execute_contract, and dynamic contract_spatial_aggregate_stats
	listReq := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("tools/list returned %d", listRec.Code)
	}
	if !strings.Contains(listRec.Body.String(), "okf_translate_manifest") || !strings.Contains(listRec.Body.String(), "contract_spatial_aggregate_stats") {
		t.Fatalf("expected okf_translate_manifest and contract_spatial_aggregate_stats in tools/list, got: %s", listRec.Body.String())
	}

	// 2. Call dynamic contract tool under zero_microdata (allowed because contract declares action: odrl:aggregate)
	callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"contract_spatial_aggregate_stats","arguments":{"region":"LPZ"}}}`
	callReq := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(callBody))
	callRec := httptest.NewRecorder()
	mux.ServeHTTP(callRec, callReq)
	if !strings.Contains(callRec.Body.String(), "aggregate-stats --region LPZ") {
		t.Fatalf("expected CLI contract output in MCP response, got: %s", callRec.Body.String())
	}

	// 3. Call okf_translate_manifest (CKAN -> OKF Markdown preserving _extras.ckan)
	ckanIn := `{"name":"ipc_mensual","title":"IPC Mensual","notes":"Indice","organization":{"name":"ine_bo"},"private":false}`
	transReqMap := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name": "okf_translate_manifest",
			"arguments": map[string]interface{}{
				"content":       ckanIn,
				"source_format": "ckan",
				"target_format": "okf",
			},
		},
	}
	rawTransReq, _ := json.Marshal(transReqMap)
	transRec := httptest.NewRecorder()
	mux.ServeHTTP(transRec, httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBuffer(rawTransReq)))
	if !strings.Contains(transRec.Body.String(), "_extras:") || !strings.Contains(transRec.Body.String(), "ine_bo") {
		t.Fatalf("expected translated OKF Markdown with _extras.ckan in MCP response, got: %s", transRec.Body.String())
	}
}
