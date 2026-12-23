package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"

	shared "mahoujin/contracts/model"
	"mahoujin/server/internal/ids"
	"mahoujin/server/internal/jobfiles"
	"mahoujin/server/internal/model"
	"mahoujin/server/internal/store"
)

const maxJobFileBytes int64 = 16 << 20

var loadPlaceholder = regexp.MustCompile(shared.ComfyUIPlaceholder)

// User-controlled paths on a shared worker bypass the Server's file
// ownership checks. Require uploads for variable image and audio inputs,
// leaving assets fixed in the trusted workflow unchanged.
func validateLoaderInputs(p model.Pipeline, input map[string]any) error {
	if p.Provider != model.ProviderComfyUI {
		return nil
	}
	var config struct {
		Workflow map[string]struct {
			Class  string         `json:"class_type"`
			Inputs map[string]any `json:"inputs"`
		} `json:"workflow"`
	}
	if err := json.Unmarshal(p.Config, &config); err != nil {
		return invalid("无法读取管线文件输入")
	}
	for _, node := range config.Workflow {
		var field string
		switch node.Class {
		case "LoadImage", "LoadImageMask":
			field = "image"
		case "LoadAudio":
			field = "audio"
		default:
			continue
		}
		template, _ := node.Inputs[field].(string)
		match := loadPlaceholder.FindStringSubmatch(template)
		if match == nil {
			continue
		}
		value, _ := input[match[1]].(string)
		if match[0] != template || !(strings.HasPrefix(value, "file:") || strings.HasPrefix(value, "data:")) {
			return invalid("参数 %s 需要本账号上传的 file: 引用或内联 data: 文件", match[1])
		}
	}
	return nil
}

type jobFileResponse struct {
	jobfiles.File
	Reference string `json:"reference"`
}

func (a *API) dataDir() string {
	if a.scheduler != nil {
		return a.scheduler.DataDir()
	}
	return "./data"
}

// handleUploadFile 接收参考图等任务输入文件，返回 file:<id> 引用。
// 支持 multipart（字段 file）和原始请求体（文件名放 X-File-Name）。
func (a *API) handleUploadFile(writer http.ResponseWriter, request *http.Request) {
	var (
		name      string
		mediaType string
		data      []byte
		err       error
	)
	if strings.HasPrefix(request.Header.Get("Content-Type"), "multipart/form-data") {
		// multipart 由 handler 自己解析，需要先放宽整体上限
		request.Body = http.MaxBytesReader(writer, request.Body, maxJobFileBytes+1<<20)
		file, header, formErr := request.FormFile("file")
		if formErr != nil {
			writeError(writer, http.StatusBadRequest, "validation", "需要 multipart 字段 file: "+formErr.Error())
			return
		}
		defer file.Close()
		name = header.Filename
		mediaType = header.Header.Get("Content-Type")
		data, err = io.ReadAll(io.LimitReader(file, maxJobFileBytes+1))
	} else {
		name = request.Header.Get("X-File-Name")
		mediaType = request.Header.Get("Content-Type")
		data, err = io.ReadAll(io.LimitReader(request.Body, maxJobFileBytes+1))
	}
	if err != nil {
		a.handleError(writer, err)
		return
	}
	if len(data) == 0 {
		writeError(writer, http.StatusBadRequest, "validation", "文件内容为空")
		return
	}
	if int64(len(data)) > maxJobFileBytes {
		writeError(writer, http.StatusRequestEntityTooLarge, "file_too_large", "文件不能超过 16 MiB")
		return
	}
	if mediaType == "" || strings.HasPrefix(mediaType, "application/octet-stream") || strings.HasPrefix(mediaType, "binary/") {
		mediaType = http.DetectContentType(data)
	} else if parsed, _, parseErr := mime.ParseMediaType(mediaType); parseErr == nil {
		mediaType = parsed
	}
	file, err := jobfiles.SaveOwned(a.dataDir(), ids.New("file"), name, mediaType, data, currentUser(request.Context()).ID)
	if err != nil {
		a.handleError(writer, err)
		return
	}
	writeJSON(writer, http.StatusCreated, jobFileResponse{File: file, Reference: "file:" + file.ID})
}

// captureInputFiles 把任务 input 里的内联 data URL 落成文件，并校验 file:<id> 引用。
// 返回新的 input 对象；调用方负责重新编码。
func (a *API) captureInputFiles(value any, user store.User) (any, error) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			replaced, err := a.captureInputFiles(child, user)
			if err != nil {
				return nil, err
			}
			typed[key] = replaced
		}
		return typed, nil
	case []any:
		for index, child := range typed {
			replaced, err := a.captureInputFiles(child, user)
			if err != nil {
				return nil, err
			}
			typed[index] = replaced
		}
		return typed, nil
	case string:
		if strings.HasPrefix(typed, "data:") {
			mediaType, data, ok := decodeDataURL(typed)
			if !ok {
				return nil, fmt.Errorf("data URL 无效，需要 data:<mime>;base64,<内容>")
			}
			if len(data) == 0 {
				return nil, fmt.Errorf("data URL 内容为空")
			}
			if int64(len(data)) > maxJobFileBytes {
				return nil, fmt.Errorf("单个输入文件不能超过 16 MiB，请先压缩")
			}
			name := "reference" + jobfiles.Extension("", mediaType)
			file, err := jobfiles.SaveOwned(a.dataDir(), ids.New("file"), name, mediaType, data, user.ID)
			if err != nil {
				return nil, err
			}
			return "file:" + file.ID, nil
		}
		id, ok := strings.CutPrefix(typed, "file:")
		if !ok {
			return typed, nil
		}
		if !jobfiles.Accessible(a.dataDir(), id, user.ID, user.Role == "admin") {
			return nil, fmt.Errorf("引用的文件不存在: %s", typed)
		}
		return typed, nil
	}
	return value, nil
}

func decodeDataURL(value string) (string, []byte, bool) {
	rest, ok := strings.CutPrefix(value, "data:")
	if !ok {
		return "", nil, false
	}
	metadata, payload, found := strings.Cut(rest, ",")
	if !found || !strings.HasSuffix(metadata, ";base64") {
		return "", nil, false
	}
	mediaType := strings.TrimSuffix(metadata, ";base64")
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	payload = strings.NewReplacer("\n", "", "\r", "").Replace(payload)
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, false
	}
	return mediaType, data, true
}
