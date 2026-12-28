package app

import (
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// QuotaReader exposes only the read capability, not the execution adapter.
func (s *Service) QuotaReader(z zone.Zone, name, endpoint string) port.ProviderQuotaReader {
	if z != zone.Secure || endpoint != "" || name != "codex" || s.DeploymentTier().ForbidsOpenZone() {
		return nil
	}
	reader, _ := s.delegates[name].(port.ProviderQuotaReader)
	return reader
}
