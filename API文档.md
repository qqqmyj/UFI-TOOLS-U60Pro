# UFI-TOOLS-U60Pro 设备本地 API 文档（附属 APK 开发用）

> 本文档面向**U60Pro 设备**开发 UFITOOLS 附属 App（Android APK / 桌面 / 脚本）的开发者。

---

## 1. 基础约定

| 项目 | 值 |
|---|---|
| Base URL（APK 侧） | `http://<设备IP>:2333` |
| API 前缀 | 普通接口 `/api/...`；ZTE 兼容协议 `/api/goform/...` 与 `/goform/...`（两者等价） |
| 编码 | UTF-8 |
| 健康检查 | `GET /healthz` → `{"ok":true,"service":"ufi-tools-u60pro"}`（**免鉴权**） |

### 1.1 通用响应约定

绝大多数“写操作”接口返回如下结构（**注意：失败时 HTTP 状态码通常仍是 200**，靠 `result` 字段区分）：

```json
// 成功
{ "result": "success" }

// 失败
{ "result": "failed", "error": "具体原因" }
```

部分新接口（APN / ADB / 插件）改用 `success` 布尔风格：

```json
{ "success": true, "data": { ... } }
{ "success": false, "error": "..." }
```

读操作各自返回业务 JSON（见各接口说明）。鉴权失败统一返回 **HTTP 401**：

```json
{ "ok": false, "error": "unauthorized", "reason": "bad signature" }
```

---

## 2. 鉴权（最重要，先看这章）

设备默认 `login_token_enabled = true`。此时**除白名单外的每个 `/api/*` 请求**都必须带齐 4 个请求头，缺一即 401：

| 请求头 | 含义 | 怎么来 |
|---|---|---|
| `kano-t` | 毫秒级时间戳字符串，如 `"1780000000123"` | 每次请求取当前时间 |
| `kano-sign` | 请求签名（小写 hex），算法见 §2.2 | 每次请求按 `kano-t` + 方法 + 路径算 |
| `X-Device-Token` | 设备级预设令牌（64 位 hex） | 调 `GET /api/need_token` 拿 `device_token`（**该接口免鉴权**） |
| `Authorization` | 用户口令凭据 = `小写(SHA256(明文密码))` | 用户输入设备密码后本地算，见 §2.3 |

> 说明：服务端首次启动会随机生成 `device_token` 并持久化；它通过免鉴权的 `/api/need_token` 公开返回，所以 APK 可以直接拉取。真正的“身份”来自 `Authorization`（用户密码哈希）。

### 2.1 免鉴权白名单

以下路径不需要任何鉴权头，可直接访问：

- 精确匹配：`/api/get_custom_head`、`/api/version_info`、`/api/need_token`、`/api/get_theme`、`/api/SELinux`
- 前缀匹配：`/api/uploads/`（上传的图片直链）
- 所有非 `/api/` 路径（静态资源、`/healthz`、`/goform/*` 走另一套——注意 `/goform/*` 仍会经过中间件，但 §2 的 4 头同样适用）

> 还有一个开关：若设备把 `login_token_enabled` 配成 `false`，则**所有**接口都免鉴权放行（出厂默认是 `true`）。可用 `GET /api/need_token` 的 `need_token` 字段判断。

### 2.2 签名算法 `kano-sign`

与前端 `requests.js` 完全一致：

```
secret  = "minikano_kOyXz0Ciz4V7wR0IeKmJFYFQ20jd"   // 固定值（可被 UFI_TOOLS_SIGN_SECRET 覆盖）
raw     = "minikano" + UPPER(method) + path + kano_t // path 是不含 query 的纯路径
mac16   = HMAC_MD5(key=secret, msg=raw)              // 16 字节
part1   = mac16[0:8]
part2   = mac16[8:16]
sign    = SHA256_hex_lower( SHA256(part1) || SHA256(part2) )  // 两段 SHA256 拼接后再 SHA256
```

要点：
- `method` 必须大写（`GET`/`POST`/`PUT`/`DELETE`）。
- `path` 是 **EscapedPath**，不含 `?query`。例如请求 `/api/goform/goform_get_cmd_process?cmd=LD` 时，签名只用 `/api/goform/goform_get_cmd_process`。
- `kano_t` 是字符串形式的毫秒时间戳，签名里用的值必须和请求头 `kano-t` 完全一致。
- 默认 `sign_clock_skew_seconds = 0`，即**不校验时间窗**（设备时钟可能不准）；APK 无需担心时间漂移导致签名过期。

