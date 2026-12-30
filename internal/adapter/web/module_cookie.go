package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Sign one exact GET (including workspace and catalog revision). No credential
// goes into the module URL. The normal package grant is checked again at import.
func (s *Server) moduleSignature(path, query, expiry string) string {
	mac := hmac.New(sha256.New, []byte(s.bundleKey))
	mac.Write([]byte(path + "?" + query + "\n" + expiry))
	return hex.EncodeToString(mac.Sum(nil))
}

const moduleCookie = "nerv_module"

func (s *Server) issueModuleCookie(w http.ResponseWriter, r *http.Request, path string) {
	expiry := strconv.FormatInt(time.Now().Unix()+15, 10)
	value := expiry + "." + s.moduleSignature(path, r.URL.RawQuery, expiry)
	cookie := s.authCookieForRequest(r, moduleCookie, value, path, 15)
	cookie.SameSite = http.SameSiteStrictMode
	http.SetCookie(w, cookie)
}

func (s *Server) validModuleCookie(r *http.Request) bool {
	if s.bundleKey == "" || r.Method != "GET" || !strings.HasPrefix(r.URL.Path, packagePrefix) || (!strings.HasSuffix(r.URL.Path, "/bundle.js") && !strings.HasSuffix(r.URL.Path, "/frame.html")) {
		return false
	}
	cookie, err := r.Cookie(moduleCookie)
	if err != nil {
		return false
	}
	expiry, sig, ok := strings.Cut(cookie.Value, ".")
	until, err := strconv.ParseInt(expiry, 10, 64)
	return ok && err == nil && until > time.Now().Unix() && hmac.Equal([]byte(sig), []byte(s.moduleSignature(r.URL.Path, r.URL.RawQuery, expiry)))
}
