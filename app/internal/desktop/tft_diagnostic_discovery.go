package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type tftProcessInfo struct {
	ProcessID   int    `json:"ProcessId"`
	CommandLine string `json:"CommandLine"`
}

func discoverTFTLCUCredentials() (tftLCUCredentials, string, bool, error) {
	installDirs := findTFTInstallDirs()

	// 国服 ACE 通常会阻止 WMI 读取进程命令行；LeagueClientUx.log
	// 中的 Cef CommandLine 是优先凭据来源。每个候选都要通过 LCU HTTP 验证。
	for _, credentials := range readTFTClientLogCredentials(installDirs) {
		if validateTFTLCUCredentials(credentials) {
			return credentials, "client_log", true, nil
		}
	}
	if credentials, ok := readTFTLockfileCredentials(installDirs); ok {
		if validateTFTLCUCredentials(credentials) {
			return credentials, "lockfile", true, nil
		}
	}

	processContext, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	processOutput, processErr := queryTFTLeagueClientProcess(processContext)
	processFound := processErr == nil && hasTFTProcessRecord(processOutput)
	if processErr == nil {
		if credentials, ok := parseTFTProcessCredentials(processOutput); ok && validateTFTLCUCredentials(credentials) {
			return credentials, "process_command_line", true, nil
		}
	}
	if processFound {
		return tftLCUCredentials{}, "", true, errors.New("已发现 LeagueClientUx.exe，但无法读取或验证 LCU 凭据；国服客户端可能限制进程命令行访问，请确认客户端已登录")
	}
	return tftLCUCredentials{}, "", false, errors.New("未找到可用的国服 LCU 凭据；请先启动并登录英雄联盟客户端，停留在大厅后重试")
}

func validateTFTLCUCredentials(credentials tftLCUCredentials) bool {
	if credentials.Port < 1 || credentials.Port > 65535 || credentials.Token == "" {
		return false
	}
	client := newTFTLCUHTTPClient()
	defer client.CloseIdleConnections()

	result, err := tftGetJSON(
		client,
		fmt.Sprintf("https://127.0.0.1:%d/lol-summoner/v1/current-summoner", credentials.Port),
		"riot",
		credentials.Token,
		3*time.Second,
	)
	if err != nil {
		return false
	}
	value, err := decodeTFTJSON(result.Body)
	return err == nil && tftString(value, "puuid") != ""
}

func findTFTInstallDirs() []string {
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

	if programData := os.Getenv("PROGRAMDATA"); programData != "" {
		file := filepath.Join(programData, "Riot Games", "RiotClientInstalls.json")
		if raw, err := os.ReadFile(file); err == nil {
			var value any
			if json.Unmarshal(raw, &value) == nil {
				collectTFTInstallPaths(value, add)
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

func collectTFTInstallPaths(value any, add func(string)) {
	switch typed := value.(type) {
	case string:
		lower := strings.ToLower(typed)
		if strings.Contains(lower, "leagueclient") || strings.Contains(typed, "英雄联盟") || strings.Contains(lower, "wegame") {
			add(typed)
		}
	case []any:
		for _, item := range typed {
			collectTFTInstallPaths(item, add)
		}
	case map[string]any:
		for _, item := range typed {
			collectTFTInstallPaths(item, add)
		}
	}
}

func readTFTClientLogCredentials(installDirs []string) []tftLCUCredentials {
	type logCandidate struct {
		path    string
		modTime time.Time
	}
	var files []logCandidate

	for _, installDir := range installDirs {
		for _, relative := range []string{
			"LeagueClient",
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
				if relative == "LeagueClient" && !strings.Contains(strings.ToLower(entry.Name()), "leagueclientux") {
					continue
				}
				info, err := entry.Info()
				if err != nil || info.Size() == 0 {
					continue
				}
				files = append(files, logCandidate{
					path:    filepath.Join(directory, entry.Name()),
					modTime: info.ModTime(),
				})
			}
		}
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.After(files[j].modTime)
	})
	if len(files) > 6 {
		files = files[:6]
	}

	var candidates []tftLCUCredentials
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
		for _, line := range strings.Split(string(raw), "\n") {
			if !strings.Contains(line, "--remoting-auth-token=") {
				continue
			}
			if credentials, ok := extractTFTCredentials(line); ok {
				candidates = append(candidates, credentials)
				break
			}
		}
	}
	return candidates
}

func readTFTLockfileCredentials(installDirs []string) (tftLCUCredentials, bool) {
	for _, installDir := range installDirs {
		for _, name := range []string{"lockfile", "lockfile_"} {
			raw, err := os.ReadFile(filepath.Join(installDir, name))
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
			return tftLCUCredentials{Port: port, Token: parts[3], Source: "lockfile"}, true
		}
	}
	return tftLCUCredentials{}, false
}

func hasTFTProcessRecord(raw []byte) bool {
	var records []tftProcessInfo
	if err := json.Unmarshal(raw, &records); err == nil {
		for _, record := range records {
			if record.ProcessID > 0 {
				return true
			}
		}
		return false
	}
	var record tftProcessInfo
	return json.Unmarshal(raw, &record) == nil && record.ProcessID > 0
}

func parseTFTProcessCredentials(raw []byte) (tftLCUCredentials, bool) {
	var records []tftProcessInfo
	if err := json.Unmarshal(raw, &records); err != nil {
		var record tftProcessInfo
		if json.Unmarshal(raw, &record) != nil {
			return tftLCUCredentials{}, false
		}
		records = []tftProcessInfo{record}
	}
	for _, record := range records {
		if credentials, ok := extractTFTCredentials(record.CommandLine); ok {
			return credentials, true
		}
	}
	return tftLCUCredentials{}, false
}

func extractTFTCredentials(commandLine string) (tftLCUCredentials, bool) {
	token := extractTFTArgument(commandLine, "--remoting-auth-token")
	portText := extractTFTArgument(commandLine, "--app-port")
	port, err := strconv.Atoi(portText)
	if token == "" || err != nil || port < 1 || port > 65535 {
		return tftLCUCredentials{}, false
	}
	return tftLCUCredentials{Port: port, Token: token}, true
}

func extractTFTArgument(commandLine, name string) string {
	for _, part := range strings.Fields(commandLine) {
		part = strings.Trim(part, "\"' ")
		prefix := name + "="
		if strings.HasPrefix(part, prefix) {
			return strings.TrimPrefix(part, prefix)
		}
	}
	return ""
}
