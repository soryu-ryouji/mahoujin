package catalog

import (
	"context"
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

func (c *Catalog) cache(ctx context.Context, s source) (int64, error) {
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return 0, errors.New("无法打开资源根目录")
	}
	defer root.Close()
	if err := assetParents(root, s.Path, true); err != nil {
		return 0, errors.New("无法创建安全的资源目录")
	}
	info, err := c.verify(ctx, root, s.Path, s.SHA256)
	switch {
	case os.IsNotExist(err):
		info, err = c.materialize(ctx, root, s)
	case errors.Is(err, errDigestMismatch):
		return 0, errors.New("本地同名文件 SHA-256 不匹配，未覆盖，请核对或移走文件")
	case err != nil:
		return 0, errors.New("无法校验本地资源，请检查文件、权限或链接")
	}
	if err != nil {
		return 0, err
	}
	c.mu.Lock()
	if c.verified == nil {
		c.verified = make(map[string]os.FileInfo)
	}
	c.verified[s.Path] = info
	c.mu.Unlock()
	return info.Size(), nil
}

func (c *Catalog) materialize(ctx context.Context, root *os.Root, s source) (os.FileInfo, error) {
	// A later entry may already have been supplied manually. Only consider
	// files explicitly pinned to the same digest, never scan the whole tree.
	for _, other := range c.paths[s.SHA256] {
		if other == s.Path {
			continue
		}
		if info, err := c.verify(ctx, root, other, s.SHA256); err == nil {
			return info, publish(root, other, s.Path, info)
		}
	}
	part := s.Path + ".part"
	if err := c.download(ctx, root, s, part); err != nil {
		return nil, err
	}
	info, err := c.verify(ctx, root, part, s.SHA256)
	if errors.Is(err, errDigestMismatch) {
		_ = root.Remove(part)
		return nil, err
	}
	if err != nil {
		return nil, errors.New("无法校验缓存分片")
	}
	if err := publish(root, part, s.Path, info); err != nil {
		return nil, err
	}
	_ = root.Remove(part)
	return info, nil
}

func (c *Catalog) download(ctx context.Context, root *os.Root, s source, part string) error {
	var offset int64
	previous, err := root.Lstat(part)
	if err == nil {
		if !previous.Mode().IsRegular() || previous.Size() > maxFile {
			return errors.New("无效的缓存分片")
		}
		offset = previous.Size()
	} else if !os.IsNotExist(err) {
		return errors.New("无法访问缓存分片")
	}
	link, err := s.downloadURL()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return errors.New("构造下载请求失败")
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	if s.TokenEnv != "" {
		token := strings.TrimSpace(os.Getenv(s.TokenEnv))
		if token == "" {
			return errors.New("未配置上游 token 环境变量")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("上游连接失败或跳转不受信任")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		offset = 0
	case http.StatusPartialContent:
		var first, last, total int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &first, &last, &total); err != nil || first != offset || total <= first || last != total-1 || total > maxFile {
			return errors.New("无效的上游分片响应")
		}
	case http.StatusRequestedRangeNotSatisfiable:
		if offset == 0 {
			return errors.New("上游拒绝下载")
		}
		return nil // A complete part still has to pass verification.
	default:
		return fmt.Errorf("上游 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxFile-offset {
		return errors.New("文件超过 256 GiB")
	}
	// Don't truncate a file that appeared while waiting for the upstream.
	if err := assetParents(root, part, false); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_APPEND
	if offset == 0 {
		if previous != nil {
			current, err := root.Lstat(part)
			if err != nil || !sameFile(previous, current) || root.Remove(part) != nil {
				return errors.New("无法安全重建缓存分片")
			}
		}
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	out, err := root.OpenFile(part, flags, 0600)
	if err != nil {
		return errors.New("无法打开缓存分片")
	}
	if offset > 0 {
		if current, err := out.Stat(); err != nil || !sameFile(previous, current) {
			out.Close()
			return errors.New("续传分片已改变")
		}
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, maxFile-offset+1))
	closeErr := out.Close()
	if n > maxFile-offset {
		_ = root.Remove(part)
		return errors.New("文件超过 256 GiB")
	}
	if err != nil || closeErr != nil {
		return errors.New("下载中断，保留分片")
	}
	return nil
}
