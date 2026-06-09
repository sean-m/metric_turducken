package main

import (
	"io"
	"log"
	"net/http"
)

func main() {

	metric_endpoint := "https://localhost:7217/metrics"

	// Fetch metrics at the openmetrics endpoint using http
	resp, err := http.Get(metric_endpoint)
	if err != nil {
		log.Fatalf("Error fetching metrics: %v", err)
	}
	defer resp.Body.Close()

	// Enumerate metrics and their labels
	log.Default().Printf("Metrics fetched from %s:\n", metric_endpoint)

	// Split content on newlines and print each metric
	parser := NewOpenMetricsParser(resp.Body)
	for {
		metric, err := parser.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatalf("Error parsing metrics: %v", err)
		}
		log.Default().Printf("Metric: %s, Labels: %v, Value: %f\n", metric.Name, metric.Labels, metric.Value)
	}

	// Here you would parse the response body and extract metrics and labels
	// For demonstration, we will just print the status code
	log.Default().Printf("Status Code: %d\n", resp.StatusCode)

	// Create a new agentx exporter

	//agentx.Start()
}