#### Kotlin/Java 参考实现

```kotlin
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec
import java.security.MessageDigest

object KanoAuth {
    private const val SECRET = "minikano_kOyXz0Ciz4V7wR0IeKmJFYFQ20jd"

    private fun hmacMd5(key: ByteArray, msg: ByteArray): ByteArray {
        val mac = Mac.getInstance("HmacMD5")
        mac.init(SecretKeySpec(key, "HmacMD5"))
        return mac.doFinal(msg)
    }
    private fun sha256(b: ByteArray): ByteArray =
        MessageDigest.getInstance("SHA-256").digest(b)
    private fun hex(b: ByteArray): String =
        b.joinToString("") { "%02x".format(it) }

    /** 计算 kano-sign。method 需大写，path 不含 query，t 为毫秒时间戳字符串。*/
    fun sign(method: String, path: String, t: String): String {
        val raw = "minikano" + method.uppercase() + path + t
        val mac = hmacMd5(SECRET.toByteArray(), raw.toByteArray())
        val s1 = sha256(mac.copyOfRange(0, 8))
        val s2 = sha256(mac.copyOfRange(8, 16))
        return hex(sha256(s1 + s2))
    }

    /** Authorization 值 = 小写(SHA256(明文密码))。*/
    fun authToken(plainPassword: String): String =
        hex(sha256(plainPassword.toByteArray()))
}

// 用法：给每个请求注入 4 个头
fun applyAuthHeaders(builder: Request.Builder, method: String, path: String,
                     deviceToken: String, authToken: String) {
    val t = System.currentTimeMillis().toString()
    builder.header("kano-t", t)
    builder.header("kano-sign", KanoAuth.sign(method, path, t))
    builder.header("X-Device-Token", deviceToken)
    builder.header("Authorization", authToken)
}
```

### 2.3 `Authorization` 的取值

服务端把 `Authorization` 去掉可选的 `Bearer ` 前缀后，要求它等于 `LoginTokenSHA256`（即 `SHA256(密码)` 的小写 hex）。所以 APK 端：

```
Authorization = lowercase(hex(SHA256(用户输入的明文密码)))
```

> 前端等价代码：`KANO_TOKEN = SHA256(password).toLowerCase()`。也兼容写在 `kano-Authorization` 头里。

### 2.4 APK 推荐握手流程

```text
1. GET /api/need_token                 (免鉴权) → { need_token, device_token }
      └─ 保存 device_token；need_token=false 时后续可不带鉴权头
2. 让用户输入设备密码 → authToken = sha256hex(password)
3. （可选自检）GET /api/is_weak_token   (带4头) → 验证密码是否正确：
      - 401  → 密码错误，回到步骤 2
      - 200  → 密码正确，进入主界面
4. 之后所有 /api/* 请求都带齐 §2 的 4 个头
```

> 备注：goform 协议里还有一套 `LOGIN` + `LD`/`RD`/`AD` 的 ZTE 握手（见 §5.3），那是为兼容老前端模拟的，**不是**本服务的真实鉴权。APK 只需 §2 的 4 个头即可，**可以完全忽略 goform LOGIN**。

---

## 3. 鉴权 / 口令管理接口

| 方法 | 路径 | 鉴权 | 说明 |
|---|---|---|---|
| GET | `/api/need_token` | 免 | `{ "need_token": bool, "device_token": "..." }` |
| GET | `/api/is_weak_token` | 需 | `{ "is_weak_token": bool }`，当前口令是否为弱口令 |
| POST | `/api/set_token` | 需 | 设置新登录口令。body `{"token":"明文"}`，要求 ≥8 位且同时含字母+数字、非常见弱口令 |
| POST | `/api/update_admin_pwd` | 需 | body `{"password":"..."}`，持久化“管理密码”占位字段（U60Pro 无实际用途） |

> 设备 Web 登录密码的修改另见 §5.4 的 goform `CHANGE_PASSWORD`（会同步改后端口令与 ttyd 口令）。`set_token` 改的是 UFI-TOOLS 这层的登录口令。两者最终都写 `LoginTokenSHA256`。

---

## 4. 设备信息与状态

