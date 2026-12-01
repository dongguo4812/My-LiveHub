package lcu

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// ExtractCredentials parses LeagueClientUx remoting arguments without exposing or persisting the token.
func ExtractCredentials(commandLine string) (Credentials, bool) { return extractCredentials(commandLine) }

// RiotClientCredentials are intentionally separate from League LCU credentials.
type RiotClientCredentials struct { Port int; Token string; Source string }

func extractRiotClientCredentials(commandLine string) (RiotClientCredentials, bool) {
	token := extractArgument(commandLine, "--riotclient-auth-token")
	portText := extractArgument(commandLine, "--riotclient-app-port")
	port, err := strconv.Atoi(portText)
	if token == "" || err != nil || port < 1 || port > 65535 { return RiotClientCredentials{}, false }
	return RiotClientCredentials{Port: port, Token: token}, true
}

func cleanClientLog(raw []byte) string {
	if len(raw) >= 2 {
		var order binary.ByteOrder = binary.LittleEndian
		start := 0
		if raw[0] == 0xFF && raw[1] == 0xFE {
			start = 2
		} else if raw[0] == 0xFE && raw[1] == 0xFF {
			order = binary.BigEndian
			start = 2
		} else {
			sample := raw
			if len(sample) > 256 { sample = sample[:256] }
			evenZeros, oddZeros := 0, 0
			for i, value := range sample {
				if value == 0 { if i%2 == 0 { evenZeros++ } else { oddZeros++ } }
			}
			if oddZeros > len(sample)/8 { order = binary.LittleEndian
			} else if evenZeros > len(sample)/8 { order = binary.BigEndian
			} else { return strings.ReplaceAll(string(raw), "\x00", "") }
		}
		raw = raw[start:]
		if len(raw)%2 != 0 { raw = raw[:len(raw)-1] }
		units := make([]uint16, len(raw)/2)
		for i := range units { units[i] = order.Uint16(raw[i*2:i*2+2]) }
		return string(utf16.Decode(units))
	}
	return strings.ReplaceAll(string(raw), "\x00", "")
}

type processInfo struct {
	Name        string `json:"Name"`
	ProcessID   int    `json:"ProcessId"`
	CommandLine string `json:"CommandLine"`
	StartTime   string `json:"StartTime"`
}

func discoverRiotClientCredentials(client *http.Client, configuredPath string) (RiotClientCredentials, string, bool) {
	installDirs := findInstallDirs(configuredPath)
	for _, credentials := range readClientLogRiotClientCredentials(installDirs) {
		if validateRiotClientCredentials(client, credentials) { return credentials, "client_log", true }
	}
	processContext, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if output, err := queryLeagueClientProcess(processContext); err == nil {
		if credentials, ok := parseProcessRiotClientCredentials(output); ok && validateRiotClientCredentials(client, credentials) {
			return credentials, "process_command_line", true
		}
	}
	return RiotClientCredentials{}, "", false
}

func validateRiotClientCredentials(client *http.Client, credentials RiotClientCredentials) bool {
	if credentials.Port < 1 || credentials.Port > 65535 || credentials.Token == "" { return false }
	result, err := lcuGetJSON(client, fmt.Sprintf("https://127.0.0.1:%d/riotclient/region-locale", credentials.Port), "riot", credentials.Token, 2*time.Second)
	if err != nil { return false }
	value, err := decodeJSON(result.Body)
	return err == nil && (stringField(value, "region") != "" || stringField(value, "locale") != "")
}

