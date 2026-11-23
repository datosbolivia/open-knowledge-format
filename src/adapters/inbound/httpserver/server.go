package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/manifests"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/ports/inbound"
	"github.com/datosbolivia/open-knowledge-format/src/usecases"
)

// ServerConfig defines options for the OKF / DataMesh HTTP, CORS proxy, and MCP server.
type ServerConfig struct {
	Port        string
	Host        string
	EnableProxy bool
	EnableMcp   bool
	EnableCors  bool
	BundleDir   string
}

// Dependencies groups application use cases exposed by the HTTP & MCP server.
type Dependencies struct {
	CatalogUC     *usecases.DiscoverCatalogUseCase
	DataProductUC *usecases.ResolveDataProductUseCase
	QueryUC       *usecases.QueryDataProductUseCase
	TranslateUC   *usecases.TranslateUseCase
	InteractUC    *usecases.InteractUseCase
	SearchUC      *usecases.SearchKnowledgeUseCase
	AppConfig     domain.Config
}

type dynamicContractTool struct {
	ToolName     string
	ConceptPath  string
	ContractName string
	Description  string
	Schema       map[string]interface{}
}

var nonIdentCharsRe = regexp.MustCompile(`[^a-zA-Z0-9_]+`)

func sanitizeToolIdent(raw string) string {
	clean := strings.Trim(nonIdentCharsRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(raw)), "_"), "_")
	if clean == "" {
		return "item"
	}
	return clean
}

func discoverBundleContractTools(bundleDir string) []dynamicContractTool {
	root := strings.TrimSpace(bundleDir)
	if root == "" {
		return nil
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil
	}
	if fi, err := os.Stat(absRoot); err != nil || !fi.IsDir() {
		return nil
	}

	var discovered []dynamicContractTool
	usedNames := make(map[string]bool)

	_ = filepath.WalkDir(absRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && path != absRoot {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.ToLower(filepath.Ext(d.Name())) != ".md" {
			return nil
		}
		rel, rErr := filepath.Rel(absRoot, path)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if domain.IsSystemBundleMarkdown(relSlash) {
			return nil
		}
		rawBytes, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		dp, pErr := domain.ParseOKFMarkdownToDataProduct(string(rawBytes), relSlash)
		if pErr != nil || len(dp.Manifest.Contracts) == 0 {
			return nil
		}
		conceptSlug := sanitizeToolIdent(strings.TrimSuffix(filepath.Base(relSlash), ".md"))
		for idx, c := range dp.Manifest.Contracts {
			ct := strings.ToLower(strings.TrimSpace(c.Type))
			isExec := ct == "okf-cli" || ct == "owl-cli" || ct == "cli_tool" || ct == "openapi" || ct == "http" || ct == "sparql"
			if !isExec {
				continue
			}
			selector := c.Subcommand
			if selector == "" {
				selector = c.Binary
			}
			if selector == "" {
				selector = c.Type
			}
			toolName := fmt.Sprintf("contract_%s_%s", conceptSlug, sanitizeToolIdent(selector))
			if usedNames[toolName] {
				toolName = fmt.Sprintf("%s_%d", toolName, idx+1)
			}
			usedNames[toolName] = true

			props := make(map[string]interface{})
			var required []string
			for _, inp := range c.Inputs {
				pType := "string"
				switch strings.ToLower(strings.TrimSpace(inp.Type)) {
				case "int", "integer":
					pType = "integer"
				case "float", "number", "numeric":
					pType = "number"
				case "bool", "boolean":
					pType = "boolean"
				}
				desc := inp.Description
				if desc == "" {
					desc = fmt.Sprintf("Contract parameter '%s'", inp.Name)
				}
				props[inp.Name] = map[string]interface{}{
					"type":        pType,
					"description": desc,
				}
				if inp.Required {
					required = append(required, inp.Name)
				}
			}
			schema := map[string]interface{}{
				"type":       "object",
				"properties": props,
			}
			if len(required) > 0 {
				schema["required"] = required
			}

			action := c.Action
			if action == "" {
				action = domain.ODRLActionRead
			}
			desc := fmt.Sprintf("Executes %s contract (%s, action=%s) on OKF concept '%s' (%s).",
				c.Type, selector, action, dp.Manifest.Title, relSlash)
			discovered = append(discovered, dynamicContractTool{
				ToolName:     toolName,
				ConceptPath:  path,
				ContractName: selector,
				Description:  desc,
				Schema:       schema,
			})
		}
		return nil
	})

	sort.Slice(discovered, func(i, j int) bool {
		return discovered[i].ToolName < discovered[j].ToolName
	})
	return discovered
}

