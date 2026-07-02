// Package memory — in-memory реализация портов HTTP-слоя.
//
// Используется в Phase 1 (REST работает end-to-end без БД/Redis/Kafka) и в
// тестах. Один Store реализует сразу HabitStore, CompletionStore, Cache и
// Idempotency. NopPublisher — паблишер-заглушка (до подключения Kafka).
package memory

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// Store — потокобезопасное in-memory хранилище.
type Store struct {
	mu     sync.RWMutex
	habits map[string][]domain.Habit    // userID -> привычки
	comps  map[string]domain.Completion // "habitID|localDate" -> отметка
	cache  map[string][]byte            // key -> JSON
	idem   map[string]time.Time         // clientID -> срок жизни замка
}

// New создаёт пустое хранилище.
func New() *Store {
	return &Store{
		habits: map[string][]domain.Habit{},
		comps:  map[string]domain.Completion{},
		cache:  map[string][]byte{},
		idem:   map[string]time.Time{},
	}
}

// --- HabitStore ---

func (s *Store) ListActive(_ context.Context, userID string) ([]domain.Habit, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]domain.Habit(nil), s.habits[userID]...), nil
}

func (s *Store) Create(_ context.Context, h domain.Habit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.habits[h.UserID] = append(s.habits[h.UserID], h)
	return nil
}

// Get возвращает привычку пользователя или domain.ErrNotFound.
func (s *Store) Get(_ context.Context, userID, id string) (domain.Habit, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, h := range s.habits[userID] {
		if h.ID == id {
			return h, nil
		}
	}
	return domain.Habit{}, domain.ErrNotFound
}

// --- CompletionStore ---

func (s *Store) Upsert(_ context.Context, c domain.Completion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.comps[c.HabitID+"|"+c.LocalDate] = c
	return nil
}

func (s *Store) Delete(_ context.Context, _ /*userID*/, habitID, localDate string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := habitID + "|" + localDate
	if _, ok := s.comps[key]; !ok {
		return domain.ErrNotFound
	}
	delete(s.comps, key)
	return nil
}

// --- Cache (cache-aside) ---
func (s *Store) GetJSON(_ context.Context, key string, dst any) (bool, error) {
	s.mu.RLock()
	b, ok := s.cache[key]
	s.mu.RUnlock()
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) SetJSON(_ context.Context, key string, val any, _ time.Duration) error {
	b, err := json.Marshal(val)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cache[key] = b
	s.mu.Unlock()
	return nil
}

func (s *Store) Del(_ context.Context, keys ...string) error {
	s.mu.Lock()
	for _, k := range keys {
		delete(s.cache, k)
	}
	s.mu.Unlock()
	return nil
}

// --- Idempotency ---

func (s *Store) Acquire(_ context.Context, clientID string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if exp, ok := s.idem[clientID]; ok && now.Before(exp) {
		return false, nil // замок ещё жив — это повтор
	}
	s.idem[clientID] = now.Add(ttl)
	return true, nil
}

// Confirm продлевает замок до полного окна (симметрия с Redis-реализацией).
func (s *Store) Confirm(_ context.Context, clientID string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.idem[clientID] = time.Now().Add(ttl)
	return nil
}

// Release снимает замок при неуспехе записи.
func (s *Store) Release(_ context.Context, clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.idem, clientID)
	return nil
}

// NopPublisher — паблишер-заглушка: ничего не публикует (Phase 1, до Kafka).
type NopPublisher struct{}

func (NopPublisher) Publish(_ context.Context, _ string, _ any) error { return nil }