| 方法 | 路径 | 鉴权 | 说明 |
|---|---|---|---|
| GET | `/api/version_info` | 免 | App 版本、型号、昵称、是否已同意协议 |
| GET | `/api/SELinux` | 免 | `{"selinux":"Disabled"}`（OpenWrt 恒为 Disabled） |
| GET | `/api/device_id` | 需 | `{"device_id":"<uuid>"}`，首次访问生成并持久化 |
| GET | `/api/baseDeviceInfo` | 需 | **核心系统信息**：CPU/内存/温度/存储/电池/实时网速/流量，见 §4.1 |
| GET | `/api/connInfo` | 需 | 网络连接计数 `{result, data:{tcp,tcp_active,tcp_other,tcp6,udp,udp6,unix}}` |
| GET | `/api/usb_status` | 需 | USB / Type-C 状态（ubus 透传） |
| POST | `/api/accept_terms` | 需 | 标记已同意用户协议 |
| POST | `/api/set_nickname` | 需 | body `{"nickname":"..."}`（≤255 字符） |
| GET | `/api/get_log_status` | 需 | `{"result":"0"/"1"}` 调试日志开关 |
| POST | `/api/set_log_status` | 需 | body `{"debug_log_enabled":bool}` 或 `{"status":"0"/"1"}` |
| POST | `/api/set_wakelock_status` | 需 | body `{"status":"lock"/"unlock"}`（仅持久化，无实际效果） |
| GET | `/api/get_res_server` | 需 | `{"res_server":"https://..."}` 资源服务器地址 |
| POST | `/api/set_res_server` | 需 | body `{"res_server":"http(s)://..."}` |

### 4.1 `GET /api/baseDeviceInfo` 响应字段

```jsonc
{
  "app_ver": "0.1.1",
  "app_ver_code": "20260518",
  "model": "U60Pro",
  "client_ip": "192.168.0.123",
  "nickname": "客厅路由",
  "cpu_usage": 12.3,                 // 总 CPU 占用 %
  "mem_usage": 41.5,                 // 内存占用 %
  "cpuUsageInfo": { "cpu0": 5.1, "cpu1": 8.0 },   // 每核占用 %
  "realtime_rx_thrpt": 524288,       // 实时下行 bytes/s
  "realtime_tx_thrpt": 13107,        // 实时上行 bytes/s
  "cpuFreqInfo": { "cpu0": { "cur": 1200, "max": 2400 } }, // MHz
  "memInfo": {
    "mem_total_kb": 0, "mem_free_kb": 0, "mem_available_kb": 0,
    "mem_buffers_kb": 0, "mem_cached_kb": 0, "mem_used_kb": 0,
    "mem_usage_percent": 41.5,
    "swap_total_kb": 0, "swap_free_kb": 0, "swap_used_kb": 0, "swap_usage_percent": 0
  },
  "cpu_temp": "48000",               // 毫摄氏度（前端需 /1000 显示）
  "cpu_temp_list": [ { "type": "...", "TempMilli": 48000 } ],
  "battery_temperature": 30000,      // 毫摄氏度（有电池时）
  "internal_total_storage": 0,       // 字节
  "internal_used_storage": 0,
  "internal_available_storage": 0,
  "daily_data": 0,                   // 本日流量字节（rx+tx）
  "monthly_data": 0,                 // 本月流量字节（rx+tx）
  "battery": 0, "current_now": 0, "voltage_now": 0,  // U60Pro 无电池时全 0
  "go_version": "go1.xx"
}
```

> 温度统一是**毫摄氏度**，显示时除以 1000。无对应硬件的字段会是 `0`/`""`，APK 需容忍 0/null。

---

## 5. goform 协议（信号 / 拨号 / 网络 / 短信 / WiFi 的核心）

兼容 ZTE 老协议，挂在两组等价路径上：`/api/goform/...` 与 `/goform/...`。

- **读**：`GET /api/goform/goform_get_cmd_process?cmd=<字段列表>`
- **写**：`POST /api/goform/goform_set_cmd_process`（`application/x-www-form-urlencoded`，必带 `goformId`）

### 5.1 `GET goform_get_cmd_process` —— 读状态

- 不带 `cmd` 或 `cmd=""`：返回**全量**设备状态 map。
- `cmd=a,b,c`：只返回指定字段（逗号分隔）。支持查询别名（见下表）。

常用信号 / 网络字段（值多为字符串）：

