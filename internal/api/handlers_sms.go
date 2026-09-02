package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/smsforward"
)

// 短信转发 8 条接口（GET 读 / POST 写），字段命名与 UFI-TOOLS 前端 [smsModule.kt] 完全一致。
//
// [smsModule.kt]: ../../UFI-TOOLS-http-server-version/app/src/main/java/com/minikano/f50_sms/modules/smsForward/smsModule.kt

// handleSmsForwardMethod: GET /api/sms_forward_method (需鉴权)
func (h *Deps) handleSmsForwardMethod(w http.ResponseWriter, r *http.Request) {
	cfg := h.SMSForward.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"sms_forward_method": cfg.Method,
	})
}

// handleSmsForwardEnabledGet: GET /api/sms_forward_enabled (需鉴权)
func (h *Deps) handleSmsForwardEnabledGet(w http.ResponseWriter, r *http.Request) {
	cfg := h.SMSForward.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": defaultIfEmpty(cfg.Enabled, "0"),
	})
}

// handleSmsForwardEnabledPost: POST /api/sms_forward_enabled?enable=0/1 (需鉴权)
func (h *Deps) handleSmsForwardEnabledPost(w http.ResponseWriter, r *http.Request) {
	enable := strings.TrimSpace(r.URL.Query().Get("enable"))
	if enable != "0" && enable != "1" {
		writeError(w, "enable must be 0 or 1")
		return
	}
	if err := h.SMSForward.Update(func(c *smsforward.Config) {
		c.Enabled = enable
	}); err != nil {
		writeError(w, "save failed: "+err.Error())
		return
	}
	writeOK(w)
}

// handlePowerStatusForwardGet: GET /api/power_status_forward_enabled
func (h *Deps) handlePowerStatusForwardGet(w http.ResponseWriter, r *http.Request) {
	cfg := h.SMSForward.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": defaultIfEmpty(cfg.PowerStatusForwardEnabled, "0"),
	})
}

// handlePowerStatusForwardPost: POST /api/power_status_forward_enabled?enable=0/1
func (h *Deps) handlePowerStatusForwardPost(w http.ResponseWriter, r *http.Request) {
	enable := strings.TrimSpace(r.URL.Query().Get("enable"))
	if enable != "0" && enable != "1" {
		writeError(w, "enable must be 0 or 1")
		return
	}
	if err := h.SMSForward.Update(func(c *smsforward.Config) {
		c.PowerStatusForwardEnabled = enable
	}); err != nil {
		writeError(w, "save failed: "+err.Error())
		return
	}
	writeOK(w)
}

// handleSmsForwardMailGet: GET /api/sms_forward_mail
func (h *Deps) handleSmsForwardMailGet(w http.ResponseWriter, r *http.Request) {
	cfg := h.SMSForward.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"smtp_host":        cfg.SMTPHost,
		"smtp_port":        cfg.SMTPPort,
		"smtp_to":          cfg.SMTPTo,
		"smtp_username":    cfg.SMTPUsername,
		"smtp_password":    cfg.SMTPPassword,
		"forward_dev_info": defaultIfEmpty(cfg.SMTPForwardDevInfo, "0"),
	})
}

// handleSmsForwardMailPost: POST /api/sms_forward_mail
//
// 写入配置后立即发一条测试消息（与 SmsPoll.kt 行为一致），让前端"保存"按钮即时看到 SMTP 是否能用。
func (h *Deps) handleSmsForwardMailPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SMTPHost       string `json:"smtp_host"`
		SMTPPort       string `json:"smtp_port"`
		SMTPTo         string `json:"smtp_to"`
		SMTPUsername   string `json:"smtp_username"`
		SMTPPassword   string `json:"smtp_password"`
		ForwardDevInfo string `json:"forward_dev_info"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	host := strings.TrimSpace(body.SMTPHost)
	if host == "" || strings.TrimSpace(body.SMTPTo) == "" ||
		strings.TrimSpace(body.SMTPUsername) == "" ||
		strings.TrimSpace(body.SMTPPassword) == "" {
		writeError(w, "缺少必要参数")
		return
	}
	port := strings.TrimSpace(body.SMTPPort)
	if port == "" {
		port = "465"
	}

	if err := h.SMSForward.Update(func(c *smsforward.Config) {
		c.Method = "SMTP"
		c.SMTPHost = host
		c.SMTPPort = port
		c.SMTPTo = strings.TrimSpace(body.SMTPTo)
		c.SMTPUsername = strings.TrimSpace(body.SMTPUsername)
		c.SMTPPassword = strings.TrimSpace(body.SMTPPassword)
		c.SMTPForwardDevInfo = defaultIfEmpty(body.ForwardDevInfo, "0")
	}); err != nil {
		writeError(w, "save failed: "+err.Error())
		return
	}
	go testForward(h, "SMTP")
	writeOK(w)
}

// handleSmsForwardCurlGet: GET /api/sms_forward_curl
func (h *Deps) handleSmsForwardCurlGet(w http.ResponseWriter, r *http.Request) {
	cfg := h.SMSForward.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"curl_text": cfg.CurlText,
	})
}

// handleSmsForwardCurlPost: POST /api/sms_forward_curl
//
// 校验:只强制要求 {{sms-body}} 占位符存在(短信正文是必送内容);
// {{sms-time}} / {{sms-from}} 可选,允许只发送正文到不关心来源/时间的 webhook
// (例如简单的 IFTTT/Server酱 这类只接受 message 字段的通道)。
func (h *Deps) handleSmsForwardCurlPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurlText string `json:"curl_text"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	curl := strings.TrimSpace(body.CurlText)
	if curl == "" {
		writeError(w, "curl_text 不能为空")
		return
	}
	if !strings.Contains(curl, "{{sms-body}}") {
		writeError(w, "没有找到“{{sms-body}}”占位符")
		return
	}
	if err := h.SMSForward.Update(func(c *smsforward.Config) {
		c.Method = "CURL"
		c.CurlText = curl
	}); err != nil {
		writeError(w, "save failed: "+err.Error())
		return
	}
	go testForward(h, "CURL")
	writeOK(w)
}

