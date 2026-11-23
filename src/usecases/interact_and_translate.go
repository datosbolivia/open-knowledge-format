package usecases

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/netguard"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/ports/inbound"
	"github.com/datosbolivia/open-knowledge-format/src/ports/outbound"
	"gopkg.in/yaml.v3"
)

var (
	ErrToolNotInstalled   = errors.New("external contract binary is not installed on host PATH")
	ErrContractNotFound   = errors.New("no matching executable CLI or API contract declared in concept")
	ErrUnsupportedRuntime = errors.New("external CLI process execution is unavailable in WebAssembly runtime")
)

// TranslateUseCase implements bijective standard translation via W3C + _extras (§16.2.6, §16.4),
// supporting native Go JSON/YAML/MD formats and external CLI translator plugins over stdin/stdout.
type TranslateUseCase struct{}

func NewTranslateUseCase() *TranslateUseCase {
	return &TranslateUseCase{}
}

func (uc *TranslateUseCase) Translate(ctx context.Context, input []byte, opts inbound.TranslationOptions) ([]byte, error) {
	if strings.TrimSpace(opts.ViaPluginBin) != "" {
		return uc.translateViaExternalPlugin(ctx, input, opts)
	}
	return domain.TranslateManifestBytes(input, opts.SourceFormat, opts.TargetFormat, opts.FallbackID)
}

func (uc *TranslateUseCase) translateViaExternalPlugin(ctx context.Context, input []byte, opts inbound.TranslationOptions) ([]byte, error) {
	if runtime.GOOS == "js" {
		return nil, ErrUnsupportedRuntime
	}
	binPath, err := exec.LookPath(strings.TrimSpace(opts.ViaPluginBin))
	if err != nil {
		return nil, fmt.Errorf("%w: '%s'", ErrToolNotInstalled, opts.ViaPluginBin)
	}

	// If source is already a native Go format, normalize to canonical W3C DCAT JSON-LD + _extras first;
	// otherwise pass raw input (e.g. ISO 19115 XML / SDMX-ML) directly to the plugin.
	payload := input
	if dp, impErr := domain.ImportDataProduct(input, opts.SourceFormat, opts.FallbackID); impErr == nil {
		if dcatBytes, dErr := dp.ToDCATJSON(); dErr == nil {
			payload = dcatBytes
		}
	}

	args := []string{}
	if opts.SourceFormat != "" {
		args = append(args, "--from", opts.SourceFormat)
	}
	if opts.TargetFormat != "" {
		args = append(args, "--to", opts.TargetFormat)
	}

	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if runErr := cmd.Run(); runErr != nil {
		return nil, fmt.Errorf("external translator '%s' failed (%v): %s", opts.ViaPluginBin, runErr, strings.TrimSpace(stderr.String()))
	}

	pluginOut := stdout.Bytes()
	// If plugin emitted canonical W3C JSON-LD and caller requested a native Go target format (e.g. okf, ckan), finish export in Go.
	tgt := strings.ToLower(strings.TrimSpace(opts.TargetFormat))
	if tgt == "okf" || tgt == "okf-markdown" || tgt == "md" || tgt == "ckan" || tgt == "ckan-action" || tgt == "ckan-v3" || tgt == "ckan-api" || tgt == "datapackage" || tgt == "stac" || tgt == "schema-org" {
		if dp, err := domain.FromDCATJSON(pluginOut); err == nil {
			if finalBytes, expErr := domain.ExportDataProduct(dp, tgt); expErr == nil {
				return finalBytes, nil
			}
		}
	}
	return pluginOut, nil
}

// InteractUseCase dispatches declarative CLI (okf-cli / owl-cli / cli_tool) and HTTP/API (openapi / sparql)
// contracts declared on OKF concepts after enforcing W3C ODRL 2.2 / DPV action governance (§14.3.2).
type InteractUseCase struct {
	reader     outbound.UnifiedMetadataReaderPort
	httpClient *http.Client
}

