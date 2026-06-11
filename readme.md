# What is this?
This is a utility that acts as an agentx SNMP extension that scrapes Prometheus endpoints and exposes them to the parent SNMP service. Prometheus (OpenMetrics v1) and SNMP have some fundamental differences in how they represent data. This aims to land in the reasonable middle ground where they overlap, fork it if that doesn't work for you.

The utility operates as a long running service or as a command line utility for configuration. 

## Feature TODO
- [x] Scrape and infer types from an endpoint
- [x] Generate configuration with inferred types, names and proposed OIDs
- [x] Parse command line arguements
- [x] Parse labels and expose as OCTET STRING values
- [x] Generate MIB from configured types
- [ ] HTTP authentication: Basic, OAuth.

## Service Configuration
Configuring this utility as a service amounts to setting the target endpoint, scrape interval in seconds (0 for on-demand, no caching), and setting the datatypes which values should be presented as on the SNMP side. Datatype configurations also inform types in the MIB file.

### Example
```json
{
    "scrapeInterval": 0,
    "endpoint": "https://localhost:7127",
    "dataTypes": {
        "lastSuccessfulSync": "DateAndTime",
        "serviceUptime": "Timeticks"
    }
}
```

## Indexed Metrics
When a Prometheus metric name appears with multiple label combinations, the generator models it as an SNMP-style table.

- Each unique label set for a metric becomes one row.
- A synthetic integer index (`..._index`) is created to identify each row.
- The metric value is exposed as a value column (`..._value`).
- Label values are exposed as `OctetString` columns (`..._label_<labelName>`).

This provides an SNMP-like translation pattern similar to `ifIndex`: clients can walk table rows by index and then read value and label columns for each row.

### Indexed Output Example
```json
{
    "dataTypes": {
        "connector_sync_updates_index": "Integer32",
        "connector_sync_updates_value": "Gauge32",
        "connector_sync_updates_label_connector": "OctetString"
    },
    "indexedMetrics": {
        "connector_sync_updates": {
            "indexKey": "connector_sync_updates_index",
            "valueKey": "connector_sync_updates_value",
            "labelKeys": {
                "connector": "connector_sync_updates_label_connector"
            },
            "rows": {
                "1": {
                    "connector": "garage.mcardletech.com"
                },
                "2": {
                    "connector": "mcardletech.onmicrosoft.com - AAD"
                }
            }
        }
    }
}
```

### Index Stability Notes
- Index values are assigned per metric name, not globally across all metrics.
- Within one generation run, assignment is deterministic.
- If the set of label combinations changes over time, row indices may be reassigned in future generations.

## MIB Generation Behavior
- The JSON config is authoritative for MIB generation.
- When `--generate-mib` is used with `--endpoint`, the tool scrapes that endpoint and compares inferred metric shape against the JSON (`dataTypes`, `proposedOIDs`, `indexedMetrics`).
- When `--generate-mib` is used without `--endpoint`, it generates from the specified config file directly (no scrape validation).
- If drift is detected, MIB generation fails and exits non-zero unless `--force` or `--patch-config` is also set.
- With `--force` or `--patch-config`, the JSON is updated first, then MIB generation continues.
- MIB generation failure behavior is fixed as strict. Any generation error fails with a non-zero exit code.
- Output file path is derived from `--config-file` by replacing its extension with `.mib`.

## CLI Options
- `-d, --daemon`: Daemon mode. Used for executing as a service. Logs are written to stdout, stderror.
- `-c, --config-file`: Path to the configuration file. 
- `-e, --endpoint`: The HTTP endpoint to poll for metrics.
- `-f, --force`: Overwrite existing configuration file.
- `-g, --generate-config`: Generate configuration. Used to poll an endpoint and generate a configuration json file. If an existing json file exists, it will not be overwritten without the -f (force) flag.
- `-h, --help`: Show help about these options.
- `-p, --patch-config`: Combine existing configuration (if exists) with inferred configuration from polling endpoint.
- `-m, --generate-mib`: Generate MIB description from `--config-file` even when no endpoint is provided. If `-e` is also provided and scrape inference differs from JSON, it fails unless `-f` or `-p` is also set.