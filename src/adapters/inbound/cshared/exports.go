package main

/*
#include <stdlib.h>
*/
import "C"
import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/config"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/engine"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/manifests"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/resolvers"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/storage"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/usecases"
)

var (
	once          sync.Once
	activeConfig  domain.Config
	catalogUC     *usecases.DiscoverCatalogUseCase
	dataProductUC *usecases.ResolveDataProductUseCase
	queryUC       *usecases.QueryDataProductUseCase
	validateUC    *usecases.ValidateUseCase
	lineageUC     *usecases.LineageUseCase
	inmemEngine   *engine.InMemTabularQueryEngine
)

func initRuntime(configJSON string) error {
	cfgLoader := config.NewConfigLoader()
	cfg, err := cfgLoader.Load("")
	if err != nil {
		return err
	}

	if strings.TrimSpace(configJSON) != "" {
		var custom struct {
			CatalogURL  string                       `json:"catalog_url"`
			StoragePath string                       `json:"storage_path"`
			Adapters    map[string]map[string]string `json:"adapters"`
		}
		if err := json.Unmarshal([]byte(configJSON), &custom); err == nil {
			if custom.CatalogURL != "" {
				cfg.Base.CatalogURL = custom.CatalogURL
			}
			if custom.StoragePath != "" {
				cfg.Base.StoragePath = custom.StoragePath
			}
			if custom.Adapters != nil {
				for adp, kv := range custom.Adapters {
					k := strings.ToLower(adp)
					if cfg.Adapters[k] == nil {
						cfg.Adapters[k] = make(map[string]string)
					}
					for key, val := range kv {
						cfg.Adapters[k][strings.ToLower(key)] = val
					}
				}
			}
		}
	}

	activeConfig = cfg
	unifiedReader := manifests.NewUnifiedMetadataReader(cfg.Base.CatalogURL, cfg.Base.Timeout)
	catalogResolver := resolvers.NewLLMSTxtCatalogResolver(cfg.Base.Timeout)
	nodeResolver := resolvers.NewNodeDataProductResolver(unifiedReader)
	catalogUC = usecases.NewDiscoverCatalogUseCase(catalogResolver, cfg)
	validateUC = usecases.NewValidateUseCase(cfg.Base.Timeout)
	lineageUC = usecases.NewLineageUseCase(cfg.Base.StoragePath, ".")

	fileStorage, err := storage.NewFileStorage(cfg.Base.StoragePath)
	if err != nil {
		fallbackPath := filepath.Join(os.TempDir(), "datamesh-cache")
		fileStorage, _ = storage.NewFileStorage(fallbackPath)
	}

	dataProductUC = usecases.NewResolveDataProductUseCase(nodeResolver, fileStorage, cfg)
	inmemEngine = engine.NewInMemTabularQueryEngine()
	queryUC = usecases.NewQueryDataProductUseCase(inmemEngine, fileStorage, unifiedReader)
	return nil
}

//export DataMeshInit
func DataMeshInit(configJSON *C.char) *C.char {
	var cfgStr string
	if configJSON != nil {
		cfgStr = C.GoString(configJSON)
	}

	var initErr error
	once.Do(func() {
		initErr = initRuntime(cfgStr)
	})

	if initErr != nil {
		return makeJSONResponse(nil, initErr)
	}
	return makeJSONResponse(map[string]interface{}{"status": "initialized", "config": activeConfig.Sanitized()}, nil)
}

//export DataMeshDiscoverCatalog
func DataMeshDiscoverCatalog(catalogURL *C.char) *C.char {
	ensureInit()
	var urlStr string
	if catalogURL != nil {
		urlStr = C.GoString(catalogURL)
	}

	cat, err := catalogUC.Discover(context.Background(), urlStr)
	return makeJSONResponse(cat, err)
}

//export DataMeshSearchCatalog
func DataMeshSearchCatalog(keyword *C.char, catalogURL *C.char) *C.char {
	ensureInit()
	if keyword == nil {
		return makeJSONResponse(nil, errors.New("empty search keyword"))
	}
	kw := C.GoString(keyword)
	var urlStr string
	if catalogURL != nil {
		urlStr = C.GoString(catalogURL)
	}

	entries, err := catalogUC.Search(context.Background(), urlStr, kw)
	return makeJSONResponse(entries, err)
}