| 字段 | 含义 |
|---|---|
| `network_type` | 制式：`5G SA`/`5G NSA`/`5G`/`4G`/`3G`/`2G`，或老代码 `20`(5G)/`13`(4G)/`0`(无服务) |
| `network_provider` | 运营商缩写（`CMCC`/`UNICOM`/`CT`...） |
| `network_provider_fullname` | 运营商英文全名（`China Mobile`...） |
| `network_signalbar` | 信号格 `0~5` |
| `lte_rsrp` `lte_rsrq` `lte_rssi` `Lte_snr` | 4G 信号（注意 `Lte_snr` 首字母大写） |
| `Lte_bands` `Lte_fcn` `Lte_bands_widths` `Lte_pci` `Lte_cell_id` | 4G 频段/频点/带宽/PCI/小区 |
| `Z5g_rsrp` `nr_rsrq` `nr_rssi` `Nr_snr` | 5G 信号（5G RSRP 字段名是 `Z5g_rsrp`） |
| `Nr_bands` `Nr_fcn` `Nr_bands_widths` `Nr_pci` `Nr_cell_id` | 5G 频段/频点/带宽/PCI/小区 |
| `lteca` `nrca` `lteca_state` `wan_lte_ca` | 载波聚合状态 |
| `imei` `imsi` `iccid` `msisdn` `sim_slot` `sim_states` `pin_status` | SIM/调制解调器 |
| `lan_ipaddr` `lan_netmask` `wan_ipaddr` `ipv6_wan_ipaddr` `mac_address` | 网络地址 |
| `month_rx_bytes` `month_tx_bytes` `day_rx_bytes` `day_tx_bytes` `total_*_bytes` | 流量统计（字节） |
| `real_rx_speed` `real_tx_speed` | 实时速率 |
| `cr_version` `wa_inner_version` `hardware_version` | 版本号 |

特殊 `cmd` 分支：

| `cmd` | 返回 |
|---|---|
| `LD` | `{"LD":"<盐值>"}`，ZTE 登录盐（仅 goform 握手用，APK 一般不需要） |
| `RD` | `{"RD":"<随机值>"}`，每次刷新 |
| `sms_data_total` | 短信列表，见 §6 |
| `web_wifi_nfc_switch` | NFC 配对开关状态 |
| `is_support_nfc_functions` | `{"is_support_nfc_functions":"0"/"1"}` |

查询别名（`cmd` 用左列，返回右列真实字段）：

| 查询别名 | 实际字段 |
|---|---|
| `queryWiFiModuleSwitch` | `WiFiModuleSwitch` `BandSteeringSwitch` |
| `queryAccessPointInfo` | `ResponseList`（WiFi 接入点数组） |
| `queryDeviceAccessControlList` | `AclMode` `BlackMacList` `WhiteMacList` `BlackNameList` `WhiteNameList` `hostNameList` |
| `queryAPNSettings` | `APN_config0..19` / `apn_mode` / `apn_wan_apn` 等 |
| `lte_band_lock` / `nr_band_lock` / `nr_nsa_band_lock` | 同名锁频字段 |
| `neighbor_cell_info` / `locked_cell_info` | 邻区 / 锁定小区信息 |

示例：

```http
GET /api/goform/goform_get_cmd_process?cmd=network_type,network_signalbar,lte_rsrp,Z5g_rsrp HTTP/1.1
（带 §2 的 4 个鉴权头）
```

### 5.2 `POST goform_set_cmd_process` —— 写操作（按 `goformId` 分发）

请求体是表单：`goformId=XXX&字段1=值1&...`。除特别说明外都返回 `{"result":"success"}` / `{"result":"failed",...}`。**未识别的 `goformId` 会兜底返回 success**。

