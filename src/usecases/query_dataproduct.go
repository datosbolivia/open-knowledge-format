package usecases

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/ports/outbound"
	"gopkg.in/yaml.v3"
)

// QueryDataProductUseCase orchestrates fetching resource data and executing policy-gated tabular and SQL queries.
type QueryDataProductUseCase struct {
	engine        outbound.QueryEnginePort
	storage       outbound.StoragePort
	triadResolver outbound.TriadResolverPort
	httpClient    *http.Client
}

// NewQueryDataProductUseCase initializes the query use case.
func NewQueryDataProductUseCase(
	engine outbound.QueryEnginePort,
	storage outbound.StoragePort,
	triadResolver outbound.TriadResolverPort,
) *QueryDataProductUseCase {
	return &QueryDataProductUseCase{
		engine:        engine,
		storage:       storage,
		triadResolver: triadResolver,
		httpClient:    &http.Client{Timeout: 30 * time.Second},
	}
}

// ExecuteSQL parses canonical triads from a SQL statement, resolves physical paths, and delegates to the query engine.
func (uc *QueryDataProductUseCase) ExecuteSQL(ctx context.Context, sqlQuery string) (*domain.QueryResult, error) {
	return uc.ExecuteSQLWithOptions(ctx, sqlQuery, domain.QueryOptions{})
}

// ExecuteSQLWithOptions executes a SQL query with explicit options (engine choice, table overrides, timeouts)
// after enforcing W3C ODRL 2.2 / DPV dataset governance policies across all resolved tables.
func (uc *QueryDataProductUseCase) ExecuteSQLWithOptions(
	ctx context.Context,
	sqlQuery string,
	opts domain.QueryOptions,
) (*domain.QueryResult, error) {
	triads := domain.ExtractTriadsFromSQL(sqlQuery)
	resolvedMap := make(map[string]domain.ResolvedResource)
	bindings := make(map[string]domain.TableBinding)

	caller := domain.UserIdentity{Role: "public", TrustTier: "unverified"}
	if opts.TrustedIdentity != nil {
		caller = *opts.TrustedIdentity
	}

	// 1. Apply custom table mappings from options & inspect enclosing bundle policies
	for name, path := range opts.TableMapping {
		if err := uc.enforceLocalTargetPolicy(path, caller, sqlQuery, nil, true); err != nil {
			return nil, err
		}
		format := inferTabularFormat(path)
		bindings[name] = domain.TableBinding{
			Name:         name,
			PhysicalPath: path,
			Format:       format,
		}
	}

	// 2. Resolve triads referenced in query & enforce policies attached to ResolvedResource
	for _, t := range triads {
		key := t.String()
		if _, exists := bindings[key]; exists {
			continue
		}
		if uc.triadResolver != nil {
			res, err := uc.triadResolver.ResolveTriad(ctx, t)
			if err != nil {
				return nil, fmt.Errorf("failed to resolve triad '%s': %w", key, err)
			}
			if err := enforceResolvedPolicy(res.Policy, res.Policies, caller, sqlQuery, nil, true); err != nil {
				return nil, err
			}
			if err := uc.enforceLocalTargetPolicy(res.PhysicalURI, caller, sqlQuery, nil, true); err != nil {
				return nil, err
			}
			resolvedMap[key] = *res
			bindings[key] = domain.TableBinding{
				Name:         key,
				PhysicalPath: res.PhysicalURI,
				Format:       res.Format,
			}
		} else {
			if err := uc.enforceLocalTargetPolicy(t.Resource, caller, sqlQuery, nil, true); err != nil {
				return nil, err
			}
			resolvedMap[key] = domain.ResolvedResource{
				Triad:       t,
				PhysicalURI: t.Resource,
				Format:      "csv",
			}
			bindings[key] = domain.TableBinding{
				Name:         key,
				PhysicalPath: t.Resource,
				Format:       "csv",
			}
		}
	}

	req := domain.SQLQueryRequest{
		SQLQuery:       sqlQuery,
		Triads:         triads,
		ResolvedTables: resolvedMap,
		Bindings:       bindings,
		Options:        opts,
	}

	return uc.engine.ExecuteSQL(ctx, req)
}