//export DataMeshResolveDataProduct
func DataMeshResolveDataProduct(uri *C.char) *C.char {
	ensureInit()
	if uri == nil {
		return makeJSONResponse(nil, domain.ErrInvalidCatalogURL)
	}

	dp, err := dataProductUC.Resolve(context.Background(), C.GoString(uri))
	return makeJSONResponse(dp, err)
}

//export DataMeshQueryResource
func DataMeshQueryResource(resourceURI *C.char, queryOptionsJSON *C.char) *C.char {
	ensureInit()
	if resourceURI == nil {
		return makeJSONResponse(nil, errors.New("empty resource URI"))
	}
	resURI := C.GoString(resourceURI)

	var req domain.QueryRequest
	req.ResourceURI = resURI
	if queryOptionsJSON != nil {
		optsStr := C.GoString(queryOptionsJSON)
		if strings.TrimSpace(optsStr) != "" {
			_ = json.Unmarshal([]byte(optsStr), &req)
		}
	}

	res, err := queryUC.Query(context.Background(), req)
	return makeJSONResponse(res, err)
}

//export DataMeshExecuteSQL
func DataMeshExecuteSQL(sqlQuery *C.char, optionsJSON *C.char) *C.char {
	ensureInit()
	if sqlQuery == nil {
		return makeJSONResponse(nil, errors.New("empty SQL query"))
	}
	queryStr := C.GoString(sqlQuery)

	var opts domain.QueryOptions
	if optionsJSON != nil {
		optsStr := C.GoString(optionsJSON)
		if strings.TrimSpace(optsStr) != "" {
			_ = json.Unmarshal([]byte(optsStr), &opts)
		}
	}

	res, err := queryUC.ExecuteSQLWithOptions(context.Background(), queryStr, opts)
	return makeJSONResponse(res, err)
}

//export DataMeshValidate
func DataMeshValidate(target *C.char) *C.char {
	ensureInit()
	if target == nil {
		return makeJSONResponse(nil, errors.New("empty validation target"))
	}
	targetStr := C.GoString(target)
	report, err := validateUC.Validate(context.Background(), targetStr)
	return makeJSONResponse(report, err)
}

//export DataMeshGetLineage
func DataMeshGetLineage(target *C.char, optionsJSON *C.char) *C.char {
	ensureInit()
	if target == nil {
		return makeJSONResponse(nil, errors.New("empty target dataset"))
	}
	targetStr := C.GoString(target)
	var opts struct {
		SearchDirs []string `json:"search_dirs"`
		CatalogURL string   `json:"catalog_url"`
	}
	if optionsJSON != nil {
		optsStr := C.GoString(optionsJSON)
		if strings.TrimSpace(optsStr) != "" {
			_ = json.Unmarshal([]byte(optsStr), &opts)
		}
	}

	res, err := lineageUC.GetLineage(context.Background(), targetStr, opts.SearchDirs, opts.CatalogURL)
	return makeJSONResponse(res, err)
}

//export DataMeshLineageGraph
func DataMeshLineageGraph(optionsJSON *C.char) *C.char {
	ensureInit()
	var opts struct {
		SearchDirs []string `json:"search_dirs"`
		CatalogURL string   `json:"catalog_url"`
	}
	if optionsJSON != nil {
		optsStr := C.GoString(optionsJSON)
		if strings.TrimSpace(optsStr) != "" {
			_ = json.Unmarshal([]byte(optsStr), &opts)
		}
	}

	graph, err := lineageUC.BuildGraph(context.Background(), opts.SearchDirs, opts.CatalogURL)
	return makeJSONResponse(graph, err)
}

//export DataMeshEvaluatePolicy
func DataMeshEvaluatePolicy(policyStr *C.char, sqlQueryStr *C.char, identityJSON *C.char) *C.char {
	ensureInit()
	policy := ""
	if policyStr != nil {
		policy = C.GoString(policyStr)
	}
	sqlQuery := ""
	if sqlQueryStr != nil {
		sqlQuery = C.GoString(sqlQueryStr)
	}

	var identity domain.UserIdentity
	if identityJSON != nil {
		raw := C.GoString(identityJSON)
		if strings.TrimSpace(raw) != "" {
			_ = json.Unmarshal([]byte(raw), &identity)
		}
	}

	decision := domain.EvaluateQueryAccess(policy, identity, sqlQuery)
	return makeJSONResponse(decision, nil)
}

