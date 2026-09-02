function SHA256(e) { function t(e, t) { var n = (65535 & e) + (65535 & t); return (e >> 16) + (t >> 16) + (n >> 16) << 16 | 65535 & n } function n(e, t) { return e >>> t | e << 32 - t } function r(e, t) { return e >>> t } function o(e, t, n) { return e & t ^ ~e & n } function i(e, t, n) { return e & t ^ e & n ^ t & n } function a(e) { return n(e, 2) ^ n(e, 13) ^ n(e, 22) } function s(e) { return n(e, 6) ^ n(e, 11) ^ n(e, 25) } function c(e) { return n(e, 7) ^ n(e, 18) ^ r(e, 3) } function u(e) { return n(e, 17) ^ n(e, 19) ^ r(e, 10) } var l = 8, d = 1; return e = function (e) { e = e.replace(/\\r\\n/g, "\\n"); for (var t = "", n = 0; n < e.length; n++) { var r = e.charCodeAt(n); r < 128 ? t += String.fromCharCode(r) : r > 127 && r < 2048 ? (t += String.fromCharCode(r >> 6 | 192), t += String.fromCharCode(63 & r | 128)) : (t += String.fromCharCode(r >> 12 | 224), t += String.fromCharCode(r >> 6 & 63 | 128), t += String.fromCharCode(63 & r | 128)) } return t }(e), function (e) { for (var t = d ? "0123456789ABCDEF" : "0123456789abcdef", n = "", r = 0; r < 4 * e.length; r++)n += t.charAt(e[r >> 2] >> 8 * (3 - r % 4) + 4 & 15) + t.charAt(e[r >> 2] >> 8 * (3 - r % 4) & 15); return n }(function (e, n) { var r, l, d, p, h, f, m, g, _, b, v, $, S = new Array(1116352408, 1899447441, 3049323471, 3921009573, 961987163, 1508970993, 2453635748, 2870763221, 3624381080, 310598401, 607225278, 1426881987, 1925078388, 2162078206, 2614888103, 3248222580, 3835390401, 4022224774, 264347078, 604807628, 770255983, 1249150122, 1555081692, 1996064986, 2554220882, 2821834349, 2952996808, 3210313671, 3336571891, 3584528711, 113926993, 338241895, 666307205, 773529912, 1294757372, 1396182291, 1695183700, 1986661051, 2177026350, 2456956037, 2730485921, 2820302411, 3259730800, 3345764771, 3516065817, 3600352804, 4094571909, 275423344, 430227734, 506948616, 659060556, 883997877, 958139571, 1322822218, 1537002063, 1747873779, 1955562222, 2024104815, 2227730452, 2361852424, 2428436474, 2756734187, 3204031479, 3329325298), y = new Array(1779033703, 3144134277, 1013904242, 2773480762, 1359893119, 2600822924, 528734635, 1541459225), C = new Array(64); e[n >> 5] |= 128 << 24 - n % 32, e[15 + (n + 64 >> 9 << 4)] = n; for (var _ = 0; _ < e.length; _ += 16) { r = y[0], l = y[1], d = y[2], p = y[3], h = y[4], f = y[5], m = y[6], g = y[7]; for (var b = 0; b < 64; b++)C[b] = b < 16 ? e[b + _] : t(t(t(u(C[b - 2]), C[b - 7]), c(C[b - 15])), C[b - 16]), v = t(t(t(t(g, s(h)), o(h, f, m)), S[b]), C[b]), $ = t(a(r), i(r, l, d)), g = m, m = f, f = h, h = t(p, v), p = d, d = l, l = r, r = t(v, $); y[0] = t(r, y[0]), y[1] = t(l, y[1]), y[2] = t(d, y[2]), y[3] = t(p, y[3]), y[4] = t(h, y[4]), y[5] = t(f, y[5]), y[6] = t(m, y[6]), y[7] = t(g, y[7]) } return y }(function (e) { for (var t = Array(), n = (1 << l) - 1, r = 0; r < e.length * l; r += l)t[r >> 5] |= (e.charCodeAt(r / l) & n) << 24 - r % 32; return t }(e), e.length * l)) }
function gsmEncode(text) { function encodeText(text) { let encoded = []; for (let i = 0; i < text.length; i++) { const char = text[i]; const codePoint = char.codePointAt(0); if (codePoint <= 0xFFFF) { encoded.push((codePoint >> 8) & 0xFF); encoded.push(codePoint & 0xFF) } else { const highSurrogate = 0xD800 + ((codePoint - 0x10000) >> 10); const lowSurrogate = 0xDC00 + ((codePoint - 0x10000) & 0x3FF); encoded.push((highSurrogate >> 8) & 0xFF); encoded.push(highSurrogate & 0xFF); encoded.push((lowSurrogate >> 8) & 0xFF); encoded.push(lowSurrogate & 0xFF) } } return encoded } function toHexString(byteArray) { return byteArray.map(byte => byte.toString(16).padStart(2, '0')).join('') } const encodedBytes = encodeText(text); return toHexString(encodedBytes) }

