package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/inbound/httpserver"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/config"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/engine"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/manifests"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/resolvers"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/storage"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/ports/inbound"
	"github.com/datosbolivia/open-knowledge-format/src/usecases"
)

var version = "0.4.1"

func versionBanner() string {
	return fmt.Sprintf("okf version %s (OKF/ODKF v0.4.1 W3C-Native Meta-Specification Engine)", version)
}

func printUsage() {
	fmt.Fprintf(os.Stderr, "Open Knowledge Format (OKF/ODKF) Engine & CLI - v%s\n"+
		"W3C-native meta-specification for universal knowledge bundles, lossless standard translation, and tool dispatch.\n\n"+
		"Usage:\n"+
		"  okf <command> [arguments]\n\n"+
		"Bundle & Graph Commands:\n"+
		"  init        Initialize a new OKF v0.3 bundle directory structure\n"+
		"  add         Create a new concept Markdown document with YAML-LD frontmatter\n"+
		"  link        Insert semantic link between two concepts in the knowledge graph\n"+
		"  run         Execute a pipeline script and record provenance in log.md\n"+
		"  audit       Audit bundle for broken links, orphan nodes, circular refs, and staleness\n"+
		"  graph       Extract directed adjacency graph of concepts and semantic relations (JSON)\n"+
		"  index       Scan bundle and generate/update index.md for progressive disclosure\n"+
		"  validate    Validate a concept document, bundle directory, triad, or URL against OKF v0.3\n"+
		"  diff        Classify schema & concept changes between two bundle versions (PATCH/MINOR/MAJOR)\n"+
		"  attest      Verify an Attested Computation receipt and emit a JSON AttestationVerdict\n"+
		"  visualize   Generate a self-contained interactive HTML graph visualization\n"+
		"  inspect     Display parsed W3C frontmatter, authenticity, _extras, and contracts\n\n"+
		"Interoperability, Query & Runtime Commands:\n"+
		"  translate   Bijectively translate manifests across OKF, W3C DCAT, CKAN, Frictionless, STAC & Schema.org\n"+
		"  exec        Execute a declarative CLI (okf-cli) or API (openapi/http/sparql) contract under ODRL policy\n"+
		"  catalog     Discover federated sovereign catalogs (llms.txt / W3C DCAT)\n"+
		"  search      Search data products across sovereign catalogs by keyword\n"+
		"  query       Query a tabular resource or triad with column filters and limits\n"+
		"  sql         Execute policy-gated SQL subset over canonical triad URIs\n"+
		"  serve       Launch unified HTTP REST, SSRF-guarded CORS proxy, and MCP JSON-RPC 2.0 server\n"+
		"  version     Display version and specification information\n\n"+
		"Run 'okf <command> -h' for more details on each command.\n", version)
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	command := os.Args[1]
	switch command {
	case "init":
		runInit(os.Args[2:])
	case "run":
		runRun(os.Args[2:])
	case "add":
		runAdd(os.Args[2:])
	case "link":
		runLink(os.Args[2:])
	case "audit":
		runAudit(os.Args[2:])
	case "graph":
		runGraph(os.Args[2:])
	case "index":
		runIndex(os.Args[2:])
	case "validate":
		runValidate(os.Args[2:])
	case "diff":
		runDiff(os.Args[2:])
	case "attest":
		runAttest(os.Args[2:])
	case "visualize":
		runVisualize(os.Args[2:])
	case "inspect":
		runInspect(os.Args[2:])
	case "translate":
		runTranslate(os.Args[2:])
	case "exec":
		runExec(os.Args[2:])
	case "catalog":
		runCatalog(os.Args[2:])
	case "search":
		runSearch(os.Args[2:])
	case "query":
		runQuery(os.Args[2:])
	case "sql":
		runSQL(os.Args[2:])
	case "serve":
		runServe(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println(versionBanner())
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\nRun 'okf help' for available commands.\n", command)
		os.Exit(1)
	}
}

func wireMeshDependencies() (
	domain.Config,
	*usecases.DiscoverCatalogUseCase,
	*usecases.ResolveDataProductUseCase,
	*usecases.QueryDataProductUseCase,
	*usecases.InteractUseCase,
) {
	cfgLoader := config.NewConfigLoader()
	cfg, err := cfgLoader.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading configuration: %v\n", err)
		os.Exit(1)
	}
	catalogResolver := resolvers.NewLLMSTxtCatalogResolver(cfg.Base.Timeout)
	unifiedReader := manifests.NewUnifiedMetadataReader(cfg.Base.CatalogURL, cfg.Base.Timeout)
	nodeResolver := resolvers.NewNodeDataProductResolver(unifiedReader)
	fileStorage, sErr := storage.NewFileStorage(cfg.Base.StoragePath)
	if sErr != nil {
		fallback := filepath.Join(os.TempDir(), "okf-cache")
		fileStorage, _ = storage.NewFileStorage(fallback)
	}
	tabularEngine := engine.NewInMemTabularQueryEngine()

	catalogUC := usecases.NewDiscoverCatalogUseCase(catalogResolver, cfg)
	dataProductUC := usecases.NewResolveDataProductUseCase(nodeResolver, fileStorage, cfg)
	queryUC := usecases.NewQueryDataProductUseCase(tabularEngine, fileStorage, unifiedReader)
	interactUC := usecases.NewInteractUseCase(unifiedReader)
	return cfg, catalogUC, dataProductUC, queryUC, interactUC
}

