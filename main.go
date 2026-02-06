package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/guptarohit/asciigraph"
)

// LogEntry represents a parsed log line
type LogEntry struct {
	Timestamp time.Time
	Level     string
	Category  string
	Message   string
}

// DeviceStats tracks statistics for a device in a time interval
type DeviceStats struct {
	Device              string
	MessageCount        int
	PingFailures        int
	PublishReadFailures int
	OtherErrors         int
}

// IntervalStats tracks statistics for all devices in a time interval
type IntervalStats struct {
	Start   time.Time
	End     time.Time
	Devices map[string]*DeviceStats
}

var (
	// Regular expressions for parsing
	logLineRegex      = regexp.MustCompile(`^\[(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})\]\s+(\w+):\s+(.*?):\s+(.*)$`)
	deviceTopicRegex  = regexp.MustCompile(`topic\s+'zigbee2mqtt/([^/']+)`)
	devicePingRegex   = regexp.MustCompile(`ping\s+'([^']+)'`)
	deviceErrorRegex  = regexp.MustCompile(`to\s+'([^']+)'`)
	macChannelFailure = "MAC_CHANNEL_ACCESS_FAILURE"
)

func main() {
	// Parse command-line flags
	intervalMinutes := flag.Int("interval", 10, "Time interval in minutes for grouping statistics")
	topK := flag.Int("top", 10, "Number of top devices to show per interval")
	generatePrompt := flag.Bool("prompt", false, "Generate LLM prompt for spike detection")
	errorsOnly := flag.Bool("errors-only", false, "Show only entries with errors in the full detailed report")
	flag.Parse()

	intervalDuration := time.Duration(*intervalMinutes) * time.Minute

	// Parse logs from stdin
	entries := parseLogsFromStdin()
	if len(entries) == 0 {
		fmt.Fprintln(os.Stderr, "No log entries found")
		return
	}

	// Group entries by time intervals
	intervals := groupByInterval(entries, intervalDuration)

	// Generate output based on mode
	if *generatePrompt {
		// Generate LLM prompt only
		generateLLMPrompt(intervals, *topK)
	} else {
		// Generate regular report
		generateReport(intervals, *topK, *errorsOnly)
	}
}

// parseLogsFromStdin reads and parses log lines from stdin
func parseLogsFromStdin() []LogEntry {
	var entries []LogEntry
	scanner := bufio.NewScanner(os.Stdin)
	// Increase buffer size for long log lines
	const maxCapacity = 1024 * 1024
	buf := make([]byte, maxCapacity)
	scanner.Buffer(buf, maxCapacity)

	for scanner.Scan() {
		line := scanner.Text()
		if entry, ok := parseLine(line); ok {
			entries = append(entries, entry)
		}
	}

	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "Error reading stdin: %v\n", err)
	}

	return entries
}

// parseLine parses a single log line
func parseLine(line string) (LogEntry, bool) {
	// Remove log.log: prefix if present
	line = strings.TrimPrefix(line, "log.log:")

	matches := logLineRegex.FindStringSubmatch(line)
	if len(matches) != 5 {
		return LogEntry{}, false
	}

	timestamp, err := time.Parse("2006-01-02 15:04:05", matches[1])
	if err != nil {
		return LogEntry{}, false
	}

	return LogEntry{
		Timestamp: timestamp,
		Level:     matches[2],
		Category:  matches[3],
		Message:   matches[4],
	}, true
}

// groupByInterval groups log entries into time intervals
func groupByInterval(entries []LogEntry, interval time.Duration) []*IntervalStats {
	if len(entries) == 0 {
		return nil
	}

	// Sort entries by timestamp
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Timestamp.Before(entries[j].Timestamp)
	})

	var intervals []*IntervalStats
	var currentInterval *IntervalStats

	for _, entry := range entries {
		// Check if we need a new interval
		if currentInterval == nil || entry.Timestamp.After(currentInterval.End) || entry.Timestamp.Before(currentInterval.Start) {
			if currentInterval != nil {
				intervals = append(intervals, currentInterval)
			}

			// Create new interval aligned to the interval duration
			start := entry.Timestamp.Truncate(interval)
			currentInterval = &IntervalStats{
				Start:   start,
				End:     start.Add(interval),
				Devices: make(map[string]*DeviceStats),
			}
		}

		// Process the entry
		processEntry(currentInterval, entry)
	}

	// Add the last interval
	if currentInterval != nil {
		intervals = append(intervals, currentInterval)
	}

	return intervals
}