// 设备型号 -> 商品友好名映射 (供页面标题/型号文本使用)
// 后端返回的 model 是 SOC 内部代号 (例: MU5250),映射到用户感知的商品名 (例: U60Pro)
const DEVICE_MODEL_ALIAS = {
    MU5250: 'U60Pro',
}

// 把原始 model (如 "MU5250") 转成友好名 (如 "U60Pro"),无映射时原样返回
function friendlyModelName(model) {
    if (!model && model !== 0) return ''
    const key = String(model).trim().toUpperCase()
    return DEVICE_MODEL_ALIAS[key] || String(model).trim()
}

// 中国大陆手机号补 + 号: 8613018111111 -> +8613018111111, 13018111111 -> +8613018111111
function formatMsisdn(num) {
    if (num === undefined || num === null) return num
    const s = String(num).trim().replace(/[\s-]/g, '')
    if (!s) return s
    if (s.startsWith('+')) return s
    if (/^00\d{10,}$/.test(s)) return '+' + s.slice(2)   // 00 + 国家码 + 号码
    if (/^861\d{10}$/.test(s)) return '+' + s             // 86 + 11 位手机号
    if (/^1\d{10}$/.test(s)) return '+86' + s             // 裸 11 位手机号
    return s
}
//注意，如果是在f50本机内发起请求，请将请求端口更改为8080
let KANO_baseURL = '/api'
let KANO_PASSWORD = null
let KANO_TOKEN = null
let ACCEPT_TERMS = false
let KANO_COOKIE = null

let loginMethod = localStorage.getItem('login_method') == "1" ? "1" : "0"; //1新方法，0旧方法

// 最近一次 login() 失败的原因，供 UI 区分提示：
//   'password' 某兴后台密码错误 / 'token' 身份口令错误(鉴权 401) / 'network' 网络或其它错误 / null 成功
let LAST_LOGIN_ERROR = null
const getLastLoginError = () => LAST_LOGIN_ERROR

const originFetch = window.fetch;

