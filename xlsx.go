package main

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	worksheetRelType     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet"
	calcChainRelType     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/calcChain"
	sharedStringsRelType = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings"

	worksheetContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"
	workbookContentType  = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"
	calcChainContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.calcChain+xml"
)

// xlsxDoc держит содержимое xlsx-архива: части (файлы внутри zip) в исходном
// порядке, плюс разобранные деревья тех частей, которые мы правим.
type xlsxDoc struct {
	path    string
	parts   map[string][]byte
	order   []string
	modTime map[string]time.Time
	edited  map[string]*Node // имя части → корень (#document); сериализуется при сохранении
}

func loadXLSX(filePath string) (*xlsxDoc, error) {
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть %s: %w", filePath, err)
	}
	defer zr.Close()

	d := &xlsxDoc{
		path:    filePath,
		parts:   map[string][]byte{},
		modTime: map[string]time.Time{},
		edited:  map[string]*Node{},
	}
	for _, f := range zr.File {
		if _, dup := d.parts[f.Name]; dup {
			return nil, fmt.Errorf("в архиве дважды встречается запись %q", f.Name)
		}
		data, err := readFileEntry(f)
		if err != nil {
			return nil, err
		}
		d.parts[f.Name] = data
		d.order = append(d.order, f.Name)
		d.modTime[f.Name] = f.Modified
	}
	return d, nil
}

func readFileEntry(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("не удалось прочитать %q: %w", f.Name, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, fmt.Errorf("не удалось прочитать %q: %w", f.Name, err)
	}
	return data, nil
}

// docFor возвращает разобранное дерево части, запоминая его как «правленное»:
// при сохранении эта часть будет пересобрана из дерева.
func (d *xlsxDoc) docFor(part string) (*Node, error) {
	if n, ok := d.edited[part]; ok {
		return n, nil
	}
	raw, ok := d.parts[part]
	if !ok {
		return nil, fmt.Errorf("в файле нет части %s", part)
	}
	n, err := parseXML(raw, part)
	if err != nil {
		return nil, err
	}
	d.edited[part] = n
	return n, nil
}

func relsPathFor(part string) string {
	dir, base := path.Split(part)
	return dir + "_rels/" + base + ".rels"
}

// workbookPart находит часть книги по типу содержимого в [Content_Types].xml.
func (d *xlsxDoc) workbookPart() (string, error) {
	ct, err := d.docFor("[Content_Types].xml")
	if err != nil {
		return "", err
	}
	for _, o := range rootElem(ct).elems() {
		if o.Name.Local != "Override" {
			continue
		}
		if ctType, _ := o.attr("ContentType"); ctType == workbookContentType {
			part, _ := o.attr("PartName")
			return strings.TrimPrefix(part, "/"), nil
		}
	}
	return "", fmt.Errorf("в [Content_Types].xml не найдена книга (sheet.main+xml)")
}

// sheetInfo — запись о листе в workbook.xml и его часть внутри архива.
type sheetInfo struct {
	name    string
	sheetID string
	relID   string
	part    string
}

// sheets возвращает все листы книги в порядке их перечисления.
func (d *xlsxDoc) sheets(wbPart string) ([]sheetInfo, error) {
	wbDoc, err := d.docFor(wbPart)
	if err != nil {
		return nil, err
	}
	sheetsEl := rootElem(wbDoc).child("sheets")
	if sheetsEl == nil {
		return nil, fmt.Errorf("в workbook.xml нет элемента <sheets>")
	}
	relsDoc, err := d.docFor(relsPathFor(wbPart))
	if err != nil {
		return nil, err
	}
	relTarget := map[string]string{} // rId → target
	for _, r := range rootElem(relsDoc).elems() {
		if r.Name.Local != "Relationship" {
			continue
		}
		id, _ := r.attr("Id")
		target, _ := r.attr("Target")
		relTarget[id] = target
	}

	var out []sheetInfo
	for _, s := range sheetsEl.elems() {
		if s.Name.Local != "sheet" {
			continue
		}
		name, _ := s.attr("name")
		sheetID, _ := s.attr("sheetId")
		relID, _ := s.attr("id")
		target, ok := relTarget[relID]
		if !ok {
			return nil, fmt.Errorf("лист %q ссылается на несуществующую связь %s", name, relID)
		}
		part, isAbs := strings.CutPrefix(target, "/")
		if !isAbs {
			part = path.Join(path.Dir(wbPart), target)
		}
		out = append(out, sheetInfo{name: name, sheetID: sheetID, relID: relID, part: part})
	}
	return out, nil
}

