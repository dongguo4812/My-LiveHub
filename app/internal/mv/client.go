package mv

import (
	"bytes"
	"context"
	"compress/zlib"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMusicAPIHost     = "https://music.163.com"
	defaultInterfaceAPIHost = "https://interface.music.163.com"
	apiResponseLimit        = 16 << 20
)

type APIError struct {
	Code    int
	Message string
}

func (e *APIError) Error() string {
	if e == nil {
		return "网易云 MV API 请求失败"
	}
	if e.Message == "" {
		return fmt.Sprintf("网易云 MV API 返回错误码 %d", e.Code)
	}
	return fmt.Sprintf("网易云 MV API 返回错误码 %d：%s", e.Code, e.Message)
}

// APIClient talks directly to NetEase's MV endpoints. It is intentionally
// independent from the music module's source runtime, queue and playback state.
type APIClient struct {
	httpClient     *http.Client
	musicHost      string
	interfaceHost  string
}

func NewAPIClient(client *http.Client) *APIClient {
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	return &APIClient{
		httpClient: client,
		musicHost: defaultMusicAPIHost,
		interfaceHost: defaultInterfaceAPIHost,
	}
}

func (c *APIClient) Search(ctx context.Context, keyword string, limit, offset int, cookie string) (map[string]any, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, errors.New("请输入 MV 名称或歌手")
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	if offset < 0 {
		return nil, errors.New("MV 搜索偏移量不能为负数")
	}
	return c.requestWeAPI(ctx, c.musicHost, "/weapi/search/get", map[string]string{
		"s": keyword, "type": "1004", "limit": strconv.Itoa(limit), "offset": strconv.Itoa(offset),
	}, cookie)
}

func (c *APIClient) ListAll(ctx context.Context, area, kind, order string, limit, offset int, cookie string) (map[string]any, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	if offset < 0 {
		return nil, errors.New("MV 列表偏移量不能为负数")
	}
	if strings.TrimSpace(area) == "" {
		area = "全部"
	}
	if strings.TrimSpace(kind) == "" {
		kind = "全部"
	}
	if strings.TrimSpace(order) == "" {
		order = "上升最快"
	}
	// Keep the original NetEase MV-all WeAPI contract: filters are encoded
	// together in the localized "tags" JSON field and order=true enables
	// server-side sorting. Separate area/type/order fields are not equivalent.
	tags, _ := json.Marshal(map[string]string{"地区": area, "类型": kind, "排序": order})
	return c.requestWeAPI(ctx, c.interfaceHost, "/weapi/mv/all", map[string]string{
		"tags": string(tags),
		"limit": strconv.Itoa(limit),
		"offset": strconv.Itoa(offset),
		"order": "true",
	}, cookie)
}

func (c *APIClient) Latest(ctx context.Context, area string, limit int, cookie string) (map[string]any, error) {
	if limit <= 0 || limit > 100 { limit = 30 }
	area = normalizeMVArea(area)
	return c.requestWeAPI(ctx, c.interfaceHost, "/weapi/mv/first", map[string]string{
		"area": area, "limit": strconv.Itoa(limit), "order": "true",
	}, cookie)
}

func (c *APIClient) Exclusive(ctx context.Context, limit, offset int, cookie string) (map[string]any, error) {
	if limit <= 0 || limit > 100 { limit = 30 }
	if offset < 0 { return nil, errors.New("MV 推荐偏移量不能为负数") }
	return c.requestWeAPI(ctx, c.interfaceHost, "/weapi/mv/exclusive/rcmd", map[string]string{
		"limit": strconv.Itoa(limit), "offset": strconv.Itoa(offset), "order": "true",
	}, cookie)
}

func (c *APIClient) Personalized(ctx context.Context, cookie string) (map[string]any, error) {
	return c.requestWeAPI(ctx, c.musicHost, "/weapi/personalized/mv", map[string]string{}, cookie)
}

func (c *APIClient) Top(ctx context.Context, area string, limit, offset int, cookie string) (map[string]any, error) {
	if limit <= 0 || limit > 100 { limit = 30 }
	area = normalizeMVArea(area)
	if offset < 0 { return nil, errors.New("MV 排行榜偏移量不能为负数") }
	return c.requestWeAPI(ctx, c.musicHost, "/weapi/mv/toplist", map[string]string{
		"area": area, "limit": strconv.Itoa(limit), "offset": strconv.Itoa(offset), "order": "true",
	}, cookie)
}

func normalizeMVArea(area string) string {
	area = strings.TrimSpace(area)
	if area == "全部" || area == "全部地区" {
		return ""
	}
	return area
}

func (c *APIClient) Detail(ctx context.Context, id, cookie string) (map[string]any, error) {
	id = strings.TrimSpace(id)
	if id == "" { return nil, errors.New("MV ID 不能为空") }
	return c.requestWeAPI(ctx, c.musicHost, "/weapi/v1/mv/detail", map[string]string{"id": id}, cookie)
}

func (c *APIClient) PlaybackURL(ctx context.Context, id string, quality int, cookie string) (map[string]any, error) {
	id = strings.TrimSpace(id)
	if id == "" { return nil, errors.New("MV ID 不能为空") }
	if quality != 0 && quality != 240 && quality != 480 && quality != 720 && quality != 1080 {
		return nil, errors.New("不支持的 MV 清晰度")
	}
	if quality == 0 { quality = 1080 }
	return c.requestWeAPI(ctx, c.musicHost, "/weapi/song/enhance/play/mv/url", map[string]string{
		"id": id, "r": strconv.Itoa(quality),
	}, cookie)
}