func NewInteractUseCase(reader outbound.UnifiedMetadataReaderPort) *InteractUseCase {
	return &InteractUseCase{
		reader:     reader,
		httpClient: netguard.NewSafeHTTPClient(30 * time.Second),
	}
}

func (uc *InteractUseCase) ExecuteContract(ctx context.Context, req inbound.ContractExecutionRequest) (*inbound.ContractExecutionResult, error) {
	if uc.reader == nil {
		return nil, errors.New("metadata reader is not configured for contract execution")
	}
	target := strings.TrimSpace(req.Target)
	if target == "" {
		return nil, errors.New("contract target cannot be empty")
	}

	dp, err := uc.reader.ReadNode(ctx, target)
	if err != nil {
		return nil, fmt.Errorf("failed resolving concept '%s': %w", target, err)
	}

	contract, err := selectExecutableContract(dp.Manifest.Contracts, req.ContractName)
	if err != nil {
		return nil, err
	}

	action := strings.TrimSpace(contract.Action)
	if action == "" {
		action = domain.ODRLActionRead
	}

	// Enforce W3C ODRL 2.2 / DPV policy on declared contract action & parameter concepts
	gp, polErr := domain.CompileManifestPolicies(dp.Manifest.Policy, dp.Manifest.Policies)
	if polErr != nil {
		return nil, polErr
	}
	ident := domain.UserIdentity{Role: "public", TrustTier: "unverified"}
	if req.TrustedIdentity != nil {
		ident = *req.TrustedIdentity
	}
	profile := domain.ComputeEffectivePolicy(gp, ident)

	var paramCols []string
	for _, inp := range contract.Inputs {
		if _, supplied := req.Params[inp.Name]; supplied {
			paramCols = append(paramCols, inp.Name)
		}
	}
	decision := domain.EvaluateActionAccess(profile, action, paramCols)
	if !decision.Allowed {
		return nil, fmt.Errorf("%w: %s", domain.ErrPolicyViolation, decision.Reason)
	}

	contractBase := dp.ID
	if _, statErr := os.Stat(req.Target); statErr == nil {
		contractBase = req.Target
	}
	cType := strings.ToLower(strings.TrimSpace(contract.Type))
	switch cType {
	case "okf-cli", "owl-cli", "cli_tool":
		return uc.executeCLIContract(ctx, contractBase, contract, action, req.Params)
	case "openapi", "http", "sparql":
		return uc.executeHTTPContract(ctx, contractBase, contract, action, req.Params)
	default:
		return nil, fmt.Errorf("%w: contract type '%s' is not directly executable", ErrContractNotFound, contract.Type)
	}
}

func selectExecutableContract(contracts []domain.Contract, selector string) (domain.Contract, error) {
	sel := strings.ToLower(strings.TrimSpace(selector))
	for _, c := range contracts {
		ct := strings.ToLower(strings.TrimSpace(c.Type))
		isExec := ct == "okf-cli" || ct == "owl-cli" || ct == "cli_tool" || ct == "openapi" || ct == "http" || ct == "sparql"
		if !isExec {
			continue
		}
		if sel == "" || ct == sel || strings.EqualFold(c.Subcommand, sel) || strings.EqualFold(c.Binary, sel) {
			return c, nil
		}
	}
	return domain.Contract{}, ErrContractNotFound
}

func validateContractParamValue(inp domain.CLIInputParam, rawVal string) error {
	switch strings.ToLower(strings.TrimSpace(inp.Type)) {
	case "", "string", "text":
		if strings.ContainsRune(rawVal, 0) {
			return fmt.Errorf("parameter '%s' contains NUL byte", inp.Name)
		}
		return nil
	case "int", "integer":
		if _, err := strconv.ParseInt(strings.TrimSpace(rawVal), 10, 64); err != nil {
			return fmt.Errorf("parameter '%s' must be an integer, got %q", inp.Name, rawVal)
		}
		return nil
	case "float", "number", "numeric":
		if _, err := strconv.ParseFloat(strings.TrimSpace(rawVal), 64); err != nil {
			return fmt.Errorf("parameter '%s' must be numeric, got %q", inp.Name, rawVal)
		}
		return nil
	case "bool", "boolean":
		if _, err := strconv.ParseBool(strings.TrimSpace(rawVal)); err != nil {
			return fmt.Errorf("parameter '%s' must be a boolean, got %q", inp.Name, rawVal)
		}
		return nil
	default:
		return nil
	}
}