func discoverCredentials(client *http.Client, configuredPath string) (Credentials, string, bool, error) {
	installDirs := findInstallDirs(configuredPath)

	// 先识别当前 LeagueClientUx 实例。进程命令行凭据优先；
	// 如果参数缺失或验证失败，继续尝试客户端日志和 lockfile。
	processContext, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	processOutput, processErr := queryLeagueClientProcess(processContext)
	cancel()
	processFound := processErr == nil && hasProcessRecord(processOutput)
	if processErr != nil {
		return Credentials{}, "", false, fmt.Errorf("检查 LeagueClientUx 进程失败，无法确认当前客户端会话：%w", processErr)
	}
	if !processFound {
		return Credentials{}, "", false, errors.New("未检测到正在运行的 LeagueClientUx 进程；不会使用残留日志或 lockfile 冒充当前会话")
	}
	var processCredentialErr error
	var processCredentialPort int
	processPort, processPortFound := parseProcessPort(processOutput)
	// 命令行不可读时，按 ChampR 的凭据发现顺序回退到最新
	// LeagueClientUx 会话日志；日志凭据仍必须通过端口监听和 LCU API 验证。
	if processErr == nil {
		if credentials, ok := parseProcessCredentials(processOutput); ok {
			if err := validateCredentialsDetailed(client, credentials); err == nil {
				return credentials, "process_command_line", true, nil
			} else {
				processCredentialErr = err
				processCredentialPort = credentials.Port
			}
		}
	}

	// 当前 LeagueClientUx 明确公布了 --app-port 时，日志和 lockfile
	// 必须与该端口一致。旧会话端口即使仍有 Token，也不能覆盖当前会话。
	var candidates []Credentials
	if processPortFound {
		candidates = readClientLogCredentialsForPort(installDirs, processPort)
	} else {
		// 无法从进程命令行取得端口时，只读取最新日志文件；
		// 即使最新日志尚无凭据，也绝不退回旧会话日志。
		candidates = readLatestClientLogCredentials(installDirs)
	}
	candidateCount := 0
	var lastValidationErr error
	var lastPort int
	var lastSource string
	if processCredentialErr != nil {
		candidateCount++
		lastValidationErr = processCredentialErr
		lastPort = processCredentialPort
		lastSource = "LeagueClientUx 进程命令行"
	}
	for _, credentials := range candidates {
		candidateCount++
		lastPort = credentials.Port
		lastSource = "客户端日志"
		if err := validateCredentialsDetailed(client, credentials); err != nil {
			lastValidationErr = err
			continue
		}
		return credentials, "client_log", true, nil
	}
	// lockfile 只有在端口能与当前 LeagueClientUx 命令行对应时才可用；
	// 命令行端口不可读时，不用 lockfile 猜测当前会话。
	if credentials, ok := readLockfileCredentials(installDirs); ok && processPortFound && credentials.Port == processPort {
		candidateCount++
		lastPort = credentials.Port
		lastSource = "LeagueClient lockfile"
		if err := validateCredentialsDetailed(client, credentials); err == nil {
			return credentials, "lockfile", true, nil
		} else {
			lastValidationErr = err
		}
	}
	if processPortFound && candidateCount == 0 {
		return Credentials{}, "", true, fmt.Errorf("当前 LeagueClientUx 进程公布的 LCU 端口为 %d，但没有找到端口匹配的认证凭据；已跳过其他会话的旧日志和 lockfile", processPort)
	}
	if lastValidationErr != nil {
		return Credentials{}, "", true, fmt.Errorf("已从%s读取 League LCU 凭据（动态端口：%d），但验证失败：%w", lastSource, lastPort, lastValidationErr)
	}
	if processFound {
		if !processPortFound {
			return Credentials{}, "", true, errors.New("已确认 LeagueClientUx 正在运行，但无法读取进程命令行；最新会话日志中没有可用凭据，且已拒绝使用无法确认归属的 lockfile")
		}
		return Credentials{}, "", true, errors.New("已发现 LeagueClientUx 进程，但进程参数、当前会话日志和匹配端口的 lockfile 中均没有可通过实时接口验证的 LCU 凭据")
	}
	if candidateCount > 0 {
		return Credentials{}, "", true, errors.New("已读取 League LCU 凭据，但无法验证当前会话")
	}
	return Credentials{}, "", false, errors.New("未找到可用的国服 LCU 凭据；请先启动英雄联盟客户端并等待客户端完成初始化")
}

func validateCredentials(client *http.Client, credentials Credentials) bool {
	return validateCredentialsDetailed(client, credentials) == nil
}

// validateCredentialsDetailed deliberately reports only the discovery source,
// dynamic port and HTTP/JSON failure; the authentication token is never logged.
func validateCredentialsDetailed(client *http.Client, credentials Credentials) error {
	if credentials.Port < 1 || credentials.Port > 65535 {
		return errors.New("动态发现的 LCU 端口无效")
	}
	if credentials.Token == "" {
		return errors.New("动态发现的 LCU Token 为空")
	}
	// 先确认该端口确实有 TCP 服务监听，再进行 Basic Auth 和接口验证。
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(credentials.Port))
	connection, err := net.DialTimeout("tcp", address, 800*time.Millisecond)
	if err != nil {
		return fmt.Errorf("LCU 端口未监听或无法连接（%s）：%w", address, err)
	}
	_ = connection.Close()
	result, err := lcuGetJSON(
		client,
		fmt.Sprintf("https://127.0.0.1:%d/lol-summoner/v1/current-summoner", credentials.Port),
		"riot",
		credentials.Token,
		2*time.Second,
	)
	if err != nil {
		return err
	}
	value, err := decodeJSON(result.Body)
	if err != nil {
		return errors.New("LCU 接口返回的内容不是有效 JSON")
	}
	if stringField(value, "puuid") == "" {
		return errors.New("LCU 接口已响应，但当前召唤师数据中没有 puuid；客户端可能尚未完成登录或初始化")
	}
	return nil
}

