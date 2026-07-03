package http

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/auth"
	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

const (
	testServiceKey = "svc-test-key"
	testBotToken   = "123456:TEST"
)

var jsonHdr = map[string]string{"Content-Type": "application/json"}

// --- in-memory реализация auth.Store для тестов ---

type fakeAuthStore struct {
	mu     sync.Mutex
	users  map[string]string // provider|subject -> userID
	byHash map[string]*domain.RefreshToken
	byID   map[string]*domain.RefreshToken
}

func newFakeAuthStore() *fakeAuthStore {
	return &fakeAuthStore{
		users:  map[string]string{},
		byHash: map[string]*domain.RefreshToken{},
		byID:   map[string]*domain.RefreshToken{},
	}
}

func (f *fakeAuthStore) UpsertUser(_ context.Context, u domain.User) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := u.Provider + "|" + u.Subject
	if id, ok := f.users[key]; ok {
		return id, nil
	}
	f.users[key] = u.ID
	return u.ID, nil
}

func (f *fakeAuthStore) SaveRefresh(_ context.Context, t domain.RefreshToken) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := t // byHash и byID указывают на один экземпляр — mutate виден отовсюду
	f.byHash[t.TokenHash] = &cp
	f.byID[t.ID] = &cp
	return nil
}

func (f *fakeAuthStore) FindRefresh(_ context.Context, hash string) (domain.RefreshToken, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if rt, ok := f.byHash[hash]; ok {
		return *rt, nil
	}
	return domain.RefreshToken{}, domain.ErrNotFound
}

func (f *fakeAuthStore) MarkUsed(_ context.Context, id string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if rt, ok := f.byID[id]; ok {
		rt.UsedAt = &at
	}
	return nil
}

func (f *fakeAuthStore) RevokeFamily(_ context.Context, familyID string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, rt := range f.byID {
		if rt.FamilyID == familyID && rt.RevokedAt == nil {
			rt.RevokedAt = &at
		}
	}
	return nil
}

func (f *fakeAuthStore) RevokeUser(_ context.Context, userID string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, rt := range f.byID {
		if rt.UserID == userID && rt.RevokedAt == nil {
			rt.RevokedAt = &at
		}
	}
	return nil
}

func (f *fakeAuthStore) RevokeByID(_ context.Context, id string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if rt, ok := f.byID[id]; ok {
		rt.RevokedAt = &at
	}
	return nil
}

// newAuthAPIForTest строит реальный auth.Service на свежей RSA-паре и фейк-сторе.
func newAuthAPIForTest(t *testing.T) *AuthAPI {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	keys, err := auth.NewKeySet("test-kid", string(pemBytes))
	if err != nil {
		t.Fatalf("keyset: %v", err)
	}
	svc := auth.New(newFakeAuthStore(), keys, auth.TokenParams{
		Issuer:     "pulse-auth",
		Audience:   "pulse-api",
		AccessTTL:  5 * time.Minute,
		RefreshTTL: 30 * 24 * time.Hour,
	}, testBotToken)
	return NewAuthAPI(slog.New(slog.DiscardHandler), svc, testServiceKey)
}

// --- HTTP-хелперы ---

func req(t *testing.T, api *API, method, target string, headers map[string]string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, rd)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, r)
	return rec
}

type tokenResp struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
}

func mustJSON(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
}

// --- exchange ---