// 包装fetch
(() => {
    const of = window.fetch;

    function hmacSignature(secret, data) {
        const hmacMd5 = CryptoJS.HmacMD5(data, secret);
        const hmacMd5Bytes = CryptoJS.enc.Hex.parse(hmacMd5.toString());

        const mid = Math.floor(hmacMd5Bytes.sigBytes / 2);
        const part1 = CryptoJS.lib.WordArray.create(hmacMd5Bytes.words.slice(0, mid / 4), mid);
        const part2 = CryptoJS.lib.WordArray.create(hmacMd5Bytes.words.slice(mid / 4), mid);

        const sha1 = CryptoJS.SHA256(part1);
        const sha2 = CryptoJS.SHA256(part2);
        const finalHash = CryptoJS.SHA256(sha1.concat(sha2));

        return finalHash.toString(CryptoJS.enc.Hex);
    }

    window.fetch = async (input, init = {}) => {
        const headers = new Headers(init.headers || {});
        const t = Date.now();
        const method = (init.method || 'GET').toUpperCase();

        //无感验证anyProxy
        if (input.startsWith('/api/proxy')) {
            let _token = common_headers.authorization
            if (!_token) {
                _token = localStorage.getItem('kano_sms_token')
            }
            if (_token) {
                headers.set('authorization', _token)
            }
        }

        // 提取纯路径（不含 query）
        let urlPath = '';
        try {
            const url = new URL(input, window.location.origin);
            urlPath = url.pathname;
        } catch (e) {
            console.warn('无效的URL:', input);
            urlPath = input; // fallback
        }
        // 没啥用，只是起到混淆作用
        const signature = hmacSignature('minikano_kOyXz0Ciz4V7wR0IeKmJFYFQ20jd', 'minikano' + method + urlPath + t);

        headers.set('kano-t', t);
        headers.set('kano-sign', signature);

        // 系统预设身份口令：X-Device-Token
        const deviceToken = localStorage.getItem('kano_device_token');
        if (deviceToken) {
            headers.set('X-Device-Token', deviceToken);
        }

        const newInit = {
            ...init,
            headers,
        };
        return of(input, newInit);
    };
})();

//登录
const common_headers = {
    "referer": KANO_baseURL + '/index.html',
    "host": KANO_baseURL,
    "origin": KANO_baseURL,
    "authorization": KANO_TOKEN
}

// 以 goformId 走某兴 LOGIN 流程，按失败原因写入 LAST_LOGIN_ERROR 并返回 cookie/null。
const doLogin = async (goformId, extra = {}) => {
    LAST_LOGIN_ERROR = null
    try {
        const ld = await getLD()
        // 身份口令(Authorization / X-Device-Token)错误时，鉴权中间件直接返回 401/403
        if (ld && (ld.__httpStatus == 401 || ld.__httpStatus == 403)) {
            LAST_LOGIN_ERROR = 'token'
            return null
        }
        const LD = ld && ld.LD
        if (!LD) {
            LAST_LOGIN_ERROR = 'network'
            return null
        }

        const pwd = SHA256(SHA256(KANO_PASSWORD) + LD)
        const body = new URLSearchParams({
            "goformId": goformId,
            "isTest": "false",
            "password": pwd,
            "user": "admin",
            ...extra,
        })
        const res = await fetch(KANO_baseURL + "/goform/goform_set_cmd_process", {
            method: "POST",
            headers: {
                ...common_headers,
                "content-Type": "application/x-www-form-urlencoded; charset=UTF-8",
            },
            body
        })
        // 口令错误 → 鉴权层 401/403
        if (res.status == 401 || res.status == 403) {
            LAST_LOGIN_ERROR = 'token'
            return null
        }
        const res_data = await res.json()
        const result = res_data == null ? undefined : res_data.result
        // 鉴权层已放行(非 401)，登录仍失败即"某兴后台密码错误"：
        //   本服务(U60Pro)失败返回 result==1 并删除 kano-cookie；老 ZTE 固件返回 result==3。
        //   成功返回 result==0 并下发 kano-cookie —— 以 cookie 是否下发作为最终成功标志。
        if (result == '1' || result == 1 || result == '3' || result == 3) {
            LAST_LOGIN_ERROR = 'password'
            return null
        }
        const ckHeader = res.headers.get('kano-cookie')
        if (!ckHeader) {
            // 已通过鉴权但未拿到会话 cookie，等同密码校验未通过
            LAST_LOGIN_ERROR = 'password'
            return null
        }
        const ck = ckHeader.split(';')[0]
        KANO_COOKIE = ck
        return ck
    }
    catch {
        LAST_LOGIN_ERROR = 'network'
        return null
    }
}

