package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/config"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/engine"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/manifests"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/resolvers"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/storage"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/ports/inbound"
	"github.com/datosbolivia/open-knowledge-format/src/usecases"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	// 1. Initialize Configuration
	cfgLoader := config.NewConfigLoader()
	cfg, err := cfgLoader.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading configuration: %v\n", err)
		os.Exit(1)
	}

	// 2. Wire Hexagonal Architecture
	catalogResolver := resolvers.NewLLMSTxtCatalogResolver(cfg.Base.Timeout)
	unifiedReader := manifests.NewUnifiedMetadataReader(cfg.Base.CatalogURL, cfg.Base.Timeout)
	nodeResolver := resolvers.NewNodeDataProductResolver(unifiedReader)
	fileStorage, err := storage.NewFileStorage(cfg.Base.StoragePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing storage: %v\n", err)
		os.Exit(1)
	}
	tabularEngine := engine.NewInMemTabularQueryEngine()

	catalogUC := usecases.NewDiscoverCatalogUseCase(catalogResolver, cfg)
	dataProductUC := usecases.NewResolveDataProductUseCase(nodeResolver, fileStorage, cfg)
	queryUC := usecases.NewQueryDataProductUseCase(tabularEngine, fileStorage, unifiedReader)
	validateUC := usecases.NewValidateUseCase(cfg.Base.Timeout)
	lineageUC := usecases.NewLineageUseCase(cfg.Base.StoragePath, ".")
	translateUC := usecases.NewTranslateUseCase()
	interactUC := usecases.NewInteractUseCase(unifiedReader)

	ctx := context.Background()
	command := os.Args[1]

	switch command {
	case "catalog":
		targetURL := ""
		if len(os.Args) > 2 {
			targetURL = os.Args[2]
		}
		var cat *domain.Catalog
		if targetURL != "" {
			cat, err = catalogUC.Discover(ctx, targetURL)
		} else {
			cat, err = catalogUC.DiscoverAll(ctx)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "Catalog discovery failed: %v\n", err)
			os.Exit(1)
		}
		out, _ := json.MarshalIndent(cat, "", "  ")
		fmt.Println(string(out))

	case "search":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: datamesh search <keyword> [catalog_url]")
			os.Exit(1)
		}
		keyword := os.Args[2]
		targetURL := ""
		if len(os.Args) > 3 {
			targetURL = os.Args[3]
		}
		results, err := catalogUC.Search(ctx, targetURL, keyword)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Search failed: %v\n", err)
			os.Exit(1)
		}
		out, _ := json.MarshalIndent(results, "", "  ")
		fmt.Println(string(out))

	case "get":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: datamesh get <uri_or_url>")
			os.Exit(1)
		}
		dp, err := dataProductUC.Resolve(ctx, os.Args[2])
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to resolve Data Product: %v\n", err)
			os.Exit(1)
		}
		out, _ := json.MarshalIndent(dp, "", "  ")
		fmt.Println(string(out))

	case "translate":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: datamesh translate <input_file> --to <okf|dcat|ckan|datapackage|stac|schema-org> [--from FMT] [--via BIN]")
			os.Exit(1)
		}
		inPath := os.Args[2]
		fromFmt := "auto"
		toFmt := "dcat"
		viaBin := ""
		for i := 3; i < len(os.Args); i++ {
			if (os.Args[i] == "--to" || os.Args[i] == "-t") && i+1 < len(os.Args) {
				toFmt = os.Args[i+1]
				i++
			} else if os.Args[i] == "--from" && i+1 < len(os.Args) {
				fromFmt = os.Args[i+1]
				i++
			} else if os.Args[i] == "--via" && i+1 < len(os.Args) {
				viaBin = os.Args[i+1]
				i++
			}
		}
		rawBytes, rErr := os.ReadFile(inPath)
		if rErr != nil {
			fmt.Fprintf(os.Stderr, "Failed reading '%s': %v\n", inPath, rErr)
			os.Exit(1)
		}
		outBytes, tErr := translateUC.Translate(ctx, rawBytes, inbound.TranslationOptions{
			SourceFormat: fromFmt,
			TargetFormat: toFmt,
			ViaPluginBin: viaBin,
			FallbackID:   strings.TrimSuffix(filepath.Base(inPath), filepath.Ext(inPath)),
		})
		if tErr != nil {
			fmt.Fprintf(os.Stderr, "Translation failed: %v\n", tErr)
			os.Exit(1)
		}
		fmt.Print(string(outBytes))
		if len(outBytes) > 0 && outBytes[len(outBytes)-1] != '\n' {
			fmt.Println()
		}

	case "exec":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: datamesh exec <concept_or_triad> [--contract NAME] [--param k=v]")
			os.Exit(1)
		}
		target := os.Args[2]
		contractName := ""
		params := make(map[string]string)
		for i := 3; i < len(os.Args); i++ {
			if os.Args[i] == "--contract" && i+1 < len(os.Args) {
				contractName = os.Args[i+1]
				i++
			} else if os.Args[i] == "--param" && i+1 < len(os.Args) {
				kv := strings.SplitN(os.Args[i+1], "=", 2)
				if len(kv) == 2 {
					params[kv[0]] = kv[1]
				}
				i++
			}
		}
		res, eErr := interactUC.ExecuteContract(ctx, inbound.ContractExecutionRequest{
			Target:       target,
			ContractName: contractName,
			Params:       params,
		})
		if eErr != nil {
			fmt.Fprintf(os.Stderr, "Contract execution failed: %v\n", eErr)
			os.Exit(1)
		}
		out, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(out))

	case "sql":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: datamesh sql \"<SELECT ... FROM 'catalogo:dataset:resource'>\"")
			os.Exit(1)
		}
		sqlQuery := os.Args[2]
		res, err := queryUC.ExecuteSQL(ctx, sqlQuery)
		if err != nil {
			fmt.Fprintf(os.Stderr, "SQL query failed: %v\n", err)
			os.Exit(1)
		}
		out, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(out))

	case "query":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: datamesh query <resource_uri> [--filter key=val] [--limit N]")
			os.Exit(1)
		}
		resourceURI := os.Args[2]
		filters := make(map[string]string)
		limit := 0

		for i := 3; i < len(os.Args); i++ {
			if os.Args[i] == "--filter" && i+1 < len(os.Args) {
				kv := strings.SplitN(os.Args[i+1], "=", 2)
				if len(kv) == 2 {
					filters[kv[0]] = kv[1]
				}
				i++
			} else if os.Args[i] == "--limit" && i+1 < len(os.Args) {
				if l, err := strconv.Atoi(os.Args[i+1]); err == nil {
					limit = l
				}
				i++
			}
		}

		res, err := queryUC.Query(ctx, domain.QueryRequest{
			ResourceURI: resourceURI,
			Filters:     filters,
			Limit:       limit,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Query failed: %v\n", err)
			os.Exit(1)
		}
		out, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(out))

	case "validate":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "Error: missing target to validate (file, directory bundle, URL, or triad)")
			os.Exit(1)
		}
		target := os.Args[2]
		report, err := validateUC.Validate(ctx, target)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Validation error: %v\n", err)
			os.Exit(1)
		}
		out, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(out))
		if !report.Valid {
			os.Exit(2)
		}

	case "lineage":
		target := ""
		format := "ascii"
		for i := 2; i < len(os.Args); i++ {
			if (os.Args[i] == "--format" || os.Args[i] == "-f") && i+1 < len(os.Args) {
				format = os.Args[i+1]
				i++
			} else if !strings.HasPrefix(os.Args[i], "-") && target == "" {
				target = os.Args[i]
			}
		}

		if target != "" {
			res, err := lineageUC.GetLineage(ctx, target, []string{cfg.Base.StoragePath, "."}, "")
			if err != nil {
				fmt.Fprintf(os.Stderr, "Lineage error: %v\n", err)
				os.Exit(1)
			}
			if format == "mermaid" {
				fmt.Println(res["mermaid"])
			} else if format == "json" {
				out, _ := json.MarshalIndent(res, "", "  ")
				fmt.Println(string(out))
			} else {
				fmt.Println(res["ascii"])
			}
		} else {
			graph, err := lineageUC.BuildGraph(ctx, []string{cfg.Base.StoragePath, "."}, "")
			if err != nil {
				fmt.Fprintf(os.Stderr, "Lineage graph error: %v\n", err)
				os.Exit(1)
			}
			if format == "mermaid" {
				fmt.Println(graph.ToMermaid(""))
			} else if format == "json" {
				out, _ := json.MarshalIndent(graph, "", "  ")
				fmt.Println(string(out))
			} else {
				fmt.Println(graph.ToASCII(""))
			}
		}

	case "config":
		out, _ := json.MarshalIndent(cfg.Sanitized(), "", "  ")
		fmt.Println(string(out))

	case "serve":
		port := "8000"
		host := "127.0.0.1"
		bundleDir := "."
		for i := 2; i < len(os.Args); i++ {
			if (os.Args[i] == "--port" || os.Args[i] == "-p") && i+1 < len(os.Args) {
				port = os.Args[i+1]
				i++
			} else if os.Args[i] == "--host" && i+1 < len(os.Args) {
				host = os.Args[i+1]
				i++
			} else if os.Args[i] == "--bundle" && i+1 < len(os.Args) {
				bundleDir = os.Args[i+1]
				i++
			}
		}

		serverCfg := ServerConfig{
			Port:        port,
			Host:        host,
			EnableProxy: true,
			EnableMcp:   true,
			EnableCors:  true,
			BundleDir:   bundleDir,
		}
		if err := StartDataMeshServer(serverCfg, catalogUC, dataProductUC, queryUC, cfg); err != nil {
			fmt.Fprintf(os.Stderr, "Server failed: %v\n", err)
			os.Exit(1)
		}

	default:
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println("DataMesh Compatibility CLI (OKF/ODKF v0.3 Engine)")
	fmt.Println("Usage:")
	fmt.Println("  datamesh catalog [url]                          Discover federated sovereign catalogs")
	fmt.Println("  datamesh search <keyword> [url]                 Search catalog entries across catalogs")
	fmt.Println("  datamesh get <url_or_path>                      Resolve OKF v0.3 Data Product")
	fmt.Println("  datamesh translate <file> --to <fmt>            Bijectively translate via W3C + _extras")
	fmt.Println("  datamesh exec <concept> [--contract N]          Execute declarative CLI/API contract")
	fmt.Println("  datamesh validate <url_or_path_or_triad>        Validate OKF/ODKF concept, bundle, or triad")
	fmt.Println("  datamesh sql \"<SQL_QUERY>\"                      Execute policy-gated SQL subset over triad URIs")
	fmt.Println("  datamesh query <uri> [--filter k=v] [--limit N] Query tabular resource")
	fmt.Println("  datamesh lineage [target] [--format FORMAT]     Inspect dataset provenance and derivation DAG")
	fmt.Println("  datamesh serve [--port 8000] [--host 127.0.0.1] Launch HTTP REST, CORS proxy, and MCP server")
	fmt.Println("  datamesh config                                 Print active merged configuration")
}