| `goformId` | 表单字段 | 作用 |
|---|---|---|
| `CONNECT_NETWORK` | — | 打开数据连接（拨号上网） |
| `DISCONNECT_NETWORK` | — | 关闭数据连接 |
| `REBOOT_DEVICE` | — | 重启设备 |
| `SHUTDOWN_DEVICE` | — | 关机（无电池机型前端默认隐藏） |
| `SET_BEARER_PREFERENCE` | `BearerPreference` | 网络模式偏好（如自动/4G only/5G 等，字符串模式） |
| `SET_CONNECTION_MODE` | `roam_setting_option`/`dial_roam_setting_option`=`on`/`off`，`ConnectionMode` | 漫游 / 自动拨号开关 |
| `SET_SIM_SLOT` | `sim_slot`=`0`/`1`（前端槽位） | 切换 SIM 卡槽 |
| `SET_WIFI_SLEEP_INFO` | `sleep_sysIdleTimeToSleep`（秒，`0`=不休眠） | 休眠设置 |
| `setAccessPointInfo` | `SSID` `Password` `AuthMode` `EncrypType` `ChipIndex`(0=2.4G/1=5G) `AccessPointSwitchStatus` 等 | 修改 WiFi |
| `switchWiFiModule` | `SwitchOption`=`0`/`1` | WiFi 总开关 |
| `switchWiFiChip` | `ChipEnum`=`chip1`(2.4G)/`chip2`(5G) | 单频段开关 |
| `WIFI_NFC_SET` | `web_wifi_nfc_switch`=`0`/`1`，`web_wifi_nfc_flag`=`1..6` | NFC 配对 |
| `setDeviceAccessControlList` | `BlackMacList`（`;` 分隔） | MAC 黑名单（自动踢下线） |
| `DHCP_SETTING` | `lanDhcpType`(`SERVER`/`DISABLE`) `lanIp` `lanNetmask` `dhcpStart` `dhcpEnd` `dhcpLease` `dns1` `dns2` | 内网/DHCP/DNS |
| `USB_PORT_SETTING` | `usb_*` 字段 | USB 模式切换 |
| `SET_USB_NETWORK_PROTOCAL` | `usb_network_protocal` | USB 网络协议（ecm/rndis/ncm…） |
| `APN_PROC_EX` | `apn_action` + APN 参数 | APN 操作（亦可用 §7 的 REST 接口） |
| `LTE_BAND_LOCK` | `lte_band_lock` | 锁 4G 频段 |
| `NR_BAND_LOCK` | `nr_band_lock` | 锁 5G SA 频段 |
| `NR_NSA_BAND_LOCK` | `nr_nsa_band_lock` | 锁 5G NSA 频段 |
| `CELL_LOCK` | `rat`(`16`=NR) `pci` `earfcn` `band` | 锁小区 |
| `UNLOCK_ALL_CELL` | — | 解锁全部小区 |
| `RESTART_SCHEDULE_SETTING` | `restart_schedule_switch`=`0`/`1`，`restart_time`=`HH:MM` | 定时重启 |
| `DATA_LIMIT_SETTING` | `data_volume_limit_switch` `data_volume_limit_size` `traffic_clear_date` `data_volume_alert_percent` 等 | 流量限额 |
| `FLOW_CALIBRATION_MANUAL` | `data` / `time` | 流量校准 |
| `CHANGE_PASSWORD` | `oldPassword` `newPassword`（均为哈希后值） | 改设备 Web 密码（见 §5.4） |
| `SEND_SMS` / `DELETE_SMS` / `SET_MSG_READ` | 见 §6 | 短信操作 |
| `LOGIN` / `LOGIN_MULTI_USER` / `LOGOUT` | 见 §5.3 | ZTE 握手（APK 可忽略） |

示例（重启设备）：

```http
POST /api/goform/goform_set_cmd_process HTTP/1.1
Content-Type: application/x-www-form-urlencoded
（带 §2 的 4 个鉴权头）

goformId=REBOOT_DEVICE
```

### 5.3 ZTE 握手（`LOGIN`/`LD`/`RD`/`AD`）—— APK 通常无需实现

- `POST goformId=LOGIN`（或 `LOGIN_MULTI_USER`），`password = SHA256(SHA256(明文密码) + LD)`，`LD` 来自 `GET ?cmd=LD`。成功返回 `{"result":"0"}`，失败 `{"result":"1"}`。
- 这是为兼容老 ZTE 前端模拟的协议，真正鉴权仍是 §2 的 4 个头。**APK 只要带齐 4 个头即可直接调所有 goform 接口，不必先 LOGIN。**

### 5.4 修改设备登录密码

`POST goform_set_cmd_process`，`goformId=CHANGE_PASSWORD`，字段 `oldPassword`、`newPassword`（前端传的是哈希值）。成功后服务端会同步更新 `LoginTokenSHA256` 与 ttyd 口令，下次请求需用新密码重新计算 `Authorization`。

---

## 6. 短信（SMS）

### 6.1 读取短信列表

```http
GET /api/goform/goform_get_cmd_process?cmd=sms_data_total&page=0&data_per_page=500&mem_store=1&tags=10&order_by=order%20by%20id%20desc
```

| 查询参数 | 默认 | 说明 |
|---|---|---|
| `mem_store` | `-1`（自动 NV+SIM 合并） | 存储位置 |
| `tags` | `10` | 标签过滤 |
| `page` | `0` | 页码 |
| `data_per_page` | `500` | 每页条数 |
| `order_by` | — | 排序子句，如 `order by id desc` |

