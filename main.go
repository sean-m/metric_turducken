package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/textparse"
)

const defaultBaseOID = ".1.3.6.1.4.1.55555.1"

type GeneratedConfig struct {
	ScrapeInterval int               `json:"scrapeInterval"`
	Endpoint       string            `json:"endpoint"`
	DataTypes      map[string]string `json:"dataTypes"`
	ProposedOIDs   map[string]string `json:"proposedOIDs,omitempty"`
}

type MetricStats struct {
	Count         int
	SawFractional bool
	SawNegative   bool
	Min           float64
	Max           float64
}

func (s *MetricStats) Add(value float64) {
	if s.Count == 0 {
		s.Min = value
		s.Max = value
	} else {
		if value < s.Min {
			s.Min = value
		}
		if value > s.Max {
			s.Max = value
		}
	}

	s.Count++
	if value < 0 {
		s.SawNegative = true
	}
	if math.Mod(value, 1) != 0 {
		s.SawFractional = true
	}
}

func main() {
	metricEndpoint := flag.String("endpoint", "https://localhost:7217/metrics", "Prometheus/OpenMetrics endpoint to scrape")
	baseOID := flag.String("base-oid", defaultBaseOID, "Base OID used for generated metric OIDs")
	scrapeInterval := flag.Int("scrape-interval", 0, "Service scrape interval in seconds (0 means on-demand/no caching)")
	configOut := flag.String("config-out", "generated_config.json", "Path to write generated config JSON; use '-' for stdout")
	verbose := flag.Bool("verbose", false, "Log each parsed series")
	flag.Parse()

	stats, err := ScrapeAndAggregate(*metricEndpoint, *verbose)
	if err != nil {
		log.Fatalf("Error scraping metrics: %v", err)
	}

	generated := GenerateMetricConfig(stats, *metricEndpoint, *baseOID, *scrapeInterval)
	if err := WriteGeneratedConfig(generated, *configOut); err != nil {
		log.Fatalf("Error writing config: %v", err)
	}
}

func ScrapeAndAggregate(metricEndpoint string, verbose bool) (map[string]*MetricStats, error) {
	resp, err := http.Get(metricEndpoint)
	if err != nil {
		return nil, fmt.Errorf("fetch metrics: %w", err)
	}
	defer resp.Body.Close()

	log.Printf("Metrics fetched from %s", metricEndpoint)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read metrics body: %w", err)
	}

	contentType := resp.Header.Get("Content-Type")
	parser, err := textparse.New(body, contentType, nil, textparse.ParserOptions{
		FallbackContentType: "text/plain",
	})
	if err != nil {
		log.Printf("Parser selection warning: %v", err)
	}
	if parser == nil {
		return nil, fmt.Errorf("unable to construct parser for content type %q", contentType)
	}

	stats := map[string]*MetricStats{}

	for {
		entry, err := parser.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse metrics: %w", err)
		}
		if entry != textparse.EntrySeries {
			continue
		}

		seriesBytes, ts, value := parser.Series()
		var lbls labels.Labels
		parser.Labels(&lbls)

		metricName := lbls.Get(labels.MetricName)
		if metricName == "" {
			continue
		}

		if verbose {
			if ts != nil {
				log.Printf("Metric: %s, Labels: %v, Value: %f, Timestamp(ms): %d, Raw: %s", metricName, lbls, value, *ts, bytes.TrimSpace(seriesBytes))
			} else {
				log.Printf("Metric: %s, Labels: %v, Value: %f, Raw: %s", metricName, lbls, value, bytes.TrimSpace(seriesBytes))
			}
		}

		if stats[metricName] == nil {
			stats[metricName] = &MetricStats{}
		}
		stats[metricName].Add(value)
	}

	log.Printf("Status Code: %d", resp.StatusCode)
	return stats, nil
}

func GenerateMetricConfig(stats map[string]*MetricStats, endpoint string, baseOID string, scrapeInterval int) GeneratedConfig {
	metricNames := make([]string, 0, len(stats))
	for metricName := range stats {
		metricNames = append(metricNames, metricName)
	}
	sort.Strings(metricNames)

	trimmedBaseOID := strings.TrimSuffix(baseOID, ".")
	dataTypes := make(map[string]string, len(metricNames))
	proposedOIDs := make(map[string]string, len(metricNames))

	for idx, metricName := range metricNames {
		metricStats := stats[metricName]
		snmpName := ToSNMPName(metricName)
		dataTypes[snmpName] = InferTypeFromStats(metricName, metricStats)
		proposedOIDs[snmpName] = fmt.Sprintf("%s.%d", trimmedBaseOID, idx+1)
	}

	return GeneratedConfig{
		ScrapeInterval: scrapeInterval,
		Endpoint:       endpoint,
		DataTypes:      dataTypes,
		ProposedOIDs:   proposedOIDs,
	}
}

func WriteGeneratedConfig(config GeneratedConfig, configOut string) error {
	payload, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	if configOut == "-" {
		fmt.Println(string(payload))
		return nil
	}

	if err := os.WriteFile(configOut, append(payload, '\n'), 0644); err != nil {
		return fmt.Errorf("write config file %q: %w", configOut, err)
	}

	log.Printf("Generated config written to %s", configOut)
	return nil
}

func InferTypeFromStats(name string, stats *MetricStats) string {
	if containsTicksIndicator(name) {
		return "Timeticks"
	}

	if containsDateTimeIndicator(name) {
		return "DateAndTime"
	}

	if strings.HasSuffix(strings.ToLower(name), "_total") {
		return "Counter64"
	}

	if !stats.SawFractional {
		if stats.SawNegative {
			return "Integer32"
		}
		if stats.Max <= math.MaxUint32 {
			return "Gauge32"
		}
		return "Counter64"
	}

	return "Double"
}

func ToSNMPName(metricName string) string {
	metricName = strings.ToLower(metricName)

	var builder strings.Builder
	builder.Grow(len(metricName) + 2)

	lastWasUnderscore := false
	for _, r := range metricName {
		isDigit := r >= '0' && r <= '9'
		isLetter := r >= 'a' && r <= 'z'
		if isDigit || isLetter {
			builder.WriteRune(r)
			lastWasUnderscore = false
			continue
		}
		if !lastWasUnderscore {
			builder.WriteRune('_')
			lastWasUnderscore = true
		}
	}

	result := strings.Trim(builder.String(), "_")
	if result == "" {
		return "metric"
	}

	if result[0] >= '0' && result[0] <= '9' {
		return "m_" + result
	}

	return result
}

func containsDateTimeIndicator(name string) bool {
	lower := strings.ToLower(name)
	if (strings.Contains(lower, "time") || strings.Contains(lower, "timestamp") || strings.Contains(lower, "date") || strings.Contains(lower, "when")) && !containsTicksIndicator(lower) {
		return true
	}
	return false
}

func containsTicksIndicator(name string) bool {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "ticks") || strings.Contains(lower, "uptime") || strings.Contains(lower, "duration") {
		return true
	}
	return false
}
