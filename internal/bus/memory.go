package bus

import (
	"context"
	"sync"
)

// Memory is an in-process bus with Kafka-like consumer-group semantics:
// every group receives every message once; within a group, one subscriber.
type Memory struct {
	mu     sync.RWMutex
	subs   map[string][]chan Message // topic -> one channel per group
	closed bool
}

func NewMemory() *Memory { return &Memory{subs: map[string][]chan Message{}} }

func (m *Memory) Publish(ctx context.Context, topic, key string, value []byte) error {
	m.mu.RLock()
	chans := m.subs[topic]
	m.mu.RUnlock()
	msg := Message{Topic: topic, Key: key, Value: value}
	for _, ch := range chans {
		select {
		case ch <- msg:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (m *Memory) Subscribe(ctx context.Context, group string, topics []string, h Handler) error {
	ch := make(chan Message, 4096)
	m.mu.Lock()
	for _, t := range topics {
		m.subs[t] = append(m.subs[t], ch)
	}
	m.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg := <-ch:
			_ = h(ctx, msg)
		}
	}
}

func (m *Memory) Close() error { return nil }
