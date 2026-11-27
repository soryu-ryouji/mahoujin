package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strings"
	"time"

	"mahoujin/server/internal/workflow"
)

func main() {
	input := flag.String("input", "", "UI Format workflow JSON")
	output := flag.String("output", "", "写入 API Format workflow JSON；留空输出到 stdout")
	objectInfoPath := flag.String("object-info", "", "本地 object_info JSON")
	comfyURL := flag.String("comfy-url", "", "从 ComfyUI 拉取 object_info，例如 http://127.0.0.1:8188")
	expected := flag.String("expected", "", "用于逐字段对比的 API Format workflow JSON")
	flag.Parse()
	if strings.TrimSpace(*input) == "" {
		fmt.Fprintln(os.Stderr, "--input 必填")
		os.Exit(2)
	}

	data, err := os.ReadFile(*input)
	if err != nil {
		fatal(err)
	}
	info, err := loadObjectInfo(*objectInfoPath, *comfyURL)
	if err != nil {
		fatal(err)
	}
	result, err := workflow.ConvertUI(data, info)
	if err != nil {
		fatal(err)
	}
	encoded, err := json.MarshalIndent(result.Workflow, "", "  ")
	if err != nil {
		fatal(err)
	}
	encoded = append(encoded, '\n')
	if strings.TrimSpace(*output) != "" {
		if err := os.WriteFile(*output, encoded, 0o600); err != nil {
			fatal(err)
		}
	} else {
		_, _ = os.Stdout.Write(encoded)
	}
	for _, warning := range result.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", warning)
	}
	fmt.Fprintf(os.Stderr, "converted %d nodes, skipped %d frontend nodes\n", result.Converted, len(result.Skipped))

	if strings.TrimSpace(*expected) != "" {
		expectedData, err := os.ReadFile(*expected)
		if err != nil {
			fatal(err)
		}
		var expectedValue, actualValue any
		if err := json.Unmarshal(expectedData, &expectedValue); err != nil {
			fatal(fmt.Errorf("解析 expected: %w", err))
		}
		if err := json.Unmarshal(encoded, &actualValue); err != nil {
			fatal(err)
		}
		diffs := compareJSON("$", expectedValue, actualValue)
		if len(diffs) > 0 {
			for _, diff := range diffs {
				fmt.Fprintln(os.Stderr, diff)
			}
			fmt.Fprintf(os.Stderr, "mismatch: %d difference(s)\n", len(diffs))
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "match: converted workflow equals expected")
	}
}

func loadObjectInfo(path, comfyURL string) (map[string]workflow.ObjectInfo, error) {
	var data []byte
	var err error
	if strings.TrimSpace(path) != "" {
		data, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
	} else if strings.TrimSpace(comfyURL) != "" {
		url := strings.TrimRight(strings.TrimSpace(comfyURL), "/") + "/object_info"
		client := &http.Client{Timeout: 30 * time.Second}
		response, requestErr := client.Get(url)
		if requestErr != nil {
			return nil, requestErr
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, fmt.Errorf("GET %s: %s", url, response.Status)
		}
		data, err = io.ReadAll(io.LimitReader(response.Body, 64<<20))
		if err != nil {
			return nil, err
		}
	}
	if len(data) == 0 {
		return nil, nil
	}
	var info map[string]workflow.ObjectInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("解析 object_info: %w", err)
	}
	return info, nil
}

func compareJSON(path string, expected, actual any) []string {
	if reflect.DeepEqual(expected, actual) {
		return nil
	}
	expectedMap, expectedIsMap := expected.(map[string]any)
	actualMap, actualIsMap := actual.(map[string]any)
	if expectedIsMap || actualIsMap {
		if !expectedIsMap || !actualIsMap {
			return []string{fmt.Sprintf("%s: type mismatch expected=%s actual=%s", path, compact(expected), compact(actual))}
		}
		diffs := []string{}
		keys := make(map[string]bool, len(expectedMap)+len(actualMap))
		for key := range expectedMap {
			keys[key] = true
		}
		for key := range actualMap {
			keys[key] = true
		}
		sorted := make([]string, 0, len(keys))
		for key := range keys {
			sorted = append(sorted, key)
		}
		sort.Strings(sorted)
		for _, key := range sorted {
			expectedValue, hasExpected := expectedMap[key]
			actualValue, hasActual := actualMap[key]
			switch {
			case !hasExpected:
				diffs = append(diffs, fmt.Sprintf("%s.%s: unexpected %s", path, key, compact(actualValue)))
			case !hasActual:
				diffs = append(diffs, fmt.Sprintf("%s.%s: missing, expected %s", path, key, compact(expectedValue)))
			default:
				diffs = append(diffs, compareJSON(path+"."+key, expectedValue, actualValue)...)
			}
		}
		return diffs
	}
	expectedList, expectedIsList := expected.([]any)
	actualList, actualIsList := actual.([]any)
	if expectedIsList || actualIsList {
		if !expectedIsList || !actualIsList {
			return []string{fmt.Sprintf("%s: type mismatch expected=%s actual=%s", path, compact(expected), compact(actual))}
		}
		if len(expectedList) != len(actualList) {
			return []string{fmt.Sprintf("%s: length mismatch expected=%d actual=%d", path, len(expectedList), len(actualList))}
		}
		diffs := []string{}
		for index := range expectedList {
			diffs = append(diffs, compareJSON(fmt.Sprintf("%s[%d]", path, index), expectedList[index], actualList[index])...)
		}
		return diffs
	}
	return []string{fmt.Sprintf("%s: expected=%s actual=%s", path, compact(expected), compact(actual))}
}

func compact(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(data)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
