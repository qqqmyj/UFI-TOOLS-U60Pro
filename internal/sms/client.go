// Package sms 通过 ubus `zwrt_wms.*` 读写短信，并把"新短信"事件交给 Poller 上报给上层。
//
// 底层接口（参考 open-u60-pro 项目）：
//
//	ubus call zwrt_wms zte_libwms_get_sms_data '{"tags":1,"page":0,"data_per_page":20,"mem_store":1,"order_by":"order by id desc"}'
//	ubus call zwrt_wms zte_libwms_send_sms    '{"number":"+8613...","message_body":"<UCS-2 hex>","encode_type":"UNICODE","sms_time":"YY;MM;DD;HH;MM;SS;+TZ","id":"-1"}'
//	ubus call zwrt_wms zwrt_wms_delete_sms    '{"id":"3681;3682;"}'
//
// 与 AT 通道相比：单次 ubus call 即可拿到所有字段，无需逐行解析 +CMGL 响应；
// 短信号码 / 内容可能以 UCS-2 hex 编码，本包统一解码为 UTF-8。
package sms

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/ubus"
)

// Message 一条本地短信。
type Message struct {
	Index  int       `json:"index"`
	From   string    `json:"from"`
	Body   string    `json:"body"`
	Time   time.Time `json:"time"`
	Status string    `json:"status"` // 数值（来自 tag）：0=read,1=unread,...
}

// Client 是基于 ubus 的 SMS 客户端。
type Client struct {
	ubus *ubus.Client
}

// New 用 ubus 客户端构造 SMS 客户端。传 nil 会使用默认 ubus 实例。
func New(u *ubus.Client) *Client {
	if u == nil {
		u = ubus.New(0)
	}
	return &Client{ubus: u}
}

// List 列出收件箱中的短信（含已读/未读）。
//
// ZTE 固件 bug：mem_store=2(all) 会漏掉 SIM 中的短信，因此分别用 NV(1) 与 SIM(0) 拉取再去重。
// 失败时返回空列表 + nil error（视为"暂无可读"，让上层 poller 不抖动）。
func (c *Client) List(ctx context.Context) ([]Message, error) {
	all := make([]Message, 0, 32)
	seen := make(map[int]struct{})
	for _, store := range []int{1, 0} { // 1=NV，0=SIM
		msgs := c.queryStore(store)
		for _, m := range msgs {
			if _, ok := seen[m.Index]; ok {
				continue
			}
			seen[m.Index] = struct{}{}
			all = append(all, m)
		}
	}
	return all, nil
}

