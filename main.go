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
	"strconv"
	"strings"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/textparse"
)

const defaultBaseOID = ".1.3.6.1.4.1.55555.1"
const requiredTableNamePlaceholder = "__REQUIRED_TABLE_NAME__"

type GeneratedConfig struct {
	ScrapeInterval int                            `json:"scrapeInterval"`
	Endpoint       string                         `json:"endpoint"`
	DataTypes      map[string]string              `json:"dataTypes"`
	ProposedOIDs   map[string]string              `json:"proposedOIDs,omitempty"`
	IndexedMetrics map[string]IndexedMetricConfig `json:"indexedMetrics,omitempty"`
	MIB            MIBConfigStub                  `json:"mib"`
}

type MIBConfigStub struct {
	ModuleName        string            `json:"moduleName"`
	ModuleIdentityOID string            `json:"moduleIdentityOID"`
	Organization      string            `json:"organization"`
	ContactInfo       string            `json:"contactInfo"`
	Description       string            `json:"description"`
	Revision          string            `json:"revision"`
	Imports           []string          `json:"imports"`
	TypeMappings      map[string]string `json:"typeMappings"`
	TableNames        map[string]string `json:"tableNames"`
}

type IndexedMetricConfig struct {
	IndexKey  string                 `json:"indexKey"`
	ValueKey  string                 `json:"valueKey"`
	LabelKeys map[string]string      `json:"labelKeys,omitempty"`
	Rows      map[string]LabelValues `json:"rows"`
}

type LabelValues map[string]string

type SeriesDefinition struct {
	Labels LabelValues
}

type CLIOptions struct {
	Daemon         bool
	ConfigFile     string
	Endpoint       string
	EndpointSet    bool
	Force          bool
	GenerateConfig bool
	Help           bool
	PatchConfig    bool
	GenerateMIB    bool
	BaseOID        string
	ScrapeInterval int
	Verbose        bool
}

type MetricStats struct {
	Count         int
	SawFractional bool
	SawNegative   bool
	Min           float64
	Max           float64
}

type ScrapeResult struct {
	MetricStats  map[string]*MetricStats
	MetricSeries map[string]map[string]SeriesDefinition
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
	options, err := ParseCLIOptions(os.Args[1:])
	if err != nil {
		if err == flag.ErrHelp {
			return
		}
		log.Fatalf("Error parsing arguments: %v", err)
	}

	if err := Run(options); err != nil {
		log.Fatalf("Error: %v", err)
	}
}

func DefaultMIBConfigStub() MIBConfigStub {
	return MIBConfigStub{
		ModuleName:        "",
		ModuleIdentityOID: "",
		Organization:      "",
		ContactInfo:       "",
		Description:       "",
		Revision:          "",
		Imports:           []string{"SNMPv2-SMI", "SNMPv2-TC"},
		TypeMappings:      map[string]string{},
		TableNames:        map[string]string{},
	}
}

