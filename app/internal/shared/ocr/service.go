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
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
		"strings"
	"sync"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

type Point struct { X float64 `json:"x"`; Y float64 `json:"y"` }
type TextLine struct {
	Text string `json:"text"`
	Confidence float64 `json:"confidence"`
	Box []Point `json:"box"`
}
type Result struct {
	Text string `json:"text"`
	Lines []TextLine `json:"lines,omitempty"`
	Error string `json:"error,omitempty"`
}
type Service struct {
	runtimeDir string
	pythonRuntimeDir string
	mu sync.Mutex
	command *exec.Cmd
	done chan error
	client *http.Client
	baseURL, token string
	logger logging.Logger
}

func NewService(runtimeDir, pythonRuntimeDir string) (*Service, error) {
	if strings.TrimSpace(runtimeDir) == "" {
		return nil, errors.New("OCR runtime directory is required")
	}
	if strings.TrimSpace(pythonRuntimeDir) == "" {
		return nil, errors.New("shared Python runtime directory is required")
	}
	return &Service{
		runtimeDir: runtimeDir,
		pythonRuntimeDir: pythonRuntimeDir,
		client: &http.Client{Timeout: 30 * time.Second},
		logger: logging.NewModuleLogger(nil, "ocr"),
	}, nil
}

func (s *Service) SetLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logging.WithModule(logger, "ocr")
}

func pythonRuntimeEnvironment(home string) []string {
	env := make([]string, 0, len(os.Environ())+3)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, "PYTHONHOME") || strings.EqualFold(name, "PYTHONPATH") || strings.EqualFold(name, "PYTHONUSERBASE") || strings.EqualFold(name, "PYTHONNOUSERSITE") || strings.EqualFold(name, "PYTHONDONTWRITEBYTECODE") || strings.EqualFold(name, "PYTHONUNBUFFERED") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "PYTHONHOME="+home, "PYTHONNOUSERSITE=1", "PYTHONDONTWRITEBYTECODE=1")
}