func runInit(args []string) {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	title := fs.String("title", "", "Human-readable bundle title")
	desc := fs.String("desc", "", "Short description of the knowledge bundle")
	parseFlexibleFlags(fs, args)

	targetDir := "."
	if len(fs.Args()) > 0 {
		targetDir = fs.Args()[0]
	}

	err := usecases.InitBundle(targetDir, *title, *desc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing bundle: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("[OK] Initialized OKF v0.3 bundle at '%s'\n", targetDir)
	fmt.Println("  Created index.md (root index)")
	fmt.Println("  Created log.md (append-only changelog)")
	fmt.Println("  Created concepts/sample_dataset.md (conforming concept)")
}

func runAdd(args []string) {
	fs := flag.NewFlagSet("add", flag.ExitOnError)
	cType := fs.String("type", "concept", "Concept type (concept, dataset, service, schema, index, dcat:Dataset, ...)")
	title := fs.String("title", "", "Human-readable title")
	desc := fs.String("desc", "", "Short description")
	author := fs.String("author", "Agent <agent@datamesh.local>", "Author or agent identifier")
	cadence := fs.String("cadence", "P1M", "Freshness cadence ISO-8601 (e.g. P1D, P1W, P1M)")
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "Error: missing concept file path (e.g. 'okf add concepts/my_topic.md').")
		os.Exit(1)
	}

	targetPath := fs.Args()[0]
	createdPath, err := usecases.AddConcept(usecases.AddConceptParams{
		Path:        targetPath,
		Type:        *cType,
		Title:       *title,
		Description: *desc,
		Author:      *author,
		Cadence:     *cadence,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating concept: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("[OK] Created concept node '%s'\n", createdPath)
}

func runLink(args []string) {
	fs := flag.NewFlagSet("link", flag.ExitOnError)
	rel := fs.String("rel", "", "Semantic predicate or link anchor text")
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) < 2 {
		fmt.Fprintln(os.Stderr, "Error: 'okf link' requires source and target concept files (e.g. 'okf link source.md target.md -rel \"Correlates With\"').")
		os.Exit(1)
	}

	source := fs.Args()[0]
	target := fs.Args()[1]

	err := usecases.LinkConcepts(source, target, *rel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error linking concepts: %v\n", err)
		os.Exit(1)
	}

	relText := *rel
	if relText == "" {
		relText = "Related concept"
	}
	fmt.Printf("[OK] Linked '%s' -> '%s' (predicate: %s)\n", source, target, relText)
}

