package telegram

import "testing"

// каждый ключ каталога обязан иметь непустые EN и RU (parity, EN — источник истины)
// и присутствовать в карте (полнота: ни один объявленный msgKey не забыт).
func TestMessagesParity(t *testing.T) {
	for key, forms := range messages {
		if forms[LangEN] == "" {
			t.Errorf("key %d: missing EN", key)
		}
		if forms[LangRU] == "" {
			t.Errorf("key %d: missing RU", key)
		}
	}
	for k := msgKey(0); k < keyCount; k++ {
		if _, ok := messages[k]; !ok {
			t.Errorf("key %d declared but absent from messages map", k)
		}
	}
}

func TestResolveLang(t *testing.T) {
	cases := map[string]Lang{
		"ru":    LangRU,
		"ru-RU": LangRU,
		"RU":    LangRU,
		"  ru ": LangRU,
		"en":    LangEN,
		"en-US": LangEN,
		"":      LangEN,
		"de":    LangEN,
	}
	for code, want := range cases {
		if got := resolveLang(code); got != want {
			t.Errorf("resolveLang(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestTrFormatting(t *testing.T) {
	if got := tr(LangEN, keyTodaySummary, 3, 5); got != "Done: 3 of 5" {
		t.Errorf("EN summary = %q", got)
	}
	if got := tr(LangRU, keyTodaySummary, 3, 5); got != "Сделано: 3 из 5" {
		t.Errorf("RU summary = %q", got)
	}
	// неизвестный язык падает на EN
	if got := tr(Lang("de"), keyToggleDone); got != "Beat logged 🔥" {
		t.Errorf("fallback = %q", got)
	}
}