// processEntry processes a log entry and updates interval statistics
func processEntry(interval *IntervalStats, entry LogEntry) {
	device := extractDeviceName(entry)
	if device == "" {
		return
	}

	// Get or create device stats
	stats, exists := interval.Devices[device]
	if !exists {
		stats = &DeviceStats{Device: device}
		interval.Devices[device] = stats
	}

	// Update statistics based on log level and content
	switch entry.Level {
	case "info":
		if strings.Contains(entry.Message, "MQTT publish") {
			stats.MessageCount++
		}
	case "warning":
		if strings.Contains(entry.Message, "Failed to ping") {
			stats.MessageCount++ // Count as a message
			if strings.Contains(entry.Message, macChannelFailure) {
				stats.PingFailures++
			} else {
				stats.OtherErrors++
			}
		}
	case "error":
		stats.MessageCount++ // Count as a message
		if strings.Contains(entry.Message, macChannelFailure) {
			if strings.Contains(entry.Message, "Publish") || strings.Contains(entry.Message, "Read response") {
				stats.PublishReadFailures++
			} else {
				stats.OtherErrors++
			}
		} else {
			stats.OtherErrors++
		}
	}
}

// extractDeviceName extracts the device name from a log entry
func extractDeviceName(entry LogEntry) string {
	// Try to extract from topic (for info messages)
	matches := deviceTopicRegex.FindStringSubmatch(entry.Message)
	if len(matches) > 1 {
		device := matches[1]
		// Filter out special topics
		if device != "bridge" && !strings.HasPrefix(device, "homeassistant") {
			return device
		}
	}

	// Try to extract from ping messages
	matches = devicePingRegex.FindStringSubmatch(entry.Message)
	if len(matches) > 1 {
		return matches[1]
	}

	// Try to extract from error/warning messages
	matches = deviceErrorRegex.FindStringSubmatch(entry.Message)
	if len(matches) > 1 {
		return matches[1]
	}

	return ""
}

// AggregatedDeviceStats represents overall statistics for a device across all intervals
type AggregatedDeviceStats struct {
	Device               string
	TotalMessages        int
	TotalPingFailures    int
	TotalPublishReadFail int
	TotalOtherErrors     int
	IntervalsActive      int
	AvgMsgRate           float64
}

// generateReport generates and prints the statistics report
func generateReport(intervals []*IntervalStats, topK int, errorsOnly bool) {
	fmt.Println("═══════════════════════════════════════════════════════════════════════════════════════════════════")
	fmt.Println("                          Zigbee2MQTT Log Analysis Report")
	fmt.Println("═══════════════════════════════════════════════════════════════════════════════════════════════════")
	fmt.Println()

	if len(intervals) == 0 {
		fmt.Println("No data to report")
		return
	}

	// Calculate overall statistics
	totalMessages := 0
	totalPingFailures := 0
	totalPublishReadFailures := 0
	totalOtherErrors := 0
	deviceAggregates := make(map[string]*AggregatedDeviceStats)

	for _, interval := range intervals {
		for _, stats := range interval.Devices {
			totalMessages += stats.MessageCount
			totalPingFailures += stats.PingFailures
			totalPublishReadFailures += stats.PublishReadFailures
			totalOtherErrors += stats.OtherErrors

			// Aggregate by device
			if _, exists := deviceAggregates[stats.Device]; !exists {
				deviceAggregates[stats.Device] = &AggregatedDeviceStats{
					Device: stats.Device,
				}
			}
			agg := deviceAggregates[stats.Device]
			agg.TotalMessages += stats.MessageCount
			agg.TotalPingFailures += stats.PingFailures
			agg.TotalPublishReadFail += stats.PublishReadFailures
			agg.TotalOtherErrors += stats.OtherErrors
			agg.IntervalsActive++
		}
	}

	// Calculate average message rates
	for _, agg := range deviceAggregates {
		if agg.IntervalsActive > 0 {
			agg.AvgMsgRate = float64(agg.TotalMessages) / float64(agg.IntervalsActive)
		}
	}

	fmt.Printf("📊 OVERALL SUMMARY\n")
	fmt.Printf("  Time Range     : %s to %s\n",
		intervals[0].Start.Format("2006-01-02 15:04"),
		intervals[len(intervals)-1].End.Format("2006-01-02 15:04"))
	fmt.Printf("  Total Intervals: %d\n", len(intervals))
	fmt.Printf("  Total Devices  : %d\n", len(deviceAggregates))
	fmt.Printf("  Total Messages : %d\n", totalMessages)
	if totalPingFailures+totalPublishReadFailures+totalOtherErrors > 0 {
		fmt.Printf("  ⚠️  Total Errors  : %d (Ping: %d, Pub/Read: %d, Other: %d)\n",
			totalPingFailures+totalPublishReadFailures+totalOtherErrors,
			totalPingFailures, totalPublishReadFailures, totalOtherErrors)
	}
	fmt.Println()

	// Device Summary Section
	printDeviceSummary(deviceAggregates, topK)

	// Problematic Intervals Section
	printProblematicIntervals(intervals)

	// Most Active Devices Per Interval
	printTopIntervalsActivity(intervals, topK)

	// Full detailed report
	printFullReport(intervals, errorsOnly)
}

