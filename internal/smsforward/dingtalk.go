package smsforward

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/timesync"
)

// MessageKind 区分转发内容类型，避免电源/设备信息通知被套上「新短信」标题。
const (
	KindSMS    = ""       // 默认：真实短信或测试短信
	KindDevice = "device" // 仅设备信息（计划任务「转发设备信息」）
	KindPower  = "power"  // 电源/电量状态
)

// sendDingTalk 调钉钉机器人 webhook，可选 HMAC-SHA256 加签。
//
// 加签算法（钉钉官方）：
//
//	stringToSign = "<timestamp_ms>\n<secret>"
//	sign = urlencode( base64( hmac_sha256(secret, stringToSign) ) )
//	url  = webhook + "&timestamp=<ts>&sign=<sign>"
//
// 消息格式：同时发 text + markdown 不可；用 markdown，通知栏 title 与正文分离，
// 避免客户端只展示后半段设备信息时用户误以为短信正文没发出。
// 业务错误必须解析 body.errcode（钉钉几乎总是 HTTP 200）。
func sendDingTalk(msg Message, cfg Config, devInfoMap map[string]string) error {
	webhook := strings.TrimSpace(cfg.DingtalkWebhook)
	if webhook == "" {
		return errors.New("smsforward/dingtalk: empty webhook")
	}

	title, text := buildDingTalkMarkdown(msg, cfg, devInfoMap)
	// 自定义关键词机器人要求正文出现关键词；「短信」覆盖常见设置，设备类通知另带「设备」。
	if !strings.Contains(text, "短信") && msg.Kind != KindDevice && msg.Kind != KindPower {
		text = "【短信】\n" + text
	}

	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": title,
			"text":  text,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	target := webhook
	if secret := strings.TrimSpace(cfg.DingtalkSecret); secret != "" {
		// 钉钉要求 timestamp 与服务器时间差在约 1h 内。本机型固件常把钟拨快 8h，
		// 用 time.Now() 会 errcode=310000「签名过期」。优先真实 UTC（校时锚点/NTP）。
		ts := dingTalkTimestampMs()
		stringToSign := fmt.Sprintf("%d\n%s", ts, secret)
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(stringToSign))
		sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		sep := "&"
		if !strings.Contains(target, "?") {
			sep = "?"
		}
		target = fmt.Sprintf("%s%stimestamp=%d&sign=%s", target, sep, ts, url.QueryEscape(sign))
		log.Info("sms forward dingtalk sign",
			"ts", ts,
			"local_now_ms", time.Now().UnixMilli(),
			"skew_ms", time.Now().UnixMilli()-ts)
	}

	req, err := http.NewRequest("POST", target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	// 不用默认 net/http：中兴设备常见 resolv.conf 坏掉，导致 Could not resolve host: oapi.dingtalk.com
	client := resilientHTTPClient(15 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("dingtalk http: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8*1024))
	preview := strings.TrimSpace(string(respBody))
	log.Info("sms forward dingtalk done",
		"status", resp.StatusCode,
		"kind", msg.Kind,
		"title", title,
		"text_runes", utf8.RuneCountInString(text),
		"body_preview", preview)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("dingtalk http %d: %s", resp.StatusCode, preview)
	}
	// 钉钉业务错误：HTTP 仍 200，必须看 errcode
	var dr struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(respBody, &dr); err == nil && dr.ErrCode != 0 {
		if dr.ErrCode == 310000 {
			return fmt.Errorf("dingtalk errcode=310000(签名过期/设备时间不准): %s；已尝试用 NTP 真实 UTC 加签，请检查网络能否访问 NTP，或开启「校正系统时间」", dr.ErrMsg)
		}
		return fmt.Errorf("dingtalk errcode=%d: %s", dr.ErrCode, dr.ErrMsg)
	}
	return nil
}

// dingTalkTimestampMs 返回用于钉钉加签的毫秒时间戳（尽量为真实 UTC）。
// 顺序：校时锚点 ExpectedUTC → 短 NTP 查询 → 本机 time.Now（可能已偏 8h）。
func dingTalkTimestampMs() int64 {
	if t, ok := timesync.ExpectedUTC(); ok && !t.IsZero() {
		return t.UnixMilli()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if t, srv, err := timesync.QueryFirst(ctx, timesync.DefaultServers, 2*time.Second); err == nil && !t.IsZero() {
		log.Info("sms forward dingtalk: NTP time for sign", "server", srv, "utc", t.UTC().Format(time.RFC3339))
		return t.UnixMilli()
	} else if err != nil {
		log.Warn("sms forward dingtalk: NTP for sign failed, fallback to local clock", "err", err)
	}
	return time.Now().UnixMilli()
}

// buildDingTalkMarkdown 返回通知标题 + markdown 正文。
// 短信场景正文以「内容/来自/时间」开头；设备信息仅在勾选后追加，绝不单独替代短信段。
func buildDingTalkMarkdown(msg Message, cfg Config, devInfoMap map[string]string) (title, text string) {
	timeStr := msg.Time.Format("2006-01-02 15:04:05")
	if msg.Time.IsZero() {
		timeStr = time.Now().Format("2006-01-02 15:04:05")
	}

	var sb strings.Builder
	switch msg.Kind {
	case KindDevice:
		// 与计划任务/模板一致；署名含 U60Pro，便于和安卓原版 UFI-TOOLS 4.x 区分
		title = "设备信息"
		body := strings.TrimSpace(msg.Body)
		if body == "" {
			body = BuildDeviceInfoText(devInfoMap)
		}
		sb.WriteString(escapeMD(body))
		sb.WriteString("\n")
		return title, sb.String() // 模板已含 Powered by，避免重复页脚
	case KindPower:
		title = "电源状态"
		body := strings.TrimSpace(msg.Body)
		if body == "" {
			body = "(无详情)"
		}
		sb.WriteString("### 电源状态通知\n\n")
		sb.WriteString(escapeMD(body))
		sb.WriteString("\n\n")
		if cfg.DingtalkForwardDevInfo == "1" {
			sb.WriteString("---\n\n")
			sb.WriteString(formatDevInfoMarkdown(devInfoMap))
		}
	default:
		// 真实短信 / 保存配置时的测试短信
		title = "新短信通知"
		body := strings.TrimSpace(msg.Body)
		if body == "" {
			body = "(空短信)"
		}
		from := strings.TrimSpace(msg.From)
		if from == "" {
			from = "(未知号码)"
		}
		// 纯文本标签放最前，避免仅依赖 emoji 时部分客户端折叠/漏显
		sb.WriteString("### 新短信通知\n\n")
		sb.WriteString("**内容：** ")
		sb.WriteString(escapeMD(body))
		sb.WriteString("\n\n")
		sb.WriteString("**来自：** ")
		sb.WriteString(escapeMD(from))
		sb.WriteString("\n\n")
		sb.WriteString("**时间：** ")
		sb.WriteString(timeStr)
		sb.WriteString("\n")
		if cfg.DingtalkForwardDevInfo == "1" && len(devInfoMap) > 0 {
			sb.WriteString("\n---\n\n")
			sb.WriteString(formatDevInfoMarkdown(devInfoMap))
		}
	}

	sb.WriteString("\n\n*Powered by UFI-TOOLS-U60Pro*")
	return title, sb.String()
}

// formatDevInfoMarkdown 设备信息块（与原先 text 版字段一致）。
func formatDevInfoMarkdown(devInfoMap map[string]string) string {
	if len(devInfoMap) == 0 {
		return "**设备信息**\n\n(暂无)\n"
	}
	var sb strings.Builder
	sb.WriteString("**设备信息**\n\n")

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
		sb.WriteString("- 设备名称: ")
		sb.WriteString(escapeMD(name))
		sb.WriteString("\n")
	}
	appendDevLine(&sb, "固件版本", devInfoMap["firmware"])
	appendDevLine(&sb, "当日用量", devInfoMap["daily_flow"])
	appendDevLine(&sb, "本月用量", devInfoMap["monthly_flow"])
	appendDevLine(&sb, "电池电量", devInfoMap["battery"])
	appendDevLine(&sb, "电池温度", devInfoMap["battery_temp"])
	appendDevLine(&sb, "CPU温度", devInfoMap["cpu_temp"])
	appendDevLine(&sb, "CPU占用", devInfoMap["cpu_usage"])
	appendDevLine(&sb, "内存占用", devInfoMap["mem_usage"])
	appendDevLine(&sb, "开机时长", devInfoMap["uptime"])
	appendDevLine(&sb, "程序版本", devInfoMap["app_ver"])
	return sb.String()
}

func appendDevLine(sb *strings.Builder, label, v string) {
	if v == "" {
		return
	}
	sb.WriteString("- ")
	sb.WriteString(label)
	sb.WriteString(": ")
	sb.WriteString(escapeMD(v))
	sb.WriteString("\n")
}

// escapeMD 转义钉钉 markdown 中易破坏结构的字符（轻量处理）。
func escapeMD(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	// 正文里换行在 markdown 里用两空格+换行或保留换行均可；钉钉对 \n 较宽容
	return s
}
