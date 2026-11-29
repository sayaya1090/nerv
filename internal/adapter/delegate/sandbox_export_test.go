package delegate

import (
	"net/http"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// StartEndpointEgressProxyWithRoundTripperForTest allows unit tests to inspect outbound forward-proxy
// requests (`r.URL.IsAbs()`) without requiring root privileges to bind port 443.
func StartEndpointEgressProxyWithRoundTripperForTest(ep zone.EndpointProfile, rt http.RoundTripper) (EgressProxyHandle, error) {
	return startEndpointEgressProxy(ep, rt, "")
}

// StartAntigravityOAuthProxyForTest launches StartEndpointEgressProxy with an explicit fake agy binary
// so unit tests can exercise the Coordinator-side Antigravity OAuth OpenAI shim deterministically offline.
func StartAntigravityOAuthProxyForTest(ep zone.EndpointProfile, agyBin string) (EgressProxyHandle, error) {
	return startEndpointEgressProxy(ep, nil, agyBin)
}
