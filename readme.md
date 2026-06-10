# What is this?
This is a utility that acts as an agentx SNMP extension that scrapes Prometheus endpoints and exposes them to the parent SNMP service. Prometheus (OpenMetrics v1) and SNMP have some fundamental differences in how they represent data. This aims to land in the reasonable middle ground where they overlap, fork it if that doesn't work for you.

The utility operates as a long running service or as a command line utility for configuration. 

## Feature TODO
- [x] Scrape and infer types from an endpoint
- [x] Generate configuration with inferred types, names and proposed OIDs
- [ ] Parse command line arguements
- [ ] Parse labels and expose as OCTET STRING values
- [ ] Generate MIB from configured types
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

## CLI Options
- `-d, --daemon`: Daemon mode. Used for executing as a service. Logs are written to stdout, stderror.
- `-c, --config-file`: Path to the configuration file. 
- `-e, --endpoint`: The HTTP endpoint to poll for metrics.
- `-f, --force`: Overwrite existing configuration file.
- `-g, --generate-config`: Generate configuration. Used to poll an endpoint and generate a configuration json file. If an existing json file exists, it will not be overwritten without the -f (force) flag.
- `-h, --help`: Show help about these options.
- `-p, --patch-config`: Combine existing configuration (if exists) with inferred configuration from polling endpoint.
- `-m, --generate-mib`: Generate MIB description based on infered or explicit configuration. Panics if there's no configuration and an endpoint is not specified.