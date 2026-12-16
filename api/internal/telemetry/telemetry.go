// Package telemetry wires OpenTelemetry into the control plane: traces,
// metrics and logs over OTLP/HTTP to whatever OTEL_EXPORTER_OTLP_ENDPOINT
// names (SigNoz, Jaeger, an OpenTelemetry Collector). Without an endpoint
// every provider is a no-op, so the instrumentation elsewhere costs nothing
// and needs no guards.
//
// Configuration is the standard OTel environment: OTEL_EXPORTER_OTLP_ENDPOINT,
// OTEL_EXPORTER_OTLP_HEADERS (SigNoz cloud: signoz-ingestion-key=...),
// OTEL_SERVICE_NAME (overrides the {platform}-control-plane default),
// OTEL_TRACES_SAMPLER / OTEL_TRACES_SAMPLER_ARG (default: parent-based, every
// trace kept). The headers arrive from SSM like the other secrets.
package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/log/global"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// Config names the service. Version is the build tag (IMAGE_TAG);
// Environment is the stage.
type Config struct {
	ServiceName string
	Version     string
	Environment string
	Log         *slog.Logger
}

// Scope is the instrumentation scope every tracer and meter here is named by.
const Scope = "airstrip/api"

// placeholder is what bootstrap-params.sh writes before an operator sets a
// value; it means "unset", the same as for the Stripe keys.
const placeholder = "PLACEHOLDER"

var (
	mu       sync.Mutex
	enabled  bool
	endpoint string
	headers  map[string]string
)

// Tracer returns the control plane's tracer (a no-op one when telemetry is off).
func Tracer() trace.Tracer { return otel.Tracer(Scope) }

// Enabled reports whether an OTLP endpoint is configured.
func Enabled() bool {
	mu.Lock()
	defer mu.Unlock()
	return enabled
}

// TracesURL is where OTLP/HTTP traces go: OTEL_EXPORTER_OTLP_TRACES_ENDPOINT
// verbatim when set, otherwise the base endpoint plus /v1/traces. "" when off.
func TracesURL() string {
	mu.Lock()
	defer mu.Unlock()
	if !enabled {
		return ""
	}
	if v := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")); v != "" {
		return v
	}
	return strings.TrimRight(endpoint, "/") + "/v1/traces"
}

// Headers are the OTLP request headers (OTEL_EXPORTER_OTLP_HEADERS parsed),
// for the browser forwarder. Never logged.
func Headers() map[string]string {
	mu.Lock()
	defer mu.Unlock()
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		out[k] = v
	}
	return out
}

