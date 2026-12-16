package telemetry

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// The control plane's own instruments, beyond what otelhttp, otelpgx and
// the runtime package emit. Built once at Init against the installed meter
// provider; before Init, or without an endpoint, they record nothing.
var (
	instOnce           sync.Once
	deploymentsActive  metric.Int64Gauge
	deployStepDuration metric.Float64Histogram
	deploymentDuration metric.Float64Histogram
	buildPhaseDuration metric.Float64Histogram
	dbguardIncidents   metric.Int64Counter
	billingGateBlocked metric.Int64Counter
)

func initInstruments() {
	instOnce.Do(func() {
		m := otel.Meter(Scope)
		deploymentsActive, _ = m.Int64Gauge("deployments.active", metric.WithDescription("Deployments in progress on the last worker tick"), metric.WithUnit("{deployment}"))
		deployStepDuration, _ = m.Float64Histogram("deploy.step.duration", metric.WithDescription("Time one deployment step took, by phase"), metric.WithUnit("s"))
		deploymentDuration, _ = m.Float64Histogram("deployment.duration", metric.WithDescription("Push-to-live: seconds from a deployment being queued to live or failed, by runtime, trigger and outcome"), metric.WithUnit("s"))
		buildPhaseDuration, _ = m.Float64Histogram("deployment.build.phase.duration", metric.WithDescription("Where a build's time went, by runtime and phase (machine, setup, build, after)"), metric.WithUnit("s"))
		dbguardIncidents, _ = m.Int64Counter("dbguard.incidents", metric.WithDescription("Database guard interventions, by kind"), metric.WithUnit("{incident}"))
		billingGateBlocked, _ = m.Int64Counter("billing.gate.blocked", metric.WithDescription("Create or deploy requests the billing gate refused, by reason"), metric.WithUnit("{request}"))
	})
}

// RecordDeploymentsActive sets the deployments.active gauge.
func RecordDeploymentsActive(ctx context.Context, n int) {
	initInstruments()
	deploymentsActive.Record(ctx, int64(n))
}

// RecordDeployStep adds one deploy.step.duration sample.
func RecordDeployStep(ctx context.Context, phase string, d time.Duration, err error) {
	initInstruments()
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	deployStepDuration.Record(ctx, d.Seconds(), metric.WithAttributes(attribute.String("deploy.phase", phase), attribute.String("deploy.outcome", outcome)))
}

// RecordDeployment adds one deployment.duration sample: the push-to-live
// figure (or push-to-failed), which is what "deploys in the time of its
// build plus seconds" is verified against.
func RecordDeployment(ctx context.Context, runtime, trigger, outcome string, d time.Duration) {
	initInstruments()
	deploymentDuration.Record(ctx, d.Seconds(), metric.WithAttributes(
		attribute.String("app.runtime", runtime), attribute.String("deploy.trigger", trigger), attribute.String("deploy.outcome", outcome)))
}

// RecordBuildPhase adds one deployment.build.phase.duration sample: one of
// the four slices of a build's time as CodeBuild reported them.
func RecordBuildPhase(ctx context.Context, runtime, phase string, seconds int) {
	initInstruments()
	buildPhaseDuration.Record(ctx, float64(seconds), metric.WithAttributes(attribute.String("app.runtime", runtime), attribute.String("build.phase", phase)))
}

// CountDBGuardIncident counts one guard intervention (notice, cooldown, ...).
func CountDBGuardIncident(ctx context.Context, kind string) {
	initInstruments()
	dbguardIncidents.Add(ctx, 1, metric.WithAttributes(attribute.String("dbguard.kind", kind)))
}

// CountBillingBlocked counts one refusal by the billing gate (no_card, capped).
func CountBillingBlocked(ctx context.Context, reason string) {
	initInstruments()
	billingGateBlocked.Add(ctx, 1, metric.WithAttributes(attribute.String("billing.reason", reason)))
}