返回 `h.SMS.RawList(...)` 的结构（`messages` 数组，含 id/号码/正文/时间/已读标志等）。SMS 模块未启用时返回 `{"messages":[]}`。

### 6.2 发送 / 删除 / 标记已读（走 goform POST）

| `goformId` | 字段 | 说明 |
|---|---|---|
| `SEND_SMS` | `Number`（号码）、`MessageBody`（正文，支持 UCS2 编码自动解码） | 发短信，超时 20s |
| `DELETE_SMS` | `msg_id` 或 `id`（单个 `3681`，或 `3681;3682` / `3681,3682` 多个） | 删短信 |
| `SET_MSG_READ` | 同上 | 标记已读 |

示例：

```http
POST /api/goform/goform_set_cmd_process
Content-Type: application/x-www-form-urlencoded

goformId=SEND_SMS&Number=10086&MessageBody=CXLL
```

### 6.3 短信转发配置（独立 REST 接口）

读用 GET、写用 POST（JSON body），均需鉴权。保存邮件/CURL/钉钉配置后会**后台发一条测试消息**。

| 方法 | 路径 | body / 说明 |
|---|---|---|
| GET/POST | `/api/sms_forward_method` | GET 返回当前方式 `{"sms_forward_method":"SMTP"/"CURL"/"DINGTALK"}` |
| GET | `/api/sms_forward_enabled` | `{"enabled":"0"/"1"}` |
| POST | `/api/sms_forward_enabled?enable=0/1` | 开关转发（参数走 query） |
| GET/POST | `/api/sms_forward_mail` | POST body：`smtp_host` `smtp_port`(默认465) `smtp_to` `smtp_username` `smtp_password` `forward_dev_info` |
| GET/POST | `/api/sms_forward_curl` | POST body：`curl_text`（必须含 `{{sms-body}}`，可选 `{{sms-time}}`/`{{sms-from}}`） |
| GET/POST | `/api/sms_forward_dingtalk` | POST body：`webhook_url` `secret` `forward_dev_info` |
| GET/POST | `/api/sms_forward_blacklist` | POST body：`phone`（仅数字/换行/空格/+）、`keywords` |
| GET | `/api/power_status_forward_enabled` | `{"enabled":"0"/"1"}` 开关机通知 |
| POST | `/api/power_status_forward_enabled?enable=0/1` | 设置开关机通知 |

---

## 7. APN 管理（REST 接口）

仅当设备启用 APN 模块时挂载。返回 `{"success":bool,"data":...}` 风格。

| 方法 | 路径 | body / 说明 |
|---|---|---|
| GET | `/api/apn/all` | 一次性返回 `apn_mode`/`auto_apn_list`/`manu_apn_list`/`enabled_id` |
| GET | `/api/apn/mode` | 当前 APN 模式 |
| POST | `/api/apn/mode` | body `{"apn_mode":0/1}`（0=auto,1=manual） |
| GET | `/api/apn/auto` | 自动 APN 列表 |
| GET | `/api/apn/manual` | 手动 APN 列表 |
| POST | `/api/apn/manual` | 新增手动 APN，见下方字段 |
| PUT | `/api/apn/manual` | 修改手动 APN（多 `cid`/`isEnable`/`isValid` 等字段） |
| DELETE | `/api/apn/manual` | body `{"profileId":"..."}` |
| POST | `/api/apn/manual/enable` | body `{"profileId":"..."}` 启用某条 |
| GET | `/api/apn/manual/enabled` | 当前启用的手动 APN id |
| GET | `/api/apn/cid?cid=<n>` | 查指定 CID 的 APN |

新增 APN（`POST /api/apn/manual`）body：

```json
{
  "profilename": "myapn",
  "wanapn": "cmnet",
  "username": "",
  "password": "",
  "pdpType": 0,
  "pppAuthMode": 0,
  "profileId": "",
  "roamingPdpType": 0
}
```

---

## 8. 蜂窝流量历史

```http
GET /api/cellularUsage?startTime=<ms>&endTime=<ms>&method=date-range
```

| 参数 | 说明 |
|---|---|
| `startTime`/`endTime` | 毫秒时间戳（必填，缺失返回错误） |
| `method` | `date-range`（默认，按日返回）或 `mills-range`（区间合计） |

`date-range` 响应：

```json
{ "result": "success", "usage": [ { "date": "2026-06-12", "bytes": 1048576 } ] }
```

