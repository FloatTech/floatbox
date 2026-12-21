package web

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/fumiama/terasu/dns"
	xhttp2 "golang.org/x/net/http2"
)

// PixivImage 单张插画图片及其来源 URL。
type PixivImage struct {
	URL  string // URL 图片直链（i.pximg.net）
	Data []byte // Data 图片二进制内容
	Ext  string // Ext 扩展名，如 jpg / png
	Size int    // Size 字节数
	Err  error  // Err 该张图片下载失败时的错误（成功为 nil）
}

// PixivWork 尽力获取的 pixiv 作品信息。
type PixivWork struct {
	Title    string     // Title 标题
	Caption  string     // Caption 简介
	Image    PixivImage // Image 图片内容（含直链与二进制数据）
	Warnings []string   // Warnings 获取过程中的非致命警告
}

const (
	pixivUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	// pixivisionReferer 图片 CDN 要求的 Referer。
	pixivisionReferer = "https://www.pixivision.net/"
	// pixivFetchTimeout 单次请求超时。
	pixivFetchTimeout = 30 * time.Second
	// pixivMaxRetries 最大重试次数。
	pixivMaxRetries = 3
)

var (
	pixivImgazRe = regexp.MustCompile(`https://i\.pximg\.net/imgaz/[^\s"'\\)]+`)
	pixivOgTitle = regexp.MustCompile(`<meta property="og:title" content="([^"]*)"`)
	pixivOgDesc  = regexp.MustCompile(`<meta property="og:description" content="([^"]*)"`)
)

// pixivTransport 返回基于 terasu 的 HTTP/2 Transport。
func pixivTransport() *xhttp2.Transport {
	return &xhttp2.Transport{
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				host = addr
			}
			return dns.DialTLSContextWithConfig(ctx, network, net.JoinHostPort(host, "443"), &tls.Config{
				ServerName: host,
				NextProtos: []string{"h2"},
				MinVersion: tls.VersionTLS12,
			})
		},
	}
}

// pixivGet GET 一个 URL，返回状态码与 body，瞬时网络错误自动重试。
func pixivGet(client *http.Client, url, referer string) (int, []byte, error) {
	var lastErr error
	for attempt := range pixivMaxRetries {
		st, data, err := pixivGetOnce(client, url, referer)
		if err == nil {
			return st, data, nil
		}
		lastErr = err
		if !isTransientNetErr(err) {
			break
		}
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	return 0, nil, lastErr
}

// pixivGetOnce 执行单次 GET。
func pixivGetOnce(client *http.Client, url, referer string) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), pixivFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", pixivUA)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, data, nil
}

// isTransientNetErr 判断错误是否为可重试的网络瞬时错误。
func isTransientNetErr(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	for _, kw := range []string{
		"context deadline exceeded", "i/o timeout", "connection reset",
		"broken pipe", "no dns available", "EOF", "unexpected EOF",
		"connection refused", "TLS handshake timeout",
	} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// pixivClient 构造 http.Client。
func pixivClient() *http.Client {
	return &http.Client{Transport: pixivTransport()}
}

// RandomPixivWork 随机获取一张 pixiv 官方渠道的图片及作品信息。
func RandomPixivWork() (*PixivWork, error) {
	client := pixivClient()
	work := &PixivWork{}

	// 抓取 pixivision 页面，提取图片直链与 og 元数据。
	pageURLs := []string{
		"https://www.pixivision.net/ja/",
		"https://www.pixivision.net/en/",
	}
	var pageData []byte
	for _, u := range pageURLs {
		st, data, err := pixivGet(client, u, "")
		if err != nil {
			work.Warnings = append(work.Warnings, fmt.Sprintf("fetch %s: %v", u, err))
			continue
		}
		if st != http.StatusOK {
			work.Warnings = append(work.Warnings, fmt.Sprintf("fetch %s: status %d", u, st))
			continue
		}
		pageData = append(pageData, data...)
	}
	if len(pageData) == 0 {
		return nil, errors.New("pixiv: 无法访问 pixivision，获取不到图片链接")
	}

	page := string(pageData)
	if m := pixivOgTitle.FindStringSubmatch(page); m != nil {
		work.Title = unescapeHTML(m[1])
	}
	if m := pixivOgDesc.FindStringSubmatch(page); m != nil {
		work.Caption = unescapeHTML(m[1])
	}

	// 收集去重后的图片直链
	seen := map[string]bool{}
	var imgURLs []string
	for _, u := range pixivImgazRe.FindAllString(page, -1) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		imgURLs = append(imgURLs, u)
	}
	if len(imgURLs) == 0 {
		return nil, errors.New("pixiv: 页面中未发现图片链接")
	}

	// 随机挑选一张下载，失败则换下一张。
	rand.Shuffle(len(imgURLs), func(i, j int) { imgURLs[i], imgURLs[j] = imgURLs[j], imgURLs[i] })
	for _, u := range imgURLs {
		img, err := PixivFetchImage(u)
		if err != nil {
			work.Warnings = append(work.Warnings, fmt.Sprintf("download %s: %v", u, err))
			continue
		}
		work.Image = *img
		break
	}
	if work.Image.Data == nil {
		return nil, errors.New("pixiv: 所有候选图片均下载失败")
	}
	return work, nil
}

// PixivFetchImage 下载单个图片 URL。
func PixivFetchImage(url string) (*PixivImage, error) {
	client := pixivClient()
	img := PixivImage{URL: url, Ext: extOf(url)}
	st, data, err := pixivGet(client, url, pixivisionReferer)
	if err != nil {
		return nil, err
	}
	if st != http.StatusOK {
		return nil, fmt.Errorf("status %d", st)
	}
	if !isImageMagic(data) {
		return nil, errors.New("响应不是有效图片")
	}
	img.Data = data
	img.Size = len(data)
	return &img, nil
}

// isImageMagic 检查常见图片文件魔数（JPEG/PNG/GIF/WebP）。
func isImageMagic(b []byte) bool {
	if len(b) < 12 {
		return false
	}
	switch {
	case b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF: // JPEG
		return true
	case string(b[:8]) == "\x89PNG\r\n\x1a\n": // PNG
		return true
	case string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a": // GIF
		return true
	case string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP": // WebP
		return true
	}
	return false
}

// extOf 从 URL 推断扩展名。
func extOf(u string) string {
	if i := strings.LastIndexByte(u, '.'); i >= 0 && i > strings.LastIndexByte(u, '/') {
		return strings.ToLower(strings.TrimPrefix(u[i+1:], "."))
	}
	return ""
}

// unescapeHTML 反转义常见 HTML 实体（仅处理 og 元数据中常见的几种）。
func unescapeHTML(s string) string {
	r := strings.NewReplacer(
		"&amp;", "&", "&lt;", "<", "&gt;", ">", "&#39;", "'", "&quot;", `"`,
	)
	return r.Replace(s)
}