func ParseCLIOptions(args []string) (CLIOptions, error) {
	options := CLIOptions{
		Endpoint:       "https://localhost:7217/metrics",
		ConfigFile:     "generated_config.json",
		BaseOID:        defaultBaseOID,
		ScrapeInterval: 0,
	}
	options.EndpointSet = hasFlag(args, "-e", "--endpoint")

	flagSet := flag.NewFlagSet("metrics_turducken", flag.ContinueOnError)
	flagSet.Usage = func() {
		fmt.Fprintf(flagSet.Output(), "Usage of %s:\n", flagSet.Name())
		flagSet.PrintDefaults()
	}
	flagSet.BoolVar(&options.Daemon, "daemon", false, "Daemon mode. Used for executing as a service")
	flagSet.BoolVar(&options.Daemon, "d", false, "Daemon mode. Used for executing as a service")
	flagSet.StringVar(&options.ConfigFile, "config-file", options.ConfigFile, "Path to the configuration file")
	flagSet.StringVar(&options.ConfigFile, "c", options.ConfigFile, "Path to the configuration file")
	flagSet.StringVar(&options.Endpoint, "endpoint", options.Endpoint, "The HTTP endpoint to poll for metrics")
	flagSet.StringVar(&options.Endpoint, "e", options.Endpoint, "The HTTP endpoint to poll for metrics")
	flagSet.BoolVar(&options.Force, "force", false, "Overwrite existing configuration file")
	flagSet.BoolVar(&options.Force, "f", false, "Overwrite existing configuration file")
	flagSet.BoolVar(&options.GenerateConfig, "generate-config", false, "Poll an endpoint and generate a configuration json file")
	flagSet.BoolVar(&options.GenerateConfig, "g", false, "Poll an endpoint and generate a configuration json file")
	flagSet.BoolVar(&options.Help, "help", false, "Show help about these options")
	flagSet.BoolVar(&options.Help, "h", false, "Show help about these options")
	flagSet.BoolVar(&options.PatchConfig, "patch-config", false, "Combine existing configuration with inferred configuration from polling endpoint")
	flagSet.BoolVar(&options.PatchConfig, "p", false, "Combine existing configuration with inferred configuration from polling endpoint")
	flagSet.BoolVar(&options.GenerateMIB, "generate-mib", false, "Generate MIB description based on inferred or explicit configuration")
	flagSet.BoolVar(&options.GenerateMIB, "m", false, "Generate MIB description based on inferred or explicit configuration")
	flagSet.StringVar(&options.BaseOID, "base-oid", options.BaseOID, "Base OID used for generated metric OIDs")
	flagSet.IntVar(&options.ScrapeInterval, "scrape-interval", options.ScrapeInterval, "Service scrape interval in seconds (0 means on-demand/no caching)")
	flagSet.BoolVar(&options.Verbose, "verbose", false, "Log each parsed series")

	if err := flagSet.Parse(args); err != nil {
		return CLIOptions{}, err
	}

	if options.Help {
		flagSet.Usage()
		return CLIOptions{}, flag.ErrHelp
	}

	if !options.GenerateConfig && !options.PatchConfig && !options.GenerateMIB {
		options.GenerateConfig = true
	}

	return options, nil
}

func Run(options CLIOptions) error {
	if options.PatchConfig && !options.GenerateMIB {
		return fmt.Errorf("patch-config is not implemented yet")
	}

	if options.Daemon || options.GenerateMIB {
		cfg, err := LoadGeneratedConfig(options.ConfigFile)
		if err != nil {
			return err
		}
		if err := ValidateMIBTableNames(cfg); err != nil {
			return err
		}

		if options.GenerateMIB {
			if options.EndpointSet {
				effectiveEndpoint := strings.TrimSpace(options.Endpoint)
				if effectiveEndpoint == "" {
					return fmt.Errorf("generate-mib endpoint flag was provided but empty")
				}

				scrapeResult, err := ScrapeAndAggregate(effectiveEndpoint, options.Verbose)
				if err != nil {
					return fmt.Errorf("generate-mib scrape validation failed: %w", err)
				}

				inferredConfig, err := GenerateMetricConfig(scrapeResult, effectiveEndpoint, options.BaseOID, cfg.ScrapeInterval)
				if err != nil {
					return fmt.Errorf("generate-mib inferred config generation failed: %w", err)
				}

				if HasInferenceDrift(cfg, inferredConfig) {
					if !options.Force && !options.PatchConfig {
						return fmt.Errorf("generate-mib drift detected between scrape and %q; rerun with --force or --patch-config to update json before MIB generation", options.ConfigFile)
					}

					updated := ApplyInferredConfig(cfg, inferredConfig, effectiveEndpoint)
					if err := ValidateMIBTableNames(updated); err != nil {
						return err
					}
					if err := WriteGeneratedConfig(updated, options.ConfigFile, true); err != nil {
						return fmt.Errorf("updating config for generate-mib: %w", err)
					}
					cfg = updated
				}
			}

			if err := GenerateMIB(cfg); err != nil {
				return fmt.Errorf("generate-mib failed: %w", err)
			}

			return nil
		}
	}

	if options.Daemon {
		log.Printf("Daemon mode requested; service loop is not implemented yet")
	}

	if !options.GenerateConfig {
		return nil
	}

	scrapeResult, err := ScrapeAndAggregate(options.Endpoint, options.Verbose)
	if err != nil {
		return fmt.Errorf("scraping metrics: %w", err)
	}

	generated, err := GenerateMetricConfig(scrapeResult, options.Endpoint, options.BaseOID, options.ScrapeInterval)
	if err != nil {
		return fmt.Errorf("generating config: %w", err)
	}
	if err := WriteGeneratedConfig(generated, options.ConfigFile, options.Force); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}

	return nil
}

