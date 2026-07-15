// Package memory — in-memory реализация портов HTTP-слоя (тест-дублёр).
//
// Зеркалит postgres: бизнес-порты выдаются типизированными суб-сторами
// (Habits/Completions/Categories), потому что ОДИН тип не может реализовать
// HabitStore + CompletionStore + CategoryStore — у них конфликтуют имена
// методов (Create/Update/Delete с разными сигнатурами). Cache и Idempotency
// уникальны по именам и остаются на самом Store.
package memory

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// Store — потокобезопасное in-memory хранилище.
type Store struct {
	mu      sync.RWMutex
	habits  map[string][]domain.Habit       // userID -> привычки (порядок сохраняется)
	comps   map[string]domain.Completion    // "habitID|localDate" -> отметка (userID внутри)
	cats    map[string][]domain.Category    // userID -> категории
	cache   map[string][]byte               // key -> JSON
	idem    map[string]time.Time            // clientID -> срок жизни замка
	shares  map[string]domain.HabitShare    // shareID -> связь
	users   map[string]domain.User          // userID -> аккаунт
	idents  map[string]domain.Identity      // "provider|subject" -> привязка
	rtByKey map[string]*domain.RefreshToken // tokenHash -> звено
	rtByID  map[string]*domain.RefreshToken // id -> то же звено
}

// New создаёт пустое хранилище.
func New() *Store {
	return &Store{
		habits:  map[string][]domain.Habit{},
		comps:   map[string]domain.Completion{},
		cats:    map[string][]domain.Category{},
		cache:   map[string][]byte{},
		idem:    map[string]time.Time{},
		shares:  map[string]domain.HabitShare{},
		users:   map[string]domain.User{},
		idents:  map[string]domain.Identity{},
		rtByKey: map[string]*domain.RefreshToken{},
		rtByID:  map[string]*domain.RefreshToken{},
	}
}

// --- суб-сторы (аналог postgres HabitRepo/CompletionRepo/CategoryRepo) ---

// HabitStore реализует http.HabitStore.
type HabitStore struct{ s *Store }

// CompletionStore реализует http.CompletionStore.
type CompletionStore struct{ s *Store }

// CategoryStore реализует http.CategoryStore.
type CategoryStore struct{ s *Store }

// ShareStore реализует http.ShareStore.
type ShareStore struct{ s *Store }

func (s *Store) Habits() *HabitStore           { return &HabitStore{s} }
func (s *Store) Completions() *CompletionStore { return &CompletionStore{s} }
func (s *Store) Categories() *CategoryStore    { return &CategoryStore{s} }
func (s *Store) Shares() *ShareStore           { return &ShareStore{s} }

// --- HabitStore ---

func (h *HabitStore) List(_ context.Context, userID string, includeArchived bool) ([]domain.Habit, error) {
	h.s.mu.RLock()
	defer h.s.mu.RUnlock()
	out := make([]domain.Habit, 0, len(h.s.habits[userID]))
	for _, hb := range h.s.habits[userID] {
		if includeArchived || hb.ArchivedAt == nil {
			out = append(out, hb)
		}
	}
	return out, nil
}

func (h *HabitStore) Create(_ context.Context, hb domain.Habit) error {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	h.s.habits[hb.UserID] = append(h.s.habits[hb.UserID], hb)
	return nil
}

func (h *HabitStore) Get(_ context.Context, userID, id string) (domain.Habit, error) {
	h.s.mu.RLock()
	defer h.s.mu.RUnlock()
	for _, hb := range h.s.habits[userID] {
		if hb.ID == id {
			return hb, nil
		}
	}
	return domain.Habit{}, domain.ErrNotFound
}

func (h *HabitStore) Update(_ context.Context, userID, id string, p domain.HabitPatch) (domain.Habit, error) {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	list := h.s.habits[userID]
	for i := range list {
		if list[i].ID != id {
			continue
		}
		if p.Title != nil {
			list[i].Title = *p.Title
		}
		if p.Emoji != nil {
			list[i].Emoji = *p.Emoji
		}
		if p.Color != nil {
			list[i].Color = *p.Color
		}
		if p.CategoryID != nil {
			list[i].CategoryID = p.CategoryID
		}
		if p.Frequency != nil {
			list[i].Frequency = *p.Frequency
		}
		if p.TargetCount != nil {
			list[i].TargetCount = *p.TargetCount
		}
		list[i].UpdatedAt = time.Now().UTC()
		return list[i], nil
	}
	return domain.Habit{}, domain.ErrNotFound
}

func (h *HabitStore) Archive(_ context.Context, userID, id string) error {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	list := h.s.habits[userID]
	for i := range list {
		if list[i].ID == id {
			now := time.Now().UTC()
			list[i].ArchivedAt = &now
			return nil
		}
	}
	return domain.ErrNotFound
}

func (h *HabitStore) Restore(_ context.Context, userID, id string) error {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	list := h.s.habits[userID]
	for i := range list {
		if list[i].ID == id && list[i].ArchivedAt != nil {
			list[i].ArchivedAt = nil
			list[i].UpdatedAt = time.Now().UTC()
			return nil
		}
	}
	return domain.ErrNotFound
}

