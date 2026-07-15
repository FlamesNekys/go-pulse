package http

import (
	"net/http"
	"testing"
)

var svcHdr = map[string]string{"Content-Type": "application/json", "X-Service-Key": testServiceKey}

type codeBody struct {
	Code string `json:"code"`
}

// /internal/auth/link различает два 409: чужая identity → identity_taken
// (merge-флоу), занятый провайдер у текущего → provider_conflict.
func TestInternalLink_DistinctCodes(t *testing.T) {
	api, _ := newTestAPI(t)
	_, _ = exchangeUser(t, api, `{"provider":"google","subject":"g-a","email":"a@x.com","emailVerified":true}`)
	uidB, _ := exchangeUser(t, api, `{"provider":"github","subject":"gh-b","email":"b@x.com","emailVerified":true}`)

	rec := req(t, api, http.MethodPost, "/internal/auth/link", svcHdr,
		`{"userId":"`+uidB+`","provider":"google","subject":"g-a","email":"a@x.com","emailVerified":true}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("чужая identity: got %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	var b codeBody
	mustJSON(t, rec, &b)
	if b.Code != "identity_taken" {
		t.Fatalf("code=%q, want identity_taken", b.Code)
	}

	rec = req(t, api, http.MethodPost, "/internal/auth/link", svcHdr,
		`{"userId":"`+uidB+`","provider":"github","subject":"gh-other","email":"b@x.com","emailVerified":true}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("provider conflict: got %d, want 409", rec.Code)
	}
	mustJSON(t, rec, &b)
	if b.Code != "provider_conflict" {
		t.Fatalf("code=%q, want provider_conflict", b.Code)
	}
}

