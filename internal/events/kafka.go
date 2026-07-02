package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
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

// KafkaConsumer — консьюмер на consumer-group с ретраями, бэкоффом и DLQ.
type KafkaConsumer struct {
	r          *kafka.Reader
	dlq        *kafka.Writer // dead-letter writer (nil, если DLQ выключен)
	maxRetries int
}

func NewKafkaConsumer(brokers []string, topic, group, dlqTopic string) *KafkaConsumer {
	c := &KafkaConsumer{
		r: kafka.NewReader(kafka.ReaderConfig{
			Brokers: brokers,
			Topic:   topic,
			GroupID: group, // consumer group => горизонтальное масштабирование
		}),
		maxRetries: 5,
	}
	if dlqTopic != "" {
		c.dlq = &kafka.Writer{
			Addr:         kafka.TCP(brokers...),
			Topic:        dlqTopic,
			Balancer:     &kafka.Hash{},
			RequiredAcks: kafka.RequireAll,
		}
	}
	return c
}

// Run крутит цикл чтения до отмены ctx. Возвращает ошибку только на
// невосстановимых сбоях чтения/коммита (внешний main их ретраит).
func (c *KafkaConsumer) Run(ctx context.Context, handle Handler) error {
	for {
		m, err := c.r.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil // graceful shutdown
			}
			return fmt.Errorf("kafka: fetch: %w", err)
		}
		if err := c.process(ctx, m, handle); err != nil {
			return err
		}
	}
}

// process обрабатывает одно сообщение: ретраи с бэкоффом, затем DLQ.
func (c *KafkaConsumer) process(ctx context.Context, m kafka.Message, handle Handler) error {
	var lastErr error
	for attempt := 1; attempt <= c.maxRetries; attempt++ {
		lastErr = safeHandle(ctx, handle, m.Key, m.Value)
		if lastErr == nil {
			return c.commit(ctx, m) // успех
		}
		if _, ok := errors.AsType[*PermanentError](lastErr); ok {
			break // невосстановимо — не ретраим
		}
		select { // бэкофф, прерываемый отменой
		case <-ctx.Done():
			return nil
		case <-time.After(backoff(attempt)):
		}
	}
	if c.dlq == nil {
		return fmt.Errorf("kafka: handle failed after %d attempts, dlq disabled: %w",
			c.maxRetries, lastErr)
	}
	// исчерпали попытки или permanent → в DLQ и коммитим (не клиним партицию)
	if c.dlq != nil {
		dlqMsg := kafka.Message{
			Key:   m.Key,
			Value: m.Value,
			Headers: []kafka.Header{
				{Key: "error", Value: []byte(lastErr.Error())},
				{Key: "origin-topic", Value: []byte(m.Topic)},
				{Key: "origin-partition", Value: []byte(strconv.Itoa(m.Partition))},
				{Key: "origin-offset", Value: []byte(strconv.FormatInt(m.Offset, 10))},
				{Key: "failed-at", Value: []byte(time.Now().UTC().Format(time.RFC3339))},
			},
		}
		if err := c.dlq.WriteMessages(ctx, dlqMsg); err != nil {
			return fmt.Errorf("kafka: dlq write: %w", err)
		}
	}
	return c.commit(ctx, m)
}

func (c *KafkaConsumer) commit(ctx context.Context, m kafka.Message) error {
	if err := c.r.CommitMessages(ctx, m); err != nil {
		return fmt.Errorf("kafka: commit: %w", err)
	}
	return nil
}

// backoff — экспоненциальный: 200ms, 400, 800, 1.6s, 3.2s (потолок 5s).
func backoff(attempt int) time.Duration {
	d := time.Duration(1<<getUint(attempt-1)) * 200 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

func (c *KafkaConsumer) Close() error {
	if c.dlq != nil {
		_ = c.dlq.Close()
	}
	return c.r.Close()
}

func getUint(v int) uint {
	// Guard against negative numbers to prevent wrap-around
	if v < 0 {
		return 0
	}

	// gosec G115 is satisfied because the value is proven to be >= 0
	return uint(v)
}

// safeHandle — recover вокруг обработчика: паника в handle превращается
// в ошибку и проходит обычный путь «ретраи → DLQ → commit»
// (аналог chi middleware.Recoverer для HTTP-слоя).
func safeHandle(ctx context.Context, handle Handler, key, value []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("kafka: handler panic: %v", r)
		}
	}()
	return handle(ctx, key, value)
}
