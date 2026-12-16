package httpserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStripeCSP(t *testing.T) {
	s := &Server{}
	r := httptest.NewRecorder()
	s.securityHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(r, httptest.NewRequest("GET", "/", nil))
	directives := map[string]string{}
	for _, d := range strings.Split(r.Header().Get("Content-Security-Policy"), ";") {
		f := strings.Fields(d)
		if len(f) > 0 {
			directives[f[0]] = strings.Join(f[1:], " ")
		}
	}
	for _, tc := range []struct{ directive, source string }{{"script-src", "https://js.stripe.com"}, {"frame-src", "https://js.stripe.com"}, {"frame-src", "https://hooks.stripe.com"}, {"connect-src", "https://api.stripe.com"}} {
		if !strings.Contains(directives[tc.directive], tc.source) {
			t.Errorf("%s lacks %s", tc.directive, tc.source)
		}
	}
}