func findInstallDirs(configuredPath string) []string {
	seen := make(map[string]struct{})
	var result []string

	add := func(path string) {
		path = strings.TrimSpace(strings.Trim(path, "\"'"))
		if path == "" {
			return
		}
		if strings.HasSuffix(strings.ToLower(path), ".exe") {
			path = filepath.Dir(path)
		}
		absolute, err := filepath.Abs(os.ExpandEnv(path))
		if err != nil {
			return
		}
		key := strings.ToLower(filepath.Clean(absolute))
		if _, exists := seen[key]; exists {
			return
		}
		info, err := os.Stat(absolute)
		if err != nil || !info.IsDir() {
			return
		}
		seen[key] = struct{}{}
		result = append(result, absolute)
	}

	add(configuredPath)

	if programData := os.Getenv("PROGRAMDATA"); programData != "" {
		file := filepath.Join(programData, "Riot Games", "RiotClientInstalls.json")
		if raw, err := os.ReadFile(file); err == nil {
			var value any
			if json.Unmarshal(raw, &value) == nil {
				collectInstallPaths(value, add)
			}
		}
	}

	for _, drive := range []string{"C:", "D:", "E:", "F:", "G:", "H:"} {
		for _, suffix := range []string{
			"Riot Games\\League of Legends",
			"Games\\League of Legends",
			"WeGameApps\\英雄联盟（含经典模式）",
			"WeGameApps\\英雄联盟",
			"wegameapps\\英雄联盟（含经典模式）",
			"wegameapps\\英雄联盟",
		} {
			add(filepath.Join(drive+string(filepath.Separator), suffix))
		}
	}
	sort.Strings(result)
	return result
}

func collectInstallPaths(value any, add func(string)) {
	switch typed := value.(type) {
	case string:
		lower := strings.ToLower(typed)
		if strings.Contains(lower, "leagueclient") || strings.Contains(typed, "英雄联盟") || strings.Contains(lower, "wegame") {
			add(typed)
		}
	case []any:
		for _, item := range typed {
			collectInstallPaths(item, add)
		}
	case map[string]any:
		for _, item := range typed {
			collectInstallPaths(item, add)
		}
	}
}

func readClientLogCredentials(installDirs []string) []Credentials {
	return readClientLogCredentialsForProcess(installDirs, time.Time{})
}

func readClientLogCredentialsForPort(installDirs []string, port int) []Credentials {
	if port < 1 || port > 65535 {
		return readClientLogCredentials(installDirs)
	}
	return readClientLogCredentialsForProcessAndPort(installDirs, time.Time{}, port)
}

func readClientLogCredentialsForProcess(installDirs []string, processStart time.Time) []Credentials {
	return readClientLogCredentialsForProcessAndPort(installDirs, processStart, 0)
}

func readClientLogCredentialsForProcessAndPort(installDirs []string, processStart time.Time, expectedPort int) []Credentials {
	return readClientLogCredentialsForProcessAndPortMode(installDirs, processStart, expectedPort, false)
}

func readLatestClientLogCredentials(installDirs []string) []Credentials {
	return readClientLogCredentialsForProcessAndPortMode(installDirs, time.Time{}, 0, true)
}

