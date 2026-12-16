package telemetry

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel/trace"
)

// NewLogHandler fans every record out to base (the JSON handler on stdout,
// with trace_id and span_id added when the record was made inside a span)
// and to the OTel log bridge, which ships it over OTLP correlated with the
// span. Call it after Init so the bridge sees the installed provider.
func NewLogHandler(base slog.Handler) slog.Handler {
	return &fanout{handlers: []slog.Handler{&traceIDs{base}, otelslog.NewHandler(Scope)}}
}

// traceIDs adds the span's ids to the stdout line, so a log line pasted
// into a ticket can be looked up in the tracing backend.
type traceIDs struct{ slog.Handler }

func (h *traceIDs) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
		r = r.Clone()
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h *traceIDs) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &traceIDs{h.Handler.WithAttrs(attrs)}
}

func (h *traceIDs) WithGroup(name string) slog.Handler { return &traceIDs{h.Handler.WithGroup(name)} }

type fanout struct{ handlers []slog.Handler }

func (f *fanout) Enabled(ctx context.Context, l slog.Level) bool {
	for _, h := range f.handlers {
		if h.Enabled(ctx, l) {
			return true
		}
	}
	return false
}

func (f *fanout) Handle(ctx context.Context, r slog.Record) error {
	var first error
	for _, h := range f.handlers {
		if !h.Enabled(ctx, r.Level) {
			continue
		}
		if err := h.Handle(ctx, r.Clone()); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (f *fanout) WithAttrs(attrs []slog.Attr) slog.Handler {
	out := &fanout{handlers: make([]slog.Handler, len(f.handlers))}
	for i, h := range f.handlers {
		out.handlers[i] = h.WithAttrs(attrs)
	}
	return out
}

func (f *fanout) WithGroup(name string) slog.Handler {
	out := &fanout{handlers: make([]slog.Handler, len(f.handlers))}
	for i, h := range f.handlers {
		out.handlers[i] = h.WithGroup(name)
	}
	return out
}
