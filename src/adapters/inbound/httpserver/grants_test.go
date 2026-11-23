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
	if wk["schema_version"] != "0.4.0" {
		t.Fatalf("expected schema_version 0.4.0, got %v", wk["schema_version"])
	}
	if wk["@context"] != domain.OKFLocalContextPath || wk["context_urn"] != domain.OKFImplicitContextURI {
		t.Fatalf("unexpected well-known @context/context_urn: %v / %v", wk["@context"], wk["context_urn"])
	}

	// 1b. Node-local /.well-known/okf-context.jsonld returns 200 application/ld+json with urn:okf:ns:v0.3#
	ctxReq := httptest.NewRequest(http.MethodGet, domain.OKFLocalContextPath, nil)
	ctxRec := httptest.NewRecorder()
	mux.ServeHTTP(ctxRec, ctxReq)
	if ctxRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /.well-known/okf-context.jsonld, got %d", ctxRec.Code)
	}
	var ctxDoc map[string]map[string]interface{}
	if err := json.Unmarshal(ctxRec.Body.Bytes(), &ctxDoc); err != nil || ctxDoc["@context"]["@vocab"] != "urn:okf:ns:v0.3#" {
		t.Fatalf("unexpected okf-context.jsonld body: %s", ctxRec.Body.String())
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

	// 5. Execute L2 POST /api/query with X-OKF-Grant-ID -> 200 OK + signed verifiable OKF-Receipt
	qBody := `{"sql":"SELECT COUNT(*) FROM t","access_layer":"L2","resource_uri":"okf://bo/censo/personas"}`
	qReq := httptest.NewRequest(http.MethodPost, "/api/query", bytes.NewBufferString(qBody))
	qReq.Header.Set("X-OKF-Grant-ID", grant.GrantID)
	qRec := httptest.NewRecorder()
	mux.ServeHTTP(qRec, qReq)
	if qRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with valid grant, got %d: %s", qRec.Code, qRec.Body.String())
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
