package main

import (
	"bytes"
	"io"
	"log"
	"net/http"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/textparse"
)

func main() {
	metricEndpoint := "https://localhost:7217/metrics"

	resp, err := http.Get(metricEndpoint)
	if err != nil {
		log.Fatalf("Error fetching metrics: %v", err)
	}
	defer resp.Body.Close()

	log.Printf("Metrics fetched from %s", metricEndpoint)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Fatalf("Error reading metrics body: %v", err)
	}

	contentType := resp.Header.Get("Content-Type")
	parser, err := textparse.New(body, contentType, nil, textparse.ParserOptions{
		FallbackContentType: "text/plain",
	})
	if err != nil {
		log.Printf("Parser selection warning: %v", err)
	}
	if parser == nil {
		log.Fatalf("Unable to construct parser for content type %q", contentType)
	}
	for {
		entry, err := parser.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatalf("Error parsing metrics: %v", err)
		}
		if entry != textparse.EntrySeries {
			continue
		}

		seriesBytes, ts, value := parser.Series()
		var lbls labels.Labels
		parser.Labels(&lbls)

		metricName := lbls.Get(labels.MetricName)
		if ts != nil {
			log.Printf("Metric: %s, Labels: %v, Value: %f, Timestamp(ms): %d, Raw: %s", metricName, lbls, value, *ts, bytes.TrimSpace(seriesBytes))
			continue
		}

		log.Printf("Metric: %s, Labels: %v, Value: %f, Raw: %s", metricName, lbls, value, bytes.TrimSpace(seriesBytes))
	}

	log.Printf("Status Code: %d", resp.StatusCode)
}