func runAudit(args []string) {
	fs := flag.NewFlagSet("audit", flag.ExitOnError)
	jsonOutput := fs.Bool("json", false, "Output audit report as JSON")
	parseFlexibleFlags(fs, args)

	targetDir := "."
	if len(fs.Args()) > 0 {
		targetDir = fs.Args()[0]
	}

	report, err := usecases.AuditBundle(targetDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error auditing bundle: %v\n", err)
		os.Exit(1)
	}

	if *jsonOutput {
		outBytes, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(outBytes))
	} else {
		if report.Passed {
			fmt.Printf("[OK] Bundle audit PASSED for '%s' (%d files scanned)\n", targetDir, report.TotalFiles)
		} else {
			fmt.Printf("[FAIL] Bundle audit FAILED for '%s' (%d files scanned)\n", targetDir, report.TotalFiles)
		}
		fmt.Printf("  Broken links:         %d\n", report.BrokenLinks)
		fmt.Printf("  Orphan nodes:         %d\n", report.OrphanNodes)
		fmt.Printf("  Circular references:  %d\n", report.CircularRefs)
		fmt.Printf("  Stale concepts:       %d\n", report.StaleNodes)

		if len(report.Issues) > 0 {
			fmt.Println("\nIssues identified:")
			for _, issue := range report.Issues {
				fmt.Printf("  - [%s] %s (%s): %s\n", issue.Severity, issue.Rule, issue.File, issue.Message)
			}
		}
	}

	if !report.Passed {
		os.Exit(1)
	}
}

func runGraph(args []string) {
	fs := flag.NewFlagSet("graph", flag.ExitOnError)
	parseFlexibleFlags(fs, args)

	targetDir := "."
	if len(fs.Args()) > 0 {
		targetDir = fs.Args()[0]
	}

	report, err := usecases.BuildGraphAdjacency(targetDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error building graph: %v\n", err)
		os.Exit(1)
	}

	outBytes, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(outBytes))
}

func runIndex(args []string) {
	fs := flag.NewFlagSet("index", flag.ExitOnError)
	jsonOutput := fs.Bool("json", false, "Output index summary as JSON")
	parseFlexibleFlags(fs, args)

	targetDir := "."
	if len(fs.Args()) > 0 {
		targetDir = fs.Args()[0]
	}

	report, err := usecases.GenerateIndex(targetDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error generating index: %v\n", err)
		os.Exit(1)
	}

	if *jsonOutput {
		outBytes, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(outBytes))
	} else {
		fmt.Printf("[OK] Re-indexed bundle '%s' -> %s\n", targetDir, report.IndexFilePath)
		fmt.Printf("  Concepts indexed: %d\n", report.ConceptsIndexed)
		fmt.Printf("  Types found: %s\n", strings.Join(report.TypesFound, ", "))
	}
}

func runValidate(args []string) {
	fs := flag.NewFlagSet("validate", flag.ExitOnError)
	jsonOutput := fs.Bool("json", false, "Output validation report as JSON")
	timeoutSec := fs.Int("timeout", 5, "HTTP request timeout in seconds")
	parseFlexibleFlags(fs, args)

	targets := fs.Args()
	if len(targets) == 0 {
		fmt.Fprintln(os.Stderr, "Error: missing target to validate (specify file path, bundle dir, triad, or URL).")
		os.Exit(1)
	}

	uc := usecases.NewValidateUseCase(time.Duration(*timeoutSec) * time.Second)
	ctx := context.Background()

	hasErrors := false
	for _, target := range targets {
		report, err := uc.Validate(ctx, target)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error validating %s: %v\n", target, err)
			hasErrors = true
			continue
		}

		if *jsonOutput {
			outBytes, _ := json.MarshalIndent(report, "", "  ")
			fmt.Println(string(outBytes))
		} else {
			if report.Valid {
				fmt.Printf("[OK] %s: VALID (0 errors, %d warnings)\n", target, report.TotalWarnings)
			} else {
				fmt.Printf("[FAIL] %s: INVALID (%d errors, %d warnings)\n", target, report.TotalErrors, report.TotalWarnings)
				hasErrors = true
			}
			for _, issue := range report.Issues {
				loc := ""
				if issue.Path != "" {
					loc = issue.Path
					if issue.Line > 0 {
						loc = fmt.Sprintf("%s:%d", loc, issue.Line)
					}
					loc = " (" + loc + ")"
				}
				fmt.Printf("  - [%s] %s: %s%s\n", issue.Severity, issue.Code, issue.Message, loc)
			}
		}

		if !report.Valid {
			hasErrors = true
		}
	}

	if hasErrors {
		os.Exit(1)
	}
}

