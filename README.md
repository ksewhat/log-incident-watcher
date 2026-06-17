# Log Incident Watcher

A small Go-based Linux log incident watcher.

This application scans a real Linux log file using an absolute file path, detects suspicious log patterns such as warn, error, panic, fail, denied, refused, and timeout, and exposes the detected incidents through simple HTTP endpoints.

## Why I built this

This project was created as a hands-on Go practice project connected to my background in APM, Observability, Linux operations, and incident analysis.

Instead of building a simple toy application, this project focuses on a practical system engineering scenario: reading Linux log files, detecting incident-like patterns, limiting scan load, and exposing basic health and metrics endpoints.

## Features

- Scan a real Linux log file using an absolute path
- Detect incident-like keywords from log lines
- Limit initial scan range with --max-lines
- Limit maximum file size with --max-size-mb
- Keep only recent incidents in memory with --max-incidents
- Expose HTTP endpoints:
  - /health
  - /metrics
  - /incidents
- Use Go concepts:
  - struct
  - pointer receiver
  - error handling
  - defer
  - goroutine
  - channel
  - mutex
  - panic/recover

## Usage

Build the application:

    go build -o log-incident-watcher

Run with a Linux log file:

    ./log-incident-watcher --file /var/log/syslog --port 8080 --max-lines 5000 --max-incidents 100 --max-size-mb 100

If the target log file requires permission:

    sudo ./log-incident-watcher --file /var/log/auth.log --port 8080

## API

Health check:

    curl localhost:8080/health

Metrics:

    curl localhost:8080/metrics

Incidents:

    curl -s localhost:8080/incidents | python3 -m json.tool

## Example Metrics

    log_incident_total 100
    log_incident_warn_total 28
    log_incident_error_total 17
    log_incident_panic_total 0
    log_incident_fail_total 55
    watched_file "/var/log/syslog"

## Safety Limits

To avoid unnecessary load on production-like systems, this tool includes basic safety limits.

| Option | Purpose |
|---|---|
| --max-lines | Limits the number of log lines scanned |
| --max-incidents | Limits incidents stored in memory |
| --max-size-mb | Blocks scanning files larger than the configured size |

## Project Status

Current version: v0.1

This version performs an initial scan of an existing log file and exposes the result through HTTP endpoints.

Planned improvements:

- Tail-like real-time log watching
- Graceful shutdown with context
- Better log timestamp parsing
- Prometheus-compatible metrics
- Unit tests and GitHub Actions CI
