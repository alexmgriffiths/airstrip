package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/config"
)

const otlpBatch = `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"evil"}},{"key":"browser","value":{"stringValue":"x"}}]},"scopeSpans":[]}]}`

func TestStampServiceName(t *testing.T) {
	out, err := stampServiceName([]byte(otlpBatch), "airstrip-web")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		ResourceSpans []struct {
			Resource struct {
				Attributes []struct {
					Key   string `json:"key"`
					Value struct {
						S string `json:"stringValue"`
					} `json:"value"`
				} `json:"attributes"`
			} `json:"resource"`
		} `json:"resourceSpans"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	names := 0
	for _, a := range got.ResourceSpans[0].Resource.Attributes {
		if a.Key == "service.name" {
			names++
			if a.Value.S != "airstrip-web" {
				t.Fatalf("service.name = %q", a.Value.S)
			}
		}
	}
	if names != 1 || len(got.ResourceSpans[0].Resource.Attributes) != 2 {
		t.Fatalf("attributes: %+v", got.ResourceSpans[0].Resource.Attributes)
	}
	if _, err := stampServiceName([]byte(`{"resourceSpans":[]}`), "x"); err == nil {
		t.Fatal("empty batch should be rejected")
	}
}

// Without an endpoint the forwarder drops the batch with 204, and a body
// over the cap is refused before anything else happens.
func TestBrowserTracesOffAndOversized(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	s := &Server{cfg: config.Config{PlatformName: "airstrip"}, log: slog.Default()}
	req := httptest.NewRequest(http.MethodPost, "/otel/v1/traces", strings.NewReader(otlpBatch))
	req.Header.Set("Content-Type", "application/json")
	if st, err := s.forwardBrowserTraces(context.Background(), req); st != http.StatusNoContent || err != nil {
		t.Fatalf("telemetry off: got %d %v", st, err)
	}
	big := httptest.NewRequest(http.MethodPost, "/otel/v1/traces", bytes.NewReader(make([]byte, browserTraceLimit+1)))
	big.Header.Set("Content-Type", "application/json")
	if st, _ := s.forwardBrowserTraces(context.Background(), big); st != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized: got %d", st)
	}
	proto := httptest.NewRequest(http.MethodPost, "/otel/v1/traces", strings.NewReader("x"))
	proto.Header.Set("Content-Type", "application/x-protobuf")
	if st, _ := s.forwardBrowserTraces(context.Background(), proto); st != http.StatusUnsupportedMediaType {
		t.Fatalf("protobuf: got %d", st)
	}
}

// The route sits behind the session check: no cookie, no forwarding.
func TestBrowserTracesRequiresSession(t *testing.T) {
	cfg := config.Config{PlatformName: "airstrip", Local: true}
	sessions := auth.NewSessions("test-secret", false)
	signIn := auth.NewGitHub("id", "secret", "http://localhost", nil, sessions, nil, slog.Default())
	srv := New(cfg, slog.Default(), Deps{SignIn: signIn, Sessions: sessions})
	req := httptest.NewRequest(http.MethodPost, "/otel/v1/traces", strings.NewReader(otlpBatch))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: got %d %s", rec.Code, rec.Body.String())
	}
}