const login1 = async () => doLogin("LOGIN")

let login2 = async () => doLogin("LOGIN_MULTI_USER", { "IP": "localhost" })

let login = async () => {
    if (loginMethod == '1') {
        return await login2()
    }
    return await login1()
}

const logout = async (cookie) => {
    const AD = await processAD(cookie)
    const body = new URLSearchParams({
        "goformId": "LOGOUT",
        "isTest": "false",
        AD: AD
    })
    const res = await fetch(KANO_baseURL + "/goform/goform_set_cmd_process", {
        method: "POST",
        headers: {
            ...common_headers,
            "content-Type": "application/x-www-form-urlencoded; charset=UTF-8",
            // "content-Length": body.toString().length
        },
        body
    })
    return await res.text()
}

const getLD = async () => {
    const res = await fetch(KANO_baseURL + "/goform/goform_get_cmd_process?isTest=false&cmd=LD&_=" + Date.now(), {
        method: "GET",
        headers: {
            ...common_headers,
        }
    })
    // 把 HTTP 状态一并带出，便于 doLogin 区分"口令错误(401)"与"网络错误"
    let data = {}
    try {
        data = await res.json()
    } catch { /* 非 JSON(如 401 空响应)忽略 */ }
    return { ...data, __httpStatus: res.status }
}

const getRD = async (cookie) => {
    if (!cookie) throw new Error('请提供cookie')
    const res = await fetch(KANO_baseURL + "/goform/goform_get_cmd_process?isTest=false&cmd=RD&_=" + Date.now(), {
        method: "GET",
        headers: {
            ...common_headers,
            "Cookie": cookie
        }
    })
    return await res.json()
}

const getUFIInfo = async () => {
    const res = await fetch(KANO_baseURL + "/goform/goform_get_cmd_process?isTest=false&cmd=Language,cr_version,wa_inner_version&_=" + Date.now(), {
        method: "GET",
        headers: {
            ...common_headers
        }
    })
    return await res.json()
}

const processAD = async (cookie) => {
    const { wa_inner_version, cr_version } = await getUFIInfo()
    if (!wa_inner_version || !cr_version) throw new Error('无法获取版本信息')
    const parsedInfo = SHA256(wa_inner_version + cr_version)
    const { RD } = await getRD(cookie)
    const AD = SHA256(parsedInfo + RD)
    return AD
}

const postData = async (cookie, data = {}) => {
    const AD = await processAD(cookie)
    const body = new URLSearchParams({
        ...data,
        isTest: false,
        "AD": AD
    })
    const res = await fetchWithTimeout(KANO_baseURL + "/goform/goform_set_cmd_process", {
        method: "POST",
        headers: {
            ...common_headers,
            "Content-Type": "application/x-www-form-urlencoded",
            "Cookie": cookie,
            // "content-Length": body.toString().length
        },
        body
    })
    return res
}

const getData = async (data = new URLSearchParams({})) => {
    data.append('isTest', 'false')
    data.append('_', Date.now())
    const res = await fetchWithTimeout(KANO_baseURL + "/goform/goform_get_cmd_process?" + data.toString(), {
        method: "GET",
        headers: {
            ...common_headers,
            "Content-Type": "application/x-www-form-urlencoded",
        },
    }, 5000)
    return await res.json()
}

const reboot = async (cookie) => {
    const res = await postData(cookie, {
        goformId: 'REBOOT_DEVICE',
    })
    return res
}

// 发送短信
const sendSms_UFI = async ({ content, number }) => {
    if (!content) throw new Error('请提供短信内容')
    if (!number) throw new Error('请提供手机号')
    const cookie = await login()
    const res = await postData(cookie, {
        goformId: 'SEND_SMS',
        Number: number,
        MessageBody: gsmEncode(content)
    })
    await logout(cookie)
    return await res.json()
}