// RawList 直接调 ubus `zwrt_wms.zte_libwms_get_sms_data`,返回原样 map(包含 messages 数组)。
//
// 与 List 的区别:
//   - RawList 保留固件原始字段(id、number、content、date、tag),供 ZTE goform 前端兼容;
//   - List 把 number/content 做了 UCS-2 解码并归一化为 Go 结构。
//
// **重要的编码契约**(与 UFI-TOOLS web 前端 `decodeBase64(item.content)` 对齐):
//   - number 字段:仅做 UCS-2 hex → UTF-8 解码后**明文**返回。
//     手机号只可能是 +/数字,不存在需要 base64 兜底的特殊字符;前端 `${item.number}`、
//     `dataset.smsPhone` 都按明文直接消费,不调用 decodeBase64。
//   - content 字段:UCS-2 hex → UTF-8 解码后再 base64 编码返回。
//     短信正文可能含 HTML/控制字符/引号,经 base64 兜底可安全嵌入到 DOM 属性、
//     JSON 字符串、HTML 模板中;前端读取时统一走 `decodeBase64(item.content)`。
//   - 这是 UFI-TOOLS http-server 版本的私有约定,不是 ZTE 原协议。
//
// 已知 ZTE 固件 quirk:
//   - `mem_store=2`(all) 会漏掉 SIM 中的短信 → 我们改用 NV(1) + SIM(0) 两次拉取合并。
//   - `tags=100`(UFI-TOOLS web 前端硬编码)在 U60Pro 固件上返回 `Invalid command`,
//     实际可用值为 `tags=10` → 自动多 tag 兜底合并,避免前端"短信列表空白"。
func (c *Client) RawList(memStore, tags, page, dataPerPage int, orderBy string) map[string]any {
	if dataPerPage <= 0 {
		dataPerPage = 50
	}
	if orderBy == "" {
		orderBy = "order by id desc"
	}

	// 调用方明确指定 store(0/1) 时只查那个;未指定(memStore<0)或 2(all,固件 bug)时合并 NV+SIM。
	stores := []int{memStore}
	if memStore < 0 || memStore == 2 {
		stores = []int{1, 0}
	}

	// 多 tag 兜底:前端传的原值 + (10) + (1)。重复值会被去重。
	tagCandidates := dedupInts([]int{tags, 10, 1})

	merged := make([]any, 0, dataPerPage)
	seen := make(map[int]struct{})
	for _, tag := range tagCandidates {
		for _, store := range stores {
			params := map[string]any{
				"tags":          tag,
				"page":          page,
				"data_per_page": dataPerPage,
				"mem_store":     store,
				"order_by":      orderBy,
			}
			res := c.ubus.Call("zwrt_wms", "zte_libwms_get_sms_data", params)
			if ubus.HasError(res) {
				log.Debug("sms RawList probe failed",
					"tags", tag, "mem_store", store, "err", res["error"])
				continue
			}
			arr, _ := res["messages"].([]any)
			if arr == nil {
				if v, ok := res["sms"].([]any); ok {
					arr = v
				} else if v, ok := res["data"].([]any); ok {
					arr = v
				}
			}
			log.Debug("sms RawList probe ok",
				"tags", tag, "mem_store", store, "count", len(arr))
			for _, item := range arr {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				id := anyToInt(m["id"])
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}

				// 1) number: 仅做 UCS-2 hex → UTF-8 解码,直接返回明文;
				//    手机号字符集天然安全,不需要 base64 兜底,前端按明文消费。
				// 2) content: UCS-2 hex → UTF-8 解码后再 base64 编码;
				//    短信正文可能含特殊字符,base64 兜底后前端 decodeBase64 还原。
				if s, ok := m["number"].(string); ok {
					m["number"] = DecodeMaybeUCS2(s)
				}
				if s, ok := m["content"].(string); ok {
					// content 一定是 UCS-2 hex, 用 DecodeUCS2Hex(纯数字短信也能正确解码)。
					m["content"] = encodeUTF8Base64(DecodeUCS2Hex(s))
				}
				// tag 强制 string 类型(前端模板 item.tag == '3' 期望 string);
				// 部分固件返回 number,统一转换。
				if v, ok := m["tag"]; ok {
					m["tag"] = anyToString(v)
				}
				// id 强制 int 类型。
				if v, ok := m["id"]; ok {
					m["id"] = anyToInt(v)
				}
				merged = append(merged, m)
			}
		}
	}

	return map[string]any{
		"messages":       merged,
		"sms_cnt":        len(merged),
		"sms_total":      len(merged),
		"sms_data_total": len(merged),
	}
}

// encodeUTF8Base64 把 UTF-8 字符串编码为标准 base64,与前端 decodeBase64 配套。
func encodeUTF8Base64(s string) string {
	if s == "" {
		return ""
	}
	return base64.StdEncoding.EncodeToString([]byte(s))
}

