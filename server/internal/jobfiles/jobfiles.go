// Package jobfiles 保存任务输入引用的文件（例如 3D 管线的参考图）。
//
// 文件放在 <dataDir>/job-files/<id>，旁边有一份 <id>.json 记录原始文件名、
// 媒体类型和字节数。文件在任务提交时就落盘，真正上传到 ComfyUI 是在调度到
// 某台节点之后，避免把图片塞进 SQLite 或让客户端直连生成节点。
package jobfiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrNotFound 表示引用的文件不存在或已被删除。
var ErrNotFound = errors.New("job file not found")

type File struct {
	ID        string `json:"id"`
	OwnerID   string `json:"ownerId,omitempty"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Size      int64  `json:"size"`
}

func directory(dataDir string) string {
	return filepath.Join(dataDir, "job-files")
}

func Path(dataDir, id string) string {
	return filepath.Join(directory(dataDir), id)
}

var mediaExtensions = map[string]string{
	"audio/mpeg":  ".mp3",
	"audio/mp3":   ".mp3",
	"audio/wav":   ".wav",
	"audio/x-wav": ".wav",
	"audio/flac":  ".flac",
	"audio/ogg":   ".ogg",
	"audio/opus":  ".opus",
	"audio/mp4":   ".m4a",
	"image/png":   ".png",
	"image/jpeg":  ".jpg",
	"image/webp":  ".webp",
	"image/gif":   ".gif",
}

// Extension 决定上传到 ComfyUI 时的扩展名：优先用原始文件名，其次按媒体类型。
func Extension(name, mediaType string) string {
	if extension := strings.ToLower(filepath.Ext(name)); extension != "" && len(extension) <= 8 {
		return extension
	}
	if extension, ok := mediaExtensions[strings.ToLower(mediaType)]; ok {
		return extension
	}
	return ".bin"
}

func metadataPath(dataDir, id string) string {
	return Path(dataDir, id) + ".json"
}

// ValidID 限制 ID 只能是生成的十六进制形态，避免路径穿越。
func ValidID(id string) bool {
	if len(id) < 6 || len(id) > 80 {
		return false
	}
	for _, character := range id {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '_' && character != '-' {
			return false
		}
	}
	return true
}

// Save 写入文件与元数据。name 只用于展示和上传时的文件名，不做路径拼接。
func Save(dataDir, id, name, mediaType string, data []byte) (File, error) {
	return SaveOwned(dataDir, id, name, mediaType, data, "")
}

func SaveOwned(dataDir, id, name, mediaType string, data []byte, ownerID string) (File, error) {
	if !ValidID(id) {
		return File{}, fmt.Errorf("非法的文件 ID: %s", id)
	}
	if err := os.MkdirAll(directory(dataDir), 0o750); err != nil {
		return File{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = id
	}
	file := File{ID: id, OwnerID: ownerID, Name: filepath.Base(name), MediaType: mediaType, Size: int64(len(data))}
	encoded, err := json.Marshal(file)
	if err != nil {
		return File{}, err
	}
	if err := writeFile(Path(dataDir, id), data); err != nil {
		return File{}, err
	}
	if err := writeFile(metadataPath(dataDir, id), encoded); err != nil {
		return File{}, err
	}
	return file, nil
}

func writeFile(path string, data []byte) error {
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o640); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func metadata(dataDir, id string) (File, error) {
	if !ValidID(id) {
		return File{}, ErrNotFound
	}
	encoded, err := os.ReadFile(metadataPath(dataDir, id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return File{}, ErrNotFound
		}
		return File{}, err
	}
	var file File
	if err := json.Unmarshal(encoded, &file); err != nil {
		return File{}, err
	}
	if file.ID != id {
		return File{}, ErrNotFound
	}
	return file, nil
}

// Accessible checks the sidecar without loading up to 16 MiB for each reference.
func Accessible(dataDir, id, ownerID string, allowLegacy bool) bool {
	file, err := metadata(dataDir, id)
	if err != nil || ownerID == "" || !(file.OwnerID == ownerID || (allowLegacy && file.OwnerID == "")) {
		return false
	}
	info, err := os.Stat(Path(dataDir, id))
	return err == nil && info.Mode().IsRegular()
}

// Open 读取元数据和内容。
func Open(dataDir, id string) (File, []byte, error) {
	file, err := metadata(dataDir, id)
	if err != nil {
		return File{}, nil, err
	}
	data, err := os.ReadFile(Path(dataDir, id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return File{}, nil, ErrNotFound
		}
		return File{}, nil, err
	}
	file.Size = int64(len(data))
	return file, data, nil
}

// Exists 判断文件是否可用，用于提交任务时的引用校验。
func Exists(dataDir, id string) bool {
	if !ValidID(id) {
		return false
	}
	if _, err := os.Stat(Path(dataDir, id)); err != nil {
		return false
	}
	if _, err := os.Stat(metadataPath(dataDir, id)); err != nil {
		return false
	}
	return true
}
