package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"airstrip/api/internal/telemetry"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// browserTraceLimit caps one OTLP/JSON batch from the browser.
const browserTraceLimit = 1 << 20

// forwardClient posts browser batches to the OTLP endpoint; traced like
// every other outbound call.
var forwardClient = &http.Client{Timeout: 10 * time.Second, Transport: otelhttp.NewTransport(http.DefaultTransport)}

// handleBrowserTraces is the same-origin OTLP ingest for the UI: a signed-in
// browser posts OTLP/JSON to /otel/v1/traces and the control plane forwards
// it, with the configured headers, to the backend it uses itself. The
// resource's service.name is set to {platform}-web here, whatever the page
// sent, so browser spans can never impersonate the control plane. Protobuf
// is refused (the attribute cannot be rewritten without decoding it). With
// telemetry off the body is dropped and the answer is 204.
func (s *Server) handleBrowserTraces(w http.ResponseWriter, r *http.Request) {
	status, err := s.forwardBrowserTraces(r.Context(), r)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	w.WriteHeader(status)
}

// forwardBrowserTraces reads, rewrites and forwards one batch. It returns
// the status to answer with; a non-nil error carries the message.
func (s *Server) forwardBrowserTraces(ctx context.Context, r *http.Request) (int, error) {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return http.StatusUnsupportedMediaType, errors.New("send OTLP/JSON (Content-Type: application/json)")
	}
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, browserTraceLimit))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return http.StatusRequestEntityTooLarge, errors.New("trace batch is over 1 MB")
		}
		return http.StatusBadRequest, err
	}
	target := telemetry.TracesURL()
	if target == "" {
		return http.StatusNoContent, nil
	}
	out, err := stampServiceName(body, s.cfg.PlatformName+"-web")
	if err != nil {
		return http.StatusBadRequest, errors.New("invalid OTLP/JSON: " + err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(out))
	if err != nil {
		return http.StatusInternalServerError, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range telemetry.Headers() {
		req.Header.Set(k, v)
	}
	resp, err := forwardClient.Do(req)
	if err != nil {
		s.log.Warn("browser traces not forwarded", "err", err)
		return http.StatusBadGateway, errors.New("the telemetry backend did not answer")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		s.log.Warn("telemetry backend refused browser traces", "status", resp.StatusCode)
		return http.StatusBadGateway, errors.New("the telemetry backend refused the batch")
	}
	return http.StatusAccepted, nil
}

// stampServiceName sets service.name on every resource in an OTLP/JSON
// ExportTraceServiceRequest, adding the attribute where it is missing.
func stampServiceName(body []byte, name string) ([]byte, error) {
	var req struct {
		ResourceSpans []struct {
			Resource   map[string]json.RawMessage `json:"resource"`
			ScopeSpans json.RawMessage            `json:"scopeSpans"`
			SchemaURL  string                     `json:"schemaUrl,omitempty"`
		} `json:"resourceSpans"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, err
	}
	if len(req.ResourceSpans) == 0 {
		return nil, errors.New("no resourceSpans")
	}
	stamp := map[string]any{"key": "service.name", "value": map[string]any{"stringValue": name}}
	for i := range req.ResourceSpans {
		res := req.ResourceSpans[i].Resource
		if res == nil {
			res = map[string]json.RawMessage{}
			req.ResourceSpans[i].Resource = res
		}
		var attrs []map[string]any
		if raw, ok := res["attributes"]; ok && len(raw) > 0 {
			if err := json.Unmarshal(raw, &attrs); err != nil {
				return nil, err
			}
		}
		kept := attrs[:0]
		for _, a := range attrs {
			if a["key"] != "service.name" {
				kept = append(kept, a)
			}
		}
		kept = append(kept, stamp)
		b, err := json.Marshal(kept)
		if err != nil {
			return nil, err
		}
		res["attributes"] = b
	}
	return json.Marshal(req)
}
