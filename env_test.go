package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	content := "# комментарий\n" +
		"\n" +
		"export A=\"значение с # решёткой\" \n" +
		"B='одинарные кавычки'\n" +
		"C = простой # хвостовой комментарий\n" +
		"D=пароль#без_пробела\n" +
		"E=из файла\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("E", "из окружения") // окружение приоритетнее файла

	if err := loadDotEnv(path); err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}
	for key, want := range map[string]string{
		"A": "значение с # решёткой",
		"B": "одинарные кавычки",
		"C": "простой",
		"D": "пароль#без_пробела",
		"E": "из окружения",
	} {
		if got := os.Getenv(key); got != want {
			t.Errorf("%s = %q, хотим %q", key, got, want)
		}
	}
}

func TestLoadDotEnvNoFile(t *testing.T) {
	if err := loadDotEnv(filepath.Join(t.TempDir(), "нет-такого.env")); err != nil {
		t.Errorf("отсутствие файла не должно быть ошибкой: %v", err)
	}
}

func TestLoadDotEnvBadLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("ЭТОТ_КЛЮЧ_БЕЗ_РАВНО_ТестоваяСтрока\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadDotEnv(path); err == nil {
		t.Error("строка без «=» должна давать ошибку")
	}
}

func TestLoadMailConfig(t *testing.T) {
	t.Setenv("SMTP_USER", "user@yandex.ru")
	t.Setenv("SMTP_PASS", "пароль приложения")
	t.Setenv("MAIL_TO", "uk@example.ru")
	os.Unsetenv("SMTP_HOST")
	os.Unsetenv("SMTP_PORT")

	cfg, err := loadMailConfig()
	if err != nil {
		t.Fatalf("loadMailConfig: %v", err)
	}
	if cfg.host != "smtp.yandex.ru" || cfg.port != "465" {
		t.Errorf("дефолты: host=%q port=%q, хотим smtp.yandex.ru:465", cfg.host, cfg.port)
	}

	t.Setenv("SMTP_PORT", "не число")
	if _, err := loadMailConfig(); err == nil {
		t.Error("нечисловой SMTP_PORT должен давать ошибку")
	}

	t.Setenv("SMTP_PORT", "465")
	t.Setenv("SMTP_USER", "без-собаки")
	if _, err := loadMailConfig(); err == nil {
		t.Error("SMTP_USER без «@» должен давать ошибку")
	}
}
