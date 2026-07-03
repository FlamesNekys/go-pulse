package auth

import (
	"encoding/hex"
	"net/url"
	"testing"
	"time"
)

func signInitData(botToken string, fields map[string]string) string {
	pairs := make([]string, 0, len(fields))
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sortStrings(keys)
	for _, k := range keys {
		pairs = append(pairs, k+"="+fields[k])
	}
	dcs := joinNL(pairs)
	secret := hmacSHA256([]byte("WebAppData"), []byte(botToken))
	h := hex.EncodeToString(hmacSHA256(secret, []byte(dcs)))
	v := url.Values{}
	for k, val := range fields {
		v.Set(k, val)
	}
	v.Set("hash", h)
	return v.Encode()
}

func TestVerifyInitData(t *testing.T) {
	const bot = "123:ABC"
	now := time.Now().Unix()
	fields := map[string]string{
		"auth_date": itoa(now),
		"user":      `{"id":42, "first_name": "Nik"}`,
	}
	initData := signInitData(bot, fields)

	u, err := VerifyInitData(initData, bot, time.Hour)
	if err != nil {
		t.Fatalf("valid initData rejected: %v", err)
	}
	if u.ID != 42 {
		t.Fatalf("user id = %d, want 42", u.ID)
	}

	// подделка подписи чужим ботом должна отвергаться
	if _, err := VerifyInitData(initData, "999:XYZ", time.Hour); err == nil {
		t.Fatal("initData with wrong bot token accepted")
	}
}

// helpers, чтобы тест не тянул strings/sort в основной файл повторно
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := 1; j > 0 && s[j-1] > s[j]; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}

func joinNL(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += "\n"
		}
		out += v
	}
	return out
}
