package app

import "github.com/sayaya1090/nerv/internal/port"

func (s *Service) RuntimePlugins() map[string]port.RuntimePlugin {
	out := map[string]port.RuntimePlugin{}
	for name, d := range s.delegates {
		if p, ok := d.(port.RuntimeReporter); ok {
			if status, managed := p.RuntimePlugin(); managed {
				out[name] = status
			}
		}
	}
	return out
}