func setCorsHeadersIfEnabled(w http.ResponseWriter, enabled bool) {
	if !enabled {
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With")
}

func writeJSONError(w http.ResponseWriter, statusCode int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

// NewMux constructs the HTTP ServeMux for REST, CORS proxy, and MCP JSON-RPC 2.0 endpoints.
func NewMux(cfg ServerConfig, deps Dependencies) *http.ServeMux {
	if deps.TranslateUC == nil {
		deps.TranslateUC = usecases.NewTranslateUseCase()
	}
	if deps.InteractUC == nil {
		timeout := deps.AppConfig.Base.Timeout
		if timeout <= 0 {
			timeout = 15 * time.Second
		}
		reader := manifests.NewUnifiedMetadataReader(deps.AppConfig.Base.CatalogURL, timeout)
		deps.InteractUC = usecases.NewInteractUseCase(reader)
	}

	mux := http.NewServeMux()
	grants := newGrantRegistry()

	// 1. Health check
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		setCorsHeadersIfEnabled(w, cfg.EnableCors)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":  "ok",
			"service": "okf-server",
			"version": "0.4.0",
			"time":    time.Now().UTC().Format(time.RFC3339),
		})
	})

	// 1b. Standardized Well-Known Discovery (/.well-known/datamesh.json & /.well-known/okf.json) — RFC-0002 v0.4
	wellKnownHandler := func(w http.ResponseWriter, r *http.Request) {
		setCorsHeadersIfEnabled(w, cfg.EnableCors)
		w.Header().Set("Content-Type", "application/json")
		origin := fmt.Sprintf("http://%s:%s", cfg.Host, cfg.Port)
		if r.Host != "" {
			origin = fmt.Sprintf("http://%s", r.Host)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"schema_version": "0.4.0",
			"protocol":       "OKF/ODKF v0.4",
			"rfc_support":    []string{"RFC-0002"},
			"@context":       domain.OKFLocalContextPath,
			"context_urn":    domain.OKFImplicitContextURI,
			"layers":         []string{"L0", "L1", "L2"},
			"modalities": map[string]interface{}{
				"L0": []string{"static-http-range", "llms-txt", "dcat-jsonld"},
				"L1": []string{"attested-computation", "openapi-3.1", "okf-cli", "mcp-streamable-http"},
				"L2": []string{"governed-sql-post", "ast-allowlist"},
			},
			"catalog": map[string]interface{}{
				"name":         "okf_sovereign_node",
				"title":        "OKF / DataMesh Sovereign Node",
				"type":         "okf",
				"catalog_url":  origin + "/api/catalog",
				"api_endpoint": origin + "/api/query",
				"description":  "W3C-native Open Knowledge Format HTTP, SQL, Translation & MCP Node",
			},
			"auth": map[string]interface{}{
				"type":            "none",
				"required":        false,
				"grants_endpoint": "/okf/v1/grants",
				"receipt_header":  "OKF-Receipt",
				"L0":              map[string]interface{}{"type": "none", "required_loa": "LoA-0"},
				"L1":              map[string]interface{}{"type": "signed-conformant-request", "required_loa": "LoA-1", "schemes": []string{"github-id", "orcid", "ed25519"}},
				"L2":              map[string]interface{}{"type": "signed-conformant-request", "required_loa": "LoA-2", "schemes": []string{"did:web", "mtls-rfc8705", "x509-qes"}},
			},
			"endpoints": map[string]interface{}{
				"catalog": "/api/catalog",
				"search":  "/api/search",
				"query":   "/api/query",
				"sql":     "/api/sql",
				"grants":  "/okf/v1/grants",
				"mcp":     "/mcp",
			},
			"mcp": map[string]interface{}{
				"transport":                       "streamable-http",
				"protocol_version":                "2025-03-26",
				"supports_elicitation":            true,
				"context_isolation_required_layers": []string{"L3"},
			},
			"capabilities": map[string]interface{}{
				"search":          true,
				"search_port":     deps.SearchUC != nil,
				"sql_query":       true,
				"knowledge_graph": true,
				"w3c_translation": true,
				"tool_contracts":  true,
				"layered_access":  true,
				"signed_grants":   true,
				"mcp":             cfg.EnableMcp,
				"proxy":           cfg.EnableProxy,
			},
		})
	}
	mux.HandleFunc("/.well-known/datamesh.json", wellKnownHandler)
	mux.HandleFunc("/.well-known/okf.json", wellKnownHandler)
	mux.HandleFunc(domain.OKFLocalContextPath, func(w http.ResponseWriter, r *http.Request) {
		setCorsHeadersIfEnabled(w, cfg.EnableCors)
		w.Header().Set("Content-Type", "application/ld+json")
		ctxMap := make(map[string]interface{})
		ctxMap["@version"] = 1.1
		for k, v := range domain.W3CStandardNamespaces() {
			ctxMap[k] = v
		}
		ctxMap["type"] = "@type"
		ctxMap["resource"] = "@id"
		ctxMap["id"] = "@id"
		ctxMap["title"] = "dcterms:title"
		ctxMap["description"] = "dcterms:description"
		ctxMap["license"] = "dcterms:license"
		ctxMap["tags"] = "dcat:keyword"
		ctxMap["contracts"] = "dcterms:conformsTo"
		ctxMap["sources"] = "prov:wasDerivedFrom"
		ctxMap["generated"] = "prov:qualifiedGeneration"
		ctxMap["verified"] = "prov:wasAttributedTo"
		ctxMap["policy"] = "odrl:hasPolicy"
		ctxMap["policies"] = "odrl:hasPolicy"
		ctxMap["quality"] = "dqv:hasQualityMeasurement"
		ctxMap["stale_after"] = "okf:staleAfter"
		ctxMap["access_layer"] = "okf:accessLayer"
		ctxMap["exact_match"] = "skos:exactMatch"
		ctxMap["close_match"] = "skos:closeMatch"
		ctxMap["broader"] = "skos:broader"
		ctxMap["spatial"] = "dcterms:spatial"
		ctxMap["temporal"] = "dcterms:temporal"
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"@context": ctxMap})
	})

	// 1c. RFC-0002 Step 1: Signed Policy Adhesion & Ephemeral Grant Issuance (POST /okf/v1/grants)
	mux.HandleFunc("/okf/v1/grants", func(w http.ResponseWriter, r *http.Request) {
		setCorsHeadersIfEnabled(w, cfg.EnableCors)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST, OPTIONS")
			writeJSONError(w, http.StatusMethodNotAllowed, "POST required for /okf/v1/grants")
			return
		}
		var req struct {
			SubjectID     string                       `json:"subject_id"`
			SubjectPubKey string                       `json:"subject_public_key"`
			LoA           domain.LoA                   `json:"loa"`
			AccessLayer   domain.AccessLayer           `json:"access_layer"`
			Adhesion      domain.PolicyAdhesionPayload `json:"adhesion"`
			SignatureHex  string                       `json:"signature"`
			MaxQueries    int                          `json:"max_queries"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
			return
		}
		grant, err := grants.issueGrant(req)
		if err != nil {
			if errors.Is(err, domain.ErrUnenforceablePolicyConstraint) {
				writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
				return
			}
			if errors.Is(err, domain.ErrInsufficientLoA) {
				writeJSONError(w, http.StatusForbidden, err.Error())
				return
			}
			writeJSONError(w, http.StatusUnauthorized, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(grant)
	})

	// 2. CORS Proxy Endpoint (/proxy?url=...)
	mux.HandleFunc("/proxy", func(w http.ResponseWriter, r *http.Request) {
		setCorsHeadersIfEnabled(w, cfg.EnableCors)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		if !cfg.EnableProxy {
			writeJSONError(w, http.StatusForbidden, "CORS proxy endpoint is disabled on this server")
			return
		}

		targetURL := r.URL.Query().Get("url")
		if targetURL == "" {
			writeJSONError(w, http.StatusBadRequest, "Missing 'url' query parameter")
			return
		}

		if _, err := ValidateOutboundURL(targetURL); err != nil {
			writeJSONError(w, http.StatusForbidden, err.Error())
			return
		}

		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, targetURL, nil)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}

		req.Header.Set("User-Agent", "OKF-Sovereign-Proxy/0.4.0 (+https://github.com/open-knowledge-format/open-knowledge-format)")
		client := NewSafeHTTPClient(30 * time.Second)
		resp, err := client.Do(req)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "Proxy request failed: "+err.Error())
			return
		}
		defer resp.Body.Close()

		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})

	// 3. REST API: /api/catalog
	mux.HandleFunc("/api/catalog", func(w http.ResponseWriter, r *http.Request) {
		setCorsHeadersIfEnabled(w, cfg.EnableCors)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		if deps.CatalogUC == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "Catalog discovery service is not configured")
			return
		}

		target := r.URL.Query().Get("url")
		ctx := r.Context()
		var cat *domain.Catalog
		var err error
		if target != "" {
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
				if _, vErr := ValidateOutboundURL(target); vErr != nil {
					writeJSONError(w, http.StatusForbidden, vErr.Error())
					return
				}
			} else if IsForbiddenLocalRef(target) {
				writeJSONError(w, http.StatusForbidden, "Local filesystem paths are not allowed for remote catalog discovery")
				return
			}
			cat, err = deps.CatalogUC.Discover(ctx, target)
		} else {
			cat, err = deps.CatalogUC.DiscoverAll(ctx)
		}

		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cat)
	})

	// 3b. REST API: /api/search (Full-Text & Knowledge Graph SearchPort endpoint)
	mux.HandleFunc("/api/search", func(w http.ResponseWriter, r *http.Request) {
		setCorsHeadersIfEnabled(w, cfg.EnableCors)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		if deps.SearchUC == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "SearchPort service is not configured")
			return
		}
		var q domain.SearchQuery
		switch r.Method {
		case http.MethodGet:
			qp := r.URL.Query()
			q.Query = qp.Get("q")
			if dk := strings.TrimSpace(qp.Get("doc_kind")); dk != "" {
				q.DocKinds = strings.Split(dk, ",")
			}
			if dm := strings.TrimSpace(qp.Get("domain")); dm != "" {
				q.Domains = strings.Split(dm, ",")
			}
			if fb := strings.TrimSpace(qp.Get("facet_by")); fb != "" {
				q.FacetBy = strings.Split(fb, ",")
			}
			if limStr := strings.TrimSpace(qp.Get("limit")); limStr != "" {
				if lim, err := strconv.Atoi(limStr); err == nil {
					q.Limit = lim
				}
			}
		case http.MethodPost:
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				writeJSONError(w, http.StatusBadRequest, "Invalid JSON SearchQuery body")
				return
			}
		default:
			w.Header().Set("Allow", "GET, POST, OPTIONS")
			writeJSONError(w, http.StatusMethodNotAllowed, "GET or POST required for /api/search")
			return
		}
		// Unauthenticated /api/search strictly restricts results to public L0 documents
		q.AllowedLayers = []string{string(domain.LayerL0OpenStatic)}
		res, err := deps.SearchUC.Search(r.Context(), q)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
	})

	// 4. REST API: POST /api/query (canonical) & POST /api/sql (deprecated alias; GET rejected)
	queryHandler := func(isLegacySQL bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			setCorsHeadersIfEnabled(w, cfg.EnableCors)
			if isLegacySQL {
				w.Header().Set("Deprecation", "true")
				w.Header().Set("Link", `</api/query>; rel="successor-version"`)
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusOK)
				return
			}
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", "POST, OPTIONS")
				writeJSONError(w, http.StatusMethodNotAllowed, "GET SQL queries are disabled for security; use POST /api/query with a JSON body")
				return
			}
			if deps.QueryUC == nil {
				writeJSONError(w, http.StatusServiceUnavailable, "Query service is not configured")
				return
			}

			rawBody, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				writeJSONError(w, http.StatusBadRequest, "Failed to read request body")
				return
			}
			var reqBody struct {
				Query       string `json:"query"`
				SQL         string `json:"sql"`
				AccessLayer string `json:"access_layer"`
				GrantID     string `json:"grant_id"`
				ResourceURI string `json:"resource_uri"`
			}
			if err := json.Unmarshal(rawBody, &reqBody); err != nil {
				writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
				return
			}
			q := strings.TrimSpace(reqBody.Query)
			if q == "" {
				q = strings.TrimSpace(reqBody.SQL)
			}
			if q == "" {
				writeJSONError(w, http.StatusBadRequest, "Missing SQL query")
				return
			}

			// RFC-0002 Layered Access enforcement
			layer, lErr := domain.ParseAccessLayer(reqBody.AccessLayer)
			if lErr != nil {
				writeJSONError(w, http.StatusUnprocessableEntity, lErr.Error())
				return
			}
			if layer == domain.LayerL1Attested {
				// OE8-L1-NO-RAW-SQL: free-text SQL is prohibited on L1
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error_code": "L1_RAW_SQL_PROHIBITED",
					"error":      "Free-text SQL is prohibited on L1 resources; invoke a sanctioned attested computation or okf-cli contract.",
				})
				return
			}
			var activeGrant *domain.PolicyGrant
			if layer == domain.LayerL2GovernedSQL || layer == domain.LayerL3CleanRoomG2G {
				grantID := strings.TrimSpace(reqBody.GrantID)
				if grantID == "" {
					grantID = strings.TrimSpace(r.Header.Get("X-OKF-Grant-ID"))
				}
				gObj, gErr := grants.consumeGrant(grantID, layer)
				if gErr != nil {
					if errors.Is(gErr, domain.ErrInsufficientLoA) {
						writeJSONError(w, http.StatusForbidden, gErr.Error())
						return
					}
					writePolicyConsentChallenge(w, reqBody.ResourceURI, layer, "")
					return
				}
				activeGrant = gObj
				if layer == domain.LayerL3CleanRoomG2G {
					w.Header().Set("X-OKF-LLM-Context", "local-only")
				}
			}

			res, err := deps.QueryUC.ExecuteSQL(r.Context(), q)
			if err != nil {
				if errors.Is(err, domain.ErrUnenforceablePolicyConstraint) {
					writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
					return
				}
				if errors.Is(err, domain.ErrPolicyViolation) {
					writeJSONError(w, http.StatusForbidden, err.Error())
					return
				}
				writeJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			respBytes, _ := json.Marshal(res)
			if activeGrant != nil {
				if rcptHeader, rErr := grants.signReceiptHeader(activeGrant, rawBody, respBytes); rErr == nil {
					w.Header().Set("OKF-Receipt", rcptHeader)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(respBytes)
		}
	}
	mux.HandleFunc("/api/query", queryHandler(false))
	mux.HandleFunc("/api/sql", queryHandler(true))

	// 5. Model Context Protocol (MCP) JSON-RPC 2.0 Endpoint (/mcp)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		setCorsHeadersIfEnabled(w, cfg.EnableCors)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		if !cfg.EnableMcp {
			writeJSONError(w, http.StatusForbidden, "MCP endpoint is disabled on this server")
			return
		}

		var rpcReq struct {
			JSONRPC string                 `json:"jsonrpc"`
			ID      interface{}            `json:"id"`
			Method  string                 `json:"method"`
			Params  map[string]interface{} `json:"params"`
		}

		if err := json.NewDecoder(r.Body).Decode(&rpcReq); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"jsonrpc": "2.0",
				"id":      nil,
				"error": map[string]interface{}{
					"code":    -32700,
					"message": "Parse error",
				},
			})
			return
		}

		if rpcReq.ID == nil || rpcReq.Method == "initialized" || strings.HasPrefix(rpcReq.Method, "notifications/") {
			w.WriteHeader(http.StatusAccepted)
			return
		}

		resp := handleMcpRPC(r.Context(), rpcReq.Method, rpcReq.Params, rpcReq.ID, cfg, deps)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	return mux
}

// StartServer boots the HTTP REST, CORS proxy, and JSON-RPC / MCP server.
func StartServer(cfg ServerConfig, deps Dependencies) error {
	mux := NewMux(cfg, deps)
	addr := fmt.Sprintf("%s:%s", cfg.Host, cfg.Port)
	fmt.Fprintf(os.Stdout, "OKF / DataMesh Server listening on http://%s\n", addr)
	fmt.Fprintf(os.Stdout, "  Endpoints:\n")
	fmt.Fprintf(os.Stdout, "  - Health:     http://%s/health\n", addr)
	fmt.Fprintf(os.Stdout, "  - Discovery:  http://%s/.well-known/okf.json\n", addr)
	fmt.Fprintf(os.Stdout, "  - CORS Proxy: http://%s/proxy?url=<target_url> (enabled=%t)\n", addr, cfg.EnableProxy)
	fmt.Fprintf(os.Stdout, "  - REST Cat:   http://%s/api/catalog\n", addr)
	fmt.Fprintf(os.Stdout, "  - REST SQL:   http://%s/api/sql?q=<sql_query>\n", addr)
	fmt.Fprintf(os.Stdout, "  - MCP RPC:    http://%s/mcp (enabled=%t)\n", addr, cfg.EnableMcp)

	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return server.ListenAndServe()
}

func mcpToolTextResult(id interface{}, text string, isError bool) map[string]interface{} {
	return map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"result": map[string]interface{}{
			"isError": isError,
			"content": []map[string]interface{}{
				{"type": "text", "text": text},
			},
		},
	}
}

func handleMcpRPC(
	ctx context.Context,
	method string,
	params map[string]interface{},
	id interface{},
	cfg ServerConfig,
	deps Dependencies,
) map[string]interface{} {
	dynTools := discoverBundleContractTools(cfg.BundleDir)

	switch method {
	case "initialize":
		return map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]interface{}{
				"protocolVersion": "2024-11-05",
				"serverInfo": map[string]interface{}{
					"name":    "okf-sovereign-server",
					"version": "0.3.0",
				},
				"capabilities": map[string]interface{}{
					"tools": map[string]interface{}{},
				},
			},
		}

	case "tools/list":
		tools := []map[string]interface{}{
			{
				"name":        "datamesh_discover_catalogs",
				"description": "Discovers and lists sovereign open data products across configured federated catalogs or a specified llms.txt URL.",
				"inputSchema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"catalog_url": map[string]interface{}{"type": "string", "description": "Optional catalog URL. If omitted, discovers across all configured sovereign catalogs."},
					},
				},
			},
			{
				"name":        "datamesh_search_catalog",
				"description": "Searches data products across sovereign catalogs by keyword matching title, description, or domain.",
				"inputSchema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"keyword":     map[string]interface{}{"type": "string", "description": "Search keyword (e.g. 'elecciones', 'creditos', 'aire')."},
						"catalog_url": map[string]interface{}{"type": "string", "description": "Optional catalog URL to scope search to."},
					},
					"required": []string{"keyword"},
				},
			},
			{
				"name":        "datamesh_get_dataproduct",
				"description": "Resolves an OKF v0.3 W3C-native Data Product manifest and description from a node URI or URL.",
				"inputSchema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"uri": map[string]interface{}{"type": "string", "description": "Data product node URI or HTTP URL."},
					},
					"required": []string{"uri"},
				},
			},
			{
				"name":        "datamesh_query_resource",
				"description": "Queries a tabular CSV/TSV data product resource with column equality filters and row limits.",
				"inputSchema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"resource_uri": map[string]interface{}{"type": "string", "description": "Direct HTTP URL or canonical triad to the tabular resource."},
						"filters":      map[string]interface{}{"type": "object", "description": "Key-value map of column names and filter values."},
						"limit":        map[string]interface{}{"type": "integer", "description": "Maximum number of rows to return."},
					},
					"required": []string{"resource_uri"},
				},
			},
			{
				"name":        "datamesh_sql_query",
				"description": "Executes the supported SQL subset (SELECT cols FROM <triad|csv|tsv> [WHERE col = value AND ...] [LIMIT n]) with canonical triad table names 'catalogo:dataset:resource' or direct CSV/TSV URLs under W3C ODRL 2.2 governance.",
				"inputSchema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"sql_query": map[string]interface{}{"type": "string", "description": "SQL subset query (SELECT cols FROM <triad|csv|tsv> [WHERE ...] [LIMIT n])."},
						"sql":       map[string]interface{}{"type": "string", "description": "Alternative alias for sql_query."},
					},
					"required": []string{"sql_query"},
				},
			},
			{
				"name":        "okf_translate_manifest",
				"description": "Bijectively translates metadata manifests across OKF Markdown, W3C DCAT JSON-LD, CKAN, Frictionless Data Package, STAC, and Schema.org Dataset while preserving foreign attributes in _extras.",
				"inputSchema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"content":       map[string]interface{}{"type": "string", "description": "Raw UTF-8 manifest payload (Markdown, JSON, or YAML)."},
						"source_format": map[string]interface{}{"type": "string", "description": "Optional source format ('auto', 'okf', 'dcat', 'ckan', 'datapackage', 'stac', 'schema-org')."},
						"target_format": map[string]interface{}{"type": "string", "description": "Target standard ('okf', 'dcat', 'ckan', 'datapackage', 'stac', 'schema-org')."},
					},
					"required": []string{"content", "target_format"},
				},
			},
			{
				"name":        "okf_execute_contract",
				"description": "Executes a declarative CLI (okf-cli) or API (openapi/http/sparql) contract declared on an OKF concept under W3C ODRL 2.2 / DPV policy governance.",
				"inputSchema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"target":        map[string]interface{}{"type": "string", "description": "Canonical triad or HTTP(S) URL of the OKF concept."},
						"contract_name": map[string]interface{}{"type": "string", "description": "Optional contract subcommand, binary, or type selector."},
						"params":        map[string]interface{}{"type": "object", "description": "Typed key-value parameter bindings for the contract."},
					},
					"required": []string{"target"},
				},
			},
			{
				"name":        "read_resource",
				"description": "Read remote http(s) dataset resource through SSRF-guarded backend proxy.",
				"inputSchema": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"uri": map[string]interface{}{"type": "string"},
					},
					"required": []string{"uri"},
				},
			},
		}

		for _, dt := range dynTools {
			tools = append(tools, map[string]interface{}{
				"name":        dt.ToolName,
				"description": dt.Description,
				"inputSchema": dt.Schema,
			})
		}

		return map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]interface{}{
				"tools": tools,
			},
		}

	case "tools/call":
		toolName, _ := params["name"].(string)
		args, _ := params["arguments"].(map[string]interface{})
		if args == nil {
			args = make(map[string]interface{})
		}

		if toolName == "datamesh_sql_query" || toolName == "query_sql" {
			if deps.QueryUC == nil {
				return mcpToolTextResult(id, "Query service is not configured", true)
			}
			sqlQ, _ := args["sql_query"].(string)
			if sqlQ == "" {
				sqlQ, _ = args["sql"].(string)
			}
			res, err := deps.QueryUC.ExecuteSQL(ctx, sqlQ)
			if err != nil {
				return mcpToolTextResult(id, fmt.Sprintf("SQL Error: %s", err.Error()), true)
			}
			bytes, _ := json.Marshal(res)
			return mcpToolTextResult(id, string(bytes), false)
		}

		if toolName == "datamesh_discover_catalogs" {
			if deps.CatalogUC == nil {
				return mcpToolTextResult(id, "Catalog service is not configured", true)
			}
			catURL, _ := args["catalog_url"].(string)
			var cat *domain.Catalog
			var err error
			if catURL != "" {
				if _, vErr := ValidateOutboundURL(catURL); vErr != nil {
					return mcpToolTextResult(id, vErr.Error(), true)
				}
				cat, err = deps.CatalogUC.Discover(ctx, catURL)
			} else {
				cat, err = deps.CatalogUC.DiscoverAll(ctx)
			}
			if err != nil {
				return mcpToolTextResult(id, err.Error(), true)
			}
			bytes, _ := json.Marshal(cat)
			return mcpToolTextResult(id, string(bytes), false)
		}

		if toolName == "datamesh_search_catalog" {
			if deps.CatalogUC == nil {
				return mcpToolTextResult(id, "Catalog service is not configured", true)
			}
			keyword, _ := args["keyword"].(string)
			catURL, _ := args["catalog_url"].(string)
			if catURL != "" {
				if _, vErr := ValidateOutboundURL(catURL); vErr != nil {
					return mcpToolTextResult(id, vErr.Error(), true)
				}
			}
			results, err := deps.CatalogUC.Search(ctx, catURL, keyword)
			if err != nil {
				return mcpToolTextResult(id, err.Error(), true)
			}
			bytes, _ := json.Marshal(results)
			return mcpToolTextResult(id, string(bytes), false)
		}

		if toolName == "datamesh_get_dataproduct" {
			if deps.DataProductUC == nil {
				return mcpToolTextResult(id, "DataProduct service is not configured", true)
			}
			uri, _ := args["uri"].(string)
			if !IsRemoteOrTriad(uri) {
				return mcpToolTextResult(id, "Local filesystem paths are not allowed; provide an http(s) URL or a catalog triad.", true)
			}
			if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
				if _, vErr := ValidateOutboundURL(uri); vErr != nil {
					return mcpToolTextResult(id, vErr.Error(), true)
				}
			}
			dp, err := deps.DataProductUC.Resolve(ctx, uri)
			if err != nil {
				return mcpToolTextResult(id, err.Error(), true)
			}
			bytes, _ := json.Marshal(dp)
			return mcpToolTextResult(id, string(bytes), false)
		}

		if toolName == "datamesh_query_resource" {
			if deps.QueryUC == nil {
				return mcpToolTextResult(id, "Query service is not configured", true)
			}
			resURI, _ := args["resource_uri"].(string)
			if !IsRemoteOrTriad(resURI) {
				return mcpToolTextResult(id, "Local filesystem paths are not allowed; provide an http(s) URL or a catalog triad.", true)
			}
			if strings.HasPrefix(resURI, "http://") || strings.HasPrefix(resURI, "https://") {
				if _, err := ValidateOutboundURL(resURI); err != nil {
					return mcpToolTextResult(id, err.Error(), true)
				}
			}
			limit := 0
			if lVal, ok := args["limit"].(float64); ok {
				limit = int(lVal)
			}
			filters := make(map[string]string)
			if fMap, ok := args["filters"].(map[string]interface{}); ok {
				for k, v := range fMap {
					filters[k] = fmt.Sprintf("%v", v)
				}
			}
			qRes, err := deps.QueryUC.Query(ctx, domain.QueryRequest{
				ResourceURI: resURI,
				Filters:     filters,
				Limit:       limit,
			})
			if err != nil {
				return mcpToolTextResult(id, err.Error(), true)
			}
			bytes, _ := json.Marshal(qRes)
			return mcpToolTextResult(id, string(bytes), false)
		}

		if toolName == "okf_translate_manifest" {
			content, _ := args["content"].(string)
			srcFmt, _ := args["source_format"].(string)
			tgtFmt, _ := args["target_format"].(string)
			out, err := deps.TranslateUC.Translate(ctx, []byte(content), inbound.TranslationOptions{
				SourceFormat: srcFmt,
				TargetFormat: tgtFmt,
			})
			if err != nil {
				return mcpToolTextResult(id, err.Error(), true)
			}
			return mcpToolTextResult(id, string(out), false)
		}

		if toolName == "okf_execute_contract" {
			target, _ := args["target"].(string)
			if !IsRemoteOrTriad(target) {
				return mcpToolTextResult(id, "Arbitrary local paths are not allowed in remote MCP calls; use a triad or register bundle contracts.", true)
			}
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
				if _, err := ValidateOutboundURL(target); err != nil {
					return mcpToolTextResult(id, err.Error(), true)
				}
			}
			contractName, _ := args["contract_name"].(string)
			pMap := make(map[string]string)
			if rawParams, ok := args["params"].(map[string]interface{}); ok {
				for k, v := range rawParams {
					pMap[k] = fmt.Sprintf("%v", v)
				}
			}
			res, err := deps.InteractUC.ExecuteContract(ctx, inbound.ContractExecutionRequest{
				Target:       target,
				ContractName: contractName,
				Params:       pMap,
			})
			if err != nil {
				return mcpToolTextResult(id, err.Error(), true)
			}
			bytes, _ := json.Marshal(res)
			return mcpToolTextResult(id, string(bytes), false)
		}

		// Check dynamically projected bundle contract tools
		for _, dt := range dynTools {
			if dt.ToolName == toolName {
				pMap := make(map[string]string)
				for k, v := range args {
					pMap[k] = fmt.Sprintf("%v", v)
				}
				res, err := deps.InteractUC.ExecuteContract(ctx, inbound.ContractExecutionRequest{
					Target:       dt.ConceptPath,
					ContractName: dt.ContractName,
					Params:       pMap,
				})
				if err != nil {
					return mcpToolTextResult(id, err.Error(), true)
				}
				bytes, _ := json.Marshal(res)
				return mcpToolTextResult(id, string(bytes), false)
			}
		}

		if toolName == "read_resource" {
			uri, _ := args["uri"].(string)
			if _, err := ValidateOutboundURL(uri); err != nil {
				return mcpToolTextResult(id, err.Error(), true)
			}
			client := NewSafeHTTPClient(30 * time.Second)
			resp, err := client.Get(uri)
			if err != nil {
				return mcpToolTextResult(id, err.Error(), true)
			}
			defer resp.Body.Close()
			bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
			return mcpToolTextResult(id, string(bodyBytes), false)
		}

		return map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      id,
			"error": map[string]interface{}{
				"code":    -32601,
				"message": fmt.Sprintf("Tool not found: %s", toolName),
			},
		}

	case "ping":
		return map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      id,
			"result":  "pong",
		}

	default:
		return map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      id,
			"error": map[string]interface{}{
				"code":    -32601,
				"message": fmt.Sprintf("Method not found: %s", method),
			},
		}
	}
}