func runVisualize(args []string) {
	fs := flag.NewFlagSet("visualize", flag.ExitOnError)
	bundlePath := fs.String("bundle", "", "Path to the OKF bundle root directory")
	outPath := fs.String("out", "", "Output HTML path (default: <bundle>/viz.html)")
	bundleName := fs.String("name", "", "Display name for the bundle (default: directory name)")
	parseFlexibleFlags(fs, args)

	targetBundle := *bundlePath
	if targetBundle == "" && len(fs.Args()) > 0 {
		targetBundle = fs.Args()[0]
	}
	if targetBundle == "" {
		fmt.Fprintln(os.Stderr, "Error: bundle directory path or --bundle is required.")
		fs.Usage()
		os.Exit(1)
	}

	uc := usecases.NewVisualizeUseCase()
	stats, err := uc.Generate(targetBundle, *outPath, *bundleName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error generating visualization: %v\n", err)
		os.Exit(1)
	}

	targetOut := *outPath
	if targetOut == "" {
		targetOut = filepath.Join(targetBundle, "viz.html")
	}

	fmt.Fprintf(os.Stderr, "Generated visualization: %d concept(s), %d edge(s), %d bytes -> %s\n",
		stats.ConceptsCount, stats.EdgesCount, stats.BytesWritten, targetOut)
}

func runInspect(args []string) {
	fs := flag.NewFlagSet("inspect", flag.ExitOnError)
	jsonOutput := fs.Bool("json", false, "Output inspected node metadata and validation report as JSON")
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "Error: missing concept file or bundle directory path (e.g. 'okf inspect index.md').")
		fs.Usage()
		os.Exit(1)
	}

	target := fs.Args()[0]
	reader := manifests.NewUnifiedMetadataReader("", 5*time.Second)
	dp, dpErr := reader.ReadNode(context.Background(), target)

	var report domain.ValidationReport
	if fi, statErr := os.Stat(target); statErr == nil && !fi.IsDir() {
		if rawBytes, rErr := os.ReadFile(target); rErr == nil {
			if r := domain.ValidateConceptContent(string(rawBytes), target); r != nil {
				report = *r
			}
		}
	} else {
		valUC := usecases.NewValidateUseCase(5 * time.Second)
		if r, vErr := valUC.Validate(context.Background(), target); vErr == nil && r != nil {
			report = *r
		}
	}

	if *jsonOutput {
		payload := map[string]interface{}{
			"target":     target,
			"valid":      report.Valid,
			"validation": report,
		}
		if dpErr == nil && dp != nil {
			payload["dataproduct"] = dp
		}
		outBytes, _ := json.MarshalIndent(payload, "", "  ")
		fmt.Println(string(outBytes))
		return
	}

	fmt.Printf("Target:  %s\n", target)
	if dpErr == nil && dp != nil {
		fmt.Printf("Title:   %s\n", dp.Manifest.Title)
		fmt.Printf("Type:    %s\n", dp.Manifest.Type)
		if dp.RawContent != "" {
			authStatus, _ := domain.EvaluateAuthenticityStatus(dp.RawContent, dp.Manifest.Signatures, nil)
			fmt.Printf("Authenticity: %s\n", authStatus)
		}
		if dp.Manifest.Status != "" {
			fmt.Printf("Status:  %s\n", dp.Manifest.Status)
		}
		if len(dp.Manifest.Extras) > 0 {
			var ns []string
			for k := range dp.Manifest.Extras {
				ns = append(ns, k)
			}
			sort.Strings(ns)
			fmt.Printf("_extras Namespaces: %s\n", strings.Join(ns, ", "))
		}
		if len(dp.Manifest.Dimensions) > 0 {
			fmt.Printf("Dimensions: %s\n", strings.Join(dp.Manifest.Dimensions, ", "))
		}
		anchors := append([]string{}, dp.Manifest.SKOS...)
		anchors = append(anchors, dp.Manifest.ExactMatch...)
		if len(anchors) > 0 {
			fmt.Printf("Ontology Anchors (SKOS): %s\n", strings.Join(anchors, ", "))
		}
		if len(dp.Manifest.Contracts) > 0 {
			fmt.Printf("Contracts (%d):\n", len(dp.Manifest.Contracts))
			for _, c := range dp.Manifest.Contracts {
				ref := c.Path
				if ref == "" {
					ref = c.Ref
				}
				if c.Binary != "" {
					fmt.Printf("  - type=%s binary=\"%s %s\" action=%s\n", c.Type, c.Binary, c.Subcommand, c.Action)
				} else {
					fmt.Printf("  - type=%s path=%s action=%s\n", c.Type, ref, c.Action)
				}
			}
		}
		if len(dp.Resources) > 0 {
			fmt.Printf("Resources (%d):\n", len(dp.Resources))
			for _, r := range dp.Resources {
				fmt.Printf("  - %s (%s): %s [%d schema field(s)]\n", r.Name, r.Format, r.Path, len(r.Fields))
			}
		}
	}
	fmt.Printf("Valid:   %t (Errors: %d, Warnings: %d)\n", report.Valid, report.TotalErrors, report.TotalWarnings)
	for _, issue := range report.Issues {
		fmt.Printf("  - [%s] %s: %s\n", issue.Severity, issue.Code, issue.Message)
	}
}

