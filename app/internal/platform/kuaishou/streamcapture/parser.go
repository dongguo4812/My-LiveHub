package streamcapture

import (
	"net"
	"net/url"
	"regexp"
	"strings"
)

type StreamInfo struct {
	Server  string
	Key     string
	Process string
}

var authParameterPattern = regexp.MustCompile(`(?i)[?&](sign|sig|token|auth|auth_key|timestamp|expire|expires|secret|nonce|t|k)=`)

// ExtractRTMPURLs finds RTMP URLs in an arbitrary byte range. It deliberately
// stops at common string terminators used by process memory and JSON buffers.
func ExtractRTMPURLs(data []byte) []string {
	const prefix = "rtmp:"
	var urls []string
	for offset := 0; offset < len(data); {
		relative := indexFold(data[offset:], prefix)
		if relative < 0 {
			break
		}
		start := offset + relative
		var decoded strings.Builder
		for i := start; i < len(data); {
			b := data[i]
			if b == 0 || b == '"' || b == '\'' || b == ' ' || b == '\t' || b == '\r' || b == '\n' {
				break
			}
			if b == '\\' {
				// JSON may store URL separators as escaped slashes: rtmp:\/\/host.
				if i+1 < len(data) && data[i+1] == '/' {
					decoded.WriteByte('/')
					i += 2
					continue
				}
				break
			}
			decoded.WriteByte(b)
			i++
		}
		raw := decoded.String()
		if strings.HasPrefix(strings.ToLower(raw), "rtmp://") && len(raw) > len("rtmp://") {
			urls = append(urls, raw)
		}
		offset = start + len(prefix)
	}
	return urls
}

func indexFold(data []byte, needle string) int {
	if len(data) < len(needle) {
		return -1
	}
	for i := 0; i <= len(data)-len(needle); i++ {
		matched := true
		for j := 0; j < len(needle); j++ {
			a, b := data[i+j], needle[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

// ParseRTMPURL separates an RTMP URL into OBS server and stream key fields.
func ParseRTMPURL(raw string) (StreamInfo, bool) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, `\/`, "/"))
	parsed, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(parsed.Scheme, "rtmp") || parsed.Host == "" || parsed.User != nil {
		return StreamInfo{}, false
	}
	if !isPublicHost(parsed.Hostname()) {
		return StreamInfo{}, false
	}

	path := parsed.EscapedPath()
	if path == "" {
		return StreamInfo{}, false
	}
	lowerPath := strings.ToLower(path)
	marker := strings.Index(lowerPath, "/stream-")
	querySuffix := ""
	if parsed.RawQuery != "" {
		querySuffix = "?" + parsed.RawQuery
	}
	var key, serverPath string
	if marker >= 0 {
		key = strings.TrimPrefix(path[marker:], "/") + querySuffix
		serverPath = strings.TrimRight(path[:marker], "/")
	} else {
		segments := strings.Split(strings.Trim(path, "/"), "/")
		if len(segments) < 2 {
			return StreamInfo{}, false
		}
		key = segments[len(segments)-1] + querySuffix
		serverPath = "/" + strings.Join(segments[:len(segments)-1], "/")
	}
	if key == "" || strings.TrimPrefix(strings.ToLower(key), "stream-") == "" ||
		strings.ContainsAny(key, " \t\r\n") ||
		strings.Contains(strings.ToLower(key), ".m3u8") ||
		strings.Contains(strings.ToLower(key), ".flv") ||
		strings.Contains(strings.ToLower(key), "playlist") {
		return StreamInfo{}, false
	}
	server := "rtmp://" + parsed.Host + serverPath
	return StreamInfo{Server: server, Key: key}, true
}

func hasAuthParameters(key string) bool {
	return authParameterPattern.MatchString(key)
}

func isPublicHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" || strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsUnspecified() && !ip.IsLinkLocalUnicast() && !ip.IsMulticast()
	}
	return true
}