// printDeviceSummary prints aggregated device statistics
func printDeviceSummary(deviceAggregates map[string]*AggregatedDeviceStats, topK int) {
	fmt.Println("───────────────────────────────────────────────────────────────────────────────────────────────────")
	fmt.Println("📱 DEVICE SUMMARY (sorted by total errors, then message count)")
	fmt.Println("───────────────────────────────────────────────────────────────────────────────────────────────────")

	// Convert to slice and sort
	devices := make([]*AggregatedDeviceStats, 0, len(deviceAggregates))
	for _, agg := range deviceAggregates {
		devices = append(devices, agg)
	}

	// Sort by errors first, then by message count
	sort.Slice(devices, func(i, j int) bool {
		errI := devices[i].TotalPingFailures + devices[i].TotalPublishReadFail + devices[i].TotalOtherErrors
		errJ := devices[j].TotalPingFailures + devices[j].TotalPublishReadFail + devices[j].TotalOtherErrors
		if errI != errJ {
			return errI > errJ
		}
		return devices[i].TotalMessages > devices[j].TotalMessages
	})

	// Show top K devices
	limit := topK
	if limit > len(devices) {
		limit = len(devices)
	}

	fmt.Printf("\n%-35s %10s %8s %10s %10s %10s %10s\n",
		"Device", "Messages", "Avg/Int", "PingFail", "Pub/Read", "Other", "TotalErr")
	fmt.Println(strings.Repeat("─", 105))

	for i := 0; i < limit; i++ {
		agg := devices[i]
		totalErr := agg.TotalPingFailures + agg.TotalPublishReadFail + agg.TotalOtherErrors
		marker := "  "
		if totalErr > 0 {
			marker = "⚠️ "
		}
		fmt.Printf("%s%-33s %10d %8.1f %10d %10d %10d %10d\n",
			marker,
			truncateString(agg.Device, 33),
			agg.TotalMessages,
			agg.AvgMsgRate,
			agg.TotalPingFailures,
			agg.TotalPublishReadFail,
			agg.TotalOtherErrors,
			totalErr)
	}
	fmt.Println()
}

// printErrorTimeline prints a visual timeline of errors across all intervals
func printErrorTimeline(intervals []*IntervalStats) {
	if len(intervals) == 0 {
		return
	}

	// Calculate error counts for each interval
	data := make([]float64, len(intervals))
	maxErrors := 0

	for i, interval := range intervals {
		errorCount := 0
		for _, stats := range interval.Devices {
			errorCount += stats.PingFailures + stats.PublishReadFailures + stats.OtherErrors
		}
		data[i] = float64(errorCount)
		if errorCount > maxErrors {
			maxErrors = errorCount
		}
	}

	// Print timeline header
	fmt.Println("Error Timeline:")
	fmt.Println()

	// Only show graph if there are errors
	if maxErrors == 0 {
		fmt.Println("(No errors in any interval)")
		fmt.Println()
		return
	}

	// Configure graph options
	graphWidth := 100
	graph := asciigraph.Plot(data,
		asciigraph.Height(10),
		asciigraph.Width(graphWidth),
		asciigraph.Precision(0),
	)

	fmt.Println(graph)

	// Print time labels on x-axis
	printTimeLabels(intervals, graphWidth)
	fmt.Println()

	// Print additional statistics
	totalErrors := 0
	intervalsWithErrors := 0
	for _, val := range data {
		if val > 0 {
			intervalsWithErrors++
		}
		totalErrors += int(val)
	}

	fmt.Printf("Peak: %d errors | Total: %d errors across %d intervals\n",
		maxErrors, totalErrors, intervalsWithErrors)
	fmt.Printf("Time Range: %s to %s\n",
		intervals[0].Start.Format("2006-01-02 15:04"),
		intervals[len(intervals)-1].End.Format("15:04"))
	fmt.Println()
}