// dedupInts 保持原顺序对 int 切片去重。
func dedupInts(in []int) []int {
	seen := make(map[int]struct{}, len(in))
	out := make([]int, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func (c *Client) queryStore(memStore int) []Message {
	// 老的 queryStore 用 tags=1(收件箱),poller 转发需要拿到未读。
	// 某些固件 tags=1 直接返回空,而 tags=10 能拿到 → 也尝试 10。
	out := make([]Message, 0, 32)
	seenID := make(map[int]struct{})
	for _, tag := range []int{1, 10} {
		res := c.ubus.Call("zwrt_wms", "zte_libwms_get_sms_data", map[string]any{
			"tags":          tag,
			"page":          0,
			"data_per_page": 50,
			"mem_store":     memStore,
			"order_by":      "order by id desc",
		})
		if ubus.HasError(res) {
			continue
		}
		raw, _ := res["messages"].([]any)
		if raw == nil {
			if v, ok := res["sms"].([]any); ok {
				raw = v
			} else if v, ok := res["data"].([]any); ok {
				raw = v
			}
		}
		for _, item := range raw {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			msg := parseUbusMessage(m)
			if _, dup := seenID[msg.Index]; dup {
				continue
			}
			seenID[msg.Index] = struct{}{}
			out = append(out, msg)
		}
	}
	return out
}

// Send 发送一条短信。phone 仅允许数字 + 前导 '+'。
func (c *Client) Send(ctx context.Context, phone, body string) error {
	if !isValidPhone(phone) {
		return errors.New("sms: invalid phone")
	}
	if body == "" {
		return errors.New("sms: empty body")
	}
	res := c.ubus.Call("zwrt_wms", "zte_libwms_send_sms", map[string]any{
		"number":       phone,
		"message_body": encodeUCS2Hex(body),
		"encode_type":  "UNICODE",
		"sms_time":     formatSMSTime(time.Now()),
		"id":           "-1",
	})
	if ubus.HasError(res) {
		return fmt.Errorf("sms send: %v", res["error"])
	}
	// 部分固件 result=3 表示成功
	if r, ok := res["result"]; ok {
		switch v := r.(type) {
		case string:
			if v == "3" || v == "0" || v == "success" {
				return nil
			}
		case float64:
			if v == 3 || v == 0 {
				return nil
			}
		}
	}
	return nil
}

// Delete 删除指定索引的短信。
func (c *Client) Delete(ctx context.Context, idx int) error {
	res := c.ubus.Call("zwrt_wms", "zwrt_wms_delete_sms", map[string]any{
		"id": fmt.Sprintf("%d;", idx),
	})
	if ubus.HasError(res) {
		return fmt.Errorf("sms delete %d: %v", idx, res["error"])
	}
	return nil
}

// UnreadCount 返回未读短信总数(设备/NV + SIM)。
// 来自 ubus zwrt_wms_get_wms_capacity 的 sms_dev_unread_num + sms_sim_unread_num,
// 与中兴原生网页一致(用于 #SMS 按钮右上角的新短信红点)。
func (c *Client) UnreadCount(ctx context.Context) (int, error) {
	res := c.ubus.Call("zwrt_wms", "zwrt_wms_get_wms_capacity", map[string]any{})
	if ubus.HasError(res) {
		return 0, fmt.Errorf("sms capacity: %v", res["error"])
	}
	return anyToInt(res["sms_dev_unread_num"]) + anyToInt(res["sms_sim_unread_num"]), nil
}

// MarkRead 把短信标记为已读 / 未读。tag=0 已读，tag=1 未读。
func (c *Client) MarkRead(ctx context.Context, idx, tag int) error {
	res := c.ubus.Call("zwrt_wms", "zwrt_wms_modify_tag", map[string]any{
		"id":  strconv.Itoa(idx),
		"tag": tag,
	})
	if ubus.HasError(res) {
		return fmt.Errorf("sms mark %d: %v", idx, res["error"])
	}
	return nil
}

// parseUbusMessage 把 ubus 返回的单条短信记录归一化为 Message。
//
// ZTE 字段名常见：id, number, content, date, tag。
// number/content 可能是 UCS-2 hex。
func parseUbusMessage(m map[string]any) Message {
	out := Message{}

	out.Index = anyToInt(m["id"])
	out.From = decodeMaybeUCS2(anyToString(m["number"]))
	out.Body = DecodeUCS2Hex(anyToString(m["content"])) // content 必为 UCS-2 hex, 纯数字也要解码
	out.Status = anyToString(m["tag"])
	out.Time = parseZteSCTS(anyToString(m["date"]))
	return out
}

func anyToString(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case float64:
		return strconv.FormatFloat(s, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(s)
	default:
		return ""
	}
}

func anyToInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(n))
		return i
	}
	return 0
}

// decodeMaybeUCS2 检测字符串是否是 UCS-2 hex（全 hex、长度 4 的倍数），是则解码。
func decodeMaybeUCS2(s string) string {
	return DecodeMaybeUCS2(s)
}

