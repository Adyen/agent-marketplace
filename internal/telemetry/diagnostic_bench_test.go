package telemetry

import (
	"context"
	otelattribute "go.opentelemetry.io/otel/attribute"
	otelresource "go.opentelemetry.io/otel/sdk/resource"
)

func init() {
	// Warm up the attribute set used by benchmarks so allocation measurements
	// focus on the redaction/serialization paths.
	_, _ = otelresource.New(context.Background(), otelresource.WithAttributes(
		otelattribute.String("test", "value"),
	))
}