func readClientLogCredentialsForProcessAndPortMode(installDirs []string, processStart time.Time, expectedPort int, latestOnly bool) []Credentials {
	type logCandidate struct {
		path    string
		modTime time.Time
		matchesSession bool
	}
	var files []logCandidate

	for _, installDir := range installDirs {
		for _, relative := range []string{
			"LeagueClient",
			filepath.Join("LeagueClient", "Logs"),
			filepath.Join("LeagueClient", "Logs", "LeagueClient Logs"),
			"Riot Client",
			filepath.Join("Riot Client", "Logs"),
			"Logs",
			filepath.Join("Game", "Logs"),
			filepath.Join("Game", "Logs", "LeagueClient Logs"),
		} {
			directory := filepath.Join(installDir, relative)
			entries, err := os.ReadDir(directory)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".log") {
					continue
				}
				if !strings.Contains(strings.ToLower(entry.Name()), "leagueclientux") {
					continue
				}
				info, err := entry.Info()
				if err != nil || info.Size() == 0 {
					continue
				}
				// 日志时间用于优先排序，不作为硬性排除条件：国服客户端日志
				// 可能早于 LeagueClientUx 进程创建时间，或延迟写入启动参数。
				sessionTime := info.ModTime()
				if len(entry.Name()) >= 19 {
					if parsed, parseErr := time.ParseInLocation("2006-01-02T15-04-05", entry.Name()[:19], time.Local); parseErr == nil {
						sessionTime = parsed
					}
				}
				matchesSession := processStart.IsZero() || !sessionTime.Before(processStart.Add(-30*time.Second))
				files = append(files, logCandidate{
					path: filepath.Join(directory, entry.Name()),
					modTime: sessionTime,
					matchesSession: matchesSession,
				})
			}
		}
	}

	sort.Slice(files, func(i, j int) bool {
		if files[i].matchesSession != files[j].matchesSession {
			return files[i].matchesSession
		}
		return files[i].modTime.After(files[j].modTime)
	})
	if len(files) > 4 {
		files = files[:4]
	}

	var candidates []Credentials
	for _, file := range files {
		stream, err := os.Open(file.path)
		if err != nil {
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(stream, 8<<20))
		_ = stream.Close()
		if readErr != nil {
			continue
		}
		lines := strings.Split(cleanClientLog(raw), "\n")
		for i := len(lines)-1; i >= 0; i-- {
			line := lines[i]
			if !strings.Contains(line, "--remoting-auth-token=") { continue }
			if credentials, ok := extractCredentials(line); ok {
				if expectedPort > 0 && credentials.Port != expectedPort {
					continue
				}
				candidates = append(candidates, credentials)
				break
			}
		}
		if latestOnly {
			break
		}
	}
	return candidates
}

func readClientLogRiotClientCredentials(installDirs []string) []RiotClientCredentials {
	type logCandidate struct { path string; modTime time.Time }
	var files []logCandidate
	for _, installDir := range installDirs {
		for _, relative := range []string{"LeagueClient", filepath.Join("LeagueClient", "Logs"), filepath.Join("LeagueClient", "Logs", "LeagueClient Logs"), "Riot Client", filepath.Join("Riot Client", "Logs"), "Logs", filepath.Join("Game", "Logs"), filepath.Join("Game", "Logs", "LeagueClient Logs")} {
			directory := filepath.Join(installDir, relative)
			entries, err := os.ReadDir(directory)
			if err != nil { continue }
			for _, entry := range entries {
				if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".log") { continue }
				name := strings.ToLower(entry.Name())
				if !strings.Contains(name, "leagueclientux") && !strings.Contains(name, "riotclient") { continue }
				info, err := entry.Info()
				if err != nil || info.Size() == 0 { continue }
				files = append(files, logCandidate{path: filepath.Join(directory, entry.Name()), modTime: info.ModTime()})
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.After(files[j].modTime) })
	if len(files) > 4 { files = files[:4] }
	var candidates []RiotClientCredentials
	for _, file := range files {
		stream, err := os.Open(file.path)
		if err != nil { continue }
		raw, readErr := io.ReadAll(io.LimitReader(stream, 8<<20))
		_ = stream.Close()
		if readErr != nil { continue }
		lines := strings.Split(cleanClientLog(raw), "\n")
		for i := len(lines)-1; i >= 0; i-- {
			line := lines[i]
			if !strings.Contains(line, "--riotclient-auth-token=") { continue }
			if credentials, ok := extractRiotClientCredentials(line); ok { candidates = append(candidates, credentials); break }
		}
	}
	return candidates
}

