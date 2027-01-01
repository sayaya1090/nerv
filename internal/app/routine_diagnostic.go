package app

import (
	"fmt"
	"regexp"
	"strings"
)

// Only fixed descriptions and codes leave the classifier. Never include a
// delegate's stderr, response body, environment or prompt in a failure record.
type RoutineDiagnostic struct {
	Stage      string `json:"stage"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	Detail     string `json:"detail,omitempty"`
	Action     string `json:"action"`
	RunID      string `json:"run_id"`
	InquiryID  string `json:"inquiry_id"`
	Runtime    string `json:"runtime"`
	Model      string `json:"model,omitempty"`
	RetryCount int    `json:"retry_count"` // Failed scheduler attempts preceding this run.
}

func (d RoutineDiagnostic) Error() string {
	message := d.Message
	if d.Detail != "" {
		message += " " + d.Detail
	}
	return fmt.Sprintf("%s / %s / %s — %s", d.Stage, d.Code, message, d.Action)
}

var latencyThreshold = regexp.MustCompile(`^p[0-9]{1,2} latency threshold exceeded$`)

var responseStatus = regexp.MustCompile(`\b(?:http(?:/\d(?:\.\d)?)?|status(?: code)?)[ :=]+([45][0-9]{2})\b`)

func diagnoseRoutine(raw string) *RoutineDiagnostic {
	s := strings.ToLower(raw)
	has := func(key string) bool { return strings.Contains(s, key) }
	makeDiag := func(stage, code, message, detail, action string) *RoutineDiagnostic {
		return &RoutineDiagnostic{Stage: stage, Code: code, Message: message, Detail: detail, Action: action}
	}
	switch {
	case latencyThreshold.MatchString(s):
		return makeDiag("monitor", "latency_threshold", s, "", "응답 지연과 임계값을 확인하세요")
	case has("sqlite") && (has("code: 14)") || has("sqlite_cantopen") || has("unable to open database file")):
		return makeDiag("codex_startup", "sqlite_open_failed", "모델 요청 전 상태 DB 열기 실패", "SQLITE_CANTOPEN(14)", "격리 홈의 DB 쓰기 및 상위 경로 메타데이터 권한을 확인하세요")
	case has("failed to initialize sqlite state runtime"):
		return makeDiag("codex_startup", "sqlite_init_failed", "모델 요청 전 상태 DB 초기화 실패", "", "격리 홈의 저장 공간과 DB 권한을 확인하세요")
	case has("codex_domain_denied") || has("open egress blocked") || has("open egress denied"):
		return makeDiag("codex_startup", "domain_denied", "허용 도메인 설정 오류", "", "open 프로필의 allowed_domains와 대상 호스트를 대조하세요. 구독 연결에는 chatgpt.com이 필요합니다")
	case has("codex_model_unsupported"):
		return makeDiag("codex_startup", "model_unsupported", "구독 모델 미지원", "", "프로필과 컴패니언에 계정에서 지원하는 동일한 모델을 지정하고 연결을 테스트하세요")
	case has("codex_scope_denied"):
		return makeDiag("authentication", "scope_denied", "구독 승인 범위 불일치", "", "워크스페이스·open 컴패니언·프로필·모델을 확인한 뒤 연결을 승인하세요")
	case has("codex_subscription_missing"):
		return makeDiag("authentication", "subscription_missing", "open 구독 연결 없음", "", "내장 연결 또는 전용 인증 서비스에서 이 컴패니언과 프로필에 ChatGPT 로그인을 연결하세요")
	case has("codex_broker_unavailable"):
		return makeDiag("authentication", "broker_unavailable", "open 인증 서비스 연결 실패", "", "인증 서비스 상태와 전용 소켓 경로·권한을 확인하세요")
	case has("codex_auth_revoked") || has("token revoked"):
		return makeDiag("authentication", "auth_revoked", "인증 연결 해제", "", "관리자가 해당 open 컴패니언의 계정 연결을 다시 승인해야 합니다")
	case has("codex_auth_expired") || has("token expired") || has("token has expired") || has("expired_token"):
		return makeDiag("authentication", "auth_expired", "인증 만료", "", "해당 open 프로필에서 인증을 갱신하거나 다시 로그인하세요")
	case has("codex_endpoint_invalid"):
		return makeDiag("codex_startup", "endpoint_invalid", "모델 요청 전 엔드포인트 설정 오류", "", "open용 Responses URL과 허용 도메인을 확인하세요")
	case has("codex_auth_unsupported"):
		return makeDiag("authentication", "auth_unsupported", "지원하지 않는 로그인 방식", "", "open 전용 구독을 지원하는 로컬 Codex 앱 서버 또는 별도 Responses 프로필을 선택하세요")
	case has("codex_endpoint_missing"):
		return makeDiag("codex_startup", "endpoint_missing", "모델 요청 전 엔드포인트 누락", "", "컴패니언의 endpoint_profile에 open 전용 구독 또는 Responses 프로필을 지정하세요")
	}
	if m := responseStatus.FindStringSubmatch(s); m != nil {
		if m[1] == "401" || m[1] == "403" {
			return makeDiag("authentication", "auth_denied", "인증 또는 접근 거부", "HTTP "+m[1], "엔드포인트 인증과 모델 접근 권한을 확인하세요")
		}
		return makeDiag("model_call", "http_error", "모델 요청 실패", "HTTP "+m[1], "모델 설정과 제공자 상태 및 호출 한도를 확인하세요")
	}
	switch {
	case has("codex_auth_missing") || has("invalid_api_key") || has("not logged in") || has("authentication required") || has("invalid_grant"):
		return makeDiag("authentication", "auth_missing", "인증 정보 없음 또는 무효", "", "엔드포인트의 auth_env 설정을 확인하세요")
	case has("operation not permitted") || has("eperm"):
		return makeDiag("startup", "operation_denied", "실행 권한 거부", "EPERM", "실행 파일과 샌드박스 정책을 확인하세요")
	case has("permission denied") || has("eacces"):
		return makeDiag("startup", "access_denied", "경로 접근 거부", "EACCES", "실행 파일 및 격리 홈 권한을 확인하세요")
	case has("no such file or directory") || has("executable file not found") || has("enoent"):
		return makeDiag("startup", "file_missing", "실행 파일 또는 초기 설정 없음", "ENOENT", "실행 파일과 격리 홈 초기화를 확인하세요")
	}
	switch {
	case has("native session server exited") || has("unexpected eof") || s == "eof" || has("broken pipe") || has("rpc"):
		return makeDiag("rpc", "rpc_failed", "런타임 통신 실패", "", "app-server 기동 상태와 RPC 연결을 확인하세요")
	case has("model_not_found") || has("unsupported model"):
		return makeDiag("model_call", "model_unavailable", "모델 사용 불가", "", "엔드포인트가 지원하는 모델을 선택하세요")
	default:
		return makeDiag("runtime", "runtime_error", "에이전트 실행 실패", "", "런타임 설정과 연결을 확인하세요")
	}
}

// These are coordinator-generated errors only. No caller-provided text is copied.
func knownRoutineFailure(err error) *RoutineDiagnostic {
	for _, item := range []struct{ code, stage, msg, action string }{
		{"endpoint_error", "startup", "엔드포인트 확인 실패", "좌석에 연결한 프로필을 확인하세요"},
		{"timeout", "rpc", "응답 시간 초과", "연결과 제한 시간을 확인하세요"},
		{"empty_response", "model_call", "에이전트 응답이 비어 있습니다", "모델 응답을 확인하세요"},
		{"workspace_busy", "startup", "작업 공간 사용 중", "기존 작업 종료 후 재시도하세요"},
		{"workspace_error", "startup", "작업 공간 준비 실패", "작업 공간 설정을 확인하세요"},
		{"runtime_unavailable", "startup", "에이전트 실행기 미등록", "좌석 실행기 등록을 확인하세요"},
	} {
		if strings.Contains(err.Error(), "("+item.code+")") {
			return &RoutineDiagnostic{Stage: item.stage, Code: item.code, Message: item.msg, Action: item.action}
		}
	}
	return nil
}