func (uc *InteractUseCase) executeCLIContract(
	ctx context.Context,
	nodePath string,
	contract domain.Contract,
	action string,
	params map[string]string,
) (*inbound.ContractExecutionResult, error) {
	if runtime.GOOS == "js" {
		return nil, ErrUnsupportedRuntime
	}

	rawBin := strings.TrimSpace(contract.Binary)
	if rawBin == "" {
		return nil, errors.New("CLI contract is missing 'binary'")
	}

	resolvedBin := rawBin
	if strings.Contains(rawBin, "/") || strings.Contains(rawBin, "\\") {
		baseDir := nodePath
		if fi, err := os.Stat(baseDir); err == nil && !fi.IsDir() {
			baseDir = filepath.Dir(baseDir)
		}
		bundleRoot := domain.ResolveBundleRoot(baseDir)
		cand := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(rawBin)))
		if !domain.IsPathWithinRoot(bundleRoot, cand) {
			return nil, fmt.Errorf("OE7-PATH-TRAVERSAL: contract binary '%s' escapes bundle root", rawBin)
		}
		resolvedBin = cand
	} else {
		lp, err := exec.LookPath(rawBin)
		if err != nil {
			return nil, fmt.Errorf("%w: '%s'", ErrToolNotInstalled, rawBin)
		}
		resolvedBin = lp
	}

	var argv []string
	if strings.TrimSpace(contract.Subcommand) != "" {
		argv = append(argv, strings.TrimSpace(contract.Subcommand))
	}

	// Build deterministic argv slice from declared inputs (NEVER via sh -c)
	type posArg struct {
		pos int
		val string
	}
	var posArgs []posArg
	for _, inp := range contract.Inputs {
		val, supplied := params[inp.Name]
		if !supplied || val == "" {
			if inp.Required {
				return nil, fmt.Errorf("missing required contract parameter '%s'", inp.Name)
			}
			continue
		}
		if err := validateContractParamValue(inp, val); err != nil {
			return nil, err
		}
		if strings.TrimSpace(inp.Flag) != "" {
			if strings.EqualFold(inp.Type, "bool") || strings.EqualFold(inp.Type, "boolean") {
				if b, _ := strconv.ParseBool(val); b {
					argv = append(argv, strings.TrimSpace(inp.Flag))
				}
			} else {
				argv = append(argv, strings.TrimSpace(inp.Flag), val)
			}
		} else {
			posArgs = append(posArgs, posArg{pos: inp.Position, val: val})
		}
	}
	sort.Slice(posArgs, func(i, j int) bool { return posArgs[i].pos < posArgs[j].pos })
	for _, pa := range posArgs {
		argv = append(argv, pa.val)
	}

	provTmp, _ := os.CreateTemp("", "okf-contract-prov-*.jsonl")
	provPath := ""
	if provTmp != nil {
		provPath = provTmp.Name()
		_ = provTmp.Close()
		defer os.Remove(provPath)
	}

	timeout := 60 * time.Second
	if contract.TimeoutSeconds > 0 {
		timeout = time.Duration(contract.TimeoutSeconds) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, resolvedBin, argv...)
	if wd := strings.TrimSpace(contract.Workdir); wd != "" {
		baseDir := nodePath
		if fi, err := os.Stat(baseDir); err == nil && !fi.IsDir() {
			baseDir = filepath.Dir(baseDir)
		}
		bundleRoot := domain.ResolveBundleRoot(baseDir)
		candWD := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(wd)))
		if !domain.IsPathWithinRoot(bundleRoot, candWD) {
			return nil, fmt.Errorf("OE7-PATH-TRAVERSAL: contract workdir '%s' escapes bundle root", wd)
		}
		cmd.Dir = candWD
	}

	cleanEnv := []string{}
	for _, baseKey := range []string{"PATH", "HOME", "LANG", "LC_ALL", "TMPDIR", "TMP", "TEMP"} {
		if val := os.Getenv(baseKey); val != "" {
			cleanEnv = append(cleanEnv, baseKey+"="+val)
		}
	}
	if provPath != "" {
		cleanEnv = append(cleanEnv, "OKF_PROVENANCE_OUT="+provPath)
	}
	for _, allowKey := range contract.EnvAllowlist {
		k := strings.TrimSpace(allowKey)
		if k == "" {
			continue
		}
		upper := strings.ToUpper(k)
		if strings.HasPrefix(upper, "OKF_") || strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
			continue
		}
		if val := os.Getenv(k); val != "" {
			cleanEnv = append(cleanEnv, k+"="+val)
		}
	}
	if secRef := contract.SecretRef; len(secRef) > 0 {
		for envName, spec := range secRef {
			cleanKey := strings.TrimSpace(envName)
			if cleanKey == "" {
				continue
			}
			upper := strings.ToUpper(cleanKey)
			if strings.HasPrefix(upper, "OKF_") || strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
				continue
			}
			if secVal := resolveSecretRefValue(spec); secVal != "" {
				cleanEnv = append(cleanEnv, cleanKey+"="+secVal)
			}
		}
	}
	cmd.Env = cleanEnv
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return nil, fmt.Errorf("failed executing CLI contract '%s': %w", rawBin, runErr)
		}
	}

	var events []domain.ProvenanceEvent
	if provPath != "" {
		if rawProv, pErr := os.ReadFile(provPath); pErr == nil && len(rawProv) > 0 {
			for _, line := range strings.Split(string(rawProv), "\n") {
				if strings.TrimSpace(line) == "" {
					continue
				}
				var ev domain.ProvenanceEvent
				if json.Unmarshal([]byte(line), &ev) == nil {
					events = append(events, ev)
				}
			}
		}
	}

	outFormat := "text"
	if contract.Outputs != nil && contract.Outputs.Format != "" {
		outFormat = contract.Outputs.Format
	}
	outText := stdout.String()
	if exitCode != 0 {
		return &inbound.ContractExecutionResult{
			ContractType: contract.Type,
			Action:       action,
			Format:       outFormat,
			ExitCode:     exitCode,
			Output:       strings.TrimSpace(outText + "\n" + stderr.String()),
			Provenance:   events,
		}, fmt.Errorf("contract '%s' exited with code %d: %s", rawBin, exitCode, strings.TrimSpace(stderr.String()))
	}

	return &inbound.ContractExecutionResult{
		ContractType: contract.Type,
		Action:       action,
		Format:       outFormat,
		ExitCode:     0,
		Output:       outText,
		Provenance:   events,
	}, nil
}