type boolFlagValue interface {
	IsBoolFlag() bool
}

func isFlagBoolOnSet(fs *flag.FlagSet, arg string) bool {
	clean := strings.TrimLeft(strings.TrimSpace(arg), "-")
	if idx := strings.Index(clean, "="); idx != -1 {
		return true
	}
	if clean == "h" || clean == "help" {
		return true
	}
	if fs != nil {
		if f := fs.Lookup(clean); f != nil {
			if bf, ok := f.Value.(boolFlagValue); ok && bf.IsBoolFlag() {
				return true
			}
			return false
		}
	}
	return false
}

// parseFlexibleFlags allows flags and positional arguments in any order, querying fs.Lookup
// for registered boolean flags. When stopAfterFirstPositional is true (e.g. 'okf run'),
// all tokens after the first positional argument are forwarded verbatim to fs.Args() without
// being consumed by okf's FlagSet.
func parseFlexibleFlags(fs *flag.FlagSet, args []string, stopAfterFirstPositional ...bool) error {
	stopAtFirst := len(stopAfterFirstPositional) > 0 && stopAfterFirstPositional[0]
	var flags, nonFlags []string
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			nonFlags = append(nonFlags, args[i+1:]...)
			break
		}
		if strings.HasPrefix(tok, "-") && tok != "-" {
			flags = append(flags, tok)
			if !isFlagBoolOnSet(fs, tok) && i+1 < len(args) && args[i+1] != "--" && !strings.HasPrefix(args[i+1], "-") {
				flags = append(flags, args[i+1])
				i++
			}
		} else {
			if stopAtFirst {
				nonFlags = append(nonFlags, args[i:]...)
				break
			}
			nonFlags = append(nonFlags, tok)
		}
	}
	if len(nonFlags) > 0 {
		return fs.Parse(append(append(flags, "--"), nonFlags...))
	}
	return fs.Parse(flags)
}

func runRun(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	target := fs.String("target", "", "Target triad or dataset name (e.g. 'my_catalog:dataset:resource')")
	jsonOutput := fs.Bool("json", false, "Output execution metrics as JSON")
	bundleDir := fs.String("bundle", "", "Path to bundle root (default: auto-detected)")
	reportPath := fs.String("report", "", "Optional path to write a Markdown ETL run report")
	noSync := fs.Bool("no-sync", false, "Disable automatic safe datapackage.yaml distribution sync")
	paramFlag := fs.String("param", "", "Comma-separated key=val parameters passed to script/notebook")
	parseFlexibleFlags(fs, args, true)

	if len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "Error: missing script path to execute (e.g. 'okf run -target my_dataset pipeline.py').")
		os.Exit(1)
	}

	paramsMap := parseKeyValueCSV(*paramFlag)
	scriptPath := fs.Args()[0]
	scriptArgs := fs.Args()[1:]

	res, err := usecases.ExecuteScript(usecases.RunParams{
		ScriptPath: scriptPath,
		Target:     *target,
		Args:       scriptArgs,
		BundleDir:  *bundleDir,
		ReportPath: *reportPath,
		NoSync:     *noSync,
		Params:     paramsMap,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error executing script: %v\n", err)
		os.Exit(1)
	}

	if *jsonOutput {
		outBytes, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(outBytes))
	} else {
		statusStr := "SUCCESS"
		if !res.Success {
			statusStr = fmt.Sprintf("FAILED (exit %d)", res.ExitCode)
		}
		fmt.Printf("[%s] %s -> %d ms (sha256: %s)\n", statusStr, res.ScriptPath, res.DurationMs, res.ScriptHash[:12])
		if res.Stdout != "" {
			fmt.Print(res.Stdout)
		}
		if res.Stderr != "" {
			fmt.Fprint(os.Stderr, res.Stderr)
		}
	}

	if !res.Success {
		os.Exit(res.ExitCode)
	}
}

