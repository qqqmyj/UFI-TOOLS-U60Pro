package smsforward

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// sendSMTP 用 net/smtp 发送一封 HTML 邮件。
//
// 与原 KanoSMTP 行为接近：支持 465 的隐式 TLS、其他端口走 STARTTLS。
// 简化点：subject 只取正文前 37 字符做 preview，与 SmsPoll.kt 保持一致。
func sendSMTP(msg Message, cfg Config, devInfoMap map[string]string) error {
	host := strings.TrimSpace(cfg.SMTPHost)
	port := strings.TrimSpace(cfg.SMTPPort)
	if host == "" || port == "" || cfg.SMTPTo == "" || cfg.SMTPUsername == "" {
		return errors.New("smsforward/smtp: missing config")
	}

	subject := buildSubject(msg.Body)
	if msg.Kind == KindDevice {
		subject = "设备信息"
	} else if msg.Kind == KindPower {
		subject = "电源状态通知"
	} else if strings.TrimSpace(subject) == "" {
		subject = "新短信通知"
	}
	// 设备信息任务始终附带设备块
	withDev := cfg.SMTPForwardDevInfo == "1" || msg.Kind == KindDevice
	body := buildSMTPHTML(msg, withDev, devInfoMap)
	from := cfg.SMTPUsername
	to := cfg.SMTPTo

	addr := net.JoinHostPort(host, port)
	auth := smtp.PlainAuth("", cfg.SMTPUsername, cfg.SMTPPassword, host)

	headers := map[string]string{
		"From":         fmt.Sprintf("UFI-TOOLS <%s>", from),
		"To":           to,
		"Subject":      mimeEncode(subject),
		"MIME-Version": "1.0",
		"Content-Type": "text/html; charset=utf-8",
		"Date":         time.Now().Format(time.RFC1123Z),
	}
	var sb strings.Builder
	for k, v := range headers {
		fmt.Fprintf(&sb, "%s: %s\r\n", k, v)
	}
	sb.WriteString("\r\n")
	sb.WriteString(body)
	raw := []byte(sb.String())

	// 465 用隐式 TLS；其他端口尝试 STARTTLS。
	if port == "465" {
		return smtpSendTLS(addr, host, auth, from, []string{to}, raw)
	}
	return smtp.SendMail(addr, auth, from, []string{to}, raw)
}

// smtpSendTLS 走隐式 TLS（465）发送。
func smtpSendTLS(addr, host string, auth smtp.Auth, from string, to []string, raw []byte) error {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: host})
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("smtp client: %w", err)
	}
	defer client.Quit()

	if err := client.Auth(auth); err != nil {
		return fmt.Errorf("smtp auth: %w", err)
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("smtp MAIL FROM: %w", err)
	}
	for _, t := range to {
		if err := client.Rcpt(t); err != nil {
			return fmt.Errorf("smtp RCPT TO: %w", err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		return err
	}
	return w.Close()
}

// buildSubject 取正文前 37 字符（超出加 …），与 Kotlin 原版一致。
func buildSubject(body string) string {
	body = strings.TrimLeft(body, " \t\r\n")
	r := []rune(body)
	if len(r) > 37 {
		return string(r[:37]) + "…"
	}
	return string(r)
}

// buildSMTPHTML 拼一个 HTML 邮件正文，使用模板替换。
func buildSMTPHTML(msg Message, withDevInfo bool, devInfoMap map[string]string) string {
	timeStr := msg.Time.Format("2006-01-02 15:04:05")
	var sb strings.Builder
	sb.WriteString(`<div>`)

	// 仅设备信息（计划任务）：不套短信模板
	if msg.Kind == KindDevice {
		sb.WriteString(`<p><b>设备信息</b></p>`)
		if withDevInfo && len(devInfoMap) > 0 {
			// fall through to device block below
		} else if len(devInfoMap) > 0 {
			withDevInfo = true
		}
	} else {
		body := strings.ReplaceAll(msg.Body, "\n", "<br/>")
		sb.WriteString(`<p>` + body + `</p>`)
		if msg.Kind != KindPower {
			sb.WriteString(`<p>📩 <b>来自：</b>` + msg.From + `</p>`)
			sb.WriteString(`<p>⏰ <b>时间：</b>` + timeStr + `</p>`)
		}
		sb.WriteString(`<hr/>`)
	}

	if withDevInfo && len(devInfoMap) > 0 {
		sb.WriteString(`<div style="background:#f8f9fa;padding:12px;border-radius:8px;margin:10px 0;">`)
		sb.WriteString(`<p style="margin:0 0 8px;font-weight:bold;">设备信息</p>`)

		// 设备名称
		model := devInfoMap["model"]
		nickname := devInfoMap["nickname"]
		if model != "" || nickname != "" {
			name := model
			if nickname != "" {
				if name != "" {
					name += "(" + nickname + ")"
				} else {
					name = nickname
				}
			}
			sb.WriteString(`<p style="margin:4px 0;"><b>📱 设备名称: </b>` + name + `</p>`)
		}

		// 固件版本
		if v, ok := devInfoMap["firmware"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>📦 固件版本: </b>` + v + `</p>`)
		}

		// 当日用量
		if v, ok := devInfoMap["daily_flow"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>🌐 当日用量: </b>` + v + `</p>`)
		}

		// 本月用量
		if v, ok := devInfoMap["monthly_flow"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>🌛 本月用量: </b>` + v + `</p>`)
		}

		// 电池电量
		if v, ok := devInfoMap["battery"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>🔋 电池电量: </b>` + v + `</p>`)
		}

		// 电池温度
		if v, ok := devInfoMap["battery_temp"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>🌡️ 电池温度: </b>` + v + `</p>`)
		}

		// CPU 温度
		if v, ok := devInfoMap["cpu_temp"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>🔥 CPU温度: </b>` + v + `</p>`)
		}

		// CPU 使用率
		if v, ok := devInfoMap["cpu_usage"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>🖥️ CPU占用: </b>` + v + `</p>`)
		}

		// 内存使用率
		if v, ok := devInfoMap["mem_usage"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>🧠 内存占用: </b>` + v + `</p>`)
		}

		// 开机时长
		if v, ok := devInfoMap["uptime"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>⏱️ 开机时长: </b>` + v + `</p>`)
		}

		// 程序版本
		if v, ok := devInfoMap["app_ver"]; ok && v != "" {
			sb.WriteString(`<p style="margin:4px 0;"><b>📦 程序版本: </b>` + v + `</p>`)
		}

		sb.WriteString(`</div>`)
	}

	sb.WriteString(`<div style="text-align:center;"><i>Powered by UFI-TOOLS-U60Pro</i></div>`)
	sb.WriteString(`</div>`)
	return sb.String()
}

// mimeEncode 对包含非 ASCII 的 Subject 做 RFC 2047 Q-编码兜底。
// 简单实现：纯 ASCII 直接返回；含非 ASCII 用 =?UTF-8?B?...?= 包一层。
func mimeEncode(s string) string {
	ascii := true
	for _, r := range s {
		if r > 0x7F {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}
