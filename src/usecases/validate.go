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
)

type ValidateUseCase struct {
	httpClient *http.Client
}

func NewValidateUseCase(timeout time.Duration) *ValidateUseCase {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &ValidateUseCase{
		httpClient: &http.Client{Timeout: timeout},
	}
}

// Validate inspects a path (file or bundle directory), HTTP(S) URL, or canonical 6-form triad string.
func (uc *ValidateUseCase) Validate(ctx context.Context, target string) (*domain.ValidationReport, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return nil, fmt.Errorf("target to validate cannot be empty")
	}

	// 1. HTTP/HTTPS URL
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, trimmed, nil)
		if err != nil {
			return nil, fmt.Errorf("invalid url: %w", err)
		}
		req.Header.Set("User-Agent", "okf-core/0.3 (Validator)")
		resp, err := uc.httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch url: %w", err)
		}
		defer resp.Body.Close()

		bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, domain.DefaultMaxZIPMemberBytes))
		if err != nil {
			return nil, fmt.Errorf("failed to read response body: %w", err)
		}
		return domain.ValidateConceptContent(string(bodyBytes), trimmed), nil
	}

	// 2. Disallowed remote schemes (e.g. file://, ftp://) -> report RULE-08 / OE6 violation
	if strings.Contains(trimmed, "://") && !strings.HasPrefix(strings.ToLower(trimmed), "okf://") && !strings.HasPrefix(strings.ToLower(trimmed), "odkf://") && !strings.HasPrefix(strings.ToLower(trimmed), "datamesh://") {
		return domain.ValidateTriad(trimmed), nil
	}

	// 3. Local filesystem path
	if fi, err := os.Stat(trimmed); err == nil {
		if fi.IsDir() {
			return domain.ValidateBundle(trimmed)
		}
		contentBytes, err := os.ReadFile(trimmed)
		if err != nil {
			return nil, fmt.Errorf("failed to read file '%s': %w", trimmed, err)
		}
		return domain.ValidateConceptContent(string(contentBytes), trimmed), nil
	}

	// 4. Reject obvious missing local file paths ("./foo", "../bar", "/abs/path", "dir/concept.md", "missing.geojson")
	// before attempting canonical triad validation.
	if looksLikeLocalPath(trimmed) {
		return nil, fmt.Errorf("target '%s' not found as local file/directory or valid URL", trimmed)
	}

	// 5. Canonical 6-form triad validation (colon, slash, Sovereign DNS dataset.resource@catalog, okf://, 2-part dot dataset.resource)
	if _, pErr := domain.ParseTriad(trimmed); pErr == nil || strings.ContainsAny(trimmed, ":/@") {
		return domain.ValidateTriad(trimmed), nil
	}

	return nil, fmt.Errorf("target '%s' not found as local file/directory or valid URL", trimmed)
}

func looksLikeLocalPath(s string) bool {
	if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, "/") || strings.Contains(s, "\\") {
		return true
	}
	if strings.Contains(s, "://") || strings.Contains(s, "@") {
		return false
	}
	basePart := strings.SplitN(s, "#", 2)[0]
	ext := strings.TrimPrefix(filepath.Ext(basePart), ".")
	if ext != "" && domain.IsKnownFileExtension(ext) {
		return true
	}
	return false
}