func runDiff(args []string) {
	fs := flag.NewFlagSet("diff", flag.ExitOnError)
	jsonOutput := fs.Bool("json", false, "Output diff report as JSON")
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) < 2 {
		fmt.Fprintln(os.Stderr, "Error: 'okf diff' requires <bundle_v1> <bundle_v2>.")
		os.Exit(1)
	}

	report, err := usecases.DiffBundles(fs.Args()[0], fs.Args()[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error computing diff: %v\n", err)
		os.Exit(1)
	}

	if *jsonOutput {
		outBytes, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(outBytes))
		return
	}

	fmt.Printf("Semantic Diff: %s -> %s\n", report.OldTarget, report.NewTarget)
	fmt.Printf("Recommended Version Bump: %s (%d breaking, %d minor, %d patch)\n",
		report.RecommendedBump, report.BreakingChanges, report.MinorChanges, report.PatchChanges)
	for _, c := range report.Changes {
		fmt.Printf("  - [%s] (%s) %s: %s\n", c.Level, c.Category, c.Target, c.Description)
	}
}

func runAttest(args []string) {
	fs := flag.NewFlagSet("attest", flag.ExitOnError)
	receiptFlag := fs.String("receipt", "", "Path to JSON execution receipt or inline JSON receipt string")
	sqlFlag := fs.String("sql", "", "Executed SQL or JSON receipt to verify against sanctioned computation")
	paramFlag := fs.String("param", "", "Comma-separated key=val parameter bindings (e.g. year=2026)")
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "Error: 'okf attest' requires a concept file path (e.g. 'okf attest computations/revenue-ytd.md').")
		os.Exit(1)
	}

	params := parseKeyValueCSV(*paramFlag)
	sqlOrReceipt := strings.TrimSpace(*sqlFlag)
	if strings.TrimSpace(*receiptFlag) != "" {
		sqlOrReceipt = strings.TrimSpace(*receiptFlag)
	}

	verdict, err := usecases.AttestComputation(fs.Args()[0], sqlOrReceipt, params)
	outBytes, _ := json.MarshalIndent(verdict, "", "  ")
	fmt.Println(string(outBytes))
	if err != nil || verdict.Verdict == "refuted" || verdict.Verdict == "error" {
		os.Exit(1)
	}
}

func runTranslate(args []string) {
	fs := flag.NewFlagSet("translate", flag.ExitOnError)
	fromFmt := fs.String("from", "auto", "Source standard ('auto', 'okf', 'dcat', 'ckan', 'datapackage', 'stac', 'schema-org')")
	toFmt := fs.String("to", "dcat", "Target standard ('okf', 'dcat', 'ckan', 'datapackage', 'stac', 'schema-org')")
	viaBin := fs.String("via", "", "Optional external CLI plugin exchanging W3C JSON-LD + _extras via stdin/stdout")
	outPath := fs.String("out", "", "Optional output file path (defaults to stdout)")
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "Error: 'okf translate' requires an input file path or '-' for stdin (e.g. 'okf translate concept.md -to dcat').")
		os.Exit(1)
	}

	inArg := fs.Args()[0]
	var rawBytes []byte
	var err error
	fallbackID := "dataset"
	if inArg == "-" {
		rawBytes, err = io.ReadAll(os.Stdin)
	} else {
		rawBytes, err = os.ReadFile(inArg)
		fallbackID = strings.TrimSuffix(filepath.Base(inArg), filepath.Ext(inArg))
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading input '%s': %v\n", inArg, err)
		os.Exit(1)
	}

	uc := usecases.NewTranslateUseCase()
	translated, err := uc.Translate(context.Background(), rawBytes, inbound.TranslationOptions{
		SourceFormat: *fromFmt,
		TargetFormat: *toFmt,
		ViaPluginBin: *viaBin,
		FallbackID:   fallbackID,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error translating manifest: %v\n", err)
		os.Exit(1)
	}

	if strings.TrimSpace(*outPath) != "" {
		if wErr := os.WriteFile(*outPath, translated, 0644); wErr != nil {
			fmt.Fprintf(os.Stderr, "Error writing output '%s': %v\n", *outPath, wErr)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "[OK] Translated %s -> %s (%d bytes)\n", inArg, *outPath, len(translated))
		return
	}

	fmt.Print(string(translated))
	if len(translated) > 0 && translated[len(translated)-1] != '\n' {
		fmt.Println()
	}
}