//删除短信
const removeSmsById = async (id) => {
    if (!id) throw new Error('请提供短信id')
    const cookie = await login()
    const res = await postData(cookie, {
        goformId: 'DELETE_SMS',
        msg_id: id,
        notCallback: true,
    })
    await logout(cookie)
    return await res.json()
}

// 已读短信
const readSmsByIds = async (ids) => {
    if (!ids || !Array.isArray(ids) || ids.length === 0) {
        throw new Error('请提供短信id数组');
    }

    const cookie = await login();
    const results = [];

    for (const id of ids) {
        try {
            const response = await postData(cookie, {
                goformId: 'SET_MSG_READ',
                msg_id: id,
                notCallback: true,
            });

            const data = await response.json();
            results.push({ id, success: data?.result == 'success', data });
        } catch (err) {
            console.error(`处理短信 ID ${id} 时出错:`, err);
            results.push({ id, success: false, error: err.message || String(err) });
        }
    }

    await logout(cookie);
    return results;
};

//获取短信列表（base64编码）
const getSmsInfo = async (page = 0, pageSize = 500) => {
    const params = new URLSearchParams()
    params.append('_', Date.now().toString())
    const res = await fetch(KANO_baseURL + `/goform/goform_get_cmd_process?isTest=false&cmd=sms_data_total&page=${page}&data_per_page=${pageSize}&mem_store=1&tags=100&order_by=order by id desc&` + params, {
        headers: {
            ...common_headers
        }
    })
    return await res.json()
}

const getUFIData = async () => {
    const controller = new AbortController();
    const timeoutId = setTimeout(() => controller.abort(), 5000); // 5秒超时

    try {
        const params = new URLSearchParams();
        params.append('_', Date.now().toString());

        const cmd = 'loginfo,sms_unread_num,' +
            'Nr_pci,Lte_pci,Nr_fcn,Lte_fcn,Nr_bands,Lte_bands,' +
            'Z5g_rsrp,lte_rsrp,Nr_snr,Lte_snr,nr_rsrq,lte_rsrq,rssi,network_signalbar,' +
            'network_type,network_provider_fullname,wifi_access_sta_num,' +
            'battery_charging,battery_value,battery_vol_percent,battery_temperature,current_now,voltage_now,' +
            'month_tx_bytes,month_rx_bytes,month_time,day_rx_bytes,day_tx_bytes,realtime_time,' +
            'data_volume_limit_switch,data_volume_limit_size,data_volume_alert_percent,' +
            'real_rx_speed,real_tx_speed,' +
            'cr_version,iccid,imei,imsi,ipv6_wan_ipaddr,lan_ipaddr,mac_address,msisdn,modem_msn,' +
            'qci,ambr_dl_max,ambr_ul_max,' +
            'uptime,' +
            'cpu_temp,cpu_usage,mem_usage,' +
            'internal_available_storage,internal_total_storage,internal_used_storage,' +
            'Nr_bands_widths,Lte_bands_widths,' +
            'Nr_cell_id,Lte_cell_id,' +
            'nr_rssi,lte_rssi,' +
            'total_tx_bytes,total_rx_bytes,' +
            'lte_band,lte_band_lock,nr5g_sa_band_lock,nr5g_nsa_band_lock,lock_nr_cell,lock_lte_cell,' +
            'lteca_state,wan_lte_ca,lteca,ltecasig,nrca,' +
            'lte_multi_ca_scell_sig_info,lte_ca_pcell_band,lte_ca_pcell_bandwidth,lte_ca_scell_info,' +
            'wan_active_channel,wan_active_band,' +
            'nr5g_action_band,nr5g_action_channel,nr5g_bandwidth,nr5g_rsrp,nr5g_rsrq,nr5g_snr,nr5g_rssi';

        // 主数据与设备实时信息并发请求；baseDeviceInfo 每轮都重新读取 CPU 使用率和频率。
        const cmdPromise = fetch(`${KANO_baseURL}/goform/goform_get_cmd_process?isTest=false&cmd=${cmd}&${params.toString()}`, {
            headers: {
                ...common_headers,
                "kano-cookie": KANO_COOKIE
            },
            signal: controller.signal
        });
        const deviceInfoPromise = fetch(`${KANO_baseURL}/baseDeviceInfo`, {
            headers: { ...common_headers },
            signal: controller.signal
        }).then(r => r.ok ? r.json() : {}).catch(() => ({}))/*没有/失败,不影响主流程*/

        const res = await cmdPromise;

        // 鉴权失败(口令在别处被修改/失效) → 返回哨兵，交由轮询逻辑弹出登录框
        if (res.status == 401 || res.status == 403) {
            LAST_LOGIN_ERROR = 'token'
            return { __authInvalid: true }
        }

        const resData = await res.json()
        //获取设备基本信息(已并发,此处仅取结果)
        const deviceInfo = await deviceInfoPromise


        //处理U30Air兼容
        if (!resData.msisdn) {
            resData.msisdn = resData.sim_msisdn
        }
        // 国际格式化:确保手机号带 +86 前缀 (8613018111111 -> +8613018111111)
        if (resData.msisdn) resData.msisdn = formatMsisdn(resData.msisdn)
        if (resData.sim_msisdn) resData.sim_msisdn = formatMsisdn(resData.sim_msisdn)

        return {
            ...resData,
            ...deviceInfo,
            //U30Air电池兼容写法
            battery: resData?.battery_value ? resData.battery_value : resData?.battery_vol_percent ? resData.battery_vol_percent : deviceInfo.battery,
        }
    } catch (error) {
        if (error.name === 'AbortError') {
            console.warn('请求超时');
        } else {
            console.error('请求失败', error);
        }
        return null;
    } finally {
        clearTimeout(timeoutId); // 清理定时器
    }
};


