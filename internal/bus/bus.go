// Package bus abstracts the event log. Production uses Kafka; the in-memory
// implementation lets the whole system run (and be tested) with zero infra.
package bus

import (
	"context"
	"encoding/json"
)

type Message struct {
	Topic string
	Key   string
	Value []byte
}

// Handler processes one message. Returning an error is logged; delivery is
// at-least-once, so handlers must be idempotent.
type Handler func(ctx context.Context, m Message) error

type Bus interface {
	Publish(ctx context.Context, topic, key string, value []byte) error
	// Subscribe consumes topics as part of a consumer group and blocks until ctx is done.
	Subscribe(ctx context.Context, group string, topics []string, h Handler) error
	Close() error
}

// PublishJSON marshals v and publishes it.
func PublishJSON(ctx context.Context, b Bus, topic, key string, v any) error {
	buf, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.Publish(ctx, topic, key, buf)
}