func TestExchange_BadServiceKey(t *testing.T) {
	api, _ := newTestAPI(t)
	hdr := map[string]string{"Content-Type": "application/json", "X-Service-Key": "wrong"}
	rec := req(t, api, http.MethodPost, "/internal/auth/exchange", hdr, `{"provider":"email","subject":"u@x"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("неверный service-key: got %d, want 401", rec.Code)
	}
}

func TestExchange_MissingFields(t *testing.T) {
	api, _ := newTestAPI(t)
	hdr := map[string]string{"Content-Type": "application/json", "X-Service-Key": testServiceKey}
	rec := req(t, api, http.MethodPost, "/internal/auth/exchange", hdr, `{"provider":"email"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("нет subject: got %d, want 422", rec.Code)
	}
}

// Полный сценарий: exchange → refresh (ротация) → reuse старого звена
// отзывает всю семью (OAuth 2.0 BCP rotation + reuse detection).
func TestExchange_Refresh_ReuseDetection(t *testing.T) {
	api, _ := newTestAPI(t)
	svcHdr := map[string]string{"Content-Type": "application/json", "X-Service-Key": testServiceKey}

	rec := req(t, api, http.MethodPost, "/internal/auth/exchange", svcHdr, `{"provider":"email","subject":"u@x","email":"u@x"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var t1 tokenResp
	mustJSON(t, rec, &t1)
	if t1.AccessToken == "" || t1.RefreshToken == "" {
		t.Fatal("exchange вернул пустые токены")
	}

	// ротация R1 -> R2
	rec = req(t, api, http.MethodPost, "/v1/auth/refresh", jsonHdr, `{"refreshToken":"`+t1.RefreshToken+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh R1: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var t2 tokenResp
	mustJSON(t, rec, &t2)
	if t2.RefreshToken == t1.RefreshToken {
		t.Fatal("refresh не сротировал токен")
	}

	// повторное предъявление R1 → 401 и отзыв всей семьи
	rec = req(t, api, http.MethodPost, "/v1/auth/refresh", jsonHdr, `{"refreshToken":"`+t1.RefreshToken+`"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("reuse R1: got %d, want 401", rec.Code)
	}
	// после отзыва семьи R2 тоже недействителен
	rec = req(t, api, http.MethodPost, "/v1/auth/refresh", jsonHdr, `{"refreshToken":"`+t2.RefreshToken+`"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("R2 после отзыва семьи: got %d, want 401", rec.Code)
	}
}

func TestRefresh_Unknown(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := req(t, api, http.MethodPost, "/v1/auth/refresh", jsonHdr, `{"refreshToken":"nope"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("неизвестный refresh: got %d, want 401", rec.Code)
	}
}

// --- logout ---

func TestLogout_InvalidatesRefresh(t *testing.T) {
	api, _ := newTestAPI(t)
	svcHdr := map[string]string{"Content-Type": "application/json", "X-Service-Key": testServiceKey}
	rec := req(t, api, http.MethodPost, "/internal/auth/exchange", svcHdr, `{"provider":"email","subject":"u@x"}`)
	var tok tokenResp
	mustJSON(t, rec, &tok)

	rec = req(t, api, http.MethodPost, "/v1/auth/logout", jsonHdr, `{"refreshToken":"`+tok.RefreshToken+`"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout: got %d, want 204", rec.Code)
	}
	rec = req(t, api, http.MethodPost, "/v1/auth/refresh", jsonHdr, `{"refreshToken":"`+tok.RefreshToken+`"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("refresh после logout: got %d, want 401", rec.Code)
	}
}

// --- jwks ---

func TestJWKS(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := req(t, api, http.MethodGet, "/.well-known/jwks.json", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("jwks: got %d, want 200", rec.Code)
	}
	var out struct {
		Keys []map[string]string `json:"keys"`
	}
	mustJSON(t, rec, &out)
	if len(out.Keys) != 1 || out.Keys[0]["kid"] != "test-kid" || out.Keys[0]["kty"] != "RSA" {
		t.Fatalf("jwks keys = %+v, want 1 RSA-ключ kid=test-kid", out.Keys)
	}
}

// --- telegram initData ---

func TestTelegram_Invalid(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := req(t, api, http.MethodPost, "/v1/auth/telegram", jsonHdr, `{"initData":"user=%7B%7D&hash=deadbeef"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("битая initData: got %d, want 401", rec.Code)
	}
}

func TestTelegram_Valid(t *testing.T) {
	api, _ := newTestAPI(t)
	initData := signTelegramInitData(testBotToken, map[string]string{
		"auth_date": strconv.FormatInt(time.Now().Unix(), 10),
		"user":      `{"id":42,"first_name":"Nik"}`,
	})
	body, _ := json.Marshal(map[string]string{"initData": initData})
	rec := req(t, api, http.MethodPost, "/v1/auth/telegram", jsonHdr, string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("валидная initData: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var tok tokenResp
	mustJSON(t, rec, &tok)
	if tok.AccessToken == "" || tok.RefreshToken == "" {
		t.Fatal("telegram вернул пустые токены")
	}
}

// signTelegramInitData повторяет алгоритм Telegram (WebAppData) для теста.
// data_check_string строится из СЫРЫХ значений (VerifyInitData декодирует их
// из query перед сверкой), поэтому hash считаем по ним же.
func signTelegramInitData(botToken string, fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+fields[k])
	}
	dcs := strings.Join(pairs, "\n")

	secret := hmacSum([]byte("WebAppData"), []byte(botToken))
	h := hex.EncodeToString(hmacSum(secret, []byte(dcs)))

	v := url.Values{}
	for k, val := range fields {
		v.Set(k, val)
	}
	v.Set("hash", h)
	return v.Encode()
}

func hmacSum(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}
