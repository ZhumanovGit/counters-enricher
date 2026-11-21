package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// nodeKind различает виды узлов XML-дерева.
type nodeKind int

const (
	kindElem nodeKind = iota
	kindText
	kindComment
	kindProcInst
	kindDirective
)

// Node — узел минимального XML-дерева с полным round-trip.
//
// Дерево строится на "сырых" токенах (RawToken), поэтому префиксы пространств
// имён (r:, mc:, x14ac: и т.п.) сохраняются в виде, в каком они написаны в
// файле, а xmlns-объявления остаются обычными атрибутами. Файл, который мы
// правим, после пересохранения остаётся максимально похожим на исходный.
type Node struct {
	Kind     nodeKind
	Name     xml.Name // для kindElem: Space — префикс ("r"), Local — имя; для kindProcInst — target
	Attrs    []xml.Attr
	Text     string // текст для kindText/kindComment/kindProcInst/kindDirective
	Children []*Node
	parent   *Node
}

// parseXML разбирает XML-документ в дерево. Возвращает #document-узел,
// детьми которого являются procinst-декларация, корневой элемент и т.п.
func parseXML(data []byte, label string) (*Node, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	doc := &Node{Kind: kindElem, Name: xml.Name{Local: "#document"}}
	cur := doc
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: не удалось разобрать XML: %w", label, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &Node{
				Kind:   kindElem,
				Name:   t.Name,
				Attrs:  append([]xml.Attr(nil), t.Attr...),
				parent: cur,
			}
			cur.Children = append(cur.Children, n)
			cur = n
		case xml.EndElement:
			if cur.parent == nil {
				return nil, fmt.Errorf("%s: лишний закрывающий тег </%s>", label, t.Name.Local)
			}
			cur = cur.parent
		case xml.CharData:
			cur.Children = append(cur.Children, &Node{Kind: kindText, Text: string(t), parent: cur})
		case xml.Comment:
			cur.Children = append(cur.Children, &Node{Kind: kindComment, Text: string(t), parent: cur})
		case xml.ProcInst:
			cur.Children = append(cur.Children, &Node{
				Kind:   kindProcInst,
				Name:   xml.Name{Local: t.Target},
				Text:   string(t.Inst),
				parent: cur,
			})
		case xml.Directive:
			cur.Children = append(cur.Children, &Node{Kind: kindDirective, Text: string(t), parent: cur})
		}
	}
	if cur != doc {
		return nil, fmt.Errorf("%s: XML оборван внутри элемента <%s>", label, cur.Name.Local)
	}
	return doc, nil
}

// encodeDoc сериализует всё содержимое #document-узла (без стандартного заголовка).
func (n *Node) encodeDoc() []byte {
	var buf bytes.Buffer
	for _, c := range n.Children {
		c.encode(&buf)
	}
	return buf.Bytes()
}

func (n *Node) encode(buf *bytes.Buffer) {
	switch n.Kind {
	case kindText:
		buf.WriteString(escapeXMLText(n.Text))
	case kindComment:
		buf.WriteString("<!--" + n.Text + "-->")
	case kindProcInst:
		buf.WriteString("<?" + n.Name.Local)
		if n.Text != "" {
			buf.WriteString(" " + n.Text)
		}
		buf.WriteString("?>")
	case kindDirective:
		buf.WriteString("<!" + n.Text + ">")
	case kindElem:
		buf.WriteByte('<')
		buf.WriteString(nameString(n.Name))
		for _, a := range n.Attrs {
			buf.WriteByte(' ')
			buf.WriteString(nameString(a.Name))
			buf.WriteString(`="`)
			buf.WriteString(escapeXMLAttr(a.Value))
			buf.WriteString(`"`)
		}
		if len(n.Children) == 0 {
			buf.WriteString("/>")
			return
		}
		buf.WriteByte('>')
		for _, c := range n.Children {
			c.encode(buf)
		}
		buf.WriteString("</" + nameString(n.Name) + ">")
	}
}