// printTimeLabels prints time labels along the x-axis of the graph
func printTimeLabels(intervals []*IntervalStats, graphWidth int) {
	if len(intervals) == 0 {
		return
	}

	// Calculate how many labels to show (aim for 5-8 labels total)
	numLabels := 6
	if len(intervals) < 20 {
		numLabels = 4
	} else if len(intervals) > 80 {
		numLabels = 8
	}

	// Y-axis takes about 5 characters, so offset the labels
	yAxisOffset := 5

	// Create a character array for the label line
	labelLine := make([]rune, yAxisOffset+graphWidth+10)
	for i := range labelLine {
		labelLine[i] = ' '
	}

	// Calculate positions for labels evenly across the graph
	for i := 0; i < numLabels; i++ {
		// Calculate which interval this label represents
		intervalIdx := (i * (len(intervals) - 1)) / (numLabels - 1)
		if intervalIdx >= len(intervals) {
			intervalIdx = len(intervals) - 1
		}

		// Calculate position in the graph (including y-axis offset)
		graphPos := yAxisOffset + (i*graphWidth)/(numLabels-1)

		// Format the time label
		timeLabel := intervals[intervalIdx].Start.Format("15:04")

		// Place the label, making sure it doesn't overflow
		for j, ch := range timeLabel {
			pos := graphPos + j
			if pos < len(labelLine) {
				labelLine[pos] = ch
			}
		}
	}

	fmt.Println(string(labelLine))
}

// printProblematicIntervals prints intervals with errors
func printProblematicIntervals(intervals []*IntervalStats) {
	// Find intervals with errors
	problematic := []*IntervalStats{}
	for _, interval := range intervals {
		hasErrors := false
		for _, stats := range interval.Devices {
			if stats.PingFailures > 0 || stats.PublishReadFailures > 0 || stats.OtherErrors > 0 {
				hasErrors = true
				break
			}
		}
		if hasErrors {
			problematic = append(problematic, interval)
		}
	}

	if len(problematic) == 0 {
		return
	}

	fmt.Println("───────────────────────────────────────────────────────────────────────────────────────────────────")
	fmt.Printf("⚠️  INTERVALS WITH ERRORS (%d out of %d intervals)\n", len(problematic), len(intervals))
	fmt.Println("───────────────────────────────────────────────────────────────────────────────────────────────────")
	fmt.Println()

	// Print timeline visualization
	printErrorTimeline(intervals)

	for _, interval := range problematic {
		// Collect all errors in this interval
		errorDevices := []*DeviceStats{}
		for _, stats := range interval.Devices {
			if stats.PingFailures > 0 || stats.PublishReadFailures > 0 || stats.OtherErrors > 0 {
				errorDevices = append(errorDevices, stats)
			}
		}

		// Sort by total errors
		sort.Slice(errorDevices, func(i, j int) bool {
			errI := errorDevices[i].PingFailures + errorDevices[i].PublishReadFailures + errorDevices[i].OtherErrors
			errJ := errorDevices[j].PingFailures + errorDevices[j].PublishReadFailures + errorDevices[j].OtherErrors
			return errI > errJ
		})

		fmt.Printf("\n⏰ %s to %s\n",
			interval.Start.Format("2006-01-02 15:04"),
			interval.End.Format("15:04"))

		for _, stats := range errorDevices {
			errors := []string{}
			if stats.PingFailures > 0 {
				errors = append(errors, fmt.Sprintf("PingFail:%d", stats.PingFailures))
			}
			if stats.PublishReadFailures > 0 {
				errors = append(errors, fmt.Sprintf("Pub/Read:%d", stats.PublishReadFailures))
			}
			if stats.OtherErrors > 0 {
				errors = append(errors, fmt.Sprintf("Other:%d", stats.OtherErrors))
			}
			fmt.Printf("   ├─ %-40s [%s]\n", truncateString(stats.Device, 40), strings.Join(errors, ", "))
		}
	}
	fmt.Println()
}

