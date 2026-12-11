package api

import (
	"bytes"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	"testing"
)

func parseMetricFamilies(t *testing.T, body []byte) map[string]*dto.MetricFamily {
	t.Helper()
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("parse Prometheus metrics: %v", err)
	}
	return families
}

func requireMetricFamily(t *testing.T, families map[string]*dto.MetricFamily, name string) *dto.MetricFamily {
	t.Helper()
	family := families[name]
	if family == nil {
		t.Fatalf("metric family %q is absent", name)
	}
	return family
}

func requireMetric(t *testing.T, family *dto.MetricFamily, labels map[string]string) *dto.Metric {
	t.Helper()
	metric := matchingMetric(family, labels)
	if metric == nil {
		t.Fatalf("metric family %q has no series with labels %v", family.GetName(), labels)
	}
	return metric
}

func matchingMetric(family *dto.MetricFamily, labels map[string]string) *dto.Metric {
	if family == nil {
		return nil
	}
	for _, metric := range family.GetMetric() {
		values := make(map[string]string, len(metric.GetLabel()))
		for _, label := range metric.GetLabel() {
			values[label.GetName()] = label.GetValue()
		}
		if len(values) != len(labels) {
			continue
		}
		matched := true
		for name, value := range labels {
			if values[name] != value {
				matched = false
				break
			}
		}
		if matched {
			return metric
		}
	}
	return nil
}
