# Metrics Package

**Package**: `metrics`
**Path**: `/metrics/`
**Purpose**: Prometheus-compatible metrics collection and HTTP endpoint exposure

## Overview

The metrics package provides a thread-safe, Prometheus-compatible metrics collection system for monitoring Ofelia's job execution, Docker operations, and HTTP API performance. It implements counters, gauges, and histograms with automatic initialization of default metrics.

## Enabling the Endpoint

The daemon records and serves metrics only when they are switched on. They need the web server:

```ini
[global]
enable-web = true
enable-metrics = true
```

The flag is `--enable-metrics`, the environment variable `OFELIA_ENABLE_METRICS`. A change needs a restart, and container labels cannot set it. Without `enable-web` the setting has no effect and the daemon logs a warning.

`GET /metrics` answers on `web-address` (default `:8081`). **It is readable without a login**, like `/health`, also with `web-auth-enabled`: everyone who can reach the address can read it. The metrics are totals of the whole daemon, so they contain no job names, commands, container names or other configuration values. Requests count toward the rate limit of 100 per minute and client IP.

## Key Types

### Collector

Thread-safe metrics collector that manages all application metrics.

```go
type Collector struct {
    mu      sync.RWMutex
    metrics map[string]*Metric
}
```

**Methods**:
- `NewCollector() *Collector` - Creates new metrics collector
- `InitDefaultMetrics()` - Initializes standard Ofelia metrics
- `Export() string` - Exports metrics in Prometheus text format
- `Handler() http.HandlerFunc` - Returns HTTP handler for `/metrics` endpoint

### Metric Types

#### Counter
Monotonically increasing value (e.g., total jobs executed).

```go
RegisterCounter(name, help string)
IncrementCounter(name string, value float64)
```

#### Gauge
Value that can go up or down (e.g., currently running jobs).

```go
RegisterGauge(name, help string)
SetGauge(name string, value float64)
```

#### Histogram
Distribution of values in configurable buckets (e.g., job duration).

```go
RegisterHistogram(name, help string, buckets []float64)
ObserveHistogram(name string, value float64)
```

### JobMetrics

Tracks the runs of jobs that no `core.Scheduler` runs, with automatic duration calculation. The daemon does not use it: the scheduler reports its runs to the collector itself, and using `JobMetrics` on the same collector would count them twice.

```go
type JobMetrics struct {
    collector *Collector
    startTime map[string]time.Time
    mu        sync.Mutex
}
```

**Usage**:
```go
jm := NewJobMetrics(collector)
jm.JobStarted("backup-001")
// ... job execution ...
jm.JobCompleted("backup-001", success)
```

## Default Metrics

`InitDefaultMetrics` registers these metrics, and the daemon serves exactly them. The counters start at zero when the daemon starts.

### Job Metrics
| Metric | Type | Description |
|--------|------|-------------|
| `ofelia_jobs_total` | Counter | Finished job runs, without skipped ones |
| `ofelia_jobs_failed_total` | Counter | Failed job runs, panics included |
| `ofelia_jobs_running` | Gauge | Currently running jobs |
| `ofelia_job_duration_seconds` | Histogram | Duration of a finished job run; the bucket bounds reach from 0.1 seconds to 24 hours, the default `max-runtime` |

A run that a reload cancels, because its job was changed or removed, counts as failed.

### Dispatch Metrics

go-cron dispatches a job when it is due or triggered. Not every dispatch becomes a run: the job limit, `no-overlap` or a run that is still stopping can skip it.

| Metric | Type | Description |
|--------|------|-------------|
| `ofelia_cron_jobs_started_total` | Counter | Dispatches, including ones that were then skipped |
| `ofelia_cron_jobs_completed_total` | Counter | Dispatches that ended, including skipped ones |
| `ofelia_cron_jobs_panicked_total` | Counter | Job runs that panicked |
| `ofelia_cron_jobs_scheduled_total` | Counter | Times the schedule of a job was evaluated: at the start of the scheduler, when a job is registered, and after each due time. Jobs without a next run, such as `@triggered`, count at the start and at registration too |

### Workflow Metrics

Fed by chains of jobs that `depends-on`, `on-success` and `on-failure` link. A job that several jobs name in `on-success` or `on-failure` belongs to the chain of one of them, and to none of these chains if it has a `depends-on` as well. A start by a job whose chain it does not belong to begins a new chain, which counts here only if the job has dependent jobs of its own.

| Metric | Type | Description |
|--------|------|-------------|
| `ofelia_workflow_completions_total` | Counter | Ended workflows, including ones a shutdown canceled |
| `ofelia_workflow_job_results_total` | Counter | Results of the jobs in these workflows |

### Docker Metrics
| Metric | Type | Description |
|--------|------|-------------|
| `ofelia_docker_operations_total` | Counter | Docker API operations |
| `ofelia_docker_errors_total` | Counter | Failed Docker API operations and event stream errors |

Compose jobs run the `docker compose` command, whose own calls are not counted.

### Container Monitoring Metrics
| Metric | Type | Description |
|--------|------|-------------|
| `ofelia_container_monitor_events_total` | Counter | Container events received |
| `ofelia_container_monitor_fallbacks_total` | Counter | Fallbacks to polling |
| `ofelia_container_monitor_method` | Gauge | 1 while Docker events report container changes; 0 with polling, without detection, and after an event stream error until the next event arrives |
| `ofelia_container_wait_duration_seconds` | Histogram | Time spent waiting for the container of a `job-run` to exit, with the same bucket bounds as the job duration |