func hasFlag(args []string, shortFlag string, longFlag string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == shortFlag || arg == longFlag {
			return true
		}
		if strings.HasPrefix(arg, longFlag+"=") {
			return true
		}
	}

	return false
}

func HasInferenceDrift(existing GeneratedConfig, inferred GeneratedConfig) bool {
	return !mapsEqual(existing.DataTypes, inferred.DataTypes) ||
		!mapsEqual(existing.ProposedOIDs, inferred.ProposedOIDs) ||
		!indexedMetricsEqual(existing.IndexedMetrics, inferred.IndexedMetrics)
}

func ApplyInferredConfig(existing GeneratedConfig, inferred GeneratedConfig, endpoint string) GeneratedConfig {
	updated := existing
	updated.Endpoint = endpoint
	updated.DataTypes = inferred.DataTypes
	updated.ProposedOIDs = inferred.ProposedOIDs
	updated.IndexedMetrics = inferred.IndexedMetrics

	if updated.MIB.TableNames == nil {
		updated.MIB.TableNames = map[string]string{}
	}

	for metricName := range updated.IndexedMetrics {
		resolved, err := resolveTableName(metricName, updated.MIB.TableNames)
		if err != nil {
			updated.MIB.TableNames[metricName] = requiredTableNamePlaceholder
			continue
		}
		if strings.TrimSpace(resolved) == "" || strings.TrimSpace(resolved) == requiredTableNamePlaceholder {
			updated.MIB.TableNames[metricName] = requiredTableNamePlaceholder
		}
	}

	return updated
}

func GenerateMIB(config GeneratedConfig) error {
	_ = config
	return fmt.Errorf("generate-mib is not implemented yet")
}

func mapsEqual(left map[string]string, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}

	for key, value := range left {
		if right[key] != value {
			return false
		}
	}

	return true
}

func indexedMetricsEqual(left map[string]IndexedMetricConfig, right map[string]IndexedMetricConfig) bool {
	leftBytes, leftErr := json.Marshal(left)
	rightBytes, rightErr := json.Marshal(right)
	if leftErr != nil || rightErr != nil {
		return false
	}

	return bytes.Equal(leftBytes, rightBytes)
}

func ScrapeAndAggregate(metricEndpoint string, verbose bool) (ScrapeResult, error) {
	resp, err := http.Get(metricEndpoint)
	if err != nil {
		return ScrapeResult{}, fmt.Errorf("fetch metrics: %w", err)
	}
	defer resp.Body.Close()

	log.Printf("Metrics fetched from %s", metricEndpoint)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return ScrapeResult{}, fmt.Errorf("read metrics body: %w", err)
	}

	contentType := resp.Header.Get("Content-Type")
	parser, err := textparse.New(body, contentType, nil, textparse.ParserOptions{
		FallbackContentType: "text/plain",
	})
	if err != nil {
		log.Printf("Parser selection warning: %v", err)
	}
	if parser == nil {
		return ScrapeResult{}, fmt.Errorf("unable to construct parser for content type %q", contentType)
	}

	stats := map[string]*MetricStats{}
	metricSeries := map[string]map[string]SeriesDefinition{}

	for {
		entry, err := parser.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ScrapeResult{}, fmt.Errorf("parse metrics: %w", err)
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

		seriesLabels := LabelValues{}
		lbls.Range(func(label labels.Label) {
			if label.Name == labels.MetricName {
				return
			}
			seriesLabels[label.Name] = label.Value
		})

		if len(seriesLabels) > 0 {
			signature := LabelSignature(seriesLabels)
			if metricSeries[metricName] == nil {
				metricSeries[metricName] = map[string]SeriesDefinition{}
			}
			if _, exists := metricSeries[metricName][signature]; !exists {
				metricSeries[metricName][signature] = SeriesDefinition{Labels: seriesLabels}
			}
		}
	}

	log.Printf("Status Code: %d", resp.StatusCode)
	return ScrapeResult{
		MetricStats:  stats,
		MetricSeries: metricSeries,
	}, nil
}

