//go:build js && wasm
// +build js,wasm

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"syscall/js"
	"time"

	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/config"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/engine"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/manifests"
	"github.com/datosbolivia/open-knowledge-format/src/adapters/outbound/resolvers"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/usecases"
)

func main() {
	c := make(chan struct{}, 0)

	cfgLoader := config.NewConfigLoader()
	cfg, _ := cfgLoader.Load("")

	catalogResolver := resolvers.NewLLMSTxtCatalogResolver(15 * time.Second)
	unifiedReader := manifests.NewUnifiedMetadataReader(cfg.Base.CatalogURL, 15*time.Second)
	nodeResolver := resolvers.NewNodeDataProductResolver(unifiedReader)
	inmemEngine := engine.NewInMemTabularQueryEngine()

	catalogUC := usecases.NewDiscoverCatalogUseCase(catalogResolver, cfg)
	dataProductUC := usecases.NewResolveDataProductUseCase(nodeResolver, nil, cfg)
	queryUC := usecases.NewQueryDataProductUseCase(inmemEngine, nil, unifiedReader)
	validateUC := usecases.NewValidateUseCase(15 * time.Second)

	dataMeshObj := js.Global().Get("Object").New()

	// Promise-based discover
	dataMeshObj.Set("discover", js.FuncOf(func(this js.Value, args []js.Value) interface{} {
		targetURL := ""
		if len(args) > 0 && !args[0].IsNull() && !args[0].IsUndefined() {
			targetURL = args[0].String()
		}

		handler := js.FuncOf(func(pThis js.Value, pArgs []js.Value) interface{} {
			resolve := pArgs[0]
			reject := pArgs[1]

			go func() {
				cat, err := catalogUC.Discover(context.Background(), targetURL)
				if err != nil {
					reject.Invoke(js.ValueOf(err.Error()))
					return
				}
				bytes, _ := json.Marshal(cat)
				parsed := js.Global().Get("JSON").Call("parse", string(bytes))
				resolve.Invoke(parsed)
			}()
			return nil
		})

		return js.Global().Get("Promise").New(handler)
	}))

	// Promise-based search
	dataMeshObj.Set("search", js.FuncOf(func(this js.Value, args []js.Value) interface{} {
		if len(args) == 0 {
			return js.ValueOf("missing search keyword")
		}
		keyword := args[0].String()
		targetURL := ""
		if len(args) > 1 && !args[1].IsNull() && !args[1].IsUndefined() {
			targetURL = args[1].String()
		}

		handler := js.FuncOf(func(pThis js.Value, pArgs []js.Value) interface{} {
			resolve := pArgs[0]
			reject := pArgs[1]

			go func() {
				entries, err := catalogUC.Search(context.Background(), targetURL, keyword)
				if err != nil {
					reject.Invoke(js.ValueOf(err.Error()))
					return
				}
				bytes, _ := json.Marshal(entries)
				parsed := js.Global().Get("JSON").Call("parse", string(bytes))
				resolve.Invoke(parsed)
			}()
			return nil
		})

		return js.Global().Get("Promise").New(handler)
	}))

	// Promise-based resolve / get
	dataMeshObj.Set("resolve", js.FuncOf(func(this js.Value, args []js.Value) interface{} {
		if len(args) == 0 {
			return js.ValueOf("missing URI")
		}
		targetURI := args[0].String()

		handler := js.FuncOf(func(pThis js.Value, pArgs []js.Value) interface{} {
			resolve := pArgs[0]
			reject := pArgs[1]

			go func() {
				dp, err := dataProductUC.Resolve(context.Background(), targetURI)
				if err != nil {
					reject.Invoke(js.ValueOf(err.Error()))
					return
				}
				bytes, _ := json.Marshal(dp)
				parsed := js.Global().Get("JSON").Call("parse", string(bytes))
				resolve.Invoke(parsed)
			}()
			return nil
		})

		return js.Global().Get("Promise").New(handler)
	}))
	dataMeshObj.Set("get", dataMeshObj.Get("resolve"))

	// Promise-based query
	dataMeshObj.Set("query", js.FuncOf(func(this js.Value, args []js.Value) interface{} {
		if len(args) == 0 {
			return js.ValueOf("missing resource URI")
		}
		resURI := args[0].String()
		var req domain.QueryRequest
		req.ResourceURI = resURI
		if len(args) > 1 && !args[1].IsNull() && !args[1].IsUndefined() {
			optsJSON := args[1].String()
			_ = json.Unmarshal([]byte(optsJSON), &req)
		}

		handler := js.FuncOf(func(pThis js.Value, pArgs []js.Value) interface{} {
			resolve := pArgs[0]
			reject := pArgs[1]

			go func() {
				res, err := queryUC.Query(context.Background(), req)
				if err != nil {
					reject.Invoke(js.ValueOf(err.Error()))
					return
				}
				bytes, _ := json.Marshal(res)
				parsed := js.Global().Get("JSON").Call("parse", string(bytes))
				resolve.Invoke(parsed)
			}()
			return nil
		})

		return js.Global().Get("Promise").New(handler)
	}))

	// Promise-based executeSQL
	dataMeshObj.Set("executeSQL", js.FuncOf(func(this js.Value, args []js.Value) interface{} {
		if len(args) == 0 {
			return js.ValueOf("missing SQL query")
		}
		queryStr := args[0].String()
		var opts domain.QueryOptions
		if len(args) > 1 && !args[1].IsNull() && !args[1].IsUndefined() {
			optsJSON := args[1].String()
			_ = json.Unmarshal([]byte(optsJSON), &opts)
		}

		handler := js.FuncOf(func(pThis js.Value, pArgs []js.Value) interface{} {
			resolve := pArgs[0]
			reject := pArgs[1]

			go func() {
				res, err := queryUC.ExecuteSQLWithOptions(context.Background(), queryStr, opts)
				if err != nil {
					reject.Invoke(js.ValueOf(err.Error()))
					return
				}
				bytes, _ := json.Marshal(res)
				parsed := js.Global().Get("JSON").Call("parse", string(bytes))
				resolve.Invoke(parsed)
			}()
			return nil
		})

		return js.Global().Get("Promise").New(handler)
	}))

	// Promise-based validate
	dataMeshObj.Set("validate", js.FuncOf(func(this js.Value, args []js.Value) interface{} {
		target := ""
		if len(args) > 0 && !args[0].IsNull() && !args[0].IsUndefined() {
			target = args[0].String()
		}

		handler := js.FuncOf(func(pThis js.Value, pArgs []js.Value) interface{} {
			resolve := pArgs[0]
			reject := pArgs[1]

			go func() {
				report, err := validateUC.Validate(context.Background(), target)
				if err != nil {
					reject.Invoke(js.ValueOf(err.Error()))
					return
				}
				bytes, _ := json.Marshal(report)
				parsed := js.Global().Get("JSON").Call("parse", string(bytes))
				resolve.Invoke(parsed)
			}()
			return nil
		})

		return js.Global().Get("Promise").New(handler)
	}))

	// Promise-based bijective W3C + _extras manifest translation
	dataMeshObj.Set("translate", js.FuncOf(func(this js.Value, args []js.Value) interface{} {
		if len(args) < 2 {
			return js.ValueOf("usage: translate(content, targetFormat, [sourceFormat])")
		}
		content := args[0].String()
		targetFmt := args[1].String()
		sourceFmt := "auto"
		if len(args) > 2 && !args[2].IsNull() && !args[2].IsUndefined() {
			sourceFmt = args[2].String()
		}

		handler := js.FuncOf(func(pThis js.Value, pArgs []js.Value) interface{} {
			resolve := pArgs[0]
			reject := pArgs[1]

			go func() {
				outBytes, err := domain.TranslateManifestBytes([]byte(content), sourceFmt, targetFmt, "dataset")
				if err != nil {
					reject.Invoke(js.ValueOf(err.Error()))
					return
				}
				resolve.Invoke(js.ValueOf(string(outBytes)))
			}()
			return nil
		})

		return js.Global().Get("Promise").New(handler)
	}))

	// Synchronous config getter
	dataMeshObj.Set("getConfig", js.FuncOf(func(this js.Value, args []js.Value) interface{} {
		bytes, _ := json.Marshal(cfg)
		return js.Global().Get("JSON").Call("parse", string(bytes))
	}))

	js.Global().Set("DataMesh", dataMeshObj)
	js.Global().Set("OKF", dataMeshObj)
	fmt.Println("OKF / DataMesh Core WASM runtime initialized")

	<-c
}