// printTopIntervalsActivity prints the most active intervals
func printTopIntervalsActivity(intervals []*IntervalStats, topK int) {
	// Calculate total activity per interval
	type IntervalActivity struct {
		Interval      *IntervalStats
		TotalMessages int
		TotalErrors   int
	}

	activities := make([]IntervalActivity, 0, len(intervals))
	for _, interval := range intervals {
		totalMsg := 0
		totalErr := 0
		for _, stats := range interval.Devices {
			totalMsg += stats.MessageCount
			totalErr += stats.PingFailures + stats.PublishReadFailures + stats.OtherErrors
		}
		if totalMsg > 0 { // Only include intervals with activity
			activities = append(activities, IntervalActivity{
				Interval:      interval,
				TotalMessages: totalMsg,
				TotalErrors:   totalErr,
			})
		}
	}

	// Sort by total messages
	sort.Slice(activities, func(i, j int) bool {
		return activities[i].TotalMessages > activities[j].TotalMessages
	})

	// Show top 5 busiest intervals
	limit := 5
	if limit > len(activities) {
		limit = len(activities)
	}

	if limit > 0 {
		fmt.Println("───────────────────────────────────────────────────────────────────────────────────────────────────")
		fmt.Printf("🔥 TOP %d BUSIEST INTERVALS\n", limit)
		fmt.Println("───────────────────────────────────────────────────────────────────────────────────────────────────")

		for i := 0; i < limit; i++ {
			act := activities[i]
			interval := act.Interval

			fmt.Printf("\n⏰ %s to %s - %d messages",
				interval.Start.Format("2006-01-02 15:04"),
				interval.End.Format("15:04"),
				act.TotalMessages)
			if act.TotalErrors > 0 {
				fmt.Printf(" [⚠️  %d errors]", act.TotalErrors)
			}
			fmt.Println()

			// Show top devices in this interval
			devices := make([]*DeviceStats, 0, len(interval.Devices))
			for _, stats := range interval.Devices {
				devices = append(devices, stats)
			}
			sort.Slice(devices, func(i, j int) bool {
				return devices[i].MessageCount > devices[j].MessageCount
			})

			// Show top 5 devices
			deviceLimit := 5
			if deviceLimit > len(devices) {
				deviceLimit = len(devices)
			}
			for j := 0; j < deviceLimit; j++ {
				stats := devices[j]
				totalErr := stats.PingFailures + stats.PublishReadFailures + stats.OtherErrors
				if totalErr > 0 {
					fmt.Printf("   ├─ %-35s: %4d msgs [⚠️  PF:%d PR:%d O:%d]\n",
						truncateString(stats.Device, 35),
						stats.MessageCount,
						stats.PingFailures,
						stats.PublishReadFailures,
						stats.OtherErrors)
				} else {
					fmt.Printf("   ├─ %-35s: %4d msgs\n",
						truncateString(stats.Device, 35),
						stats.MessageCount)
				}
			}
		}
		fmt.Println()
	}
}