func runExec(args []string) {
	fs := flag.NewFlagSet("exec", flag.ExitOnError)
	contractName := fs.String("contract", "", "Optional contract subcommand, binary, or type selector")
	paramFlag := fs.String("param", "", "Comma-separated key=val parameter bindings")
	jsonOutput := fs.Bool("json", false, "Output structured JSON execution envelope")
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "Error: 'okf exec' requires a concept file path, bundle dir, or canonical triad.")
		os.Exit(1)
	}

	_, _, _, _, interactUC := wireMeshDependencies()
	res, err := interactUC.ExecuteContract(context.Background(), inbound.ContractExecutionRequest{
		Target:       fs.Args()[0],
		ContractName: *contractName,
		Params:       parseKeyValueCSV(*paramFlag),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error executing contract: %v\n", err)
		os.Exit(1)
	}

	if *jsonOutput {
		out, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(out))
		return
	}
	fmt.Print(res.Output)
	if len(res.Output) > 0 && res.Output[len(res.Output)-1] != '\n' {
		fmt.Println()
	}
}

func runCatalog(args []string) {
	fs := flag.NewFlagSet("catalog", flag.ExitOnError)
	parseFlexibleFlags(fs, args)

	_, catalogUC, _, _, _ := wireMeshDependencies()
	targetURL := ""
	if len(fs.Args()) > 0 {
		targetURL = fs.Args()[0]
	}

	var cat *domain.Catalog
	var err error
	if targetURL != "" {
		cat, err = catalogUC.Discover(context.Background(), targetURL)
	} else {
		cat, err = catalogUC.DiscoverAll(context.Background())
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Catalog discovery failed: %v\n", err)
		os.Exit(1)
	}
	out, _ := json.MarshalIndent(cat, "", "  ")
	fmt.Println(string(out))
}

func runSearch(args []string) {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: okf search <keyword> [catalog_url]")
		os.Exit(1)
	}
	keyword := fs.Args()[0]
	targetURL := ""
	if len(fs.Args()) > 1 {
		targetURL = fs.Args()[1]
	}

	_, catalogUC, _, _, _ := wireMeshDependencies()
	results, err := catalogUC.Search(context.Background(), targetURL, keyword)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Search failed: %v\n", err)
		os.Exit(1)
	}
	out, _ := json.MarshalIndent(results, "", "  ")
	fmt.Println(string(out))
}

func runQuery(args []string) {
	fs := flag.NewFlagSet("query", flag.ExitOnError)
	filterFlag := fs.String("filter", "", "Comma-separated key=val equality filters")
	limitFlag := fs.Int("limit", 0, "Maximum number of rows to return")
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: okf query <resource_uri_or_triad> [-filter k=v] [-limit N]")
		os.Exit(1)
	}

	_, _, _, queryUC, _ := wireMeshDependencies()
	res, err := queryUC.Query(context.Background(), domain.QueryRequest{
		ResourceURI: fs.Args()[0],
		Filters:     parseKeyValueCSV(*filterFlag),
		Limit:       *limitFlag,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Query failed: %v\n", err)
		os.Exit(1)
	}
	out, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(out))
}

func runSQL(args []string) {
	fs := flag.NewFlagSet("sql", flag.ExitOnError)
	parseFlexibleFlags(fs, args)

	if len(fs.Args()) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: okf sql \"<SELECT ... FROM 'catalogo:dataset:resource'>\"")
		os.Exit(1)
	}

	_, _, _, queryUC, _ := wireMeshDependencies()
	res, err := queryUC.ExecuteSQL(context.Background(), fs.Args()[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "SQL query failed: %v\n", err)
		os.Exit(1)
	}
	out, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(out))
}

