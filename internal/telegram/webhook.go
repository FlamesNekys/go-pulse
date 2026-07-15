package telegram

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"time"
)

// ServeWebhook поднимает HTTP-сервер приёма апдейтов в webhook-режиме и блокирует
// до отмены ctx. В long-polling-режиме (bot.wh == nil) — no-op.
//
// TLS терминирует ingress/LB, поэтому слушаем обычный HTTP. Аутентичность
// апдейта проверяем сами: constant-time сравнение X-Telegram-Bot-Api-Secret-Token
// (иначе 403) — до передачи телу в telebot. Отдельный /healthz для проб k8s
// секрет не требует. Регистрацию webhook и чтение канала апдейтов делает
// telebot (bot.Start → wh.Poll), поэтому запускать ПОСЛЕ go bot.Start().
func (bot *Bot) ServeWebhook(ctx context.Context) error {
	if bot.wh == nil {
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	secret := []byte(bot.whSecret)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if len(secret) > 0 {
			got := []byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"))
			if subtle.ConstantTimeCompare(got, secret) != 1 {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		bot.wh.ServeHTTP(w, r) // кладёт апдейт в канал telebot
	})

	srv := &http.Server{
		Addr:              bot.whAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go bot.verifyWebhook(ctx)

	errCh := make(chan error, 1)
	go func() {
		bot.log.InfoContext(ctx, "tg webhook http listening", "addr", bot.whAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}

// verifyWebhook через getWebhookInfo подтверждает регистрацию (best-practice):
// логирует зависшие апдейты и последнюю ошибку доставки от Telegram.
func (bot *Bot) verifyWebhook(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(3 * time.Second):
	}
	info, err := bot.b.Webhook()
	if err != nil {
		bot.log.WarnContext(ctx, "tg getWebhookInfo", "err", err)
		return
	}
	bot.log.InfoContext(ctx, "tg webhook registered",
		"pending", info.PendingUpdates, "last_error", info.ErrorMessage)
}