// Query executes a tabular query against a target resource URI after enforcing W3C ODRL 2.2 / DPV policies.
func (uc *QueryDataProductUseCase) Query(ctx context.Context, req domain.QueryRequest) (*domain.QueryResult, error) {
	targetURI := strings.TrimSpace(req.ResourceURI)
	if targetURI == "" {
		return nil, fmt.Errorf("resource URI cannot be empty")
	}

	caller := domain.UserIdentity{Role: "public", TrustTier: "unverified"}
	if req.TrustedIdentity != nil {
		caller = *req.TrustedIdentity
	}

	requestedCols := append([]string{}, req.Select...)
	for fk := range req.Filters {
		requestedCols = append(requestedCols, fk)
	}

	// If targetURI is a canonical triad (rather than an existing local path or HTTP URL), resolve it first
	if !strings.HasPrefix(targetURI, "http://") && !strings.HasPrefix(targetURI, "https://") && !strings.HasPrefix(targetURI, "file://") {
		if _, statErr := os.Stat(strings.SplitN(targetURI, "#", 2)[0]); statErr != nil && uc.triadResolver != nil {
			if parsedTriad, pErr := domain.ParseTriad(targetURI); pErr == nil {
				if res, rErr := uc.triadResolver.ResolveTriad(ctx, *parsedTriad); rErr == nil {
					if err := enforceResolvedPolicy(res.Policy, res.Policies, caller, "", requestedCols, false); err != nil {
						return nil, err
					}
					targetURI = res.PhysicalURI
				}
			}
		}
	}

	if err := uc.enforceLocalTargetPolicy(targetURI, caller, "", requestedCols, false); err != nil {
		return nil, err
	}

	data, format, err := uc.loadResourceData(ctx, targetURI)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch resource data: %w", err)
	}

	return uc.engine.Execute(ctx, req, data, format)
}

func enforceResolvedPolicy(
	primary interface{},
	specs []domain.PolicySpec,
	caller domain.UserIdentity,
	sqlQuery string,
	requestedCols []string,
	isFreeTextSQL bool,
) error {
	if primary == nil && len(specs) == 0 {
		return nil
	}
	gp, err := domain.CompileManifestPolicies(primary, specs)
	if err != nil {
		return err
	}
	profile := domain.ComputeEffectivePolicy(gp, caller)

	// Per SPEC.md §14.5 OE3: unprivileged raw reads and arbitrary free-text SQL on zero_microdata fail closed;
	// analytical access on zero_microdata flows via sanctioned parameterized contracts (odrl:aggregate).
	dec := domain.EvaluateActionAccess(profile, domain.ODRLActionRead, requestedCols)
	if !dec.Allowed {
		return fmt.Errorf("%w: %s", domain.ErrPolicyViolation, dec.Reason)
	}
	if isFreeTextSQL && strings.TrimSpace(sqlQuery) != "" {
		sqlDec := domain.EvaluateQueryWithProfile(profile, sqlQuery)
		if !sqlDec.Allowed {
			return fmt.Errorf("%w: %s", domain.ErrPolicyViolation, sqlDec.Reason)
		}
	}
	return nil
}

