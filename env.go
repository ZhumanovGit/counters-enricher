// env.go — загрузка настроек отправки письма из файла .env и окружения.
//
// Формат .env: строки KEY=VALUE. Пустые строки и строки, начинающиеся
// с «#», пропускаются; допустим необязательный префикс «export»; значение
// может быть в одинарных или двойных кавычках; «#» после пробела начинает
// комментарий в конце строки (внутри кавычек «#» — часть значения).
// Переменные, уже заданные в окружении, файл не перебивает.
package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// loadDotEnv читает файл .env и задаёт переменные, которых ещё нет
// в окружении. Отсутствие файла — не ошибка.
func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("не удалось открыть %s: %w", path, err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for lineNo := 1; sc.Scan(); lineNo++ {
		line := sc.Text()
		if lineNo == 1 {
			line = strings.TrimPrefix(line, "\uFEFF") // BOM первой строки
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, rest, found := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return fmt.Errorf("%s: строка %d без «КЛЮЧ=ЗНАЧЕНИЕ»: %q", path, lineNo, line)
		}
		value := parseValue(strings.TrimSpace(rest))
		// реальное окружение имеет приоритет над файлом
		if os.Getenv(key) == "" {
			if err := os.Setenv(key, value); err != nil {
				return fmt.Errorf("%s: не удалось задать %s: %w", path, key, err)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("не удалось прочитать %s: %w", path, err)
	}
	return nil
}

// parseValue разбирает правую часть «KEY=VALUE»: снимает кавычки
// (внутри них «#» не начинает комментарий) и отрезает хвостовой
// комментарий вида « # …».
func parseValue(s string) string {
	if s == "" {
		return s
	}
	if q := s[0]; q == '\'' || q == '"' {
		if end := strings.Index(s[1:], string(q)); end >= 0 {
			return s[1 : 1+end]
		}
		// незакрытая кавычка — считаем её частью значения
		return s
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

// mailConfig — собранные и проверенные настройки отправки письма.
type mailConfig struct {
	host     string // SMTP_HOST
	port     string // SMTP_PORT
	user     string // SMTP_USER — ящик, с которого уходит письмо
	pass     string // SMTP_PASS — пароль приложения Яндекса
	fromName string // MAIL_FROM_NAME — необязательное имя отправителя
	to       string // MAIL_TO — получатель
}

// envRequired возвращает непустое значение переменной окружения или ошибку.
func envRequired(key string) (string, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return "", fmt.Errorf("не задана переменная %s — заполните .env (шаблон: .env.example)", key)
	}
	return v, nil
}

// envOr возвращает значение переменной окружения или defaultValue.
func envOr(key, defaultValue string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return defaultValue
}

// loadMailConfig собирает настройки SMTP из окружения (вызывать после
// loadDotEnv) и проверяет их.
func loadMailConfig() (mailConfig, error) {
	cfg := mailConfig{
		host:     envOr("SMTP_HOST", "smtp.yandex.ru"),
		port:     envOr("SMTP_PORT", "465"),
		fromName: envOr("MAIL_FROM_NAME", ""),
	}
	var err error
	if cfg.user, err = envRequired("SMTP_USER"); err != nil {
		return cfg, err
	}
	if cfg.pass, err = envRequired("SMTP_PASS"); err != nil {
		return cfg, err
	}
	if cfg.to, err = envRequired("MAIL_TO"); err != nil {
		return cfg, err
	}
	if !strings.Contains(cfg.user, "@") {
		return cfg, fmt.Errorf("SMTP_USER должен быть полным адресом почты (с «@»), сейчас: %q", cfg.user)
	}
	if !strings.Contains(cfg.to, "@") {
		return cfg, fmt.Errorf("MAIL_TO должен быть полным адресом почты (с «@»), сейчас: %q", cfg.to)
	}
	if _, err := strconv.Atoi(cfg.port); err != nil {
		return cfg, fmt.Errorf("SMTP_PORT должен быть числом, сейчас: %q", cfg.port)
	}
	return cfg, nil
}