type serveOptions struct {
	ServerConfig     httpserver.ServerConfig
	GovStorePath     string
	ACLFilePath      string
	OversightPubSpec string
}

func parseServeOptions(args []string) (serveOptions, error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := fs.String("port", "8000", "TCP port to listen on")
	host := fs.String("host", "127.0.0.1", "Host interface to bind")
	bundleDir := fs.String("bundle", ".", "Local OKF bundle directory whose contracts are projected as MCP tools")
	enableMcp := fs.Bool("mcp", true, "Enable Model Context Protocol (MCP) JSON-RPC 2.0 endpoint (/mcp)")
	enableCors := fs.Bool("cors", true, "Enable CORS headers")
	enableProxy := fs.Bool("proxy", true, "Enable SSRF-guarded /proxy endpoint")
	govStorePath := fs.String("gov-store", "", "Path to persistent RFC-0002 GovernanceStore JSON file")
	aclFilePath := fs.String("acl-file", "", "Path to JSON/YAML Custodian ACL allowlist file")
	oversightPubSpec := fs.String("oversight-pub", "", "Path or hex/PEM/base64 X25519 public key for RFC-0002 AuditEscrow")

	if err := parseFlexibleFlags(fs, args); err != nil {
		return serveOptions{}, err
	}

	return serveOptions{
		ServerConfig: httpserver.ServerConfig{
			Port:        *port,
			Host:        *host,
			EnableProxy: *enableProxy,
			EnableMcp:   *enableMcp,
			EnableCors:  *enableCors,
			BundleDir:   *bundleDir,
		},
		GovStorePath:     strings.TrimSpace(*govStorePath),
		ACLFilePath:      strings.TrimSpace(*aclFilePath),
		OversightPubSpec: strings.TrimSpace(*oversightPubSpec),
	}, nil
}

func buildServeDependencies(opts serveOptions) (httpserver.Dependencies, error) {
	cfg, catalogUC, dataProductUC, queryUC, interactUC := wireMeshDependencies()
	deps := httpserver.Dependencies{
		CatalogUC:     catalogUC,
		DataProductUC: dataProductUC,
		QueryUC:       queryUC,
		TranslateUC:   usecases.NewTranslateUseCase(),
		InteractUC:    interactUC,
		AppConfig:     cfg,
	}

	if opts.GovStorePath != "" {
		govStore, err := storage.NewFileGovernanceStore(opts.GovStorePath)
		if err != nil {
			return httpserver.Dependencies{}, fmt.Errorf("failed initializing persistent governance store at %q: %w", opts.GovStorePath, err)
		}
		deps.GovernanceStore = govStore
	}

	if opts.ACLFilePath != "" {
		acl, err := storage.LoadCustodianACLFile(opts.ACLFilePath)
		if err != nil {
			return httpserver.Dependencies{}, fmt.Errorf("failed loading custodian ACL at %q: %w", opts.ACLFilePath, err)
		}
		deps.CustodianACL = acl
	}

	if opts.OversightPubSpec != "" {
		pubKey, err := domain.LoadOversightX25519PublicKey(opts.OversightPubSpec)
		if err != nil {
			return httpserver.Dependencies{}, fmt.Errorf("failed loading oversight X25519 public key: %w", err)
		}
		deps.OversightPubKey = pubKey
	}

	return deps, nil
}

func runServe(args []string) {
	opts, err := parseServeOptions(args)
	if err != nil {
		os.Exit(2)
	}
	deps, err := buildServeDependencies(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Server configuration error: %v\n", err)
		os.Exit(1)
	}
	if err := httpserver.StartServer(opts.ServerConfig, deps); err != nil {
		fmt.Fprintf(os.Stderr, "Server failed: %v\n", err)
		os.Exit(1)
	}
}

func parseKeyValueCSV(raw string) map[string]string {
	out := make(map[string]string)
	if strings.TrimSpace(raw) == "" {
		return out
	}
	for _, kv := range strings.Split(raw, ",") {
		parts := strings.SplitN(strings.TrimSpace(kv), "=", 2)
		if len(parts) == 2 {
			out[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	return out
}