// sharedStrings возвращает строки и корень части sharedStrings.
func (d *xlsxDoc) sharedStrings(wbPart string) ([]string, string, *Node, error) {
	relsDoc, err := d.docFor(relsPathFor(wbPart))
	if err != nil {
		return nil, "", nil, err
	}
	var part string
	for _, r := range rootElem(relsDoc).elems() {
		if r.Name.Local != "Relationship" {
			continue
		}
		t, _ := r.attr("Type")
		if t != sharedStringsRelType {
			continue
		}
		target, _ := r.attr("Target")
		p, isAbs := strings.CutPrefix(target, "/")
		if !isAbs {
			p = path.Join(path.Dir(wbPart), target)
		}
		part = p
		break
	}
	if part == "" {
		return nil, "", nil, fmt.Errorf("в книге нет таблицы общих строк (sharedStrings)")
	}
	doc, err := d.docFor(part)
	if err != nil {
		return nil, "", nil, err
	}
	var texts []string
	for _, si := range rootElem(doc).elems() {
		if si.Name.Local == "si" {
			texts = append(texts, si.text())
		}
	}
	return texts, part, doc, nil
}

// ---- разбор ячеек листа ----

var cellRefRe = regexp.MustCompile(`^([A-Z]+)(\d+)$`)

// columnOf извлекает буквы колонки из ссылки вида "AB12".
func columnOf(ref string) string {
	m := cellRefRe.FindStringSubmatch(ref)
	if m == nil {
		return ""
	}
	return m[1]
}

func rowOf(ref string) int {
	m := cellRefRe.FindStringSubmatch(ref)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[2])
	return n
}

// rowCells строит карту «буква колонки → ячейка» для строки.
func rowCells(row *Node) map[string]*Node {
	cells := map[string]*Node{}
	for _, c := range row.elems() {
		if c.Name.Local != "c" {
			continue
		}
		if ref, ok := c.attr("r"); ok {
			cells[columnOf(ref)] = c
		}
	}
	return cells
}

// cellSharedString возвращает индекс в sharedStrings для ячейки t="s".
func cellSharedString(cell *Node) (int, bool) {
	if t, ok := cell.attr("t"); !ok || t != "s" {
		return 0, false
	}
	v := cell.child("v")
	if v == nil {
		return 0, false
	}
	idx, err := strconv.Atoi(strings.TrimSpace(v.text()))
	if err != nil {
		return 0, false
	}
	return idx, true
}

// cellNumber читает числовое значение ячейки (кэш формулы тоже подходит).
func cellNumber(cell *Node) (float64, error) {
	v := cell.child("v")
	if v == nil {
		return 0, fmt.Errorf("в ячейке %s нет значения", cellOrRef(cell))
	}
	s := strings.TrimSpace(v.text())
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("ячейка %s содержит не число: %q", cellOrRef(cell), s)
	}
	return f, nil
}

func cellOrRef(cell *Node) string {
	if ref, ok := cell.attr("r"); ok {
		return ref
	}
	return "?"
}

// setNumber записывает в ячейку число: снимает t и обновляет/создаёт <v>.
func setNumber(cell *Node, value float64) {
	cell.removeAttr("t")
	v := cell.child("v")
	if v == nil {
		v = &Node{Kind: kindElem, Name: xml.Name{Local: "v"}}
		cell.Children = append(cell.Children, v)
		v.parent = cell
	}
	v.setText(formatNumber(value))
}

func formatNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// waterRowInfo — что удалось вычитать из строки «Холодная вода»/«Горячая вода».
type waterRowInfo struct {
	rowNum   int
	start    float64 // показание на начало периода (колонка C)
	end      float64 // показание на конец периода (колонка F)
	label    string
	startRef string
	endRef   string
}

// sheetFacts — значения, вычитанные из листа-шаблона.
type sheetFacts struct {
	cold waterRowInfo
	hot  waterRowInfo

	monthCellRef   string
	yearCellRef    string
	monthName      string
	year           int
	monthIsShared  bool
	monthSharedIdx int
}

// inspectSheet находит в листе строки воды и ячейки месяца/года.
// Основывается на подписях, а не на фиксированных адресах, чтобы не сломаться,
// если лист когда-нибудь сохранят с другой разметкой строк.
func inspectSheet(sheetDoc *Node, sst []string) (*sheetFacts, error) {
	sheetData := rootElem(sheetDoc).child("sheetData")
	if sheetData == nil {
		return nil, fmt.Errorf("в листе нет <sheetData>")
	}

	facts := &sheetFacts{}
	foundCold, foundHot := false, false
	foundZa := false
	for _, row := range sheetData.elems() {
		if row.Name.Local != "row" {
			continue
		}
		cells := rowCells(row)
		// строка с «за» содержит месяц и год
		for _, c := range cells {
			if idx, ok := cellSharedString(c); ok && idx < len(sst) && strings.TrimSpace(sst[idx]) == "за" {
				monthCell, yearCell := cells["F"], cells["G"]
				if monthCell == nil || yearCell == nil {
					return nil, fmt.Errorf("в строке с «за» не найдены ячейки месяца и года")
				}
				ref, _ := monthCell.attr("r")
				facts.monthCellRef = ref
				idx, shared := cellSharedString(monthCell)
				facts.monthIsShared = shared
				facts.monthSharedIdx = idx
				if shared && idx < len(sst) {
					facts.monthName = strings.TrimSpace(sst[idx])
				}
				refY, _ := yearCell.attr("r")
				facts.yearCellRef = refY
				y, err := cellNumber(yearCell)
				if err != nil {
					return nil, fmt.Errorf("не удалось прочитать год: %w", err)
				}
				facts.year = int(y)
				foundZa = true
			}
		}
		if bCell, ok := cells["B"]; ok {
			if idx, ok := cellSharedString(bCell); ok && idx < len(sst) {
				label := sst[idx]
				startCell, endCell := cells["C"], cells["F"]
				if startCell == nil || endCell == nil {
					continue
				}
				kind := ""
				switch {
				case strings.HasPrefix(label, "Холодная"):
					kind = "холодная вода"
				case strings.HasPrefix(label, "Горячая"):
					kind = "горячая вода"
				default:
					continue
				}
				start, err := cellNumber(startCell)
				if err != nil {
					return nil, fmt.Errorf("строка %q: %w", kind, err)
				}
				end, err := cellNumber(endCell)
				if err != nil {
					return nil, fmt.Errorf("строка %q: %w", kind, err)
				}
				sr, _ := startCell.attr("r")
				er, _ := endCell.attr("r")
				info := waterRowInfo{
					rowNum:   rowOf(sr),
					start:    start,
					end:      end,
					label:    kind,
					startRef: sr,
					endRef:   er,
				}
				if kind == "холодная вода" {
					facts.cold = info
					foundCold = true
				} else {
					facts.hot = info
					foundHot = true
				}
			}
		}
	}
	if !foundCold || !foundHot {
		return nil, fmt.Errorf("не удалось найти строки «Холодная вода»/«Горячая вода» — лист не похож на лист с показаниями")
	}
	if !foundZa {
		return nil, fmt.Errorf("не удалось найти строку с месяцем и годом («за ...») — лист не похож на лист с показаниями")
	}
	return facts, nil
}