function originFetchWithTimeout(url = '', options = {}, timeout = 10000) {
    const controller = new AbortController()
    const tid = setTimeout(() => controller.abort(), timeout);
    return originFetch(url, {
        ...options,
        signal: controller.signal,
    })
        .then(response => {
            // 处理响应
            return response
        })
        .catch(err => {
            if (err.name === 'AbortError') {
                console.error('请求超时')
            } else {
                console.error('请求失败', err)
            }
            throw err
        }).finally(() => {
            clearTimeout(tid)
        })
}




function fetchWithTimeout(url = '', options = {}, timeout = 10000) {
    const controller = new AbortController()
    const tid = setTimeout(() => controller.abort(), timeout);
    return fetch(url, {
        ...options,
        signal: controller.signal,
        headers: { ...common_headers, ...(options.headers || {}) }
    })
        .then(response => {
            // 处理响应
            return response
        })
        .catch(err => {
            if (err.name === 'AbortError') {
                console.error('请求超时')
            } else {
                console.error('请求失败', err)
            }
            throw err
        }).finally(() => {
            clearTimeout(tid)
        })
}

// 插件 SDK: 透传到后端 POST /api/run_shell, 协议保持一模一样:
//   入参 cmd / timeoutMs 直接对应 body 字段 cmd / timeout (ms)
//   返回值原样吐出 {success, content}
const runShellWithRoot = async (cmd, timeoutMs) => {
    const res = await fetchWithTimeout(`${KANO_baseURL}/run_shell`, {
        method: 'POST',
        headers: common_headers,
        body: JSON.stringify({ cmd, timeout: timeoutMs })
    })
    return await res.json()
}

//查流量使用情况
async function getDataUsage() {
    try {
        const res = await getData(new URLSearchParams({
            cmd: 'flux_data_volume_limit_switch,data_volume_limit_switch,data_volume_limit_unit,data_volume_limit_size,data_volume_alert_percent,month_tx_bytes,month_rx_bytes,month_time,wan_auto_clear_flow_data_switch,traffic_clear_date'
        }))
        return res
    } catch {
        return null
    }
}