// DecodeMaybeUCS2 用于「可能是纯数字字面量」的字段(主要是短信号码 number)。
//
// 判定策略(尽量避免误伤固件返回的纯数字串, 如电话号码 / id):
//  1. 必须全 hex + 长度是 4 的倍数;
//  2. **至少含一个 a-f / A-F 字符**;纯数字字符串(如电话号码、id "1234")
//     虽然符合 hex 形式,但本身就是字面量, 不能误解码, 直接原值返回;
//  3. 解码后的所有 code point 不能含非空白控制字符。
//
// 注意: 短信正文 content / 发送 body 一定是 UCS-2 hex, 不能用本函数(纯数字短信会漏解码),
// 应改用 DecodeUCS2Hex。
func DecodeMaybeUCS2(s string) string { return decodeUCS2(s, true) }

// DecodeUCS2Hex 用于「内容必为 UTF-16BE hex」的字段:发送时的 MessageBody, 以及短信记录的 content。
// 这类字段一定是 UCS-2 hex, 因此无条件解码——与 DecodeMaybeUCS2 的区别在于**不要求含 a-f**。
//
// 为什么需要它:纯数字短信(如 "123456")编码成 "003100320033003400350036", 全是十进制数字、
// 没有 a-f。若沿用"必须含 a-f"的启发式:
//   - 发送时会把 body 当明文下发, 再被 Send 二次编码, 收件人收到一串数字;
//   - 显示/转发时会把 content 当明文原样返回, 列表里看到的是一串 0031... hex。
// 只对「号码」这类纯数字字面量字段才需要那条启发式, content / body 不需要。
func DecodeUCS2Hex(s string) string { return decodeUCS2(s, false) }

// decodeUCS2 是上面两个公开函数的共同实现。
// requireAlpha=true 时需至少一个 a-f 字符才解码(接收路径用, 避免误伤纯数字串)。
func decodeUCS2(s string, requireAlpha bool) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s)%4 != 0 {
		return s
	}
	hasAlpha := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			// ok
		case (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
			hasAlpha = true
		default:
			return s
		}
	}
	if requireAlpha && !hasAlpha {
		return s
	}
	raw, err := hex.DecodeString(s)
	if err != nil {
		return s
	}
	codes := make([]uint16, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		codes = append(codes, uint16(raw[i])<<8|uint16(raw[i+1]))
	}
	for _, c := range codes {
		if c < 0x20 && c != 0x09 && c != 0x0A && c != 0x0D {
			return s
		}
	}
	return string(utf16.Decode(codes))
}

// encodeUCS2Hex 把字符串编码为 UTF-16BE hex（大写），与 ZTE 固件 encodeUCS2Hex 相同。
func encodeUCS2Hex(s string) string {
	codes := utf16.Encode([]rune(s))
	var b strings.Builder
	b.Grow(len(codes) * 4)
	for _, c := range codes {
		fmt.Fprintf(&b, "%04X", c)
	}
	return b.String()
}

// formatSMSTime 生成 ZTE 期望的 "YY;MM;DD;HH;MM;SS;+TZ" 时间串。
func formatSMSTime(t time.Time) string {
	_, off := t.Zone()
	hours := off / 3600
	sign := "+"
	if hours < 0 {
		sign = ""
	}
	return fmt.Sprintf("%02d;%02d;%02d;%02d;%02d;%02d;%s%d",
		t.Year()%100, int(t.Month()), t.Day(),
		t.Hour(), t.Minute(), t.Second(), sign, hours)
}

// parseZteSCTS 解析 ZTE 的时间字段 "YY,MM,DD,HH,MM,SS,+TZ" 或 ";" 分隔。
// 解析失败回退到 time.Now()，避免 poller 丢弃刚收到的短信。
func parseZteSCTS(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Now()
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';'
	})
	if len(parts) < 6 {
		return time.Now()
	}
	y, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
	mo, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
	d, _ := strconv.Atoi(strings.TrimSpace(parts[2]))
	h, _ := strconv.Atoi(strings.TrimSpace(parts[3]))
	mi, _ := strconv.Atoi(strings.TrimSpace(parts[4]))
	se, _ := strconv.Atoi(strings.TrimSpace(parts[5]))
	if mo < 1 || mo > 12 {
		return time.Now()
	}
	return time.Date(2000+y, time.Month(mo), d, h, mi, se, 0, time.Local)
}

// isValidPhone 短信号码：可选 '+'、长度 3-20、其余仅数字。
func isValidPhone(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '+' {
		s = s[1:]
	}
	if len(s) < 3 || len(s) > 20 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
