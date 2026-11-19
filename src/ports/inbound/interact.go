package inbound

import (
	"context"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// ContractExecutionRequest specifies a declarative CLI or API contract invocation on an OKF concept (§14.3.2, §16.2.4).
type ContractExecutionRequest struct {
	Target          string                 `json:"target"`                     // Concept path, bundle dir, or canonical triad
	ContractName    string                 `json:"contract_name,omitempty"`    // Optional contract type/subcommand selector
	Params          map[string]string      `json:"params,omitempty"`           // Typed parameter key-values
	TrustedIdentity *domain.UserIdentity   `json:"-"`                          // Host-authenticated caller identity (never from untrusted JSON)
}

// ContractExecutionResult captures stdout/HTTP output, exit code, and optional provenance telemetry.
type ContractExecutionResult struct {
	ContractType string                    `json:"contract_type"`
	Action       string                    `json:"action"`
	Format       string                    `json:"format,omitempty"`
	ExitCode     int                       `json:"exit_code"`
	Output       string                    `json:"output"`
	Provenance   []domain.ProvenanceEvent  `json:"provenance,omitempty"`
}

// InteractionServicePort dispatches multimodal tool, CLI (okf-cli/cwl), and API (openapi/http) contracts.
type InteractionServicePort interface {
	ExecuteContract(ctx context.Context, req ContractExecutionRequest) (*ContractExecutionResult, error)
}

// TranslationOptions configures bijective W3C + _extras manifest translation and optional CLI plugins.
type TranslationOptions struct {
	SourceFormat string `json:"source_format,omitempty"` // "auto", "okf", "dcat", "ckan", "datapackage", "stac", "schema-org"
	TargetFormat string `json:"target_format"`           // "okf", "dcat", "ckan", "datapackage", "stac", "schema-org"
	ViaPluginBin string `json:"via_plugin_bin,omitempty"` // Optional external CLI plugin exchanging W3C JSON-LD + _extras via stdin/stdout
	FallbackID   string `json:"fallback_id,omitempty"`
}

// TranslationServicePort performs bijective translation across metadata standards via W3C + _extras (§16.2.6, §16.4).
type TranslationServicePort interface {
	Translate(ctx context.Context, input []byte, opts TranslationOptions) ([]byte, error)
}