// addMonthSheetParams — параметры нового месячного листа.
type addMonthSheetParams struct {
	coldEnd   float64  // показание холодной воды на конец периода
	hotEnd    float64  // показание горячей воды на конец периода
	coldStart *float64 // показание холодной воды на начало; nil — взять с прошлого листа
	hotStart  *float64 // показание горячей воды на начало; nil — взять с прошлого листа
	monthName string   // «Ноябрь»
	year      int
	sheetName string // «Ноябрь 26»
}

// sheetSummary — итог добавления листа, для вывода пользователю.
type sheetSummary struct {
	sheetName    string
	tplName      string
	coldStart    float64
	coldEnd      float64
	hotStart     float64
	hotEnd       float64
	wroteInPlace bool
}

// addMonthSheet клонирует последний лист книги, подставляет показания,
// месяц/год и регистрирует новый лист в workbook.xml, rels и [Content_Types].xml.
func (d *xlsxDoc) addMonthSheet(p addMonthSheetParams) (*sheetSummary, error) {
	wbPart, err := d.workbookPart()
	if err != nil {
		return nil, err
	}
	sheets, err := d.sheets(wbPart)
	if err != nil {
		return nil, err
	}
	if len(sheets) == 0 {
		return nil, fmt.Errorf("в книге нет ни одного листа")
	}

	// имя не должно повторяться
	for _, s := range sheets {
		if s.name == p.sheetName {
			return nil, fmt.Errorf("лист %q уже существует (листы: %s)",
				p.sheetName, strings.Join(sheetNames(sheets), ", "))
		}
	}

	// шаблон — последний лист книги
	tpl := sheets[len(sheets)-1]
	tplRaw, ok := d.parts[tpl.part]
	if !ok {
		return nil, fmt.Errorf("в архиве нет части листа %q (%s)", tpl.name, tpl.part)
	}
	tplDoc, err := parseXML(tplRaw, tpl.part)
	if err != nil {
		return nil, err
	}

	sst, _, sstDoc, err := d.sharedStrings(wbPart)
	if err != nil {
		return nil, err
	}
	facts, err := inspectSheet(tplDoc, sst)
	if err != nil {
		return nil, fmt.Errorf("лист %q: %w", tpl.name, err)
	}

	// собираем новый лист
	newSheetDoc := cloneNode(tplDoc)

	// 1. показания воды: начало — с предыдущего листа или явно заданное,
	//    конец — из аргументов
	coldStart := facts.cold.end
	if p.coldStart != nil {
		coldStart = *p.coldStart
	}
	hotStart := facts.hot.end
	if p.hotStart != nil {
		hotStart = *p.hotStart
	}
	refs := map[string]float64{
		facts.cold.startRef: coldStart, // C8 := F8 прошлого месяца
		facts.cold.endRef:   p.coldEnd,
		facts.hot.startRef:  hotStart, // C9 := F9 прошлого месяца
		facts.hot.endRef:    p.hotEnd,
	}
	if err := setRefs(newSheetDoc, refs); err != nil {
		return nil, err
	}

	// 2. месяц и год в строке «за ...»
	monthIdx := -1
	if facts.monthIsShared {
		// добавляем название месяца в sharedStrings и указываем индекс
		monthIdx = len(sst)
		si := &Node{Kind: kindElem, Name: xml.Name{Local: "si"}}
		t := &Node{Kind: kindElem, Name: xml.Name{Local: "t"}}
		t.setText(p.monthName)
		si.Children = append(si.Children, t)
		rootElem(sstDoc).Children = append(rootElem(sstDoc).Children, si)
		si.parent = rootElem(sstDoc)
		bumpAttr(rootElem(sstDoc), "count", 1)
		bumpAttr(rootElem(sstDoc), "uniqueCount", 1)
	}
	if err := setMonthYear(newSheetDoc, facts, p, monthIdx); err != nil {
		return nil, err
	}

	// 3. снимаем tabSelected, чтобы книга не открывалась на новом листе
	if sv := rootElem(newSheetDoc).childByPath("sheetViews", "sheetView"); sv != nil {
		sv.removeAttr("tabSelected")
	}

	// 4. регистрируем лист в книге
	newPart, err := d.nextWorksheetPart()
	if err != nil {
		return nil, err
	}
	d.parts[newPart] = newSheetDoc.encodeDoc()
	d.order = append(d.order, newPart)
	d.modTime[newPart] = time.Now()

	wbDoc, err := d.docFor(wbPart)
	if err != nil {
		return nil, err
	}
	sheetsEl := rootElem(wbDoc).child("sheets")

	newSheetID, err := nextNumeric(sheets, func(s sheetInfo) string { return s.sheetID })
	if err != nil {
		return nil, fmt.Errorf("не удалось определить новый sheetId: %w", err)
	}
	relsPart := relsPathFor(wbPart)
	relsDoc, err := d.docFor(relsPart)
	if err != nil {
		return nil, err
	}
	newRelID, err := nextRelID(relsDoc)
	if err != nil {
		return nil, err
	}

	sheetEl := &Node{Kind: kindElem, Name: xml.Name{Local: "sheet"}, Attrs: []xml.Attr{
		{Name: xml.Name{Local: "name"}, Value: p.sheetName},
		{Name: xml.Name{Local: "sheetId"}, Value: strconv.Itoa(newSheetID)},
		{Name: xml.Name{Space: "r", Local: "id"}, Value: newRelID},
	}}
	sheetsEl.Children = append(sheetsEl.Children, sheetEl)
	sheetEl.parent = sheetsEl

	relEl := &Node{Kind: kindElem, Name: xml.Name{Local: "Relationship"}, Attrs: []xml.Attr{
		{Name: xml.Name{Local: "Id"}, Value: newRelID},
		{Name: xml.Name{Local: "Type"}, Value: worksheetRelType},
		{Name: xml.Name{Local: "Target"}, Value: strings.TrimPrefix(newPart, path.Dir(wbPart)+"/")},
	}}
	relsRoot := rootElem(relsDoc)
	relsRoot.Children = append(relsRoot.Children, relEl)
	relEl.parent = relsRoot

	ctDoc, err := d.docFor("[Content_Types].xml")
	if err != nil {
		return nil, err
	}
	ctRoot := rootElem(ctDoc)
	override := &Node{Kind: kindElem, Name: xml.Name{Local: "Override"}, Attrs: []xml.Attr{
		{Name: xml.Name{Local: "PartName"}, Value: "/" + newPart},
		{Name: xml.Name{Local: "ContentType"}, Value: worksheetContentType},
	}}
	ctRoot.Children = append(ctRoot.Children, override)
	override.parent = ctRoot

	// 5. пересчёт формул при открытии: в клонированном листе кэши <v> у формул
	//    (расход, TODAY()) остались от шаблона
	if err := d.enableFullRecalc(wbDoc, sheetsEl); err != nil {
		return nil, err
	}

	// 6. убираем calcChain: он перечисляет формулы по листам, и новый лист в него
	//    не вписан. Excel пересобирает этот файл сам, удалять безопасно.
	if err := d.dropCalcChain(relsDoc, ctDoc); err != nil {
		return nil, err
	}

	return &sheetSummary{
		sheetName: p.sheetName,
		tplName:   tpl.name,
		coldStart: coldStart,
		coldEnd:   p.coldEnd,
		hotStart:  hotStart,
		hotEnd:    p.hotEnd,
	}, nil
}

