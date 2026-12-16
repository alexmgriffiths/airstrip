package telemetry

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Init without an endpoint must be a no-op: nothing exported, no error, a
// shutdown that returns at once, and spans that do not record.
func TestInitWithoutEndpointIsNoop(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "PLACEHOLDER")
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	shutdown, err := Init(context.Background(), Config{ServiceName: "test-control-plane", Version: "abc", Environment: "test", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	if Enabled() || TracesURL() != "" || len(Headers()) != 0 {
		t.Fatalf("telemetry should be off: enabled=%v url=%q headers=%v", Enabled(), TracesURL(), Headers())
	}
	if _, set := lookupEnv("OTEL_EXPORTER_OTLP_HEADERS"); set {
		t.Fatal("placeholder headers should have been unset")
	}
	_, span := Tracer().Start(context.Background(), "x")
	if span.IsRecording() {
		t.Fatal("span should not record without an endpoint")
	}
	span.End()
	// The instruments must be safe to call.
	RecordDeploymentsActive(context.Background(), 1)
	RecordDeployStep(context.Background(), "build.start", 0, nil)
	CountDBGuardIncident(context.Background(), "notice")
	CountBillingBlocked(context.Background(), "capped")
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "telemetry off") {
		t.Fatalf("expected the one-line notice, got %s", buf.String())
	}
	fields := otel.GetTextMapPropagator().Fields()
	if !slices.Contains(fields, "traceparent") || !slices.Contains(fields, "baggage") {
		t.Fatalf("propagators not installed: %v", fields)
	}
}

func TestParseHeaders(t *testing.T) {
	h := parseHeaders("signoz-ingestion-key=abc%3D123, x-b=2,bad")
	if h["signoz-ingestion-key"] != "abc=123" || h["x-b"] != "2" || len(h) != 2 {
		t.Fatalf("got %v", h)
	}
}

// The stdout handler carries the ids of the span the record was made in.
func TestLogHandlerAddsTraceIDs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(NewLogHandler(slog.NewJSONHandler(&buf, nil)))
	tp := sdktrace.NewTracerProvider()
	ctx, span := tp.Tracer("t").Start(context.Background(), "op")
	log.InfoContext(ctx, "inside")
	span.End()
	want := span.SpanContext().TraceID().String()
	if !strings.Contains(buf.String(), `"trace_id":"`+want+`"`) {
		t.Fatalf("trace id missing from %s", buf.String())
	}
	buf.Reset()
	log.Info("outside")
	if strings.Contains(buf.String(), "trace_id") {
		t.Fatalf("no span, no trace id: %s", buf.String())
	}
}

func lookupEnv(k string) (string, bool) { return os.LookupEnv(k) }

// The deployment instruments record without a provider (a no-op meter),
// so the worker never has to check whether telemetry is on.
func TestDeploymentInstrumentsWithoutProvider(t *testing.T) {
	ctx := context.Background()
	RecordDeployment(ctx, "static", "push", "live", 42*time.Second)
	RecordBuildPhase(ctx, "static", "machine", 23)
	RecordDeployStep(ctx, "build.poll", time.Second, nil)
}

type fakeParams struct {
	values map[string]string
	puts   int
}

func (f *fakeParams) PutSecure(_ context.Context, name, value string, _ map[string]string) error {
	if f.values == nil {
		f.values = map[string]string{}
	}
	f.values[name] = value
	f.puts++
	return nil
}
func (f *fakeParams) GetSecure(_ context.Context, name string) (string, error) {
	v, ok := f.values[name]
	if !ok {
		return "", errors.New("parameter not found")
	}
	return v, nil
}

// The root password is issued once, over a missing or placeholder
// parameter, and left alone afterwards; the header is standard basic auth.
func TestEnsureRootPassword(t *testing.T) {
	ctx := context.Background()
	n := NamesUnder("/airstrip/sandbox/telemetry/")
	if n.RootPassword != "/airstrip/sandbox/telemetry/root-password" || n.MetaDSN != "/airstrip/sandbox/telemetry/meta-dsn" {
		t.Fatalf("names: %+v", n)
	}
	p := &fakeParams{values: map[string]string{n.RootPassword: "PLACEHOLDER"}}
	first, err := EnsureRootPassword(ctx, p, n, nil)
	if err != nil || len(first) < 24 || p.puts != 1 {
		t.Fatalf("issue: %q %v puts=%d", first, err, p.puts)
	}
	again, err := EnsureRootPassword(ctx, p, n, nil)
	if err != nil || again != first || p.puts != 1 {
		t.Fatalf("keep: %q %v puts=%d", again, err, p.puts)
	}
	missing := &fakeParams{}
	if v, err := EnsureRootPassword(ctx, missing, n, nil); err != nil || v == "" || missing.puts != 1 {
		t.Fatalf("missing parameter: %q %v", v, err)
	}
	if h := BasicAuthHeader("telemetry@airstrip.test", "pw"); h != "Authorization=Basic dGVsZW1ldHJ5QGFpcnN0cmlwLnRlc3Q6cHc=" {
		t.Fatalf("header: %q", h)
	}
}
