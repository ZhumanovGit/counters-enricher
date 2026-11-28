// mailer.go — отправка письма с файлом-вложением через SMTP
// (по умолчанию — Яндекс, smtp.yandex.ru).
//
// Всё на стандартной библиотеке: порт 465 — TLS сразу (implicit),
// остальные порты — STARTTLS после приветствия; письмо собирается как
// multipart/mixed с base64-вложением.
package main

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// xlsxMimeType — MIME-тип .xlsx-файла целиком. Константы в xlsx.go —
// про типы частей внутри архива, они выглядят иначе.
const xlsxMimeType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// sendMail отправляет письмо с файлом-вложением через SMTP.
func sendMail(cfg mailConfig, subject, body, attachPath string) error {
	msg, err := buildMessage(cfg, subject, body, attachPath)
	if err != nil {
		return err
	}

	c, err := dialSMTP(cfg)
	if err != nil {
		return err
	}
	defer c.Close()

	if err := c.Auth(smtp.PlainAuth("", cfg.user, cfg.pass, cfg.host)); err != nil {
		return fmt.Errorf("авторизация на %s не прошла (нужен пароль приложения, а не пароль аккаунта): %w", cfg.host, err)
	}
	// envelope-отправитель обязан совпадать с SMTP_USER: Яндекс
	// отвергает MAIL FROM, не принадлежащий авторизованному ящику.
	if err := c.Mail(cfg.user); err != nil {
		return fmt.Errorf("сервер отклонил отправителя %s: %w", cfg.user, err)
	}
	if err := c.Rcpt(cfg.to); err != nil {
		return fmt.Errorf("сервер отклонил получателя %s: %w", cfg.to, err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("не удалось начать передачу письма: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		w.Close()
		return fmt.Errorf("не удалось передать письмо: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("не удалось завершить передачу письма: %w", err)
	}
	return c.Quit()
}

// dialSMTP соединяется с SMTP-сервером по TLS: порт 465 — implicit TLS,
// на остальных — STARTTLS поверх открытого соединения.
func dialSMTP(cfg mailConfig) (*smtp.Client, error) {
	addr := net.JoinHostPort(cfg.host, cfg.port)
	tlsCfg := &tls.Config{ServerName: cfg.host}

	if cfg.port == "465" {
		conn, err := tls.Dial("tcp", addr, tlsCfg)
		if err != nil {
			return nil, fmt.Errorf("не удалось подключиться к %s: %w", addr, err)
		}
		c, err := smtp.NewClient(conn, cfg.host)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("сервер %s не отвечает как SMTP: %w", addr, err)
		}
		return c, nil
	}

	c, err := smtp.Dial(addr)
	if err != nil {
		return nil, fmt.Errorf("не удалось подключиться к %s: %w", addr, err)
	}
	if err := c.StartTLS(tlsCfg); err != nil {
		c.Close()
		return nil, fmt.Errorf("не удалось включить STARTTLS на %s: %w", addr, err)
	}
	return c, nil
}

// buildMessage собирает письмо RFC 5322: multipart/mixed из текстовой
// части и вложения. Кириллица в теме и имени отправителя кодируется
// по RFC 2047, имя файла вложения — по RFC 2231.
func buildMessage(cfg mailConfig, subject, body, attachPath string) ([]byte, error) {
	data, err := os.ReadFile(attachPath)
	if err != nil {
		return nil, fmt.Errorf("не удалось прочитать файл для вложения %s: %w", attachPath, err)
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf) // часть заголовков сама не пишет
	boundary := mw.Boundary()

	from := &mail.Address{Name: cfg.fromName, Address: cfg.user}
	to := &mail.Address{Address: cfg.to}
	domain := cfg.user[strings.LastIndex(cfg.user, "@")+1:]

	fmt.Fprintf(&buf, "From: %s\r\n", from.String())
	fmt.Fprintf(&buf, "To: %s\r\n", to.String())
	fmt.Fprintf(&buf, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", subject))
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&buf, "Message-ID: <%d@%s>\r\n", time.Now().UnixNano(), domain)
	fmt.Fprintf(&buf, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&buf, "Content-Type: multipart/mixed; boundary=%s\r\n", boundary)
	buf.WriteString("\r\n")

	// текстовая часть
	h := textproto.MIMEHeader{}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Transfer-Encoding", "base64")
	pw, err := mw.CreatePart(h)
	if err != nil {
		return nil, fmt.Errorf("не удалось собрать письмо: %w", err)
	}
	if _, err := pw.Write([]byte(wrap76(base64.StdEncoding.EncodeToString([]byte(body))))); err != nil {
		return nil, fmt.Errorf("не удалось собрать письмо: %w", err)
	}

	// вложение: ASCII-имя как запасное, filename* — основное,
	// с ним кириллическое имя файла доходит до получателя как есть
	name := filepath.Base(attachPath)
	h = textproto.MIMEHeader{}
	h.Set("Content-Type", xlsxMimeType)
	h.Set("Content-Transfer-Encoding", "base64")
	h.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s; filename*=utf-8''%s",
		strconv.Quote(asciiName(name)), url.PathEscape(name)))
	aw, err := mw.CreatePart(h)
	if err != nil {
		return nil, fmt.Errorf("не удалось собрать письмо: %w", err)
	}
	if _, err := aw.Write([]byte(wrap76(base64.StdEncoding.EncodeToString(data)))); err != nil {
		return nil, fmt.Errorf("не удалось собрать письмо: %w", err)
	}

	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("не удалось собрать письмо: %w", err)
	}
	return buf.Bytes(), nil
}

// wrap76 разбивает строку на строки по 76 символов с CRLF (RFC 2045).
func wrap76(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i += 76 {
		if i > 0 {
			b.WriteString("\r\n")
		}
		end := min(i+76, len(s))
		b.WriteString(s[i:end])
	}
	return b.String()
}

// asciiName — ASCII-запасное имя файла: не-ASCII символы заменяются
// на «_». Используется только клиентами без поддержки RFC 2231.
func asciiName(name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 128 {
			return r
		}
		return '_'
	}, name)
	if ascii == "" {
		ascii = "attachment"
	}
	return ascii
}
