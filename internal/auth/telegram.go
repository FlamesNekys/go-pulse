package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrBadInitData — initData не прошла проверку подписи/свежести.
var ErrBadInitData = errors.New("auth: invalid telegram initData")

// TelegramUser — минимум, который достаём из проверенной initData.
type TelegramUser struct {
	ID        int64
	Username  string
	FirstName string
}

// VerifyInitData проверяет подпись initData ботом botToken и возвращает user.
// maxAge — окно свежести (напр. 24h): защищает от переигрывания старой initData.
func VerifyInitData(initData, botToken string, maxAge time.Duration) (TelegramUser, error) {
	values, err := url.ParseQuery(initData)
	if err != nil {
		return TelegramUser{}, ErrBadInitData
	}
	got := values.Get("hash")
	if got == "" {
		return TelegramUser{}, ErrBadInitData
	}

	// data_check_string: все пары кроме hash, отсортированные, key=value через \n.
	pairs := make([]string, 0, len(values))
	for k := range values {
		if k == "hash" {
			continue
		}
		pairs = append(pairs, k+"="+values.Get(k))
	}
	sort.Strings(pairs)
	dcs := strings.Join(pairs, "\n")

	secret := hmacSHA256([]byte("WebAppData"), []byte(botToken))
	want := hex.EncodeToString(hmacSHA256(secret, []byte(dcs)))
	if !hmac.Equal([]byte(want), []byte(got)) { // сравнение за постоянное время
		return TelegramUser{}, ErrBadInitData
	}

	// свежесть
	if ts, err := strconv.ParseInt(values.Get("auth_date"), 10, 64); err == nil {
		if time.Since(time.Unix(ts, 0)) > maxAge {
			return TelegramUser{}, fmt.Errorf("%w: stale auth_date", ErrBadInitData)
		}
	}

	return parseTelegramUser(values.Get("user"))
}

func parseTelegramUser(raw string) (TelegramUser, error) {
	if raw == "" {
		return TelegramUser{}, ErrBadInitData
	}
	var u struct {
		ID        int64  `json:"id"`
		Username  string `json:"username"`
		FirstName string `json:"first_name"`
	}
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		return TelegramUser{}, ErrBadInitData
	}
	return TelegramUser{ID: u.ID, Username: u.Username, FirstName: u.FirstName}, nil
}

// WidgetData — поля Telegram Login Widget (веб-флоу входа на сайте, НЕ Mini App).
type WidgetData struct {
	ID        int64
	FirstName string
	LastName  string
	Username  string
	PhotoURL  string
	AuthDate  int64
	Hash      string
}

// VerifyWidget проверяет подпись данных Telegram Login Widget и возвращает user.
// Схема Login Widget ОТЛИЧАЕТСЯ от Mini App: secret = SHA256(botToken)
// (у Mini App — HMAC("WebAppData", botToken)). data_check_string — присутствующие
// пары key=value (кроме hash), отсортированные, через \n. maxAge — окно свежести.
func VerifyWidget(d WidgetData, botToken string, maxAge time.Duration) (TelegramUser, error) {
	if d.Hash == "" || d.ID == 0 {
		return TelegramUser{}, ErrBadInitData
	}
	pairs := []string{
		"auth_date=" + strconv.FormatInt(d.AuthDate, 10),
		"first_name=" + d.FirstName,
		"id=" + strconv.FormatInt(d.ID, 10),
	}
	if d.LastName != "" {
		pairs = append(pairs, "last_name="+d.LastName)
	}
	if d.PhotoURL != "" {
		pairs = append(pairs, "photo_url="+d.PhotoURL)
	}
	if d.Username != "" {
		pairs = append(pairs, "username="+d.Username)
	}
	sort.Strings(pairs)
	dcs := strings.Join(pairs, "\n")

	secret := sha256.Sum256([]byte(botToken))
	want := hex.EncodeToString(hmacSHA256(secret[:], []byte(dcs)))
	if !hmac.Equal([]byte(want), []byte(d.Hash)) { // сравнение за постоянное время
		return TelegramUser{}, ErrBadInitData
	}
	if time.Since(time.Unix(d.AuthDate, 0)) > maxAge {
		return TelegramUser{}, fmt.Errorf("%w: stale auth_date", ErrBadInitData)
	}
	return TelegramUser{ID: d.ID, Username: d.Username, FirstName: d.FirstName}, nil
}

func hmacSHA256(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}