func nameString(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

// escapeXMLText экранирует спецсимволы в текстовых узлах. Переводы строк
// остаются буквальными — так же, как их пишет Excel.
func escapeXMLText(s string) string {
	if !strings.ContainsAny(s, "&<>\r") {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '\r':
			b.WriteString("&#xD;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// escapeXMLAttr экранирует значение атрибута. Переводы строк и табуляции
// обязаны стать символьными ссылками, иначе парсер превратит их в пробелы.
func escapeXMLAttr(s string) string {
	if !strings.ContainsAny(s, "&<>\r\n\t\"") {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&#34;")
		case '\n':
			b.WriteString("&#xA;")
		case '\r':
			b.WriteString("&#xD;")
		case '\t':
			b.WriteString("&#x9;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// rootElem возвращает корневой элемент документа.
func rootElem(doc *Node) *Node {
	for _, c := range doc.Children {
		if c.Kind == kindElem {
			return c
		}
	}
	return nil
}

// child возвращает первого ребёнка-элемента с данным локальным именем.
func (n *Node) child(local string) *Node {
	for _, c := range n.Children {
		if c.Kind == kindElem && c.Name.Local == local {
			return c
		}
	}
	return nil
}

// childByPath спускается по цепочке локальных имён.
func (n *Node) childByPath(locals ...string) *Node {
	cur := n
	for _, l := range locals {
		if cur = cur.child(l); cur == nil {
			return nil
		}
	}
	return cur
}

// elems возвращает детей-элементов.
func (n *Node) elems() []*Node {
	var out []*Node
	for _, c := range n.Children {
		if c.Kind == kindElem {
			out = append(out, c)
		}
	}
	return out
}

// attr ищет атрибут по локальному имени (префикс игнорируется).
func (n *Node) attr(local string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Local == local {
			return a.Value, true
		}
	}
	return "", false
}

// setAttr меняет существующий атрибут или добавляет новый в конец.
func (n *Node) setAttr(local, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name.Local == local {
			n.Attrs[i].Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, xml.Attr{Name: xml.Name{Local: local}, Value: value})
}

// removeAttr удаляет атрибут по локальному имени; возвращает true, если удалила.
func (n *Node) removeAttr(local string) bool {
	for i := range n.Attrs {
		if n.Attrs[i].Name.Local == local {
			n.Attrs = append(n.Attrs[:i], n.Attrs[i+1:]...)
			return true
		}
	}
	return false
}

// setText заменяет всё текстовое содержимое узла одним текстовым ребёнком.
func (n *Node) setText(s string) {
	n.Children = []*Node{{Kind: kindText, Text: s, parent: n}}
}

// text возвращает склеенный текст всех текстовых узлов поддерева
// (для <si><t>строка</t></si> вернёт содержимое <t>).
func (n *Node) text() string {
	var b strings.Builder
	var walk func(x *Node)
	walk = func(x *Node) {
		for _, c := range x.Children {
			if c.Kind == kindText {
				b.WriteString(c.Text)
			} else {
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}

// insertAfter вставляет ребёнка сразу после элемента ref.
func (n *Node) insertAfter(ref, node *Node) {
	for i, c := range n.Children {
		if c == ref {
			n.Children = append(n.Children[:i+1], append([]*Node{node}, n.Children[i+1:]...)...)
			node.parent = n
			return
		}
	}
	n.Children = append(n.Children, node)
	node.parent = n
}

// cloneNode делает глубокую копию поддерева.
func cloneNode(n *Node) *Node {
	c := &Node{
		Kind:  n.Kind,
		Name:  n.Name,
		Attrs: append([]xml.Attr(nil), n.Attrs...),
		Text:  n.Text,
	}
	for _, ch := range n.Children {
		cc := cloneNode(ch)
		cc.parent = c
		c.Children = append(c.Children, cc)
	}
	return c
}
