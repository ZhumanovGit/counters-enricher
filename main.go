// counters-enricher — добавляет в Excel-файл со счётчиками воды новый
// месячный лист: копию последнего листа с подставленными показаниями —
// и отправляет файл письмом (SMTP, настройки в .env).
//
// Пример:
//
//	counters-enricher -file "Счетчики.xlsx" -hot 815 -cold 840
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// monthNames — полные названия месяцев с заглавной буквы, в том же стиле,
// как названы последние листы в файле («Июль 26», «Октябрь 26»).
var monthNames = [12]string{
	"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь",
	"Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь",
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Ошибка:", err)
		os.Exit(1)
	}
}

func run() error {
	file := flag.String("file", "", "путь к Excel-файлу со счётчиками (обязательный)")
	hot := flag.String("hot", "", "показание ГОРЯЧЕЙ воды на конец периода (обязательное)")
	cold := flag.String("cold", "", "показание ХОЛОДНОЙ воды на конец периода (обязательное)")
	date := flag.String("date", "", "месяц показаний: 2026-11 или 2026-11-21 (по умолчанию — текущий месяц)")
	out := flag.String("out", "", "куда записать результат (по умолчанию — править файл на месте, оригинал сохраняется как *.bak)")
	mode := flag.String("mode", "both", "что делать: both — править файл и отправить письмо (по умолчанию); edit — только править файл; send — только отправить письмо с текущим файлом")
	templateFile := flag.String("template", "шаблон.xlsx", "файл-шаблон: из него создаётся Excel-файл, если указанного в -file ещё не существует")
	hotStart := flag.String("hot-start", "", "показание ГОРЯЧЕЙ воды на начало периода (по умолчанию — берётся с предыдущего листа)")
	coldStart := flag.String("cold-start", "", "показание ХОЛОДНОЙ воды на начало периода (по умолчанию — берётся с предыдущего листа)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Добавляет в файл со счётчиками воды новый месячный лист и отправляет его письмом (настройки почты — в .env, шаблоны: шаблон-письма.txt и шаблон.xlsx).\n\n")
		fmt.Fprintf(flag.CommandLine.Output(), "Примеры:\n")
		fmt.Fprintf(flag.CommandLine.Output(), "  %s -file \"Счетчики.xlsx\" -hot 815 -cold 840  # правка + письмо\n", os.Args[0])
		fmt.Fprintf(flag.CommandLine.Output(), "  %s -file \"Счетчики.xlsx\" -mode send           # только письмо\n", os.Args[0])
		fmt.Fprintf(flag.CommandLine.Output(), "  %s -file \"Новый.xlsx\" -hot 120 -cold 145 -hot-start 114 -cold-start 140  # первый месяц на новом файле (создастся из шаблона)\n\nФлаги:\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()

	switch *mode {
	case "both", "edit", "send":
	default:
		flag.Usage()
		return fmt.Errorf("неизвестный режим %q, допустимо: both, edit, send", *mode)
	}
	if *file == "" {
		flag.Usage()
		return fmt.Errorf("укажите файл через -file")
	}
	if *mode == "send" {
		var unused []string
		for _, p := range []struct{ name, val string }{
			{"-hot", *hot}, {"-cold", *cold}, {"-date", *date}, {"-out", *out},
			{"-hot-start", *hotStart}, {"-cold-start", *coldStart},
		} {
			if p.val != "" {
				unused = append(unused, p.name)
			}
		}
		if len(unused) > 0 {
			return fmt.Errorf("в режиме -mode send файл не правится, флаг(и) %s не используются", strings.Join(unused, ", "))
		}
	}

	if err := loadDotEnv(".env"); err != nil {
		return err
	}
	var cfg mailConfig
	if *mode != "edit" {
		// креды проверяем до правки файла: без них не должно остаться
		// наполовину обновлённого файла или лишнего *.bak
		var err error
		cfg, err = loadMailConfig()
		if err != nil {
			return err
		}
	}

	var hotVal, coldVal float64
	var hotStartVal, coldStartVal *float64
	var year, month int
	if *mode != "send" {
		var err error
		hotVal, err = parseReading(*hot, "-hot (горячая вода)")
		if err != nil {
			return err
		}
		coldVal, err = parseReading(*cold, "-cold (холодная вода)")
		if err != nil {
			return err
		}
		if *hotStart != "" {
			v, err := parseReading(*hotStart, "-hot-start (горячая вода на начало)")
			if err != nil {
				return err
			}
			hotStartVal = &v
		}
		if *coldStart != "" {
			v, err := parseReading(*coldStart, "-cold-start (холодная вода на начало)")
			if err != nil {
				return err
			}
			coldStartVal = &v
		}

		year, month = time.Now().Year(), int(time.Now().Month())
		if *date != "" {
			year, month, err = parseMonth(*date)
			if err != nil {
				return err
			}
		}
	}

	edit := editParams{
		file:         *file,
		out:          *out,
		hotEnd:       hotVal,
		coldEnd:      coldVal,
		hotStart:     hotStartVal,
		coldStart:    coldStartVal,
		year:         year,
		month:        month,
		templatePath: *templateFile,
	}

	switch *mode {
	case "edit":
		if _, _, err := runEdit(edit); err != nil {
			return err
		}
	case "send":
		mt, err := loadMailTemplate(mailTemplateFile, "send")
		if err != nil {
			return err
		}
		// в send нет ни месяца, ни показаний: зануляем их плейсхолдеры
		mt = mt.fill(map[string]string{
			"{месяц}": "", "{год}": "", "{холодная}": "", "{горячая}": "",
			"{файл}": filepath.Base(*file),
		})
		if err := sendMail(cfg, mt.subject, mt.body, *file); err != nil {
			return err
		}
		fmt.Printf("Письмо отправлено: %s → %s\n", *file, cfg.to)
	case "both":
		_, outPath, err := runEdit(edit)
		if err != nil {
			return err
		}
		mt, err := loadMailTemplate(mailTemplateFile, "both")
		if err != nil {
			return err
		}
		mt = mt.fill(map[string]string{
			"{месяц}":    strings.ToLower(monthNames[month-1]),
			"{год}":      strconv.Itoa(year),
			"{холодная}": formatNum(coldVal),
			"{горячая}":  formatNum(hotVal),
			"{файл}":     filepath.Base(outPath),
		})
		if err := sendMail(cfg, mt.subject, mt.body, outPath); err != nil {
			// файл уже сохранён — не теряем результат правки
			return fmt.Errorf("файл %s обновлён, но письмо отправить не удалось: %w", outPath, err)
		}
		fmt.Printf("  Письмо:     отправлено на %s\n", cfg.to)
	}
	return nil
}

// editParams — параметры правки Excel-файла.
type editParams struct {
	file         string   // какой файл править
	out          string   // куда записать результат (пусто — править на месте)
	hotEnd       float64  // показание горячей воды на конец периода
	coldEnd      float64  // показание холодной воды на конец периода
	hotStart     *float64 // показание горячей воды на начало; nil — с прошлого листа
	coldStart    *float64 // показание холодной воды на начало; nil — с прошлого листа
	year         int
	month        int
	templatePath string // файл-шаблон: из него создаётся файл, которого ещё нет
}

// runEdit добавляет месячный лист с показаниями в файл и сохраняет его.
// Если файла ещё нет, он создаётся из шаблона (editParams.templatePath).
// Печатает итог; возвращает сводку по листу и путь записанного файла.
func runEdit(p editParams) (*sheetSummary, string, error) {
	monthName := monthNames[p.month-1]
	sheetName := fmt.Sprintf("%s %d", monthName, p.year%100)

	if _, err := os.Stat(p.file); err != nil {
		if !os.IsNotExist(err) {
			return nil, "", fmt.Errorf("файл %s недоступен: %w", p.file, err)
		}
		// файла нет — создаём его из шаблона
		tplData, terr := os.ReadFile(p.templatePath)
		if terr != nil {
			if os.IsNotExist(terr) {
				return nil, "", fmt.Errorf("файл %s не существует, а шаблон %s не найден — положите шаблон рядом или укажите его через -template", p.file, p.templatePath)
			}
			return nil, "", fmt.Errorf("не удалось прочитать шаблон %s: %w", p.templatePath, terr)
		}
		if err := os.WriteFile(p.file, tplData, 0o644); err != nil {
			return nil, "", fmt.Errorf("не удалось создать %s из шаблона %s: %w", p.file, p.templatePath, err)
		}
		fmt.Printf("Файл создан из шаблона: %s\n", p.templatePath)
	}

	doc, err := loadXLSX(p.file)
	if err != nil {
		return nil, "", err
	}
	summary, err := doc.addMonthSheet(addMonthSheetParams{
		coldEnd:   p.coldEnd,
		hotEnd:    p.hotEnd,
		coldStart: p.coldStart,
		hotStart:  p.hotStart,
		monthName: monthName,
		year:      p.year,
		sheetName: sheetName,
	})
	if err != nil {
		return nil, "", err
	}

	outPath := p.out
	if outPath == "" {
		outPath = p.file
	}
	var backup string
	if outPath == p.file {
		// правим на месте: сначала убираем оригинал в резервную копию
		backup = p.file + ".bak"
		if err := os.Rename(p.file, backup); err != nil {
			return nil, "", fmt.Errorf("не удалось создать резервную копию %s: %w", backup, err)
		}
		if err := doc.saveTo(outPath); err != nil {
			// пытаемся вернуть оригинал на место
			if restoreErr := os.Rename(backup, p.file); restoreErr == nil {
				return nil, "", fmt.Errorf("%w (резервная копия восстановлена на место)", err)
			}
			return nil, "", fmt.Errorf("%w (оригинал файла остался в %s)", err, backup)
		}
	} else {
		if err := doc.saveTo(outPath); err != nil {
			return nil, "", err
		}
	}

	warnIfNegative("холодная вода", summary.coldStart, summary.coldEnd)
	warnIfNegative("горячая вода", summary.hotStart, summary.hotEnd)

	fmt.Printf("Готово.\n")
	fmt.Printf("  Лист:       «%s» (копия «%s»)\n", summary.sheetName, summary.tplName)
	fmt.Printf("  Холодная:   %s → %s (расход %s)\n",
		formatNum(summary.coldStart), formatNum(summary.coldEnd), formatNum(summary.coldEnd-summary.coldStart))
	fmt.Printf("  Горячая:    %s → %s (расход %s)\n",
		formatNum(summary.hotStart), formatNum(summary.hotEnd), formatNum(summary.hotEnd-summary.hotStart))
	fmt.Printf("  Месяц:      %s %d\n", monthName, p.year)
	if backup != "" {
		fmt.Printf("  Резервная копия: %s\n", backup)
	}
	fmt.Printf("  Файл:       %s\n", outPath)
	return summary, outPath, nil
}

// parseReading разбирает показание: допускает запятую как десятичный разделитель.
func parseReading(s, what string) (float64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", "."))
	if s == "" {
		return 0, fmt.Errorf("не указано значение %s", what)
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("значение %s не похоже на число: %q", what, s)
	}
	return v, nil
}

// parseMonth разбирает "2026-11" или "2026-11-21".
func parseMonth(s string) (int, int, error) {
	for _, layout := range []string{"2006-01", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Year(), int(t.Month()), nil
		}
	}
	return 0, 0, fmt.Errorf("не удалось разобрать дату %q, ждётся формат 2026-11 или 2026-11-21", s)
}

func warnIfNegative(what string, start, end float64) {
	if end < start {
		fmt.Fprintf(os.Stderr, "Предупреждение: конечное показание (%s: %s) меньше начального (%s) — расход будет отрицательным.\n",
			what, formatNum(end), formatNum(start))
	}
}

func formatNum(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
