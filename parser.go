package main

import (
	"fmt"
	"io"
	"log"
	"strings"

	collectormetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	metricsv1 "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

type UsageMetrics struct {
	Model        string
	Cost         float64
	InputTokens  int64
	OutputTokens int64
	Timestamp    int64
}

func parseOTLPMetrics(body io.Reader) ([]UsageMetrics, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("failed to read body: %w", err)
	}
	return parseOTLPMetricsFromBytes(data)
}

func parseOTLPMetricsFromBytes(data []byte) ([]UsageMetrics, error) {
	var request collectormetrics.ExportMetricsServiceRequest
	if err := proto.Unmarshal(data, &request); err != nil {
		return nil, fmt.Errorf("failed to unmarshal protobuf: %w", err)
	}

	if debugEnabled() {
		log.Printf("Parsing OTLP request with %d resource metrics", len(request.GetResourceMetrics()))
	}

	var results []UsageMetrics

	// Track metrics by model to merge cost and token data
	metricsByModel := make(map[string]*UsageMetrics)
	
	for _, resourceMetrics := range request.GetResourceMetrics() {
		// Log resource attributes
		resourceAttrs := make(map[string]string)
		for _, attr := range resourceMetrics.GetResource().GetAttributes() {
			resourceAttrs[attr.GetKey()] = attr.GetValue().GetStringValue()
		}
		if debugEnabled() {
			log.Printf("Resource has %d scope metrics, attributes: %v", len(resourceMetrics.GetScopeMetrics()), resourceAttrs)
		}
		
		for _, scopeMetrics := range resourceMetrics.GetScopeMetrics() {
			if debugEnabled() {
				log.Printf("Scope '%s' has %d metrics", scopeMetrics.GetScope().GetName(), len(scopeMetrics.GetMetrics()))
			}
			for _, metric := range scopeMetrics.GetMetrics() {
				if debugEnabled() {
					log.Printf("Processing metric: %s", metric.GetName())
				}
				
				// Check if this is a cost or token metric
				if strings.Contains(metric.GetName(), "cost") || metric.GetName() == "cost_of_session" {
					cost := extractCostMetric(metric)
					if cost != nil && cost.Cost > 0 {
						key := fmt.Sprintf("%s-%d", cost.Model, cost.Timestamp)
						if existing, ok := metricsByModel[key]; ok {
							existing.Cost = cost.Cost
						} else {
							metricsByModel[key] = cost
						}
						if debugEnabled() {
							log.Printf("Extracted cost: Model=%s, Cost=%f", cost.Model, cost.Cost)
						}
					}
				} else if strings.Contains(metric.GetName(), "token") {
					token := extractTokenMetric(metric)
					if token != nil {
						key := fmt.Sprintf("%s-%d", token.Model, token.Timestamp)
						if existing, ok := metricsByModel[key]; ok {
							if token.InputTokens > 0 {
								existing.InputTokens = token.InputTokens
							}
							if token.OutputTokens > 0 {
								existing.OutputTokens = token.OutputTokens
							}
						} else {
							metricsByModel[key] = token
						}
						if debugEnabled() {
							log.Printf("Extracted tokens: Model=%s, Input=%d, Output=%d", 
								token.Model, token.InputTokens, token.OutputTokens)
						}
					}
				}
			}
		}
	}
	
	// Convert map to slice
	for _, usage := range metricsByModel {
		results = append(results, *usage)
	}

	if debugEnabled() {
		log.Printf("Total metrics extracted: %d", len(results))
	}
	return results, nil
}

