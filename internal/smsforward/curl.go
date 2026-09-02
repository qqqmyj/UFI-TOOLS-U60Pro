package smsforward

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// sendCurl 解析用户存的 curl 命令模板，替换占位符后用 net/http 发出请求。
//
// 占位符（与 UFI-TOOLS 一致）：
//
//	{{sms-body}}  → 短信正文（已去引号转义）
//	{{sms-from}}  → 发送方
//	{{sms-time}}  → 接收时间 yyyy-MM-dd HH:mm:ss
//
// 仅支持 GET / POST / PUT / DELETE 与若干常用 flag：
//
//	-X <METHOD>      指定方法
//	-H "K: V"        附加 header（可重复）
//	-d "<body>"      请求体（JSON / form 由用户自定义）
//	--data-raw '...'  同 -d
//
// 不支持的特性：multipart、文件上传、--data-binary @file 等；
// 用户如果需要复杂请求，可以自建 webhook 网关再做转换。
func sendCurl(msg Message, cfg Config, devInfoMap map[string]string) error {
	tmpl := strings.TrimSpace(cfg.CurlText)
	if tmpl == "" {
		return errors.New("smsforward/curl: empty curl_text")
	}
	// 与邮件/钉钉一致：替换短信三占位符 + 设备状态占位符（UI 已列出，原先后端漏实现）
	replaced := ApplyStatusPlaceholders(tmpl, msg, ensureDevAliases(devInfoMap))

	tokens, err := tokenize(replaced)
	if err != nil {
		return err
	}
	req, err := buildRequest(tokens)
	if err != nil {
		return err
	}
	// 与钉钉相同：强制 IPv4 公共 DNS，避免设备系统 DNS 解析失败
	client := resilientHTTPClient(15 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("curl http: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	log.Info("sms forward curl done",
		"status", resp.StatusCode,
		"body_preview", strings.TrimSpace(string(body)))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("curl http %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// tokenize 按 shell-like 规则把 curl 命令拆成 token。
//
// 支持单引号、双引号包围（内部不展开转义，仅去掉引号）；
// 反斜杠转义下一个字符；其余按空白分割。
func tokenize(s string) ([]string, error) {
	var (
		out     []string
		cur     bytes.Buffer
		inSingle, inDouble bool
		escape  bool
	)
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escape {
			cur.WriteByte(c)
			escape = false
			continue
		}
		switch {
		case c == '\\' && !inSingle:
			escape = true
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case (c == ' ' || c == '\t' || c == '\n' || c == '\r') && !inSingle && !inDouble:
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	if inSingle || inDouble {
		return nil, errors.New("curl: unterminated quote")
	}
	flush()
	return out, nil
}

func buildRequest(tokens []string) (*http.Request, error) {
	if len(tokens) == 0 {
		return nil, errors.New("curl: empty command")
	}
	if strings.EqualFold(tokens[0], "curl") {
		tokens = tokens[1:]
	}

	method := "GET"
	headers := http.Header{}
	var body string
	var url string

	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		switch {
		case t == "-X" || t == "--request":
			i++
			if i >= len(tokens) {
				return nil, errors.New("curl: -X requires value")
			}
			method = strings.ToUpper(tokens[i])
		case t == "-H" || t == "--header":
			i++
			if i >= len(tokens) {
				return nil, errors.New("curl: -H requires value")
			}
			if idx := strings.IndexByte(tokens[i], ':'); idx > 0 {
				k := strings.TrimSpace(tokens[i][:idx])
				v := strings.TrimSpace(tokens[i][idx+1:])
				headers.Add(k, v)
			}
		case t == "-d" || t == "--data" || t == "--data-raw" || t == "--data-binary":
			i++
			if i >= len(tokens) {
				return nil, errors.New("curl: -d requires value")
			}
			body = tokens[i]
			if method == "GET" {
				method = "POST"
			}
		case t == "-A" || t == "--user-agent":
			i++
			if i >= len(tokens) {
				return nil, errors.New("curl: -A requires value")
			}
			headers.Set("User-Agent", tokens[i])
		case strings.HasPrefix(t, "-"):
			// 未识别的 flag：吞掉下一个 token（保守处理，避免误把 URL 当 flag 值）
			if strings.HasPrefix(t, "--") && !strings.Contains(t, "=") {
				// long flag w/o value: skip alone
				continue
			}
		default:
			if url == "" {
				url = t
			}
		}
	}
	if url == "" {
		return nil, errors.New("curl: missing URL")
	}

	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		return nil, err
	}
	req.Header = headers
	if body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req, nil
}