func resolveSecretRefValue(spec string) string {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "env:") {
		trimmed = strings.TrimSpace(trimmed[4:])
	}
	if trimmed == "" {
		return ""
	}
	return os.Getenv(trimmed)
}

func resolveLocalOpenAPIContract(nodePath string, contract domain.Contract) (endpoint string, method string, err error) {
	baseDir := nodePath
	if fi, statErr := os.Stat(baseDir); statErr == nil && !fi.IsDir() {
		baseDir = filepath.Dir(baseDir)
	}
	bundleRoot := domain.ResolveBundleRoot(baseDir)
	cand := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(strings.TrimSpace(contract.Path))))
	if !domain.IsPathWithinRoot(bundleRoot, cand) {
		return "", "", fmt.Errorf("OE7-PATH-TRAVERSAL: local OpenAPI spec '%s' escapes bundle root", contract.Path)
	}
	rawSpec, readErr := os.ReadFile(cand)
	if readErr != nil {
		return "", "", fmt.Errorf("failed reading local OpenAPI spec '%s': %w", contract.Path, readErr)
	}
	var spec map[string]interface{}
	if uErr := yaml.Unmarshal(rawSpec, &spec); uErr != nil {
		return "", "", fmt.Errorf("failed parsing local OpenAPI spec '%s': %w", contract.Path, uErr)
	}
	var serverURL string
	if servers, ok := spec["servers"].([]interface{}); ok && len(servers) > 0 {
		if first, ok := servers[0].(map[string]interface{}); ok {
			if u, ok := first["url"].(string); ok {
				serverURL = strings.TrimRight(strings.TrimSpace(u), "/")
			}
		}
	}
	if serverURL == "" {
		return "", "", fmt.Errorf("local OpenAPI spec '%s' is missing servers[0].url", contract.Path)
	}
	opPath := ""
	opMethod := ""
	if paths, ok := spec["paths"].(map[string]interface{}); ok {
		for p, rawOps := range paths {
			opsMap, ok := rawOps.(map[string]interface{})
			if !ok {
				continue
			}
			for m, rawOp := range opsMap {
				opMap, ok := rawOp.(map[string]interface{})
				if !ok {
					continue
				}
				if opID, _ := opMap["operationId"].(string); contract.OperationID != "" && strings.EqualFold(opID, contract.OperationID) {
					opPath = p
					opMethod = strings.ToUpper(m)
					break
				}
				if opPath == "" && contract.OperationID == "" {
					opPath = p
					opMethod = strings.ToUpper(m)
				}
			}
			if opPath != "" && contract.OperationID != "" {
				break
			}
		}
	}
	return serverURL + opPath, opMethod, nil
}

