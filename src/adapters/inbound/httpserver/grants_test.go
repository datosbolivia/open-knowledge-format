package httpserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/search"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/usecases"
)

type stubQueryEngine struct{}

func (stubQueryEngine) Name() string                  { return "stub" }
func (stubQueryEngine) SupportsFormat(string) bool    { return true }
func (stubQueryEngine) SupportsCrossFormatJoin() bool { return false }
func (stubQueryEngine) RegisterTable(context.Context, domain.TableBinding) error {
	return nil
}
func (stubQueryEngine) Execute(context.Context, domain.QueryRequest, []byte, string) (*domain.QueryResult, error) {
	return &domain.QueryResult{Columns: []string{"total"}, Rows: [][]interface{}{{42}}, RowCount: 1}, nil
}
func (stubQueryEngine) ExecuteSQL(_ context.Context, _ domain.SQLQueryRequest) (*domain.QueryResult, error) {
	return &domain.QueryResult{
		Columns:  []string{"total"},
		Rows:     [][]interface{}{{42}},
		RowCount: 1,
	}, nil
}

func TestRFC0002_WellKnown_L1Block_428Challenge_GrantAndReceipt(t *testing.T) {
	mux := NewMux(ServerConfig{Host: "127.0.0.1", Port: "8080", EnableMcp: true}, Dependencies{
		QueryUC: usecases.NewQueryDataProductUseCase(stubQueryEngine{}, nil, nil),
	})

	// 1. /.well-known/okf.json advertises v0.4 + RFC-0002 + layers + grants endpoint
	wkReq := httptest.NewRequest(http.MethodGet, "/.well-known/okf.json", nil)
	wkRec := httptest.NewRecorder()
	mux.ServeHTTP(wkRec, wkReq)
	if wkRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /.well-known/okf.json, got %d", wkRec.Code)
	}
	var wk map[string]interface{}
	if err := json.Unmarshal(wkRec.Body.Bytes(), &wk); err != nil {
		t.Fatalf("unmarshal well-known: %v", err)
	}
	if wk["schema_version"] != "0.4.1" {
		t.Fatalf("expected schema_version 0.4.1, got %v", wk["schema_version"])
	}
	if wk["@context"] != domain.OKFLocalContextPath || wk["context_urn"] != domain.OKFImplicitContextURI {
		t.Fatalf("unexpected well-known @context/context_urn: %v / %v", wk["@context"], wk["context_urn"])
	}
	authMap, _ := wk["auth"].(map[string]interface{})
	if authMap == nil || authMap["type"] != "layered" {
		t.Fatalf("expected auth.type == layered, got %v", wk["auth"])
	}
	endpointsMap, _ := wk["endpoints"].(map[string]interface{})
	if endpointsMap == nil || endpointsMap["attest"] != "/api/attest" {
		t.Fatalf("expected endpoints.attest == /api/attest, got %v", wk["endpoints"])
	}

	// 1b. Node-local /.well-known/okf-context.jsonld returns 200 application/ld+json with urn:okf:ns:v0.4#
	ctxReq := httptest.NewRequest(http.MethodGet, domain.OKFLocalContextPath, nil)
	ctxRec := httptest.NewRecorder()
	mux.ServeHTTP(ctxRec, ctxReq)
	if ctxRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /.well-known/okf-context.jsonld, got %d", ctxRec.Code)
	}
	var ctxDoc map[string]map[string]interface{}
	if err := json.Unmarshal(ctxRec.Body.Bytes(), &ctxDoc); err != nil || ctxDoc["@context"]["@vocab"] != "urn:okf:ns:v0.4#" {
		t.Fatalf("unexpected okf-context.jsonld body: %s", ctxRec.Body.String())
	}

	// 1c. POST /api/attest returns 501 L1_ATTEST_NOT_ENABLED
	attReq := httptest.NewRequest(http.MethodPost, "/api/attest", bytes.NewBufferString(`{}`))
	attRec := httptest.NewRecorder()
	mux.ServeHTTP(attRec, attReq)
	if attRec.Code != http.StatusNotImplemented {
		t.Fatalf("expected 501 on /api/attest, got %d: %s", attRec.Code, attRec.Body.String())
	}

	// 2. OE8-L1-NO-RAW-SQL: POST /api/query targeting L1 must fail with 403 L1_RAW_SQL_PROHIBITED
	l1Req := httptest.NewRequest(http.MethodPost, "/api/query", bytes.NewBufferString(`{"sql":"SELECT COUNT(*) FROM t","access_layer":"L1"}`))
	l1Rec := httptest.NewRecorder()
	mux.ServeHTTP(l1Rec, l1Req)
	if l1Rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on L1 raw SQL, got %d: %s", l1Rec.Code, l1Rec.Body.String())
	}

	// 3. L2 query without grant -> 428 Precondition Required (POLICY_CONSENT_REQUIRED)
	l2NoGrant := httptest.NewRequest(http.MethodPost, "/api/query", bytes.NewBufferString(`{"sql":"SELECT COUNT(*) FROM t","access_layer":"L2","resource_uri":"okf://bo/censo/personas"}`))
	l2Rec := httptest.NewRecorder()
	mux.ServeHTTP(l2Rec, l2NoGrant)
	if l2Rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 Precondition Required, got %d: %s", l2Rec.Code, l2Rec.Body.String())
	}
	var challenge domain.PolicyConsentChallenge
	if err := json.Unmarshal(l2Rec.Body.Bytes(), &challenge); err != nil {
		t.Fatalf("unmarshal 428 challenge: %v", err)
	}
	if challenge.ErrorCode != "POLICY_CONSENT_REQUIRED" || challenge.GrantsEndpoint != "/okf/v1/grants" {
		t.Fatalf("unexpected 428 challenge: %+v", challenge)
	}

	// 4. Sign PolicyAdhesionPayload and exchange at POST /okf/v1/grants -> 201 Created
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	adhesion := domain.PolicyAdhesionPayload{
		ResourceURI:     challenge.ResourceURI,
		PolicyJCSSHA256: challenge.PolicyJCSSHA256,
		DPVPurpose:      "dpv:AcademicResearch",
		Nonce:           challenge.Nonce,
		EphemeralPubHex: hex.EncodeToString(pub),
	}
	canonical, err := domain.CanonicalizeJCS(adhesion)
	if err != nil {
		t.Fatalf("CanonicalizeJCS: %v", err)
	}
	digest := sha256.Sum256(canonical)
	sigHex := hex.EncodeToString(ed25519.Sign(priv, digest[:]))

	grantBody, _ := json.Marshal(map[string]interface{}{
		"subject_id":         "did:web:universidad.edu.bo",
		"subject_public_key": hex.EncodeToString(pub),
		"loa":                "LoA-2",
		"access_layer":       "L2",
		"adhesion":           adhesion,
		"signature":          sigHex,
		"max_queries":        5,
	})
	gReq := httptest.NewRequest(http.MethodPost, "/okf/v1/grants", bytes.NewReader(grantBody))
	gRec := httptest.NewRecorder()
	mux.ServeHTTP(gRec, gReq)
	if gRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created from /okf/v1/grants, got %d: %s", gRec.Code, gRec.Body.String())
	}
	var grant domain.PolicyGrant
	if err := json.Unmarshal(gRec.Body.Bytes(), &grant); err != nil {
		t.Fatalf("unmarshal grant: %v", err)
	}
	if grant.CNFThumbprint != domain.ComputeEd25519JKT(pub) {
		t.Fatalf("expected RFC 7638 cnf_jkt %s, got %s", domain.ComputeEd25519JKT(pub), grant.CNFThumbprint)
	}

	// 4b. Replaying same server challenge nonce on /okf/v1/grants MUST be rejected (401)
	gReplayReq := httptest.NewRequest(http.MethodPost, "/okf/v1/grants", bytes.NewReader(grantBody))
	gReplayRec := httptest.NewRecorder()
	mux.ServeHTTP(gReplayRec, gReplayReq)
	if gReplayRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed adhesion nonce, got %d: %s", gReplayRec.Code, gReplayRec.Body.String())
	}

	// 5a. Bare X-OKF-Grant-ID bearer token MUST be rejected on L2 (401)
	qBody := `{"sql":"SELECT COUNT(*) FROM t","access_layer":"L2","resource_uri":"okf://bo/censo/personas"}`
	bareReq := httptest.NewRequest(http.MethodPost, "http://example.com/api/query", bytes.NewBufferString(qBody))
	bareReq.Header.Set("X-OKF-Grant-ID", grant.GrantID)
	bareRec := httptest.NewRecorder()
	mux.ServeHTTP(bareRec, bareReq)
	if bareRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 rejecting bare X-OKF-Grant-ID on L2, got %d: %s", bareRec.Code, bareRec.Body.String())
	}

	// 5b. Execute L2 POST /api/query with RFC 9449 DPoP JWT + RFC 9530 Content-Digest -> 200 OK + OKF-Receipt
	dpopJWT := signTestDPoPJWT(t, pub, priv, http.MethodPost, "http://example.com/api/query", grant.GrantID, "jti-once-1")
	contentDigest := domain.ComputeRFC9530ContentDigest([]byte(qBody))

	qReq := httptest.NewRequest(http.MethodPost, "http://example.com/api/query", bytes.NewBufferString(qBody))
	qReq.Header.Set("Authorization", "DPoP "+grant.GrantID)
	qReq.Header.Set("DPoP", dpopJWT)
	qReq.Header.Set("Content-Digest", contentDigest)
	qRec := httptest.NewRecorder()
	mux.ServeHTTP(qRec, qReq)
	if qRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with valid DPoP grant, got %d: %s", qRec.Code, qRec.Body.String())
	}
	rcptB64 := qRec.Header().Get("OKF-Receipt")
	if rcptB64 == "" {
		t.Fatalf("expected OKF-Receipt header on L2 response")
	}
	rcptJSON, err := base64.RawURLEncoding.DecodeString(rcptB64)
	if err != nil {
		t.Fatalf("decode OKF-Receipt: %v", err)
	}
	var rcpt domain.OKFReceipt
	if err := json.Unmarshal(rcptJSON, &rcpt); err != nil {
		t.Fatalf("unmarshal OKF-Receipt: %v", err)
	}
	if !domain.VerifyOKFReceipt(rcpt) {
		t.Fatalf("OKF-Receipt signature verification failed")
	}
	if rcpt.GrantID != grant.GrantID || !domain.VerifyRFC9530ContentDigest(rcpt.RequestDigest, []byte(qBody)) {
		t.Fatalf("OKF-Receipt digest or grant_id mismatch: %+v", rcpt)
	}

	// 5c. Replaying same DPoP jti MUST be rejected (401)
	replayReq := httptest.NewRequest(http.MethodPost, "http://example.com/api/query", bytes.NewBufferString(qBody))
	replayReq.Header.Set("Authorization", "DPoP "+grant.GrantID)
	replayReq.Header.Set("DPoP", dpopJWT)
	replayReq.Header.Set("Content-Digest", contentDigest)
	replayRec := httptest.NewRecorder()
	mux.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed DPoP jti, got %d: %s", replayRec.Code, replayRec.Body.String())
	}

	// 6. MCP 2025-03-26 session lifecycle (initialize -> Mcp-Session-Id, ping -> {}, DELETE -> 204, bad Origin -> 403)
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"experimental":{"okf":{"context_isolation":true}}}}}`
	initReq := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(initBody))
	initRec := httptest.NewRecorder()
	mux.ServeHTTP(initRec, initReq)
	if initRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on MCP initialize, got %d", initRec.Code)
	}
	sessID := initRec.Header().Get("Mcp-Session-Id")
	if sessID == "" {
		t.Fatalf("expected Mcp-Session-Id response header on MCP initialize")
	}
	var initResp map[string]interface{}
	_ = json.Unmarshal(initRec.Body.Bytes(), &initResp)
	resMap, _ := initResp["result"].(map[string]interface{})
	if resMap["protocolVersion"] != "2025-03-26" {
		t.Fatalf("expected protocolVersion 2025-03-26, got %v", resMap["protocolVersion"])
	}

	pingReq := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
	pingReq.Header.Set("Mcp-Session-Id", sessID)
	pingRec := httptest.NewRecorder()
	mux.ServeHTTP(pingRec, pingReq)
	var pingResp map[string]interface{}
	_ = json.Unmarshal(pingRec.Body.Bytes(), &pingResp)
	if pingMap, ok := pingResp["result"].(map[string]interface{}); !ok || len(pingMap) != 0 {
		t.Fatalf("expected empty object {} for MCP ping result, got %#v", pingResp["result"])
	}

	badOriginReq := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":3,"method":"ping"}`))
	badOriginReq.Header.Set("Origin", "https://evil.example")
	badOriginRec := httptest.NewRecorder()
	mux.ServeHTTP(badOriginRec, badOriginReq)
	if badOriginRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for untrusted MCP Origin, got %d", badOriginRec.Code)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/mcp", nil)
	delReq.Header.Set("Mcp-Session-Id", sessID)
	delRec := httptest.NewRecorder()
	mux.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on DELETE /mcp, got %d", delRec.Code)
	}
}

