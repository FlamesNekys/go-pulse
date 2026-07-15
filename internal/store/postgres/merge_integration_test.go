//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// seedMergeFixture заполняет survivor и source данными во всех 7 таблицах.
// survivor: telegram-identity (email пуст), собственная привычка h-su.
// source: google + telegram-identity (telegram коллизирует с survivor),
// email src@x.com, habit/completion/category/share/refresh — для проверки переноса.
// Возвращает id перенесённой привычки source.
func seedMergeFixture(t *testing.T, db *gorm.DB, suID, soID string) string {
	t.Helper()
	now := time.Now().UTC()

	rows := []any{
		&userModel{ID: suID, Email: "", DisplayName: "Su", CreatedAt: now, UpdatedAt: now},
		&userModel{ID: soID, Email: "src-" + soID + "@x.com", DisplayName: "So", CreatedAt: now, UpdatedAt: now},

		&identityModel{ID: "id-su-tg-" + suID, UserID: suID, Provider: "telegram", Subject: "tg-su-" + suID, CreatedAt: now, UpdatedAt: now},
		&identityModel{ID: "id-so-tg-" + soID, UserID: soID, Provider: "telegram", Subject: "tg-so-" + soID, CreatedAt: now, UpdatedAt: now},
		&identityModel{ID: "id-so-g-" + soID, UserID: soID, Provider: "google", Subject: "g-" + soID, Email: "src-" + soID + "@x.com", CreatedAt: now, UpdatedAt: now},

		&habitModel{ID: "h-su-" + suID, UserID: suID, Title: "SuHabit", FrequencyKind: "daily", FrequencyPayload: `{"kind":"daily"}`, TargetCount: 1, CreatedAt: now, UpdatedAt: now},
		&habitModel{ID: "h-so-" + soID, UserID: soID, Title: "SoHabit", FrequencyKind: "daily", FrequencyPayload: `{"kind":"daily"}`, TargetCount: 1, CreatedAt: now, UpdatedAt: now},

		&completionModel{ID: "c-so-" + soID, HabitID: "h-so-" + soID, UserID: soID, LocalDate: "2026-01-01", Value: 1, Status: "done", ClientID: "cl-" + soID, CreatedAt: now},
		&categoryModel{ID: "cat-so-" + soID, UserID: soID, Name: "SoCat", Position: 0, CreatedAt: now, UpdatedAt: now},
		&shareModel{ID: "sh-so-" + soID, UserID: soID, HabitID: "h-so-" + soID, CreatedAt: now},
		&refreshTokenModel{ID: "rt-so-" + soID, UserID: soID, TokenHash: "hash-" + soID, FamilyID: "fam-" + soID, ExpiresAt: now.Add(time.Hour), CreatedAt: now},
	}
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed %T: %v", r, err)
		}
	}
	return "h-so-" + soID
}

func countBy(t *testing.T, db *gorm.DB, model any, userID string) int64 {
	t.Helper()
	var n int64
	if err := db.Model(model).Where("user_id = ?", userID).Count(&n).Error; err != nil {
		t.Fatalf("count %T: %v", model, err)
	}
	return n
}

