package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/segmentio/kafka-go"
)

// KafkaPublisher — реализация Publisher поверх segmentio/kafka-go.
type KafkaPublisher struct {
	w *kafka.Writer
}

func NewKafkaPublisher(brokers []string, topic string) *KafkaPublisher {
	return &KafkaPublisher{
		w: &kafka.Writer{
			Addr:         kafka.TCP(brokers...),
			Topic:        topic,
			Balancer:     &kafka.Hash{}, // партиция по ключу => порядок на ключ
			RequiredAcks: kafka.RequireAll,
			BatchTimeout: 50 * time.Millisecond,
		},
	}
}

func (p *KafkaPublisher) Publish(ctx context.Context, key string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("kafka: marshal: %w", err)
	}
	err = p.w.WriteMessages(ctx, kafka.Message{Key: []byte(key), Value: b})
	if err != nil {
		return fmt.Errorf("kafka: write: %w", err)
	}
	return nil
}

func (p *KafkaPublisher) Close() error { return p.w.Close() }

// KafkaConsumer — реализация Consumer на consumer-group.
type KafkaConsumer struct {
	r *kafka.Reader
}

func NewKafkaConsumer(brokers []string, topic, group string) *KafkaConsumer {
	return &KafkaConsumer{
		r: kafka.NewReader(kafka.ReaderConfig{
			Brokers: brokers,
			Topic:   topic,
			GroupID: group, // consumer group => горизонтальное масштабирование
		}),
	}
}

// Run крутит цикл чтения до отмены ctx. Коммитим offset только после
// успешной обработки — семантика at-least-once.
func (c *KafkaConsumer) Run(ctx context.Context, handle Handler) error {
	for {
		m, err := c.r.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil // graceful shutdown
			}
			return fmt.Errorf("kafka: fetch: %w", err)
		}
		if err := handle(ctx, m.Key, m.Value); err != nil {
			continue
		}
		if err := c.r.CommitMessages(ctx, m); err != nil {
			return fmt.Errorf("kafka: commit: %w", err)
		}
	}
}

func (c *KafkaConsumer) Close() error { return c.r.Close() }