func GenerateMetricConfig(result ScrapeResult, endpoint string, baseOID string, scrapeInterval int) (GeneratedConfig, error) {
	metricNames := make([]string, 0, len(result.MetricStats))
	for metricName := range result.MetricStats {
		metricNames = append(metricNames, metricName)
	}
	sort.Strings(metricNames)

	trimmedBaseOID := strings.TrimSuffix(baseOID, ".")
	dataTypes := make(map[string]string, len(metricNames))
	proposedOIDs := make(map[string]string, len(metricNames))
	indexedMetrics := map[string]IndexedMetricConfig{}
	idOrigins := map[string]string{}
	nextOIDIndex := 1

	for _, metricName := range metricNames {
		metricStats := result.MetricStats[metricName]
		snmpName := ToSNMPName(metricName)
		inferredType := InferTypeFromStats(metricName, metricStats)

		seriesBySignature := result.MetricSeries[metricName]
		if len(seriesBySignature) == 0 {
			if err := registerField(dataTypes, proposedOIDs, idOrigins, snmpName, inferredType, fmt.Sprintf("%s.%d", trimmedBaseOID, nextOIDIndex), metricName); err != nil {
				return GeneratedConfig{}, err
			}
			nextOIDIndex++
			continue
		}

		indexKey := fmt.Sprintf("%s_index", snmpName)
		valueKey := fmt.Sprintf("%s_value", snmpName)
		if err := registerField(dataTypes, proposedOIDs, idOrigins, indexKey, "Integer32", fmt.Sprintf("%s.%d", trimmedBaseOID, nextOIDIndex), metricName+" index"); err != nil {
			return GeneratedConfig{}, err
		}
		nextOIDIndex++
		if err := registerField(dataTypes, proposedOIDs, idOrigins, valueKey, inferredType, fmt.Sprintf("%s.%d", trimmedBaseOID, nextOIDIndex), metricName+" value"); err != nil {
			return GeneratedConfig{}, err
		}
		nextOIDIndex++

		labelNames := LabelNamesFromSeries(seriesBySignature)
		labelKeys := make(map[string]string, len(labelNames))
		for _, labelName := range labelNames {
			labelTypeName := fmt.Sprintf("%s_label_%s", snmpName, ToSNMPName(labelName))
			if err := registerField(dataTypes, proposedOIDs, idOrigins, labelTypeName, "OctetString", fmt.Sprintf("%s.%d", trimmedBaseOID, nextOIDIndex), metricName+" label "+labelName); err != nil {
				return GeneratedConfig{}, err
			}
			nextOIDIndex++
			labelKeys[labelName] = labelTypeName
		}

		signatures := make([]string, 0, len(seriesBySignature))
		for signature := range seriesBySignature {
			signatures = append(signatures, signature)
		}
		sort.Strings(signatures)

		rows := make(map[string]LabelValues, len(signatures))
		for idx, signature := range signatures {
			rowIndex := strconv.Itoa(idx + 1)
			rowLabels := LabelValues{}
			for _, labelName := range labelNames {
				rowLabels[labelName] = seriesBySignature[signature].Labels[labelName]
			}
			rows[rowIndex] = rowLabels
		}

		indexedMetrics[snmpName] = IndexedMetricConfig{
			IndexKey:  indexKey,
			ValueKey:  valueKey,
			LabelKeys: labelKeys,
			Rows:      rows,
		}
	}

	mib := DefaultMIBConfigStub()
	for metricName := range indexedMetrics {
		mib.TableNames[metricName] = requiredTableNamePlaceholder
	}

	return GeneratedConfig{
		ScrapeInterval: scrapeInterval,
		Endpoint:       endpoint,
		DataTypes:      dataTypes,
		ProposedOIDs:   proposedOIDs,
		IndexedMetrics: indexedMetrics,
		MIB:            mib,
	}, nil
}

func registerField(dataTypes map[string]string, proposedOIDs map[string]string, idOrigins map[string]string, key string, dataType string, oid string, origin string) error {
	if existingOrigin, exists := idOrigins[key]; exists {
		return fmt.Errorf("name collision: generated identifier %q from %q conflicts with %q; choose explicit names to disambiguate", key, origin, existingOrigin)
	}

	idOrigins[key] = origin
	dataTypes[key] = dataType
	proposedOIDs[key] = oid
	return nil
}