// Полное слияние: перенос всех user_id-ключевых таблиц source→survivor, коллизия
// провайдера (telegram source отброшена), перенос email на пустой survivor,
// удаление source (refresh + users), идемпотентный повтор. Гоняется в обоих
// порядках id (survivor>source и survivor<source) — обе ветки lock-ordering.
func TestAuthRepo_MergeAccounts(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)
	repo := store.Auth()
	db := store.db

	cases := []struct {
		name, survivor, source string
	}{
		{"survivor_gt_source", "zzzz-survivor", "aaaa-source"},
		{"survivor_lt_source", "aaaa2-survivor", "zzzz2-source"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			movedHabit := seedMergeFixture(t, db, tc.survivor, tc.source)

			res, err := repo.MergeAccounts(ctx, tc.survivor, tc.source)
			if err != nil {
				t.Fatalf("merge: %v", err)
			}

			if len(res.MovedHabitIDs) != 1 || res.MovedHabitIDs[0] != movedHabit {
				t.Fatalf("movedHabitIDs=%v, want [%s]", res.MovedHabitIDs, movedHabit)
			}
			if res.Survivor.ID != tc.survivor {
				t.Fatalf("survivor id=%s, want %s", res.Survivor.ID, tc.survivor)
			}
			// email перенят с source (survivor был пуст)
			if res.Survivor.Email != "src-"+tc.source+"@x.com" {
				t.Fatalf("survivor email=%q, want перенос с source", res.Survivor.Email)
			}
			// telegram(su) + google = 2; telegram(so) отброшена коллизией
			if len(res.Identities) != 2 {
				t.Fatalf("survivor identities=%d (%+v), want 2", len(res.Identities), res.Identities)
			}
			tg := 0
			for _, id := range res.Identities {
				if id.Provider == "telegram" {
					tg++
				}
			}
			if tg != 1 {
				t.Fatalf("telegram identities у survivor=%d, want 1", tg)
			}

			// у source не осталось НИЧЕГО во всех таблицах
			for _, m := range []any{&identityModel{}, &habitModel{}, &completionModel{}, &categoryModel{}, &shareModel{}, &refreshTokenModel{}} {
				if n := countBy(t, db, m, tc.source); n != 0 {
					t.Fatalf("%T у source=%d, want 0", m, n)
				}
			}
			// source users-строка удалена
			var srcUser userModel
			if err := db.Where("id = ?", tc.source).First(&srcUser).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("source user всё ещё существует (err=%v)", err)
			}
			// у survivor: 2 привычки (своя + перенесённая), 1 completion, 1 категория, 1 share
			if n := countBy(t, db, &habitModel{}, tc.survivor); n != 2 {
				t.Fatalf("survivor habits=%d, want 2", n)
			}
			if n := countBy(t, db, &completionModel{}, tc.survivor); n != 1 {
				t.Fatalf("survivor completions=%d, want 1", n)
			}
			if n := countBy(t, db, &categoryModel{}, tc.survivor); n != 1 {
				t.Fatalf("survivor categories=%d, want 1", n)
			}
			if n := countBy(t, db, &shareModel{}, tc.survivor); n != 1 {
				t.Fatalf("survivor shares=%d, want 1", n)
			}
			// email реально записан в survivor-строку
			var suUser userModel
			if err := db.Where("id = ?", tc.survivor).First(&suUser).Error; err != nil {
				t.Fatalf("read survivor: %v", err)
			}
			if suUser.Email != "src-"+tc.source+"@x.com" {
				t.Fatalf("survivor.email в БД=%q, want перенос", suUser.Email)
			}

			// идемпотентный повтор: source больше нет → ErrNotFound, без паники
			if _, err := repo.MergeAccounts(ctx, tc.survivor, tc.source); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("повтор слияния: err=%v, want ErrNotFound", err)
			}
		})
	}
}

// Слияние survivor'а с непустым email НЕ перенимает email source (остаётся свой).
func TestAuthRepo_MergeAccounts_KeepsSurvivorEmail(t *testing.T) {
	ctx := context.Background()
	store := newStore(t)
	repo := store.Auth()
	db := store.db
	now := time.Now().UTC()

	for _, r := range []any{
		&userModel{ID: "keep-su", Email: "keep@x.com", CreatedAt: now, UpdatedAt: now},
		&userModel{ID: "keep-so", Email: "drop@x.com", CreatedAt: now, UpdatedAt: now},
		&identityModel{ID: "keep-id-su", UserID: "keep-su", Provider: "google", Subject: "keep-g-su", CreatedAt: now, UpdatedAt: now},
		&identityModel{ID: "keep-id-so", UserID: "keep-so", Provider: "github", Subject: "keep-gh-so", CreatedAt: now, UpdatedAt: now},
	} {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed %T: %v", r, err)
		}
	}

	res, err := repo.MergeAccounts(ctx, "keep-su", "keep-so")
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if res.Survivor.Email != "keep@x.com" {
		t.Fatalf("survivor email=%q, want keep@x.com (свой, не перенятый)", res.Survivor.Email)
	}
	if len(res.Identities) != 2 {
		t.Fatalf("survivor identities=%d, want 2 (google+github)", len(res.Identities))
	}
}
