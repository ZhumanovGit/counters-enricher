// mailtemplate.go — шаблоны писем из файла «шаблон-письма.txt».
//
// Файл состоит из секций «[both]» и «[send]»; строка «Тема: …» внутри
// секции задаёт тему письма, остальные строки — тело. Строки, начинающиеся
// с «#», игнорируются. Вместо плейсхолдеров {месяц}, {год}, {холодная},
// {горячая}, {файл} подставляются значения. Отсутствие файла или секции —
// не ошибка: используются встроенные тексты.
package main

import (
	"fmt"
	"os"
	"strings"
)

// mailTemplateFile — файл с шаблонами писем, ищется в текущей директории.
const mailTemplateFile = "шаблон-письма.txt"

// mailTemplate — тема и тело письма для одного режима.
type mailTemplate struct {
	subject string
	body    string
}

// defaultMailTemplates — встроенные тексты на случай, когда файла
// шаблона нет (или в нём нет нужной секции).
var defaultMailTemplates = map[string]mailTemplate{
	"both": {
		subject: "Показания счётчиков воды",
		body:    "Добрый день!\n\nНаправляю показания счётчиков воды за {месяц} {год} года.",
	},
	"send": {
		subject: "Показания счётчиков воды",
		body:    "Добрый день!\n\nВо вложении файл со счётчиками воды.",
	},
}

// loadMailTemplate возвращает шаблон письма для секции section
// («both» или «send») из файла path. Если файла или секции нет —
// используется встроенный текст.
func loadMailTemplate(path, section string) (mailTemplate, error) {
	fallback := defaultMailTemplates[section]

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fallback, nil
		}
		return mailTemplate{}, fmt.Errorf("не удалось прочитать %s: %w", path, err)
	}

	type rawSection struct {
		subject     string
		haveSubject bool
		lines       []string
	}
	sections := map[string]*rawSection{}
	var cur *rawSection

	for lineNo, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		trimmed = strings.TrimPrefix(trimmed, "\uFEFF") // BOM первой строки
		if trimmed == "" && cur == nil {
			continue // пустые строки до первой секции не нужны
		}
		if trimmed != "" && strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			name := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			if name == "" {
				return mailTemplate{}, fmt.Errorf("%s: строка %d: пустое имя секции", mailTemplateFile, lineNo+1)
			}
			cur = &rawSection{}
			sections[name] = cur
			continue
		}
		if cur == nil {
			continue // комментарии и прочее до первой секции
		}
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !cur.haveSubject {
			if low := strings.ToLower(trimmed); strings.HasPrefix(low, "тема:") {
				cur.subject = strings.TrimSpace(trimmed[len("тема:"):])
				cur.haveSubject = true
				continue
			}
		}
		cur.lines = append(cur.lines, line)
	}

	if mt, ok := sections[section]; ok {
		if !mt.haveSubject {
			return mailTemplate{}, fmt.Errorf("%s: в секции [%s] нет строки «Тема:»", mailTemplateFile, section)
		}
		return mailTemplate{
			subject: mt.subject,
			body:    strings.TrimSpace(strings.Join(mt.lines, "\n")),
		}, nil
	}
	// секции нет — встроенный текст
	return fallback, nil
}

// fill подставляет значения vars вместо плейсхолдеров {…} в тему и тело.
func (t mailTemplate) fill(vars map[string]string) mailTemplate {
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, k, v)
	}
	r := strings.NewReplacer(pairs...)
	return mailTemplate{subject: r.Replace(t.subject), body: r.Replace(t.body)}
}
