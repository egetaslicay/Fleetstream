package bus

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/segmentio/kafka-go"
)

// Kafka is the production bus backed by a Kafka cluster.
type Kafka struct {
	brokers []string
	writer  *kafka.Writer
}

func NewKafka(brokers []string) *Kafka {
	return &Kafka{
		brokers: brokers,
		writer: &kafka.Writer{
			Addr:         kafka.TCP(brokers...),
			Balancer:     &kafka.Hash{}, // same key -> same partition -> ordered per entity
			RequiredAcks: kafka.RequireAll,
			BatchTimeout: 10 * time.Millisecond,
			Compression:  kafka.Lz4,
			Async:        false,
		},
	}
}

// EnsureTopics creates topics idempotently via the cluster controller.
func (k *Kafka) EnsureTopics(ctx context.Context, topics []string, partitions, replication int) error {
	var conn *kafka.Conn
	var err error
	for i := 0; i < 30; i++ { // broker may still be booting under docker-compose
		conn, err = kafka.DialContext(ctx, "tcp", k.brokers[0])
		if err == nil {
			break
		}
		slog.Info("waiting for kafka", "broker", k.brokers[0], "err", err)
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err != nil {
		return fmt.Errorf("dial kafka: %w", err)
	}
	defer conn.Close()
	ctrl, err := conn.Controller()
	if err != nil {
		return err
	}
	cc, err := kafka.DialContext(ctx, "tcp", net.JoinHostPort(ctrl.Host, strconv.Itoa(ctrl.Port)))
	if err != nil {
		return err
	}
	defer cc.Close()
	cfgs := make([]kafka.TopicConfig, 0, len(topics))
	for _, t := range topics {
		cfgs = append(cfgs, kafka.TopicConfig{Topic: t, NumPartitions: partitions, ReplicationFactor: replication})
	}
	if err := cc.CreateTopics(cfgs...); err != nil && !errors.Is(err, kafka.TopicAlreadyExists) {
		return err
	}
	return nil
}

func (k *Kafka) Publish(ctx context.Context, topic, key string, value []byte) error {
	return k.writer.WriteMessages(ctx, kafka.Message{Topic: topic, Key: []byte(key), Value: value})
}

// Subscribe joins a consumer group. Offsets are committed only after the
// handler returns, giving at-least-once delivery.
func (k *Kafka) Subscribe(ctx context.Context, group string, topics []string, h Handler) error {
	r := kafka.NewReader(kafka.ReaderConfig{
		Brokers:        k.brokers,
		GroupID:        group,
		GroupTopics:    topics,
		MinBytes:       1,
		MaxBytes:       10e6,
		MaxWait:        100 * time.Millisecond,
		StartOffset:    kafka.LastOffset,
		CommitInterval: 0, // synchronous commits
	})
	defer r.Close()
	for {
		m, err := r.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if err := h(ctx, Message{Topic: m.Topic, Key: string(m.Key), Value: m.Value}); err != nil {
			slog.Warn("handler error", "group", group, "topic", m.Topic, "err", err)
		}
		if err := r.CommitMessages(ctx, m); err != nil && ctx.Err() == nil {
			slog.Warn("commit failed", "err", err)
		}
	}
}

func (k *Kafka) Close() error { return k.writer.Close() }
