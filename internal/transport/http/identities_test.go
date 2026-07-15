package http

import (
	"net/http"
	"testing"
	"time"
)

// exchangeUser выполняет /internal/auth/exchange и возвращает id пользователя.
func exchangeUser(t *testing.T, api *API, body string) (string, tokenResp) {
	t.Helper()
	hdr := map[string]string{"Content-Type": "application/json", "X-Service-Key": testServiceKey}
	rec := req(t, api, http.MethodPost, "/internal/auth/exchange", hdr, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var out struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		User         struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	mustJSON(t, rec, &out)
	return out.User.ID, tokenResp{AccessToken: out.AccessToken, RefreshToken: out.RefreshToken}
}

// Ключевой сценарий аудита: вход через google, затем magic link с той же
// почтой — должен попасть в ТОТ ЖЕ аккаунт, а не создать второй.
func TestExchange_LinksByVerifiedEmail(t *testing.T) {
	api, _ := newTestAPI(t)
	u1, _ := exchangeUser(t, api,
		`{"provider":"google","subject":"g-sub-1","email":"nik@x.com","emailVerified":true}`)
	u2, _ := exchangeUser(t, api,
		`{"provider":"email","subject":"nik@x.com","email":"nik@x.com","emailVerified":true}`)
	if u1 != u2 {
		t.Fatalf("google и magic link с одним email создали разные аккаунты: %s != %s", u1, u2)
	}
}

// Непроверенный email НЕ линкует (иначе угон аккаунта через провайдера
// без верификации почты).
func TestExchange_UnverifiedEmailDoesNotLink(t *testing.T) {
	api, _ := newTestAPI(t)
	u1, _ := exchangeUser(t, api,
		`{"provider":"email","subject":"nik@x.com","email":"nik@x.com","emailVerified":true}`)
	u2, _ := exchangeUser(t, api,
		`{"provider":"github","subject":"gh-1","email":"nik@x.com","emailVerified":false}`)
	if u1 == u2 {
		t.Fatal("непроверенный email не должен линковать identity к чужому аккаунту")
	}
}

// Регистр/пробелы в email не плодят аккаунты.
func TestExchange_EmailNormalization(t *testing.T) {
	api, _ := newTestAPI(t)
	u1, _ := exchangeUser(t, api,
		`{"provider":"google","subject":"g-sub-2","email":"User@X.com","emailVerified":true}`)
	u2, _ := exchangeUser(t, api,
		`{"provider":"email","subject":" USER@x.com ","email":" USER@x.com ","emailVerified":true}`)
	if u1 != u2 {
		t.Fatalf("email не нормализован: %s != %s", u1, u2)
	}
}

// Повторный вход тем же провайдером — тот же аккаунт (идемпотентность).
func TestExchange_SameProviderIdempotent(t *testing.T) {
	api, _ := newTestAPI(t)
	u1, _ := exchangeUser(t, api,
		`{"provider":"google","subject":"g-sub-3","email":"a@x.com","emailVerified":true}`)
	u2, _ := exchangeUser(t, api,
		`{"provider":"google","subject":"g-sub-3","email":"a@x.com","emailVerified":true}`)
	if u1 != u2 {
		t.Fatalf("повторный вход создал новый аккаунт: %s != %s", u1, u2)
	}
}

// GET /v1/me отдаёт все привязки; отвязка работает; последний способ входа
// отвязать нельзя (409) — защита от лок-аута.
func TestMe_IdentitiesListAndUnlink(t *testing.T) {
	api, _ := newTestAPI(t)
	uid, _ := exchangeUser(t, api,
		`{"provider":"google","subject":"g-sub-4","email":"me@x.com","emailVerified":true}`)
	_, _ = exchangeUser(t, api,
		`{"provider":"email","subject":"me@x.com","email":"me@x.com","emailVerified":true}`)

	rec := do(t, api, http.MethodGet, "/v1/me", uid, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/me: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var me struct {
		ID         string `json:"id"`
		Identities []struct {
			Provider string `json:"provider"`
		} `json:"identities"`
	}
	mustJSON(t, rec, &me)
	if me.ID != uid || len(me.Identities) != 2 {
		t.Fatalf("me = %+v, want 2 identities у %s", me, uid)
	}

	rec = do(t, api, http.MethodDelete, "/v1/me/identities/google", uid, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unlink google: got %d, want 204 (%s)", rec.Code, rec.Body.String())
	}
	rec = do(t, api, http.MethodDelete, "/v1/me/identities/email", uid, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("unlink последнего способа входа: got %d, want 409", rec.Code)
	}
	rec = do(t, api, http.MethodDelete, "/v1/me/identities/github", uid, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unlink непривязанного: got %d, want 404", rec.Code)
	}
}

// /internal/auth/link: чужая identity → 409, своя — идемпотентно 201.
func TestInternalLink_Conflicts(t *testing.T) {
	api, _ := newTestAPI(t)
	uidA, _ := exchangeUser(t, api,
		`{"provider":"google","subject":"g-a","email":"a@x.com","emailVerified":true}`)
	uidB, _ := exchangeUser(t, api,
		`{"provider":"github","subject":"gh-b","email":"b@x.com","emailVerified":true}`)

	hdr := map[string]string{"Content-Type": "application/json", "X-Service-Key": testServiceKey}
	// identity google/g-a принадлежит A → привязка к B конфликтует
	rec := req(t, api, http.MethodPost, "/internal/auth/link", hdr,
		`{"userId":"`+uidB+`","provider":"google","subject":"g-a","email":"a@x.com","emailVerified":true}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("link чужой identity: got %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	// новая identity к A — ок
	rec = req(t, api, http.MethodPost, "/internal/auth/link", hdr,
		`{"userId":"`+uidA+`","provider":"email","subject":"a@x.com","email":"a@x.com","emailVerified":true}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("link новой identity: got %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	// у A уже есть google/g-a → другой google-subject конфликтует
	rec = req(t, api, http.MethodPost, "/internal/auth/link", hdr,
		`{"userId":"`+uidA+`","provider":"google","subject":"g-other","email":"a@x.com","emailVerified":true}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("второй google-аккаунт на одном юзере: got %d, want 409", rec.Code)
	}
}

// Grace-окно: немедленное повторное предъявление потраченного звена (гонка
// вкладок) выдаёт параллельную ветку, семья жива; в строгом режиме — 401.
func TestRefresh_GraceWindow(t *testing.T) {
	api, _ := newTestAPIGrace(t, time.Minute)
	_, tok := exchangeUser(t, api,
		`{"provider":"google","subject":"g-grace","email":"g@x.com","emailVerified":true}`)

	rec := req(t, api, http.MethodPost, "/v1/auth/refresh", jsonHdr, `{"refreshToken":"`+tok.RefreshToken+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh #1: got %d, want 200", rec.Code)
	}
	var t2 tokenResp
	mustJSON(t, rec, &t2)

	// вторая вкладка предъявляет тот же токен сразу после ротации
	rec = req(t, api, http.MethodPost, "/v1/auth/refresh", jsonHdr, `{"refreshToken":"`+tok.RefreshToken+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh в grace-окне: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	// обе ветки остаются рабочими
	rec = req(t, api, http.MethodPost, "/v1/auth/refresh", jsonHdr, `{"refreshToken":"`+t2.RefreshToken+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ветка t2 после grace: got %d, want 200", rec.Code)
	}
}

// Удаление аккаунта: 204, refresh отозван, данные недоступны.
func TestDeleteMe(t *testing.T) {
	api, _ := newTestAPI(t)
	uid, tok := exchangeUser(t, api,
		`{"provider":"google","subject":"g-del","email":"del@x.com","emailVerified":true}`)

	rec := do(t, api, http.MethodDelete, "/v1/me", uid, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /v1/me: got %d, want 204 (%s)", rec.Code, rec.Body.String())
	}
	rec = req(t, api, http.MethodPost, "/v1/auth/refresh", jsonHdr, `{"refreshToken":"`+tok.RefreshToken+`"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("refresh после удаления аккаунта: got %d, want 401", rec.Code)
	}
	rec = do(t, api, http.MethodGet, "/v1/me", uid, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /v1/me после удаления: got %d, want 404", rec.Code)
	}
}