// setRefs проставляет числа в ячейки с указанными адресами.
func setRefs(sheetDoc *Node, refs map[string]float64) error {
	sheetData := rootElem(sheetDoc).child("sheetData")
	found := map[string]bool{}
	for _, row := range sheetData.elems() {
		for _, c := range row.elems() {
			if c.Name.Local != "c" {
				continue
			}
			ref, ok := c.attr("r")
			if !ok {
				continue
			}
			if v, ok := refs[ref]; ok {
				setNumber(c, v)
				found[ref] = true
			}
		}
	}
	var missing []string
	for ref := range refs {
		if !found[ref] {
			missing = append(missing, ref)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		return fmt.Errorf("в листе-шаблоне не найдены ячейки: %s", strings.Join(missing, ", "))
	}
	return nil
}

// setMonthYear записывает месяц и год в строку «за ...».
func setMonthYear(sheetDoc *Node, facts *sheetFacts, p addMonthSheetParams, monthIdx int) error {
	monthCell, yearCell := findCell(sheetDoc, facts.monthCellRef), findCell(sheetDoc, facts.yearCellRef)
	if monthCell == nil || yearCell == nil {
		return fmt.Errorf("не найдены ячейки месяца/года (%s, %s)", facts.monthCellRef, facts.yearCellRef)
	}
	if monthIdx >= 0 {
		// месяц хранится в sharedStrings: добавляем новую строку и ставим индекс
		monthCell.setAttr("t", "s")
		v := monthCell.child("v")
		if v == nil {
			return fmt.Errorf("у ячейки месяца %s нет значения", facts.monthCellRef)
		}
		v.setText(strconv.Itoa(monthIdx))
	} else {
		// запасной путь: переводим ячейку на встроенную строку
		monthCell.removeAttr("t")
		monthCell.setAttr("t", "inlineStr")
		is := &Node{Kind: kindElem, Name: xml.Name{Local: "is"}}
		tEl := &Node{Kind: kindElem, Name: xml.Name{Local: "t"}}
		tEl.setText(p.monthName)
		is.Children = append(is.Children, tEl)
		tEl.parent = is
		monthCell.Children = []*Node{is}
		is.parent = monthCell
	}
	setNumber(yearCell, float64(p.year))
	return nil
}

// findCell ищет ячейку по точному адресу ("F11").
func findCell(sheetDoc *Node, ref string) *Node {
	sheetData := rootElem(sheetDoc).child("sheetData")
	if sheetData == nil {
		return nil
	}
	wantRow := rowOf(ref)
	wantCol := columnOf(ref)
	for _, row := range sheetData.elems() {
		if row.Name.Local != "row" {
			continue
		}
		if r, ok := row.attr("r"); !ok || r != strconv.Itoa(wantRow) {
			continue
		}
		for _, c := range row.elems() {
			if r, ok := c.attr("r"); ok && columnOf(r) == wantCol {
				return c
			}
		}
	}
	return nil
}

// enableFullRecalc ставит fullCalcOnLoad="1" на <calcPr> (создаёт его после
// <sheets>, если элемента нет — так требует схема).
func (d *xlsxDoc) enableFullRecalc(wbDoc, sheetsEl *Node) error {
	wbRoot := rootElem(wbDoc)
	calcPr := wbRoot.child("calcPr")
	if calcPr == nil {
		calcPr = &Node{Kind: kindElem, Name: xml.Name{Local: "calcPr"}}
		wbRoot.insertAfter(sheetsEl, calcPr)
	}
	calcPr.setAttr("fullCalcOnLoad", "1")
	return nil
}

// dropCalcChain удаляет часть calcChain.xml, её связь и её тип содержимого.
func (d *xlsxDoc) dropCalcChain(relsDoc, ctDoc *Node) error {
	// убираем связь из workbook rels
	relsRoot := rootElem(relsDoc)
	var kept []*Node
	for _, r := range relsRoot.elems() {
		t, _ := r.attr("Type")
		if r.Name.Local == "Relationship" && t == calcChainRelType {
			continue
		}
		kept = append(kept, r)
	}
	// пересобираем детей, сохраняя непопавшие под фильтр узлы (текст и т.п.)
	relsRoot.Children = kept
	for _, c := range kept {
		c.parent = relsRoot
	}

	// убираем Override из [Content_Types].xml и саму часть
	ctRoot := rootElem(ctDoc)
	var ctKept []*Node
	for _, o := range ctRoot.Children {
		if o.Kind == kindElem && o.Name.Local == "Override" {
			ctType, _ := o.attr("ContentType")
			if ctType == calcChainContentType {
				continue
			}
		}
		ctKept = append(ctKept, o)
	}
	ctRoot.Children = ctKept
	for _, c := range ctKept {
		c.parent = ctRoot
	}

	for _, name := range d.order {
		if name == "xl/calcChain.xml" {
			delete(d.parts, name)
			delete(d.modTime, name)
			delete(d.edited, name)
			d.removeOrder(name)
			break
		}
	}
	return nil
}

func (d *xlsxDoc) removeOrder(name string) {
	for i, n := range d.order {
		if n == name {
			d.order = append(d.order[:i], d.order[i+1:]...)
			return
		}
	}
}

// nextWorksheetPart подбирает свободное имя вида xl/worksheets/sheetNN.xml.
func (d *xlsxDoc) nextWorksheetPart() (string, error) {
	max := 0
	for name := range d.parts {
		rest := strings.TrimPrefix(name, "xl/worksheets/")
		if rest == name || !strings.HasSuffix(rest, ".xml") {
			continue
		}
		numStr := strings.TrimSuffix(rest, ".xml")
		if !strings.HasPrefix(numStr, "sheet") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimPrefix(numStr, "sheet"))
		if err != nil {
			continue
		}
		if n > max {
			max = n
		}
	}
	return fmt.Sprintf("xl/worksheets/sheet%d.xml", max+1), nil
}

