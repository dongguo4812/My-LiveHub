package huya

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Huya's huyauserui.getUserProfile is a TUP3/TARS request. The request
// structure follows the public implementation in superxyline/focuslive.
const (
	huyaUserProfileEndpoint = "http://wup.huya.com"
	huyaUserProfileUA       = "webh5&0.1.0&websocket"
	huyaTARSHTTPUserAgent   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

func (m *AuthManager) fetchHuyaUserProfile(ctx context.Context, client *http.Client, uid, cookie string) (string, string, error) {
	if client == nil {
		client = m.client
	}
	luid := huyaLoginUID(cookie, uid)
	if luid <= 0 {
		return "", "", errors.New("虎牙 Cookie 中缺少有效的 udb_uid/yyuid")
	}
	guid := huyaCookieValue(cookie, "guid")
	requestBody := buildHuyaUserProfileRequest(luid, guid, cookie)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, huyaUserProfileEndpoint, bytes.NewReader(requestBody))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-wup")
	req.Header.Set("Origin", "https://www.huya.com")
	req.Header.Set("Referer", "https://www.huya.com/")
	req.Header.Set("User-Agent", huyaTARSHTTPUserAgent)
	req.Header.Set("Accept", "*/*")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("请求虎牙用户资料失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("虎牙用户资料接口返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, huyaRequestLimit))
	if err != nil {
		return "", "", err
	}
	name, avatar, err := decodeHuyaUserProfileResponse(raw)
	if err != nil {
		return "", "", err
	}
	if name == "" && avatar == "" {
		return "", "", errors.New("虎牙用户资料接口未返回昵称和头像")
	}
	return name, avatar, nil
}

func huyaLoginUID(cookie, fallback string) int64 {
	value := huyaCookieValue(cookie, "udb_uid")
	if value == "" {
		value = huyaCookieValue(cookie, "yyuid")
	}
	if value == "" {
		value = fallback
	}
	uid, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return uid
}

func huyaCookieValue(cookie, key string) string {
	for _, part := range strings.Split(cookie, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(name, key) {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// buildHuyaUserProfileRequest creates a TUP3 RequestPacket with the
// HuyaUserId and GetUserProfileReq structures used by the reference client.
func buildHuyaUserProfileRequest(luid int64, guid, cookie string) []byte {
	var request tarsWriter
	request.head(0, tarsStructBegin)
	request.head(0, tarsStructBegin) // tId: HuyaUserId
	request.int64(0, luid)
	request.string(1, guid)
	request.string(2, "") // sToken
	request.string(3, huyaUserProfileUA)
	request.string(4, strings.Join(strings.Fields(cookie), ""))
	request.int32(5, 0) // iTokenType
	request.string(6, "") // sDeviceInfo
	request.string(7, "") // sQIMEI
	request.head(0, tarsStructEnd)
	request.int64(1, luid)
	request.head(0, tarsStructEnd)

	var tupData tarsWriter
	tupData.stringBytesMap(0, map[string][]byte{"tReq": request.data})

	var packet tarsWriter
	packet.int32(1, 3) // PACKET_TYPE_TUP3
	packet.int32(2, 0) // TARS normal packet
	packet.int32(3, 0) // message type
	packet.int32(4, 1) // request id
	packet.string(5, "huyauserui")
	packet.string(6, "getUserProfile")
	packet.bytes(7, tupData.data)
	packet.int32(8, 5000)
	packet.stringStringMap(9, map[string]string{})
	packet.stringStringMap(10, map[string]string{})

	body := packet.data
	out := make([]byte, 4+len(body))
	binary.BigEndian.PutUint32(out[:4], uint32(len(out)))
	copy(out[4:], body)
	return out
}

func decodeHuyaUserProfileResponse(raw []byte) (string, string, error) {
	if len(raw) < 4 {
		return "", "", errors.New("虎牙 TARS 响应长度不足")
	}
	size := int(binary.BigEndian.Uint32(raw[:4]))
	if size != len(raw) {
		return "", "", fmt.Errorf("虎牙 TARS 响应长度不匹配：声明 %d，实际 %d", size, len(raw))
	}
	packet := tarsReader{data: raw[4:]}
	buffer, err := packet.readBytesTag(7)
	if err != nil {
		return "", "", fmt.Errorf("读取虎牙 TARS 响应数据失败：%w", err)
	}
	values, err := readTarsStringBytesMap(buffer, 0)
	if err != nil {
		return "", "", fmt.Errorf("解析虎牙 TUP3 响应映射失败：%w", err)
	}
	if codeData, ok := values[""]; ok {
		codeReader := tarsReader{data: codeData}
		if code := codeReader.readInt32Tag(0, 0); code != 0 {
			return "", "", fmt.Errorf("虎牙 getUserProfile 返回错误码：%d", code)
		}
	}
	response, ok := values["tRsp"]
	if !ok {
		return "", "", errors.New("虎牙 TARS 响应缺少 tRsp")
	}
	return decodeHuyaUserProfileStruct(response)
}

func readTarsStringBytesMap(raw []byte, tag byte) (map[string][]byte, error) {
	reader := tarsReader{data: raw}
	head, err := reader.find(tag)
	if err != nil {
		return nil, err
	}
	if head.typ != tarsMap {
		return nil, fmt.Errorf("TARS tag %d 不是 Map", tag)
	}
	count := reader.readInt32(0, -1)
	if count < 0 || count > 1000 {
		return nil, fmt.Errorf("TARS Map 长度异常：%d", count)
	}
	result := make(map[string][]byte, count)
	for i := int32(0); i < count; i++ {
		key := reader.readStringTag(0, "")
		value, err := reader.readBytesTag(1)
		if err != nil {
			return nil, err
		}
		result[key] = value
	}
	return result, nil
}

func decodeHuyaUserProfileStruct(raw []byte) (string, string, error) {
	reader := tarsReader{data: raw}
	if err := reader.structBegin(0); err != nil {
		return "", "", fmt.Errorf("虎牙 GetUserProfileRsp 结构异常：%w", err)
	}
	if err := reader.structBegin(0); err != nil {
		return "", "", fmt.Errorf("虎牙 HuyaUserProfile 结构异常：%w", err)
	}
	if err := reader.structBegin(0); err != nil {
		return "", "", fmt.Errorf("虎牙 HuyaUserBase 结构异常：%w", err)
	}
	_ = reader.readInt64Tag(0, 0) // lUid
	name := strings.TrimSpace(reader.readStringTag(1, ""))
	avatar := strings.TrimSpace(reader.readStringTag(2, ""))
	if avatar != "" {
		if strings.HasPrefix(avatar, "//") {
			avatar = "https:" + avatar
		}
		if strings.HasPrefix(strings.ToLower(avatar), "http://") {
			avatar = "https://" + avatar[len("http://"):]
		}
		parsed, err := url.Parse(avatar)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			avatar = ""
		}
	}
	return name, avatar, nil
}