`mills-range` 响应：

```json
{ "result": "success", "usage": "1048576" }
```

---

## 9. 定时任务

| 方法 | 路径 | body / 说明 |
|---|---|---|
| POST | `/api/add_task` | `{id, time, repeatDaily, action:{...}}`，存在则覆盖 |
| POST | `/api/remove_task` | `{"id":"..."}` → `{"result":"removed"}` |
| POST | `/api/clear_task` | 清空全部 |
| GET | `/api/list_tasks` | `{"tasks":[ {id,time,repeatDaily,actionMap,key,lastRunTimestamp,hasTriggered} ]}` |
| GET | `/api/get_task?id=<id>` | 单条任务；不存在返回 404 |

`action` 是字符串键值对，描述到点要执行的操作（与前端约定一致）。

---

## 10. WiFi 二维码

```http
GET /api/wifi/qrcode?chip=0       # 0=2.4G, 1=5G
```

直接返回 **PNG 图片**（`Content-Type: image/png`），内容为标准 `WIFI:T:..;S:..;P:..;;` 二维码。无 WiFi 数据时返回 `{"result":"failed",...}`。

---

## 11. 上传 / 图片

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/upload_img` | `multipart/form-data`，字段名 `file`；仅图片扩展（png/jpg/jpeg/gif/webp/svg/bmp/ico）；≤10MB。成功 `{"result":"success","url":"/uploads/<name>"}` |
| POST | `/api/upload_file` | **通用文件上传**。`multipart/form-data`：`file`=文件本体（必填）、`path`=目标目录（可选，绝对路径，不带则用默认 `/data/plugins/upload`）。不限扩展名，单文件 ≤500MB；文件名只取 basename 防穿越，目录不存在则创建，同名覆盖。成功 `{"result":"success","path":"<绝对路径>","name":"<文件名>","size":<字节>}`。与 `run_shell` 同级信任（已登录 root 会话才进得来），供内置"上传文件管理"/文件管理器落盘任意路径用。 |
| POST | `/api/delete_img` | body `{"file_name":"abc.png"}`（仅 basename） |
| GET | `/api/list_uploads` | `{"result":"success","files":[{name,size,mtime,url}]}` |
| POST | `/api/delete_all_uploads_data` | 清空 uploads |
| GET | `/api/uploads/{name}` | **免鉴权**直链访问图片。完整地址需带 `/api` 前缀：`/api/uploads/<name>` |

> 注意上传返回的 `url` 是 `/uploads/<name>`（不含 `/api`），实际访问要拼成 `/api/uploads/<name>`。

---

## 12. 主题 / 自定义头部

| 方法 | 路径 | 鉴权 | 说明 |
|---|---|---|---|
| GET | `/api/get_theme` | 免 | 返回主题 key/value 对象，首次为 `{}` |
| POST | `/api/set_theme` | 需 | body 任意 JSON 对象，原样落地 |
| GET | `/api/get_custom_head` | 免 | `{"text":"<HTML/JS>"}` 自定义注入头（插件机制） |
| POST | `/api/set_custom_head` | 需 | body `{"text":"..."}`，≤5MB |

---

## 13. OTA 自更新（更新 U60Pro 主程序自身）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/check_update` | 从插件商店查更新：`{result,has_update,updates,changelog,name,download_url}` |
| POST | `/api/download_update` | body `{"url":"<https URL>"}`，立即返回 success，后台下载 |
| GET | `/api/download_update_status` | `{status:"idle/downloading/done/error", percent:N, error?,message?}` |
| POST | `/api/install_update` | 校验已下载文件 → 原子替换二进制 → 自重启 |
| GET | `/api/auto_update/config` | 后台静默升级配置（仅插件模块启用时） |
| POST | `/api/auto_update/config` | body 可选 `{enabled:bool, idle_window_min:int}` |

---

## 14. 插件商店（设备本地代理）