//export DataMeshVerifySignature
func DataMeshVerifySignature(pubKeyHex *C.char, messageStr *C.char, signatureHex *C.char) *C.char {
	ensureInit()
	if pubKeyHex == nil || messageStr == nil || signatureHex == nil {
		return makeJSONResponse(nil, errors.New("missing required arguments for signature verification"))
	}

	pubKey := C.GoString(pubKeyHex)
	msg := []byte(C.GoString(messageStr))
	sig := C.GoString(signatureHex)

	valid, err := domain.VerifyEd25519Signature(pubKey, msg, sig)
	if err != nil {
		return makeJSONResponse(nil, err)
	}
	return makeJSONResponse(map[string]interface{}{"valid": valid}, nil)
}

//export DataMeshComputeEffectivePolicy
func DataMeshComputeEffectivePolicy(policyJSON *C.char, identityJSON *C.char) *C.char {
	ensureInit()
	policyStr := ""
	if policyJSON != nil {
		policyStr = C.GoString(policyJSON)
	}

	var identity domain.UserIdentity
	if identityJSON != nil {
		raw := C.GoString(identityJSON)
		if strings.TrimSpace(raw) != "" {
			_ = json.Unmarshal([]byte(raw), &identity)
		}
	}

	gp, err := domain.ParseGranularPolicy(policyStr)
	if err != nil {
		return makeJSONResponse(nil, err)
	}

	profile := domain.ComputeEffectivePolicy(gp, identity)
	return makeJSONResponse(profile, nil)
}

//export DataMeshParseOpenSSHKey
func DataMeshParseOpenSSHKey(sshKeyStr *C.char) *C.char {
	ensureInit()
	if sshKeyStr == nil {
		return makeJSONResponse(nil, errors.New("empty SSH key string"))
	}
	rawStr := C.GoString(sshKeyStr)
	_, hexKey, err := domain.ParseOpenSSHEd25519PublicKey(rawStr)
	if err != nil {
		return makeJSONResponse(nil, err)
	}
	return makeJSONResponse(map[string]interface{}{
		"public_key_hex": hexKey,
		"key_type":       "ssh-ed25519",
	}, nil)
}

//export DataMeshVerifyGitHubIdentity
func DataMeshVerifyGitHubIdentity(didStr *C.char, claimedPubKey *C.char, githubKeysRaw *C.char) *C.char {
	ensureInit()
	if didStr == nil || claimedPubKey == nil || githubKeysRaw == nil {
		return makeJSONResponse(nil, errors.New("missing required arguments for GitHub identity verification"))
	}
	did := C.GoString(didStr)
	claimed := C.GoString(claimedPubKey)
	ghKeys := C.GoString(githubKeysRaw)

	matched, username, hexKey, err := domain.VerifyGitHubDID(did, claimed, ghKeys)
	if err != nil {
		return makeJSONResponse(nil, err)
	}

	return makeJSONResponse(map[string]interface{}{
		"matched":        matched,
		"username":       username,
		"public_key_hex": hexKey,
		"did":            did,
	}, nil)
}

//export DataMeshResolveConceptCorrespondences
func DataMeshResolveConceptCorrespondences(sourceMappingJSON *C.char, targetMappingJSON *C.char, conceptCatalogJSON *C.char) *C.char {
	ensureInit()
	var srcMap, tgtMap domain.SemanticFieldMapping
	if sourceMappingJSON != nil {
		_ = json.Unmarshal([]byte(C.GoString(sourceMappingJSON)), &srcMap)
	}
	if targetMappingJSON != nil {
		_ = json.Unmarshal([]byte(C.GoString(targetMappingJSON)), &tgtMap)
	}
	catalog := make(map[string]domain.ConceptNodeSKOS)
	if conceptCatalogJSON != nil {
		rawCat := strings.TrimSpace(C.GoString(conceptCatalogJSON))
		if rawCat != "" {
			_ = json.Unmarshal([]byte(rawCat), &catalog)
		}
	}

	semUC := usecases.NewSemanticAlignmentUseCase()
	corrs := semUC.ResolveConceptCorrespondences(srcMap, tgtMap, catalog)
	return makeJSONResponse(corrs, nil)
}