### Retry Metrics

Fed by jobs with `max-retries`. A run and its retries count as one run in the job metrics, and its duration includes the waits.

| Metric | Type | Description |
|--------|------|-------------|
| `ofelia_job_retries_total` | Counter | Retries that ended, without the first attempt of a run |
| `ofelia_job_retry_success_total` | Counter | Retries that succeeded |
| `ofelia_job_retry_failed_total` | Counter | Retries that ended with an error, also when the job skipped the run or the run was canceled |
| `ofelia_job_retry_delay_seconds` | Histogram | Wait before a retry |

### HTTP Metrics
| Metric | Type | Description |
|--------|------|-------------|
| `ofelia_http_requests_total` | Counter | Answered requests to the web server, including scrapes and requests answered with 401 or 429 |
| `ofelia_http_request_duration_seconds` | Histogram | HTTP request duration |

### System Metrics
| Metric | Type | Description |
|--------|------|-------------|
| `ofelia_up` | Gauge | 1 while the daemon answers |

## Usage Examples

### Basic Setup

```go
import "github.com/netresearch/ofelia/metrics"

// Create collector
collector := metrics.NewCollector()

// Initialize default metrics
collector.InitDefaultMetrics()

// Expose metrics endpoint
http.Handle("/metrics", collector.Handler())
```

### Custom Metrics

```go
// Register custom counter
collector.RegisterCounter(
    "ofelia_custom_events_total",
    "Total custom events processed",
)

// Increment counter
collector.IncrementCounter("ofelia_custom_events_total", 1)

// Register custom histogram with buckets
collector.RegisterHistogram(
    "ofelia_custom_duration_seconds",
    "Custom operation duration",
    []float64{0.1, 0.5, 1, 5, 10},
)

// Observe value
collector.ObserveHistogram("ofelia_custom_duration_seconds", 2.5)
```

### Job Metrics Tracking

```go
// Create job metrics tracker
jobMetrics := metrics.NewJobMetrics(collector)

// Track job execution
jobID := "backup-db-001"
jobMetrics.JobStarted(jobID)

// Execute job...
success := executeJob()

// Record completion (automatically calculates duration)
jobMetrics.JobCompleted(jobID, success)
```

### HTTP Middleware

```go
// Wrap HTTP handlers with metrics
handler := metrics.HTTPMetrics(collector)(yourHandler)
http.Handle("/api/jobs", handler)
```

### Docker Operations

```go
// Record Docker operation
collector.RecordDockerOperation("container.create")

// Record Docker error
collector.RecordDockerError("container.start")
```

### Container Monitoring

```go
// Record container event
collector.RecordContainerEvent()

// Record fallback to polling
collector.RecordContainerMonitorFallback()

// Set monitoring method
collector.RecordContainerMonitorMethod(usingEvents)

// Record wait duration
collector.RecordContainerWaitDuration(seconds)
```

### Retry Tracking

```go
// Record the wait before a retry
collector.RecordRetryDelay(seconds)

// Record a retry that ended; the first run of a job is not a retry
collector.RecordJobRetry(
    jobName,
    retryNumber,
    success,
)
```

## Integration Points

### Core Integration
- **[Scheduler](../../core/scheduler.go)**: Dispatch and workflow metrics
- **[Job runs](../../core/run_metrics.go)**: Job run metrics
- **[Retries](../../core/retry.go)**: Retry metrics
- **[Docker Provider](../../core/docker_sdk_provider.go)**: Docker operation and container wait metrics
- **[Docker Handler](../../cli/docker_config_handler.go)**: Container monitoring metrics

### Web Integration
- **[Server](../../web/server.go)**: `RegisterMetricsEndpoint` serves `/metrics` and records the HTTP metrics

## Prometheus Configuration

To scrape metrics from Ofelia:

```yaml
scrape_configs:
  - job_name: 'ofelia'
    static_configs:
      - targets: ['localhost:8081']
    metrics_path: '/metrics'
    scrape_interval: 15s
```

## Grafana Dashboard Example

```json
{
  "panels": [
    {
      "title": "Jobs Executed",
      "targets": [
        {
          "expr": "rate(ofelia_jobs_total[5m])"
        }
      ]
    },
    {
      "title": "Job Duration (p95)",
      "targets": [
        {
          "expr": "histogram_quantile(0.95, rate(ofelia_job_duration_seconds_bucket[1h]))"
        }
      ]
    },
    {
      "title": "Currently Running Jobs",
      "targets": [
        {
          "expr": "ofelia_jobs_running"
        }
      ]
    }
  ]
}
```

## Thread Safety

All metric operations are thread-safe using `sync.RWMutex`:
- Read operations use `RLock()`
- Write operations use `Lock()`
- Concurrent metric updates are safely handled

## Performance Considerations

- **Lock Contention**: Read-heavy workloads benefit from `RWMutex`
- **Memory Usage**: ~100 bytes per metric + histogram buckets
- **Export Performance**: O(n) where n = number of metrics
- **HTTP Handler**: Acquires read lock for full export duration

## Testing

```bash
# Run metrics tests
go test ./metrics -v

# Check the endpoint of a daemon started with --enable-web --enable-metrics
curl http://localhost:8081/metrics
```

## Related Documentation

- [Core Package](./core.md) - Job execution integration
- [Web Package](./web.md) - HTTP endpoint integration
- [API Documentation](../API.md) - Metrics endpoint details
- [PROJECT_INDEX](../PROJECT_INDEX.md) - Overall system architecture