// nextNumeric возвращает максимальное числовое значение поля + 1.
func nextNumeric(sheets []sheetInfo, field func(sheetInfo) string) (int, error) {
	max := 0
	for _, s := range sheets {
		n, err := strconv.Atoi(field(s))
		if err != nil {
			return 0, err
		}
		if n > max {
			max = n
		}
	}
	return max + 1, nil
}

// nextRelID возвращает новый rIdN, больший всех существующих в rels.
func nextRelID(relsDoc *Node) (string, error) {
	max := 0
	for _, r := range rootElem(relsDoc).elems() {
		if r.Name.Local != "Relationship" {
			continue
		}
		id, _ := r.attr("Id")
		m := regexp.MustCompile(`^rId(\d+)$`).FindStringSubmatch(id)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if n > max {
			max = n
		}
	}
	return fmt.Sprintf("rId%d", max+1), nil
}

// bumpAttr увеличивает на delta целочисленный атрибут, если он есть.
func bumpAttr(n *Node, name string, delta int) {
	if v, ok := n.attr(name); ok {
		if cur, err := strconv.Atoi(v); err == nil {
			n.setAttr(name, strconv.Itoa(cur+delta))
		}
	}
}

func sheetNames(sheets []sheetInfo) []string {
	out := make([]string, len(sheets))
	for i, s := range sheets {
		out[i] = s.name
	}
	return out
}