//export DataMeshGenerateCrossDatasetJoinSQL
func DataMeshGenerateCrossDatasetJoinSQL(sourceMappingJSON *C.char, sourceAlias *C.char, targetMappingJSON *C.char, targetAlias *C.char, conceptCatalogJSON *C.char) *C.char {
	ensureInit()
	var srcMap, tgtMap domain.SemanticFieldMapping
	if sourceMappingJSON != nil {
		_ = json.Unmarshal([]byte(C.GoString(sourceMappingJSON)), &srcMap)
	}
	if targetMappingJSON != nil {
		_ = json.Unmarshal([]byte(C.GoString(targetMappingJSON)), &tgtMap)
	}
	srcAliasStr := ""
	if sourceAlias != nil {
		srcAliasStr = C.GoString(sourceAlias)
	}
	tgtAliasStr := ""
	if targetAlias != nil {
		tgtAliasStr = C.GoString(targetAlias)
	}
	catalog := make(map[string]domain.ConceptNodeSKOS)
	if conceptCatalogJSON != nil {
		rawCat := strings.TrimSpace(C.GoString(conceptCatalogJSON))
		if rawCat != "" {
			_ = json.Unmarshal([]byte(rawCat), &catalog)
		}
	}

	semUC := usecases.NewSemanticAlignmentUseCase()
	joinSQL, err := semUC.GenerateCrossDatasetJoinSQL(srcMap, srcAliasStr, tgtMap, tgtAliasStr, catalog)
	return makeJSONResponse(map[string]interface{}{"join_sql": joinSQL}, err)
}

//export DataMeshTranslateManifest
func DataMeshTranslateManifest(contentStr *C.char, sourceFormat *C.char, targetFormat *C.char) *C.char {
	ensureInit()
	if contentStr == nil || targetFormat == nil {
		return makeJSONResponse(nil, errors.New("missing contentStr or targetFormat for manifest translation"))
	}
	srcFmt := "auto"
	if sourceFormat != nil {
		if s := strings.TrimSpace(C.GoString(sourceFormat)); s != "" {
			srcFmt = s
		}
	}
	tgtFmt := strings.TrimSpace(C.GoString(targetFormat))
	outBytes, err := domain.TranslateManifestBytes([]byte(C.GoString(contentStr)), srcFmt, tgtFmt, "dataset")
	if err != nil {
		return makeJSONResponse(nil, err)
	}
	return makeJSONResponse(map[string]interface{}{
		"source_format": srcFmt,
		"target_format": tgtFmt,
		"output":        string(outBytes),
	}, nil)
}

//export DataMeshDiffBundles
func DataMeshDiffBundles(oldPath *C.char, newPath *C.char) *C.char {
	ensureInit()
	if oldPath == nil || newPath == nil {
		return makeJSONResponse(nil, errors.New("missing oldPath or newPath for bundle diff"))
	}
	rep, err := usecases.DiffBundles(C.GoString(oldPath), C.GoString(newPath))
	return makeJSONResponse(rep, err)
}

//export DataMeshAttestComputation
func DataMeshAttestComputation(conceptPath *C.char, actualSQL *C.char, actualResultJSON *C.char) *C.char {
	ensureInit()
	if conceptPath == nil {
		return makeJSONResponse(nil, errors.New("missing conceptPath for computation attestation"))
	}
	sqlStr := ""
	if actualSQL != nil {
		sqlStr = C.GoString(actualSQL)
	}
	resMap := make(map[string]string)
	if actualResultJSON != nil {
		raw := strings.TrimSpace(C.GoString(actualResultJSON))
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &resMap)
		}
	}
	verdict, err := usecases.AttestComputation(C.GoString(conceptPath), sqlStr, resMap)
	return makeJSONResponse(verdict, err)
}

//export DataMeshFreeString
func DataMeshFreeString(ptr *C.char) {
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
}

func ensureInit() {
	once.Do(func() {
		_ = initRuntime("")
	})
}

func makeJSONResponse(data interface{}, err error) *C.char {
	resp := map[string]interface{}{
		"success": err == nil,
	}
	if err != nil {
		resp["error"] = err.Error()
	} else {
		resp["data"] = data
	}

	bytes, _ := json.Marshal(resp)
	return C.CString(string(bytes))
}

func main() {}
