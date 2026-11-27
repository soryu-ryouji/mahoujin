//go:build !windows && !linux

package metrics

import "fmt"

func sampleSystem() (systemSample, error) {
	return systemSample{}, fmt.Errorf("当前平台暂不支持采集 CPU 与内存")
}