func signTestDPoPJWT(t *testing.T, pub ed25519.PublicKey, priv ed25519.PrivateKey, method, htu, accessToken, jti string) string {
	t.Helper()
	hdrJSON, _ := json.Marshal(map[string]interface{}{
		"typ": "dpop+jwt",
		"alg": "EdDSA",
		"jwk": map[string]interface{}{
			"kty": "OKP",
			"crv": "Ed25519",
			"x":   base64.RawURLEncoding.EncodeToString(pub),
		},
	})
	tokSum := sha256.Sum256([]byte(accessToken))
	payloadJSON, _ := json.Marshal(map[string]interface{}{
		"jti": jti,
		"htm": method,
		"htu": htu,
		"iat": time.Now().UTC().Unix(),
		"ath": base64.RawURLEncoding.EncodeToString(tokSum[:]),
	})
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(payloadJSON)
	sig := ed25519.Sign(priv, []byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestHTTP_APISearchEndpoint_EnforcesL0Only(t *testing.T) {
	inmem := search.NewInMemSearchAdapter()
	searchUC := usecases.NewSearchKnowledgeUseCase(inmem)
	_, err := searchUC.IndexDocuments(context.Background(), []domain.SearchDocument{
		{ID: "doc-l0", DocKind: "law", Title: "Ley L0 Publica", Content: "Transparencia", AccessLayer: "L0"},
		{ID: "doc-l2", DocKind: "law", Title: "Informe L2 Privado", Content: "Transparencia", AccessLayer: "L2"},
	})
	if err != nil {
		t.Fatalf("IndexDocuments: %v", err)
	}

	mux := NewMux(ServerConfig{Host: "127.0.0.1", Port: "8080"}, Dependencies{
		SearchUC: searchUC,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/search", bytes.NewBufferString(`{"query":"transparencia","allowed_layers":["L0","L2"]}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/search, got %d: %s", rec.Code, rec.Body.String())
	}
	var out domain.SearchResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal SearchResult: %v", err)
	}
	if out.Total != 1 || out.Hits[0].Document.ID != "doc-l0" {
		t.Fatalf("expected unauthenticated /api/search to filter out L2, got %+v", out)
	}
}