func extractUsageFromMetric(metric *metricsv1.Metric) *UsageMetrics {
	metricName := metric.GetName()
	
	// Log all metric details for debugging
	var metricType string
	switch metric.Data.(type) {
	case *metricsv1.Metric_Gauge:
		metricType = "Gauge"
	case *metricsv1.Metric_Sum:
		metricType = "Sum"
	case *metricsv1.Metric_Histogram:
		metricType = "Histogram"
	case *metricsv1.Metric_ExponentialHistogram:
		metricType = "ExponentialHistogram"
	case *metricsv1.Metric_Summary:
		metricType = "Summary"
	default:
		metricType = "Unknown"
	}
	
	if debugEnabled() {
		log.Printf("Metric details: name=%s, type=%s", metricName, metricType)
	}
	
	// Log first data point attributes for any metric type
	switch data := metric.Data.(type) {
	case *metricsv1.Metric_Gauge:
		if len(data.Gauge.GetDataPoints()) > 0 {
			dp := data.Gauge.GetDataPoints()[0]
			attrs := make(map[string]string)
			for _, attr := range dp.GetAttributes() {
				attrs[attr.GetKey()] = attr.GetValue().GetStringValue()
			}
			if debugEnabled() {
				log.Printf("  Gauge data point: value=%f, attributes=%v", dp.GetAsDouble(), attrs)
			}
		}
	case *metricsv1.Metric_Sum:
		if len(data.Sum.GetDataPoints()) > 0 {
			dp := data.Sum.GetDataPoints()[0]
			attrs := make(map[string]string)
			for _, attr := range dp.GetAttributes() {
				attrs[attr.GetKey()] = attr.GetValue().GetStringValue()
			}
			if debugEnabled() {
				log.Printf("  Sum data point: value=%d, attributes=%v", dp.GetAsInt(), attrs)
			}
		}
	}
	
	// Try to extract based on different possible metric names
	if metricName == "cost_of_session" || strings.Contains(metricName, "cost") {
		return extractCostMetric(metric)
	} else if strings.HasPrefix(metricName, "tokens.") || strings.Contains(metricName, "token") {
		return extractTokenMetric(metric)
	} else if strings.Contains(metricName, "llm") || strings.Contains(metricName, "model") {
		// Try to extract as cost metric for any LLM-related metrics
		return extractCostMetric(metric)
	}
	
	return nil
}

func extractCostMetric(metric *metricsv1.Metric) *UsageMetrics {
	switch data := metric.Data.(type) {
	case *metricsv1.Metric_Gauge:
		if debugEnabled() {
			log.Printf("Cost metric is Gauge with %d data points", len(data.Gauge.GetDataPoints()))
		}
		for _, dp := range data.Gauge.GetDataPoints() {
			model := getAttributeValue(dp.GetAttributes(), "model")
			if model == "" {
				model = getAttributeValue(dp.GetAttributes(), "llm.model")
			}
			if debugEnabled() {
				log.Printf("Cost data point: model=%s, value=%f", model, dp.GetAsDouble())
			}
			
			return &UsageMetrics{
				Model:     model,
				Cost:      dp.GetAsDouble(),
				Timestamp: int64(dp.GetTimeUnixNano()),
			}
		}
	case *metricsv1.Metric_Sum:
		if debugEnabled() {
			log.Printf("Cost metric is Sum with %d data points", len(data.Sum.GetDataPoints()))
		}
		for _, dp := range data.Sum.GetDataPoints() {
			model := getAttributeValue(dp.GetAttributes(), "model")
			if model == "" {
				model = getAttributeValue(dp.GetAttributes(), "llm.model")
			}
			if debugEnabled() {
				log.Printf("Cost data point: model=%s, value=%f", model, dp.GetAsDouble())
			}
			
			return &UsageMetrics{
				Model:     model,
				Cost:      dp.GetAsDouble(),
				Timestamp: int64(dp.GetTimeUnixNano()),
			}
		}
	}
	return nil
}

func extractTokenMetric(metric *metricsv1.Metric) *UsageMetrics {
	metricName := metric.GetName()
	
	switch data := metric.Data.(type) {
	case *metricsv1.Metric_Sum:
		if debugEnabled() {
			log.Printf("Token metric '%s' has %d data points", metricName, len(data.Sum.GetDataPoints()))
		}
		for _, dp := range data.Sum.GetDataPoints() {
			model := getAttributeValue(dp.GetAttributes(), "model")
			if model == "" {
				model = getAttributeValue(dp.GetAttributes(), "llm.model")
			}
			
			// Check the 'type' attribute to determine if it's input or output tokens
			tokenType := getAttributeValue(dp.GetAttributes(), "type")
			
			usage := &UsageMetrics{
				Model:     model,
				Timestamp: int64(dp.GetTimeUnixNano()),
			}
			
			if tokenType == "input" {
				usage.InputTokens = dp.GetAsInt()
				if debugEnabled() {
					log.Printf("Token data point: model=%s, input_tokens=%d", model, usage.InputTokens)
				}
			} else if tokenType == "output" {
				usage.OutputTokens = dp.GetAsInt()
				if debugEnabled() {
					log.Printf("Token data point: model=%s, output_tokens=%d", model, usage.OutputTokens)
				}
			} else {
				if debugEnabled() {
					log.Printf("Unknown token type '%s' for model=%s", tokenType, model)
				}
			}
			
			return usage
		}
	}
	return nil
}

func getAttributeValue(attributes []*commonv1.KeyValue, key string) string {
	for _, attr := range attributes {
		if attr.GetKey() == key {
			if strVal := attr.GetValue().GetStringValue(); strVal != "" {
				return strVal
			}
		}
	}
	return ""
}