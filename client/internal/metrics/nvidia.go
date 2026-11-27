package metrics

import (
	"context"
	"encoding/csv"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"mahoujin/client/internal/heartbeat"
)

func CollectNVIDIA(ctx context.Context, executable string) ([]heartbeat.GPUMetrics, error) {
	command := exec.CommandContext(ctx, executable,
		"--query-gpu=index,name,utilization.gpu,memory.total,memory.used,memory.free,temperature.gpu",
		"--format=csv,noheader,nounits")
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("执行 nvidia-smi: %w", err)
	}
	metrics, err := ParseNvidiaSMI(string(output))
	if err != nil {
		return nil, fmt.Errorf("解析 nvidia-smi 输出: %w", err)
	}
	return metrics, nil
}

func ParseNvidiaSMI(output string) ([]heartbeat.GPUMetrics, error) {
	reader := csv.NewReader(strings.NewReader(output))
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}
	metrics := []heartbeat.GPUMetrics{}
	for _, record := range records {
		if len(record) == 0 || (len(record) == 1 && strings.TrimSpace(record[0]) == "") {
			continue
		}
		if len(record) != 7 {
			return nil, fmt.Errorf("预期 7 列，实际 %d 列", len(record))
		}
		index, err := strconv.Atoi(strings.TrimSpace(record[0]))
		if err != nil {
			return nil, fmt.Errorf("GPU index 无效: %w", err)
		}
		utilization, err := optionalMetric(record[2])
		if err != nil {
			return nil, fmt.Errorf("GPU utilization 无效: %w", err)
		}
		total, err := memoryBytes(record[3])
		if err != nil {
			return nil, err
		}
		used, err := memoryBytes(record[4])
		if err != nil {
			return nil, err
		}
		free, err := memoryBytes(record[5])
		if err != nil {
			return nil, err
		}
		temperature, err := optionalMetric(record[6])
		if err != nil {
			return nil, fmt.Errorf("GPU temperature 无效: %w", err)
		}
		metrics = append(metrics, heartbeat.GPUMetrics{
			Index: index, Name: strings.TrimSpace(record[1]), Utilization: utilization,
			MemoryTotal: total, MemoryUsed: used, MemoryFree: free, Temperature: temperature,
		})
	}
	if len(metrics) == 0 {
		return nil, fmt.Errorf("没有检测到 NVIDIA GPU")
	}
	return metrics, nil
}

func optionalMetric(value string) (*float64, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "N/A") || value == "-" {
		return nil, nil
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func memoryBytes(value string) (int64, error) {
	value = strings.TrimSpace(value)
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("显存 MiB 数值无效：%q", value)
	}
	return parsed * 1024 * 1024, nil
}
