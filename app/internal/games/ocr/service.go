package ocr

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Result struct {
	Text string `json:"text"`
	Error string `json:"error,omitempty"`
}

type Service struct {
	runtimeDir string
	configPath string
	mu sync.Mutex
	command *exec.Cmd
	done chan error
	client *http.Client
	baseURL string
	token string
}

func NewService(runtimeDir string, configPaths ...string) (*Service, error) {
	if strings.TrimSpace(runtimeDir) == "" { return nil, errors.New("OCR runtime directory is required") }
	configPath := ""
	if len(configPaths) > 0 { configPath = strings.TrimSpace(configPaths[0]) }
	return &Service{runtimeDir:runtimeDir, configPath:configPath, client:&http.Client{Timeout:30*time.Second}}, nil
}

func (s *Service) Start(ctx context.Context) error {
	if s == nil { return errors.New("shared OCR service is unavailable") }
	if ctx == nil { return errors.New("OCR startup context is required") }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.command != nil && s.done != nil { return nil }
	if err := ctx.Err(); err != nil { return err }

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil { return fmt.Errorf("reserve OCR worker port: %w", err) }
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil { return fmt.Errorf("generate OCR worker token: %w", err) }
	token := hex.EncodeToString(secret)

	var command *exec.Cmd
	exePath := filepath.Join(s.runtimeDir, "dist", "lol_hex_display", "lol_hex_display.exe")
	if _, statErr := os.Stat(exePath); statErr != nil {
		exePath = filepath.Join(s.runtimeDir, "lol_hex_display.exe")
	}
	if _, statErr := os.Stat(exePath); statErr == nil {
		command = exec.Command(exePath, "--ocr-worker")
	} else {
		python := filepath.Join(s.runtimeDir, ".venv", "Scripts", "python.exe")
		if _, statErr := os.Stat(python); statErr != nil {
			python = strings.TrimSpace(os.Getenv("MY_LIVEHUB_PYTHON"))
			if python == "" { python = "python" }
			if runtime.GOOS != "windows" { python = "python3" }
			if resolved, lookErr := exec.LookPath(python); lookErr == nil {
				python = resolved
			} else if python == "pythonw" {
				if fallback, fallbackErr := exec.LookPath("python"); fallbackErr == nil {
					python = fallback
				} else {
					return fmt.Errorf("OCR worker Python runtime not found: %w", fallbackErr)
				}
			} else {
				return fmt.Errorf("OCR worker Python runtime not found: %w", lookErr)
			}
		}
		command = exec.Command(python, "launcher.py", "--ocr-worker")
	}
	if s.configPath != "" { command.Args = append(command.Args, "--config", s.configPath) }
	command.Dir = s.runtimeDir
	command.Env = append(os.Environ(),
		"MY_LIVEHUB_OCR_WORKER_HOST=127.0.0.1",
		fmt.Sprintf("MY_LIVEHUB_OCR_WORKER_PORT=%d", port),
		"MY_LIVEHUB_OCR_WORKER_TOKEN="+token,
		"PYTHONUNBUFFERED=1",
	)
	command.Stdout, command.Stderr = log.Writer(), log.Writer()
	if err := command.Start(); err != nil { return fmt.Errorf("start shared OCR worker: %w", err) }
	done := make(chan error, 1)
	go func(){ done <- command.Wait() }()
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(20*time.Second)
	for time.Now().Before(deadline) {
		select {
		case processErr := <-done:
			return fmt.Errorf("shared OCR worker exited during startup: %w", processErr)
		default:
		}
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/health", nil)
		if request != nil {
			request.Header.Set("Authorization", "Bearer "+token)
			response, requestErr := s.client.Do(request)
			if requestErr == nil {
				_ = response.Body.Close()
				if response.StatusCode == http.StatusOK {
					s.command, s.done, s.baseURL, s.token = command, done, baseURL, token
					return nil
				}
			}
		}
		if err := ctx.Err(); err != nil { _ = command.Process.Kill(); <-done; return err }
		time.Sleep(150*time.Millisecond)
	}
	_ = command.Process.Kill()
	<-done
	return errors.New("shared OCR worker did not become ready within 20 seconds")
}

func (s *Service) Stop(ctx context.Context) error {
	if s == nil { return nil }
	if ctx == nil { return errors.New("OCR shutdown context is required") }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.command == nil { return nil }
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/shutdown", nil)
	if request != nil { request.Header.Set("Authorization", "Bearer "+s.token); if response, err := s.client.Do(request); err == nil { _ = response.Body.Close() } }
	select {
	case err := <-s.done:
		s.command, s.done, s.baseURL, s.token = nil, nil, "", ""
		if err != nil { var exitErr *exec.ExitError; if !errors.As(err,&exitErr) || exitErr.ExitCode()!=0 { return fmt.Errorf("OCR worker exit: %w",err) } }
		return nil
	case <-ctx.Done():
		if s.command.Process != nil { _ = s.command.Process.Kill() }
		select { case <-s.done: case <-time.After(2*time.Second): }
		s.command, s.done, s.baseURL, s.token = nil, nil, "", ""
		return ctx.Err()
	}
}

func (s *Service) BridgeConfig() (string, string, error) {
	if s == nil { return "", "", errors.New("shared OCR service is unavailable") }
	s.mu.Lock(); defer s.mu.Unlock()
	if s.command == nil || s.baseURL == "" || s.token == "" { return "", "", errors.New("shared OCR worker is not running") }
	return s.baseURL, s.token, nil
}

func (s *Service) Recognize(ctx context.Context, imagePath string) (Result, error) {
	if s == nil || ctx == nil { return Result{}, errors.New("OCR request is unavailable") }
	s.mu.Lock(); baseURL, token := s.baseURL, s.token; s.mu.Unlock()
	if baseURL == "" || token == "" { return Result{}, errors.New("shared OCR worker is not running") }
	payload, err := json.Marshal(map[string]string{"image_path":imagePath}); if err != nil { return Result{}, err }
	request, err := http.NewRequestWithContext(ctx,http.MethodPost,baseURL+"/recognize",bytes.NewReader(payload)); if err != nil { return Result{}, err }
	request.Header.Set("Authorization","Bearer "+token); request.Header.Set("Content-Type","application/json")
	response, err := s.client.Do(request); if err != nil { return Result{}, fmt.Errorf("shared OCR request failed: %w",err) }
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body,2<<20)); if err != nil { return Result{},err }
	if response.StatusCode != http.StatusOK { return Result{},fmt.Errorf("shared OCR worker returned HTTP %d",response.StatusCode) }
	var result Result; if err:=json.Unmarshal(body,&result);err!=nil{return Result{},err};return result,nil
}