func escapeContractTemplateValue(val string, isJSONBody bool) string {
	if !isJSONBody {
		return val
	}
	b, err := json.Marshal(val)
	if err != nil || len(b) < 2 {
		return val
	}
	return string(b[1 : len(b)-1])
}

func (uc *InteractUseCase) executeHTTPContract(
	ctx context.Context,
	nodePath string,
	contract domain.Contract,
	action string,
	params map[string]string,
) (*inbound.ContractExecutionResult, error) {
	endpoint := strings.TrimSpace(contract.Ref)
	method := strings.ToUpper(strings.TrimSpace(contract.Method))
	if endpoint == "" {
		localPath := strings.TrimSpace(contract.Path)
		lowerPath := strings.ToLower(localPath)
		if localPath != "" && !strings.HasPrefix(lowerPath, "http://") && !strings.HasPrefix(lowerPath, "https://") &&
			(strings.HasSuffix(lowerPath, ".json") || strings.HasSuffix(lowerPath, ".yaml") || strings.HasSuffix(lowerPath, ".yml")) {
			resolvedEP, resolvedMethod, lErr := resolveLocalOpenAPIContract(nodePath, contract)
			if lErr != nil {
				return nil, lErr
			}
			endpoint = resolvedEP
			if method == "" && resolvedMethod != "" {
				method = resolvedMethod
			}
		} else {
			endpoint = localPath
		}
	}
	if _, sErr := netguard.ValidateOutboundURL(endpoint); sErr != nil {
		return nil, fmt.Errorf("OE6-INVALID-SCHEME: %w", sErr)
	}
	parsedURL, err := url.Parse(endpoint)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return nil, fmt.Errorf("invalid HTTP contract endpoint '%s'", endpoint)
	}

	if method == "" {
		if strings.TrimSpace(contract.BodyTemplate) != "" {
			method = http.MethodPost
		} else {
			method = http.MethodGet
		}
	}
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return nil, fmt.Errorf("unsupported HTTP contract method %q", method)
	}

	validatedParams := make(map[string]string, len(contract.Inputs))
	q := parsedURL.Query()
	hasBodyTemplate := strings.TrimSpace(contract.BodyTemplate) != ""
	for _, inp := range contract.Inputs {
		val, supplied := params[inp.Name]
		if !supplied || val == "" {
			if inp.Required {
				return nil, fmt.Errorf("missing required API parameter '%s'", inp.Name)
			}
			continue
		}
		if err := validateContractParamValue(inp, val); err != nil {
			return nil, err
		}
		validatedParams[inp.Name] = val
		if !hasBodyTemplate {
			q.Set(inp.Name, val)
		}
	}
	if !hasBodyTemplate {
		parsedURL.RawQuery = q.Encode()
	}

	var reqBody io.Reader
	if hasBodyTemplate {
		rendered := contract.BodyTemplate
		isJSON := strings.HasPrefix(strings.TrimSpace(rendered), "{") || strings.HasPrefix(strings.TrimSpace(rendered), "[")
		for k, v := range validatedParams {
			rendered = strings.ReplaceAll(rendered, "{{"+k+"}}", escapeContractTemplateValue(v, isJSON))
		}
		reqBody = strings.NewReader(rendered)
	}

	timeout := 30 * time.Second
	if contract.TimeoutSeconds > 0 {
		timeout = time.Duration(contract.TimeoutSeconds) * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(runCtx, method, parsedURL.String(), reqBody)
	if err != nil {
		return nil, err
	}
	resolvedSecrets := make(map[string]string, len(contract.SecretRef))
	for targetName, spec := range contract.SecretRef {
		cleanTarget := strings.TrimSpace(targetName)
		if cleanTarget == "" {
			continue
		}
		if sv := resolveSecretRefValue(spec); sv != "" {
			resolvedSecrets[cleanTarget] = sv
		}
	}
	hasAuthHeader := false
	hasContentType := false
	for hk, hv := range contract.Headers {
		cleanK := strings.TrimSpace(hk)
		if cleanK == "" {
			continue
		}
		resolvedV := hv
		for sKey, sVal := range resolvedSecrets {
			resolvedV = strings.ReplaceAll(resolvedV, "{{"+sKey+"}}", sVal)
			resolvedV = strings.ReplaceAll(resolvedV, "{{secret}}", sVal)
		}
		httpReq.Header.Set(cleanK, resolvedV)
		if strings.EqualFold(cleanK, "Authorization") {
			hasAuthHeader = true
		}
		if strings.EqualFold(cleanK, "Content-Type") {
			hasContentType = true
		}
	}
	for sKey, sVal := range resolvedSecrets {
		if strings.EqualFold(sKey, "Authorization") && !hasAuthHeader {
			if !strings.Contains(sVal, " ") {
				httpReq.Header.Set("Authorization", "Bearer "+sVal)
			} else {
				httpReq.Header.Set("Authorization", sVal)
			}
			hasAuthHeader = true
		} else if !strings.Contains(contract.Headers[sKey], "{{"+sKey+"}}") && httpReq.Header.Get(sKey) == "" && !strings.EqualFold(sKey, "token") {
			httpReq.Header.Set(sKey, sVal)
		} else if strings.EqualFold(sKey, "token") && !hasAuthHeader {
			httpReq.Header.Set("Authorization", "Bearer "+sVal)
			hasAuthHeader = true
		}
	}
	if hasBodyTemplate && !hasContentType {
		trimmed := strings.TrimSpace(contract.BodyTemplate)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			httpReq.Header.Set("Content-Type", "application/json")
		} else {
			httpReq.Header.Set("Content-Type", "text/plain; charset=utf-8")
		}
	}
	httpReq.Header.Set("User-Agent", "okf-core/0.4.1 (Declarative Service Dispatcher)")
	resp, err := uc.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, domain.DefaultMaxZIPMemberBytes))
	if err != nil {
		return nil, err
	}
	outFormat := "json"
	if contract.Outputs != nil && contract.Outputs.Format != "" {
		outFormat = contract.Outputs.Format
	}
	if resp.StatusCode >= 400 {
		return &inbound.ContractExecutionResult{
			ContractType: contract.Type,
			Action:       action,
			Format:       outFormat,
			ExitCode:     resp.StatusCode,
			Output:       string(body),
		}, fmt.Errorf("HTTP contract returned status %d", resp.StatusCode)
	}

	return &inbound.ContractExecutionResult{
		ContractType: contract.Type,
		Action:       action,
		Format:       outFormat,
		ExitCode:     0,
		Output:       string(body),
	}, nil
}
