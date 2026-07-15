package telegram

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// --- фейки портов (без сети/*tele.Bot: тестируем чистую data-логику) ---

type fakeHabits struct{ list []domain.Habit }

func (f *fakeHabits) List(_ context.Context, userID string, includeArchived bool) ([]domain.Habit, error) {
	out := make([]domain.Habit, 0, len(f.list))
	for _, h := range f.list {
		if h.UserID == userID && (includeArchived || h.ArchivedAt == nil) {
			out = append(out, h)
		}
	}
	return out, nil
}

func (f *fakeHabits) Get(_ context.Context, userID, id string) (domain.Habit, error) {
	for _, h := range f.list {
		if h.UserID == userID && h.ID == id {
			return h, nil
		}
	}
	return domain.Habit{}, domain.ErrNotFound
}

type fakeComps struct{ store map[string]domain.Completion }

func newFakeComps() *fakeComps { return &fakeComps{store: map[string]domain.Completion{}} }

func (f *fakeComps) Range(_ context.Context, userID, habitID, from, to string) ([]domain.Completion, error) {
	out := make([]domain.Completion, 0)
	for _, c := range f.store {
		if c.UserID != userID {
			continue
		}
		if habitID != "" && c.HabitID != habitID {
			continue
		}
		if c.LocalDate < from || c.LocalDate > to {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeComps) Upsert(_ context.Context, c domain.Completion) error {
	f.store[c.HabitID+"|"+c.LocalDate] = c
	return nil
}

func (f *fakeComps) Delete(_ context.Context, userID, habitID, localDate string) error {
	k := habitID + "|" + localDate
	c, ok := f.store[k]
	if !ok || c.UserID != userID {
		return domain.ErrNotFound
	}
	delete(f.store, k)
	return nil
}

func (f *fakeComps) RecentDates(_ context.Context, habitID string, _ int) ([]string, error) {
	out := make([]string, 0)
	for _, c := range f.store {
		if c.HabitID == habitID && c.Status == domain.StatusDone {
			out = append(out, c.LocalDate)
		}
	}
	return out, nil
}

func (f *fakeComps) DoneDatesByUser(_ context.Context, userID string) (map[string][]string, error) {
	out := make(map[string][]string)
	for _, c := range f.store {
		if c.UserID == userID && c.Status == domain.StatusDone {
			out[c.HabitID] = append(out[c.HabitID], c.LocalDate)
		}
	}
	return out, nil
}

type fakeStreaks struct {
	store        map[string]int
	getManyCalls int
	setCalls     []string
}

func newFakeStreaks() *fakeStreaks { return &fakeStreaks{store: map[string]int{}} }

func (f *fakeStreaks) GetMany(_ context.Context, ids []string) (map[string]int, error) {
	f.getManyCalls++
	out := make(map[string]int, len(ids))
	for _, id := range ids {
		if v, ok := f.store[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

func (f *fakeStreaks) Set(_ context.Context, habitID string, value int) error {
	f.store[habitID] = value
	f.setCalls = append(f.setCalls, habitID)
	return nil
}

type fakeCache struct{ dels []string }

func (f *fakeCache) Del(_ context.Context, keys ...string) error {
	f.dels = append(f.dels, keys...)
	return nil
}

type fakePub struct {
	count   int
	lastKey string
}

func (f *fakePub) Publish(_ context.Context, key string, _ any) error {
	f.count++
	f.lastKey = key
	return nil
}

func (f *fakePub) Close() error { return nil }

func newTestBot(habits []domain.Habit) (*Bot, *fakeComps, *fakeStreaks, *fakeCache, *fakePub) {
	comps := newFakeComps()
	streaks := newFakeStreaks()
	cache := &fakeCache{}
	pub := &fakePub{}
	bot := &Bot{
		log:     slog.New(slog.DiscardHandler),
		pub:     pub,
		habits:  &fakeHabits{list: habits},
		comps:   comps,
		streaks: streaks,
		cache:   cache,
	}
	return bot, comps, streaks, cache, pub
}

const testDate = "2026-07-14"

func habit(id, title, emoji string) domain.Habit {
	return domain.Habit{ID: id, UserID: "u1", Title: title, Emoji: emoji}
}

func TestToggleCheckIn(t *testing.T) {
	bot, comps, streaks, cache, pub := newTestBot([]domain.Habit{habit("h1", "Run", "🏃")})
	ctx := context.Background()

	gotStreak, nowDone, err := bot.toggle(ctx, "u1", "h1", testDate, false)
	if err != nil {
		t.Fatalf("toggle: %v", err)
	}
	if !nowDone {
		t.Error("want nowDone=true after check-in")
	}
	if gotStreak != 1 {
		t.Errorf("streak = %d, want 1", gotStreak)
	}
	if _, ok := comps.store["h1|"+testDate]; !ok {
		t.Error("completion not persisted")
	}
	if pub.count != 1 || pub.lastKey != "h1" {
		t.Errorf("publish count=%d key=%q, want 1/h1 (canonical event)", pub.count, pub.lastKey)
	}
	if streaks.store["h1"] != 1 {
		t.Errorf("streak cache = %d, want 1", streaks.store["h1"])
	}
	if len(cache.dels) == 0 {
		t.Error("feed cache not invalidated")
	}
}

func TestToggleUncheck(t *testing.T) {
	bot, comps, _, _, pub := newTestBot([]domain.Habit{habit("h1", "Run", "🏃")})
	ctx := context.Background()
	comps.store["h1|"+testDate] = domain.Completion{
		ID: "c1", HabitID: "h1", UserID: "u1", LocalDate: testDate,
		Value: 1, Status: domain.StatusDone,
	}

	gotStreak, nowDone, err := bot.toggle(ctx, "u1", "h1", testDate, true)
	if err != nil {
		t.Fatalf("toggle: %v", err)
	}
	if nowDone {
		t.Error("want nowDone=false after uncheck")
	}
	if gotStreak != 0 {
		t.Errorf("streak = %d, want 0", gotStreak)
	}
	if _, ok := comps.store["h1|"+testDate]; ok {
		t.Error("completion should be deleted")
	}
	if pub.count != 0 {
		t.Errorf("uncheck must not publish, got %d", pub.count)
	}
}

func TestToggleUncheckMissingIsRace(t *testing.T) {
	bot, _, _, _, _ := newTestBot([]domain.Habit{habit("h1", "Run", "🏃")})
	// currentlyDone=true, но отметки нет (гонка двойного тапа) — не ошибка.
	_, nowDone, err := bot.toggle(context.Background(), "u1", "h1", testDate, true)
	if err != nil {
		t.Fatalf("toggle race: %v", err)
	}
	if nowDone {
		t.Error("want nowDone=false")
	}
}

func TestLoadTodayViewCacheAndLazyFill(t *testing.T) {
	bot, comps, streaks, _, _ := newTestBot([]domain.Habit{
		habit("h1", "Run", "🏃"),
		habit("h2", "Read", "📖"),
	})
	ctx := context.Background()
	comps.store["h1|"+testDate] = domain.Completion{
		HabitID: "h1", UserID: "u1", LocalDate: testDate, Status: domain.StatusDone, Value: 1,
	}
	streaks.store["h1"] = 5 // тёплый кэш для h1

	card, err := bot.loadTodayCard(ctx, "u1", testDate)
	if err != nil {
		t.Fatalf("loadTodayCard: %v", err)
	}
	items := card.items
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	if !items[0].done || items[0].streak != 5 {
		t.Errorf("h1: done=%v streak=%d, want true/5 (from cache)", items[0].done, items[0].streak)
	}
	if items[1].done || items[1].streak != 0 {
		t.Errorf("h2: done=%v streak=%d, want false/0 (lazy-filled)", items[1].done, items[1].streak)
	}
	if streaks.getManyCalls != 1 {
		t.Errorf("GetMany calls = %d, want 1 (no N+1 on read)", streaks.getManyCalls)
	}
	// h2 промахнулся кэш → должен быть добит и записан
	if streaks.store["h2"] != 0 || len(streaks.setCalls) != 1 || streaks.setCalls[0] != "h2" {
		t.Errorf("h2 lazy fill not cached: set=%v", streaks.setCalls)
	}
}

func TestTodayRendering(t *testing.T) {
	items := []todayItem{
		{habit: habit("h1", "Run", "🏃"), done: true, streak: 5},
		{habit: habit("h2", "Read", "📖"), done: false, streak: 0},
	}
	text := todayText(todayCard{items: items}, testDate, LangEN)
	for _, want := range []string{
		"🫀 <b>Pulse</b> · Tue 14 Jul", // fmtDate: 2026-07-14 — вторник
		"<code>▰▰▰▰▱▱▱▱</code>",       // pulseBar(1,2)
		"<b>1/2</b>",
		"Steady rhythm — 1 more to go.", // keyPulseSome, total-done=1
	} {
		if !strings.Contains(text, want) {
			t.Errorf("todayText missing %q in %q", want, text)
		}
	}
	if got := todayButtonLabel(items[0]); got != "✅ Run · 🔥5" {
		t.Errorf("label(done) = %q", got)
	}
	if got := todayButtonLabel(items[1]); got != "○ Read" {
		t.Errorf("label(undone) = %q", got)
	}
}
