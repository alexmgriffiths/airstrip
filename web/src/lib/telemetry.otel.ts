import { SpanStatusCode, trace, type Attributes, type Span, type Tracer } from '@opentelemetry/api'
import { ZoneContextManager } from '@opentelemetry/context-zone'
import { OTLPTraceExporter } from '@opentelemetry/exporter-trace-otlp-http'
import { registerInstrumentations } from '@opentelemetry/instrumentation'
import { DocumentLoadInstrumentation } from '@opentelemetry/instrumentation-document-load'
import { FetchInstrumentation } from '@opentelemetry/instrumentation-fetch'
import { resourceFromAttributes } from '@opentelemetry/resources'
import { BatchSpanProcessor, WebTracerProvider, type SpanProcessor } from '@opentelemetry/sdk-trace-web'
import { ATTR_SERVICE_NAME } from '@opentelemetry/semantic-conventions'
import type { Subject } from './telemetry'

/**
 * The OpenTelemetry half of src/lib/telemetry.ts. Only ever imported
 * dynamically, and only when meta says telemetry is on, so none of this is
 * in the base bundle. See the facade for what each export is for.
 */

let tracer: Tracer | null = null
let provider: WebTracerProvider | null = null
let subject: Subject = {}
/** Errors already recorded, so a re-render does not open a second trace for the same crash. */
const recorded = new WeakMap<object, string>()

/** Stamps who the span is about onto every span as it starts. */
const subjectProcessor: SpanProcessor = {
  onStart(span) {
    if (subject.userId) span.setAttribute('enduser.id', subject.userId)
    if (subject.workspaceId) span.setAttribute('workspace.id', subject.workspaceId)
  },
  onEnd() {},
  forceFlush: () => Promise.resolve(),
  shutdown: () => Promise.resolve(),
}

/** Only same-origin `/api/` calls are traced; Stripe, presigned S3 URLs and the exporter's own POST are not. */
const notApi = /^(?!(?:https?:\/\/[^/]+)?\/api\/)/

export function start({ serviceName, url }: { serviceName: string; url: string }): void {
  if (provider) return
  provider = new WebTracerProvider({
    resource: resourceFromAttributes({ [ATTR_SERVICE_NAME]: serviceName }),
    spanProcessors: [subjectProcessor, new BatchSpanProcessor(new OTLPTraceExporter({ url }))],
  })
  // Zone.js keeps the active span across awaits, so fetches inside withSpan become its children.
  provider.register({ contextManager: new ZoneContextManager() })
  registerInstrumentations({
    instrumentations: [
      // Same-origin requests get a W3C traceparent header by default; nothing cross-origin does.
      new FetchInstrumentation({ ignoreUrls: [notApi], clearTimingResources: true }),
      new DocumentLoadInstrumentation(),
    ],
  })
  tracer = trace.getTracer(serviceName)
  // Push what is buffered before the tab goes away.
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') void provider?.forceFlush()
  })
}

export function setSubject(s: Subject): void {
  subject = s
}

function fail(span: Span, e: unknown) {
  span.recordException(e instanceof Error ? e : String(e))
  span.setStatus({ code: SpanStatusCode.ERROR, message: e instanceof Error ? e.message : String(e) })
}

export function withSpan<T>(name: string, attrs: Attributes, fn: () => T): T {
  if (!tracer) return fn()
  return tracer.startActiveSpan(name, { attributes: attrs }, (span) => {
    let out: T
    try {
      out = fn()
    } catch (e) {
      fail(span, e)
      span.end()
      throw e
    }
    if (out instanceof Promise) {
      return out.then(
        (v) => {
          span.end()
          return v
        },
        (e: unknown) => {
          fail(span, e)
          span.end()
          throw e
        },
      ) as T
    }
    span.end()
    return out
  })
}

export function recordRoute(pattern: string, path: string): void {
  tracer?.startSpan(`route ${pattern}`, { attributes: { 'http.route': pattern, 'url.path': path } }).end()
}

export function recordException(err: unknown): string | null {
  if (!tracer) return null
  const key = err !== null && typeof err === 'object' ? err : null
  const seen = key && recorded.get(key)
  if (seen) return seen
  const span = tracer.startSpan('error')
  fail(span, err)
  span.end()
  const id = span.spanContext().traceId
  if (key) recorded.set(key, id)
  return id
}