func readLockfileCredentials(installDirs []string) (Credentials, bool) {
	for _, installDir := range installDirs {
		for _, directory := range []string{installDir, filepath.Join(installDir, "LeagueClient")} {
			for _, name := range []string{"lockfile", "lockfile_"} {
				raw, err := os.ReadFile(filepath.Join(directory, name))
				if err != nil {
					continue
				}
				parts := strings.Split(strings.TrimSpace(string(raw)), ":")
				if len(parts) < 5 || !strings.EqualFold(parts[0], "LeagueClient") {
					continue
				}
				port, err := strconv.Atoi(parts[2])
				if err != nil || port < 1 || port > 65535 || parts[3] == "" {
					continue
				}
				return Credentials{Port: port, Token: parts[3], Source: "lockfile"}, true
			}
		}
	}
	return Credentials{}, false
}

func hasProcessRecord(raw []byte) bool {
	return hasProcessNamed(raw, "LeagueClientUx.exe")
}

// hasTFTGameProcessRecord detects the Unreal TFT game process independently
// from LeagueClientUx. Its presence must never be treated as an LCU session.
func hasTFTGameProcessRecord(raw []byte) bool {
	return hasProcessNamed(raw, "TFTTencentClient-Win64-Shipping.exe")
}

func hasProcessNamed(raw []byte, name string) bool {
	var records []processInfo
	if err := json.Unmarshal(raw, &records); err != nil {
		var record processInfo
		if json.Unmarshal(raw, &record) != nil {
			return false
		}
		records = []processInfo{record}
	}
	for _, record := range records {
		if record.ProcessID > 0 && strings.EqualFold(record.Name, name) {
			return true
		}
	}
	return false
}

func parseLeagueClientStartTime(raw []byte) (time.Time, bool) {
	var records []processInfo
	if err := json.Unmarshal(raw, &records); err != nil {
		var record processInfo
		if json.Unmarshal(raw, &record) != nil { return time.Time{}, false }
		records = []processInfo{record}
	}
	for _, record := range records {
		if !strings.EqualFold(record.Name, "LeagueClientUx.exe") || record.StartTime == "" { continue }
		if value, err := time.Parse(time.RFC3339Nano, record.StartTime); err == nil { return value.Local(), true }
		if value, err := time.Parse("2006-01-02 15:04:05", record.StartTime); err == nil { return value, true }
	}
	return time.Time{}, false
}

func parseProcessPort(raw []byte) (int, bool) {
	var records []processInfo
	if err := json.Unmarshal(raw, &records); err != nil {
		var record processInfo
		if json.Unmarshal(raw, &record) != nil {
			return 0, false
		}
		records = []processInfo{record}
	}
	for _, record := range records {
		if !strings.EqualFold(record.Name, "LeagueClientUx.exe") {
			continue
		}
		port, err := strconv.Atoi(extractArgument(record.CommandLine, "--app-port"))
		if err == nil && port > 0 && port <= 65535 {
			return port, true
		}
	}
	return 0, false
}

func parseProcessCredentials(raw []byte) (Credentials, bool) {
	var records []processInfo
	if err := json.Unmarshal(raw, &records); err != nil {
		var record processInfo
		if json.Unmarshal(raw, &record) != nil {
			return Credentials{}, false
		}
		records = []processInfo{record}
	}
	for _, record := range records {
		if !strings.EqualFold(record.Name, "LeagueClientUx.exe") { continue }
		if credentials, ok := extractCredentials(record.CommandLine); ok {
			return credentials, true
		}
	}
	return Credentials{}, false
}

func extractCredentials(commandLine string) (Credentials, bool) {
	token := extractArgument(commandLine, "--remoting-auth-token")
	portText := extractArgument(commandLine, "--app-port")
	port, err := strconv.Atoi(portText)
	if token == "" || err != nil || port < 1 || port > 65535 {
		return Credentials{}, false
	}
	return Credentials{Port: port, Token: token}, true
}

func extractArgument(commandLine, name string) string {
	for _, part := range strings.Fields(commandLine) {
		part = strings.Trim(part, "\"' ")
		prefix := name + "="
		if strings.HasPrefix(part, prefix) {
			return strings.TrimPrefix(part, prefix)
		}
	}
	return ""
}

func parseProcessRiotClientCredentials(raw []byte) (RiotClientCredentials, bool) {
	var records []processInfo
	if err := json.Unmarshal(raw, &records); err != nil {
		var record processInfo
		if json.Unmarshal(raw, &record) != nil { return RiotClientCredentials{}, false }
		records = []processInfo{record}
	}
	for _, record := range records {
		if credentials, ok := extractRiotClientCredentials(record.CommandLine); ok { return credentials, true }
	}
	return RiotClientCredentials{}, false
}
