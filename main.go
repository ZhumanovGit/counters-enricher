// counters-enricher — добавляет в Excel-файл со счётчиками воды новый
// месячный лист: копию последнего листа с подставленными показаниями.
//
// Пример:
//
//	counters-enricher -file "Счетчики.xlsx" -hot 815 -cold 840
package main

import (
	"flag"
	"fmt"
	"os"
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
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Добавляет в файл со счётчиками воды новый месячный лист.\n\n")
		fmt.Fprintf(flag.CommandLine.Output(), "Пример:\n  %s -file \"Счетчики.xlsx\" -hot 815 -cold 840\n\nФлаги:\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()

	if *file == "" {
		flag.Usage()
		return fmt.Errorf("укажите файл через -file")
	}
	hotVal, err := parseReading(*hot, "-hot (горячая вода)")
	if err != nil {
		return err
	}
	coldVal, err := parseReading(*cold, "-cold (холодная вода)")
	if err != nil {
		return err
	}

	year, month := time.Now().Year(), int(time.Now().Month())
	if *date != "" {
		year, month, err = parseMonth(*date)
		if err != nil {
			return err
		}
	}
	monthName := monthNames[month-1]
	sheetName := fmt.Sprintf("%s %d", monthName, year%100)

	if _, err := os.Stat(*file); err != nil {
		return fmt.Errorf("файл %s недоступен: %w", *file, err)
	}

	doc, err := loadXLSX(*file)
	if err != nil {
		return err
	}
	summary, err := doc.addMonthSheet(addMonthSheetParams{
		coldEnd:   coldVal,
		hotEnd:    hotVal,
		monthName: monthName,
		year:      year,
		sheetName: sheetName,
	})
	if err != nil {
		return err
	}

	outPath := *out
	if outPath == "" {
		outPath = *file
	}
	var backup string
	if outPath == *file {
		// правим на месте: сначала убираем оригинал в резервную копию
		backup = *file + ".bak"
		if err := os.Rename(*file, backup); err != nil {
			return fmt.Errorf("не удалось создать резервную копию %s: %w", backup, err)
		}
		if err := doc.saveTo(outPath); err != nil {
			// пытаемся вернуть оригинал на место
			if restoreErr := os.Rename(backup, *file); restoreErr == nil {
				return fmt.Errorf("%w (резервная копия восстановлена на место)", err)
			}
			return fmt.Errorf("%w (оригинал файла остался в %s)", err, backup)
		}
	} else {
		if err := doc.saveTo(outPath); err != nil {
			return err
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
	fmt.Printf("  Месяц:      %s %d\n", monthName, year)
	if backup != "" {
		fmt.Printf("  Резервная копия: %s\n", backup)
	}
	fmt.Printf("  Файл:       %s\n", outPath)
	return nil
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