func (c *APIClient) Subscribe(ctx context.Context, id string, subscribe bool, cookie string) (map[string]any, error) {
	id = strings.TrimSpace(id)
	if id == "" { return nil, errors.New("MV ID 不能为空") }
	if strings.TrimSpace(cookie) == "" { return nil, errors.New("请先登录网易云音乐账号") }
	action := "unsub"
	if subscribe { action = "sub" }
	return c.requestWeAPI(ctx, c.musicHost, "/weapi/mv/"+action, map[string]string{
		"mvId": id, "mvIds": "["+id+"]",
	}, cookie)
}

func (c *APIClient) ListSubscribed(ctx context.Context, limit, offset int, cookie string) (map[string]any, error) {
	if strings.TrimSpace(cookie) == "" { return nil, errors.New("请先登录网易云音乐账号") }
	if limit <= 0 || limit > 100 { limit = 25 }
	if offset < 0 { return nil, errors.New("收藏列表偏移量不能为负数") }
	return c.requestWeAPI(ctx, c.musicHost, "/weapi/cloudvideo/allvideo/sublist", map[string]string{
		"limit": strconv.Itoa(limit), "offset": strconv.Itoa(offset), "total": "true",
	}, cookie)
}

func (c *APIClient) requestEAPI(ctx context.Context, host, apiPath string, payload map[string]any, cookie string) (map[string]any, error) {
	if c == nil || c.httpClient == nil {
		return nil, errors.New("网易云 MV API 客户端不可用")
	}
	if ctx == nil {
		return nil, errors.New("MV API 请求上下文不能为空")
	}
	encrypted, err := encryptEAPI(apiPath, payload)
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("params", encrypted)
	endpointPath := strings.Replace(apiPath, "/api/", "/eapi/", 1)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(host, "/")+endpointPath, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create NetEase MV EAPI request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/132.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if cookie != "" {
		if !strings.Contains(cookie, "os=") {
			cookie += "; os=pc"
		}
		req.Header.Set("Cookie", cookie)
	} else {
		req.Header.Set("Cookie", "os=pc")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request NetEase MV EAPI: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("NetEase MV EAPI returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, apiResponseLimit+1))
	if err != nil {
		return nil, fmt.Errorf("read NetEase MV EAPI response: %w", err)
	}
	if len(body) > apiResponseLimit {
		return nil, errors.New("NetEase MV EAPI response exceeded size limit")
	}
	body, err = decompressNetEaseResponse(body)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return nil, fmt.Errorf("decode NetEase MV EAPI response: %w", err)
	}
	if code := responseCode(result["code"]); code != 0 && code != 200 {
		message, _ := result["msg"].(string)
		if message == "" {
			message, _ = result["message"].(string)
		}
		if message == "" {
			message = string(body)
		}
		return nil, &APIError{Code: code, Message: safeAPIMessage(message)}
	}
	return result, nil
}

func (c *APIClient) requestWeAPI(ctx context.Context, host, path string, payload map[string]string, cookie string) (map[string]any, error) {
	if c == nil || c.httpClient == nil {
		return nil, errors.New("网易云 MV API 客户端不可用")
	}
	if ctx == nil { return nil, errors.New("MV API 请求上下文不能为空") }
	data := make(map[string]string, len(payload)+1)
	for key, value := range payload { data[key] = value }
	data["csrf_token"] = cookieValue(cookie, "__csrf")
	encrypted, err := encryptWeAPI(data)
	if err != nil { return nil, err }
	form := url.Values{}
	form.Set("params", encrypted.Params)
	form.Set("encSecKey", encrypted.EncSecKey)
	endpoint := strings.TrimRight(host, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(form.Encode()))
	if err != nil { return nil, fmt.Errorf("create NetEase MV API request: %w", err) }
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/132.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if cookie != "" {
		if !strings.Contains(cookie, "os=") { cookie += "; os=pc" }
		req.Header.Set("Cookie", cookie)
	} else {
		req.Header.Set("Cookie", "os=pc")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil { return nil, fmt.Errorf("request NetEase MV API: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("NetEase MV API returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, apiResponseLimit+1))
	if err != nil { return nil, fmt.Errorf("read NetEase MV API response: %w", err) }
	if len(body) > apiResponseLimit { return nil, errors.New("NetEase MV API response exceeded size limit") }
	body, err = decompressNetEaseResponse(body)
	if err != nil { return nil, err }
	var result map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil { return nil, fmt.Errorf("decode NetEase MV API response: %w", err) }
	if code := responseCode(result["code"]); code != 0 && code != 200 {
		message, _ := result["msg"].(string)
		if message == "" { message, _ = result["message"].(string) }
		if message == "" { message = string(body) }
		return nil, &APIError{Code: code, Message: safeAPIMessage(message)}
	}
	return result, nil
}

func cookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && key == name { return strings.TrimSpace(value) }
	}
	return ""
}

func responseCode(value any) int {
	switch code := value.(type) {
	case json.Number:
		n, _ := code.Int64()
		return int(n)
	case float64:
		return int(code)
	case int:
		return code
	default:
		return 0
	}
}

func safeAPIMessage(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 180 { return value[:180] }
	return value
}

func decompressNetEaseResponse(body []byte) ([]byte, error) {
	reader, err := zlib.NewReader(bytes.NewReader(body))
	if err != nil {
		return body, nil
	}
	defer reader.Close()
	decoded, err := io.ReadAll(io.LimitReader(reader, apiResponseLimit+1))
	if err != nil {
		return nil, fmt.Errorf("decompress NetEase API response: %w", err)
	}
	if len(decoded) > apiResponseLimit {
		return nil, errors.New("decompressed NetEase API response exceeded size limit")
	}
	return decoded, nil
}