// printFullReport prints a complete detailed table of all intervals and devices
func printFullReport(intervals []*IntervalStats, errorsOnly bool) {
	titleSuffix := "All Intervals × All Devices"
	if errorsOnly {
		titleSuffix = "Errors Only"
	}

	fmt.Println("═══════════════════════════════════════════════════════════════════════════════════════════════════")
	fmt.Printf("📋 FULL DETAILED REPORT (%s)\n", titleSuffix)
	fmt.Println("═══════════════════════════════════════════════════════════════════════════════════════════════════")
	fmt.Println()

	// Collect all interval-device data
	type IntervalDeviceRow struct {
		IntervalStart time.Time
		IntervalEnd   time.Time
		Device        string
		MessageCount  int
		MsgRatePerMin float64
		PingFail      int
		PubReadFail   int
		OtherErr      int
		TotalErr      int
	}

	var rows []IntervalDeviceRow

	for _, interval := range intervals {
		// Calculate interval duration in minutes
		duration := interval.End.Sub(interval.Start).Minutes()

		for _, stats := range interval.Devices {
			msgRatePerMin := 0.0
			if duration > 0 {
				msgRatePerMin = float64(stats.MessageCount) / duration
			}

			totalErr := stats.PingFailures + stats.PublishReadFailures + stats.OtherErrors

			// Filter by errorsOnly flag
			if errorsOnly && totalErr == 0 {
				continue
			}

			rows = append(rows, IntervalDeviceRow{
				IntervalStart: interval.Start,
				IntervalEnd:   interval.End,
				Device:        stats.Device,
				MessageCount:  stats.MessageCount,
				MsgRatePerMin: msgRatePerMin,
				PingFail:      stats.PingFailures,
				PubReadFail:   stats.PublishReadFailures,
				OtherErr:      stats.OtherErrors,
				TotalErr:      totalErr,
			})
		}
	}

	// Sort by interval start time, then by device name
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].IntervalStart.Equal(rows[j].IntervalStart) {
			return rows[i].IntervalStart.Before(rows[j].IntervalStart)
		}
		return rows[i].Device < rows[j].Device
	})

	if len(rows) == 0 {
		if errorsOnly {
			fmt.Println("No errors found in any interval.")
		} else {
			fmt.Println("No data to display.")
		}
		fmt.Println()
		return
	}

	// Print header
	fmt.Printf("%-19s %-19s %-35s %8s %10s %6s %6s %6s %6s\n",
		"Interval Start", "Interval End", "Device",
		"Messages", "Msg/Min", "PingF", "Pub/R", "Other", "TotErr")
	fmt.Println(strings.Repeat("─", 125))

	// Group rows by interval and calculate totals
	type IntervalGroup struct {
		Start         time.Time
		End           time.Time
		Rows          []IntervalDeviceRow
		TotalMessages int
		TotalPingFail int
		TotalPubRead  int
		TotalOther    int
		TotalErrors   int
	}

	var intervalGroups []*IntervalGroup
	var currentGroup *IntervalGroup

	for _, row := range rows {
		if currentGroup == nil || !row.IntervalStart.Equal(currentGroup.Start) {
			if currentGroup != nil {
				intervalGroups = append(intervalGroups, currentGroup)
			}
			currentGroup = &IntervalGroup{
				Start: row.IntervalStart,
				End:   row.IntervalEnd,
			}
		}
		currentGroup.Rows = append(currentGroup.Rows, row)
		currentGroup.TotalMessages += row.MessageCount
		currentGroup.TotalPingFail += row.PingFail
		currentGroup.TotalPubRead += row.PubReadFail
		currentGroup.TotalOther += row.OtherErr
		currentGroup.TotalErrors += row.TotalErr
	}
	if currentGroup != nil {
		intervalGroups = append(intervalGroups, currentGroup)
	}

	// Print grouped rows with totals
	for i, group := range intervalGroups {
		if i > 0 {
			fmt.Println() // Blank line between intervals
		}

		// Calculate average message rate per minute for the interval
		duration := group.End.Sub(group.Start).Minutes()
		avgMsgRate := 0.0
		if duration > 0 {
			avgMsgRate = float64(group.TotalMessages) / duration
		}

		// Print TOTAL line
		totalMarker := "═"
		if group.TotalErrors > 0 {
			totalMarker = "⚠"
		}
		fmt.Printf("%s%-18s %-19s %-35s %8d %10.2f %6d %6d %6d %6d\n",
			totalMarker,
			group.Start.Format("2006-01-02 15:04"),
			group.End.Format("15:04"),
			"*** TOTAL ***",
			group.TotalMessages,
			avgMsgRate,
			group.TotalPingFail,
			group.TotalPubRead,
			group.TotalOther,
			group.TotalErrors)

		// Print device rows
		for _, row := range group.Rows {
			marker := " "
			if row.TotalErr > 0 {
				marker = "⚠"
			}

			fmt.Printf("%s%-18s %-19s %-35s %8d %10.2f %6d %6d %6d %6d\n",
				marker,
				row.IntervalStart.Format("2006-01-02 15:04"),
				row.IntervalEnd.Format("15:04"),
				truncateString(row.Device, 35),
				row.MessageCount,
				row.MsgRatePerMin,
				row.PingFail,
				row.PubReadFail,
				row.OtherErr,
				row.TotalErr)
		}
	}

	fmt.Println()
	fmt.Println("Legend: PingF=Ping Failures, Pub/R=Publish/Read Failures, Other=Other Errors, TotErr=Total Errors")
	fmt.Println()
}