func (uc *QueryDataProductUseCase) enforceLocalTargetPolicy(
	uriOrPath string,
	caller domain.UserIdentity,
	sqlQuery string,
	requestedCols []string,
	isFreeTextSQL bool,
) error {
	clean := strings.TrimSpace(uriOrPath)
	if strings.HasPrefix(clean, "http://") || strings.HasPrefix(clean, "https://") {
		return nil
	}
	clean = strings.TrimPrefix(clean, "file://")
	if hashIdx := strings.IndexByte(clean, '#'); hashIdx != -1 {
		clean = clean[:hashIdx]
	}
	if clean == "" {
		return nil
	}
	if _, err := os.Stat(clean); err != nil {
		return nil
	}
	bundleRoot := domain.ResolveBundleRoot(clean)
	indexPath := filepath.Join(bundleRoot, "index.md")
	rawBytes, err := os.ReadFile(indexPath)
	if err != nil {
		return nil
	}
	fmText, _, hasFM := domain.SplitConceptDocument(string(rawBytes))
	if !hasFM {
		return nil
	}
	var rawMap map[string]interface{}
	if yaml.Unmarshal([]byte(fmText), &rawMap) != nil {
		return nil
	}
	normMap := domain.NormalizeW3CFrontmatterMap(rawMap)
	normYAML, err := yaml.Marshal(domain.NormalizeYAMLValue(normMap))
	if err != nil {
		return nil
	}
	var mf domain.Manifest
	if yaml.Unmarshal(normYAML, &mf) != nil {
		return nil
	}
	// Hydrate any local relative PolicySpec.Path within bundleRoot
	for i := range mf.Policies {
		p := &mf.Policies[i]
		if p.Path != "" && len(p.Inline) == 0 && p.Type != "opa" && p.Type != "rego" && p.Type != "xacml" {
			cand := filepath.Clean(filepath.Join(bundleRoot, filepath.FromSlash(p.Path)))
			if domain.IsPathWithinRoot(bundleRoot, cand) {
				if pBytes, pErr := os.ReadFile(cand); pErr == nil {
					var pDoc map[string]interface{}
					if yaml.Unmarshal(pBytes, &pDoc) == nil {
						if normDoc, ok := domain.NormalizeYAMLValue(pDoc).(map[string]interface{}); ok {
							p.Inline = normDoc
						}
					}
				}
			}
		}
	}
	return enforceResolvedPolicy(mf.Policy, mf.Policies, caller, sqlQuery, requestedCols, isFreeTextSQL)
}

func inferTabularFormat(path string) string {
	lower := strings.ToLower(path)
	if hashIdx := strings.IndexByte(lower, '#'); hashIdx != -1 {
		lower = lower[hashIdx+1:]
	}
	switch {
	case strings.HasSuffix(lower, ".parquet") || strings.HasSuffix(lower, ".pq"):
		return "parquet"
	case strings.HasSuffix(lower, ".json") || strings.HasSuffix(lower, ".jsonl"):
		return "json"
	case strings.HasSuffix(lower, ".tsv"):
		return "tsv"
	default:
		return "csv"
	}
}

func (uc *QueryDataProductUseCase) loadResourceData(ctx context.Context, uri string) ([]byte, string, error) {
	baseURI := uri
	rawFragment := ""
	if hashIdx := strings.Index(uri, "#"); hashIdx != -1 {
		baseURI = strings.TrimSpace(uri[:hashIdx])
		// Keep raw fragment untouched (do NOT trim leading '/') so ExtractZIPMember rejects '#/evil.csv'
		rawFragment = strings.TrimSpace(uri[hashIdx+1:])
	}

	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(baseURI)), ".")
	if format == "" {
		format = "csv"
	}

	rawBytes, err := uc.fetchRawBytes(ctx, baseURI)
	if err != nil {
		return nil, "", err
	}

	// Transparent composite ZIP archive extraction with OE7 Zip Slip & limit checks
	if format == "zip" || (len(rawBytes) >= 4 && rawBytes[0] == 'P' && rawBytes[1] == 'K' && rawBytes[2] == 0x03 && rawBytes[3] == 0x04) {
		return domain.ExtractZIPMember(rawBytes, rawFragment, domain.DefaultMaxZIPMemberBytes)
	}

	return rawBytes, format, nil
}

func (uc *QueryDataProductUseCase) fetchRawBytes(ctx context.Context, uri string) ([]byte, error) {
	if uc.storage != nil {
		if exists, _ := uc.storage.Exists(ctx, uri); exists {
			data, err := uc.storage.Load(ctx, uri)
			if err == nil {
				return data, nil
			}
		}
	}

	if strings.HasPrefix(uri, "file://") {
		return os.ReadFile(strings.TrimPrefix(uri, "file://"))
	}
	if hasScheme, sErr := domain.ValidateRemoteURLScheme(uri, false); sErr != nil {
		return nil, fmt.Errorf("OE6-INVALID-SCHEME: %w", sErr)
	} else if !hasScheme {
		return os.ReadFile(uri)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("User-Agent", "okf-core/0.3")
	resp, err := uc.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP error %d %s", resp.StatusCode, resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, domain.DefaultMaxZIPMemberBytes))
	if err != nil {
		return nil, err
	}

	if uc.storage != nil {
		_ = uc.storage.Save(ctx, uri, body)
	}

	return body, nil
}
