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
	"strconv"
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
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return 0, errors.New("无法打开资源根目录")
	}
	defer root.Close()
	if err := assetParents(root, s.Path, true); err != nil {
		return 0, errors.New("无法创建安全的资源目录")
	}
	info, err := c.verify(ctx, root, s.Path, s.SHA256)
	if os.IsNotExist(err) {
		from, candidate, err := c.obtain(ctx, root, s)
		if err != nil {
			return 0, err
		}
		info = candidate
		if err = publish(root, from, s.Path, candidate); errors.Is(err, os.ErrExist) {
			// A manual import won the race. Treat it exactly like a startup import.
			info, err = c.verify(ctx, root, s.Path, s.SHA256)
		}
		if err != nil {
			return 0, localConflict(err)
		}
		if strings.HasSuffix(from, ".part") {
			_ = removePart(root, from, candidate)
		}
	} else if err != nil {
		return 0, localConflict(err)
	}
	return c.remember(root, s.Path, info), nil
}

func (c *Catalog) remember(root *os.Root, path string, info os.FileInfo) int64 {
	// Recover a crash between linking a verified file and removing its part.
	// A different (possibly resumable) sibling is not ours to delete here.
	if part, err := root.Lstat(path + ".part"); err == nil && sameFile(info, part) {
		_ = removePart(root, path+".part", info)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.verified == nil {
		c.verified = make(map[string]os.FileInfo)
	}
	c.verified[path] = info
	delete(c.mismatched, path)
	return info.Size()
}

func localConflict(err error) error {
	if errors.Is(err, errDigestMismatch) {
		return errors.New("本地同名文件 SHA-256 不匹配，未覆盖，请核对或移走文件")
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return errors.New("无法校验本地资源，请检查文件、权限或链接")
	}
	return err
}

// obtain returns a verified file to link, never the requested destination.
func (c *Catalog) obtain(ctx context.Context, root *os.Root, s source) (string, os.FileInfo, error) {
	// A later entry may already have been supplied manually. Only consider
	// files explicitly pinned to the same digest, never scan the whole tree.
	for _, other := range c.paths[s.SHA256] {
		if other == s.Path {
			continue
		}
		if info, err := c.verify(ctx, root, other, s.SHA256); err == nil {
			return other, info, nil
		}
	}
	part := c.partialPath(root, s)
	// A crash or a competing import may have left a complete part. It can
	// be published offline, even if the upstream no longer supports Range.
	previous, err := c.verify(ctx, root, part, s.SHA256)
	if err == nil {
		return part, previous, nil
	}
	if !os.IsNotExist(err) && !errors.Is(err, errDigestMismatch) {
		return "", nil, errors.New("无法校验缓存分片，请检查文件、权限或链接")
	}
	written, err := c.download(ctx, root, s, part, previous)
	if err != nil {
		return "", nil, err
	}
	// Always hash the complete on-disk download, including any resumed prefix.
	c.mu.Lock()
	delete(c.mismatched, part)
	c.mu.Unlock()
	info, err := c.verify(ctx, root, part, s.SHA256)
	if errors.Is(err, errDigestMismatch) {
		if err := removePart(root, part, written); err != nil {
			return "", nil, err
		}
		return "", nil, errDigestMismatch
	}
	if err != nil || !sameFile(written, info) {
		return "", nil, errors.New("缓存分片已改变或无法校验")
	}
	return part, info, nil
}

// If another pack was interrupted, resume its declared sibling part instead
// of starting a second download. Never search outside this digest's paths.
func (c *Catalog) partialPath(root *os.Root, s source) string {
	part := s.Path + ".part"
	paths := c.paths[s.SHA256]
	if len(paths) < 2 {
		return part
	}
	var largest int64
	for _, other := range paths {
		if assetParents(root, other, false) != nil {
			continue
		}
		name := other + ".part"
		if fi, err := root.Lstat(name); err == nil && fi.Mode().IsRegular() && fi.Size() <= maxFile && fi.Size() > largest {
			part, largest = name, fi.Size()
		}
	}
	return part
}

func (c *Catalog) download(ctx context.Context, root *os.Root, s source, part string, previous os.FileInfo) (os.FileInfo, error) {
	var offset int64
	if previous != nil {
		offset = previous.Size()
	}
	link, err := s.downloadURL()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, errors.New("构造下载请求失败")
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	if s.TokenEnv != "" {
		token := strings.TrimSpace(os.Getenv(s.TokenEnv))
		if token == "" {
			return nil, errors.New("未配置上游 token 环境变量")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, errors.New("上游连接失败或跳转不受信任")
	}
	defer resp.Body.Close()
	want := resp.ContentLength
	switch resp.StatusCode {
	case http.StatusOK:
		offset = 0
	case http.StatusPartialContent:
		raw := resp.Header.Get("Content-Range")
		_, size, _ := strings.Cut(raw, "/")
		total, err := strconv.ParseInt(size, 10, 64)
		if err != nil || total <= offset || total > maxFile || want > 0 && want != total-offset ||
			raw != fmt.Sprintf("bytes %d-%d/%d", offset, total-1, total) {
			return nil, errors.New("无效的上游分片响应")
		}
		want = total - offset
	case http.StatusRequestedRangeNotSatisfiable:
		// Drop only a confirmed stale prefix. An inconsistent 416 must not
		// destroy a resumable download. A valid complete part was reused above.
		size, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes */")
		total, err := strconv.ParseInt(size, 10, 64)
		if !ok || err != nil || total <= 0 || total > offset {
			return nil, errors.New("上游拒绝下载或续传，保留分片")
		}
		if err := removePart(root, part, previous); err != nil {
			return nil, err
		}
		return nil, errDigestMismatch
	default:
		return nil, fmt.Errorf("上游 HTTP %d", resp.StatusCode)
	}
	return writePart(root, part, previous, offset, want, resp.Body)
}

func writePart(root *os.Root, part string, previous os.FileInfo, offset, want int64, body io.Reader) (os.FileInfo, error) {
	if want > maxFile-offset {
		return nil, errors.New("文件超过 256 GiB")
	}
	// Don't truncate a file that appeared while waiting for the upstream.
	if err := assetParents(root, part, false); err != nil {
		return nil, err
	}
	flags := os.O_WRONLY | os.O_APPEND
	if offset == 0 {
		if previous != nil {
			if err := removePart(root, part, previous); err != nil {
				return nil, err
			}
		}
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	out, err := root.OpenFile(part, flags, 0600)
	if err != nil {
		return nil, errors.New("无法打开缓存分片")
	}
	if offset > 0 {
		current, err := out.Stat()
		atPath, pathErr := root.Lstat(part)
		if err != nil || pathErr != nil || !sameFile(previous, current) || !sameFile(current, atPath) || !singleLink(out, current) {
			out.Close()
			return nil, fmt.Errorf("续传分片 %s 已改变或存在硬链接，未写入，请核对或移走分片", part)
		}
	}
	limit := maxFile - offset
	if want > 0 {
		limit = want
	}
	n, err := io.Copy(out, io.LimitReader(body, limit+1))
	written, statErr := out.Stat()
	closeErr := out.Close()
	current, pathErr := root.Lstat(part)
	if statErr != nil || pathErr != nil || !os.SameFile(written, current) || current.Size() != offset+n {
		return nil, errors.New("下载期间缓存分片已改变")
	}
	if n > limit {
		if err := removePart(root, part, current); err != nil {
			return nil, err
		}
		return nil, errors.New("下载内容超过允许的大小")
	}
	if err != nil || closeErr != nil || n < want {
		return nil, errors.New("下载中断，保留分片")
	}
	return current, nil
}
