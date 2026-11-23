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

	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/ports/inbound"
	"github.com/datosbolivia/open-knowledge-format/src/ports/outbound"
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
		httpClient: &http.Client{Timeout: 30 * time.Second},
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

	cType := strings.ToLower(strings.TrimSpace(contract.Type))
	switch cType {
	case "okf-cli", "owl-cli", "cli_tool":
		return uc.executeCLIContract(ctx, dp.ID, contract, action, req.Params)
	case "openapi", "http", "sparql":
		return uc.executeHTTPContract(ctx, contract, action, req.Params)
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

	cmd := exec.CommandContext(ctx, resolvedBin, argv...)
	if provPath != "" {
		cmd.Env = append(os.Environ(), "OKF_PROVENANCE_OUT="+provPath)
	}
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

func (uc *InteractUseCase) executeHTTPContract(
	ctx context.Context,
	contract domain.Contract,
	action string,
	params map[string]string,
) (*inbound.ContractExecutionResult, error) {
	endpoint := strings.TrimSpace(contract.Ref)
	if endpoint == "" {
		endpoint = strings.TrimSpace(contract.Path)
	}
	if _, sErr := domain.ValidateRemoteURLScheme(endpoint, false); sErr != nil {
		return nil, fmt.Errorf("OE6-INVALID-SCHEME: %w", sErr)
	}
	parsedURL, err := url.Parse(endpoint)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return nil, fmt.Errorf("invalid HTTP contract endpoint '%s'", endpoint)
	}

	q := parsedURL.Query()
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
		q.Set(inp.Name, val)
	}
	parsedURL.RawQuery = q.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("User-Agent", "okf-core/0.3 (Declarative Service Dispatcher)")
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
