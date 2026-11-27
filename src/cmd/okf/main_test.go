package main

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/inbound/httpserver"
)

func TestVersionBanner_ReflectsV041(t *testing.T) {
	got := versionBanner()
	want := "okf version 0.4.1 (OKF/ODKF v0.4.1 W3C-Native Meta-Specification Engine)"
	if got != want {
		t.Fatalf("unexpected version banner: got %q, want %q", got, want)
	}
}

func TestParseFlexibleFlags_DynamicBoolAndDoubleDash(t *testing.T) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	mcp := fs.Bool("mcp", false, "")
	port := fs.String("port", "8000", "")

	if err := parseFlexibleFlags(fs, []string{"bundle_dir", "-mcp", "-port", "9090"}); err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if !*mcp {
		t.Errorf("expected -mcp=true via fs.Lookup IsBoolFlag")
	}
	if *port != "9090" {
		t.Errorf("expected -port=9090, got %q", *port)
	}
	if !reflect.DeepEqual(fs.Args(), []string{"bundle_dir"}) {
		t.Errorf("expected positional [bundle_dir], got %v", fs.Args())
	}
}

func TestParseFlexibleFlags_StopAfterFirstPositionalForRun(t *testing.T) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	target := fs.String("target", "", "")
	bundle := fs.String("bundle", "", "")
	noSync := fs.Bool("no-sync", false, "")

	// Exact invocation pattern from connectors/README.md and 2026-11-18_DRIFT_REPORT.md:10
	args := []string{
		"-target", "ckan:datos_gob_bo",
		"-bundle", "/tmp/b",
		"-no-sync",
		"connectors/ckan/read_ckan.py",
		"--url", "https://datos.gob.bo",
		"--limit", "5",
		"--out", "./bundles/cosecha/",
		"--help",
	}
	if err := parseFlexibleFlags(fs, args, true); err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}

	if *target != "ckan:datos_gob_bo" || *bundle != "/tmp/b" || !*noSync {
		t.Fatalf("expected okf flags parsed before script_path, got target=%q bundle=%q noSync=%v", *target, *bundle, *noSync)
	}
	wantPositional := []string{
		"connectors/ckan/read_ckan.py",
		"--url", "https://datos.gob.bo",
		"--limit", "5",
		"--out", "./bundles/cosecha/",
		"--help",
	}
	if !reflect.DeepEqual(fs.Args(), wantPositional) {
		t.Fatalf("expected child args preserved verbatim %v, got %v", wantPositional, fs.Args())
	}
}

func TestParseServeOptions_And_BuildServeDependencies(t *testing.T) {
	dir := t.TempDir()
	govPath := filepath.Join(dir, "gov.json")
	aclPath := filepath.Join(dir, "acl.json")
	if err := os.WriteFile(aclPath, []byte(`{"did:web:ine.gob.bo":"custodian"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubHex := hex.EncodeToString(priv.PublicKey().Bytes())

	// 1. Default flags remain backward compatible (optional governance flags omitted)
	defaultOpts, err := parseServeOptions([]string{"--port", "9090", "--mcp=false"})
	if err != nil {
		t.Fatalf("parseServeOptions default: %v", err)
	}
	if defaultOpts.ServerConfig.Port != "9090" || defaultOpts.ServerConfig.EnableMcp {
		t.Fatalf("unexpected default serve config: %+v", defaultOpts.ServerConfig)
	}
	defaultDeps, err := buildServeDependencies(defaultOpts)
	if err != nil {
		t.Fatalf("buildServeDependencies default: %v", err)
	}
	if defaultDeps.GovernanceStore != nil || defaultDeps.CustodianACL != nil || defaultDeps.OversightPubKey != nil {
		t.Fatalf("expected optional governance deps nil when flags omitted")
	}

	// 2. Explicit --gov-store, --acl-file, --oversight-pub wire into httpserver.Dependencies
	opts, err := parseServeOptions([]string{
		"--port", "8088",
		"--gov-store", govPath,
		"--acl-file", aclPath,
		"--oversight-pub", pubHex,
	})
	if err != nil {
		t.Fatalf("parseServeOptions wired: %v", err)
	}
	deps, err := buildServeDependencies(opts)
	if err != nil {
		t.Fatalf("buildServeDependencies wired: %v", err)
	}
	if deps.GovernanceStore == nil || deps.CustodianACL == nil || deps.OversightPubKey == nil {
		t.Fatalf("expected GovernanceStore, CustodianACL, and OversightPubKey to be wired, got %+v", deps)
	}
	if !deps.OversightPubKey.Equal(priv.PublicKey()) {
		t.Fatalf("oversight public key mismatch")
	}

	// Verify wired dependencies drive HTTP server endpoints cleanly
	mux := httpserver.NewMux(opts.ServerConfig, deps)
	req := httptest.NewRequest(http.MethodPost, "/api/query", strings.NewReader(`{"sql":"SELECT 1","access_layer":"L2","resource_uri":"okf://bo/censo/p"}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 challenge from wired mux, got %d", rec.Code)
	}
	if _, statErr := os.Stat(govPath); statErr != nil {
		t.Fatalf("expected persistent governance store file created at %q: %v", govPath, statErr)
	}

	// 3. Invalid/corrupt --gov-store MUST fail loudly and NEVER fall back silently to ""
	corruptGov := filepath.Join(dir, "corrupt_gov.json")
	if err := os.WriteFile(corruptGov, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := buildServeDependencies(serveOptions{GovStorePath: corruptGov}); err == nil {
		t.Fatalf("expected buildServeDependencies to fail loudly on corrupt --gov-store")
	}

	// 4. Missing --acl-file and invalid --oversight-pub MUST fail loudly
	if _, err := buildServeDependencies(serveOptions{ACLFilePath: filepath.Join(dir, "missing.acl")}); err == nil {
		t.Fatalf("expected error on missing --acl-file")
	}
	if _, err := buildServeDependencies(serveOptions{OversightPubSpec: filepath.Join(dir, "missing.pub")}); err == nil {
		t.Fatalf("expected error on missing --oversight-pub")
	}
}