// saveTo записывает дерево в xlsx-файл по указанному пути.
func (d *xlsxDoc) saveTo(outPath string) error {
	data := make(map[string][]byte, len(d.parts)+len(d.edited))
	maps.Copy(data, d.parts)
	for part, doc := range d.edited {
		data[part] = doc.encodeDoc()
	}

	tmpFile, err := os.CreateTemp(path.Dir(outPath), ".counters-enricher-*.tmp")
	if err != nil {
		return fmt.Errorf("не удалось создать временный файл: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		tmpFile.Close()
		os.Remove(tmpPath)
	}()

	err = writeZip(tmpFile, d.order, data, d.modTime)
	if err != nil {
		return fmt.Errorf("не удалось собрать xlsx: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return fmt.Errorf("не удалось заменить %s: %w", outPath, err)
	}
	return nil
}

func writeZip(w io.Writer, order []string, data map[string][]byte, modTime map[string]time.Time) error {
	zw := zip.NewWriter(w)
	for _, name := range order {
		content, ok := data[name]
		if !ok {
			return fmt.Errorf("нет содержимого для части %s", name)
		}
		hdr := &zip.FileHeader{
			Name:     name,
			Method:   zip.Deflate,
			Modified: modTime[name],
		}
		entry, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		if _, err := entry.Write(content); err != nil {
			return err
		}
	}
	return zw.Close()
}