const getCustomHead = async () => {
    try {
        const { text } = await (await fetchWithTimeout(`${KANO_baseURL}/get_custom_head`, {
            headers: { ...common_headers }
        })).json()
        return text || ''
    } catch (e) {
        return '';
    }
}
const setCustomHead = async (text = "") => {
    try {
        const { result, error } = await (await fetchWithTimeout(`${KANO_baseURL}/set_custom_head`, {
            headers: { ...common_headers },
            method: "POST",
            body: JSON.stringify({
                text: text
            })
        })).json()
        return {
            result, error
        }
    } catch (e) {
        return false
    }
}

const updateAdminPsw = async (newPsw) => {
    try {
        const res = await fetchWithTimeout(`${KANO_baseURL}/update_admin_pwd`, {
            method: "POST",
            headers: common_headers,
            body: JSON.stringify({
                password: newPsw
            })
        }, 5000)
        const { result, error } = await res.json()
        return { result, error }
    } catch (e) {
        return { result: null, error: e.message }
    }
}

// apn
const getAPNData = async () => {
    try {
        const res = await fetch(`${KANO_baseURL}/apn/all`, {
            headers: common_headers
        })
        const data = await res.json()
        if (data.success && data.data) {
            return data.data
        }
        return null
    } catch {
        return null
    }
}

// APN 管理 - 使用新的 ubus API
const getApnMode = async () => {
    const res = await fetch(`${KANO_baseURL}/apn/mode`, {
        headers: common_headers
    })
    return await res.json()
}

const setApnMode = async (apnMode) => {
    const res = await fetch(`${KANO_baseURL}/apn/mode`, {
        method: 'POST',
        headers: { ...common_headers, 'Content-Type': 'application/json' },
        body: JSON.stringify({ apn_mode: apnMode })
    })
    return await res.json()
}

const getAutoApnList = async () => {
    const res = await fetch(`${KANO_baseURL}/apn/auto`, {
        headers: common_headers
    })
    return await res.json()
}

const getManuApnList = async () => {
    const res = await fetch(`${KANO_baseURL}/apn/manual`, {
        headers: common_headers
    })
    return await res.json()
}