// Init installs the global providers and propagators. It returns a shutdown
// function that flushes what is buffered; with no endpoint it installs no-op
// providers, logs once, and the shutdown is a no-op.
func Init(ctx context.Context, cfg Config) (func(context.Context) error, error) {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	// W3C trace context and baggage, whether or not anything is exported, so
	// an inbound traceparent still reaches outbound calls and the logs.
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))

	// A placeholder header value (the SSM parameter before an operator sets
	// it) would make the exporters send "PLACEHOLDER" as a header; drop it.
	if h := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_HEADERS")); h == "" || strings.HasPrefix(h, placeholder) {
		_ = os.Unsetenv("OTEL_EXPORTER_OTLP_HEADERS")
	}
	ep := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	if ep == "" || strings.HasPrefix(ep, placeholder) {
		_ = os.Unsetenv("OTEL_EXPORTER_OTLP_ENDPOINT")
		// The globals stay at their no-op defaults; the instruments built on
		// them record nothing.
		setState(false, "", nil)
		initInstruments()
		log.Info("telemetry off: OTEL_EXPORTER_OTLP_ENDPOINT is not set")
		return func(context.Context) error { return nil }, nil
	}
	if _, err := url.Parse(ep); err != nil {
		return nil, errors.New("OTEL_EXPORTER_OTLP_ENDPOINT is not a URL: " + err.Error())
	}
	setState(true, ep, parseHeaders(os.Getenv("OTEL_EXPORTER_OTLP_HEADERS")))

	res, err := resource.New(ctx,
		resource.WithTelemetrySDK(),
		resource.WithAttributes(
			semconv.ServiceName(cfg.ServiceName),
			semconv.ServiceVersion(cfg.Version),
			semconv.DeploymentEnvironmentNameKey.String(cfg.Environment),
			// SigNoz's environment filter reads the older key.
			attribute.String("deployment.environment", cfg.Environment),
		),
		// OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES win over the above.
		resource.WithFromEnv(),
	)
	if err != nil && !errors.Is(err, resource.ErrSchemaURLConflict) {
		return nil, err
	}

	// A signal can be turned off with the standard OTEL_{TRACES,METRICS,LOGS}
	// _EXPORTER=none. Jaeger takes traces only, so local development sets the
	// other two to none and the console stays readable.
	traceExp, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	var metricExp sdkmetric.Exporter
	if signalOn("OTEL_METRICS_EXPORTER") {
		if metricExp, err = otlpmetrichttp.New(ctx); err != nil {
			return nil, err
		}
	}
	var logExp sdklog.Exporter
	if signalOn("OTEL_LOGS_EXPORTER") {
		if logExp, err = otlploghttp.New(ctx); err != nil {
			return nil, err
		}
	}
	// The sampler comes from OTEL_TRACES_SAMPLER (parent-based, ratio 1.0
	// when unset, which is the sandbox default).
	tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(traceExp))
	mopts := []sdkmetric.Option{sdkmetric.WithResource(res)}
	if metricExp != nil {
		mopts = append(mopts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExp, sdkmetric.WithInterval(30*time.Second))))
	}
	mp := sdkmetric.NewMeterProvider(mopts...)
	lopts := []sdklog.LoggerProviderOption{sdklog.WithResource(res)}
	if logExp != nil {
		lopts = append(lopts, sdklog.WithProcessor(sdklog.NewBatchProcessor(logExp)))
	}
	lp := sdklog.NewLoggerProvider(lopts...)
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	global.SetLoggerProvider(lp)
	initInstruments()
	if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
		log.Warn("runtime metrics not started", "err", err)
	}
	log.Info("telemetry on", "endpoint", ep, "service", cfg.ServiceName, "version", cfg.Version,
		"metrics", signalOn("OTEL_METRICS_EXPORTER"), "logs", signalOn("OTEL_LOGS_EXPORTER"))

	return func(ctx context.Context) error {
		return errors.Join(tp.Shutdown(ctx), mp.Shutdown(ctx), lp.Shutdown(ctx))
	}, nil
}

func setState(on bool, ep string, h map[string]string) {
	mu.Lock()
	defer mu.Unlock()
	enabled, endpoint, headers = on, ep, h
}

// parseHeaders reads the OTEL_EXPORTER_OTLP_HEADERS form: key=value pairs
// separated by commas, values URL-encoded per the specification.
func parseHeaders(s string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(pair, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			continue
		}
		v = strings.TrimSpace(v)
		if dec, err := url.QueryUnescape(v); err == nil {
			v = dec
		}
		out[k] = v
	}
	return out
}

// SetAttributes adds attributes to the span on ctx, if there is one. It is
// how the request's user, workspace and app reach the HTTP server span from
// the middleware that learns them.
func SetAttributes(ctx context.Context, kv ...attribute.KeyValue) {
	trace.SpanFromContext(ctx).SetAttributes(kv...)
}

// TraceID is the trace id of the span on ctx, "" when there is none.
func TraceID(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.HasTraceID() {
		return ""
	}
	return sc.TraceID().String()
}

// End finishes a span with the outcome of err: an error status and the
// error recorded, or ok.
func End(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

// signalOn reports whether a signal's exporter is enabled: the standard
// OTEL_*_EXPORTER variable set to "none" turns one off. Anything else, empty
// included, means the OTLP exporter.
func signalOn(env string) bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv(env)), "none")
}