func (s *Service) workerCommand() (*exec.Cmd, error) {
	workerScript := filepath.Join(s.runtimeDir, "worker.py")
	if _, err := os.Stat(workerScript); err != nil {
		return nil, fmt.Errorf("shared OCR worker script is missing from %q: %w", s.runtimeDir, err)
	}
	python := filepath.Join(s.pythonRuntimeDir, "python.exe")
	if _, err := os.Stat(python); err != nil {
		return nil, fmt.Errorf("bundled shared Python interpreter is missing from %q: %w", s.pythonRuntimeDir, err)
	}
	return exec.Command(python, workerScript), nil
}
func(s *Service)Start(ctx context.Context)error{
	if s==nil{return errors.New("shared OCR service is unavailable")};if ctx==nil{return errors.New("OCR startup context is required")}
	s.mu.Lock()
	defer s.mu.Unlock()
	if exited, processErr := s.reapExitedLocked(); !exited && s.command != nil && s.done != nil {
		return nil
	} else if exited && processErr != nil {
		s.logger.Error("共享 Worker 意外退出，将在下次启动时重建", "error", processErr)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	worker,err:=s.workerCommand();if err!=nil{return err}
	listener,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{return fmt.Errorf("reserve OCR worker port: %w",err)}
	port:=listener.Addr().(*net.TCPAddr).Port;_ = listener.Close()
	secret:=make([]byte,32);if _,err:=rand.Read(secret);err!=nil{return fmt.Errorf("generate OCR worker token: %w",err)}
	token:=hex.EncodeToString(secret)
	worker.Dir=s.runtimeDir
	configureBackgroundProcess(worker)
	worker.Env=append(pythonRuntimeEnvironment(s.pythonRuntimeDir),"MY_LIVEHUB_OCR_WORKER_HOST=127.0.0.1",fmt.Sprintf("MY_LIVEHUB_OCR_WORKER_PORT=%d",port),"MY_LIVEHUB_OCR_WORKER_TOKEN="+token,fmt.Sprintf("MY_LIVEHUB_OCR_WORKER_PARENT_PID=%d",os.Getpid()),"PYTHONUNBUFFERED=1")
	worker.Stdout, worker.Stderr = logging.NewProcessOutputWriter(nil, "ocr", slog.LevelInfo), logging.NewProcessOutputWriter(nil, "ocr", slog.LevelInfo)
	if err:=worker.Start();err!=nil{return fmt.Errorf("start shared OCR worker: %w",err)}
	done:=make(chan error,1);go func(){done<-worker.Wait()}()
	baseURL:=fmt.Sprintf("http://127.0.0.1:%d",port);deadline:=time.Now().Add(25*time.Second)
	for time.Now().Before(deadline){
		select{case processErr:=<-done:return fmt.Errorf("shared OCR worker exited during startup: %w",processErr);default:}
		request,_:=http.NewRequestWithContext(ctx,http.MethodGet,baseURL+"/health",nil)
		if request!=nil{request.Header.Set("Authorization","Bearer "+token);response,requestErr:=s.client.Do(request);if requestErr==nil{_ = response.Body.Close();if response.StatusCode==http.StatusOK{s.command,s.done,s.baseURL,s.token=worker,done,baseURL,token;return nil}}}
		if err:=ctx.Err();err!=nil{_ = worker.Process.Kill();<-done;return err}
		time.Sleep(150*time.Millisecond)
	}
	_ = worker.Process.Kill();<-done
	return errors.New("shared OCR worker did not become ready within 25 seconds")
}
func(s *Service)Stop(ctx context.Context)error{
	if s==nil{return nil};if ctx==nil{return errors.New("OCR shutdown context is required")}
	s.mu.Lock();defer s.mu.Unlock();if s.command==nil{return nil}
	request,_:=http.NewRequestWithContext(ctx,http.MethodPost,s.baseURL+"/shutdown",nil)
	if request!=nil{request.Header.Set("Authorization","Bearer "+s.token);if response,err:=s.client.Do(request);err==nil{_ = response.Body.Close()}}
	select{case err:=<-s.done:s.command,s.done,s.baseURL,s.token=nil,nil,"","";if err!=nil{var exitErr *exec.ExitError;if !errors.As(err,&exitErr)||exitErr.ExitCode()!=0{return fmt.Errorf("OCR worker exit: %w",err)}};return nil
	case <-ctx.Done():
		if s.command.Process != nil {
			_ = s.command.Process.Kill()
		}
		select {
		case <-s.done:
			s.command, s.done, s.baseURL, s.token = nil, nil, "", ""
		case <-time.After(2 * time.Second):
			// Keep the process handle and done channel so a later Stop can
			// retry cleanup instead of losing ownership of a slow worker.
		}
		return ctx.Err()}
}
func (s *Service) reapExitedLocked() (bool, error) {
	if s == nil || s.command == nil || s.done == nil {
		return false, nil
	}
	select {
	case processErr := <-s.done:
		s.command, s.done, s.baseURL, s.token = nil, nil, "", ""
		return true, processErr
	default:
		return false, nil
	}
}

func(s *Service)BridgeConfig()(string,string,error){
	if s==nil{return "","",errors.New("shared OCR service is unavailable")}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.command==nil||s.done==nil||s.baseURL==""||s.token==""{return "","",errors.New("shared OCR worker is not running")}
	select {
	case processErr := <-s.done:
		s.done <- processErr
		if processErr != nil {
			return "", "", fmt.Errorf("shared OCR worker exited: %w", processErr)
		}
		return "", "", errors.New("shared OCR worker exited")
	default:
		return s.baseURL,s.token,nil
	}
}
func(s *Service)Recognize(ctx context.Context,imagePath string)(Result,error){
	if s == nil || ctx == nil {
		return Result{}, errors.New("OCR request is unavailable")
	}
	s.mu.Lock()
	exited, processErr := s.reapExitedLocked()
	baseURL, token := s.baseURL, s.token
	s.mu.Unlock()
	if exited {
		if processErr != nil {
			s.logger.Error("共享 Worker 意外退出，正在自动恢复", "error", processErr)
		}
		if err := s.Start(ctx); err != nil {
			return Result{}, fmt.Errorf("restart shared OCR worker: %w", err)
		}
		return s.Recognize(ctx, imagePath)
	}
	if baseURL == "" || token == "" {
		return Result{}, errors.New("shared OCR worker is not running")
	}
	payload,err:=json.Marshal(map[string]string{"image_path":imagePath});if err!=nil{return Result{},err}
	request,err:=http.NewRequestWithContext(ctx,http.MethodPost,baseURL+"/recognize",bytes.NewReader(payload));if err!=nil{return Result{},err}
	request.Header.Set("Authorization","Bearer "+token);request.Header.Set("Content-Type","application/json")
	response,err:=s.client.Do(request);if err!=nil{return Result{},fmt.Errorf("shared OCR request failed: %w",err)};defer response.Body.Close()
	body,err:=io.ReadAll(io.LimitReader(response.Body,2<<20));if err!=nil{return Result{},err}
	if response.StatusCode!=http.StatusOK{return Result{},fmt.Errorf("shared OCR worker returned HTTP %d: %s",response.StatusCode,strings.TrimSpace(string(body)))}
	var result Result;if err:=json.Unmarshal(body,&result);err!=nil{return Result{},err};return result,nil
}
