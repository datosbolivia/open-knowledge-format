package main

import (
	"github.com/datosbolivia/open-knowledge-format/src/adapters/inbound/httpserver"
	"github.com/datosbolivia/open-knowledge-format/src/domain"
	"github.com/datosbolivia/open-knowledge-format/src/usecases"
)

// ServerConfig aliases httpserver.ServerConfig for backward compatibility.
type ServerConfig = httpserver.ServerConfig

// StartDataMeshServer delegates to the shared httpserver.StartServer implementation.
func StartDataMeshServer(
	cfg ServerConfig,
	catalogUC *usecases.DiscoverCatalogUseCase,
	dataProductUC *usecases.ResolveDataProductUseCase,
	queryUC *usecases.QueryDataProductUseCase,
	appCfg domain.Config,
) error {
	return httpserver.StartServer(cfg, httpserver.Dependencies{
		CatalogUC:     catalogUC,
		DataProductUC: dataProductUC,
		QueryUC:       queryUC,
		AppConfig:     appCfg,
	})
}