// generateLLMPrompt generates a prompt for LLM analysis
func generateLLMPrompt(intervals []*IntervalStats, topK int) {
	fmt.Println(strings.Repeat("=", 100))
	fmt.Println("LLM Analysis Prompt")
	fmt.Println(strings.Repeat("=", 100))
	fmt.Println()

	// Calculate overall statistics for summary
	totalMessages := 0
	totalPingFailures := 0
	totalPublishReadFailures := 0
	totalOtherErrors := 0
	deviceAggregates := make(map[string]*AggregatedDeviceStats)

	for _, interval := range intervals {
		for _, stats := range interval.Devices {
			totalMessages += stats.MessageCount
			totalPingFailures += stats.PingFailures
			totalPublishReadFailures += stats.PublishReadFailures
			totalOtherErrors += stats.OtherErrors

			// Aggregate by device
			if _, exists := deviceAggregates[stats.Device]; !exists {
				deviceAggregates[stats.Device] = &AggregatedDeviceStats{
					Device: stats.Device,
				}
			}
			agg := deviceAggregates[stats.Device]
			agg.TotalMessages += stats.MessageCount
			agg.TotalPingFailures += stats.PingFailures
			agg.TotalPublishReadFail += stats.PublishReadFailures
			agg.TotalOtherErrors += stats.OtherErrors
			agg.IntervalsActive++
		}
	}

	// Calculate average message rates
	for _, agg := range deviceAggregates {
		if agg.IntervalsActive > 0 {
			agg.AvgMsgRate = float64(agg.TotalMessages) / float64(agg.IntervalsActive)
		}
	}

	// Convert device aggregates to sorted slice
	devices := make([]*AggregatedDeviceStats, 0, len(deviceAggregates))
	for _, agg := range deviceAggregates {
		devices = append(devices, agg)
	}
	sort.Slice(devices, func(i, j int) bool {
		errI := devices[i].TotalPingFailures + devices[i].TotalPublishReadFail + devices[i].TotalOtherErrors
		errJ := devices[j].TotalPingFailures + devices[j].TotalPublishReadFail + devices[j].TotalOtherErrors
		if errI != errJ {
			return errI > errJ
		}
		return devices[i].TotalMessages > devices[j].TotalMessages
	})

	// Find problematic intervals
	problematic := []*IntervalStats{}
	for _, interval := range intervals {
		hasErrors := false
		for _, stats := range interval.Devices {
			if stats.PingFailures > 0 || stats.PublishReadFailures > 0 || stats.OtherErrors > 0 {
				hasErrors = true
				break
			}
		}
		if hasErrors {
			problematic = append(problematic, interval)
		}
	}

	// Prepare data in JSON format for LLM
	type DeviceIntervalData struct {
		Device              string  `json:"device"`
		Interval            string  `json:"interval"`
		IntervalStart       string  `json:"interval_start"`
		MessageCount        int     `json:"message_count"`
		MessageRatePerMin   float64 `json:"message_rate_per_min"`
		PingFailures        int     `json:"ping_failures"`
		PublishReadFailures int     `json:"publish_read_failures"`
		OtherErrors         int     `json:"other_errors"`
		TotalErrors         int     `json:"total_errors"`
	}

	var data []DeviceIntervalData
	for _, interval := range intervals {
		intervalStr := interval.Start.Format("15:04") + "-" + interval.End.Format("15:04")
		intervalStart := interval.Start.Format("2006-01-02 15:04:05")
		duration := interval.End.Sub(interval.Start).Minutes()

		for _, stats := range interval.Devices {
			totalErrors := stats.PingFailures + stats.PublishReadFailures + stats.OtherErrors
			msgRatePerMin := 0.0
			if duration > 0 {
				msgRatePerMin = float64(stats.MessageCount) / duration
			}

			data = append(data, DeviceIntervalData{
				Device:              stats.Device,
				Interval:            intervalStr,
				IntervalStart:       intervalStart,
				MessageCount:        stats.MessageCount,
				MessageRatePerMin:   msgRatePerMin,
				PingFailures:        stats.PingFailures,
				PublishReadFailures: stats.PublishReadFailures,
				OtherErrors:         stats.OtherErrors,
				TotalErrors:         totalErrors,
			})
		}
	}

	jsonData, _ := json.MarshalIndent(data, "", "  ")

	// Build the prompt with summary sections
	var prompt strings.Builder

	prompt.WriteString("Analyze the following Zigbee2MQTT network statistics and identify issues, patterns, and anomalies.\n\n")
	prompt.WriteString("# OVERALL SUMMARY\n\n")
	prompt.WriteString(fmt.Sprintf("Time Range: %s to %s\n",
		intervals[0].Start.Format("2006-01-02 15:04"),
		intervals[len(intervals)-1].End.Format("2006-01-02 15:04")))
	prompt.WriteString(fmt.Sprintf("Total Intervals: %d\n", len(intervals)))
	prompt.WriteString(fmt.Sprintf("Total Devices: %d\n", len(deviceAggregates)))
	prompt.WriteString(fmt.Sprintf("Total Messages: %d\n", totalMessages))
	prompt.WriteString(fmt.Sprintf("Total Errors: %d (Ping: %d, Pub/Read: %d, Other: %d)\n\n",
		totalPingFailures+totalPublishReadFailures+totalOtherErrors,
		totalPingFailures, totalPublishReadFailures, totalOtherErrors))

	// Top devices with errors
	prompt.WriteString("# TOP DEVICES BY ERROR COUNT\n\n")
	limit := 10
	if limit > len(devices) {
		limit = len(devices)
	}
	for i := 0; i < limit; i++ {
		agg := devices[i]
		totalErr := agg.TotalPingFailures + agg.TotalPublishReadFail + agg.TotalOtherErrors
		if totalErr > 0 {
			prompt.WriteString(fmt.Sprintf("%d. %s: %d errors (PingFail:%d, Pub/Read:%d, Other:%d) | %d messages, %.1f avg/interval\n",
				i+1, agg.Device, totalErr,
				agg.TotalPingFailures, agg.TotalPublishReadFail, agg.TotalOtherErrors,
				agg.TotalMessages, agg.AvgMsgRate))
		}
	}

	// Problematic intervals
	if len(problematic) > 0 {
		prompt.WriteString(fmt.Sprintf("\n# INTERVALS WITH ERRORS (%d out of %d intervals)\n\n", len(problematic), len(intervals)))
		for _, interval := range problematic {
			errorDevices := []*DeviceStats{}
			for _, stats := range interval.Devices {
				if stats.PingFailures > 0 || stats.PublishReadFailures > 0 || stats.OtherErrors > 0 {
					errorDevices = append(errorDevices, stats)
				}
			}
			sort.Slice(errorDevices, func(i, j int) bool {
				errI := errorDevices[i].PingFailures + errorDevices[i].PublishReadFailures + errorDevices[i].OtherErrors
				errJ := errorDevices[j].PingFailures + errorDevices[j].PublishReadFailures + errorDevices[j].OtherErrors
				return errI > errJ
			})

			prompt.WriteString(fmt.Sprintf("## %s to %s\n",
				interval.Start.Format("2006-01-02 15:04"),
				interval.End.Format("15:04")))
			for _, stats := range errorDevices {
				errors := []string{}
				if stats.PingFailures > 0 {
					errors = append(errors, fmt.Sprintf("PingFail:%d", stats.PingFailures))
				}
				if stats.PublishReadFailures > 0 {
					errors = append(errors, fmt.Sprintf("Pub/Read:%d", stats.PublishReadFailures))
				}
				if stats.OtherErrors > 0 {
					errors = append(errors, fmt.Sprintf("Other:%d", stats.OtherErrors))
				}
				prompt.WriteString(fmt.Sprintf("  - %s [%s]\n", stats.Device, strings.Join(errors, ", ")))
			}
			prompt.WriteString("\n")
		}
	}

	prompt.WriteString("\n# DETAILED DATA (JSON)\n\n")
	prompt.WriteString(string(jsonData))

	prompt.WriteString("\n\n# ANALYSIS INSTRUCTIONS\n\n")
	prompt.WriteString("Please analyze the above data and identify:\n\n")
	prompt.WriteString("1. Devices with unusual spikes in message rates across time intervals\n")
	prompt.WriteString("2. Devices experiencing persistent or increasing MAC_CHANNEL_ACCESS_FAILURE errors:\n")
	prompt.WriteString("   - ping_failures: Failed pings to devices (connectivity check failures)\n")
	prompt.WriteString("   - publish_read_failures: Failed publish or read operations (communication failures)\n")
	prompt.WriteString("3. Time intervals with overall high error rates that might indicate network-wide issues\n")
	prompt.WriteString("4. Devices with patterns suggesting poor signal quality, interference, or placement issues\n")
	prompt.WriteString("5. Correlations between high message rates and error rates\n")
	prompt.WriteString("6. Any other anomalies or concerning trends\n\n")
	prompt.WriteString("For each issue identified, provide:\n")
	prompt.WriteString("- The specific device(s) affected\n")
	prompt.WriteString("- Time intervals when the issue occurs\n")
	prompt.WriteString("- Severity assessment (critical/warning/info)\n")
	prompt.WriteString("- Potential root causes\n")
	prompt.WriteString("- Recommended actions to improve network stability\n\n")
	prompt.WriteString("Please provide a structured analysis with specific insights and actionable recommendations.\n")

	fmt.Println(prompt.String())
}

// truncateString truncates a string to the specified length
func truncateString(s string, length int) string {
	if len(s) <= length {
		return s
	}
	return s[:length-3] + "..."
}