func (h *HabitStore) Delete(_ context.Context, userID, id string) error {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	list := h.s.habits[userID]
	for i := range list {
		if list[i].ID == id {
			h.s.habits[userID] = append(list[:i], list[i+1:]...)
			return nil
		}
	}
	return domain.ErrNotFound
}

func (h *HabitStore) Reorder(_ context.Context, userID string, orderedIDs []string) error {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	pos := make(map[string]int, len(orderedIDs))
	for i, id := range orderedIDs {
		pos[id] = i
	}
	list := h.s.habits[userID]
	for i := range list {
		if p, ok := pos[list[i].ID]; ok {
			list[i].Position = p
		}
	}
	return nil
}

// --- CompletionStore ---

func (c *CompletionStore) Upsert(_ context.Context, comp domain.Completion) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.comps[comp.HabitID+"|"+comp.LocalDate] = comp
	return nil
}

func (c *CompletionStore) Delete(_ context.Context, userID, habitID, localDate string) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	key := habitID + "|" + localDate
	cur, ok := c.s.comps[key]
	if !ok || cur.UserID != userID {
		return domain.ErrNotFound
	}
	delete(c.s.comps, key)
	return nil
}

func (c *CompletionStore) Range(_ context.Context, userID, habitID, from, to string) ([]domain.Completion, error) {
	c.s.mu.RLock()
	defer c.s.mu.RUnlock()
	out := make([]domain.Completion, 0)
	for _, comp := range c.s.comps {
		if comp.UserID != userID {
			continue
		}
		if habitID != "" && comp.HabitID != habitID {
			continue
		}
		if comp.LocalDate < from || comp.LocalDate > to { // YYYY-MM-DD сравнивается лексикографически
			continue
		}
		out = append(out, comp)
	}
	return out, nil
}

func (c *CompletionStore) RecentDates(_ context.Context, habitID string, limit int) ([]string, error) {
	c.s.mu.RLock()
	defer c.s.mu.RUnlock()
	dates := make([]string, 0)
	for _, comp := range c.s.comps {
		if comp.HabitID == habitID && comp.Status == domain.StatusDone {
			dates = append(dates, comp.LocalDate)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates))) // свежие первыми — для limit
	if limit > 0 && len(dates) > limit {
		dates = dates[:limit]
	}
	return dates, nil
}

// --- CategoryStore ---

func (c *CategoryStore) List(_ context.Context, userID string) ([]domain.Category, error) {
	c.s.mu.RLock()
	defer c.s.mu.RUnlock()
	return append([]domain.Category(nil), c.s.cats[userID]...), nil
}

func (c *CategoryStore) Create(_ context.Context, cat domain.Category) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.cats[cat.UserID] = append(c.s.cats[cat.UserID], cat)
	return nil
}

func (c *CategoryStore) Update(_ context.Context, userID, id, name, color string) (domain.Category, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	list := c.s.cats[userID]
	for i := range list {
		if list[i].ID == id {
			list[i].Name = name
			list[i].Color = color
			list[i].UpdatedAt = time.Now().UTC()
			return list[i], nil
		}
	}
	return domain.Category{}, domain.ErrNotFound
}

func (c *CategoryStore) Delete(_ context.Context, userID, id string) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	list := c.s.cats[userID]
	for i := range list {
		if list[i].ID == id {
			c.s.cats[userID] = append(list[:i], list[i+1:]...)
			return nil
		}
	}
	return domain.ErrNotFound
}

// --- Cache (cache-aside) — на самом Store ---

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

// --- Idempotency — на самом Store ---

func (s *Store) Acquire(_ context.Context, clientID string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if exp, ok := s.idem[clientID]; ok && now.Before(exp) {
		return false, nil
	}
	s.idem[clientID] = now.Add(ttl)
	return true, nil
}

func (s *Store) Confirm(_ context.Context, clientID string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.idem[clientID] = time.Now().Add(ttl)
	return nil
}

func (s *Store) Release(_ context.Context, clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.idem, clientID)
	return nil
}

// --- ShareRepo ---
func (r *ShareStore) Create(_ context.Context, sh domain.HabitShare) (domain.HabitShare, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, ex := range r.s.shares { // идемпотентно по (user, habit)
		if ex.UserID == sh.UserID && ex.HabitID == sh.HabitID {
			return ex, nil
		}
	}
	r.s.shares[sh.ID] = sh
	return sh, nil
}

func (r *ShareStore) GetByID(_ context.Context, shareID string) (domain.HabitShare, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	if sh, ok := r.s.shares[shareID]; ok {
		return sh, nil
	}
	return domain.HabitShare{}, domain.ErrNotFound
}

func (r *ShareStore) ListByUser(_ context.Context, userID string) (map[string]string, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	out := make(map[string]string)
	for _, sh := range r.s.shares {
		if sh.UserID == userID {
			out[sh.HabitID] = sh.ID
		}
	}
	return out, nil
}

func (r *ShareStore) DeleteByHabit(_ context.Context, userID, habitID string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for id, sh := range r.s.shares {
		if sh.UserID == userID && sh.HabitID == habitID {
			delete(r.s.shares, id)
		}
	}
	return nil
}

// NopPublisher — паблишер-заглушка.
type NopPublisher struct{}

func (NopPublisher) Publish(_ context.Context, _ string, _ any) error { return nil }
