package shared

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

type Service interface { Start(context.Context) error; Stop(context.Context) error }
type consumerAware interface { SetConsumer(string) }
type serviceState struct { name string; service Service; running bool; startCount uint64; stopCount uint64 }
type Manager struct { mu sync.Mutex; services []serviceState; consumers map[string]struct{}; closed bool }
func NewManager(services ...Service)(*Manager,error){for i,s:=range services{if s==nil{return nil,fmt.Errorf("shared service %d is nil",i)}};states:=make([]serviceState,len(services));for i,s:=range services{states[i]=serviceState{service:s}};return &Manager{services:states,consumers:make(map[string]struct{})},nil}
func(m *Manager)SetServiceNames(names ...string)error{if m==nil{return errors.New("shared service manager unavailable")};m.mu.Lock();defer m.mu.Unlock();if len(names)!=len(m.services){return errors.New("shared service name count mismatch")};for i,n:=range names{if n==""{return fmt.Errorf("shared service %d name is empty",i)};m.services[i].name=n};return nil}

// Acquire grants exclusive ownership of the application-scoped game services.
// Hex and TFT cannot hold the LCU/OCR runtime at the same time.
func(m *Manager)Acquire(ctx context.Context,consumer string)error{
	if m==nil{return errors.New("shared service manager unavailable")}
	if ctx==nil||consumer==""{return errors.New("shared service acquire requires context and consumer")}
	m.mu.Lock();defer m.mu.Unlock()
	if m.closed{return errors.New("shared service manager is closed")}
	if _,ok:=m.consumers[consumer];ok{return nil}
	for active:=range m.consumers{return fmt.Errorf("游戏模块 %q 正在运行，请先停止该模块再启动 %q",active,consumer)}
	for _,state:=range m.services{if aware,ok:=state.service.(consumerAware);ok{aware.SetConsumer(consumer)}}
	// A previous Stop may have failed after its consumer released the lease.
	// Never hand possibly-dead shared services to the next module.
	if err:=m.stopRunning(ctx);err!=nil{return fmt.Errorf("上一个游戏模块的共享服务尚未完全停止: %w",err)}
	if err:=ctx.Err();err!=nil{return err}
	started:=[]int{}
	for i:=range m.services{
		state:=&m.services[i];if state.running{continue}
		if err := state.service.Start(ctx); err != nil {
			startErr := fmt.Errorf("start shared service %q: %w", state.name, err)
			var rollbackErr error
			cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
			defer cleanupCancel()
			if stopErr := state.service.Stop(cleanupCtx); stopErr != nil {
				// Start may have created a process before reporting failure.
				// Retain ownership so the next Acquire/Close retries cleanup.
				state.running = true
				rollbackErr = errors.Join(rollbackErr, fmt.Errorf("cleanup failed shared service %q: %w", state.name, stopErr))
			}
			for j := len(started) - 1; j >= 0; j-- {
				prev := &m.services[started[j]]
				if stopErr := prev.service.Stop(cleanupCtx); stopErr != nil {
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("rollback shared service %q: %w", prev.name, stopErr))
				} else {
					prev.running = false
					prev.stopCount++
				}
			}
			return errors.Join(startErr, rollbackErr)
		}
		state.running=true;state.startCount++;started=append(started,i)
	}
	m.consumers[consumer]=struct{}{}
	return nil
}
func(m *Manager)stopRunning(ctx context.Context)error{var stopErr error;for i:=len(m.services)-1;i>=0;i--{state:=&m.services[i];if !state.running{continue};if err:=state.service.Stop(ctx);err!=nil{stopErr=errors.Join(stopErr,fmt.Errorf("stop shared service %q: %w",state.name,err))}else{state.running=false;state.stopCount++}};return stopErr}
func(m *Manager)Release(ctx context.Context,consumer string)error{if m==nil{return nil};if ctx==nil||consumer==""{return errors.New("shared service release requires context and consumer")};m.mu.Lock();defer m.mu.Unlock();if _,ok:=m.consumers[consumer];ok{delete(m.consumers,consumer)};if len(m.consumers)>0{return nil};return m.stopRunning(ctx)}
func(m *Manager)Close(ctx context.Context)error{if m==nil{return nil};if ctx==nil{return errors.New("shared service shutdown context is required")};m.mu.Lock();defer m.mu.Unlock();m.closed=true;err:=m.stopRunning(ctx);if err==nil{clear(m.consumers)};return err}
func(m *Manager)ConsumerCount()int{if m==nil{return 0};m.mu.Lock();defer m.mu.Unlock();return len(m.consumers)}
func(m *Manager)IsRunning()bool{if m==nil{return false};m.mu.Lock();defer m.mu.Unlock();for _,s:=range m.services{if !s.running{return false}};return len(m.services)>0}

type ServiceSnapshot struct {
	Name string `json:"name"`
	Running bool `json:"running"`
	StartCount uint64 `json:"start_count"`
	StopCount uint64 `json:"stop_count"`
	ConsumerCount int `json:"consumer_count"`
	Consumers []string `json:"consumers"`
}
func (m *Manager) Snapshot() []ServiceSnapshot {
	if m == nil { return []ServiceSnapshot{} }
	m.mu.Lock(); defer m.mu.Unlock()
	consumers := make([]string, 0, len(m.consumers)); for consumer := range m.consumers { consumers = append(consumers, consumer) }; sort.Strings(consumers)
	result := make([]ServiceSnapshot, 0, len(m.services))
	for _, state := range m.services { result = append(result, ServiceSnapshot{Name:state.name,Running:state.running,StartCount:state.startCount,StopCount:state.stopCount,ConsumerCount:len(consumers),Consumers:append([]string(nil),consumers...)}) }
	return result
}