> 设备 UI 不直连云端商店，而是经本地这些代理（详见项目内 `plugin-store-architecture` 说明）。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/plugins_store` | 插件列表（兼容旧前端） |
| GET | `/api/plugin/list?type=&search=` | 插件列表，每项带 `download_url` |
| POST | `/api/plugin/install` | body `{"public_name":"12.lua","install_dir":""}` |
| POST | `/api/plugin/uninstall` | body `{"name":"..."}` |
| GET | `/api/plugin/notifications` | 商店通知 |
| POST | `/api/plugin/notification/read` | 标记通知已读 |
| GET | `/api/plugin/update/check` | 检查插件更新 |
| GET | `/api/plugin/changelog` | 更新日志（`text/markdown`） |
| GET | `/api/plugin/download?public_name=` | 代理下载插件文件 |
| GET | `/api/plugin/update/download?path=` | 代理下载更新包 |

---

## 15. 终端 / Shell / ADB / 反向代理

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/run_shell` | body `{"cmd":"...","timeout":<ms>}` → `{"success":bool,"content":"<stdout+stderr>"}`。**root 执行任意命令**，已登录会话才进得来，10 分钟硬上限 |
| GET | `/api/hasTTYD?port=N` | TCP 探测端口，`{"code":"200"/"0","ip":"host:port"}` |
| GET | `/api/ttyd/status` | ttyd 运行状态 |
| POST | `/api/ttyd/start` | body `{"port":1146}` 启动 web 终端 |
| POST | `/api/ttyd/stop` | 停止 |
| GET | `/api/adb/status` | USB/ADB 状态（ubus） |
| GET | `/api/adb_alive` | `{"alive":bool,"mode":"debug"...}` |
| POST | `/api/adb/mode` | body `{"mode":"debug"}` |
| GET/POST | `/api/proxy/--<目标URL>` | 通用反向代理（路径里嵌原始 URL，不经 ServeMux 折叠） |

> `/api/run_shell` 极其强大且危险（root 任意命令），是兼容 minikano 浏览器插件 `runShellWithRoot` 用的。APK 若用它做高级功能，务必谨慎处理用户输入。

---

## 16. 典型 APK 调用流程示例

### 16.1 启动 + 登录 + 拉信号

```text
GET  /api/need_token                      → 存 device_token，判断 need_token
（用户输入密码）authToken = sha256hex(pwd)
GET  /api/is_weak_token                    → 200=密码对 / 401=密码错
GET  /api/baseDeviceInfo                   → 渲染系统状态
GET  /api/goform/goform_get_cmd_process?cmd=network_type,network_signalbar,lte_rsrp,Z5g_rsrp,network_provider
                                           → 渲染信号面板（建议每 3~5s 轮询）
```

### 16.2 发短信

```text
GET  /api/goform/goform_get_cmd_process?cmd=sms_data_total&page=0&data_per_page=50&order_by=order by id desc
POST /api/goform/goform_set_cmd_process    body: goformId=SEND_SMS&Number=10086&MessageBody=CXLL
POST /api/goform/goform_set_cmd_process    body: goformId=SET_MSG_READ&msg_id=3681
```

### 16.3 切换数据连接 / 重启

```text
POST /api/goform/goform_set_cmd_process    body: goformId=DISCONNECT_NETWORK
POST /api/goform/goform_set_cmd_process    body: goformId=CONNECT_NETWORK
POST /api/goform/goform_set_cmd_process    body: goformId=REBOOT_DEVICE
```

---

## 17. 注意事项与坑

1. **每个请求都要重算 `kano-t` 和 `kano-sign`**，签名只对“不含 query 的路径”有效。
2. 写操作失败时 **HTTP 仍是 200**，必须看 `result`/`success` 字段，不能只看状态码。
3. goform 是 `x-www-form-urlencoded`，**不是 JSON**；REST 接口（APN/SMS 转发/任务等）多为 JSON body。
4. 未识别的 `goformId` 会兜底 success，所以拼错 `goformId` 不会报错——自测时注意核对字段名。
5. 信号字段大小写不统一（如 `lte_rsrp` 小写但 `Lte_snr`/`Z5g_rsrp` 首字母大写），按 §5.1 表照抄。
6. 无对应硬件的字段返回 `0`/`""` 而非省略，APK 解析要容忍空值。
7. `X-Device-Token` 是设备级密钥，**每台设备不同**，必须运行时从 `/api/need_token` 取，不能写死。
8. 改密码（`set_token` 或 goform `CHANGE_PASSWORD`）后，旧 `Authorization` 立即失效，需用新密码重算。
9. 若设备 `login_token_enabled=false`，所有接口免鉴权——可据此简化，但生产环境默认是开启的。

---

*文档基于 `internal/api/*.go`、`internal/auth/*.go`、`internal/mapper/mapper.go`、`internal/config/config.go` 源码与前端 `web-page-main/script/requests.js` 实现整理。接口随固件版本可能调整，以源码为准。*
