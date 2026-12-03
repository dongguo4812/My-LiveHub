package shared

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

type Service interface {
	Start(context.Context) error
	Stop(context.Context) error
}

type consumerAware interface{ SetConsumer(string) }

type serviceState struct {
	name       string
	service    Service
	running    bool
	startCount uint64
	stopCount  uint64
}

type Manager struct {
	mu        sync.Mutex
	services  []serviceState
	consumers map[string]struct{}
	closed    bool
}

func NewManager(services ...Service) (*Manager, error) {
	for i, service := range services {
		if service == nil {
			return nil, fmt.Errorf("shared service %d is nil", i)
		}
	}
	states := make([]serviceState, len(services))
	for i, service := range services {
		states[i] = serviceState{service: service}
	}
	return &Manager{services: states, consumers: make(map[string]struct{})}, nil
}

func (m *Manager) SetServiceNames(names ...string) error {
	if m == nil {
		return errors.New("shared service manager unavailable")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(names) != len(m.services) {
		return errors.New("shared service name count mismatch")
	}
	for i, name := range names {
		if name == "" {
			return fmt.Errorf("shared service %d name is empty", i)
		}
		m.services[i].name = name
	}
	return nil
}

// Acquire starts the first service (LCU) before starting the remaining shared
// workers concurrently. Hex and TFT cannot hold the shared runtime together.
func (m *Manager) Acquire(ctx context.Context, consumer string) error {
	if m == nil {
		return errors.New("shared service manager unavailable")
	}
	if ctx == nil || consumer == "" {
		return errors.New("shared service acquire requires context and consumer")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("shared service manager is closed")
	}
	if _, ok := m.consumers[consumer]; ok {
		return nil
	}
	for active := range m.consumers {
		return fmt.Errorf("游戏模块 %q 正在运行，请先停止该模块再启动 %q", active, consumer)
	}
	for _, state := range m.services {
		if aware, ok := state.service.(consumerAware); ok {
			aware.SetConsumer(consumer)
		}
	}
	if err := m.stopRunning(ctx); err != nil {
		return fmt.Errorf("上一个游戏模块的共享服务尚未完全停止: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	started := make([]int, 0, len(m.services))
	if len(m.services) > 0 && !m.services[0].running {
		state := &m.services[0]
		if err := state.service.Start(ctx); err != nil {
			return m.rollbackAcquire(ctx, []int{0}, started, fmt.Errorf("start shared service %q: %w", state.name, err))
		}
		state.running = true
		state.startCount++
		started = append(started, 0)
	}

	type startResult struct {
		index int
		err   error
	}
	pending := make([]int, 0, len(m.services))
	for i := 1; i < len(m.services); i++ {
		if !m.services[i].running {
			pending = append(pending, i)
		}
	}
	results := make(chan startResult, len(pending))
	var wait sync.WaitGroup
	for _, index := range pending {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			results <- startResult{index: i, err: m.services[i].service.Start(ctx)}
		}(index)
	}
	wait.Wait()
	close(results)

	failures := make([]int, 0)
	var startErr error
	for result := range results {
		state := &m.services[result.index]
		if result.err != nil {
			failures = append(failures, result.index)
			startErr = errors.Join(startErr, fmt.Errorf("start shared service %q: %w", state.name, result.err))
			continue
		}
		state.running = true
		state.startCount++
		started = append(started, result.index)
	}
	if len(failures) > 0 {
		sort.Sort(sort.Reverse(sort.IntSlice(failures)))
		return m.rollbackAcquire(ctx, failures, started, startErr)
	}
	m.consumers[consumer] = struct{}{}
	return nil
}

func (m *Manager) rollbackAcquire(ctx context.Context, failed, started []int, startErr error) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	var rollbackErr error
	for _, index := range failed {
		state := &m.services[index]
		if err := state.service.Stop(cleanupCtx); err != nil {
			state.running = true
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("cleanup failed shared service %q: %w", state.name, err))
		} else if state.running {
			state.running = false
			state.stopCount++
		}
	}
	for i := len(started) - 1; i >= 0; i-- {
		state := &m.services[started[i]]
		if err := state.service.Stop(cleanupCtx); err != nil {
			state.running = true
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("rollback shared service %q: %w", state.name, err))
		} else {
			state.running = false
			state.stopCount++
		}
	}
	return errors.Join(startErr, rollbackErr)
}

func (m *Manager) stopRunning(ctx context.Context) error {
	var stopErr error
	for i := len(m.services) - 1; i >= 0; i-- {
		state := &m.services[i]
		if !state.running {
			continue
		}
		if err := state.service.Stop(ctx); err != nil {
			stopErr = errors.Join(stopErr, fmt.Errorf("stop shared service %q: %w", state.name, err))
		} else {
			state.running = false
			state.stopCount++
		}
	}
	return stopErr
}

func (m *Manager) Release(ctx context.Context, consumer string) error {
	if m == nil {
		return nil
	}
	if ctx == nil || consumer == "" {
		return errors.New("shared service release requires context and consumer")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.consumers[consumer]; ok {
		delete(m.consumers, consumer)
	}
	if len(m.consumers) > 0 {
		return nil
	}
	return m.stopRunning(ctx)
}

func (m *Manager) Close(ctx context.Context) error {
	if m == nil {
		return nil
	}
	if ctx == nil {
		return errors.New("shared service shutdown context is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	err := m.stopRunning(ctx)
	if err == nil {
		clear(m.consumers)
	}
	return err
}

func (m *Manager) ConsumerCount() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.consumers)
}

func (m *Manager) IsRunning() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, state := range m.services {
		if !state.running {
			return false
		}
	}
	return len(m.services) > 0
}

type ServiceSnapshot struct {
	Name          string   `json:"name"`
	Running       bool     `json:"running"`
	StartCount    uint64   `json:"start_count"`
	StopCount     uint64   `json:"stop_count"`
	ConsumerCount int      `json:"consumer_count"`
	Consumers     []string `json:"consumers"`
}

func (m *Manager) Snapshot() []ServiceSnapshot {
	if m == nil {
		return []ServiceSnapshot{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	consumers := make([]string, 0, len(m.consumers))
	for consumer := range m.consumers {
		consumers = append(consumers, consumer)
	}
	sort.Strings(consumers)
	result := make([]ServiceSnapshot, 0, len(m.services))
	for _, state := range m.services {
		result = append(result, ServiceSnapshot{
			Name: state.name, Running: state.running, StartCount: state.startCount,
			StopCount: state.stopCount, ConsumerCount: len(consumers),
			Consumers: append([]string(nil), consumers...),
		})
	}
	return result
}
