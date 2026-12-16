import type { Attributes } from '@opentelemetry/api'
import type { Product } from './product'

/**
 * Tracing for the UI, behind a facade so the OpenTelemetry SDK (~60 KB
 * gzipped) is only downloaded when the control plane says telemetry is on
 * (`meta.telemetry`). Everything here is a no-op until `initTelemetry` has
 * loaded `telemetry.otel.ts`; screens call `withSpan` and `recordException`
 * without caring whether anything is listening.
 *
 * Spans never leave the origin: the exporter posts OTLP/JSON to
 * `/otel/v1/traces` on the control plane, which forwards them (or answers
 * 204 and drops them when telemetry is off server-side). Same-origin `/api/`
 * calls carry a W3C `traceparent`, so the API's own spans join the trace the
 * UI started; the `X-Trace-Id` an error response carries is that trace.
 */
type Impl = typeof import('./telemetry.otel')

export type Subject = { userId?: string; workspaceId?: string }
export type SpanAttributes = Attributes

let impl: Impl | null = null
let loading: Promise<Impl> | null = null
let subject: Subject = {}
/** The route seen before the SDK finished loading, replayed once it has. */
let pendingRoute: { pattern: string; path: string } | null = null

/**
 * Turn tracing on (once) and set who the spans are about. Called by the
 * session when meta has answered, and again whenever /me changes, so the
 * workspace attribute follows a switch. With `enabled` false nothing loads.
 */
export async function initTelemetry({ enabled, product, userId, workspaceId }: { enabled: boolean; product: Product } & Subject): Promise<void> {
  subject = { userId, workspaceId }
  if (!enabled) {
    impl?.setSubject(subject)
    return
  }
  if (!impl) {
    loading ??= import('./telemetry.otel').then((m) => {
      m.start({ serviceName: `${product.slug}-web`, url: '/otel/v1/traces' })
      return m
    })
    impl = await loading
    if (pendingRoute) {
      impl.recordRoute(pendingRoute.pattern, pendingRoute.path)
      pendingRoute = null
    }
  }
  impl.setSubject(subject)
}

/**
 * Run a UI action inside a span named after it ("deploy now", "create app");
 * the API calls it makes become children. Works for sync and async `fn`,
 * records a thrown error on the span, and rethrows it.
 */
export function withSpan<T>(name: string, attrs: SpanAttributes, fn: () => T): T {
  return impl ? impl.withSpan(name, attrs, fn) : fn()
}

/** A span per navigation, named `route {pattern}` with the concrete path as an attribute. */
export function recordRoute(pattern: string, path: string): void {
  if (impl) impl.recordRoute(pattern, path)
  else pendingRoute = { pattern, path }
}

/**
 * Record an error the UI is about to show as an exception event on its own
 * span. Returns the trace id, so the screen can show it as a reference.
 */
export function recordException(err: unknown): string | null {
  return impl ? impl.recordException(err) : null
}

/** `/apps/:name/deployments` from the route paths react-router matched, root first. */
export function routePattern(paths: (string | undefined)[]): string {
  const parts = paths.filter((p): p is string => !!p).map((p) => p.replace(/^\/+|\/+$/g, '')).filter(Boolean)
  return '/' + parts.join('/')
}
