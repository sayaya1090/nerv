package zone

import (
	"errors"
	"strings"
)

// ValidateOpenCodex checks the declarative contract without looking up credentials.
func (ep EndpointProfile) ValidateOpenCodex() error {
	if ep.AuthMode != AuthModeOpenCodex {
		if ep.Zone == Open && ep.AuthMode == AuthModeCodexOAuth {
			return errors.New("codex_auth_unsupported: open에서는 호스트 OAuth 대신 open_codex_chatgpt 또는 별도 Responses auth_env를 지정하세요")
		}
		return nil
	}
	if ep.Zone != Open || ep.ApprovedForSecure || strings.TrimSpace(ep.Name) == "" || ep.BaseURL != "" || ep.AuthEnv != "" || len(ep.Harnesses) != 1 || ep.Harnesses[0] != "codex" {
		return errors.New("codex_auth_unsupported: open_codex_chatgpt는 open 전용 codex 프로필에서만 사용합니다. base_url과 auth_env는 비우세요")
	}
	for _, domain := range ep.AllowedDomains {
		if strings.EqualFold(strings.TrimSpace(domain), "chatgpt.com") {
			return nil
		}
	}
	return errors.New("codex_domain_denied: 구독 연결에는 allowed_domains에 chatgpt.com 명시가 필요합니다")
}
