package main

import (
	"encoding/base64"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestWrap76(t *testing.T) {
	s := strings.Repeat("ab", 100) // 200 символов
	lines := strings.Split(wrap76(s), "\r\n")
	if len(lines) != 3 {
		t.Fatalf("200 символов = 3 строки, получено %d", len(lines))
	}
	if lines[0] != s[:76] || lines[1] != s[76:152] || lines[2] != s[152:] {
		t.Error("содержимое строк искажено")
	}
	if got := wrap76(""); got != "" {
		t.Errorf("wrap76(\"\") = %q, хотим пусто", got)
	}
}

func TestParseValue(t *testing.T) {
	for in, want := range map[string]string{
		`"значение # с решёткой"`: "значение # с решёткой",
		`'одинарные'`:             "одинарные",
		`простой # комментарий`:   "простой",
		`пароль#без_пробела`:      "пароль#без_пробела",
		`"незакрытая`:             `"незакрытая`,
		``:                        ``,
	} {
		if got := parseValue(in); got != want {
			t.Errorf("parseValue(%q) = %q, хотим %q", in, got, want)
		}
	}
}

func TestBuildMessage(t *testing.T) {
	cfg := mailConfig{
		host: "smtp.yandex.ru", port: "465",
		user: "user@yandex.ru", pass: "секрет",
		fromName: "Тимур", to: "uk@example.ru",
	}
	attach := filepath.Join(t.TempDir(), "Счетчики.xlsx")
	fileData := []byte("FAKE-XLSX-CONTENTS")
	if err := os.WriteFile(attach, fileData, 0o600); err != nil {
		t.Fatal(err)
	}

	const body = "тело письма"
	msg, err := buildMessage(cfg, "Показания счётчиков воды (Ноябрь 26)", body, attach)
	if err != nil {
		t.Fatalf("buildMessage: %v", err)
	}
	s := string(msg)

	for _, head := range []string{
		"From: =?utf-8?",      // кириллическое имя отправителя закодировано (RFC 2047, Q или B)
		"user@yandex.ru>",     // адрес отправителя
		"To: <uk@example.ru>", // получатель
		"Subject: =?utf-8?",   // кириллическая тема закодирована
		"MIME-Version: 1.0",   //
		"Content-Type: multipart/mixed; boundary=",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Type: " + xlsxMimeType,
		"Content-Disposition: attachment; filename=",
		"filename*=utf-8''" + url.PathEscape("Счетчики.xlsx"), // кириллическое имя файла
	} {
		if !strings.Contains(s, head) {
			t.Errorf("в письме нет %q", head)
		}
	}

	// тело и вложение доезжают в base64 без искажений
	if b64 := wrap76(base64.StdEncoding.EncodeToString([]byte(body))); !strings.Contains(s, b64) {
		t.Error("в письме нет закодированного тела")
	}
	if b64 := wrap76(base64.StdEncoding.EncodeToString(fileData)); !strings.Contains(s, b64) {
		t.Error("в письме нет закодированного вложения")
	}

	// все переводы строк — CRLF
	if bare := strings.ReplaceAll(s, "\r\n", ""); strings.Contains(bare, "\n") {
		t.Error("в письме есть перевод строки без CR")
	}

	// границы частей закрывают письмо
	b := regexp.MustCompile(`Content-Type: multipart/mixed; boundary=([^\r\n]+)`).FindStringSubmatch(s)
	if b == nil {
		t.Fatal("не нашли boundary")
	}
	if !strings.Contains(s, "--"+b[1]+"\r\n") || !strings.Contains(s, "--"+b[1]+"--") {
		t.Error("границы multipart не на месте")
	}
}
