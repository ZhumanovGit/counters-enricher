package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMailTemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tpl.txt")
	content := "# комментарий\n" +
		"[both]\n" +
		"Тема: Тема для обоих\n" +
		"\n" +
		"Привет, {месяц} {год}!\n" +
		"Холодная: {холодная}\n" +
		"\n" +
		"[send]\n" +
		"тема: нижний регистр тоже тема\n" +
		"Тело сенд\n" +
		"# комментарий внутри тела\n" +
		"Вторая строка\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	both, err := loadMailTemplate(path, "both")
	if err != nil {
		t.Fatalf("loadMailTemplate(both): %v", err)
	}
	if both.subject != "Тема для обоих" {
		t.Errorf("subject = %q, хотим %q", both.subject, "Тема для обоих")
	}
	if want := "Привет, {месяц} {год}!\nХолодная: {холодная}"; both.body != want {
		t.Errorf("body = %q, хотим %q", both.body, want)
	}

	send, err := loadMailTemplate(path, "send")
	if err != nil {
		t.Fatalf("loadMailTemplate(send): %v", err)
	}
	if send.subject != "нижний регистр тоже тема" {
		t.Errorf("subject = %q, хотим тему в нижнем регистре", send.subject)
	}
	if want := "Тело сенд\nВторая строка"; send.body != want {
		t.Errorf("body = %q, хотим %q", send.body, want)
	}
}

func TestLoadMailTemplateDefaults(t *testing.T) {
	// файла нет — встроенный дефолт
	mt, err := loadMailTemplate(filepath.Join(t.TempDir(), "нет-такого"), "both")
	if err != nil {
		t.Fatalf("отсутствие файла не должно быть ошибкой: %v", err)
	}
	if mt != defaultMailTemplates["both"] {
		t.Errorf("без файла хотим встроенный шаблон, получено %+v", mt)
	}

	// секции send в файле нет — тоже дефолт
	path := filepath.Join(t.TempDir(), "tpl.txt")
	if err := os.WriteFile(path, []byte("[both]\nТема: только оба\nТело\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mt, err = loadMailTemplate(path, "send")
	if err != nil {
		t.Fatalf("отсутствие секции не должно быть ошибкой: %v", err)
	}
	if mt != defaultMailTemplates["send"] {
		t.Errorf("без секции хотим встроенный шаблон, получено %+v", mt)
	}
}

func TestLoadMailTemplateNoSubject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tpl.txt")
	if err := os.WriteFile(path, []byte("[both]\nПросто тело без темы\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadMailTemplate(path, "both"); err == nil {
		t.Error("секция без строки «Тема:» должна давать ошибку")
	}
}

func TestMailTemplateFill(t *testing.T) {
	mt := mailTemplate{
		subject: "Показания за {месяц} {год}",
		body:    "Х: {холодная}, Г: {горячая}, файл: {файл}",
	}
	got := mt.fill(map[string]string{
		"{месяц}": "ноябрь", "{год}": "2026",
		"{холодная}": "834", "{горячая}": "811", "{файл}": "Счетчики.xlsx",
	})
	if got.subject != "Показания за ноябрь 2026" {
		t.Errorf("subject = %q", got.subject)
	}
	if want := "Х: 834, Г: 811, файл: Счетчики.xlsx"; got.body != want {
		t.Errorf("body = %q, хотим %q", got.body, want)
	}
}