func LoadGeneratedConfig(path string) (GeneratedConfig, error) {
	bytesIn, err := os.ReadFile(path)
	if err != nil {
		return GeneratedConfig{}, fmt.Errorf("read config file %q: %w", path, err)
	}

	var cfg GeneratedConfig
	if err := json.Unmarshal(bytesIn, &cfg); err != nil {
		return GeneratedConfig{}, fmt.Errorf("parse config file %q: %w", path, err)
	}

	return cfg, nil
}

func ValidateMIBTableNames(config GeneratedConfig) error {
	if len(config.IndexedMetrics) == 0 {
		return nil
	}

	if config.MIB.TableNames == nil {
		return fmt.Errorf("mib.tableNames is required for indexed metrics")
	}

	missing := []string{}
	for metricName := range config.IndexedMetrics {
		tableName, err := resolveTableName(metricName, config.MIB.TableNames)
		if err != nil {
			return err
		}
		tableName = strings.TrimSpace(tableName)
		if tableName == "" || tableName == requiredTableNamePlaceholder {
			missing = append(missing, metricName)
		}
	}

	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("mib.tableNames must be explicitly set for indexed metrics (currently missing/default): %s", strings.Join(missing, ", "))
	}

	return nil
}

func resolveTableName(metricName string, tableNames map[string]string) (string, error) {
	if tableName, exists := tableNames[metricName]; exists {
		return tableName, nil
	}

	if tableName, exists := tableNames["*"]; exists {
		return tableName, nil
	}

	fuzzyMatches := []string{}
	for pattern := range tableNames {
		if pattern == "" || pattern == "*" || !strings.Contains(pattern, "*") {
			continue
		}
		if wildcardMatch(pattern, metricName) {
			fuzzyMatches = append(fuzzyMatches, pattern)
		}
	}

	if len(fuzzyMatches) == 1 {
		return tableNames[fuzzyMatches[0]], nil
	}

	if len(fuzzyMatches) > 1 {
		sort.Strings(fuzzyMatches)
		return "", fmt.Errorf("mib.tableNames has ambiguous fuzzy matches for %q: %s", metricName, strings.Join(fuzzyMatches, ", "))
	}

	return "", nil
}

func wildcardMatch(pattern string, value string) bool {
	if pattern == "*" {
		return true
	}

	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return value == pattern
	}

	startAnchored := !strings.HasPrefix(pattern, "*")
	endAnchored := !strings.HasSuffix(pattern, "*")
	index := 0

	for i, part := range parts {
		if part == "" {
			continue
		}

		found := strings.Index(value[index:], part)
		if found < 0 {
			return false
		}

		if i == 0 && startAnchored && index+found != 0 {
			return false
		}

		index += found + len(part)
	}

	if endAnchored {
		lastPart := ""
		for i := len(parts) - 1; i >= 0; i-- {
			if parts[i] != "" {
				lastPart = parts[i]
				break
			}
		}
		if lastPart != "" && !strings.HasSuffix(value, lastPart) {
			return false
		}
	}

	return true
}

func LabelSignature(labels LabelValues) string {
	if len(labels) == 0 {
		return ""
	}

	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+labels[key])
	}

	return strings.Join(parts, "|")
}

func LabelNamesFromSeries(seriesBySignature map[string]SeriesDefinition) []string {
	nameSet := map[string]struct{}{}
	for _, definition := range seriesBySignature {
		for labelName := range definition.Labels {
			nameSet[labelName] = struct{}{}
		}
	}

	labelNames := make([]string, 0, len(nameSet))
	for labelName := range nameSet {
		labelNames = append(labelNames, labelName)
	}
	sort.Strings(labelNames)

	return labelNames
}

func WriteGeneratedConfig(config GeneratedConfig, configOut string, force bool) error {
	payload, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	if configOut == "-" {
		fmt.Println(string(payload))
		return nil
	}

	if !force {
		if _, err := os.Stat(configOut); err == nil {
			return fmt.Errorf("config file %q already exists; rerun with -f or --force to overwrite", configOut)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("stat config file %q: %w", configOut, err)
		}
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
