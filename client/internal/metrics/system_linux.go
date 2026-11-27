//go:build linux

package metrics

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func sampleSystem() (systemSample, error) {
	cpuTotal, cpuIdle, err := readCPUStat()
	if err != nil {
		return systemSample{}, err
	}
	memoryTotal, memoryAvailable, err := readMemoryInfo()
	if err != nil {
		return systemSample{}, err
	}
	return systemSample{CPUTotal: cpuTotal, CPUIdle: cpuIdle, MemoryTotal: memoryTotal, MemoryAvailable: memoryAvailable}, nil
}

func readCPUStat() (uint64, uint64, error) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)[1:]
		// user nice system idle iowait irq softirq steal；guest 已计入 user，不再累加。
		if len(fields) > 8 {
			fields = fields[:8]
		}
		values := make([]uint64, 0, len(fields))
		for _, field := range fields {
			value, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return 0, 0, fmt.Errorf("解析 /proc/stat 失败: %w", err)
			}
			values = append(values, value)
		}
		if len(values) < 4 {
			return 0, 0, fmt.Errorf("/proc/stat 的 cpu 行字段不足")
		}
		var total uint64
		for _, value := range values {
			total += value
		}
		idle := values[3]
		if len(values) > 4 {
			idle += values[4]
		}
		return total, idle, nil
	}
	return 0, 0, fmt.Errorf("/proc/stat 中没有 cpu 行")
}

func readMemoryInfo() (int64, int64, error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	var total, available, free int64
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		value *= 1024
		switch fields[0] {
		case "MemTotal:":
			total = value
		case "MemAvailable:":
			available = value
		case "MemFree:":
			free = value
		}
	}
	if total == 0 {
		return 0, 0, fmt.Errorf("/proc/meminfo 中没有 MemTotal")
	}
	if available == 0 {
		available = free
	}
	return total, available, nil
}