const addManuApn = async (data) => {
    const res = await fetch(`${KANO_baseURL}/apn/manual`, {
        method: 'POST',
        headers: { ...common_headers, 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    })
    return await res.json()
}

const modifyManuApn = async (data) => {
    const res = await fetch(`${KANO_baseURL}/apn/manual`, {
        method: 'PUT',
        headers: { ...common_headers, 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
    })
    return await res.json()
}

const deleteManuApn = async (profileId) => {
    const res = await fetch(`${KANO_baseURL}/apn/manual`, {
        method: 'DELETE',
        headers: { ...common_headers, 'Content-Type': 'application/json' },
        body: JSON.stringify({ profileId })
    })
    return await res.json()
}

const enableManuApn = async (profileId) => {
    const res = await fetch(`${KANO_baseURL}/apn/manual/enable`, {
        method: 'POST',
        headers: { ...common_headers, 'Content-Type': 'application/json' },
        body: JSON.stringify({ profileId })
    })
    return await res.json()
}

const getEnabledManuApnId = async () => {
    const res = await fetch(`${KANO_baseURL}/apn/manual/enabled`, {
        headers: common_headers
    })
    return await res.json()
}

const getApnAtCid = async (cid) => {
    const res = await fetch(`${KANO_baseURL}/apn/cid?cid=${cid}`, {
        headers: common_headers
    })
    return await res.json()
}

//deleteAPNProfile - 旧版兼容
const deleteAPNProfile = async (index) => {
    if (index == undefined || index == null) throw new Error('请提供index')
    return await deleteManuApn(index.toString())
}

//saveAPNProfile - 旧版兼容
const saveAPNProfile = async (data) => {
    return await modifyManuApn(data)
}

const switchAPNAuto = async ({ isAuto = true, profileId = "" }) => {
    if (isAuto) {
        return await setApnMode(0)
    } else {
        await setApnMode(1)
        return await enableManuApn(profileId)
    }
}

// ADB 管理
const getADBStatus = async () => {
    const res = await fetch(`${KANO_baseURL}/adb/status`, {
        headers: common_headers
    })
    return await res.json()
}

const setADBMode = async (mode = 'debug') => {
    const res = await fetch(`${KANO_baseURL}/adb/mode`, {
        method: 'POST',
        headers: { ...common_headers, 'Content-Type': 'application/json' },
        body: JSON.stringify({ mode })
    })
    return await res.json()
}

// 后台自动静默升级配置 - 读
const getAutoUpdateConfig = async () => {
    const res = await fetch(`${KANO_baseURL}/auto_update/config`, {
        headers: common_headers
    })
    return await res.json()
}

// 后台自动静默升级配置 - 写; 只传想改的字段即可.
const setAutoUpdateConfig = async (patch) => {
    const res = await fetch(`${KANO_baseURL}/auto_update/config`, {
        method: 'POST',
        headers: { ...common_headers, 'Content-Type': 'application/json' },
        body: JSON.stringify(patch || {})
    })
    return await res.json()
}

// check Terms acceptance
const getTermsAcceptance = async () => {
    const res = await (await fetchWithTimeout(`${KANO_baseURL}/version_info`)).json()
    ACCEPT_TERMS = res.accept_terms && res.accept_terms.toString() == 'true'
    if (ACCEPT_TERMS) {
        return true
    }
    return false
}

// check sim pin
const getSimPinStatus = async () => {
    try {
        const res = await getData(new URLSearchParams({
            cmd: "modem_main_state,mc_modem_main_state,puknumber,pinnumber,sim_pinnumber"
        }))
        return {
            modem_main_state: res.modem_main_state || res.mc_modem_main_state,
            puknumber: res.puknumber,
            pinnumber: res.pinnumber || res.sim_pinnumber
        }
    }
    catch (e) {
        console.error("getSimPinStatus Error:", e)
        return null
    }
}

const getNetConnInfo = async () => {
    try {
        const res = await (await fetchWithTimeout(`${KANO_baseURL}/connInfo`)).json()
        if (res.result == 'success') {
            return res.data
        }
    } catch (e) {
        console.error("getNetConnInfo Error:", e)
    }
    return null
}

//seConntHostName
const seConntHostName = async (mac, hostname) => {
    const formData = {
        goformId: "EDIT_HOSTNAME",
        mac,
        hostname
    }
    const res = await postData(await login(), formData)
    return res.json()
}

const getDailyUsageRange = async (start, endTime, method = 'date-range') => {
    if (method == 'date-range') {
        const startTime = new Date(start)
        const end = new Date(endTime)
        startTime.setHours(0, 0, 0, 0)
        end.setHours(23, 59, 59, 999)
        const res = await fetchWithTimeout(
            `${KANO_baseURL}/cellularUsage?startTime=${startTime.getTime()}&endTime=${end.getTime()}&method=${method}`
        );

        const data = await res.json();
        return data.usage
    }

    const result = [];

    for (let d = new Date(start); d <= endTime; d.setDate(d.getDate() + 1)) {
        const dayStart = new Date(d);
        dayStart.setHours(0, 0, 0, 0);

        const dayEnd = new Date(d);
        dayEnd.setHours(23, 59, 59, 999);

        if (dayEnd > endTime) {
            dayEnd.setTime(endTime.getTime());
        }

        const res = await fetchWithTimeout(
            `${KANO_baseURL}/cellularUsage?startTime=${dayStart.getTime()}&endTime=${dayEnd.getTime()}&method=${method}`
        );

        const data = await res.json();

        result.push({
            date: formatLocalDate(dayStart),
            usage: data.usage
        });
    }

    return result;
};