// handleSmsForwardDingtalkGet: GET /api/sms_forward_dingtalk
func (h *Deps) handleSmsForwardDingtalkGet(w http.ResponseWriter, r *http.Request) {
	cfg := h.SMSForward.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"webhook_url":      cfg.DingtalkWebhook,
		"secret":           cfg.DingtalkSecret,
		"forward_dev_info": defaultIfEmpty(cfg.DingtalkForwardDevInfo, "0"),
	})
}

// handleSmsForwardDingtalkPost: POST /api/sms_forward_dingtalk
func (h *Deps) handleSmsForwardDingtalkPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WebhookURL     string `json:"webhook_url"`
		Secret         string `json:"secret"`
		ForwardDevInfo string `json:"forward_dev_info"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	webhook := strings.TrimSpace(body.WebhookURL)
	if webhook == "" {
		writeError(w, "缺少必要参数：webhook_url")
		return
	}
	if err := h.SMSForward.Update(func(c *smsforward.Config) {
		c.Method = "DINGTALK"
		c.DingtalkWebhook = webhook
		c.DingtalkSecret = strings.TrimSpace(body.Secret)
		c.DingtalkForwardDevInfo = defaultIfEmpty(body.ForwardDevInfo, "0")
	}); err != nil {
		writeError(w, "save failed: "+err.Error())
		return
	}
	// 同步发送测试短信（必须含「内容/来自/时间」），失败直接返回错误，避免前端误报成功
	if err := testForwardSync(h, "DINGTALK"); err != nil {
		writeError(w, "配置已保存，但测试消息发送失败: "+err.Error())
		return
	}
	writeOK(w)
}

// handleSmsForwardSmsGet: GET /api/sms_forward_sms
func (h *Deps) handleSmsForwardSmsGet(w http.ResponseWriter, r *http.Request) {
	cfg := h.SMSForward.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"sms_to_phone":     cfg.SMSToPhone,
		"forward_dev_info": defaultIfEmpty(cfg.SMSForwardDevInfo, "0"),
	})
}

// handleSmsForwardSmsPost: POST /api/sms_forward_sms
//
// 转发到指定手机号——用设备自身发短信把收到的短信转发出去。保存后立即发一条测试短信。
func (h *Deps) handleSmsForwardSmsPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SMSToPhone     string `json:"sms_to_phone"`
		ForwardDevInfo string `json:"forward_dev_info"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	to := strings.TrimSpace(body.SMSToPhone)
	if to == "" {
		writeError(w, "缺少必要参数：目标手机号")
		return
	}
	if err := h.SMSForward.Update(func(c *smsforward.Config) {
		c.Method = "SMS"
		c.SMSToPhone = to
		c.SMSForwardDevInfo = defaultIfEmpty(body.ForwardDevInfo, "0")
	}); err != nil {
		writeError(w, "save failed: "+err.Error())
		return
	}
	go testForward(h, "SMS")
	writeOK(w)
}

// handleSmsForwardBlacklistGet: GET /api/sms_forward_blacklist
func (h *Deps) handleSmsForwardBlacklistGet(w http.ResponseWriter, r *http.Request) {
	cfg := h.SMSForward.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"phone":    cfg.BlacklistPhone,
		"keywords": cfg.BlacklistKeywords,
	})
}

// handleSmsForwardBlacklistPost: POST /api/sms_forward_blacklist
//
// phone 仅允许数字与换行（与 Kotlin 端的正则一致）。
func (h *Deps) handleSmsForwardBlacklistPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Phone    string `json:"phone"`
		Keywords string `json:"keywords"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	for _, c := range body.Phone {
		if !(c >= '0' && c <= '9') && c != '\n' && c != '\r' && c != ' ' && c != '+' && c != '\t' {
			writeError(w, "phone 参数非法")
			return
		}
	}
	if err := h.SMSForward.Update(func(c *smsforward.Config) {
		c.BlacklistPhone = body.Phone
		c.BlacklistKeywords = body.Keywords
	}); err != nil {
		writeError(w, "save failed: "+err.Error())
		return
	}
	writeOK(w)
}

// testForward 在后台发一条测试消息；失败仅 warn，不打扰前端响应路径。
func testForward(h *Deps, method string) {
	if err := testForwardSync(h, method); err != nil {
		log.Warn("sms forward test failed", "method", method, "err", err)
	}
}

// testForwardSync 同步发送测试消息，正文固定为可识别的测试短信，便于核对钉钉是否收到「内容」段。
func testForwardSync(h *Deps, method string) error {
	return h.SMSForward.ForwardTest(smsforward.Message{
		From: "1145141919810",
		Body: "UFI-TOOLS-U60Pro TEST 消息",
		Time: time.Now(),
		Kind: smsforward.KindSMS,
	})
}

func defaultIfEmpty(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}
