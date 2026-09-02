package smsforward

import (
	"context"
	"errors"
	"strings"
)

// sendSMS 把收到的短信转发到 cfg.SMSToPhone 配置的目标手机号(一行一个), 用设备自身发短信。
//
// 短信有长度限制(UCS-2 每段约 70 字符, 超出会分段, 多花费), 故正文尽量精简: 默认只带
// "来自<号码>" + 原文; 勾选了设备信息才追加一行简要信息。
func sendSMS(msg Message, cfg Config, sender SMSSender, devInfoMap map[string]string) error {
	if sender == nil {
		return errors.New("smsforward: 短信发送器不可用")
	}
	phones := splitLines(cfg.SMSToPhone)
	if len(phones) == 0 {
		return errors.New("smsforward: 未配置目标手机号")
	}
	body := buildSMSForwardBody(msg, cfg, devInfoMap)
	var firstErr error
	for _, p := range phones {
		// 防自环: 不把短信转发回原始发件人, 避免和对端互转时来回弹。
		if p == msg.From {
			continue
		}
		if err := sender.Send(context.Background(), p, body); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// buildSMSForwardBody 拼接要发出的转发短信正文。
func buildSMSForwardBody(msg Message, cfg Config, devInfoMap map[string]string) string {
	var b strings.Builder
	if msg.From != "" {
		b.WriteString("来自 " + msg.From + ":\n")
	}
	b.WriteString(msg.Body)
	if cfg.SMSForwardDevInfo == "1" {
		if line := buildSMSDevInfoLine(devInfoMap); line != "" {
			b.WriteString("\n" + line)
		}
	}
	return b.String()
}

// buildSMSDevInfoLine 组一行简要设备信息(短信里不宜太长): 型号/电量/本机号。
func buildSMSDevInfoLine(info map[string]string) string {
	var parts []string
	for _, k := range []string{"model", "battery", "msisdn"} {
		if v := info[k]; v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " ")
}
