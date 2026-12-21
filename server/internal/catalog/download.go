package catalog

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxFile int64 = 256 << 30

// PyPI is strictly a source of public, prebuilt wheels. Match the original
// filename (including interpreter/platform tags), not just the suffix.
func (s source) downloadURL() (string, error) {
	link, err := upstream(s.URL)
	if err != nil {
		return "", err
	}
	pypi := strings.HasPrefix(link, "https://files.pythonhosted.org/packages/")
	if strings.HasSuffix(s.Path, ".whl") {
		if !pypi || !strings.HasSuffix(link, "/"+filepath.Base(s.Path)) || s.TokenEnv != "" {
			return "", errors.New("wheel 必须使用同名的 PyPI HTTPS 文件链接，不接受凭据")
		}
	} else if pypi {
		return "", errors.New("PyPI 仅允许 wheel 文件")
	}
	return link, nil
}

// Accept file URLs, not a repository web page. Only an operator editing
// local TOML can add an upstream. A Client cannot supply a download URL.
func upstream(raw string) (string, error) {
	u, err := url.Parse(raw)
	bad := errors.New("需要 GitHub、Hugging Face 或 PyPI wheel 的 HTTPS 文件链接")
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() || u.Fragment != "" || u.RawPath != "" {
		return "", bad
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", bad
		}
	}
	switch u.Hostname() {
	case "github.com":
		switch {
		case len(parts) >= 5 && (parts[2] == "blob" || parts[2] == "raw"):
			u.Host = "raw.githubusercontent.com"
			u.Path = "/" + strings.Join(append(parts[:2], parts[3:]...), "/")
		case len(parts) >= 4 && parts[2] == "archive":
		case len(parts) >= 6 && parts[2] == "releases" && (parts[3] == "download" || parts[3] == "latest" && parts[4] == "download"):
		default:
			return "", bad
		}
	case "raw.githubusercontent.com":
		if len(parts) < 4 {
			return "", bad
		}
	case "files.pythonhosted.org":
		if len(parts) < 3 || parts[0] != "packages" || !strings.HasSuffix(u.Path, ".whl") || u.RawQuery != "" {
			return "", bad
		}
	case "huggingface.co":
		if len(parts) < 5 || parts[2] != "resolve" && parts[2] != "blob" {
			return "", bad
		}
		parts[2] = "resolve"
		u.Path = "/" + strings.Join(parts, "/")
	default:
		return "", bad
	}
	return u.String(), nil
}

func redirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	host := u.Hostname()
	allowed := host == "github.com" || host == "codeload.github.com" || strings.HasSuffix(host, ".githubusercontent.com") || host == "huggingface.co" || strings.HasSuffix(host, ".huggingface.co") || strings.HasSuffix(host, ".hf.co")
	if len(via) > 8 || via[0].URL.Hostname() == "files.pythonhosted.org" || !allowed || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return errors.New("不允许的上游跳转")
	}
	if host != via[0].URL.Hostname() {
		req.Header.Del("Authorization")
	}
	req.Header.Del("Referer")
	return nil
}

func downloadClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableCompression = true
	tr.ResponseHeaderTimeout = 45 * time.Second
	return &http.Client{Transport: tr, Timeout: 12 * time.Hour, CheckRedirect: redirect}
}

func check(ctx context.Context, p, digest string) (int64, bool, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return 0, false, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxFile {
		return 0, false, errors.New("缓存文件无效")
	}
	f, err := os.Open(p)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	h := sha256.New()
	for {
		if ctx.Err() != nil {
			return 0, false, ctx.Err()
		}
		_, err = io.CopyN(h, f, 4<<20)
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, false, err
		}
	}
	return fi.Size(), fi.Size() > 0 && fmt.Sprintf("%x", h.Sum(nil)) == digest, nil
}

func (c *Catalog) cache(ctx context.Context, s source) (int64, error) {
	final := filepath.Join(c.dir, s.SHA256)
	part := final + ".part"
	if n, ok, err := check(ctx, final, s.SHA256); err == nil {
		if ok {
			return n, nil
		}
		if err = os.Remove(final); err != nil {
			return 0, errors.New("无法清理损坏缓存")
		}
	} else if !os.IsNotExist(err) {
		return 0, errors.New("无法检查本机缓存")
	}
	var offset int64
	if fi, err := os.Lstat(part); err == nil {
		if !fi.Mode().IsRegular() || fi.Size() > maxFile {
			return 0, errors.New("无效的缓存分片")
		}
		offset = fi.Size()
	} else if !os.IsNotExist(err) {
		return 0, errors.New("无法访问缓存分片")
	}
	link, err := s.downloadURL()
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return 0, errors.New("构造下载请求失败")
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	if s.TokenEnv != "" {
		token := strings.TrimSpace(os.Getenv(s.TokenEnv))
		if token == "" {
			return 0, errors.New("未配置上游 token 环境变量")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, errors.New("上游连接失败或跳转不受信任")
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch resp.StatusCode {
	case http.StatusOK:
		offset = 0
		flags |= os.O_TRUNC
	case http.StatusPartialContent:
		var first, last, total int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &first, &last, &total); err != nil || first != offset || total <= first || last != total-1 || total > maxFile {
			return 0, errors.New("无效的上游分片响应")
		}
		flags |= os.O_APPEND
	case http.StatusRequestedRangeNotSatisfiable:
		if offset == 0 {
			return 0, errors.New("上游拒绝下载")
		}
	default:
		return 0, fmt.Errorf("上游 HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		if resp.ContentLength > maxFile-offset {
			return 0, errors.New("文件超过 256 GiB")
		}
		out, err := os.OpenFile(part, flags, 0600)
		if err != nil {
			return 0, errors.New("无法打开缓存分片")
		}
		n, err := io.Copy(out, io.LimitReader(resp.Body, maxFile-offset+1))
		closeErr := out.Close()
		if n > maxFile-offset {
			_ = os.Remove(part)
			return 0, errors.New("文件超过 256 GiB")
		}
		if err != nil || closeErr != nil {
			return 0, errors.New("下载中断，保留分片")
		}
	}
	n, ok, err := check(ctx, part, s.SHA256)
	if err != nil {
		return 0, errors.New("无法校验缓存分片")
	}
	if !ok {
		_ = os.Remove(part)
		return 0, errors.New("SHA-256 不匹配")
	}
	if err = os.Rename(part, final); err != nil {
		return 0, errors.New("缓存提交失败")
	}
	return n, nil
}
