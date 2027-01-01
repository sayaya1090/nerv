package zone

import (
	"errors"
	"strings"
)

func (ep EndpointProfile) OpenSubscription() bool {
	return ep.AuthMode == AuthModeOpenCodex || ep.AuthMode == AuthModeManagedCodex
}

// ValidateOpenCodex checks the declarative contract without looking up credentials.
func (ep EndpointProfile) ValidateOpenCodex() error {
	if !ep.OpenSubscription() {
		if ep.Zone == Open && ep.AuthMode == AuthModeCodexOAuth {
			return errors.New("codex_auth_unsupported: open에서는 호스트 OAuth 대신 open_codex_chatgpt 또는 별도 Responses auth_env를 지정하세요")
		}
		return nil
	}
	if ep.Zone != Open || ep.ApprovedForSecure || strings.TrimSpace(ep.Name) == "" || ep.BaseURL != "" || ep.AuthEnv != "" || len(ep.Harnesses) != 1 || ep.Harnesses[0] != "codex" {
		return errors.New("codex_auth_unsupported: open Codex 구독은 open 전용 codex 프로필에서만 사용합니다. base_url과 auth_env는 비우세요")
	}
	if ep.AuthMode == AuthModeManagedCodex {
		// DeclaredModels can return an unnamed default for other auth modes.
		if model, ok := ep.ResolveModel(""); !ok || model.Name == "" {
			return errors.New("codex_model_unsupported: 기본 모델을 지정하고 기기 로그인 후 계정 지원 여부를 테스트하세요")
		}
	}
	for _, domain := range ep.AllowedDomains {
		if strings.EqualFold(strings.TrimSpace(domain), "chatgpt.com") {
			return nil
		}
	}
	return errors.New("codex_domain_denied: 구독 연결에는 allowed_domains에 chatgpt.com 명시가 필요합니다")
}
