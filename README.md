# Zigbee2MQTT Log Parser

A flexible Go tool to analyze zigbee2mqtt logs and generate insights about device behavior, message rates, and errors.

## Features

- Configurable time intervals (default: 10 minutes)
- Per-device statistics tracking:
  - Message rate (MQTT publish events)
  - MAC_CHANNEL_ACCESS_FAILURE errors from failed pings
  - MAC_CHANNEL_ACCESS_FAILURE errors from publish/read operations
  - Other error types
- Top K devices reporting (default: 10)
- Optional LLM prompt generation for anomaly detection

## Installation

```bash
go build -o zigbee-log-parser
```

## Usage

The tool reads logs from stdin:

```bash
# Basic usage with default 10-minute intervals
cat log.log | ./zigbee-log-parser

# Custom 5-minute intervals
cat log.log | ./zigbee-log-parser -interval 5

# Show top 20 devices per interval
cat log.log | ./zigbee-log-parser -top 20

# Generate LLM analysis prompt
cat log.log | ./zigbee-log-parser -prompt

# Show only entries with errors in the full detailed report
cat log.log | ./zigbee-log-parser -errors-only

# Combine options
cat log.log | ./zigbee-log-parser -interval 15 -top 5 -errors-only
```

## Command-Line Options

- `-interval N`: Time interval in minutes for grouping statistics (default: 10)
- `-top K`: Number of top devices to show per interval (default: 10)
- `-prompt`: Generate an LLM prompt for spike and anomaly detection (outputs only the prompt)
- `-errors-only`: Show only entries with errors in the full detailed report section (reduces output by ~85%)

## Log Format

The tool expects zigbee2mqtt logs in this format:
```
[2026-02-05 22:57:08] info:     z2m:mqtt: MQTT publish: topic 'zigbee2mqtt/Device Name', payload '...'
[2026-02-06 07:12:08] warning:  z2m: Failed to ping 'Device Name' (attempt 1/1, ... MAC_CHANNEL_ACCESS_FAILURE ...)
[2026-02-05 19:03:07] error:    zh:controller:device: Read response to ... failed (... MAC_CHANNEL_ACCESS_FAILURE ...)
```

## Output

The tool generates a comprehensive multi-section report:

1. **Overall Summary**: Time range, total devices, messages, and error breakdown
2. **Device Summary**: Aggregated per-device statistics (sorted by errors, then message count)
   - Total messages and average per interval
   - Ping failures, Publish/Read failures, and other errors
   - ⚠️ markers for devices with issues
3. **Intervals with Errors**: Lists only time periods with problems (not all intervals!)
   - **Error Timeline**: Professional ASCII graph showing error distribution over time
   - Clear Y-axis scale showing error counts
   - Visible baseline at 0 for easy reference
   - X-axis time labels showing 4-8 evenly-spaced time markers
   - Automatically adapts label density based on number of intervals
   - Peak, total, and interval statistics below graph
   - Makes temporal patterns and spikes immediately obvious
   - Lists detailed breakdown of which devices failed and error types
4. **Top 5 Busiest Intervals**: Peak activity periods with device breakdowns
5. **Full Detailed Report**: Complete table of all interval × device combinations
   - **TOTAL line** per interval showing aggregate statistics (marked with ═ or ⚠)
   - Interval start/end times
   - Device name and message counts
   - **Msg/Min**: Normalized per-minute rate (regardless of interval duration)
   - Error breakdown with ⚠️ markers
6. **LLM Prompt** (optional with `-prompt` flag): Comprehensive analysis prompt including summary sections and JSON data

## Example

```bash
cat log.log | ./zigbee-log-parser -interval 10 -top 5
```

Output:
```
Zigbee2MQTT Log Analysis Report
====================================================================================================

Summary:
  Time Range: 2026-02-05 12:08:53 to 2026-02-06 09:11:44
  Total Intervals: 127
  Total Messages: 45231
  Total Ping Failures: 15
  Total Publish/Read Failures: 8
  Total Other Errors: 2

Interval 1: 2026-02-05 12:00:00 to 12:10:00
----------------------------------------------------------------------------------------------------
Top 5 Devices by Activity:

Device                                           Messages   PingFail  Pub/ReadFail   OtherErr
----------------------------------------------------------------------------------------------------
Energy Meter                                           45          0             0          0
Temperatura Studio                                     23          0             0          0
Luce Studio Porta                                      12          0             0          0
...
```

## LLM Analysis Workflow

1. Run the tool with `-prompt` flag to generate a comprehensive analysis prompt:
   ```bash
   cat log.log | ./zigbee-log-parser -prompt > prompt.txt
   ```
2. The prompt includes:
   - Overall summary (time range, totals, error counts)
   - Top 10 devices by error count with detailed breakdowns
   - All problematic intervals with affected devices
   - Complete JSON dataset with normalized per-minute message rates
   - Analysis instructions and guidelines
3. Copy the entire output and paste into your preferred LLM (Claude, GPT-4, etc.)
4. Get insights about:
   - Network-wide issues and patterns
   - Problematic devices requiring attention
   - Temporal patterns (peak times, recurring failures)
   - Root cause analysis and recommendations

## Code Structure

- `LogEntry`: Represents a parsed log line with timestamp, level, and message
- `DeviceStats`: Tracks statistics for a single device in a time interval
- `IntervalStats`: Aggregates device statistics for a time interval
- `parseLogsFromStdin()`: Reads and parses logs from stdin
- `groupByInterval()`: Groups log entries into time buckets
- `processEntry()`: Classifies log entries and updates statistics
- `printErrorTimeline()`: Generates ASCII graph visualization using [asciigraph](https://github.com/guptarohit/asciigraph)
- `generateReport()`: Creates the human-readable report
- `generateLLMPrompt()`: Creates LLM analysis prompt with JSON data

## Dependencies

- [asciigraph](https://github.com/guptarohit/asciigraph) - ASCII line graph rendering

## License

MIT