func TestMergePreview(t *testing.T) {
	api, _ := newTestAPI(t)
	uidA, _ := exchangeUser(t, api, `{"provider":"google","subject":"g-a","email":"a@x.com","emailVerified":true}`)
	uidB, _ := exchangeUser(t, api, `{"provider":"github","subject":"gh-b","email":"b@x.com","emailVerified":true}`)

	if rec := do(t, api, http.MethodPost, "/v1/habits", uidA, `{"title":"Run","frequency":{"kind":"daily"}}`); rec.Code != http.StatusCreated {
		t.Fatalf("create habit: %d (%s)", rec.Code, rec.Body.String())
	}

	rec := req(t, api, http.MethodPost, "/internal/auth/merge-preview", svcHdr,
		`{"userId":"`+uidB+`","provider":"google","subject":"g-a"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d (%s)", rec.Code, rec.Body.String())
	}
	var pv struct {
		Current struct {
			ID         string   `json:"id"`
			Providers  []string `json:"providers"`
			HabitCount int      `json:"habitCount"`
		} `json:"current"`
		Other struct {
			ID         string   `json:"id"`
			Providers  []string `json:"providers"`
			HabitCount int      `json:"habitCount"`
		} `json:"other"`
	}
	mustJSON(t, rec, &pv)
	if pv.Current.ID != uidB || pv.Other.ID != uidA {
		t.Fatalf("preview ids: current=%s other=%s want %s/%s", pv.Current.ID, pv.Other.ID, uidB, uidA)
	}
	if pv.Other.HabitCount != 1 {
		t.Fatalf("other habitCount=%d, want 1", pv.Other.HabitCount)
	}
	if len(pv.Other.Providers) != 1 || pv.Other.Providers[0] != "google" {
		t.Fatalf("other providers=%v, want [google]", pv.Other.Providers)
	}

	// пары нет → 404
	rec = req(t, api, http.MethodPost, "/internal/auth/merge-preview", svcHdr,
		`{"userId":"`+uidB+`","provider":"google","subject":"nope"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown pair: got %d, want 404", rec.Code)
	}

	// B резолвит свою же identity → same_account 409
	rec = req(t, api, http.MethodPost, "/internal/auth/merge-preview", svcHdr,
		`{"userId":"`+uidB+`","provider":"github","subject":"gh-b"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("same account: got %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	var b codeBody
	mustJSON(t, rec, &b)
	if b.Code != "same_account" {
		t.Fatalf("code=%q, want same_account", b.Code)
	}
}

// into_current: survivor = текущий (B), source = другой (A). Привычка A и
// identity google переезжают к B; A исчезает.
func TestMerge_IntoCurrent(t *testing.T) {
	api, _ := newTestAPI(t)
	uidA, _ := exchangeUser(t, api, `{"provider":"google","subject":"g-a","email":"a@x.com","emailVerified":true}`)
	uidB, _ := exchangeUser(t, api, `{"provider":"github","subject":"gh-b","email":"b@x.com","emailVerified":true}`)

	do(t, api, http.MethodPost, "/v1/habits", uidA, `{"title":"Run","frequency":{"kind":"daily"}}`)

	rec := req(t, api, http.MethodPost, "/internal/auth/merge", svcHdr,
		`{"userId":"`+uidB+`","provider":"google","subject":"g-a","direction":"into_current"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge: %d (%s)", rec.Code, rec.Body.String())
	}
	var mr struct {
		SurvivorUserID string `json:"survivorUserId"`
		Survivor       struct {
			ID         string `json:"id"`
			Identities []struct {
				Provider string `json:"provider"`
			} `json:"identities"`
		} `json:"survivor"`
	}
	mustJSON(t, rec, &mr)
	if mr.SurvivorUserID != uidB || mr.Survivor.ID != uidB {
		t.Fatalf("survivor=%s/%s, want %s", mr.SurvivorUserID, mr.Survivor.ID, uidB)
	}
	if len(mr.Survivor.Identities) != 2 {
		t.Fatalf("survivor identities=%d, want 2 (github+google)", len(mr.Survivor.Identities))
	}

	// source исчез
	rec = do(t, api, http.MethodGet, "/v1/me", uidA, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /v1/me source: got %d, want 404", rec.Code)
	}
	// привычка у survivor
	rec = do(t, api, http.MethodGet, "/v1/habits", uidB, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("habits survivor: %d", rec.Code)
	}
	var habits []struct {
		Title string `json:"title"`
	}
	mustJSON(t, rec, &habits)
	if len(habits) != 1 || habits[0].Title != "Run" {
		t.Fatalf("survivor habits=%+v, want 1 'Run'", habits)
	}
	// конфликтная identity теперь у survivor
	rec = req(t, api, http.MethodPost, "/internal/auth/merge-preview", svcHdr,
		`{"userId":"`+uidB+`","provider":"google","subject":"g-a"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("после слияния google/g-a у survivor → same_account, got %d", rec.Code)
	}
}

// into_other: survivor = другой (B), source = текущий (A). Текущий исчезает;
// повтор слияния → source_not_found (без паники).
func TestMerge_IntoOtherAndIdempotent(t *testing.T) {
	api, _ := newTestAPI(t)
	uidA, _ := exchangeUser(t, api, `{"provider":"telegram","subject":"42"}`)
	uidB, _ := exchangeUser(t, api, `{"provider":"google","subject":"g-b","email":"b@x.com","emailVerified":true}`)

	body := `{"userId":"` + uidA + `","provider":"google","subject":"g-b","direction":"into_other"}`
	rec := req(t, api, http.MethodPost, "/internal/auth/merge", svcHdr, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge into_other: %d (%s)", rec.Code, rec.Body.String())
	}
	var mr struct {
		SurvivorUserID string `json:"survivorUserId"`
	}
	mustJSON(t, rec, &mr)
	if mr.SurvivorUserID != uidB {
		t.Fatalf("survivor=%s, want %s (other)", mr.SurvivorUserID, uidB)
	}
	rec = do(t, api, http.MethodGet, "/v1/me", uidA, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /v1/me deleted current: got %d, want 404", rec.Code)
	}
	// повтор: source (A) уже нет → 404 source_not_found
	rec = req(t, api, http.MethodPost, "/internal/auth/merge", svcHdr, body)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("повтор слияния: got %d, want 404 (%s)", rec.Code, rec.Body.String())
	}
	var b codeBody
	mustJSON(t, rec, &b)
	if b.Code != "source_not_found" {
		t.Fatalf("code=%q, want source_not_found", b.Code)
	}
}

// Коллизия одного провайдера у обоих: identity source по совпадающему провайдеру
// удаляется (survivor — канон). Плюс перенос email на пустой survivor.
// telegram-провайдер выбран как коллизия намеренно: он не имеет email и не
// заполняет канонический email survivor'а, что и нужно для проверки переноса.
func TestMerge_ProviderCollisionAndEmailTransfer(t *testing.T) {
	api, _ := newTestAPI(t)
	// survivor A: telegram/7, канонический email пуст
	uidA, _ := exchangeUser(t, api, `{"provider":"telegram","subject":"7"}`)
	// source B: google/g-b (канон b@x.com) + telegram/8 (коллизия провайдера с A)
	uidB, _ := exchangeUser(t, api, `{"provider":"google","subject":"g-b","email":"b@x.com","emailVerified":true}`)
	if rec := req(t, api, http.MethodPost, "/internal/auth/link", svcHdr,
		`{"userId":"`+uidB+`","provider":"telegram","subject":"8"}`); rec.Code != http.StatusCreated {
		t.Fatalf("link telegram→B: %d (%s)", rec.Code, rec.Body.String())
	}

	// merge into_current: survivor=A, source=B. Провайдер telegram есть у обоих →
	// telegram-identity B удаляется; google переезжает; b@x.com переносится на пустой A.
	rec := req(t, api, http.MethodPost, "/internal/auth/merge", svcHdr,
		`{"userId":"`+uidA+`","provider":"google","subject":"g-b","direction":"into_current"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge collision: %d (%s)", rec.Code, rec.Body.String())
	}
	var mr struct {
		Survivor struct {
			Email      string `json:"email"`
			Identities []struct {
				Provider string `json:"provider"`
			} `json:"identities"`
		} `json:"survivor"`
	}
	mustJSON(t, rec, &mr)
	// telegram/7 (survivor канон) + google/g-b (переехала) = 2; telegram/8 отброшена
	if len(mr.Survivor.Identities) != 2 {
		t.Fatalf("survivor identities=%d (%+v), want 2", len(mr.Survivor.Identities), mr.Survivor.Identities)
	}
	tgCount := 0
	for _, id := range mr.Survivor.Identities {
		if id.Provider == "telegram" {
			tgCount++
		}
	}
	if tgCount != 1 {
		t.Fatalf("telegram-провайдеров у survivor=%d, want 1 (инвариант один-провайдер-одна-привязка)", tgCount)
	}
	if mr.Survivor.Email != "b@x.com" {
		t.Fatalf("survivor email=%q, want b@x.com (перенос с source)", mr.Survivor.Email)
	}
}

func TestMerge_BadServiceKeyAndDirection(t *testing.T) {
	api, _ := newTestAPI(t)
	uidA, _ := exchangeUser(t, api, `{"provider":"google","subject":"g-a","email":"a@x.com","emailVerified":true}`)
	uidB, _ := exchangeUser(t, api, `{"provider":"github","subject":"gh-b","email":"b@x.com","emailVerified":true}`)
	_ = uidA

	badKey := map[string]string{"Content-Type": "application/json", "X-Service-Key": "nope"}
	if rec := req(t, api, http.MethodPost, "/internal/auth/merge", badKey,
		`{"userId":"`+uidB+`","provider":"google","subject":"g-a","direction":"into_current"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad service key: got %d, want 401", rec.Code)
	}
	if rec := req(t, api, http.MethodPost, "/internal/auth/merge", svcHdr,
		`{"userId":"`+uidB+`","provider":"google","subject":"g-a","direction":"sideways"}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad direction: got %d, want 422", rec.Code)
	}
}
