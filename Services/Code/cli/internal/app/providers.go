package app

import (
	"fmt"

	"argus-code/internal/config"
	"argus-code/internal/provider"
)

type loadedConfig struct {
	raw *config.ProvidersConfig
}

func loadProviders(workspace, routerURL, serviceKey string) (*config.ProvidersConfig, error) {
	if cfg, ok := config.RouterConfig(routerURL, serviceKey); ok {
		return cfg, nil
	}
	return config.LoadProviders(workspace)
}

func buildProvider(cfg *config.ProvidersConfig, modelID, providerOverride string) (provider.Provider, string, error) {
	m, p, ok := cfg.FindModel(modelID)
	if !ok {
		if modelID == "" {
			if len(cfg.FlattenModels()) == 0 {
				return nil, "", fmt.Errorf("no models configured; add providers.json (see providers.example.json) or set ARGUS_MODEL + provider key in .env")
			}
			m, p, _ = cfg.FindModel(cfg.FlattenModels()[0].ID)
		} else {
			return nil, "", fmt.Errorf("model %q not found in providers.json", modelID)
		}
	}
	if providerOverride != "" {
		p.Type = providerOverride
		m.Provider = providerOverride
	}
	prov := provider.Build(m, p)
	return prov, m.ID, nil
}
