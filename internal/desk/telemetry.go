package desk

import (
	"context"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"net/url"
	"time"
)

func Telemetry(ctx context.Context, endpoint string) (*sdktrace.TracerProvider, error) {
	opts := []sdktrace.TracerProviderOption{sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", "spillway"), attribute.String("service.version", Version)))}
	if endpoint != "" {
		u, e := url.Parse(endpoint)
		if e != nil {
			return nil, e
		}
		if u.Path == "" || u.Path == "/" {
			u.Path = "/v1/traces"
		}
		exp, e := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(u.String()), otlptracehttp.WithTimeout(2*time.Second))
		if e != nil {
			return nil, e
		}
		opts = append(opts, sdktrace.WithBatcher(exp, sdktrace.WithBatchTimeout(time.Second), sdktrace.WithExportTimeout(2*time.Second)))
	}
	return sdktrace.NewTracerProvider(opts...), nil
}

type recorder struct {
	store     *Store
	tracer    trace.Tracer
	requestID string
	started   time.Time
}

func (r recorder) phase(ctx context.Context, name string) (context.Context, func(string)) {
	start := time.Now()
	ctx, span := r.tracer.Start(ctx, name)
	return ctx, func(outcome string) {
		if outcome != "ok" {
			span.SetStatus(codes.Error, outcome)
		}
		span.SetAttributes(attribute.String("operation.outcome", outcome))
		span.End()
		if r.requestID != "" {
			_ = r.store.RecordSpan(r.requestID, SpanRecord{Name: name, SpanID: span.SpanContext().SpanID().String(), StartMS: float64(start.Sub(r.started).Microseconds()) / 1000, DurationMS: float64(time.Since(start).Microseconds()) / 1000, Outcome: outcome})
		}
	}
}
