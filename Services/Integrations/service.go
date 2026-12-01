package Integrations

import (
	"context"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/anyscapelabs/argus/Keyring"
	"github.com/anyscapelabs/argus/Services/Shared"
)

// Service refreshes public connector metadata. It never sends local
// connection state to the router: tokens, account bindings and MCP sessions
// remain on this device.
type Service struct {
	Core    *Shared.Core
	Catalog *Catalog
}

func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if err := s.Core.Bootstrap(ctx); err != nil {
		return err
	}
	if s.Catalog == nil {
		cacheDir, err := Shared.CacheDir()
		if err != nil {
			return err
		}
		s.Catalog, err = LoadCached(cacheDir)
		if err != nil {
			return err
		}
	}
	go s.refresh()
	return nil
}

func (s *Service) refresh() {
	if s.Core == nil || s.Core.Store == nil || s.Catalog == nil {
		return
	}
	provider, ok := s.Core.Store.Get().Provider(Shared.RouterProviderID)
	if !ok {
		return
	}
	base := strings.TrimRight(provider.BaseURL, "/")
	if cfg, found, _ := s.Core.DB.GetProviderConfig(Shared.RouterProviderID); found && strings.TrimSpace(cfg.BaseURLOverride) != "" {
		base = strings.TrimRight(cfg.BaseURLOverride, "/")
	}
	key, err := Keyring.GetFor(Shared.RouterProviderID)
	if err != nil {
		return
	}
	cacheDir, err := Shared.CacheDir()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
	defer cancel()
	_ = s.Catalog.Refresh(ctx, base+"/integrations", key, cacheDir)
}
