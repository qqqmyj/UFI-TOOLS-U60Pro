// toolbar
const tb = document.querySelector('#top_btn')
if (tb) {
    let ctTimer = null
    let ctTimer1 = null
    const ct = document.querySelector('.container')
    tb.style.transition = 'all .3s'
    const fn = debounce(() => {
        if (ct.scrollTop > 100) {
            tb.style.display = ''
            ctTimer1 && clearTimeout(ctTimer1)
            ctTimer1 = setTimeout(() => {
                tb.style.opacity = '1'
            }, 300);
        } else {
            tb.style.opacity = '0'
            ctTimer && clearTimeout(ctTimer)
            ctTimer = setTimeout(() => {
                tb.style.display = 'none'
            }, 300);
        }
    }, 50)
    if (ct) {
        ct.addEventListener('scroll', fn)
    }
}

const _cloudSync = localStorage.getItem('isCloudSync');
if (_cloudSync == null || _cloudSync == undefined) {
    localStorage.setItem('isCloudSync', true);
    initTheme()
}

let REFRESH_TIME = getRefteshRate((val) => {
    let refreshRateSelect = document.querySelector('#refreshRateSelect')
    refreshRateSelect && (refreshRateSelect.value = val.toString())
})

let isNeedToken = true
const MODEL = document.querySelector("#MODEL")
let QORS_MESSAGE = null
let smsSender = null
let psw_fail_num = 0;
let KANO_LOGIN_TOKEN_INPUT = ''

// 初始化全局数据代理对象
window.UFI_DATA = new Proxy({}, {
    set(target, prop, value) {
        target[prop] = value;
        chartUpdater && chartUpdater(prop, value)
        return true;
    }
});

//customHead
(() => {
    getCustomHead().then((head_text) => {
        if (head_text) {
            try {
                const parser = new DOMParser();
                const doc = parser.parseFromString(head_text, 'text/html');

                doc.querySelectorAll('style, link, meta').forEach(el => {
                    document.head.appendChild(el.cloneNode(true));
                });

                doc.querySelectorAll('script').forEach(scriptEl => {
                    try {
                        const newScript = document.createElement('script');
                        if (scriptEl.src) {
                            newScript.src = scriptEl.src;
                        } else {
                            newScript.textContent = scriptEl.textContent;
                        }
                        if (scriptEl.type) newScript.type = scriptEl.type;

                        document.head.appendChild(newScript);
                    } catch (e) {
                        createToast(t('toast_head_resove_failed'));
                    }
                })
            } catch (e) {
                createToast(t('toast_head_resove_failed'));
            }
        }
    })
})();

//ttyd
if (!localStorage.getItem('ttyd_port')) {
    localStorage.setItem('ttyd_port', 1146)
}

if ('serviceWorker' in navigator) {
    navigator.serviceWorker.register('/service-worker.js')
        .then(reg => {
            console.log('Service Worker 注册成功:', reg);
        })
        .catch(err => {
            console.error('Service Worker 注册失败:', err);
        });
}

const overlay = document.createElement('div')
overlay.className = 'loading-overlay'
overlay.innerHTML = "<p>Loading...</p>"
document.body.appendChild(overlay)

const renderLoginTokenMode = (enabled) => {
    isNeedToken = !!enabled
    const tokenLabel = document.querySelector('#TOKEN_LABEL')
    const tokenBlock = document.querySelector('#TOKEN_BLOCK')
    const title = document.querySelector('#TOKEN_MODAL_TITLE')
    const primaryNote = document.querySelector('#TOKEN_NOTE_PRIMARY')
    const tokenNote = document.querySelector('#TOKEN_NOTE_TOKEN')
    const passwordNote = document.querySelector('#TOKEN_NOTE_PASSWORD')
    const changeTokenButton = document.querySelector('#CHANGETOKEN')
    const setText = (el, key) => {
        if (!el) return
        el.dataset.i18n = key
        el.textContent = t(key)
    }
    const showLine = (el, show) => {
        if (!el) return
        el.style.display = show ? '' : 'none'
        if (el.nextElementSibling && el.nextElementSibling.tagName === 'BR') {
            el.nextElementSibling.style.display = show ? '' : 'none'
        }
    }

    if (tokenLabel) tokenLabel.style.display = enabled ? '' : 'none'
    if (tokenBlock) tokenBlock.style.display = enabled ? 'flex' : 'none'
    if (changeTokenButton) changeTokenButton.style.display = enabled ? '' : 'none'
    setText(title, enabled ? 'token_title' : 'token_title_password_only')
    showLine(primaryNote, enabled)
    showLine(tokenNote, enabled)
    setText(passwordNote, enabled ? 'token_note_3' : 'token_note_password_only')
    document.querySelector('#weak_token_toast')?.remove()
}

//判断一下是否需要token
const needToken = async (shouldThrowError = false, fetchMaxRetries = 3) => {
    let retries = 0
    let res = null

    while (retries < fetchMaxRetries) {
        try {
            res = await (await fetchWithTimeout(`${KANO_baseURL}/need_token`, { headers: { ...common_headers } }, 1000)).json()
            if (res) {
                break
            }
        } catch {
            if (overlay) {
                overlay.innerHTML = `<p>${t('backend_not_respond')}, ${t('toast_retries')} ${retries + 1} ...</p>`
            }
        } finally {
            retries++
        }
    }

    if (!res) {
        if (shouldThrowError) {
            throw new Error(t('toast_connect_failed') + `, ${t('toast_retries')}：${retries}`)
        }
        isNeedToken = true
    } else {
        if (res.need_token) {
            isNeedToken = true
        } else {
            isNeedToken = false
        }
        if (res.device_token) {
            localStorage.setItem('kano_device_token', res.device_token)
        }
    }

    renderLoginTokenMode(isNeedToken)
};

window.onClosePayModal = () => {
    closeModal('#payModal')
    localStorage.setItem('hidePayAndGroupModal', 'true')
}

window.handleClosePayModal = (e) => {
    if (e.target.id != 'payModal') return
    window.onClosePayModal()
}

window.onTokenConfirm = null
window.changeRefreshRate = () => {}

needToken(true, 30).then(() => {
    overlay && (overlay.style.opacity = '0')
    setTimeout(() => {
        let container = document.querySelector('.container')
        container.style.opacity = 1
        container.style.filter = 'none'
        overlay && overlay.remove()
    }, 100);
    main_func()
}).catch((e) => {
    if (overlay) {
        overlay.innerHTML = `
        <p>${e.message}</p>
        <div><button onclick="location.reload()">${t('common_refresh_btn')}</button></div>
        `
    }
})

function main_func() {

    checkBroswer()

    //读取展示列表
    // 过期项目清单: 这些 name 已被新版前端合并到其它行,
    // localStorage 旧值如果还包含它们会显示成错位文案,这里读出时过滤掉。
    const deprecatedShowListNames = new Set([
        'qci',               // 独立 QCI 行 (已并入 QORS_MESSAGE 显示 QCI + AMBR)
        'external_available_storage', // SD卡已移除
    ])

    // 默认 showList 配置（用于检测新增项）
    const defaultShowList = {
        statusShowList: [
            { "name": "QORS_MESSAGE", "isShow": true },
            { "name": "network_type", "isShow": true },
            { "name": "wifi_access_sta_num", "isShow": true },
            { "name": "battery", "isShow": true },
            { "name": "battery_temperature", "isShow": true },
            { "name": "rssi", "isShow": true },
            { "name": "cpu_temp", "isShow": true },
            { "name": "cpu_usage", "isShow": true },
            { "name": "mem_usage", "isShow": true },
            { "name": "realtime_time", "isShow": true },
            { "name": "monthly_tx_bytes", "isShow": true },
            { "name": "daily_data", "isShow": true },
            { "name": "uptime", "isShow": true },
            { "name": "current_now", "isShow": true },
            { "name": "voltage_now", "isShow": true },
            { "name": "realtime_rx_thrpt", "isShow": true },
            { "name": "rx_usage", "isShow": true },
            { "name": "total_data", "isShow": true },
            { "name": "ambr", "isShow": true },
        ],
        signalShowList: [
            { "name": "Z5g_rsrp", "isShow": true },
            { "name": "Nr_snr", "isShow": true },
            { "name": "nr_rsrq", "isShow": true },
            { "name": "Nr_bands", "isShow": true },
            { "name": "Nr_fcn", "isShow": true },
            { "name": "Nr_bands_widths", "isShow": true },
            { "name": "Nr_pci", "isShow": true },
            { "name": "nr_rssi", "isShow": true },
            { "name": "Nr_cell_id", "isShow": true },
            { "name": "lte_rsrp", "isShow": true },
            { "name": "Lte_snr", "isShow": true },
            { "name": "lte_rsrq", "isShow": true },
            { "name": "Lte_bands", "isShow": true },
            { "name": "Lte_fcn", "isShow": true },
            { "name": "Lte_bands_widths", "isShow": true },
            { "name": "Lte_pci", "isShow": true },
            { "name": "lte_rssi", "isShow": true },
            { "name": "Lte_cell_id", "isShow": true },
            { "name": "lte_ca_status", "isShow": true },
            { "name": "nr_ca_status", "isShow": true },
        ],
        propsShowList: [
            { "name": "client_ip", "isShow": true },
            { "name": "model", "isShow": true },
            { "name": "cr_version", "isShow": true },
            { "name": "iccid", "isShow": true },
            { "name": "imei", "isShow": true },
            { "name": "imsi", "isShow": true },
            { "name": "ipv6_wan_ipaddr", "isShow": true },
            { "name": "lan_ipaddr", "isShow": true },
            { "name": "mac_address", "isShow": true },
            { "name": "msisdn", "isShow": true },
            { "name": "modem_msn", "isShow": true },
            { "name": "internal_available_storage", "isShow": true },
        ]
    }

    // 检测是否有新增项，如果有则清除缓存的 DOM
    function hasNewItems(cachedList, defaultList) {
        for (const key of Object.keys(defaultList)) {
            const cachedNames = new Set((cachedList[key] || []).map(i => i.name))
            for (const item of defaultList[key]) {
                if (!cachedNames.has(item.name)) {
                    return true
                }
            }
        }
        return false
    }

    let _parsedShowList = null
    const _stor = localStorage.getItem('showList')
    if (_stor != null) {
        try {
            _parsedShowList = JSON.parse(_stor)
            for (const k of Object.keys(_parsedShowList || {})) {
                if (Array.isArray(_parsedShowList[k])) {
                    _parsedShowList[k] = _parsedShowList[k].filter(it => !deprecatedShowListNames.has(it && it.name))
                }
            }
            // 如果有新增项，清除缓存的 DOM 和 showList，使用默认配置
            if (hasNewItems(_parsedShowList, defaultShowList)) {
                _parsedShowList = null
                localStorage.removeItem('statusShowListDOM')
                localStorage.removeItem('signalShowListDOM')
                localStorage.removeItem('propsShowListDOM')
            }
        } catch {
            _parsedShowList = null
        }
    }
    const showList = _parsedShowList != null ? _parsedShowList : defaultShowList

    // #拖动管理 list为当前最新正确顺序
    const saveDragListData = (list, callback) => {
        //拖动状态更改
        const children = Array.from(list.querySelectorAll('input'))
        let id = null
        if (list.id == 'draggable_status') id = 'statusShowList'
        if (list.id == 'draggable_signal') id = 'signalShowList'
        if (list.id == 'draggable_props') id = 'propsShowList'
        if (!id) return
        //遍历
        showList[id] = children.map((item) => ({
            name: item.dataset.name,
            isShow: item.checked
        }))
        localStorage.setItem('showList', JSON.stringify(showList))
        //保存
        callback && callback(list)
    }

    //初始化drag触发器
    DragList("#draggable_status", (list) => saveDragListData(list, (d_list) => {
        localStorage.setItem('statusShowListDOM', d_list.innerHTML)
    }))
    DragList("#draggable_signal", (list) => saveDragListData(list, (d_list) => {
        localStorage.setItem('signalShowListDOM', d_list.innerHTML)
    }))
    DragList("#draggable_props", (list) => saveDragListData(list, (d_list) => {
        localStorage.setItem('propsShowListDOM', d_list.innerHTML)
    }))
    // 表格模式的"表格列"也支持拖动排序(与列表字段一致): 拖完持久化列顺序并即时重排当前表格。
    DragList("#signal_table_columns", (list) => saveSignalColOrder(list))

    //渲染listDOM
    const listDOM_STATUS = document.querySelector("#draggable_status")
    const listDOM_SIGNAL = document.querySelector("#draggable_signal")
    const listDOM_PROPS = document.querySelector("#draggable_props")
    const statusDOMStor = localStorage.getItem('statusShowListDOM')
    const signalDOMStor = localStorage.getItem('signalShowListDOM')
    const propsDOMStor = localStorage.getItem('propsShowListDOM')
    statusDOMStor && (listDOM_STATUS.innerHTML = statusDOMStor)
    signalDOMStor && (listDOM_SIGNAL.innerHTML = signalDOMStor)
    propsDOMStor && (listDOM_PROPS.innerHTML = propsDOMStor)
    // 恢复表格列的排序(拖动后保存的 DOM 顺序)
    const listDOM_SIGNAL_COLS = document.querySelector("#signal_table_columns")
    const signalColsDOMStor = localStorage.getItem('signalTableColumnsDOM')
    if (listDOM_SIGNAL_COLS && signalColsDOMStor) listDOM_SIGNAL_COLS.innerHTML = signalColsDOMStor

    //按照showList初始化排序模态框
    listDOM_STATUS.querySelectorAll('input').forEach((item) => {
        let name = item.dataset.name
        let foundItem = showList.statusShowList.find(i => i.name == name)
        if (foundItem) {
            item.checked = foundItem.isShow
        }
    })
    listDOM_SIGNAL.querySelectorAll('input').forEach((item) => {
        let name = item.dataset.name
        let foundItem = showList.signalShowList.find(i => i.name == name)
        if (foundItem) {
            item.checked = foundItem.isShow
        }
    })
    listDOM_PROPS.querySelectorAll('input').forEach((item) => {
        let name = item.dataset.name
        let foundItem = showList.propsShowList.find(i => i.name == name)
        if (foundItem) {
            item.checked = foundItem.isShow
        }
    })

    const isNullOrUndefiend = (obj) => {
        let isNumber = typeof obj === 'number'
        if (isNumber) {
            //如果是数字类型，直接返回
            return true
        }
        return obj != undefined || obj != null
    }

    let isIncludeInShowList = (dicName) => {
        if (showList.statusShowList.find(i => i.name == dicName)) return true;
        if (showList.propsShowList.find(i => i.name == dicName)) return true;
        if (showList.signalShowList.find(i => i.name == dicName)) return true;
        if (dicName.startsWith('scc')) {
            const checkbox = document.querySelector(`input[data-name="${dicName}"]`);
            return checkbox ? checkbox.checked : true;
        }
        return false;
    }

    function notNullOrundefinedOrIsShow(obj, dicName, flag = false) {
        let isNumber = typeof obj[dicName] === 'number'
        if (isNumber) {
            return isIncludeInShowList(dicName) || flag
        }
        let isReadable = obj[dicName] != null && obj[dicName] != undefined && obj[dicName] != ''
        //这里需要遍历一下是否显示的字段
        return isReadable && isIncludeInShowList(dicName)
    }

    // CA状态解析函数
    function parseLteCaStatus(res) {
        const result = { dl: 'inactive', ul: 'inactive', hasCA: false };
        if (!res.lte_multi_ca_scell_sig_info || res.lte_multi_ca_scell_sig_info === '') {
            return result;
        }
        result.hasCA = true;
        // 下行CA：检查lteca中SCell的state是否为2
        if (res.lteca) {
            const carriers = res.lteca.split(';');
            for (let i = 1; i < carriers.length; i++) {
                if (carriers[i] !== '') {
                    const fields = carriers[i].split(',');
                    if (fields[2] === '2') {
                        result.dl = 'active';
                        break;
                    }
                }
            }
        }
        // 上行CA：检查ltecasig中SCell的ul_configured是否为1
        if (res.ltecasig) {
            const sigs = res.ltecasig.split(';');
            for (let i = 0; i < sigs.length; i++) {
                if (sigs[i] !== '') {
                    const fields = sigs[i].split(',');
                    if (fields[4] === '1') {
                        result.ul = 'active';
                        break;
                    }
                }
            }
        }
        return result;
    }

    function parseNrCaStatus(res) {
        const result = { dl: 'inactive', ul: 'inactive', hasCA: false };
        if (!res.nrca || res.nrca === '') {
            return result;
        }
        result.hasCA = true;
        const carriers = res.nrca.split(';');
        for (let i = 0; i < carriers.length; i++) {
            if (carriers[i] !== '') {
                const fields = carriers[i].split(',');
                if (fields.length >= 7) {
                    if (fields[2] === '2') {
                        result.dl = 'active';
                        if (fields[6] === '1') {
                            result.ul = 'active';
                        }
                    }
                }
            }
        }
        return result;
    }

    function formatCaStatus(status) {
        if (!status.hasCA) return '无CA';
        const dlText = status.dl === 'active' ? '✅ 已激活' : '❌ 未激活';
        const ulText = status.ul === 'active' ? '✅ 已激活' : '❌ 未激活';
        return `下行: ${dlText} | 上行: ${ulText}`;
    }

    function formatNrca(nrca, pre, type, index) {
        if (!nrca) return '-';
        const carriers = nrca.split(';').filter(item => item.trim() !== '');
        const carrier = carriers[type];
        if (!carrier) return '-';
        const fields = carrier.split(',');
        if (index < 0 || index >= fields.length) return '-';
        const value = fields[index];
        if (!value || value.trim() === '') return '-';
        const num = Number(value);
        if (Number.isNaN(num)) return '-';
        return pre + String(num);
    }

    function parseLteCarriers(res) {
        const carriers = [];
        if (!res.lteca) return carriers;
        const caParts = res.lteca.split(';').filter(item => item.trim() !== '');
        const sigParts = (res.ltecasig || '').split(';').filter(item => item.trim() !== '');
        for (let i = 1; i < caParts.length; i++) {
            const ca = caParts[i].split(',');
            if (!ca[0] || ca[0].trim() === '') continue;
            const sig = sigParts[i - 1] ? sigParts[i - 1].split(',') : [];
            carriers.push({
                id: 'SCC' + (i - 1),
                pci: ca[0] || '-',
                band: ca[1] ? 'B' + ca[1] : '-',
                channel: ca[3] || '-',
                bw: ca[4] ? ca[4] + 'MHz' : '-',
                rsrp: sig[0] || '-',
                rsrq: sig[1] || '-',
                sinr: sig[2] || '-',
                rssi: sig[3] || '-'
            });
        }
        return carriers;
    }

    function parseNrCarriers(res) {
        const carriers = [];
        if (!res.nrca) return carriers;
        const caParts = res.nrca.split(';').filter(item => item.trim() !== '');
        for (let i = 0; i < caParts.length; i++) {
            const fields = caParts[i].split(',');
            if (!fields[1] || fields[1].trim() === '') continue;
            carriers.push({
                id: 'SCC' + i,
                pci: fields[1] || '-',
                band: fields[3] ? 'N' + fields[3] : '-',
                channel: fields[4] || '-',
                bw: fields[5] ? fields[5] + 'MHz' : '-',
                rsrp: fields[7] || '-',
                rsrq: fields[8] || '-',
                sinr: fields[9] || '-',
                rssi: fields[10] || '-'
            });
        }
        return carriers;
    }

    // 网络类型显示: 数字码 20/13 -> 5G/4G; 并按 NR 载波聚合数判定 5G-A(5.5G)。
    // 与参考实现 WebSSH Main.vue 的 is5GA 一致: 设备 network_type 只报 SA/NSA、不带 5G-A 标记,
    // 5G-A 靠 nrca(NR 载波聚合)是否 >= 2 个分量载波来推断, 命中则显示 "5GA"。
    const fmtNetworkType = (res) => {
        const base = res.network_type == '20' ? '5G' : res.network_type == '13' ? '4G' : (res.network_type || '')
        const nrca = res && res.nrca
        const is5GA = nrca && String(nrca).split(';').filter(e => e.trim() !== '').length >= 2
        return (is5GA && /5G/i.test(String(base))) ? '5GA' : base
    }

    function getSccData(res, index) {
        const isNr = res.Nr_pci || res.nr5g_pci;
        if (isNr) {
            const carriers = parseNrCarriers(res);
            return carriers[index] || null;
        } else {
            const carriers = parseLteCarriers(res);
            return carriers[index] || null;
        }
    }

    //初始化所有按钮
    const initRenderMethod = async () => {
        initScheduledTask()
        initPluginSetting()
        initTheme();
        initBGBtn()
        initLANSettings()
        initSmsForwardModal()
        initChangePassData()
        initChangeTokenData()
        adbQuery()
        loadTitle()
        initUpdateSoftware()
        initNetworktype()
        initROAMStatus()
        initSimCardType()
        loadBandStatus()
        initUSBNetworkType()
        initNFCSwitch()
        initWIFISwitch()
        rebootDeviceBtnInit()
        handlerCecullarStatus()
        initScheduleRebootStatus()
        initShutdownBtn()
        initAPNManagement()
        initCellularSpeedTestBtn()
        initUSBStatusManagementBtn()
        initSleepTime()
        initTerms()
        initCheckWeakToken()
        // 登录成功/退出后重新同步 TTYD 卡片。main_func 首次执行期间方法尚未挂到
        // window，因此使用可选调用避免初始化早期的 TDZ；用户操作阶段会正常命中。
        if (typeof window.initTTYD === 'function') window.initTTYD()
    }

    const readRememberedLoginInfo = () => {
        if (typeof CryptoJS === 'undefined') return null
        const encrypted = localStorage.getItem('kano_remembered_loginfo')
        if (!encrypted) return null
        try {
            const bytes = CryptoJS.AES.decrypt(encrypted, 'kano_secret_key_1145141919810721')
            const originalText = bytes.toString(CryptoJS.enc.Utf8)
            const [password = '', token = ''] = originalText.split('<kano_CryptoJS_split>')
            return password ? { password, token } : null
        } catch (error) {
            console.error('Error decrypting remembered login info:', error)
            return null
        }
    }

    const restoreLoginForm = ({ password = null, token = null } = {}) => {
        const passwordInput = document.querySelector('#PWDINPUT')
        const tokenInput = document.querySelector('#TOKEN')
        const rememberCheckbox = document.querySelector('#loginRememberMe')
        const remembered = readRememberedLoginInfo()
        const passwordValue = typeof password === 'string'
            ? password
            : (localStorage.getItem('kano_sms_pwd') || remembered?.password || '')
        const tokenValue = typeof token === 'string'
            ? token
            : (KANO_LOGIN_TOKEN_INPUT || remembered?.token || '')

        if (passwordInput) passwordInput.value = passwordValue
        if (tokenInput) tokenInput.value = isNeedToken ? tokenValue : ''
        if (rememberCheckbox) rememberCheckbox.checked = !!remembered
    }

    let toastTimer = null
    const onTokenConfirm = debounce(async () => {
        const createTimer = () => setTimeout(() => {
            createToast(t('toast_logining'), 'pink')
        }, 2000)
        try {
            toastTimer && clearTimeout(toastTimer)
            createToast(t('toast_login_checking'), '', 2000)
            toastTimer = createTimer()
            await needToken()
            toastTimer && clearTimeout(toastTimer)
            let tokenInput = document.querySelector('#TOKEN')
            let pwdInput = document.querySelector('#PWDINPUT')
            let token = tokenInput ? tokenInput.value : ''
            let password = pwdInput && (pwdInput.value)
            if (!password || !password?.trim()) return createToast(t('toast_please_input_pwd'), 'red')
            KANO_PASSWORD = password.trim()
            if (isNeedToken) {
                if (!token || !token?.trim()) return createToast(t('toast_please_input_token'), 'red')
            }

            const tokenValue = isNeedToken ? token.trim() : ''
            KANO_LOGIN_TOKEN_INPUT = tokenValue
            // 口令模式先填 Authorization；关闭口令时由某兴登录成功后的服务端会话鉴权。
            KANO_TOKEN = tokenValue ? SHA256(tokenValue).toLowerCase() : ''
            common_headers.authorization = KANO_TOKEN

            // 第一步：先验证 ZTE 后台密码（某兴后台密码）
            toastTimer = createTimer()
            const cookie = await login()
            toastTimer && clearTimeout(toastTimer)
            if (!cookie) {
                // 按失败原因区分提示：口令错误 / 密码错误 / 网络错误
                const reason = getLastLoginError()
                if (reason === 'token') {
                    // 身份口令错误：仅提示重输口令，保留已填密码
                    KANO_TOKEN = ''
                    common_headers.authorization = ''
                    createToast(t('toast_token_failed'), 'red')
                    return null
                }
                if (reason === 'network') {
                    // 网络/超时等：不改登录态，提示检查网络
                    createToast(t('toast_login_failed_catch'), 'red')
                    return null
                }
                // 某兴后台密码错误：附带剩余尝试次数(口令此时有效，可直接查询)
                let failTip = ''
                try {
                    const fc = await getData(new URLSearchParams({ cmd: 'psw_fail_num_str' }))
                    if (fc && fc.psw_fail_num_str != undefined && fc.psw_fail_num_str !== '') {
                        failTip = ` ${t('toast_pwd_failed_count')}：${fc.psw_fail_num_str}`
                    }
                } catch { /* 取剩余次数失败则不展示 */ }
                KANO_TOKEN = ''
                common_headers.authorization = ''
                createToast(t('toast_pwd_failed') + failTip, 'red')
                out()
                toastTimer = createTimer()
                await needToken()
                toastTimer && clearTimeout(toastTimer)
                return null
            }

            // 第二步：ZTE 密码验证成功后，再用 UFI 口令发请求验证

            const data = new URLSearchParams({
                cmd: 'psw_fail_num_str,login_lock_time'
            })
            data.append('isTest', 'false')
            data.append('_', Date.now())
            toastTimer = createTimer()
            const res = await fetchWithTimeout(KANO_baseURL + "/goform/goform_get_cmd_process?" + data.toString(), {
                method: "GET",
                headers: {
                    ...common_headers,
                    "Content-Type": "application/x-www-form-urlencoded",
                },
            }, 3000)
            toastTimer && clearTimeout(toastTimer)

            if (res.status != 200) {
                if (res.status == 401) {
                    return createToast(t('toast_token_failed'), 'red')
                }
                throw new Error(res.status + "：" + t('toast_login_failed_catch'), 'red')
            }

            toastTimer = createTimer()
            let { psw_fail_num_str, login_lock_time } = await res.json()
            toastTimer && clearTimeout(toastTimer)

            if (psw_fail_num_str == '0' && login_lock_time != '0') {
                createToast(`${t('toast_pwd_failed_limit')}${login_lock_time}S`, 'red')
                out()
                toastTimer = createTimer()
                await needToken()
                toastTimer && clearTimeout(toastTimer)
                return null
            }
            //更新后端ADMIN_PWD字段
            const update_res = await updateAdminPsw(password.trim())
            if (!update_res || update_res.result != 'success') {
                console.error('Update admin password failed:', update_res ? update_res.message : 'No response');
            }
            createToast(t('toast_login_success'), 'green')
            sessionExpiryPending = false
            statusLoginFailureNotified = false
            localStorage.setItem('kano_sms_pwd', password.trim())
            if (isNeedToken) {
                localStorage.setItem('kano_sms_token', SHA256(tokenValue).toLowerCase())
            }
            closeModal('#tokenModal')
            initRenderMethod()
            initMessage()
            //记住密码
            const loginRememberMe = document.querySelector('#loginRememberMe')
            if (loginRememberMe && loginRememberMe.checked) {
                //AES加密存储密码
                if (CryptoJS) {
                    const payload = CryptoJS.AES.encrypt(`${password.trim()}<kano_CryptoJS_split>${tokenValue}`, 'kano_secret_key_1145141919810721')
                    localStorage.setItem('kano_remembered_loginfo', payload)
                }
            } else if (loginRememberMe && !loginRememberMe.checked) {
                localStorage.removeItem('kano_remembered_loginfo')
            }
        }
        catch (e) {
            toastTimer && clearTimeout(toastTimer)
            createToast(t('toast_login_failed_catch'), 'red')
        }
    }, 200)
    window.onTokenConfirm = onTokenConfirm

    let timer_out = null
    function out({ clearCredentials = true, password = null, token = null } = {}) {
        const passwordToRestore = typeof password === 'string'
            ? password
            : (document.querySelector('#PWDINPUT')?.value?.trim() || localStorage.getItem('kano_sms_pwd') || null)
        const tokenToRestore = typeof token === 'string'
            ? token
            : (document.querySelector('#TOKEN')?.value?.trim() || KANO_LOGIN_TOKEN_INPUT || null)
        smsSender && smsSender()
        if (clearCredentials) {
            localStorage.removeItem('kano_sms_pwd')
            localStorage.removeItem('kano_sms_token')
        }
        closeModal('#smsList')
        clearTimeout(timer_out)
        timer_out = setTimeout(() => {
            restoreLoginForm({ password: passwordToRestore, token: tokenToRestore })
            showModal('#tokenModal')
        }, 320);
    }

    let initRequestData = async () => {
        if (sessionExpiryPending) {
            return false
        }
        const PWD = localStorage.getItem('kano_sms_pwd')
        const TOKEN = localStorage.getItem('kano_sms_token')
        if (!PWD) {
            return false
        }
        if (isNeedToken && !TOKEN) {
            return false
        }
        KANO_TOKEN = isNeedToken ? TOKEN : null
        common_headers.authorization = KANO_TOKEN
        KANO_PASSWORD = PWD
        return true
    }

    let getSms = async () => {
        if (!(await initRequestData())) {
            out()
            return null
        }
        try {
            let res = await getSmsInfo()
            if (!res) {
                createToast(t('client_mgmt_fetch_error'), 'red')
                return null
            }
            return res.messages ? res.messages : []
        } catch (error) {
            console.error('获取短信失败', error)
            createToast(t('client_mgmt_fetch_error'), 'red')
            return null
        }
    }

    let isDisabledSendSMS = false
    let sendSMS = async () => {
        const SMSInput = document.querySelector('#SMSInput')
        const PhoneInput = document.querySelector('#PhoneInput')
        if (SMSInput && SMSInput.value && SMSInput.value.trim()
            && PhoneInput && PhoneInput.value && Number(PhoneInput.value.trim())
        ) {
            try {
                if (isDisabledSendSMS) return createToast(t('toast_do_not_send_repeatly'), 'red')
                const content = SMSInput.value.trim()
                const number = PhoneInput.value.trim()
                isDisabledSendSMS = true
                const res = await sendSms_UFI({ content, number })
                if (res && res.result == 'success') {
                    SMSInput.value = ''
                    createToast(t('toast_sms_send_success'), 'green')
                    handleSmsRender()
                } else {
                    createToast((res && res.message) ? res.message : t('toast_sms_send_failed'), 'red')
                }
            } catch {
                createToast(t('toast_sms_send_failed_network'), 'red')
                // out()
            }
            isDisabledSendSMS = false
        } else {
            createToast(t('toast_sms_check_phone_and_content'), 'red')
        }
    }

    const deleteState = new Map();
    const deleteSMS = async (id, flag = false) => {
        const message = document.querySelector(`#message${id}`);
        if (!message) return;
        // 获取当前 id 的删除状态
        let state = deleteState.get(id) || { confirmCount: 0, timer: null, isDeleting: false };

        if (state.isDeleting) return; // 正在删除时禁止操作

        state.confirmCount += 1;
        if (!flag) {
            message.style.display = '';
        }
        // 清除之前的计时器，重新设置 2 秒后重置状态
        clearTimeout(state.timer);
        state.timer = setTimeout(() => {
            state.confirmCount = 0;
            message.style.display = 'none';
            deleteState.set(id, state);
        }, 2000);

        deleteState.set(id, state);

        if (!flag) {
            if (state.confirmCount < 2) return; // 第一次点击时仅提示
        }
        // 进入删除状态，防止重复点击
        state.isDeleting = true;
        deleteState.set(id, state);

        try {
            const res = await removeSmsById(id);
            if (res?.result === 'success') {
                if (!flag) {
                    createToast(t('toast_delete_success'), 'green');
                }
                setTimeout(() => {
                    handleSmsRender();
                    state.isDeleting = false;
                }, 300)
            } else {
                createToast(res?.message || t('toast_delete_failed'), 'red');
            }
        } catch {
            createToast(t('toast_opration_failed_network'), 'red');
        }

        // 删除完成后，清理状态
        deleteState.delete(id);
    };

    let deleteAndReSendSms = async (id) => {
        await deleteSMS(id, true)
        //填充
        let smsListEl = document.querySelectorAll("#sms-list .sms-item")
        if (!smsListEl || !smsListEl.length) return
        let smsList = Array.from(smsListEl)
        for (let i in smsList) {
            if (smsList[i].dataset.smsId == id) {
                const PhoneInput = document.querySelector('#PhoneInput')
                const SMSInput = document.querySelector('#SMSInput')
                if (PhoneInput && SMSInput) {
                    PhoneInput.value = smsList[i].dataset.smsPhone
                    SMSInput.value = decodeBase64(smsList[i].dataset.smsContent)
                    await sendSMS()
                }
                break
            }
        }
    }

    let isFirstRender = true
    let lastRequestSmsIds = null
    let handleSmsRender = async () => {
        let list = document.querySelector('#sms-list')
        if (!list) createToast(t('toast_sms_list_node_not_found'), 'red')
        if (isFirstRender) {
            list.innerHTML = ` <li><h2 style="padding: 30px;text-align:center;height:100vh">Loading...</h2></li>`
        }
        isFirstRender = false
        showModal('#smsList')
        let res = await getSms()
        if (res && res.length) {
            //防止重复渲染
            let ids = res.map(item => item.id).join('')
            if (ids === lastRequestSmsIds) return
            lastRequestSmsIds = ids
            const dateStrArr = [t('year'), t('month'), '&nbsp;', ':', ':', '']
            res.sort((a, b) => {
                let date_a = a.date.split(',')
                let date_b = b.date.split(',')
                date_a.pop()
                date_b.pop()
                return Number(date_b.join('')) - Number(date_a.join(''))
            })
            // 收集所有id，已读操作
            const allIds = res?.filter(item => item.tag == '1')?.map(item => item.id)
            if (allIds && allIds.length > 0) {
                try {
                    console.log(allIds, '批量已读短信');
                    readSmsByIds(allIds)
                } catch (error) {
                    console.log('批量已读短信失败', error);
                }
            }
            list.innerHTML = res.map(item => {
                let date = item.date.split(',')
                date.pop()
                date = date.map((item, index) => {
                    return item + dateStrArr[index]
                }).join('')
                return `<li class="sms-item" data-sms-id="${item.id}" data-sms-phone="${item.number}" data-sms-content="${item.content}" style="${item.tag == '3' ? 'background-color:#ffc0cb1f;margin-right:15px' : item.tag != '2' ? 'background-color:#0880001f;margin-left:15px' : 'background-color:#ffc0cb1f;margin-right:15px'}">
                                        <div class="arrow" style="${item.tag == '3' ? 'right:-30px;border-color: transparent transparent transparent #ffc0cb1f' : item.tag == '2' ? 'right:-30px;border-color: transparent transparent transparent #ffc0cb1f' : 'left:-30px;border-color: transparent #0880001f transparent transparent'}"></div>
                                        ${item.tag == "3" ? `<svg fill="var(--dark-text-color)" stroke="currentColor"  onclick="deleteAndReSendSms(${item.id})" class="icon" style="position: absolute;right: 50px;top: 18px;" width="14px" height="14px" viewBox="0 0 1024 1024" version="1.1" xmlns="http://www.w3.org/2000/svg">
                <path d="M815.36 184.96V128a36.48 36.48 0 0 1 10.24-26.88 37.76 37.76 0 0 1 52.48 0 40.96 40.96 0 0 1 11.52 26.88v172.16a40.32 40.32 0 0 1-37.12 37.12h-173.44a40.32 40.32 0 0 1-26.88-11.52 37.76 37.76 0 0 1 0-52.48 35.84 35.84 0 0 1 26.88-10.24h108.8a372.48 372.48 0 0 0-453.12-75.52A367.36 367.36 0 0 0 170.24 364.8a374.4 374.4 0 0 0-19.84 242.56 369.92 369.92 0 0 0 132.48 202.24A375.04 375.04 0 0 0 512 888.32a368.64 368.64 0 0 0 263.68-108.8A376.32 376.32 0 0 0 885.12 512H960A448 448 0 1 1 136.32 270.08a438.4 438.4 0 0 1 192-164.48 444.16 444.16 0 0 1 256-32 455.68 455.68 0 0 1 230.4 111.36z"></path>
            </svg>`: ""}
                                        <div class="icon" onclick="deleteSMS(${item.id})">
                                            <span id="message${item.id}" style="color: red;position: absolute;width: 100px;top: 2px;right: 30px;background: var(--dark-tag-color-active);display: none;text-align: center;padding: 4px;border-radius: 8px;backdrop-filter: blur(var(--blur-rate));">确定要删除吗？</span>
                                            <svg fill="var(--dark-text-color)" stroke="currentColor"  xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" t="1742373390977" class="icon" viewBox="0 0 1024 1024" version="1.1" p-id="2837" width="16" height="16"><path d="M848 144H608V96a48 48 0 0 0-48-48h-96a48 48 0 0 0-48 48v48H176a48 48 0 0 0-48 48v48h768v-48a48 48 0 0 0-48-48zM176 928a48 48 0 0 0 48 48h576a48 48 0 0 0 48-48V288H176v640z m480-496a48 48 0 1 1 96 0v400a48 48 0 1 1-96 0V432z m-192 0a48 48 0 1 1 96 0v400a48 48 0 1 1-96 0V432z m-192 0a48 48 0 1 1 96 0v400a48 48 0 1 1-96 0V432z" p-id="2838"/></svg>
                                        </div>
                                        <p style="color:#adadad;font-size:16px;margin:4px 0">${item.number}${item.tag == '3' ? ` <span style="font-size:.7rem;color:red">(${t("toast_sms_send_failed")})</span>` : ""}</p>
                                        <p>${decodeBase64(item.content)}</p>
                                        <p style="text-align:right;color:#adadad;margin-top:4px">${date}</p>
                                    </li > `
            }).join('')
        } else {
            if (!res) {
                return createToast(t('client_mgmt_fetch_error'), 'red')
                // out()
            }
            list.innerHTML = ` <li> <h2 style="padding: 30px;text-align:center;">${t('no_sms')}</h2></li >`
        }
    }

    let StopStatusRenderTimer = null
    let isNotLoginOnce = true
    let status_login_try_times = 0
    let status_fetch_fail_times = 0
    let statusFetchFailureNotified = false
    let statusLoginFailureNotified = false
    let firmwareUnsupportedWarned = false
    let sessionExpiryPending = false
    const renderStatusLoadFailed = () => {
        const status = document.querySelector('#STATUS')
        if (status) {
            status.innerHTML = `<li style="padding-top: 15px;"><strong onclick="copyText(event)" class="green">${t('status_load_failed')}</strong></li>`
        }
    }
    const hasStoredLoginCredentials = () => {
        const password = localStorage.getItem('kano_sms_pwd')
        const token = localStorage.getItem('kano_sms_token')
        return !!password && (!isNeedToken || !!token)
    }
    // 会话失效统一处理：暂停鉴权请求并弹出登录框，但保留用户输入以便直接重试。
    const expireSession = (toastKey = 'toast_login_expired') => {
        if (sessionExpiryPending) return
        sessionExpiryPending = true
        renderStatusLoadFailed()
        createToast(t(toastKey), 'red')
        out({ clearCredentials: false })
        isFirstRender = true
        lastRequestSmsIds = null
        KANO_TOKEN = null
        common_headers.authorization = null
        status_login_try_times = 0
        initRenderMethod()
    }
    let handlerStatusRenderCore = async (flag = false) => {
        const status = document.querySelector('#STATUS')
        if (flag) {
            const TOKEN = localStorage.getItem('kano_sms_token')
            if (!TOKEN && isNeedToken) {
                return false
            }
            KANO_TOKEN = TOKEN
            common_headers.authorization = KANO_TOKEN
            status.innerHTML = `
        <li style="padding-top: 15px;">
            <strong class="green" style="margin: 10px auto;margin-top: 0; display: flex;flex-direction: column;padding: 40px;">
                <span style="font-size: 50px;" class="spin">🌀</span>
                <span style="font-size: 16px;padding-top: 10px;">loading...</span>
            </strong>
        </li>`
        }

        // 没有可用登录信息或登录弹窗已接管时停止状态轮询，避免每秒产生一批必然 401 的请求。
        if (!(await initRequestData())) {
            renderStatusLoadFailed()
            if (flag && isNotLoginOnce) {
                restoreLoginForm()
                showModal('#tokenModal')
                isNotLoginOnce = false
            }
            return false
        }

        let res = await getUFIData()
        // 首读失败做一次静默重试: 设备刚上电/模组忙时首个请求易超时,
        // 重试一次可消除大部分"获取数据失败"误报,而不是直接打扰用户。
        if (!res && flag) {
            res = await getUFIData()
        }
        // 鉴权失效(口令在别处被改/被删) → 已登录过才弹登录框，避免未登录时反复打扰
        if (res && res.__authInvalid) {
            if (hasStoredLoginCredentials()) {
                expireSession()
            } else {
                expireSession('toast_login_to_get_data')
            }
            return
        }
        if (!res) {
            status_fetch_fail_times += 1
            if (flag || (status_fetch_fail_times >= 2 && !statusFetchFailureNotified)) {
                renderStatusLoadFailed()
                createToast(t('toast_get_data_failed_check_network_pwd'), 'red')
                statusFetchFailureNotified = true
            }
            if (!hasStoredLoginCredentials() && isNotLoginOnce) {
                expireSession('toast_login_to_get_data')
                isNotLoginOnce = false
            }
            return
        }
        status_fetch_fail_times = 0
        statusFetchFailureNotified = false
        if (res) {
            //需要一直保持登录
            if (res.loginfo && res.loginfo != 'ok') {
                try {
                    if (await initRequestData()) {
                        console.log('Login timeout keep login...');
                        const lr = await login()
                        if (lr) {
                            sessionExpiryPending = false
                            status_login_try_times = 0
                            statusLoginFailureNotified = false
                            initRenderMethod()
                            setTimeout(() => handlerStatusRender(false), 0)
                        } else {
                            // 密码/口令已在别处被修改 → 立即失效；网络等临时错误 → 有限次重试
                            const reason = getLastLoginError()
                            if (reason === 'password' || reason === 'token') {
                                expireSession()
                                return
                            }
                            console.log('Login faild, try again...');
                            renderStatusLoadFailed()
                            if (!statusLoginFailureNotified) {
                                createToast(t('toast_opration_failed_network'), 'red')
                                statusLoginFailureNotified = true
                            }
                            status_login_try_times += 1
                            if (status_login_try_times >= 3) {
                                expireSession()
                                return
                            }
                        }
                        return //跳过本次渲染
                    }
                    expireSession('toast_login_to_get_data')
                    return
                } catch (e) {
                    console.error('重新登录失败', e)
                    renderStatusLoadFailed()
                    if (!statusLoginFailureNotified) {
                        createToast(t('toast_opration_failed_network'), 'red')
                        statusLoginFailureNotified = true
                    }
                    return
                }
            }

            statusLoginFailureNotified = false

            Object.keys(res).forEach(key => {
                window.UFI_DATA[key] = res[key];
            });

            // 固件版本检测: 只看 cr_version 末尾的 B<数字> (例: BD_CNMU5250V1.0.0B28 -> 28)
            // 小于 B21 视为不受支持, 本次会话只弹一次
            if (!firmwareUnsupportedWarned) {
                const m = String(res.cr_version || '').match(/B(\d+)$/i)
                if (m && parseInt(m[1], 10) < 21) {
                    firmwareUnsupportedWarned = true
                    createToast(t('not_support_firmware'), 'pink', 10000)
                }
            }

            adbQuery()
            isNotLoginOnce = false
            let html = ''
            try {
                const current_cell = document.querySelector('#CURRENT_CELL')
                const select_current_cell_btn = document.querySelector('#SELECT_CURRENT_CELL_BTN')

                const PCI = notNullOrundefinedOrIsShow(res, 'Nr_pci') ? res.Nr_pci : (notNullOrundefinedOrIsShow(res, 'Lte_pci') ? res.Lte_pci : '')
                const FCN = notNullOrundefinedOrIsShow(res, 'Nr_fcn') ? res.Nr_fcn : (notNullOrundefinedOrIsShow(res, 'Lte_fcn') ? res.Lte_fcn : '')
                const BAND_STR = notNullOrundefinedOrIsShow(res, 'Nr_bands') ? "N" + String(res.Nr_bands).replace(/^[Nn]+/, '') : (notNullOrundefinedOrIsShow(res, 'Lte_bands') ? "B" + String(res.Lte_bands).replace(/^[Bb]+/, '') : '')
                const RSRP = notNullOrundefinedOrIsShow(res, 'Z5g_rsrp') ? res.Z5g_rsrp : (notNullOrundefinedOrIsShow(res, 'lte_rsrp') ? res.lte_rsrp : '')
                const SINR = notNullOrundefinedOrIsShow(res, 'Nr_snr') ? res.Nr_snr : (notNullOrundefinedOrIsShow(res, 'Lte_snr') ? res.Lte_snr : '')
                const RSRQ = notNullOrundefinedOrIsShow(res, 'nr_rsrq') ? res.nr_rsrq : (notNullOrundefinedOrIsShow(res, 'lte_rsrq') ? res.lte_rsrq : '')

                if (!PCI || !FCN) {
                    if (current_cell) {
                        current_cell.innerHTML = `<tr><td colspan="6" style="opacity:.66;text-align:center;color:var(--dark-text-color)">${t('no_cell_connected')}</td></tr>`
                    }
                    if (select_current_cell_btn) {
                        select_current_cell_btn.onclick = () => {
                            createToast(t('no_cell_connected'), 'pink')
                        }
                    }
                }

                if (select_current_cell_btn) {
                    const isNr = notNullOrundefinedOrIsShow(res, 'Nr_pci') && res.Nr_pci
                    const band = isNr ? res.Nr_bands : res.Lte_bands
                    select_current_cell_btn.onclick = () => {
                        // 已去掉 4G 选项, 不再切换 RAT 单选; 直接回填当前小区参数(按 5G 锁定)。
                        onSelectCellRow(PCI, FCN, band)
                    }
                }

                if (current_cell) {
                    const isNr = notNullOrundefinedOrIsShow(res, 'Nr_pci') && res.Nr_pci
                    const networkType = isNr ? '5G' : '4G'
                    let cellHtml = `
            <tr onclick="onSelectCellRow(${PCI},${FCN},'${BAND_STR}')" style="cursor: pointer;">
                <td>${networkType} PCC</td>
                <td>${BAND_STR}</td>
                <td>${FCN}</td>
                <td>${PCI}</td>
                <td>${kano_parseSignalBar(RSRP)}</td>
                <td>${kano_parseSignalBar(SINR, -10, 30, 13, 0)}</td>
                <td>${kano_parseSignalBar(RSRQ, -20, -3, -9, -12)}</td>
            </tr>`;
                    if (isNr && res.nrca) {
                        const nrCarriers = parseNrCarriers(res);
                        nrCarriers.forEach((c, i) => {
                            cellHtml += `
            <tr style="cursor: pointer;">
                <td>${networkType} SCC${i}</td>
                <td>${c.band}</td>
                <td>${c.channel}</td>
                <td>${c.pci}</td>
                <td>${kano_parseSignalBar(c.rsrp)}</td>
                <td>${kano_parseSignalBar(c.sinr, -10, 30, 13, 0)}</td>
                <td>${kano_parseSignalBar(c.rsrq, -20, -3, -9, -12)}</td>
            </tr>`;
                        });
                    } else if (!isNr && res.lteca) {
                        const lteCarriers = parseLteCarriers(res);
                        lteCarriers.forEach((c, i) => {
                            cellHtml += `
            <tr style="cursor: pointer;">
                <td>${networkType} SCC${i}</td>
                <td>${c.band}</td>
                <td>${c.channel}</td>
                <td>${c.pci}</td>
                <td>${kano_parseSignalBar(c.rsrp)}</td>
                <td>${kano_parseSignalBar(c.sinr, -10, 30, 13, 0)}</td>
                <td>${kano_parseSignalBar(c.rsrq, -20, -3, -9, -12)}</td>
            </tr>`;
                        });
                    }
                    current_cell.innerHTML = cellHtml;
                }
            } catch (e) {
                console.error("render PCI blocks fail:", e);
            }

            try {
                if (QORS_MESSAGE) {
                    res['QORS_MESSAGE'] = QORS_MESSAGE
                }
                const unreadEl = document.querySelector('#UNREAD_SMS')
                if (res.sms_unread_num && res.sms_unread_num > 0) {
                    unreadEl.style.display = ''
                    unreadEl.innerHTML = res.sms_unread_num > 99 ? '99+' : res.sms_unread_num
                } else {
                    unreadEl.innerHTML = ''
                    unreadEl.style.display = 'none'
                }
            } catch { }

            let statusHtml_base = {
                QORS_MESSAGE: (() => {
                    // QCI 等级 + AMBR (峰值速率) 合并显示, 对应 WebSSH OPENWRT_UBUS_REFERENCE.md §4.2。
                    // ambr_dl_max/ambr_ul_max 来自 /data/logfs/key.log 的 session_ambr_* (Mbps),
                    // 与单独的 ambr 行同源; QCI 来自 key.log 的 qci/5qi 字段。
                    // 不走 isIncludeInShowList 检查 (避免被 localStorage 旧 showList 拦截)。
                    const has = (v) => v != null && v !== '' && v !== 'null' && v !== 'undefined'
                    const hasQci = has(res.qci)
                    const hasDl = has(res.ambr_dl_max)
                    const hasUl = has(res.ambr_ul_max)
                    if (!hasQci && !hasDl && !hasUl) return ''
                    const parts = []
                    if (hasQci) parts.push(`QCI：${res.qci}`)
                    if (hasDl || hasUl) {
                        const dl = `⬇️&nbsp;${res.ambr_dl_max || '?'} M`
                        const ul = `⬆️&nbsp;${res.ambr_ul_max || '?'} M`
                        parts.push(`<span style="white-space:nowrap">${dl}&nbsp;&nbsp;${ul}</span>`)
                    }
                    return `<strong onclick="copyText(event)" class="green">${parts.join('&nbsp;&nbsp;')}</strong>`
                })(),
                network_type: `${notNullOrundefinedOrIsShow(res, 'network_type') ? `<strong onclick="copyText(event)"  class="green">${t('network_status')}：${tCarrier(res.network_provider_fullname)} ${fmtNetworkType(res)}</strong>` : ''}`,
                wifi_access_sta_num: `${notNullOrundefinedOrIsShow(res, 'wifi_access_sta_num') ? `<strong onclick="copyText(event)"  class="blue">${t('wifi_client_num')}：${res.wifi_access_sta_num}</strong>` : ''}`,
                battery: `${notNullOrundefinedOrIsShow(res, 'battery') && (res.battery_value != '' || res.battery_vol_percent != '') ? `<strong onclick="copyText(event)"  class="green">${res.battery_charging == "1" ? `${t('charging')}` : `${t('battery_level')}`}：${kano_parseSignalBar(res.battery, 1, 100, 50, 10, undefined, " %")}</strong>` : ''}`,
                battery_temperature: `${notNullOrundefinedOrIsShow(res, 'battery_temperature') ? `<strong onclick="copyText(event)"  class="blue">${t('battery_temp') || '电池温度'}：<span style="text-align:center;display:inline-block;width: 8ch;">${String(Number(res.battery_temperature / 1000).toFixed(1)).padStart(5, ' ')} ℃</span></strong>` : ''}`,
                rssi: `${notNullOrundefinedOrIsShow(res, 'rssi') || notNullOrundefinedOrIsShow(res, 'network_signalbar', true) ? `<strong onclick="copyText(event)"  class="green">${t('rssi')}：${kano_getSignalEmoji(res.network_signalbar)}</strong>` : ''}`,
                cpu_temp: `${notNullOrundefinedOrIsShow(res, 'cpu_temp') ? `<strong onclick="copyText(event)"  class="blue">${t('cpu_temp')}：<span style="text-align:center;display:inline-block;width: 8ch;">${String(Number(res.cpu_temp / 1000).toFixed(2)).padStart(5, ' ')} ℃</span></strong>` : ''}`,
                cpu_usage: `${notNullOrundefinedOrIsShow(res, 'cpu_usage') ? `<strong onclick="copyText(event)"  class="blue">${t('cpu_usage')}：<span style="text-align:center;display:inline-block;width: 8ch;">${String(Number(res.cpu_usage).toFixed(2)).padStart(5, ' ')} %</span></strong>` : ''}`,
                mem_usage: `${notNullOrundefinedOrIsShow(res, 'mem_usage') ? `<strong onclick="copyText(event)"  class="blue">${t("ram_usage")}：<span style="text-align:center;display:inline-block;width: 8ch;">${String(Number(res.mem_usage).toFixed(2)).padStart(5, ' ')} %</span></strong>` : ''}`,
                realtime_time: `${notNullOrundefinedOrIsShow(res, 'realtime_time') ? `<strong onclick="copyText(event)"  class="blue">${t('link_realtime')}：${kano_formatTime(Number(res.realtime_time))}${res.month_time ? `&nbsp;<span style="color:white">/</span>&nbsp;${t('total_link_time')}: ` + kano_formatTime(Number(res.month_time)) : ''}</strong>` : ''}`,
                monthly_tx_bytes: `${notNullOrundefinedOrIsShow(res, 'month_tx_bytes') || notNullOrundefinedOrIsShow(res, 'month_rx_bytes') ? `<strong onclick="copyText(event)"  class="blue">${t("monthly_rx_bytes")}：<span class="red">${formatBytes(Number(res.month_tx_bytes) + Number(res.month_rx_bytes))}</span>${(res.data_volume_limit_size || res.flux_data_volume_limit_size) && (res.flux_data_volume_limit_switch == '1' || res.data_volume_limit_switch == '1') ? `&nbsp;<span style="color:white">/</span>&nbsp;${t('total_limit_bytes')}：` + formatBytes((() => {
                    const limit_size = res.data_volume_limit_size ? res.data_volume_limit_size : res.flux_data_volume_limit_size
                    if (!limit_size) return ''
                    return limit_size.split('_')[0] * limit_size.split('_')[1] * Math.pow(1024, 2)
                })()) : ''}</strong>` : ''}`,
                daily_data: `${notNullOrundefinedOrIsShow(res, 'daily_data') ? `<strong onclick="copyText(event)"  class="blue">${t('daily_data')}：${formatBytes(res.daily_data)}${res.monthly_data ? ` / ${t('monthly_data')}：${formatBytes(res.monthly_data)}` : ''}</strong>` : ''}`,
                tx_usage: ``,
                rx_usage: `${(notNullOrundefinedOrIsShow(res, 'day_rx_bytes') || notNullOrundefinedOrIsShow(res, 'month_rx_bytes')) ? `<strong onclick="copyText(event)" class="blue">${t('download_usage') || '下载用量'}：${t('daily') || '当日'} ${formatBytes(Number(res.day_rx_bytes || 0))} / ${t('monthly') || '本月'} ${formatBytes(Number(res.month_rx_bytes || 0))}</strong>` : ''}`,
                total_data: `${(notNullOrundefinedOrIsShow(res, 'total_tx_bytes') || notNullOrundefinedOrIsShow(res, 'total_rx_bytes')) ? `<strong onclick="copyText(event)" class="blue">${t('total_upload') || '总上传'} ${formatBytes(Number(res.total_tx_bytes || 0))} / ${t('total_download') || '总下载'} ${formatBytes(Number(res.total_rx_bytes || 0))}</strong>` : ''}`,
                uptime: `${notNullOrundefinedOrIsShow(res, 'uptime') ? `<strong onclick="copyText(event)" class="blue">${t('uptime') || '已运行'}：${kano_formatTime(Number(res.uptime))}</strong>` : ''}`,
                ambr: `${(notNullOrundefinedOrIsShow(res, 'ambr_dl_max') || notNullOrundefinedOrIsShow(res, 'ambr_ul_max')) ? `<strong onclick="copyText(event)" class="green">⬇️&nbsp;${res.ambr_dl_max || '?'} M&nbsp;&nbsp;⬆️&nbsp;${res.ambr_ul_max || '?'} M</strong>` : ''}`,
                current_now: `${notNullOrundefinedOrIsShow(res, 'current_now') && (res.battery_value != '' || res.battery_vol_percent != '') ? `<strong onclick="copyText(event)"  class="blue">${t('battery_current')}：<span style="text-align:center">${(res.current_now / 1000).toFixed(2)}<span style="margin-right:0.5ch">mA</span></span></strong>` : ''}`,
                voltage_now: `${notNullOrundefinedOrIsShow(res, 'voltage_now') && (res.battery_value != '' || res.battery_vol_percent != '') ? `<strong onclick="copyText(event)"  class="blue">${t('battery_voltage')}：${(res.voltage_now / 1000000).toFixed(3)} V</strong>` : ''}`,
                realtime_rx_thrpt: `${(res.real_rx_speed != null || res.real_tx_speed != null) ? `<strong onclick="copyText(event)" class="blue">${t("current_network_speed")}: <span style="text-align:center;white-space:nowrap;overflow:hidden;display:inline-block;width: 14ch;">⬇️&nbsp;${formatBytes(Number(res.real_rx_speed || 0))}/S</span><span style="white-space:nowrap;overflow:hidden;text-align:center;display:inline-block;width: 14ch;font-weight:bolder">⬆️&nbsp;${formatBytes(Number(res.real_tx_speed || 0))}/S</span></strong>` : ''}`,
            }
            let statusHtml_net = {
                nr_ca_status: (() => {
                    const ca = parseNrCaStatus(res);
                    if (!ca.hasCA) return '';
                    const dl = ca.dl === 'active' ? '✅' : '❌';
                    const ul = ca.ul === 'active' ? '✅' : '❌';
                    return `<strong onclick="copyText(event)" class="blue">5G CA状态：下行${dl} 上行${ul}</strong>`;
                })(),
                lte_ca_status: (() => {
                    const ca = parseLteCaStatus(res);
                    if (!ca.hasCA) return '';
                    const dl = ca.dl === 'active' ? '✅' : '❌';
                    const ul = ca.ul === 'active' ? '✅' : '❌';
                    return `<strong onclick="copyText(event)" class="blue">4G CA状态：下行${dl} 上行${ul}</strong>`;
                })(),
                ...(() => {
                    const sccItems = {};
                    const isNr = res.Nr_pci || res.nr5g_pci;
                    const carriers = isNr ? parseNrCarriers(res) : parseLteCarriers(res);
                    carriers.forEach((c, i) => {
                        sccItems[`scc${i}_rsrp`] = `<strong onclick="copyText(event)" class="green">SCC${i}接收功率：${kano_parseSignalBar(c.rsrp)}</strong>`;
                        sccItems[`scc${i}_sinr`] = `<strong onclick="copyText(event)" class="green">SCC${i} SINR：${kano_parseSignalBar(c.sinr, -10, 30, 13, 0)}</strong>`;
                        sccItems[`scc${i}_rsrq`] = `<strong onclick="copyText(event)" class="green">SCC${i} RSRQ：${kano_parseSignalBar(c.rsrq, -20, -3, -9, -12)}</strong>`;
                        sccItems[`scc${i}_band`] = `<strong onclick="copyText(event)" class="green">SCC${i}注册频段：${c.band}</strong>`;
                        sccItems[`scc${i}_freq`] = `<strong onclick="copyText(event)" class="blue">SCC${i}频率：${c.channel}</strong>`;
                        sccItems[`scc${i}_bw`] = `<strong onclick="copyText(event)" class="blue">SCC${i}频宽：${c.bw}</strong>`;
                        sccItems[`scc${i}_pci`] = `<strong onclick="copyText(event)" class="green">SCC${i} PCI：${c.pci}</strong>`;
                        sccItems[`scc${i}_rssi`] = `<strong onclick="copyText(event)" class="blue">SCC${i} RSSI：${c.rssi}</strong>`;
                    });
                    return sccItems;
                })(),
                Z5g_rsrp: notNullOrundefinedOrIsShow(res, 'Z5g_rsrp') ? `<strong onclick="copyText(event)" class="green">${t('5g_rsrp')}：${kano_parseSignalBar(res.Z5g_rsrp)}</strong>` : '',
                Lte_snr: notNullOrundefinedOrIsShow(res, 'Lte_snr') ? `<strong onclick="copyText(event)" class="blue">${t('4g_sinr')}：${kano_parseSignalBar(res.Lte_snr, -10, 30, 13, 0)}</strong>` : '',
                Lte_bands: notNullOrundefinedOrIsShow(res, 'Lte_bands') ? `<strong onclick="copyText(event)" class="blue">${t('4g_band')}：${fmtBand(res.Lte_bands, false)}</strong>` : '',
                Lte_fcn: notNullOrundefinedOrIsShow(res, 'Lte_fcn') ? `<strong onclick="copyText(event)" class="green">${t('4g_freq')}：${res.Lte_fcn}</strong>` : '',
                Lte_bands_widths: (() => {
                    const bw = fmtBandwidth(res.Lte_bands_widths, res.lteca, 4)
                    return bw ? `<strong onclick="copyText(event)" class="green">${t('4g_bandwidth')}：${bw}</strong>` : ''
                })(),
                Lte_pci: notNullOrundefinedOrIsShow(res, 'Lte_pci') ? `<strong onclick="copyText(event)" class="blue">${t('4g_pci')}：${res.Lte_pci}</strong>` : '',
                lte_rsrq: notNullOrundefinedOrIsShow(res, 'lte_rsrq') ? `<strong onclick="copyText(event)" class="blue">${t('4g_rsrq')}：${kano_parseSignalBar(res.lte_rsrq, -20, -3, -9, -12)}</strong>` : '',
                lte_rssi: notNullOrundefinedOrIsShow(res, 'lte_rssi') ? `<strong onclick="copyText(event)" class="green">${t('4g_rssi')}：${res.lte_rssi}</strong>` : '',
                Lte_cell_id: notNullOrundefinedOrIsShow(res, 'Lte_cell_id') ? `<strong onclick="copyText(event)" class="green">${t('4g_cell_id')}：${res.Lte_cell_id}</strong>` : '',
                Nr_snr: notNullOrundefinedOrIsShow(res, 'Nr_snr') ? `<strong onclick="copyText(event)" class="green">${t('5g_sinr')}：${kano_parseSignalBar(res.Nr_snr, -10, 30, 13, 0)}</strong>` : '',
                Nr_bands: notNullOrundefinedOrIsShow(res, 'Nr_bands') ? `<strong onclick="copyText(event)" class="green">${t('5g_band')}：N${String(res.Nr_bands).replace(/^[Nn]+/, '')}</strong>` : '',
                Nr_fcn: notNullOrundefinedOrIsShow(res, 'Nr_fcn') ? `<strong onclick="copyText(event)" class="blue">${t('5g_freq')}：${res.Nr_fcn}</strong>` : '',
                Nr_bands_widths: (() => {
                    const direct = (res.Nr_bands_widths !== undefined && res.Nr_bands_widths !== '') ? res.Nr_bands_widths : res.nr5g_bandwidth
                    const bw = fmtBandwidth(direct, res.nrca, 5)
                    return bw ? `<strong onclick="copyText(event)" class="blue">${t('5g_bandwidth')}：${bw}</strong>` : ''
                })(),
                Nr_pci: notNullOrundefinedOrIsShow(res, 'Nr_pci') ? `<strong onclick="copyText(event)" class="green">${t('5g_pci')}：${res.Nr_pci}</strong>` : '',
                nr_rsrq: notNullOrundefinedOrIsShow(res, 'nr_rsrq') ? `<strong onclick="copyText(event)" class="green">${t('5g_rsrq')}：${kano_parseSignalBar(res.nr_rsrq, -20, -3, -9, -12)}</strong>` : '',
                nr_rssi: notNullOrundefinedOrIsShow(res, 'nr_rssi') ? `<strong onclick="copyText(event)" class="blue">${t('5g_rssi')}：${res.nr_rssi}</strong>` : '',
                Nr_cell_id: notNullOrundefinedOrIsShow(res, 'Nr_cell_id') ? `<strong onclick="copyText(event)" class="blue">${t('5g_cell_id')}：${res.Nr_cell_id}</strong>` : '',
            };

            let statusHtml_other = {
                client_ip: notNullOrundefinedOrIsShow(res, 'client_ip') ? `<strong onclick="copyText(event)" class="blue">${t('client_ip')}：${res.client_ip}</strong>` : '',
                model: notNullOrundefinedOrIsShow(res, 'model') ? `<strong onclick="copyText(event)" class="blue">${t('device_model')}：${friendlyModelName(res.model)}</strong>` : '',
                cr_version: notNullOrundefinedOrIsShow(res, 'cr_version') ? `<strong onclick="copyText(event)" class="blue">${t('version')}：${res.cr_version}</strong>` : '',
                iccid: notNullOrundefinedOrIsShow(res, 'iccid') ? `<strong onclick="copyText(event)" class="blue">ICCID：${res.iccid}</strong>` : '',
                imei: notNullOrundefinedOrIsShow(res, 'imei') ? `<strong onclick="copyText(event)" class="blue">IMEI：${res.imei}</strong>` : '',
                imsi: notNullOrundefinedOrIsShow(res, 'imsi') ? `<strong onclick="copyText(event)" class="blue">IMSI：${res.imsi}</strong>` : '',
                ipv6_wan_ipaddr: notNullOrundefinedOrIsShow(res, 'ipv6_wan_ipaddr') ? `<strong onclick="copyText(event)" class="blue">${t('ipv6_addr')}：${res.ipv6_wan_ipaddr}</strong>` : '',
                lan_ipaddr: notNullOrundefinedOrIsShow(res, 'lan_ipaddr') ? `<strong onclick="copyText(event)" class="blue">${t('lan_gateway')}：${res.lan_ipaddr}</strong>` : '',
                mac_address: notNullOrundefinedOrIsShow(res, 'mac_address') ? `<strong onclick="copyText(event)" class="blue">MAC：${res.mac_address}</strong>` : '',
                msisdn: notNullOrundefinedOrIsShow(res, 'msisdn') ? `<strong onclick="copyText(event)" class="blue">${t('msisdn')}：${res.msisdn}</strong>` : '',
                modem_msn: notNullOrundefinedOrIsShow(res, 'modem_msn') ? `<strong onclick="copyText(event)" class="blue">${t('Modem MSN') || 'MSN'}：${res.modem_msn}</strong>` : '',
                internal_available_storage: (notNullOrundefinedOrIsShow(res, 'internal_available_storage') || notNullOrundefinedOrIsShow(res, 'internal_total_storage')) ? `<strong onclick="copyText(event)" class="blue">${t('internal_storage')}：${formatBytes(res.internal_used_storage)} ${t('used_storage')} / ${formatBytes(res.internal_total_storage)} ${t('total_storage')}</strong>` : '',
            };

            html += `<li style="padding-top: 15px;"><p>`
            showList.statusShowList.forEach(item => {
                if (statusHtml_base[item.name] && item.isShow) {
                    html += statusHtml_base[item.name]
                }
            })
            html += `</p></li>`

            // CA状态
            const isNr = notNullOrundefinedOrIsShow(res, 'Nr_pci') && res.Nr_pci
            let caStatusHtml = ''
            if (isNr) {
                const ca = parseNrCaStatus(res)
                if (ca.hasCA) {
                    const dl = ca.dl === 'active' ? '✅' : '❌'
                    const ul = ca.ul === 'active' ? '✅' : '❌'
                    caStatusHtml = `<strong onclick="copyText(event)" class="blue" style="font-size: 14px; font-weight: normal;">5G CA状态：下行${dl} 上行${ul}</strong>`
                }
            } else {
                const ca = parseLteCaStatus(res)
                if (ca.hasCA) {
                    const dl = ca.dl === 'active' ? '✅' : '❌'
                    const ul = ca.ul === 'active' ? '✅' : '❌'
                    caStatusHtml = `<strong onclick="copyText(event)" class="blue" style="font-size: 14px; font-weight: normal;">4G CA状态：下行${dl} 上行${ul}</strong>`
                }
            }

            // CA 状态徽标只在"表格样式"开启时显示 (未开启表格时不在信号参数标题右侧显示)
            const _tableOpen = localStorage.getItem('signalTableStyle') === '1'
            html += `<div class="title" style="margin: 6px 0;"><b>${t('signal_params')}</b> <span id="caStatusBadge" style="display:${_tableOpen ? 'inline' : 'none'}">${caStatusHtml}</span></div>`

            // 信号参数列表样式
            html += `<div id="SIGNAL_LIST_VIEW">`
            html += `<li style="padding-top: 15px;"><p>`
            showList.signalShowList.forEach(item => {
                if (item.name.startsWith('scc')) return;
                if (statusHtml_net[item.name] && item.isShow) {
                    html += statusHtml_net[item.name]
                }
            })
            Object.keys(statusHtml_net).forEach(key => {
                if (key.startsWith('scc') && statusHtml_net[key]) {
                    const checkbox = document.querySelector(`input[data-name="${key}"]`);
                    if (!checkbox || checkbox.checked) {
                        html += statusHtml_net[key];
                    }
                }
            })
            html += `</p></li>`
            html += `</div>`

            // 信号参数表格样式
            html += `<div id="SIGNAL_TABLE_VIEW" class="signal-table-container">`
            html += renderSignalTable(res)
            html += `</div>`

            html += `<div class="title" style="margin: 6px 0;"><b>${t('device_props')}</b></div>`

            html += `<li style="padding-top: 15px;"><p>`
            showList.propsShowList.forEach(item => {
                if (statusHtml_other[item.name] && item.isShow) {
                    html += statusHtml_other[item.name]
                }
            })
            html += `</p></li>`
            status && (status.innerHTML = html)

            // 初始化信号样式
            initSignalStyle()
        }
    }

    // 状态请求耗时超过刷新间隔时不再并发叠加，防止旧请求长期占住加载状态。
    let statusRenderInFlight = false
    let handlerStatusRender = async (flag = false) => {
        if (statusRenderInFlight) return false
        statusRenderInFlight = true
        try {
            return await handlerStatusRenderCore(flag)
        } finally {
            statusRenderInFlight = false
        }
    }

    // 频段短格式化: "LTE BAND 1"/"1" -> "B1"; "78"/"N78" -> "N78" (与 5G 短格式统一)
    function fmtBand(v, isNr) {
        if (v === undefined || v === null || v === '') return '-'
        const m = String(v).match(/\d+/)
        const num = m ? m[0] : String(v).replace(/^[NBnb\s]+/, '')
        return (isNr ? 'N' : 'B') + num
    }

    // 主载波带宽: 优先用直报字段, 否则从 CA 串(lteca/nrca)首个载波第 idx 段解析, 统一补 MHz 单位。
    function fmtBandwidth(direct, caStr, idx) {
        const isEmpty = x => x === undefined || x === null || x === '' || x === '0'
        let v = direct
        if (isEmpty(v) && caStr) {
            v = String(caStr).split(';')[0].split(',')[idx]
        }
        if (isEmpty(v)) return ''
        return String(v).replace(/\s*MHz\s*/ig, '') + 'MHz'
    }

    // 表格列定义(默认顺序 + 表头文案)。列的显示顺序可由"管理字段-表格列"拖动调整。
    const DEFAULT_SIGNAL_COLS = ['band', 'freq', 'pci', 'rsrp', 'sinr', 'rsrq', 'rssi', 'bw', 'cellid']
    const SIGNAL_COL_LABELS = { band: '频段', freq: '频率', pci: 'PCI', rsrp: 'RSRP', sinr: 'SINR', rsrq: 'RSRQ', rssi: 'RSSI', bw: '频宽', cellid: '基站ID' }

    // 取当前列顺序: 优先用"管理字段-表格列"列表的实时 DOM 顺序, 否则持久化值, 再否则默认。
    const getSignalColOrder = () => {
        const inputs = document.querySelectorAll('#signal_table_columns li input[data-col]')
        if (inputs.length) return [...inputs].map(i => i.getAttribute('data-col'))
        try {
            const saved = JSON.parse(localStorage.getItem('signalColOrder') || 'null')
            if (Array.isArray(saved) && saved.length) {
                const f = saved.filter(c => DEFAULT_SIGNAL_COLS.includes(c))
                if (f.length) return f
            }
        } catch { }
        return DEFAULT_SIGNAL_COLS.slice()
    }

    // 拖动排序结束: 持久化列顺序 + DOM, 并即时重排当前已渲染的表格。
    const saveSignalColOrder = (list) => {
        const order = [...list.querySelectorAll('li input[data-col]')].map(i => i.getAttribute('data-col'))
        if (order.length) localStorage.setItem('signalColOrder', JSON.stringify(order))
        localStorage.setItem('signalTableColumnsDOM', list.innerHTML)
        applySignalColOrderToTable()
    }

    // 按当前列顺序就地重排表格 DOM(载波列无 data-col, 始终保持首列)。
    function applySignalColOrderToTable() {
        const order = getSignalColOrder()
        const table = document.querySelector('#SIGNAL_TABLE_VIEW table')
        if (!table || !order.length) return
        table.querySelectorAll('tr').forEach(tr => {
            order.forEach(col => {
                const cell = tr.querySelector(`[data-col="${col}"]`)
                if (cell) tr.appendChild(cell) // 依次移到末尾, 形成目标顺序
            })
        })
    }

    function renderSignalTable(res) {
        // NSA(5G 非独立组网)下 5G 与 4G 锚点同时在网, 需要两套载波都显示;
        // SA / 纯 4G 则只显示对应一套。用原始信号判定, 不受列表 showList 影响。
        const hasVal = v => v !== undefined && v !== null && v !== '' && v !== '0' && v !== 0
        const has5G = hasVal(res.Nr_pci) || hasVal(res.Z5g_rsrp)
        const has4G = hasVal(res.Lte_pci) || hasVal(res.lte_rsrp) || hasVal(res.lte_rssi)

        const order = getSignalColOrder()
        const cell = (v) => (v === undefined || v === null || v === '') ? '-' : v
        const cellsInOrder = (vals) => order.map(c => `<td data-col="${c}">${cell(vals[c])}</td>`).join('')

        // 生成某一制式(5G/4G)的 PCC 行 + 各 SCC 行。列按 order 顺序输出。
        const ratBlock = (kind) => {
            const isNr = kind === '5G'
            const BW = isNr
                ? fmtBandwidth((res.Nr_bands_widths !== undefined && res.Nr_bands_widths !== '') ? res.Nr_bands_widths : res.nr5g_bandwidth, res.nrca, 5)
                : fmtBandwidth(res.Lte_bands_widths, res.lteca, 4)
            const pcc = {
                band: fmtBand(isNr ? res.Nr_bands : res.Lte_bands, isNr),
                freq: isNr ? res.Nr_fcn : res.Lte_fcn,
                pci: isNr ? res.Nr_pci : res.Lte_pci,
                rsrp: kano_parseSignalBar(isNr ? res.Z5g_rsrp : res.lte_rsrp),
                sinr: kano_parseSignalBar(isNr ? res.Nr_snr : res.Lte_snr, -10, 30, 13, 0),
                rsrq: kano_parseSignalBar(isNr ? res.nr_rsrq : res.lte_rsrq, -20, -3, -9, -12),
                rssi: isNr ? res.nr_rssi : res.lte_rssi,
                bw: BW,
                cellid: isNr ? (res.Nr_cell_id || res.nr5g_cell_id) : (res.Lte_cell_id || res.lte_cell_id),
            }
            let rows = `<tr><td>${kind} PCC</td>${cellsInOrder(pcc)}</tr>`
            const carriers = isNr ? parseNrCarriers(res) : parseLteCarriers(res)
            carriers.forEach((c, i) => {
                const scc = {
                    band: c.band, freq: c.channel, pci: c.pci,
                    rsrp: kano_parseSignalBar(c.rsrp),
                    sinr: kano_parseSignalBar(c.sinr, -10, 30, 13, 0),
                    rsrq: kano_parseSignalBar(c.rsrq, -20, -3, -9, -12),
                    rssi: c.rssi, bw: c.bw, cellid: '-',
                }
                rows += `<tr><td>${kind} SCC${i}</td>${cellsInOrder(scc)}</tr>`
            })
            return rows
        }

        // NSA 下先 5G 后 4G(锚点); 单制式只出对应一套; 都判不出时兜底出一行避免空表。
        let body = ''
        if (has5G) body += ratBlock('5G')
        if (has4G) body += ratBlock('4G')
        if (!body) body = ratBlock('4G')

        const thCells = order.map(c => `<th data-col="${c}">${SIGNAL_COL_LABELS[c] || c}</th>`).join('')
        return `<table class="nice-table">
            <thead><tr><th>载波</th>${thCells}</tr></thead>
            <tbody class="blur-px">${body}</tbody>
        </table>`
    }

    window.toggleSignalStyle = function () {
        const switchEl = document.getElementById('signalTableSwitch')
        const listView = document.getElementById('SIGNAL_LIST_VIEW')
        const tableView = document.getElementById('SIGNAL_TABLE_VIEW')
        const tableOptions = document.getElementById('signalTableOptions')
        const signalSection = document.getElementById('draggable_signal')
        const sccSection = document.getElementById('scc_section')
        if (!switchEl || !listView || !tableView) return

        switchEl.classList.toggle('active')
        const isActive = switchEl.classList.contains('active')

        const caBadge = document.getElementById('caStatusBadge')
        if (caBadge) caBadge.style.display = isActive ? 'inline' : 'none'

        if (isActive) {
            listView.style.display = 'none'
            tableView.classList.add('active')
            if (tableOptions) tableOptions.style.display = 'block'
            if (signalSection) signalSection.style.display = 'none'
            if (sccSection) sccSection.style.display = 'none'
            document.querySelectorAll('#draggable_signal li').forEach(li => li.style.display = 'none')
        } else {
            listView.style.display = ''
            tableView.classList.remove('active')
            if (tableOptions) tableOptions.style.display = 'none'
            if (signalSection) signalSection.style.display = ''
            if (sccSection) sccSection.style.display = ''
            document.querySelectorAll('#draggable_signal li').forEach(li => li.style.display = '')
        }
        localStorage.setItem('signalTableStyle', isActive ? '1' : '0')
        updateSignalTableColumns()
    }

    function updateSignalTableColumns() {
        const tableView = document.getElementById('SIGNAL_TABLE_VIEW')
        if (!tableView) return

        const colCheckboxes = document.querySelectorAll('#signal_table_columns input[data-col]')
        colCheckboxes.forEach(cb => {
            const col = cb.getAttribute('data-col')
            const cells = tableView.querySelectorAll(`[data-col="${col}"]`)
            cells.forEach(cell => {
                cell.style.display = cb.checked ? '' : 'none'
            })
        })
    }

    function initSignalStyle() {
        const savedStyle = localStorage.getItem('signalTableStyle')
        const switchEl = document.getElementById('signalTableSwitch')
        const listView = document.getElementById('SIGNAL_LIST_VIEW')
        const tableView = document.getElementById('SIGNAL_TABLE_VIEW')
        const tableOptions = document.getElementById('signalTableOptions')
        const signalSection = document.getElementById('draggable_signal')
        const sccSection = document.getElementById('scc_section')

        if (savedStyle === '1') {
            if (switchEl) switchEl.classList.add('active')
            if (listView) listView.style.display = 'none'
            if (tableView) tableView.classList.add('active')
            if (tableOptions) tableOptions.style.display = 'block'
            if (signalSection) signalSection.style.display = 'none'
            if (sccSection) sccSection.style.display = 'none'
            document.querySelectorAll('#draggable_signal li').forEach(li => li.style.display = 'none')
        } else {
            if (switchEl) switchEl.classList.remove('active')
            if (listView) listView.style.display = ''
            if (tableView) tableView.classList.remove('active')
            if (tableOptions) tableOptions.style.display = 'none'
            if (signalSection) signalSection.style.display = ''
            if (sccSection) sccSection.style.display = ''
            document.querySelectorAll('#draggable_signal li').forEach(li => li.style.display = '')
        }

        if (tableView) tableView.style.overflowX = 'auto' // 表格默认横向可滚动(原开关已移除)

        const colCheckboxes = document.querySelectorAll('#signal_table_columns input[data-col]')
        colCheckboxes.forEach(cb => {
            const col = cb.getAttribute('data-col')
            const saved = localStorage.getItem('signalCol_' + col)
            if (saved === '0') {
                cb.checked = false
            }
            cb.addEventListener('change', function () {
                localStorage.setItem('signalCol_' + col, this.checked ? '1' : '0')
                updateSignalTableColumns()
            })
        })
        updateSignalTableColumns()
    }

    handlerStatusRender(true)
    StopStatusRenderTimer = requestInterval(() => handlerStatusRender(), REFRESH_TIME)

    async function init() {
        smsSender && smsSender()
        if (!(await initRequestData())) {
            restoreLoginForm()
            showModal('#tokenModal')
        } else {
            isFirstRender = true
            lastRequestSmsIds = null
            handleSmsRender()
            smsSender = requestInterval(() => handleSmsRender(), 2000)
        }
    }

    // init()
    let smsBtn = document.querySelector('#SMS')
    smsBtn.onclick = init

    let clearBtn = document.querySelector('#CLEAR')
    clearBtn.onclick = async () => {
        isFirstRender = true
        lastRequestSmsIds = null
        localStorage.removeItem('kano_sms_pwd')
        localStorage.removeItem('kano_sms_token')
        KANO_TOKEN = null
        KANO_LOGIN_TOKEN_INPUT = ''
        common_headers.authorization = null
        initRenderMethod()
        //退出登录请求
        try {
            login().finally(cookie => {
                logout(cookie)
            })
        } catch { }
        await needToken()
        const label = document.querySelector("#token_div_label2")
        const tokenEl = document.querySelector("#PWD_BLK")
        label.style.display = ""
        tokenEl.style.display = "flex"
        restoreLoginForm()
        createToast(t('toast_logout'), 'green')
        showModal('#tokenModal')
    }

    let initNetworktype = async () => {
        const selectEl = document.querySelector('#NET_TYPE')
        if (!(await initRequestData()) || !selectEl) {
            selectEl.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            selectEl.disabled = true
            return null
        }
        selectEl.style.backgroundColor = ''
        selectEl.disabled = false
        let res = await getData(new URLSearchParams({
            cmd: 'net_select'
        }))
        if (!selectEl || !res || res.net_select == null || res.net_select == undefined) {
            return
        }

        [...selectEl.children].forEach((item) => {
            if (item.value == res.net_select) {
                item.selected = true
            }
        })
    }
    initNetworktype()

    const changeNetwork = async (e, silent = false) => {
        const value = e.target.value.trim()
        if (!(await initRequestData()) || !value) {
            return null
        }
        !silent && createToast(t('toast_changing'), '#BF723F')
        try {
            const cookie = await login()
            if (!cookie) {
                !silent && createToast(t('login_failed_check_pwd'), 'red')
                out()
                return null
            }
            let res = await (await postData(cookie, {
                goformId: 'SET_BEARER_PREFERENCE',
                BearerPreference: value.trim()
            })).json()
            if (res.result == 'success') {
                !silent && createToast(t('toast_oprate_success'), 'green')
            } else {
                createToast(t('toast_oprate_failed'), 'red')
            }
            await initNetworktype()
        } catch (e) {
            // createToast(e.message)
        }
    }

    //WiFi开关切换_INIT
    let initWIFISwitch = async () => {
        const selectEl = document.querySelector('#WIFI_SWITCH')
        if (!selectEl) return null
        if (!(await initRequestData())) {
            selectEl.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            selectEl.disabled = true
            return null
        }

        selectEl.style.backgroundColor = ''
        selectEl.disabled = false
        let { WiFiModuleSwitch, ResponseList } = await getData(new URLSearchParams({
            cmd: 'queryWiFiModuleSwitch,queryAccessPointInfo'
        }))

        const WIFIManagementContent = document.querySelector('#wifiInfo')

        try {
            await initWIFIManagementForm()
        } catch { }

        if (WiFiModuleSwitch == "1") {
            WIFIManagementContent && (WIFIManagementContent.style.display = '')
            if (ResponseList?.length) {
                ResponseList.forEach(item => {
                    if (item.AccessPointSwitchStatus == '1') {
                        selectEl.value = item.ChipIndex == "0" ? 'chip1' : 'chip2'
                    }
                })
            }
        } else {
            WIFIManagementContent && (WIFIManagementContent.style.display = 'none')
            selectEl.value = 0
        }
    }
    initWIFISwitch()

    //WiFi开关切换
    let changeWIFISwitch = async (e) => {
        const selectEl = document.querySelector('#WIFI_SWITCH')
        const value = e.target.value.trim()
        if (!(await initRequestData()) || !value) {
            createToast(t('toast_need_login'), 'red')
            return null
        }
        createToast(t('toast_changing'), '#BF723F')
        const unlockWifiSelect = () => {
            if (!selectEl) return
            selectEl.style.backgroundColor = ''
            selectEl.disabled = false
        }
        try {
            selectEl.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            selectEl.disabled = true
            const cookie = await login()
            if (!cookie) {
                createToast(t('toast_login_failed_check_network'), 'red')
                out()
                unlockWifiSelect()
                return null
            }
            let res = null
            if (value == "0" || value == 0) {
                res = await (await postData(cookie, {
                    goformId: 'switchWiFiModule',
                    SwitchOption: 0
                })).json()
            } else if (value == 'chip1' || value == 'chip2') {
                res = await (await postData(cookie, {
                    goformId: 'switchWiFiChip',
                    ChipEnum: value,
                    GuestEnable: 0
                })).json()
            } else {
                unlockWifiSelect()
                return
            }
            setTimeout(() => {
                try {
                    if (res && res.result == 'success') {
                        createToast(t('toast_op_success_reconnect_wifi'), 'green')
                        initWIFISwitch()
                    } else {
                        createToast(t('toast_oprate_failed'), 'red')
                    }
                } finally {
                    unlockWifiSelect()
                }
            }, 1000);
        } catch (e) {
            unlockWifiSelect()
            createToast(t('toast_oprate_failed'), 'red')
        }
    }

    let initUSBNetworkType = async () => {
        const selectEl = document.querySelector('#USB_TYPE')
        if (!selectEl) return null
        if (!(await initRequestData())) {
            selectEl.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            selectEl.disabled = true
            return null
        }
        selectEl.style.backgroundColor = ''
        selectEl.disabled = false
        let res = await getData(new URLSearchParams({
            cmd: 'usb_network_protocal'
        }))
        if (!res || res.usb_network_protocal == null || res.usb_network_protocal == undefined) {
            return
        }
        ;[...selectEl.children].forEach((item) => {
            if (item.value == res.usb_network_protocal) {
                item.selected = true
            }
        })
    }

    let changeUSBNetwork = async (e) => {
        const value = e.target.value.trim()
        if (!(await initRequestData()) || !value) {
            return null
        }
        createToast(t('toast_changing'), '#BF723F')
        try {
            const cookie = await login()
            if (!cookie) {
                createToast(t('toast_login_failed_check_network'), 'red')
                out()
                return null
            }
            let res = await (await postData(cookie, {
                goformId: 'SET_USB_NETWORK_PROTOCAL',
                usb_network_protocal: value.trim()
            })).json()
            if (res.result == 'success') {
                createToast(t('toast_oprate_success_reboot'), 'green')
            } else {
                createToast(t('toast_oprate_failed'), 'red')
            }
            await initUSBNetworkType()
        } catch (e) {}
    }

    let handleWIFIManagementFormSubmit = async (e) => {
        if (window.handleWifiSubmit) return window.handleWifiSubmit()
    }

    //检查网路漫游状态
    let initROAMStatus = async () => {
        const el = document.querySelector('#ROAM')
        if (!(await initRequestData()) || !el) {
            el.onclick = () => createToast(t('toast_please_login'), 'red')
            el.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        let res = await getData(new URLSearchParams({
            cmd: 'roam_setting_option,dial_roam_setting_option'
        }))
        if (res && res.dial_roam_setting_option) {
            res.roam_setting_option = res.dial_roam_setting_option
        }
        if (!el || !res || res.roam_setting_option == null || res.roam_setting_option == undefined) return
        el.onclick = async () => {
            if (!(await initRequestData())) {
                return null
            }
            try {
                const cookie = await login()
                if (!cookie) {
                    createToast(t('toast_login_failed_check_network'), 'red')
                    out()
                    return null
                }
                let res1 = await (await postData(cookie, {
                    goformId: 'SET_CONNECTION_MODE',
                    ConnectionMode: "auto_dial",
                    roam_setting_option: res.roam_setting_option == 'on' ? 'off' : 'on',
                    dial_roam_setting_option: res.roam_setting_option == 'on' ? 'off' : 'on'
                })).json()
                if (res1.result == 'success') {
                    createToast(t('toast_oprate_success'), 'green')
                } else {
                    createToast(t('toast_oprate_failed'), 'red')
                }
                await initROAMStatus()
            } catch (e) {
                // createToast(e.message)
            }
        }
        el.style.backgroundColor = res.roam_setting_option == 'on' ? 'var(--dark-btn-color-active)' : ''
    }
    initROAMStatus()

    const LTE_BAND_META = {
        1:{f:'2100',m:'FDD'},2:{f:'1900',m:'FDD'},3:{f:'1800',m:'FDD'},4:{f:'1700',m:'FDD'},
        5:{f:'850',m:'FDD'},7:{f:'2600',m:'FDD'},8:{f:'900',m:'FDD'},18:{f:'850',m:'FDD'},
        19:{f:'850',m:'FDD'},20:{f:'800',m:'FDD'},26:{f:'850',m:'FDD'},28:{f:'700',m:'FDD'},
        29:{f:'700',m:'FDD'},32:{f:'1500',m:'FDD'},34:{f:'2000',m:'TDD'},38:{f:'2600',m:'TDD'},
        39:{f:'1900',m:'TDD'},40:{f:'2300',m:'TDD'},41:{f:'2500',m:'TDD'},42:{f:'3500',m:'TDD'},
        43:{f:'3700',m:'TDD'},48:{f:'3500',m:'TDD'},66:{f:'1700',m:'FDD'},71:{f:'600',m:'FDD'}
    }
    // U60Pro 自动模式下的基础能力目录；设备另行报告的区域频段会在此基础上追加。
    const LTE_DEFAULT_BANDS = ['1','2','3','4','5','7','8','18','19','20','26','28','29','32','34','38','39','40','41','42','43','48','66']
    const LTE_BAND_CATALOG_STORAGE_KEY = 'kano_lte_band_catalog_v1'
    const NR_BANDS = [
        {b:'1',f:'2100',m:'FDD'},{b:'2',f:'1900',m:'FDD'},{b:'3',f:'1800',m:'FDD'},{b:'5',f:'850',m:'FDD'},
        {b:'7',f:'2600',m:'FDD'},{b:'8',f:'900',m:'FDD'},{b:'18',f:'850',m:'FDD'},{b:'20',f:'800',m:'FDD'},
        {b:'26',f:'850',m:'FDD'},{b:'28',f:'700',m:'FDD'},{b:'29',f:'700',m:'FDD'},{b:'38',f:'2600',m:'TDD'},
        {b:'40',f:'2300',m:'TDD'},{b:'41',f:'2500',m:'TDD'},{b:'48',f:'3500',m:'TDD'},{b:'66',f:'1700',m:'FDD'},
        {b:'71',f:'600',m:'FDD'},{b:'75',f:'1500',m:'SDL'},{b:'77',f:'3700',m:'TDD'},{b:'78',f:'3500',m:'TDD'},
        {b:'79',f:'4700',m:'TDD'}
    ]
    const LTE_OPERATOR_BANDS = {
        cmcc: ['1','3','8','34','38','39','40','41'],
        unicom: ['1','3','8','40','41'],
        telecom: ['1','3','5','8','26','40','41'],
        cbn: ['28']
    }
    const NR_OPERATOR_BANDS = {
        cmcc: ['28','41','79'],
        unicom: ['1','28','78'],
        telecom: ['1','5','28','78'],
        cbn: ['28','41','79']
    }
    const LTE_POLICY_BANDS = {
        stable: {
            cmcc: ['1','3','8'], unicom: ['1','3','8'], telecom: ['1','3','5','8','26'], cbn: ['28']
        },
        performance: {
            cmcc: ['3','34','38','39','40','41'], unicom: ['1','3','40','41'], telecom: ['1','3','40','41'], cbn: ['28']
        }
    }
    const NR_POLICY_BANDS = {
        stable: {
            cmcc: ['28','41'], unicom: ['1','28','78'], telecom: ['1','5','28','78'], cbn: ['28','41']
        },
        performance: {
            cmcc: ['41','79'], unicom: ['78'], telecom: ['78'], cbn: ['41','79']
        }
    }
    const BAND_TABLE_UI = {
        lteBandTable: {
            prefix: 'B', title: '4G LTE', summaryId: 'lteBandSummary', saveLabel: '应用4G配置',
            goformId: 'LTE_BAND_LOCK', paramKey: 'lte_band_lock'
        },
        nrSaBandTable: {
            prefix: 'N', title: '5G SA', summaryId: 'nrSaBandSummary', saveLabel: '应用SA配置',
            goformId: 'NR_BAND_LOCK', paramKey: 'nr_band_lock'
        },
        nrNsaBandTable: {
            prefix: 'N', title: '5G NSA', summaryId: 'nrNsaBandSummary', saveLabel: '应用NSA配置',
            goformId: 'NR_NSA_BAND_LOCK', paramKey: 'nr_nsa_band_lock'
        }
    }
    const normalizeLteBandCatalog = (bands) => [...new Set((bands || [])
        .map(band => String(band).trim().replace(/^[Bb]/, ''))
        .filter(band => LTE_BAND_META[band]))]
        .sort((left, right) => Number(left) - Number(right))
    const loadSavedLteBandCatalog = () => {
        try {
            const saved = JSON.parse(localStorage.getItem(LTE_BAND_CATALOG_STORAGE_KEY) || '[]')
            return Array.isArray(saved) ? normalizeLteBandCatalog(saved) : []
        } catch {
            return []
        }
    }

    let activeBandTable = 'lteBandTable'
    const savedLteBandCatalog = loadSavedLteBandCatalog()
    let lteSupportedBands = normalizeLteBandCatalog([...LTE_DEFAULT_BANDS, ...savedLteBandCatalog])
    let currentLteBands = []
    let currentNrBands = []
    let currentBandProvider = ''
    const bandSelectionBaseline = Object.create(null)
    const bandMode = Object.create(null)
    const bandModeBaseline = Object.create(null)
    const bandSelectionReady = Object.create(null)
    const bandOperationBusy = Object.create(null)
    const bandFeedback = Object.create(null)
    Object.keys(BAND_TABLE_UI).forEach(tbodyId => {
        bandMode[tbodyId] = 'auto'
        bandFeedback[tbodyId] = { text: '正在读取配置', state: 'idle' }
    })

    const bandChipHtml = (tbodyId, band, freq, mode, type) => {
        const label = type === '4G' ? 'B' + band : 'N' + band
        return `<label class="band-chip" data-band="${band}" title="${label} · ${freq} MHz">
            <input type="checkbox" data-type="${type}" data-band="${band}" aria-label="选择 ${label}" onchange="onBandSelectionChange('${tbodyId}')">
            <strong class="band-chip-name">${label}</strong><span class="band-chip-mode">${mode}</span><span class="band-chip-check" aria-hidden="true">✓</span>
            <span class="band-chip-frequency">${freq} MHz</span><span class="band-chip-current">当前频段</span>
        </label>`
    }

    const buildBandTable = (tbodyId, bands, type) => {
        const el = document.getElementById(tbodyId)
        if (!el) return
        el.innerHTML = `<div class="band-chip-list">${bands.map(band => bandChipHtml(tbodyId, band.b, band.f, band.m, type)).join('')}</div>`
    }

    const buildLteBandTable = () => {
        const bands = lteSupportedBands.map(band => LTE_BAND_META[band] ? ({ b: band, ...LTE_BAND_META[band] }) : null).filter(Boolean)
        buildBandTable('lteBandTable', bands, '4G')
    }

    // lte_band 在部分固件的锁定状态下会缩成当前选择，不能每次拿它覆盖可选目录。
    // 可选目录只合并新增频段，并持久化以便刷新页面后仍可重新选择。
    const updateLteBandCatalog = (reportedBands) => {
        const reported = normalizeLteBandCatalog(reportedBands)
        if (!reported.length) return
        lteSupportedBands = normalizeLteBandCatalog([...lteSupportedBands, ...reported])
        try {
            localStorage.setItem(LTE_BAND_CATALOG_STORAGE_KEY, JSON.stringify(lteSupportedBands))
        } catch {}
    }

    const getCheckedFromTable = (tbodyId) => {
        const el = document.getElementById(tbodyId)
        if (!el) return []
        return Array.from(el.querySelectorAll('input[type="checkbox"]:checked')).map(cb => cb.dataset.band)
    }

    const setCheckedInTable = (tbodyId, activeBands) => {
        const el = document.getElementById(tbodyId)
        if (!el) return
        el.querySelectorAll('input[type="checkbox"]').forEach(cb => {
            cb.checked = activeBands.includes(cb.dataset.band)
        })
    }

    const getSupportedBandsForTable = (tbodyId) => {
        if (tbodyId === 'lteBandTable') return lteSupportedBands
        return NR_BANDS.map(band => band.b)
    }

    const getBandMetaForTable = (tbodyId) => {
        if (tbodyId === 'lteBandTable') {
            return Object.entries(LTE_BAND_META).map(([b, meta]) => ({ b, ...meta }))
        }
        return NR_BANDS
    }

    const getAvailableBands = (tbodyId, bands) => {
        const supported = new Set(getSupportedBandsForTable(tbodyId))
        return [...new Set(bands)].filter(band => supported.has(band))
    }

    const getCurrentBandsForTable = (tbodyId) => tbodyId === 'lteBandTable' ? currentLteBands : currentNrBands

    const sameBandSelection = (left, right) => {
        if (left.length !== right.length) return false
        const rightSet = new Set(right)
        return left.every(band => rightSet.has(band))
    }

    const isBandSelectionDirty = (tbodyId) => {
        if (!bandSelectionReady[tbodyId]) return false
        const mode = bandMode[tbodyId] || 'auto'
        const baselineMode = bandModeBaseline[tbodyId] || 'auto'
        if (mode !== baselineMode) return true
        if (mode === 'auto') return false
        return !sameBandSelection(getCheckedFromTable(tbodyId), bandSelectionBaseline[tbodyId] || [])
    }

    const getBandDefaultFeedback = (tbodyId) => {
        if (bandOperationBusy[tbodyId]) return { text: '正在应用配置...', state: 'loading' }
        if (!bandSelectionReady[tbodyId]) return { text: '正在读取配置', state: 'idle' }
        if (isBandSelectionDirty(tbodyId)) {
            return bandMode[tbodyId] === 'auto'
                ? { text: '已切换为自动模式，尚未应用', state: 'dirty' }
                : { text: '配置已修改，尚未应用', state: 'dirty' }
        }
        return bandMode[tbodyId] === 'auto'
            ? { text: '自动模式 · 全部支持频段', state: 'idle' }
            : { text: '与设备配置一致', state: 'idle' }
    }

    const syncBandWorkspace = () => {
        const config = BAND_TABLE_UI[activeBandTable]
        if (!config) return
        const mode = bandMode[activeBandTable] || 'auto'
        const selected = getCheckedFromTable(activeBandTable)
        const current = getCurrentBandsForTable(activeBandTable)
        const dirty = isBandSelectionDirty(activeBandTable)
        const busy = !!bandOperationBusy[activeBandTable]

        document.querySelectorAll('#bandTabs [data-band-table]').forEach(button => {
            const tbodyId = button.dataset.bandTable
            const active = tbodyId === activeBandTable
            button.classList.toggle('is-active', active)
            button.classList.toggle('is-dirty', isBandSelectionDirty(tbodyId))
            button.setAttribute('aria-selected', String(active))
        })
        Object.keys(BAND_TABLE_UI).forEach(tbodyId => {
            const panel = document.getElementById(tbodyId)
            if (!panel) return
            const active = tbodyId === activeBandTable
            panel.hidden = !active
            panel.classList.toggle('is-active', active)
        })

        const title = document.getElementById('bandActiveTitle')
        const currentText = document.getElementById('bandActiveCurrent')
        const planSelect = document.getElementById('bandPlanSelect')
        const invertButton = document.getElementById('bandInvertButton')
        const warning = document.getElementById('bandSafetyWarning')
        const undo = document.getElementById('bandActiveUndo')
        const save = document.getElementById('bandActiveSave')
        const status = document.getElementById('bandActiveStatus')
        const restore = document.getElementById('bandRestoreDefault')

        if (title) title.textContent = config.title
        if (currentText) currentText.textContent = current.length
            ? `当前 ${current.map(band => config.prefix + band).join(' + ')}`
            : '暂未读取到当前频段'
        if (planSelect) planSelect.disabled = busy
        document.querySelectorAll('.band-tools-row button').forEach(button => { button.disabled = busy })
        if (invertButton) invertButton.disabled = busy || mode === 'auto'

        const missingCurrent = mode === 'custom' ? current.filter(band => !selected.includes(band)) : []
        if (warning) {
            warning.hidden = !dirty || missingCurrent.length === 0
            warning.textContent = missingCurrent.length
                ? `未包含当前 ${missingCurrent.map(band => config.prefix + band).join('、')}，应用后连接可能中断`
                : ''
        }
        if (undo) undo.disabled = !dirty || busy
        if (save) {
            save.disabled = !dirty || busy
            save.textContent = config.saveLabel
        }
        if (status) {
            const feedback = bandFeedback[activeBandTable] || getBandDefaultFeedback(activeBandTable)
            status.textContent = feedback.text
            status.dataset.state = feedback.state
        }
        if (restore) restore.disabled = Object.values(bandOperationBusy).some(Boolean)
    }

    const renderBandSelectionUi = (tbodyId, feedback = null) => {
        const config = BAND_TABLE_UI[tbodyId]
        const table = document.getElementById(tbodyId)
        if (!config || !table) return
        const selected = getCheckedFromTable(tbodyId)
        const supported = getSupportedBandsForTable(tbodyId)
        const current = getCurrentBandsForTable(tbodyId)
        const summary = document.getElementById(config.summaryId)
        const mode = bandMode[tbodyId] || 'auto'
        if (summary) summary.textContent = !bandSelectionReady[tbodyId]
            ? '读取中'
            : mode === 'auto' ? '自动' : `${selected.length}/${supported.length}`

        const currentSet = new Set(current)
        const busy = !!bandOperationBusy[tbodyId]
        table.classList.toggle('is-auto', mode === 'auto')
        table.querySelectorAll('.band-chip').forEach(chip => {
            const checkbox = chip.querySelector('input[type="checkbox"]')
            chip.classList.toggle('is-selected', !!(checkbox && checkbox.checked))
            chip.classList.toggle('is-current', currentSet.has(chip.dataset.band))
            if (checkbox) checkbox.disabled = busy
        })

        bandFeedback[tbodyId] = feedback || getBandDefaultFeedback(tbodyId)
        syncBandWorkspace()
    }

    const onBandSelectionChange = (tbodyId) => {
        if (bandOperationBusy[tbodyId]) return
        bandMode[tbodyId] = getCheckedFromTable(tbodyId).length ? 'custom' : 'auto'
        renderBandSelectionUi(tbodyId)
    }

    const toggleBandRow = (tbodyId, row, event) => {
        if (!row || bandMode[tbodyId] === 'auto' || (event && event.target && event.target.closest('input,button,select'))) return
        const checkbox = row.querySelector('input[type="checkbox"]')
        if (!checkbox || checkbox.disabled) return
        checkbox.checked = !checkbox.checked
        onBandSelectionChange(tbodyId)
    }

    const setBandBaseline = (tbodyId, mode = bandMode[tbodyId] || 'auto') => {
        bandSelectionBaseline[tbodyId] = getCheckedFromTable(tbodyId)
        bandModeBaseline[tbodyId] = mode
        bandSelectionReady[tbodyId] = true
        renderBandSelectionUi(tbodyId)
    }

    const undoBandSelection = (tbodyId) => {
        bandMode[tbodyId] = bandModeBaseline[tbodyId] || 'auto'
        setCheckedInTable(tbodyId, bandSelectionBaseline[tbodyId] || [])
        renderBandSelectionUi(tbodyId)
    }

    const selectAllSupportedBands = (tbodyId) => {
        bandMode[tbodyId] = 'custom'
        setCheckedInTable(tbodyId, getSupportedBandsForTable(tbodyId))
        renderBandSelectionUi(tbodyId)
    }

    const clearBandSelection = (tbodyId) => {
        bandMode[tbodyId] = 'auto'
        setCheckedInTable(tbodyId, [])
        renderBandSelectionUi(tbodyId)
    }

    const switchBandTab = (tbodyId) => {
        if (!BAND_TABLE_UI[tbodyId]) return
        activeBandTable = tbodyId
        const plan = document.getElementById('bandPlanSelect')
        if (plan) plan.value = ''
        syncBandWorkspace()
    }

    const selectAllActiveBands = () => selectAllSupportedBands(activeBandTable)
    const invertActiveBands = () => applyBandQuickAction(activeBandTable, 'invert')
    const clearActiveBands = () => clearBandSelection(activeBandTable)
    const undoActiveBandSelection = () => undoBandSelection(activeBandTable)

    const normalizeBandProvider = (value) => {
        const provider = String(value || '').trim().toUpperCase()
        const plmn = (provider.match(/\b460\d{2,3}\b/) || [])[0] || ''
        if (provider.includes('CMCC') || provider.includes('CHINA MOBILE') || provider.includes('中国移动') || provider === 'MOBILE' || /^(460)?(00|02|04|07|08|13)$/.test(plmn)) return 'cmcc'
        if (provider.includes('UNICOM') || provider.includes('CUCC') || provider.includes('中国联通') || /^(460)?(01|06|09)$/.test(plmn)) return 'unicom'
        if (provider.includes('TELECOM') || provider.includes('中国电信') || provider === 'CT' || provider === 'CTCC' || /^(460)?(03|05|11|12)$/.test(plmn)) return 'telecom'
        if (provider.includes('CHINA BROADNET') || provider.includes('CBN') || provider.includes('中国广电') || /^(460)?15$/.test(plmn)) return 'cbn'
        return ''
    }

    const parseCaBands = (value, bandIndex) => {
        if (!value) return []
        return String(value).split(';').map(carrier => carrier.split(',')[bandIndex]).filter(band => /^\d+$/.test(String(band || '').trim())).map(String)
    }

    const updateCurrentBandContext = (res) => {
        if (!res) return
        const lteBand = res['wan_active_band'] || res['lte_ca_pcell_band'] || res['Lte_bands']
        const nrBand = res['nr5g_action_band'] || res['Nr_bands']
        currentLteBands = getAvailableBands('lteBandTable', [
            ...parseCurrentBandsFromValue(lteBand), ...parseCaBands(res.lteca, 1)
        ])
        currentNrBands = getAvailableBands('nrSaBandTable', [
            ...parseCurrentBandsFromValue(nrBand), ...parseCaBands(res.nrca, 3)
        ])
        currentBandProvider = normalizeBandProvider(res.network_provider)
            || normalizeBandProvider(res.network_provider_fullname)
            || currentBandProvider
        Object.keys(BAND_TABLE_UI).forEach(tbodyId => renderBandSelectionUi(tbodyId))
    }

    const refreshCurrentBands = async () => {
        try {
            const res = await getData(new URLSearchParams({
                cmd: 'wan_active_band,lte_ca_pcell_band,Lte_bands,nr5g_action_band,Nr_bands,lteca,nrca,network_provider,network_provider_fullname,network_type'
            }))
            updateCurrentBandContext(res)
        } catch {}
    }

    const getPolicyBands = (tbodyId, policy) => {
        const isLte = tbodyId === 'lteBandTable'
        const current = getCurrentBandsForTable(tbodyId)
        const policies = isLte ? LTE_POLICY_BANDS : NR_POLICY_BANDS
        let bands = currentBandProvider && policies[policy] ? policies[policy][currentBandProvider] || [] : []
        if (!bands.length) {
            const meta = getBandMetaForTable(tbodyId)
            bands = policy === 'stable'
                ? meta.filter(band => Number(band.f) <= 1000 || (band.m === 'FDD' && Number(band.f) <= 2100)).map(band => band.b)
                : meta.filter(band => band.m === 'TDD' || Number(band.f) >= 2500).map(band => band.b)
        }
        return getAvailableBands(tbodyId, [...current, ...bands])
    }

    const applyBandQuickAction = async (tbodyId, action) => {
        const supportedBands = getSupportedBandsForTable(tbodyId)
        let bands = []
        if (action === 'current' || action === 'stable' || action === 'performance') {
            await refreshCurrentBands()
        }
        if (action === 'current') {
            bands = tbodyId === 'lteBandTable' ? currentLteBands : currentNrBands
            if (!bands.length) {
                renderBandSelectionUi(tbodyId, { text: '暂未读取到当前驻留频段', state: 'error' })
                return
            }
        } else if (action === 'stable' || action === 'performance') {
            bands = getPolicyBands(tbodyId, action)
        } else if (action === 'invert') {
            const checked = new Set(getCheckedFromTable(tbodyId))
            bands = supportedBands.filter(band => !checked.has(band))
        } else if (action === 'clear') {
            clearBandSelection(tbodyId)
            return
        }
        bands = getAvailableBands(tbodyId, bands)
        bandMode[tbodyId] = bands.length ? 'custom' : 'auto'
        setCheckedInTable(tbodyId, bands)
        renderBandSelectionUi(tbodyId)
    }

    const applyBandPlan = async (tbodyId, selectEl) => {
        const plan = selectEl && selectEl.value
        if (selectEl) selectEl.value = ''
        if (!plan) return
        if (['current', 'stable', 'performance'].includes(plan)) {
            await applyBandQuickAction(tbodyId, plan)
            return
        }
        if (plan === 'all') {
            clearBandSelection(tbodyId)
            return
        }
        const meta = getBandMetaForTable(tbodyId)
        let bands = []
        if (plan === 'last') {
            undoBandSelection(tbodyId)
            return
        } else if (plan === 'smart' || plan === 'operator') {
            await refreshCurrentBands()
            const plans = tbodyId === 'lteBandTable' ? LTE_OPERATOR_BANDS : NR_OPERATOR_BANDS
            const operatorBands = currentBandProvider ? plans[currentBandProvider] || [] : []
            if (plan === 'operator' && !operatorBands.length) {
                renderBandSelectionUi(tbodyId, { text: '暂未识别当前运营商', state: 'error' })
                return
            }
            bands = operatorBands.length
                ? [...getCurrentBandsForTable(tbodyId), ...operatorBands]
                : getPolicyBands(tbodyId, 'stable')
        } else if (plan === 'fdd' || plan === 'tdd') {
            bands = meta.filter(band => band.m.toLowerCase() === plan).map(band => band.b)
        } else {
            const plans = tbodyId === 'lteBandTable' ? LTE_OPERATOR_BANDS : NR_OPERATOR_BANDS
            bands = plans[plan] || []
        }
        bands = getAvailableBands(tbodyId, bands)
        if (!bands.length) return
        bandMode[tbodyId] = 'custom'
        setCheckedInTable(tbodyId, bands)
        renderBandSelectionUi(tbodyId)
    }

    const applyActiveBandPlan = (selectEl) => applyBandPlan(activeBandTable, selectEl)

    const getBandsForSave = (tbodyId) => {
        const checkedBands = getCheckedFromTable(tbodyId)
        if (bandMode[tbodyId] === 'custom' && checkedBands.length > 0) return checkedBands
        return getSupportedBandsForTable(tbodyId)
    }

    const saveBandConfig = async (tbodyId, goformId, paramKey) => {
        if (bandOperationBusy[tbodyId]) return
        bandOperationBusy[tbodyId] = true
        renderBandSelectionUi(tbodyId, { text: '正在准备应用配置...', state: 'loading' })
        try {
            if (!(await initRequestData())) {
                out()
                throw new Error('初始化失败')
            }
            const cookie = await login()
            if (!cookie) throw new Error(t('toast_login_failed_check_network') || '登录失败')
            const automatic = bandMode[tbodyId] === 'auto' || getCheckedFromTable(tbodyId).length === 0
            const bands = getBandsForSave(tbodyId)
            renderBandSelectionUi(tbodyId, {
                text: automatic ? '正在应用自动模式...' : `正在应用 ${bands.length} 个频段...`,
                state: 'loading'
            })
            const res = await (await postData(cookie, { goformId, [paramKey]: bands.join(',') })).json()
            if (res.result != 'success') throw new Error(t('toast_set_band_failed') || '频段设置失败')
            const refreshed = await waitForBandStatus(tbodyId, bands, automatic)
            bandOperationBusy[tbodyId] = false
            if (!refreshed) {
                renderBandSelectionUi(tbodyId, { text: '配置已提交，但未能刷新设备状态', state: 'error' })
                return
            }
            renderBandSelectionUi(tbodyId)
            createToast(automatic ? '已恢复自动模式' : `已应用 ${bands.length} 个频段`, 'green')
        } catch (error) {
            bandOperationBusy[tbodyId] = false
            renderBandSelectionUi(tbodyId, { text: error.message || '频段设置失败', state: 'error' })
        }
    }

    const saveLteBands = () => saveBandConfig('lteBandTable', 'LTE_BAND_LOCK', 'lte_band_lock')
    const saveNrSaBands = () => saveBandConfig('nrSaBandTable', 'NR_BAND_LOCK', 'nr_band_lock')
    const saveNrNsaBands = () => saveBandConfig('nrNsaBandTable', 'NR_NSA_BAND_LOCK', 'nr_nsa_band_lock')
    const saveActiveBandConfig = () => {
        const config = BAND_TABLE_UI[activeBandTable]
        if (config) return saveBandConfig(activeBandTable, config.goformId, config.paramKey)
    }

    const restoreDefaultBands = async () => {
        if (Object.values(bandOperationBusy).some(Boolean)) return
        Object.keys(BAND_TABLE_UI).forEach(tbodyId => {
            bandOperationBusy[tbodyId] = true
            renderBandSelectionUi(tbodyId, { text: '正在恢复默认频段...', state: 'loading' })
        })
        const allLteBands = Object.keys(LTE_BAND_META)
        const allNrBands = NR_BANDS.map(b => b.b)
        try {
            if (!(await initRequestData())) {
                out()
                throw new Error('初始化失败')
            }
            const cookie = await login()
            if (!cookie) throw new Error(t('toast_login_failed_check_network') || '登录失败')
            let successCount = 0
            const tasks = [
                { goformId: 'LTE_BAND_LOCK', lte_band_lock: allLteBands.join(',') },
                { goformId: 'NR_BAND_LOCK', nr_band_lock: allNrBands.join(',') },
                { goformId: 'NR_NSA_BAND_LOCK', nr_nsa_band_lock: allNrBands.join(',') }
            ]
            for (const task of tasks) {
                try {
                    const res = await (await postData(cookie, task)).json()
                    if (res.result == 'success') successCount++
                } catch {}
            }
            const refreshed = successCount > 0 && await loadBandStatus()
            Object.keys(BAND_TABLE_UI).forEach(tbodyId => { bandOperationBusy[tbodyId] = false })
            if (successCount === tasks.length && refreshed) {
                Object.keys(BAND_TABLE_UI).forEach(tbodyId => renderBandSelectionUi(tbodyId, { text: '已恢复自动模式', state: 'success' }))
            } else if (successCount > 0) {
                Object.keys(BAND_TABLE_UI).forEach(tbodyId => renderBandSelectionUi(tbodyId, { text: `仅完成 ${successCount}/${tasks.length} 项，请重试`, state: 'error' }))
            } else {
                throw new Error('恢复默认频段失败')
            }
        } catch (error) {
            Object.keys(BAND_TABLE_UI).forEach(tbodyId => {
                bandOperationBusy[tbodyId] = false
                renderBandSelectionUi(tbodyId, { text: error.message || '恢复默认频段失败', state: 'error' })
            })
        }
    }

    const parseBandsFromValue = (val) => {
        if (!val) return []
        const s = String(val).trim()
        if (!s || s === '0') return []
        
        // 逗号分隔格式：如 "1,3,7" 或 "N1,N3,N7" 或 "B1,B3,B7"
        if (s.indexOf(',') !== -1) {
            return s.split(',').map(b => {
                const trimmed = b.trim()
                // 移除 N 或 B 前缀
                const num = trimmed.replace(/^[NBnb]/, '')
                return /^\d+$/.test(num) ? num : null
            }).filter(Boolean)
        }
        
        // 单个频段号：如 "78" 或 "N78"
        const singleNum = s.replace(/^[NBnb]/, '')
        if (/^\d+$/.test(singleNum)) {
            const n = parseInt(singleNum, 10)
            if (n >= 1 && n <= 79) return [singleNum]
        }
        
        // 位掩码格式：如 "0x87e29a0e00df" 或大数字
        try {
            const mask = BigInt(s)
            if (mask === 0n) return []
            // 只有当值大于 79 时才当作位掩码解析
            if (mask <= 79n) return []
            const active = []
            for (let b = 1; b <= 79; b++) {
                if ((mask & (1n << BigInt(b - 1))) !== 0n) active.push(String(b))
            }
            return active
        } catch { 
            return []
        }
    }

    const parseCurrentBandsFromValue = (val) => {
        if (val === undefined || val === null || val === '') return []
        const matches = String(val).match(/[NBnb]?\d+/g) || []
        return [...new Set(matches.map(band => band.replace(/^[NBnb]/, '')).filter(band => {
            const n = Number(band)
            return Number.isInteger(n) && n >= 1 && n <= 79
        }))]
    }

    const applyLoadedBandSelection = (tbodyId, bands, forceAuto = false) => {
        const available = getAvailableBands(tbodyId, bands)
        const supported = getSupportedBandsForTable(tbodyId)
        const automatic = forceAuto || available.length === 0 || sameBandSelection(available, supported)
        bandMode[tbodyId] = automatic ? 'auto' : 'custom'
        setCheckedInTable(tbodyId, automatic ? supported : available)
        setBandBaseline(tbodyId, bandMode[tbodyId])
    }

    const loadBandStatus = async () => {
        if (!(await initRequestData())) {
            Object.keys(BAND_TABLE_UI).forEach(tbodyId => renderBandSelectionUi(tbodyId, { text: '读取设备配置失败', state: 'error' }))
            return false
        }
        try {
            const res = await getData(new URLSearchParams({ cmd: 'lte_band,lte_band_lock,nr_band_lock,nr_nsa_band_lock,wan_active_band,lte_ca_pcell_band,Lte_bands,nr5g_action_band,Nr_bands,lteca,nrca,network_provider,network_provider_fullname,network_type' }))
            if (!res) throw new Error('empty response')
            const lockedBands = parseBandsFromValue(res['lte_band_lock'])
            const supportedBands = res['lte_band'] ? normalizeLteBandCatalog(String(res['lte_band']).split(',')) : []
            updateLteBandCatalog(supportedBands)
            buildLteBandTable()
            buildBandTable('nrSaBandTable', NR_BANDS, '5G')
            buildBandTable('nrNsaBandTable', NR_BANDS, '5G')
            updateCurrentBandContext(res)
            const lteChecked = []
            for (const b of supportedBands) {
                if (Number(b) <= 48) {
                    if (lockedBands.includes(b)) lteChecked.push(b)
                } else {
                    lteChecked.push(b)
                }
            }
            applyLoadedBandSelection('lteBandTable', lteChecked, lockedBands.length === 0)
            applyLoadedBandSelection('nrSaBandTable', parseBandsFromValue(res['nr_band_lock']))
            applyLoadedBandSelection('nrNsaBandTable', parseBandsFromValue(res['nr_nsa_band_lock']))
            return true
        } catch {
            Object.keys(BAND_TABLE_UI).forEach(tbodyId => renderBandSelectionUi(tbodyId, { text: '读取设备配置失败', state: 'error' }))
            return false
        }
    }

    const waitForBandStatus = async (tbodyId, expectedBands, automatic) => {
        const attempts = 6
        for (let attempt = 0; attempt < attempts; attempt++) {
            const refreshed = await loadBandStatus()
            if (!refreshed) return false
            const selected = getCheckedFromTable(tbodyId)
            const selectionMatches = sameBandSelection(selected, expectedBands)
            const supported = getSupportedBandsForTable(tbodyId)
            const modeMatches = automatic
                ? bandMode[tbodyId] === 'auto'
                : bandMode[tbodyId] === 'custom' || sameBandSelection(expectedBands, supported)
            if (selectionMatches && modeMatches) return true
            if (attempt < attempts - 1) {
                await new Promise(resolve => setTimeout(resolve, 450 + attempt * 150))
            }
        }
        return false
    }

    buildLteBandTable()
    buildBandTable('nrSaBandTable', NR_BANDS, '5G')
    buildBandTable('nrNsaBandTable', NR_BANDS, '5G')
    Object.keys(BAND_TABLE_UI).forEach(tbodyId => renderBandSelectionUi(tbodyId))
    loadBandStatus()

    const lock5gCell = async () => {
        const pci = (document.getElementById('lock5g-pci') || {}).value
        const arfcn = (document.getElementById('lock5g-arfcn') || {}).value
        const band = (document.getElementById('lock5g-band') || {}).value
        if (!pci || !arfcn) { createToast('请填写 PCI 和 ARFCN', 'red'); return }
        if (!(await initRequestData())) { out(); return }
        const cookie = await login()
        if (!cookie) { createToast(t('toast_login_failed_check_network') || '登录失败', 'red'); return }
        try {
            const res = await (await postData(cookie, {
                goformId: 'CELL_LOCK', rat: '16', pci, earfcn: arfcn, band: band || ''
            })).json()
            if (res.result == 'success') {
                createToast('5G 小区已锁定', 'green')
                initCellInfo()
            } else {
                createToast('5G 小区锁定失败', 'red')
            }
        } catch { createToast('5G 小区锁定失败', 'red') }
    }

    const lock4gCell = async () => {
        const pci = (document.getElementById('lock4g-pci') || {}).value
        const earfcn = (document.getElementById('lock4g-earfcn') || {}).value
        if (!pci || !earfcn) { createToast('请填写 PCI 和 EARFCN', 'red'); return }
        if (!(await initRequestData())) { out(); return }
        const cookie = await login()
        if (!cookie) { createToast(t('toast_login_failed_check_network') || '登录失败', 'red'); return }
        try {
            const res = await (await postData(cookie, {
                goformId: 'CELL_LOCK', rat: '12', pci, earfcn
            })).json()
            if (res.result == 'success') {
                createToast('4G 小区已锁定', 'green')
                initCellInfo()
            } else {
                createToast('4G 小区锁定失败', 'red')
            }
        } catch { createToast('4G 小区锁定失败', 'red') }
    }

    const unlock5gCell = async () => {
        if (!(await initRequestData())) { out(); return }
        const cookie = await login()
        if (!cookie) { createToast(t('toast_login_failed_check_network') || '登录失败', 'red'); return }
        try {
            const res = await (await postData(cookie, {
                goformId: 'CELL_LOCK', rat: '16', pci: '0', earfcn: '0', band: '0'
            })).json()
            if (res.result == 'success') {
                createToast('5G 小区已解锁', 'green')
                initCellInfo()
            } else { createToast('5G 小区解锁失败', 'red') }
        } catch { createToast('5G 小区解锁失败', 'red') }
    }

    const unlock4gCell = async () => {
        if (!(await initRequestData())) { out(); return }
        const cookie = await login()
        if (!cookie) { createToast(t('toast_login_failed_check_network') || '登录失败', 'red'); return }
        try {
            const res = await (await postData(cookie, {
                goformId: 'CELL_LOCK', rat: '12', pci: '0', earfcn: '0'
            })).json()
            if (res.result == 'success') {
                createToast('4G 小区已解锁', 'green')
                initCellInfo()
            } else { createToast('4G 小区解锁失败', 'red') }
        } catch { createToast('4G 小区解锁失败', 'red') }
    }

    const unlockAllCell = async () => {
        if (!(await initRequestData())) { out(); return }
        const cookie = await login()
        if (!cookie) { createToast(t('toast_login_failed_check_network') || '登录失败', 'red'); return }
        try {
            const res = await (await postData(cookie, { goformId: 'UNLOCK_ALL_CELL' })).json()
            if (res.result == 'success') {
                createToast('已解除所有小区锁定', 'green')
                initCellInfo()
            } else { createToast('解除锁定失败', 'red') }
        } catch { createToast('解除锁定失败', 'red') }
    }

    const resetInput = (id) => {
        const el = document.getElementById(id)
        if (el) el.value = ''
    }

    const toggleCellBandField = () => {
        // 不再区分 4G/5G: 一律按 5G 逻辑显示 Band 字段(无论选 4G 还是 5G)。
        const bandField = document.getElementById('cellBandField')
        if (bandField) bandField.style.display = 'flex'
    }
    toggleCellBandField()

    const initCellInfo = async (onlyRefreshLockedInfoList = false) => {
        try {
            const res = await getData(new URLSearchParams({
                cmd: 'lock_nr_cell,lock_lte_cell'
            }))
            if (!res) return
            const lockedList = []
            const parseNr = (res.lock_nr_cell || '').split(',')
            if (parseNr.length >= 2 && parseNr[0] !== '0') {
                lockedList.push({ rat: '16', pci: parseNr[0], earfcn: parseNr[1], band: parseNr[2] || '' })
            }
            const parseLte = (res.lock_lte_cell || '').split(',')
            if (parseLte.length >= 2 && parseLte[0] !== '0') {
                lockedList.push({ rat: '12', pci: parseLte[0], earfcn: parseLte[1] })
            }
            const lockedCellBodyEl = document.querySelector('#LOCKED_CELL_FORM tbody')
            if (lockedCellBodyEl) {
                if (lockedList.length <= 0) {
                    lockedCellBodyEl.innerHTML = `<tr><td colspan="3" style="opacity:.66;text-align:center;color:var(--dark-text-color)">${t('no_locked_cell')}</td></tr>`
                } else {
                    lockedCellBodyEl.innerHTML = lockedList.map(item => {
                        const type = item.rat == '16' ? '5G' : '4G'
                        const bandStr = item.band ? ' (N' + item.band + ')' : ''
                        return `<tr>
                            <td>${type}${bandStr}</td>
                            <td>${item.pci}</td>
                            <td>${item.earfcn}</td>
                        </tr>`
                    }).join('')
                }
            }
            const parts = []
            lockedList.forEach(item => {
                if (item.rat == '16') parts.push('5G: ' + item.pci + ',' + item.earfcn)
                else parts.push('4G: ' + item.pci + ',' + item.earfcn)
            })
        } catch {}
    }

    let cellInfoRequestTimer = null
    initCellInfo()

    const toggleLkcellOpen = (isOpen = false) => {
        const lkCellRefreshBtn = document.querySelector('#lkCellRefreshBtn')
        if (!lkCellRefreshBtn) return
        if (isOpen) {
            cellInfoRequestTimer && cellInfoRequestTimer()
            cellInfoRequestTimer = requestInterval(() => initCellInfo(), REFRESH_TIME + 1500)
            lkCellRefreshBtn.dataset.toggle = "1"
            lkCellRefreshBtn.innerHTML = t('stop_refresh')
        } else {
            cellInfoRequestTimer && cellInfoRequestTimer()
            lkCellRefreshBtn.dataset.toggle = "0"
            cellInfoRequestTimer = null
            lkCellRefreshBtn.innerHTML = t('start_refresh')
        }
    }

    const toggleCellInfoRefresh = (e) => {
        const target = e.target
        if (target) {
            const data = e.target.dataset.toggle
            if (data != "1") {
                toggleLkcellOpen(true)
            } else {
                toggleLkcellOpen(false)
            }
        }
    }

    let onSelectCellRow = (pci, earfcn, band) => {
        let pci_t = document.querySelector('#PCI')
        let earfcn_t = document.querySelector('#EARFCN')
        let band_t = document.querySelector('#CELL_BAND')
        if (pci_t && earfcn_t && isNaN(pci) == false && isNaN(earfcn) == false) {
            pci_t.value = pci
            earfcn_t.value = earfcn
            let bandStr = ''
            if (band_t && band !== undefined && band !== null && band !== '') {
                const cleanBand = String(band).replace(/^[NnBb]+/, '')
                band_t.value = cleanBand
                bandStr = `, Band=${cleanBand}`
            }
            createToast(`${t('toast_has_selected') || '已选择'}: PCI=${pci}, EARFCN=${earfcn}${bandStr}`, 'green')
        }
    }

    const submitCellForm = async (e) => {
        e.preventDefault()
        if (!(await initRequestData())) {
            out()
            return null
        }
        try {
            const cookie = await login()
            if (!cookie) {
                createToast(t('toast_login_failed_check_network'), 'red')
                out()
                return null
            }
            const pciEl = e.target.querySelector('#PCI')
            const earfcnEl = e.target.querySelector('#EARFCN')
            const bandEl = e.target.querySelector('#CELL_BAND')
            if (!pciEl || !earfcnEl) return
            // 已去掉 4G 选项: 一律按 5G 锁定(rat 固定 16)。
            const rat = '16'
            const form = {
                pci: pciEl.value.trim(),
                earfcn: earfcnEl.value.trim(),
                rat
            }
            // 不再区分 4G/5G: 只要填了 Band 就一并提交(按 5G 逻辑, 不再仅限 rat===16)。
            if (bandEl && bandEl.value.trim()) {
                form.band = bandEl.value.trim()
            }
            if (!form.pci || !form.earfcn) {
                createToast(t('toast_data_not_filling_done'), 'red')
                return
            }
            const res = await (await postData(cookie, {
                goformId: 'CELL_LOCK',
                ...form
            })).json()
            if (res.result == 'success') {
                pciEl.value = ''
                earfcnEl.value = ''
                if (bandEl) bandEl.value = ''
                createToast(t('toast_set_cell_success'), 'green')
                initCellInfo(true)
            } else {
                throw t('toast_set_cell_failed')
            }
        } catch (e) {
            createToast(t('toast_set_cell_failed'), 'red')
        }
    }

    let rebootBtnCount = 1
    let rebootTimer = null
    let rebootDevice = async (e) => {
        let target = e.target
        const resetRebootBtn = () => {
            rebootBtnCount = 1
            if (target) {
                target.innerHTML = t('reboot')
                target.style.backgroundColor = ''
            }
        }
        if (!(await initRequestData())) {
            out()
            target.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        target.style.backgroundColor = ''
        rebootTimer && clearTimeout(rebootTimer)
        if (rebootBtnCount == 1) target.innerHTML = t('reboot_confirm')
        if (rebootBtnCount == 2) target.innerHTML = t('reboot_confirm_confirm')
        if (rebootBtnCount >= 3) {
            target.innerHTML = t('rebooting')
            try {
                const cookie = await login()
                if (!cookie) {
                    createToast(t('toast_login_failed_check_network'), 'red')
                    out()
                    resetRebootBtn()
                    return null
                }

                const res = await (await postData(cookie, {
                    goformId: 'REBOOT_DEVICE',
                })).json()

                if (res.result == 'success') {
                    createToast(t('toast_rebot_success'), 'green')
                    // 成功后保持「正在重启」片刻，再复位文案（设备可能已断连）
                    rebootTimer = setTimeout(resetRebootBtn, 5000)
                } else {
                    throw t('toast_reboot_failed')
                }

            } catch {
                createToast(t('toast_reboot_failed'), 'red')
                resetRebootBtn()
            }
            return
        }
        rebootBtnCount++
        rebootTimer = setTimeout(resetRebootBtn, 3000)
    }

    rebootDeviceBtnInit = async () => {
        let target = document.querySelector('#REBOOT')
        if (!(await initRequestData())) {
            target.onclick = () => createToast(t('toast_please_login'), 'red')
            target.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        target.style.backgroundColor = ''
        target.onclick = rebootDevice
    }
    rebootDeviceBtnInit()

    //字段显示隐藏
    document.querySelector("#DICTIONARY").onclick = (e) => {
        showModal('#dictionaryModal')
    }

    document.querySelector('#DIC_LIST')?.addEventListener('click', (e) => {
        let target = e.target
        e.stopPropagation()
        e.stopImmediatePropagation()
        if (target.id == 'DIC_LIST') {
            return
        }
        let inputEl = null
        if ((target.tagName).toLowerCase() != 'input') {
            return
        } else {
            inputEl = target
        }
        let id = inputEl.getAttribute('data-name')
        //寻找这个id属于哪个dragList
        const list_id = inputEl.closest("ul").id
        let list_name = null
        if (list_id == "draggable_status") list_name = 'statusShowList'
        if (list_id == "draggable_signal") list_name = 'signalShowList'
        if (list_id == "draggable_props") list_name = 'propsShowList'

        if (list_name == null) return

        let index = showList[list_name].findIndex(i => i.name == id)
        if (index != -1) {
            showList[list_name][index].isShow = inputEl.checked
        }

        localStorage.setItem('showList', JSON.stringify(showList))
    }, false)

    let resetShowListBtnCount = 1
    let resetShowListTimer = null
    let resetShowList = (e) => {
        const target = e.target
        resetShowListTimer && clearTimeout(resetShowListTimer)
        if (resetShowListBtnCount == 1) target.innerHTML = t('btn_confirm_question')
        if (resetShowListBtnCount >= 2) {
            localStorage.removeItem('showList');
            localStorage.removeItem('statusShowListDOM');
            localStorage.removeItem('signalShowListDOM');
            localStorage.removeItem('propsShowListDOM');
            location.reload()
        }
        resetShowListBtnCount++
        resetShowListTimer = setTimeout(() => {
            resetShowListBtnCount = 1
            target.innerHTML = '重置(全选)'
        }, 3000);
    }

    const startRefresh = () => {
        StopStatusRenderTimer = requestInterval(() => handlerStatusRender(), REFRESH_TIME)
    }
    const stopRefresh = () => {
        StopStatusRenderTimer && StopStatusRenderTimer()
    }

    //暂停开始刷新
    Array.from(document.querySelectorAll('.REFRESH_BTN'))?.forEach(el => {
        el.onclick = (e) => {
            if (e.target.innerHTML == t('start_refresh')) {
                Array.from(document.querySelectorAll('.REFRESH_BTN')).forEach(ee => {
                    ee.innerHTML = t('stop_refresh')
                })
                createToast(t('toast_start_refresh'), 'green')
                startRefresh()
            } else {
                Array.from(document.querySelectorAll('.REFRESH_BTN')).forEach(ee => {
                    ee.innerHTML = t('start_refresh')
                })
                createToast(t('toast_stop_refresh'), 'green')
                stopRefresh()
            }
        }
    })

    //流量管理逻辑
    document.querySelector("#DataManagement").onclick = async () => {
        if (!(await initRequestData())) {
            createToast(t('toast_please_login'), 'red')
            out()
            return null
        }
        // 查流量使用情况
        let res = await getDataUsage()
        if (!res) {
            createToast(t('toast_get_data_usage_failed'), 'red')
            return null
        }

        res = {
            ...res,
            "wan_auto_clear_flow_data_switch": isNullOrUndefiend(res.wan_auto_clear_flow_data_switch) ? res.wan_auto_clear_flow_data_switch : res.flux_auto_clear_flow_data_switch,
            "data_volume_limit_unit": isNullOrUndefiend(res.data_volume_limit_unit) ? res.data_volume_limit_unit : res.flux_data_volume_limit_unit,
            "data_volume_limit_size": isNullOrUndefiend(res.data_volume_limit_size) ? res.data_volume_limit_size : res.flux_data_volume_limit_size,
            "traffic_clear_date": isNullOrUndefiend(res.traffic_clear_date) ? res.traffic_clear_date : res.flux_clear_date,
            "data_volume_alert_percent": isNullOrUndefiend(res.data_volume_alert_percent) ? res.data_volume_alert_percent : res.flux_data_volume_alert_percent,
            "data_volume_limit_switch": isNullOrUndefiend(res.data_volume_limit_switch) ? res.data_volume_limit_switch : res.flux_data_volume_limit_switch,
        }

        // 预填充表单
        const form = document.querySelector('#DataManagementForm')
        if (!form) return null
        let data_volume_limit_switch = form.querySelector('input[name="data_volume_limit_switch"]')
        let wan_auto_clear_flow_data_switch = form.querySelector('input[name="wan_auto_clear_flow_data_switch"]')
        let data_volume_limit_unit = form.querySelector('input[name="data_volume_limit_unit"]')
        let traffic_clear_date = form.querySelector('input[name="traffic_clear_date"]')
        let data_volume_alert_percent = form.querySelector('input[name="data_volume_alert_percent"]')
        let data_volume_limit_size = form.querySelector('input[name="data_volume_limit_size"]')
        let data_volume_limit_type = form.querySelector('select[name="data_volume_limit_type"]')
        let data_volume_used_size = form.querySelector('input[name="data_volume_used_size"]')
        let data_volume_used_type = form.querySelector('select[name="data_volume_used_type"]')

        // (12094630728720/1024/1024)/1048576
        let used_size_type = 1
        const used_size = (() => {
            const total_bytes = ((Number(res.month_rx_bytes || 0) + Number(res.month_tx_bytes || 0))) / Math.pow(1024, 2)

            if (total_bytes < 1024) {
                return total_bytes.toFixed(2)
            } else if (total_bytes >= 1024 && total_bytes < Math.pow(1024, 2)) {
                used_size_type = 1024
                return (total_bytes / 1024).toFixed(2)
            } else {
                used_size_type = Math.pow(1024, 2)
                return (total_bytes / Math.pow(1024, 2)).toFixed(2)
            }
        })()

        data_volume_limit_switch && (data_volume_limit_switch.checked = (res.data_volume_limit_switch || '0').toString() == '1')
        wan_auto_clear_flow_data_switch && (wan_auto_clear_flow_data_switch.checked = (res.wan_auto_clear_flow_data_switch || '').toString() == 'on')
        data_volume_limit_unit && (data_volume_limit_unit.checked = (res.data_volume_limit_unit || '').toString() == 'data')
        traffic_clear_date && (traffic_clear_date.value = (res.traffic_clear_date || '1').toString())
        data_volume_alert_percent && (data_volume_alert_percent.value = (res.data_volume_alert_percent || '0').toString())
        data_volume_limit_size && (data_volume_limit_size.value = (res.data_volume_limit_size || '0_1').split('_')[0] || '0')
        data_volume_limit_type && (() => {
            const val = Number((res.data_volume_limit_size || '0_1').split('_')[1] || '1')
            const option = data_volume_limit_type.querySelector(`option[data-value="${val}"]`)
            option && (option.selected = true)
        })()
        data_volume_used_size && (data_volume_used_size.value = used_size.toString())
        data_volume_used_type && (() => {
            const option = data_volume_used_type.querySelector(`option[data-value="${used_size_type.toFixed(0)}"]`)
            option && (option.selected = true)
        })()
        showModal('#DataManagementModal')
    }

    //流量管理表单提交
    let handleDataManagementFormSubmit = async (e) => {
        e.preventDefault();
        try {
            const cookie = await login()
            if (!cookie) {
                createToast(t('toast_login_failed_check_network'), 'red')
                closeModal('#DataManagementModal')
                setTimeout(() => {
                    out()
                }, 310);
                return null
            }

            let form_data = {
                "data_volume_limit_switch": "0",
                "wan_auto_clear_flow_data_switch": "off",
                "data_volume_limit_unit": "data",
                "traffic_clear_date": "0",
                "data_volume_alert_percent": "0",
                "data_volume_limit_size": "0",
                "data_volume_limit_type": "1", //MB GB TB
                "data_volume_used_size": "0",
                "data_volume_used_type": "1", //MB GB TB
                // 时间
                "notify_deviceui_enable": "0",
            }

            const form = e.target; // 获取表单
            const formData = new FormData(form);

            for (const [key, value] of formData.entries()) {
                switch (key) {
                    case 'data_volume_limit_switch':
                        form_data[key] = value.trim() == 'on' ? '1' : '0'
                        form_data['flux_data_volume_limit_switch'] = value.trim() == 'on' ? '1' : '0'
                        break;
                    case 'wan_auto_clear_flow_data_switch':
                        form_data[key] = value.trim() == 'on' ? 'on' : '0'
                        form_data['flux_auto_clear_flow_data_switch'] = value.trim() == 'on' ? 'on' : '0'
                        break;
                    case 'data_volume_limit_unit':
                        form_data[key] = value.trim() == 'on' ? 'data' : 'time'
                        form_data['flux_data_volume_limit_unit'] = value.trim() == 'on' ? 'data' : 'time'
                        break;
                    case 'traffic_clear_date':
                        if (isNaN(Number(value.trim()))) {
                            createToast(t('toast_clear_date_must_be_number'), 'red')
                            return
                        }
                        if (Number(value.trim()) < 0 || Number(value.trim()) > 31) {
                            createToast(t('toast_clear_date_must_between_1_31'), 'red')
                            return
                        }
                        form_data[key] = value.trim()
                        form_data['flux_clear_date'] = value.trim()
                        break;
                    case 'data_volume_alert_percent':
                        if (isNaN(Number(value.trim())) || value.trim() == '') {
                            createToast(t('toast_alert_threshold_error'), 'red')
                            return
                        }
                        if (Number(value.trim()) < 0 || Number(value.trim()) > 100) {
                            createToast(t('toast_alert_threshold_must_between_0_100'), 'red')
                            return
                        }
                        form_data[key] = value.trim()
                        form_data['flux_data_volume_alert_percent'] = value.trim()
                        break;
                    case 'data_volume_limit_size':
                        if (isNaN(Number(value.trim()))) {
                            createToast(t('toast_plan_must_be_number'), 'red')
                            return
                        }
                        if (Number(value.trim()) <= 0) {
                            createToast(t('toast_plan_must_greater_than_0'), 'red')
                            return
                        }
                        form_data[key] = value.trim()
                        form_data['flux_data_volume_limit_size'] = value.trim()
                        break;
                    case 'data_volume_limit_type':
                        form_data[key] = '_' + value.trim()
                        form_data['flux_data_volume_limit_type'] = '_' + value.trim()
                        break;
                    case 'data_volume_used_size':
                        if (isNaN(Number(value.trim()))) {
                            createToast(t('toast_used_must_be_number'), 'red')
                            return
                        }
                        if (Number(value.trim()) <= 0) {
                            createToast(t('toast_used_must_greater_than_0'), 'red')
                            return
                        }
                        form_data[key] = value.trim()
                        break;
                    case 'data_volume_used_type':
                        form_data[key] = value.trim()
                        break;
                }
            }
            form_data['data_volume_limit_size'] = form_data['data_volume_limit_size'] + form_data['data_volume_limit_type']
            form_data['flux_data_volume_limit_size'] = form_data['data_volume_limit_size']
            const used_data = Number(form_data.data_volume_used_size) * Number(form_data['data_volume_used_type']) * Math.pow(1024, 2)
            const clear_form_data = {
                data_volume_limit_switch: form_data['data_volume_limit_switch'],
                wan_auto_clear_flow_data_switch: 'on',
                traffic_clear_date: '1',
                notify_deviceui_enable: '0',
                flux_data_volume_limit_switch: form_data['data_volume_limit_switch'],
                flux_auto_clear_flow_data_switch: 'on',
                flux_clear_date: '1',
                flux_notify_deviceui_enable: '0'
            }
            delete form_data['data_volume_limit_type']
            //发请求
            try {
                const tempData = form_data['data_volume_limit_switch'] == '0' ? clear_form_data : form_data
                const res = await (await postData(cookie, {
                    goformId: 'DATA_LIMIT_SETTING',
                    ...tempData
                })).json()

                const res1 = await (await postData(cookie, {
                    goformId: 'FLOW_CALIBRATION_MANUAL',
                    calibration_way: form_data.data_volume_limit_unit,
                    time: 0,
                    data: used_data.toFixed(0)
                })).json()

                if (res.result == 'success' && res1.result == 'success') {
                    createToast(t('toast_set_success'), 'green')
                    closeModal('#DataManagementModal')
                } else {
                    throw t('toast_set_failed')
                }
            } catch (e) {
                createToast(e.message, 'red')
            }
        } catch (e) {
            createToast(e.message, 'red')
        }
    };


    //WIFI管理逻辑 — 双面板 (2.4G + 5G)

    function populateWifiPanel(panel, item) {
        if (!panel || !item) return
        const set = (sel, val) => { const el = panel.querySelector(sel); if (el != null) el.value = val }
        set('input[name="SSID"]', item.SSID || '')
        set('input[name="Password"]', decodeBase64(item.Password || ''))
        const bc = panel.querySelector('input[name="ApBroadcastDisabled"]')
        if (bc) bc.checked = String(item.ApBroadcastDisabled ?? '0') == '1'
        const authEl = panel.querySelector('select[name="AuthMode"]')
        const showable = panel.querySelector('.wifi-form-showable')
        if (authEl) {
            authEl.value = item.AuthMode || 'psk2+ccmp'
            if (showable) showable.style.display = (item.AuthMode == 'none') ? 'none' : ''
        }
        const pmfEl = panel.querySelector('select[name="Pmf_switch"]')
        if (pmfEl) pmfEl.value = item.Pmf_switch || '0'
        const qrImg = panel.querySelector('.wifi-qr-img')
        if (qrImg && item.QrImageUrl) {
            fetch(item.QrImageUrl, { headers: common_headers }).then(async (res) => {
                if (!res.ok) throw new Error(res.status)
                const blob = await res.blob()
                const objectURL = URL.createObjectURL(blob)
                qrImg.onload = () => URL.revokeObjectURL(objectURL)
                qrImg.src = objectURL
            }).catch(() => { qrImg.removeAttribute('src') })
        } else if (qrImg) {
            qrImg.removeAttribute('src')
        }
    }

    function collectWifiPanelData(panel) {
        const get = (sel) => { const el = panel.querySelector(sel); return el ? el.value.trim() : '' }
        const band = panel.dataset.band
        const encryption = get('select[name="AuthMode"]')
        const data = {
            SSID: get('input[name="SSID"]'),
            AuthMode: encryption || 'psk2+ccmp',
            Password: '',
            ApBroadcastDisabled: panel.querySelector('input[name="ApBroadcastDisabled"]')?.checked ? 1 : 0,
            ApIsolate: 0,
            ChipIndex: band === '5g' ? 1 : 0,
            AccessPointIndex: band === '5g' ? 'main_5g' : 'main_2g',
            Pmf_switch: get('select[name="Pmf_switch"]') || '0',
        }
        if (encryption === 'none') {
            data.EncrypType = 'NONE'
        } else {
            const pwd = get('input[name="Password"]')
            if (!pwd) return { error: 'empty_password' }
            data.Password = encodeBase64(pwd)
        }
        return data
    }

    let initWIFIManagementForm = async () => {
        try {
            let { WiFiModuleSwitch, ResponseList } = await getData(new URLSearchParams({
                cmd: 'queryWiFiModuleSwitch,queryAccessPointInfo'
            }))
            const list = Array.isArray(ResponseList) ? ResponseList : []
            const wifiInfo = document.querySelector('#wifiInfo')
            if (WiFiModuleSwitch != '1' || !list.length) {
                wifiInfo && (wifiInfo.style.display = 'none')
                return
            }
            wifiInfo && (wifiInfo.style.display = '')
            const ap2g = list.find(a => Number(a.ChipIndex) === 0) || list[0]
            const ap5g = list.find(a => Number(a.ChipIndex) === 1)
            const panel2g = document.querySelector('.wifi-panel[data-band="2g"]')
            const panel5g = document.querySelector('.wifi-panel[data-band="5g"]')
            populateWifiPanel(panel2g, ap2g)
            if (ap5g && panel5g) {
                populateWifiPanel(panel5g, ap5g)
                panel5g.style.display = ''
            } else if (panel5g) {
                panel5g.style.display = 'none'
            }
        } catch (e) {
            console.error(e.message)
        }
    }

    document.querySelector('#WIFIManagement').onclick = async () => {
        if (!(await initRequestData())) {
            createToast(t('toast_please_login'), 'red')
            out()
            return null
        }
        showModal('#WIFIManagementModal')
        await initWIFIManagementForm()
    }

    window.handleWifiSubmit = async () => {
        try {
            const cookie = await login()
            if (!cookie) {
                createToast(t('toast_login_failed_check_network'), 'red')
                closeModal('#WIFIManagementModal')
                setTimeout(() => { out() }, 310)
                return
            }
            const panels = document.querySelectorAll('.wifi-panel')
            const payloads = []
            for (const panel of panels) {
                if (panel.style.display === 'none') continue
                const data = collectWifiPanelData(panel)
                if (data.error === 'empty_password') {
                    const band = panel.dataset.band === '5g' ? '5GHz' : '2.4GHz'
                    return createToast(band + ': ' + t('toast_please_input_pwd'), 'red')
                }
                payloads.push(data)
            }
            let allOk = true
            for (const data of payloads) {
                const res = await (await postData(cookie, {
                    goformId: 'setAccessPointInfo',
                    ...data
                })).json()
                if (res.result !== 'success') allOk = false
            }
            if (allOk) {
                createToast(t('toast_op_success_reconnect_wifi'), 'green')
                closeModal('#WIFIManagementModal')
            } else {
                createToast(t('toast_oprate_failed'), 'red')
            }
        } catch (e) {
            console.error(e.message)
            createToast(t('toast_oprate_failed'), 'red')
        }
    }

    window.handleWifiEncodeChange = (selectEl) => {
        const showable = selectEl.closest('.wifi-panel-body').querySelector('.wifi-form-showable')
        if (showable) showable.style.display = (selectEl.value === 'none') ? 'none' : ''
    }

    window.handleShowPassword = (labelEl) => {
        const cb = labelEl.querySelector('input[type="checkbox"]')
        const pwd = labelEl.closest('.wifi-panel-body').querySelector('.wifi-pwd-input')
        if (cb && pwd) pwd.setAttribute('type', cb.checked ? 'text' : 'password')
    }

    document.querySelector('#PWDINPUT').addEventListener('keydown', (event) => {
        console.log(1, event);
        if (event.key === 'Enter') {
            onTokenConfirm()
        }
    });
    document.querySelector('#TOKEN').addEventListener('keydown', (event) => {
        console.log(2, event);
        if (event.key === 'Enter') {
            onTokenConfirm()
        }
    });

    //无线设备管理
    document.querySelector('#ClientManagement').onclick = async () => {
        if (!(await initRequestData())) {
            createToast(t('toast_please_login'), 'red')
            out()
            return null
        }
        showModal('#ClientManagementModal')
        await initClientManagementModal()
    }

    let initClientManagementModal = async () => {
        try {
            const { station_list, lan_station_list, BlackMacList, BlackNameList, AclMode, devices } = await getData(new URLSearchParams({
                cmd: 'station_list,lan_station_list,queryDeviceAccessControlList,hostNameList'
            }))
            const blackMacList = BlackMacList ? BlackMacList.split(';') : []
            const blackNameList = BlackNameList ? BlackNameList.split(';') : []

            const CONN_CLIENT_LIST = document.querySelector('#CONN_CLIENT_LIST')
            const BLACK_CLIENT_LIST = document.querySelector('#BLACK_CLIENT_LIST')

            let conn_client_html = ''
            let black_list_html = ''

            if (station_list && station_list.length) {
                conn_client_html += station_list.map(({ hostname, ip_addr, mac_addr }) => {
                    let hostname_show = hostname
                    if (devices) {
                        hostname_show = devices.find(i => i.mac == mac_addr)?.hostname || hostname
                    }
                    return `
            <div class="card-item" style="display: flex;width: 100%;margin: 10px 0;overflow: auto;">
                <div style="margin-right: 10px;">
                    <p>
                        <span>${t('client_mgmt_hostname')}：</span><span onclick="copyText(event)">${hostname_show}</span>
                        <svg onclick="editHostName('${hostname_show}','${mac_addr}')" class="svg-icon" style="margin-left:10px" fill="var(--dark-text-color)" stroke="currentColor" viewBox="0 0 1024 1024" version="1.1" xmlns="http://www.w3.org/2000/svg" width=".8rem" height=".8rem"><path d="M568.888889 28.444444v113.777778H142.222222v739.555556h739.555556V455.111111h113.777778v455.111111a85.333333 85.333333 0 0 1-85.333334 85.333334H113.777778A85.333333 85.333333 0 0 1 28.444444 910.222222V113.777778A85.333333 85.333333 0 0 1 113.777778 28.444444h455.111111z" p-id="5380"></path><path d="M881.777778 398.222222m11.377778 0l91.022222 0q11.377778 0 11.377778 11.377778l0 91.022222q0 11.377778-11.377778 11.377778l-91.022222 0q-11.377778 0-11.377778-11.377778l0-91.022222q0-11.377778 11.377778-11.377778Z" p-id="5381"></path><path d="M475.192889 656.327111l-102.286222-4.209778-5.973334-103.537777 346.851556-347.591112a11.377778 11.377778 0 0 1 16.099555-0.056888l92.16 91.591111a11.377778 11.377778 0 0 1 0 16.156444l-346.851555 347.591111zM876.202667 238.762667l-92.16-91.648a11.377778 11.377778 0 0 1 0-16.156445L879.104 36.408889a11.377778 11.377778 0 0 1 16.042667 0l92.16 91.704889a11.377778 11.377778 0 0 1 0 16.099555l-95.004445 94.549334a11.377778 11.377778 0 0 1-16.099555 0z" p-id="5382"></path><path d="M512 28.444444m11.377778 0l91.022222 0q11.377778 0 11.377778 11.377778l0 91.022222q0 11.377778-11.377778 11.377778l-91.022222 0q-11.377778 0-11.377778-11.377778l0-91.022222q0-11.377778 11.377778-11.377778Z" p-id="5383"></path></svg>
                    </p>
                    <p><span>${t('client_mgmt_mac')}：</span><span onclick="copyText(event)">${mac_addr}</span></p>
                    <p><span>${t('client_mgmt_ip')}：</span><span onclick="copyText(event)">${ip_addr}</span></p>
                    <p><span>${t('client_mgmt_conn_type')}：</span><span>${t('client_mgmt_conn_wireless')}</span></p>
                </div>
                <div style="flex:1;text-align: right;">
                    <button class="btn" style="padding: 20px 4px;" 
                        onclick="setOrRemoveDeviceFromBlackList('${[mac_addr, ...blackMacList].join(';')}','${[hostname, ...blackNameList].join(';')}','${AclMode}')">
                        🚫 ${t('client_mgmt_block')}
                    </button>
                </div>
            </div>`}).join('')
            }

            if (lan_station_list && lan_station_list.length) {
                conn_client_html += lan_station_list.map(({ hostname, ip_addr, mac_addr }) => {
                    let hostname_show = hostname
                    if (devices) {
                        hostname_show = devices.find(i => i.mac == mac_addr)?.hostname || hostname
                    }
                    return `
            <div class="card-item" style="display: flex;width: 100%;margin: 10px 0;overflow: auto;">
                <div style="margin-right: 10px;">
                    <p>
                        <span>${t('client_mgmt_hostname')}：</span><span onclick="copyText(event)">${hostname_show}</span>
                        <svg onclick="editHostName('${hostname_show}','${mac_addr}')" class="svg-icon" style="margin-left:10px" fill="var(--dark-text-color)" stroke="currentColor" viewBox="0 0 1024 1024" version="1.1" xmlns="http://www.w3.org/2000/svg" width=".8rem" height=".8rem"><path d="M568.888889 28.444444v113.777778H142.222222v739.555556h739.555556V455.111111h113.777778v455.111111a85.333333 85.333333 0 0 1-85.333334 85.333334H113.777778A85.333333 85.333333 0 0 1 28.444444 910.222222V113.777778A85.333333 85.333333 0 0 1 113.777778 28.444444h455.111111z" p-id="5380"></path><path d="M881.777778 398.222222m11.377778 0l91.022222 0q11.377778 0 11.377778 11.377778l0 91.022222q0 11.377778-11.377778 11.377778l-91.022222 0q-11.377778 0-11.377778-11.377778l0-91.022222q0-11.377778 11.377778-11.377778Z" p-id="5381"></path><path d="M475.192889 656.327111l-102.286222-4.209778-5.973334-103.537777 346.851556-347.591112a11.377778 11.377778 0 0 1 16.099555-0.056888l92.16 91.591111a11.377778 11.377778 0 0 1 0 16.156444l-346.851555 347.591111zM876.202667 238.762667l-92.16-91.648a11.377778 11.377778 0 0 1 0-16.156445L879.104 36.408889a11.377778 11.377778 0 0 1 16.042667 0l92.16 91.704889a11.377778 11.377778 0 0 1 0 16.099555l-95.004445 94.549334a11.377778 11.377778 0 0 1-16.099555 0z" p-id="5382"></path><path d="M512 28.444444m11.377778 0l91.022222 0q11.377778 0 11.377778 11.377778l0 91.022222q0 11.377778-11.377778 11.377778l-91.022222 0q-11.377778 0-11.377778-11.377778l0-91.022222q0-11.377778 11.377778-11.377778Z" p-id="5383"></path></svg>
                    </p>
                    <p><span>${t('client_mgmt_mac')}：</span><span onclick="copyText(event)">${mac_addr}</span></p>
                    <p><span>${t('client_mgmt_ip')}：</span><span onclick="copyText(event)">${ip_addr}</span></p>
                    <p><span>${t('client_mgmt_conn_type')}：</span><span>${t('client_mgmt_conn_wired')}</span></p>
                </div>
            </div>`}).join('')
            }

            if (blackMacList.length) {
                black_list_html += blackMacList.map((item, index) => {
                    if (item) {
                        let params = `'${blackMacList.filter(i => item != i).join(';')}',` +
                            `'${blackMacList.filter(i => blackNameList[index] != i).join(';')}',` +
                            `'${AclMode}'`
                        return `
                    <div class="card-item" style="display: flex;width: 100%;margin: 10px 0;overflow: auto;">
                        <div style="margin-right: 10px;">
                            <p>
                                <span>${t('client_mgmt_hostname')}：</span><span onclick="copyText(event)">${blackNameList[index] ? blackNameList[index] : t('client_mgmt_unknown')}</span>
                                <svg onclick="editHostName('${blackNameList[index] || ''}','${item}')" class="svg-icon" style="margin-left:10px" fill="var(--dark-text-color)" stroke="currentColor" viewBox="0 0 1024 1024" version="1.1" xmlns="http://www.w3.org/2000/svg" width=".8rem" height=".8rem"><path d="M568.888889 28.444444v113.777778H142.222222v739.555556h739.555556V455.111111h113.777778v455.111111a85.333333 85.333333 0 0 1-85.333334 85.333334H113.777778A85.333333 85.333333 0 0 1 28.444444 910.222222V113.777778A85.333333 85.333333 0 0 1 113.777778 28.444444h455.111111z" p-id="5380"></path><path d="M881.777778 398.222222m11.377778 0l91.022222 0q11.377778 0 11.377778 11.377778l0 91.022222q0 11.377778-11.377778 11.377778l-91.022222 0q-11.377778 0-11.377778-11.377778l0-91.022222q0-11.377778 11.377778-11.377778Z" p-id="5381"></path><path d="M475.192889 656.327111l-102.286222-4.209778-5.973334-103.537777 346.851556-347.591112a11.377778 11.377778 0 0 1 16.099555-0.056888l92.16 91.591111a11.377778 11.377778 0 0 1 0 16.156444l-346.851555 347.591111zM876.202667 238.762667l-92.16-91.648a11.377778 11.377778 0 0 1 0-16.156445L879.104 36.408889a11.377778 11.377778 0 0 1 16.042667 0l92.16 91.704889a11.377778 11.377778 0 0 1 0 16.099555l-95.004445 94.549334a11.377778 11.377778 0 0 1-16.099555 0z" p-id="5382"></path><path d="M512 28.444444m11.377778 0l91.022222 0q11.377778 0 11.377778 11.377778l0 91.022222q0 11.377778-11.377778 11.377778l-91.022222 0q-11.377778 0-11.377778-11.377778l0-91.022222q0-11.377778 11.377778-11.377778Z" p-id="5383"></path></svg>
                            </p>
                            <p><span>${t('client_mgmt_mac')}：</span><span onclick="copyText(event)">${item}</span></p>
                        </div>
                        <div style="flex:1;text-align: right;">
                            <button class="btn" style="padding: 20px 4px;" onclick="setOrRemoveDeviceFromBlackList(${params})">
                                ✅ ${t('client_mgmt_unblock')}
                            </button>
                        </div>
                    </div>`
                    }
                }).join('')
            }

            if (conn_client_html == '') conn_client_html = `<p>${t('client_mgmt_no_device')}</p>`
            if (black_list_html == '') black_list_html = `<p>${t('client_mgmt_no_device')}</p>`

            CONN_CLIENT_LIST && (CONN_CLIENT_LIST.innerHTML = conn_client_html)
            BLACK_CLIENT_LIST && (BLACK_CLIENT_LIST.innerHTML = black_list_html)
        } catch (e) {
            console.error(e)
            createToast(t('client_mgmt_fetch_error'), 'red')
        }
    }
    window.initClientManagementModal = initClientManagementModal

    const editHostName = async (name, mac) => {
        const { el, close } = createFixedToast('kano_edit_hostname', `
                <div style="pointer-events:all;width:80vw;max-width:300px;">
                <div class="title" style="margin:0" data-i18n="please_input_hostname">${t('please_input_hostname')}</div>
                <input class="user_select_none" type="text" style="border: none;padding:6px;width:100%;margin-top:10px" disabled value="MAC: ${mac}"></input>
                <input type="text" id="KANO_CONN_HOSTNAME" style="padding:6px;width:100%;margin:10px 0" data-i18n-placeholder="hostname" placeholder="${t("hostname")}" value="${name}"></input>
                <div style="display:flex;gap:10px">
                    <button id="close_kano_edit_hostname_toast_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="confirm_btn">${t("confirm_btn")}</button>
                    <button id="close_kano_edit_hostname_toast_btn1" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="cancel_btn">${t("cancel_btn")}</button>
                </div>
                </div>
                `, 'red')
        const btn = el.querySelector('#close_kano_edit_hostname_toast_btn')
        const btn2 = el.querySelector('#close_kano_edit_hostname_toast_btn1')
        const hostname = el.querySelector("#KANO_CONN_HOSTNAME")

        if (!btn && !btn2 && !hostname) {
            close()
            return
        }
        btn2.onclick = () => {
            close()
        }
        btn.onclick = async () => {
            if (hostname.value.trim() == '') {
                createToast(t('toast_hostname_cannot_be_empty'), 'red')
                return
            }
            try {
                const res = await seConntHostName(mac, hostname.value.trim())
                if (res.result == 'success') {
                    createToast(t("toast_save_success"), 'pink')
                    initClientManagementModal()
                } else {
                    throw new Error(t("toast_save_failed"))
                }
            } catch (e) {
                createToast(t("toast_save_failed"), 'red')
            }
            close()
        }
    }

    let setOrRemoveDeviceFromBlackList = async (BlackMacList, BlackNameList, AclMode) => {
        try {
            const cookie = await login()
            if (!cookie) {
                createToast(t('toast_login_failed_check_network'), 'red')
                closeModal('#ClientManagementModal')
                setTimeout(() => {
                    out()
                }, 310);
                return null
            }
            const res = await postData(cookie, {
                goformId: "setDeviceAccessControlList",
                AclMode: AclMode.trim(),
                WhiteMacList: "",
                BlackMacList: BlackMacList.trim(),
                WhiteNameList: "",
                BlackNameList: BlackNameList.trim()
            })
            const { result } = await res.json()
            if (result && result == 'success') {
                createToast(t('toast_oprate_success'), 'green')
            } else {
                createToast(t('toast_oprate_failed'), 'red')
            }
            await initClientManagementModal()
        }
        catch (e) {
            console.error(e);
            createToast(t('toast_request_data_failed'), 'red')
        }
    }

    let closeClientManager = () => {
        closeModal('#ClientManagementModal')
    }

    // 开关蜂窝数据。U60Pro WebUI 按实际 WAN 连接状态回显；get_wwaniface.enable
    // 只用于下发操作，设备可能在已连接时仍返回 enable=0。
    const parseCellularSwitch = (value) => {
        if (value === undefined || value === null) return null
        const normalized = String(value).trim().toLowerCase()
        if (['1', 'on', 'true', 'enabled'].includes(normalized)) return true
        if (['0', 'off', 'false', 'disabled'].includes(normalized)) return false
        return null
    }
    const inferCellularSwitchFromPpp = (ppp) => {
        const normalized = String(ppp || '').trim().toLowerCase()
        if (!normalized) return null
        return !normalized.includes('disconnect') &&
            !['idle', 'init', 'failed', 'failure'].includes(normalized)
    }
    const readCellularState = async () => {
        const response = await getData(new URLSearchParams({
            cmd: 'cellular_data_switch,cellular_connect_status,ppp_status'
        }))
        const explicit = parseCellularSwitch(response && response.cellular_data_switch)
        return {
            on: explicit === null ? inferCellularSwitchFromPpp(response && response.ppp_status) : explicit,
            explicit: explicit !== null,
            ppp: response && response.ppp_status,
        }
    }
    const waitForCellularState = async (expectedOn, timeout = 8000) => {
        const deadline = Date.now() + timeout
        let latest = null
        await new Promise(resolve => setTimeout(resolve, 350))
        while (Date.now() < deadline) {
            try {
                latest = await readCellularState()
                if (latest.on === expectedOn) return { confirmed: true, state: latest }
            } catch (e) {
                console.warn('读取数据开关状态失败', e)
            }
            await new Promise(resolve => setTimeout(resolve, 600))
        }
        return { confirmed: false, state: latest }
    }

    let cellularBusy = false
    let handlerCecullarStatus = async () => {
        const btn = document.querySelector('#CECULLAR')
        if (!btn) return null
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }

        const renderState = (state) => {
            const on = state && state.on === true
            cellularBusy = false
            btn.disabled = false
            btn.removeAttribute('aria-busy')
            btn.textContent = t('cellular')
            btn.style.backgroundColor = on ? 'var(--dark-btn-color-active)' : ''
            btn.setAttribute('aria-pressed', on ? 'true' : 'false')
            btn.dataset.cellularState = state && state.on !== null ? (on ? 'on' : 'off') : 'unknown'
        }
        const renderBusy = () => {
            cellularBusy = true
            btn.disabled = true
            btn.setAttribute('aria-busy', 'true')
            btn.textContent = t('changing')
        }

        let state = null
        try {
            state = await readCellularState()
        } catch (e) {
            console.warn('初始化数据开关状态失败', e)
        }
        renderState(state)

        btn.onclick = async () => {
            if (cellularBusy) return
            let current = state
            try {
                if (!(await initRequestData())) return null
                const cookie = await login()
                if (!cookie) {
                    createToast(t('toast_login_failed_check_network'), 'red')
                    out()
                    return null
                }

                // 点击时重新读取真正的用户开关，避免根据旧快照或临时断链选错方向。
                current = await readCellularState()
                const targetOn = current.on !== true
                renderBusy()
                const result = await (await postData(cookie, {
                    goformId: targetOn ? 'CONNECT_NETWORK' : 'DISCONNECT_NETWORK',
                })).json()
                if (result.result != 'success') {
                    createToast(t('toast_oprate_failed'), 'red')
                    renderState(current)
                    return
                }

                const verified = await waitForCellularState(targetOn)
                if (verified.confirmed) {
                    state = verified.state
                    renderState(state)
                    createToast(t('toast_oprate_success'), 'green')
                } else {
                    state = verified.state || current
                    renderState(state)
                    createToast(t('toast_oprate_failed'), 'red')
                }
            } catch (e) {
                console.warn('切换数据开关失败', e)
                renderState(current)
                createToast(t('toast_oprate_failed'), 'red')
            }
        }
    }
    handlerCecullarStatus()

    // title
    // 修复:
    //  1. SoC 代号 -> 商品友好名 (MU5250 -> U60Pro), 由 friendlyModelName 提供
    //  2. model / nickname / app_ver 任一字段缺失时,不再产生空 [] / () / v
    //  3. MAIN_TITLE 把设备型号也带上 (原本只显示 UFI-TOOLS v?)
    const loadTitle = async () => {
        let app_ver = ''
        let rawModel = ''
        let rawNick = ''
        try {
            const info = await (await fetch(`${KANO_baseURL}/version_info`, { headers: common_headers })).json() || {}
            app_ver  = info.app_ver  || ''
            rawModel = info.model    || ''
            rawNick  = info.nickname || ''
        } catch {/*没有，不处理*/ }

        const model    = friendlyModelName(rawModel)
        const nickname = friendlyModelName(rawNick)
        const verText  = app_ver ? `v${app_ver}` : ''

        // 主标题展示串: 两者都有且不同 -> "U60Pro (商务版)"; 否则只显示其中一个; 都没就空串
        const modelText = (model && nickname && model !== nickname)
            ? `${model} (${nickname})`
            : (model || nickname || '')

        // 设备区(MODEL): 空时回退 '-' 避免出现 "MU5250 ()"
        if (typeof MODEL !== 'undefined' && MODEL) {
            MODEL.innerHTML = modelText || '-'
        }

        // 标签页(TITLE): 优先用 nickname,缺失再用 model;两者都空就不出方括号,避免 "[]UFI-TOOLS"
        const tabPick = nickname || model
        const titleEl = document.querySelector('#TITLE')
        if (titleEl) {
            if (tabPick) {
                titleEl.innerHTML = verText ? `[${tabPick}]UFI-TOOLS ${verText}` : `[${tabPick}]UFI-TOOLS`
            } else {
                titleEl.innerHTML = verText ? `UFI-TOOLS ${verText}` : `UFI-TOOLS`
            }
        }

        // 顶部标题(MAIN_TITLE): 只展示版本号,型号交给独立的 MODEL 控件展示,避免重复。
        const mainTitleEl = document.querySelector('#MAIN_TITLE')
        if (mainTitleEl) {
            mainTitleEl.innerHTML = verText
                ? `UFI-TOOLS <span style="font-size:.8rem">${verText}</span>`
                : `UFI-TOOLS`
        }
    }
    loadTitle()

    //设置背景图片
    const initBGBtn = async () => {
        const btn = document.querySelector('#BG_SETTING')
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        btn.style.backgroundColor = ''
        btn.onclick = () => {
            showModal('#bgSettingModal')
            initBG()
        }
    }
    initBGBtn()

    //设置主题背景
    let handleSubmitBg = async (showSuccessToast = true) => {
        const imgUrl = document.querySelector('#BG_INPUT')?.value
        const bg_checked = document.querySelector('#isCheckedBG')?.checked
        const BG = document.querySelector('#BG')
        const BG_OVERLAY = document.querySelector('#BG_OVERLAY')
        const isCloudSync = document.querySelector("#isCloudSync")

        localStorage.setItem("isCloudSync", isCloudSync.checked)

        if (!BG || bg_checked == undefined || !BG_OVERLAY) return
        if (!bg_checked) {
            BG.style.backgroundImage = 'unset'
            localStorage.removeItem('backgroundUrl')
        } else {
            imgUrl.trim() && (BG.style.backgroundImage = `url(${imgUrl})`)
            imgUrl.trim() && localStorage.setItem('backgroundUrl', imgUrl)
        }
        //发请求同步数据
        if (isCloudSync.checked) {
            try {
                const { result, error } = await (await fetch(`${KANO_baseURL}/set_theme`, {
                    method: 'POST',
                    headers: common_headers,
                    body: JSON.stringify({
                        "backgroundEnabled": bg_checked,
                        "backgroundUrl": localStorage.getItem("backgroundUrl") || '',
                        "textColor": localStorage.getItem("textColor"),
                        "textColorPer": localStorage.getItem("textColorPer"),
                        "themeColor": localStorage.getItem("themeColor"),
                        "colorPer": localStorage.getItem("colorPer"),
                        "saturationPer": localStorage.getItem("saturationPer"),
                        "brightPer": localStorage.getItem("brightPer"),
                        "opacityPer": localStorage.getItem("opacityPer"),
                        "blurSwitch": localStorage.getItem("blurSwitch"),
                        "overlaySwitch": localStorage.getItem("overlaySwitch")
                    })
                })).json()

                if (result == "success") {
                    showSuccessToast && createToast(t('toast_save_success_sync'), 'green')
                    document.querySelector('#fileUploader').value = ''
                    closeModal('#bgSettingModal')
                }
                else throw error || ''
            }
            catch (e) {
                createToast(t('toast_sync_failed'), 'red')
            }
        } else {
            document.querySelector('#fileUploader').value = ''
            closeModal('#bgSettingModal')
            createToast(t('toast_save_success_local'), 'green')
        }
    }

    //手动同步主题
    const syncTheme = () => {
        initTheme(true); initBG()
        createToast(t('toast_sync_success'), 'green')
    }

    //初始化背景图片
    const initBG = async () => {
        const BG = document.querySelector('#BG')
        const imgUrl = localStorage.getItem('backgroundUrl')
        const isCheckedBG = document.querySelector('#isCheckedBG')
        const BG_INPUT = document.querySelector('#BG_INPUT')

        if (!BG || !isCheckedBG || !BG_INPUT) return
        isCheckedBG.checked = imgUrl ? true : false
        if (imgUrl?.length < 9999) {
            BG_INPUT.value = imgUrl
        }
        if (!imgUrl) {
            const BG_OVERLAY = document.querySelector('#BG_OVERLAY')
            // BG_OVERLAY && (BG_OVERLAY.style.background = 'transparent')
            return
        }

        BG.style.backgroundImage = `url(${imgUrl})`
    }
    initBG()

    //重置主题
    let resetThemeBtnTimer = 1
    let isConfirmResetTheme = false
    const resetTheme = async (e) => {
        e.target.innerHTML = t('reset_theme_confirm')
        resetThemeBtnTimer && clearTimeout(resetThemeBtnTimer)
        resetThemeBtnTimer = setTimeout(() => {
            isConfirmResetTheme = false
            e.target.disabled = false
            e.target.innerHTML = t('reset_theme_btn')
        }, 2000)
        if (!isConfirmResetTheme) {
            isConfirmResetTheme = true
            return
        }
        const isSync = localStorage.getItem("isCloudSync", isCloudSync.checked)
        if (isSync == true || isSync == "true") {
            try {
                const { result, error } = await (await fetch(`${KANO_baseURL}/set_theme`, {
                    method: 'POST',
                    headers: common_headers,
                    body: JSON.stringify({})
                })).json()

                if (result == "success") {
                    localStorage.removeItem('themeColor')
                    localStorage.removeItem('textColorPer')
                    localStorage.removeItem('textColor')
                    localStorage.removeItem('saturationPer')
                    localStorage.removeItem('opacityPer')
                    localStorage.removeItem('colorPer')
                    localStorage.removeItem('brightPer')

                    createToast(t('toast_reset_success'), 'green')
                    document.querySelector('#fileUploader').value = ''
                    setTimeout(() => {
                        initBG().then(() => {
                            handleSubmitBg(false)
                        })
                    }, 100);
                }
                else throw error || ''
            }
            catch (e) {
                createToast(t('toast_reset_failed'), 'red')
            }
        } else {
            createToast(t('toast_must_enable_sync_to_reset'), 'red')
        }
        initTheme && initTheme()
        e.target.innerHTML = t('reset_theme_btn')
        e.target.disabled = false // 勿永久禁用, 否则按钮卡死无法再点
        isConfirmResetTheme = false
    }

    //定时重启模态框
    let initScheduleRebootStatus = async () => {
        const btn = document.querySelector('#SCHEDULE_REBOOT')
        const SCHEDULE_TIME = document.querySelector('#SCHEDULE_TIME')
        const SCHEDULE_ENABLED = document.querySelector('#SCHEDULE_ENABLED')
        if (!btn) return
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }

        const { restart_schedule_switch, restart_time } = await getData(new URLSearchParams({
            cmd: 'restart_schedule_switch,restart_time'
        }))

        SCHEDULE_ENABLED.checked = restart_schedule_switch == '1'
        SCHEDULE_TIME.value = restart_time || '00:00'
        btn.style.backgroundColor = restart_schedule_switch == '1' ? 'var(--dark-btn-color-active)' : ''

        btn.onclick = async () => {
            if (!(await initRequestData())) {
                btn.onclick = () => createToast(t('toast_please_login'), 'red')
                btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
                return null
            }
            showModal('#scheduleRebootModal')
        }
    }
    initScheduleRebootStatus()

    let handleScheduleRebootFormSubmit = async (e) => {
        e.preventDefault()
        const data = {
            restart_schedule_switch: "0",
            restart_time: '00:00'
        }
        const form = e.target; // 获取表单
        const formData = new FormData(form);
        let regx = /^(0?[0-9]|1[0-9]|2[0-3]):(0?[0-9]|[1-5][0-9])$/
        for ([key, value] of formData.entries()) {
            switch (key) {
                case 'restart_time':
                    if (!regx.exec(value.trim()) || !value.trim()) return createToast(t('toast_please_input_correct_reboot_time'), 'red')
                    data.restart_time = value.trim()
                    break;
                case 'restart_schedule_switch':
                    data.restart_schedule_switch = value == 'on' ? '1' : '0'
            }
        }
        try {
            const cookie = await login()
            try {
                const res = await (await postData(cookie, {
                    goformId: 'RESTART_SCHEDULE_SETTING',
                    restart_time: data.restart_time,
                    restart_schedule_switch: data.restart_schedule_switch
                })).json()
                if (res?.result == 'success') {
                    createToast(t('toast_set_success'), 'green')
                    initScheduleRebootStatus()
                    closeModal('#scheduleRebootModal')
                } else {
                    throw t('toast_set_failed')
                }
            } catch {
                createToast(t('toast_set_failed'), 'red')
            }
        } catch {
            createToast(t('toast_login_failed_check_network_and_pwd'), 'red')
        }
    }

    // U30AIR用关机指令
    let shutDownBtnCount = 1
    let shutDownBtnTimer = null
    let initShutdownBtn = async () => {
        const btn = document.querySelector('#SHUTDOWN')
        if (!btn) return
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }

        const { battery_value, battery_vol_percent } = await getData(new URLSearchParams({
            cmd: 'battery_value,battery_vol_percent'
        }))

        if (battery_value && battery_vol_percent && (battery_value != '' && battery_vol_percent != '')) {
            // 显示按钮
            btn.style.display = ''

        } else {
            //没电池的不显示此按钮
            btn.style.display = 'none'
        }
        btn.style.backgroundColor = 'var(--dark-btn-color)'
        btn.onclick = async () => {
            if (!(await initRequestData())) {
                btn.onclick = () => createToast(t('toast_please_login'), 'red')
                btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
                return null
            }
            const resetShutdownBtn = () => {
                shutDownBtnCount = 0
                btn.innerHTML = t('shutdown')
            }
            shutDownBtnCount++
            btn.innerHTML = t('confirm_shutdown')
            shutDownBtnTimer && clearTimeout(shutDownBtnTimer)
            shutDownBtnTimer = setTimeout(resetShutdownBtn, 3000)
            if (shutDownBtnCount < 3) {
                return
            }
            shutDownBtnTimer && clearTimeout(shutDownBtnTimer)
            btn.innerHTML = t("shutting_down")
            try {
                const cookie = await login()
                try {
                    const res = await (await postData(cookie, {
                        goformId: 'SHUTDOWN_DEVICE'
                    })).json()
                    if (res?.result == 'success') {
                        createToast(t('toast_shutdown_success'), 'green')
                        // 成功后可保持文案; 若设备未真正关机, 5s 后复位避免卡死
                        setTimeout(resetShutdownBtn, 5000)
                    } else {
                        createToast(t('toast_shutdown_failed'), 'red')
                        resetShutdownBtn()
                    }
                } catch {
                    createToast(t('toast_shutdown_failed'), 'red')
                    resetShutdownBtn()
                }
            } catch {
                createToast(t('toast_login_failed_check_network_and_pwd'), 'red')
                resetShutdownBtn()
            }
        }
    }
    initShutdownBtn()

    let changeResServer = async (e) => {
        e.preventDefault()
        const RES_SERVER_INPUT = document.querySelector('#RES_SERVER_INPUT')
        if (!RES_SERVER_INPUT) return
        const url = RES_SERVER_INPUT.value.trim()
        if (!url || url.length == 0) return createToast("Please input res server!", 'red')
        const res = await (await fetchWithTimeout(`${KANO_baseURL}/set_res_server`, {
            method: 'POST',
            headers: common_headers,
            body: JSON.stringify({ res_server: url })
        }, 5000)).json()
        if (res.result != "success") {
            return createToast(t('toast_save_failed'), 'red')
        }
        createToast(t('toast_save_success'), 'green')
        closeModal('#resServerModal')
    }

    let initResServer = async () => {
        const RES_SERVER_INPUT = document.querySelector('#RES_SERVER_INPUT')
        if (!RES_SERVER_INPUT) return
        try {
            const { res_server } = await (await fetchWithTimeout(`${KANO_baseURL}/get_res_server`, {
                method: 'GET',
                headers: common_headers
            })).json()
            RES_SERVER_INPUT.value = res_server || ''
        } catch {
            // no handle
        }
    }

    //执行时禁用按钮
    const disableButtonWhenExecuteFunc = async (e, func) => {
        const target = e.currentTarget
        target.setAttribute("disabled", "true");
        target.style.opacity = '.5'
        try {
            if (func) {
                await func()
            }
        } finally {
            target.removeAttribute("disabled");
            target.style.opacity = ''
        }
    }

    //更改密码
    initChangePassData = async () => {
        const el = document.querySelector("#CHANGEPWD")
        if (!(await initRequestData()) || !el) {
            el.onclick = () => createToast(t('toast_please_login'), 'red')
            el.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        el.style.backgroundColor = ''
        el.onclick = async () => {
            showModal('#changePassModal')
        }
    }
    initChangePassData()

    const handleChangePassword = async (e) => {
        e.preventDefault()
        const form = e.target
        const formData = new FormData(form);
        const oldPassword = formData.get('oldPassword')
        const newPassword = formData.get('newPassword')
        const confirmPassword = formData.get('confirmPassword')
        if (!oldPassword || oldPassword.trim() == '') return createToast(t('toast_please_input_old_pwd'), 'red')
        if (!newPassword || newPassword.trim() == '') return createToast(t('toast_please_input_new_pwd'), 'red')
        if (!confirmPassword || confirmPassword.trim() == '') return createToast(t('toast_please_input_new_conform_pwd'), 'red')
        if (newPassword != confirmPassword) return createToast(t('toast_pwd_not_eqal'), 'red')

        try {
            const cookie = await login()
            try {
                const res = await (await postData(cookie, {
                    goformId: 'CHANGE_PASSWORD',
                    oldPassword: SHA256(oldPassword),
                    newPassword: SHA256(newPassword)
                })).json()
                if (res?.result == 'success') {
                    createToast(t('toast_change_success'), 'green')
                    form.reset()
                    //更新后端ADMIN_PWD字段
                    const update_res = await updateAdminPsw(newPassword.trim())
                    if (!update_res || update_res.result != 'success') {
                        console.error('Update admin password failed:', update_res ? update_res.message : 'No response');
                    }
                    KANO_PASSWORD = newPassword.trim()
                    localStorage.setItem('kano_sms_pwd', newPassword.trim())
                    closeModal('#changePassModal')
                } else {
                    throw t('toast_change_failed')
                }
            } catch {
                createToast(t('toast_change_failed'), 'red')
            }
        } catch {
            createToast(t('toast_login_failed_check_network_and_pwd'), 'red')
            closeModal('#changePassModal')
        }
    }

    const onCloseChangePassForm = () => {
        const form = document.querySelector("#changePassForm")
        form && form.reset()
        closeModal("#changePassModal")
    }


    //更改口令
    initChangeTokenData = async () => {
        const el = document.querySelector("#CHANGETOKEN")
        if (!el) return null
        if (!isNeedToken) {
            el.style.display = 'none'
            return null
        }
        el.style.display = ''
        if (!(await initRequestData())) {
            el.onclick = () => createToast(t('toast_please_login'), 'red')
            el.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        el.style.backgroundColor = ''
        el.onclick = async () => {
            showModal('#changeTokenModal')
        }
    }
    initChangeTokenData()

    //更改口令
    const handleChangeToken = async (e) => {
        e.preventDefault()
        const form = e.target
        const formData = new FormData(form);
        const newToken = formData.get('newToken')
        const confirmToken = formData.get('confirmToken')
        // 出厂默认口令 admin：允许恢复，不做 8 位/字母数字校验（与后端 validateNewToken 一致）
        const isDefaultToken = (s) => String(s || '').trim().toLowerCase() === 'admin'
        const exp = /^(?=.*[a-zA-Z])(?=.*\d).{8,128}$/
        if (!newToken || newToken.trim() == '') return createToast(t('toast_please_input_new_token'), 'red')
        if (!confirmToken || confirmToken.trim() == '') return createToast(t('toast_please_input_new_conform_token'), 'red')
        if (newToken != confirmToken) return createToast(t('toast_token_not_eqal'), 'red')
        const tokenVal = newToken.trim()
        if (!isDefaultToken(tokenVal)) {
            if (tokenVal.length < 8) return createToast(t('toast_token_too_short'), 'red')
            if (!exp.test(tokenVal)) return createToast(t('toast_token_invalid'), 'red')
        }
        let submitting = false
        // 二次确认弹窗：仅当用户在此弹窗点击"确认"后，才真正调用 /set_token 更改口令。
        // 取消/关闭则不做任何更改，原表单仍保留以便修改。
        const md = createModal({
            name: "kano_token_confirm",
            noBlur: true,
            isMask: true,
            title: t('remind_your_token'),
            contentStyle: "font-size:12px",
            onClose: () => true, // 取消：放弃更改
            onConfirm: async () => {
                if (submitting) return false // 防重复点击
                submitting = true
                try {
                    const res = await (await fetchWithTimeout(`${KANO_baseURL}/set_token`, {
                        method: 'POST',
                        headers: common_headers,
                        body: JSON.stringify({
                            token: tokenVal
                        })
                    })).json()
                    if (res && res.result == 'success') {
                        createToast(t('toast_change_success'), 'green')
                        const new_token = SHA256(tokenVal).toLowerCase()
                        KANO_TOKEN = new_token
                        common_headers.authorization = KANO_TOKEN
                        localStorage.setItem('kano_sms_token', new_token)
                        form.reset()
                        closeModal('#changeTokenModal')
                        return true // 成功：关闭确认弹窗
                    }
                    submitting = false
                    createToast(t('toast_change_failed'), 'red')
                    return false // 失败：保留弹窗允许重试
                } catch {
                    submitting = false
                    createToast(t('toast_login_failed_check_network_and_pwd'), 'red')
                    return false
                }
            },
            content: `<div><p class="title" style="margin:6px 0">${t('remind_your_token_text')}</p><h1 onclick="copyText(event)" style="text-align:center">${tokenVal}</h1></div>`
        })
        showModal(md.id)
    }

    const onCloseChangeTokenForm = () => {
        const form = document.querySelector("#changeTokenForm")
        form && form.reset()
        closeModal("#changeTokenModal")
    }

    //sim卡切换
    let initSimCardType = async () => {
        let selectEl = document.querySelector('#SIM_CARD_TYPE')
        const { model } = await (await fetch(`${KANO_baseURL}/version_info`, { headers: common_headers })).json()
        const isV50 = (model || '').toLowerCase() == 'v50'
        if (isV50) {
            selectEl = document.querySelector('#SIM_CARD_TYPE_V50')
        } else {
            // 非 V50 机型走默认的 #SIM_CARD_TYPE(SIM1/SIM2),
            // 但仅 BD_CNMU5250 系列固件真正支持双卡冷切换,其他固件即便点了 SET_SIM_SLOT
            // 也是 no-op,显示出来反而误导用户。先从 UFI_DATA 拿,没有再去 goform 查一次。
            let cr_version = (typeof UFI_DATA !== 'undefined' && UFI_DATA.cr_version) || ''
            if (!cr_version) {
                const verRes = await getData(new URLSearchParams({ cmd: 'cr_version' }))
                cr_version = (verRes && verRes.cr_version || '').toString().trim()
            }
            if (!cr_version.startsWith('BD_CNMU5250')) {
                // 不显示也不可点,避免触发无效 SET_SIM_SLOT 请求
                selectEl.style.display = 'none'
                selectEl.disabled = true
                return
            }
        }
        selectEl.style.display = ''
        if (!(await initRequestData()) || !selectEl) {
            selectEl.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            selectEl.disabled = true
            return null
        }
        selectEl.style.backgroundColor = ''
        selectEl.disabled = false
        let res = await getData(new URLSearchParams({
            cmd: 'sim_slot'
        }))
        if (!res || res.sim_slot == null || res.sim_slot == undefined) {
            return
        }
        // 用 select.value 直接同步,比遍历 children + item.selected = true 更稳
        selectEl.value = String(res.sim_slot)
    }
    initSimCardType()

    //NFC切换
    let initNFCSwitch = async () => {
        const btn = document.querySelector('#NFC')
        if (!btn) return
        btn.onclick = () => openNFCModal()
        try {
            if (!(await initRequestData())) return
            const { is_support_nfc_functions } = await getData(new URLSearchParams({
                cmd: 'is_support_nfc_functions'
            }))
            if (!is_support_nfc_functions || Number(is_support_nfc_functions) == 0) {
                btn.style.display = 'none'
                return
            }
            btn.style.display = ''
            const res = await getData(new URLSearchParams({
                cmd: 'web_wifi_nfc_switch'
            }))
            const nfcOn = res.web_wifi_nfc_switch && res.web_wifi_nfc_switch.toString() == '1'
            btn.style.backgroundColor = nfcOn ? 'var(--dark-btn-color-active)' : ''
        } catch { }
    }

    window.openNFCModal = async () => {
        showModal('#NFCManagementModal')
        const switchEl = document.querySelector('#NFC_SWITCH')
        const apSelect = document.querySelector('#NFC_AP_SELECT')
        const apDropdown = document.querySelector('#NFC_WIFI_AP')
        try {
            if (!(await initRequestData())) return
            const res = await getData(new URLSearchParams({
                cmd: 'web_wifi_nfc_switch'
            }))
            const nfcOn = res.web_wifi_nfc_switch && res.web_wifi_nfc_switch.toString() == '1'
            const nfcFlag = res.web_wifi_nfc_flag ? res.web_wifi_nfc_flag.toString() : '2'
            if (switchEl) switchEl.classList.toggle('active', nfcOn)
            if (apSelect) apSelect.style.display = nfcOn ? '' : 'none'
            if (apDropdown) apDropdown.value = nfcFlag
        } catch { }
    }

    window.toggleNFC = async (e) => {
        const switchEl = document.querySelector('#NFC_SWITCH')
        const apSelect = document.querySelector('#NFC_AP_SELECT')
        const btn = document.querySelector('#NFC')
        if (!switchEl) return
        // 先乐观切换 active 类,失败时回退;与项目其它开关 (signalTableSwitch 等) 行为一致。
        switchEl.classList.toggle('active')
        const enabled = switchEl.classList.contains('active') ? '1' : '0'
        try {
            if (!(await initRequestData())) {
                createToast(t('toast_need_login'), 'red')
                switchEl.classList.toggle('active')
                return
            }
            const cookie = await login()
            if (!cookie) { createToast(t('toast_login_failed_check_network'), 'red'); switchEl.classList.toggle('active'); return }
            const apDropdown = document.querySelector('#NFC_WIFI_AP')
            const flag = apDropdown ? apDropdown.value : '2'
            let res = await (await postData(cookie, {
                goformId: 'WIFI_NFC_SET',
                web_wifi_nfc_switch: enabled,
                web_wifi_nfc_flag: flag
            })).json()
            if (res.result == 'success') {
                createToast(t('toast_oprate_success'), 'green')
                if (apSelect) apSelect.style.display = enabled == '1' ? '' : 'none'
                if (btn) btn.style.backgroundColor = enabled == '1' ? 'var(--dark-btn-color-active)' : ''
            } else {
                createToast(t('toast_oprate_failed'), 'red')
                switchEl.classList.toggle('active')
            }
        } catch {
            switchEl.classList.toggle('active')
        }
    }

    window.changeNFCAp = async (e) => {
        const switchEl = document.querySelector('#NFC_SWITCH')
        if (!switchEl || !switchEl.classList.contains('active')) return
        const value = e.target.value.trim()
        try {
            if (!(await initRequestData())) {
                createToast(t('toast_need_login'), 'red')
                return
            }
            const cookie = await login()
            if (!cookie) { createToast(t('toast_login_failed_check_network'), 'red'); return }
            let res = await (await postData(cookie, {
                goformId: 'WIFI_NFC_SET',
                web_wifi_nfc_switch: '1',
                web_wifi_nfc_flag: value
            })).json()
            if (res.result == 'success') {
                createToast(t('toast_oprate_success'), 'green')
            } else {
                createToast(t('toast_oprate_failed'), 'red')
            }
        } catch { }
    }
    initNFCSwitch()

    let changeSimCard = async (e) => {
        const selectEl = e.target
        const value = selectEl.value.trim()
        if (!(await initRequestData()) || !value) {
            return null
        }
        createToast(t('toast_changing'), '#BF723F')
        try {
            const cookie = await login()
            if (!cookie) {
                createToast(t('toast_login_failed_check_network'), 'red')
                out()
                return null
            }
            let res = await (await postData(cookie, {
                goformId: 'SET_SIM_SLOT',
                sim_slot: value
            })).json()
            if (res.result == 'success') {
                createToast(t('toast_oprate_success'), 'green')
                // 调制解调器切卡槽需要 1~3s,立刻 initSimCardType() 会拿到旧 sim_slot
                // 把 UI 强刷回原值(用户看到的"切了 SIM2 又显示 SIM1"就是这条路径)。
                // 维持用户的选择,3s 后再回读校准;校准时若设备仍报旧值,认账以设备为准。
                selectEl.value = value
                setTimeout(() => { initSimCardType() }, 3000)
            } else {
                createToast(t('toast_oprate_failed'), 'red')
                // 失败立刻同步真实状态
                await initSimCardType()
            }
        } catch (e) {
            // 异常时也回到真实状态,避免 UI 卡在用户的失败选择上
            try { await initSimCardType() } catch (_) { }
        }
    }


    // 控制测速请求的中断器
    let speedFlag = false;
    let speedController = null; // 可重置的变量

    async function startTest(e) {
        if (!(await initRequestData())) {
            createToast(t('toast_please_login'), 'red')
            return null
        }
        if (speedFlag) {
            speedController.abort();
            createToast(t('toast_speed_test_cancel'));
            return;
        }

        speedFlag = true;
        speedController = new AbortController();
        const speedSignal = speedController.signal;

        e.target.style.backgroundColor = 'var(--dark-btn-disabled-color)';
        e.target.innerHTML = t('speedtest_stop_btn');

        const serverUrl = `${KANO_baseURL}/speedtest`;

        const ckSize = document.querySelector('#speedTestModal #ckSize').value;
        const chunkSize = !isNaN(Number(ckSize)) ? Number(ckSize) : 1000;
        const resultDiv = document.getElementById('speedtestResult');

        const url = `${serverUrl}?ckSize=${chunkSize}&cors`;
        resultDiv.textContent = t('speedtest_running_btn');

        let totalBytes = 0;
        let startTime = performance.now();
        let lastUpdateTime = startTime;
        let lastBytes = 0;

        try {
            const res = await fetch(url, { signal: speedSignal, headers: { ...common_headers } });
            const reader = res.body.getReader();

            while (true) {
                const { done, value } = await reader.read();
                if (done) break;

                totalBytes += value.length;
                const now = performance.now();

                if (now - lastUpdateTime >= 80) {
                    const elapsed = (now - lastUpdateTime) / 1000;
                    const speed = ((totalBytes - lastBytes) * 8 / 1024 / 1024) / elapsed;

                    resultDiv.innerHTML = `
                ${t('speedtest_testing')}<br/>
                ${t('speedtest_total_download')}: ${(totalBytes / 1024 / 1024).toFixed(2)} MB<br/>
                ${t('speedtest_current_speed')}: ${speed.toFixed(2)} Mbps
            `;

                    lastUpdateTime = now;
                    lastBytes = totalBytes;
                }
            }

            const totalTime = (performance.now() - startTime) / 1000;
            const avgSpeed = ((totalBytes * 8) / 1024 / 1024) / totalTime;

            resultDiv.innerHTML += `
        <br/>✅ ${t('speedtest_done')}<br/>
        ${t('speedtest_total_time')}: ${totalTime.toFixed(2)} ${t('unit_seconds')}<br/>
        ${t('speedtest_avg_speed')}: ${avgSpeed.toFixed(2)} Mbps
    `;
        } catch (err) {
            if (err.name === 'AbortError') {
                resultDiv.innerHTML += `<br/>⚠️ ${t('speedtest_aborted')}`;
            } else {
                resultDiv.innerHTML = `❌ ${t('speedtest_failed')}: ${err.message}`;
            }
        } finally {
            speedFlag = false;
            e.target.innerHTML = t('speedtest_start_btn');
            e.target.style.backgroundColor = '';
        }
    }

    //无限测速
    let loopSpeedTestTimer = null;
    let isLanLoopRunning = false;

    function stopLanLoop() {
        if (loopSpeedTestTimer) {
            loopSpeedTestTimer();
            loopSpeedTestTimer = null;
        }
        isLanLoopRunning = false;
        const loopBtn = document.querySelector('#speedTestModal #loopMode');
        if (loopBtn) loopBtn.innerHTML = t('loop_mode_start');
    }

    const handleLoopMode = async (e) => {
        if (!(await initRequestData())) {
            createToast(t('please_login'), 'red');
            return null;
        }

        // 限定到内网测速弹窗,避免与流量测速弹窗 id 冲突。
        const speedTestButton = document.querySelector('#speedTestModal #startSpeedBtn');

        if (!isLanLoopRunning) {
            isLanLoopRunning = true;
            e.target.innerHTML = t('loop_mode_stop');
            loopSpeedTestTimer && loopSpeedTestTimer();
            // 用 i18n key 判定按钮状态,避免不同语言下文案差异导致永远不再启动。
            // 500ms 轮询足以在上一轮结束后立即触发下一轮。
            loopSpeedTestTimer = requestInterval(() => {
                if (!isLanLoopRunning) return;
                if (speedTestButton && speedTestButton.innerHTML === t('speedtest_start_btn')) {
                    speedTestButton.click();
                }
            }, 500);
        } else {
            isLanLoopRunning = false;
            loopSpeedTestTimer && loopSpeedTestTimer();
            loopSpeedTestTimer = null;
            // 正在跑的本轮立即中止,而不是等它跑完。
            if (speedFlag && speedController) {
                speedController.abort();
            }
            e.target.innerHTML = t('loop_mode_start');
        }
    };

    // 用户离开弹窗时一并中止后台下载与循环,避免后台一直跑导致流量耗费/电池消耗。
    window.closeSpeedTest = (selector) => {
        stopLanLoop();
        if (speedFlag && speedController) {
            speedController.abort();
        }
        speedFlag = false;
        const startBtn = document.querySelector('#speedTestModal #startSpeedBtn');
        if (startBtn) {
            startBtn.innerHTML = t('speedtest_start_btn');
            startBtn.style.backgroundColor = '';
        }
        closeModal(selector);
    };

    //文件上传
    const handleFileUpload = async (event) => {
        const file = event.target.files[0];
        const MAX_SIZE = 10
        if (file) {
            // 检查文件大小
            if (file.size > MAX_SIZE * 1024 * 1024) {
                // MAX_SIZE MB
                createToast(`${t('toast_file_size_over_limit')}${MAX_SIZE}MB！`, 'red')
            } else {

                //上传图片
                try {
                    const formData = new FormData();
                    formData.append("file", file);
                    const res = await (await fetch(`${KANO_baseURL}/upload_img`, {
                        method: "POST",
                        headers: common_headers,
                        body: formData,
                    })).json()

                    if (res.url) {
                        const BG_INPUT = document.querySelector('#BG_INPUT')
                        const BG = document.querySelector("#BG")
                        const url = `${KANO_baseURL}${res.url}`
                        BG_INPUT.value = url
                        localStorage.setItem('backgroundUrl', url)
                        document.querySelector('#isCheckedBG').checked = true
                        BG.style.backgroundImage = `url(${url})`
                        createToast(t('toast_upload_success'), 'green')
                    }
                    else throw res.error || ''
                }
                catch (e) {
                    console.log(e);
                    createToast(t('toast_upload_failed'), 'red')
                } finally {
                    document.querySelector('#fileUploader').value = ''
                }
            }
        }
    }

    //打赏模态框设置
    const payModalState = localStorage.getItem('hidePayAndGroupModal') || false
    !payModalState && window.addEventListener('load', () => {
        setTimeout(() => {
            showModal('#payModal')
        }, 300);
    })

    const onClosePayModal = () => {
        closeModal('#payModal')
        localStorage.setItem('hidePayAndGroupModal', 'true')
    }

    const handleClosePayModal = (e) => {
        if (e.target.id != 'payModal') return
        onClosePayModal()
    }

    //展开收起
    // 配置观察器_菜单
    (() => {
        const collapseMenuEl = document.querySelector(".collapse_menu")
        if (!collapseMenuEl) return
        createCollapseObserver(collapseMenuEl)
        collapseMenuEl.dataset.name = localStorage.getItem('collapse_menu') || 'open'
        const collapseBtn = document.querySelector('#collapseBtn_menu')
        const switchComponent = createSwitch({
            value: collapseMenuEl.dataset.name == 'open',
            className: 'collapse_menu',
            onChange: (newVal) => {
                if (collapseMenuEl && collapseMenuEl.dataset) {
                    collapseMenuEl.dataset.name = newVal ? 'open' : 'close'
                    localStorage.setItem('collapse_menu', collapseMenuEl.dataset.name)
                }
            }
        });
        collapseBtn && collapseBtn.appendChild(switchComponent);
    })();

    //展开收起
    // 配置观察器_基本状态
    collapseGen("#collapse_status_btn", "#collapse_status", "collapse_status")

    //展开收起
    // 配置观察器_TTYD。iframe 只在用户展开面板时创建，收起时立即释放终端连接。
    const ttydLazyLifecycleMigration = 'ttyd_lazy_frame_lifecycle_v1'
    if (!localStorage.getItem(ttydLazyLifecycleMigration)) {
        if (localStorage.getItem('collapse_ttyd') === 'open') {
            localStorage.setItem('collapse_ttyd', 'close')
        }
        localStorage.setItem(ttydLazyLifecycleMigration, '1')
    }
    collapseGen("#collapse_ttyd_btn", "#collapse_ttyd", "collapse_ttyd", (state) => {
        const sync = window.syncTTYDFrameLifecycle
        if (typeof sync === 'function') sync(state)
    })

    //展开收起
    // 配置观察器_锁频
    collapseGen("#collapse_lkband_btn", "#collapse_lkband", "collapse_lkband")

    // 配置观察器_锁基站
    collapseGen("#collapse_lkcell_btn", "#collapse_lkcell", "collapse_lkcell"/* , (isOpen) => {
        if (isOpen == 'open') {
            toggleLkcellOpen(true)
        } else {
            toggleLkcellOpen(false)
        }
    } */)

    // 自动刷新已屏蔽，保留代码便于后期恢复
    // const collapse_lkcell_stor = localStorage.getItem('collapse_lkcell') || 'open'
    // collapse_lkcell_stor == 'open' ? toggleLkcellOpen(true) : toggleLkcellOpen(false)

    //软件更新
    const queryUpdate = async () => {
        if (!(await initRequestData())) {
            return null
        }
        try {
            const res = await fetch(`${KANO_baseURL}/check_update`, {
                method: 'get',
                headers: common_headers
            })
            const { result, has_update, updates, changelog, name, download_url } = await res.json()
            if (result !== 'success' || !has_update || !updates || updates.length <= 0) return null
            // 使用新的 API 返回的字段
            const latest = updates[0]
            return {
                name: name || latest.name || `ufi-tools-v${latest.version}.bin`,
                download_url: download_url || latest.download_url,
                changelog: changelog || latest.description || '',
                version: latest.version,
                force_update: latest.force_update,
                size: latest.size || 0
            }
        } catch {
            return null
        }
    }

    //安装更新
    const requestInstallUpdate = async () => {
        // const changelogTextContent = document.querySelector('#ChangelogTextContent')
        // changelogTextContent.innerHTML = ''
        const OTATextContent = document.querySelector('#OTATextContent')
        try {
            OTATextContent.innerHTML = `<div>📦 ${t('install_ing')}</div>`
            const _res = await fetch(`${KANO_baseURL}/install_update`, {
                method: 'POST',
                headers: {
                    ...common_headers,
                }
            })
            const res = await _res.json()
            if (res && res.error) throw new Error(t('install_failed') + ': ' + res.error)
            const res_text = res.result == 'success' ? '✅ ' + t('install_success_refresh') : '❌ ' + t('install_fail_reboot')
            OTATextContent.innerHTML = `<div>${res_text}</div><div>${res.result != 'success' ? res.result : ''}</div>`
        } catch (e) {
            createToast(t('install_done'), 'green')
            let res_text = '✅ ' + t('install_success_refresh')
            console.log(e.message);
            if (e.message.includes(t('install_failed'))) {
                res_text = `❌ ${t('install_failed')}，${t('reason')}${e.message.replace(t('install_failed'), '')}，${t('error_please_reboot_devices')}`
            }
            OTATextContent.innerHTML = `<div>${res_text}</div></div>`
        } finally {
            initUpdateSoftware()
        }
    }

    //立即更新
    let updateSoftwareInterval = null
    const handleUpdateSoftware = async (url) => {
        updateSoftwareInterval && updateSoftwareInterval()
        if (!url || url.trim() == "") return
        
        // url 已经是完整的下载 URL（服务器域名 + 签名路径）
        const fullUrl = url
        
        const doUpdateEl = document.querySelector('#doUpdate')
        const closeUpdateBtnEl = document.querySelector('#closeUpdateBtn')
        const updateSoftwareModal = document.querySelector('#updateSoftwareModal')

        doUpdateEl.innerHTML = t('one_click_update')

        // U60Pro 默认 root 运行,跳过"高级功能"检测,直接进入极速安装流程
        doUpdateEl.innerHTML = t('fast_installing')

        // 更新时禁用按钮
        doUpdateEl && (doUpdateEl.onclick = null)
        doUpdateEl && (doUpdateEl.style.backgroundColor = 'var(--dark-btn-disabled-color)')
        closeUpdateBtnEl && (closeUpdateBtnEl.onclick = null)
        closeUpdateBtnEl && (closeUpdateBtnEl.style.backgroundColor = 'var(--dark-btn-disabled-color)')
        updateSoftwareModal && (updateSoftwareModal.onclick = null)
        try {
            // const changelogTextContent = document.querySelector('#ChangelogTextContent')
            // changelogTextContent.innerHTML = ''
            //开始请求下载更新
            await fetch(`${KANO_baseURL}/download_update`, {
                method: 'POST',
                headers: {
                    ...common_headers,
                    'Content-Type': 'application/json'
                },
                body: JSON.stringify(
                    {
                        url: fullUrl
                    }
                )
            })
        } catch {
            createToast(t('download_request_failed'), 'red')
            initUpdateSoftware()
            return
        }

        //开启定时器，查询更新进度
        const OTATextContent = document.querySelector('#OTATextContent')
        updateSoftwareInterval = requestInterval(async () => {
            try {
                const _res = await fetch(`${KANO_baseURL}/download_update_status`, {
                    method: 'get',
                    headers: common_headers
                })
                const res = await _res.json()
                if (res && res.error == 'error') throw t('download_failed')
                const status = res.status == "idle" ? `🕒 ${t("download_waiting")}` : res.status == "downloading" ? `🟢 ${t('download_ing')}` : res.status == "done" ? `✅ ${t('download_success')}` : `❌ ${t('download_failed')}`
                OTATextContent.innerHTML = `<div>🔄 ${t('donwload_ing_ota')}...<br/>${t('download_status')}：${status}<br/>📁 ${t('download_progress')}：${res?.percent}%<br/></div>`
                if (res.percent == 100) {
                    updateSoftwareInterval && updateSoftwareInterval()
                    createToast(t('toast_download_success_install'), 'green')
                    // 执行安装
                    requestInstallUpdate()
                }
            } catch (e) {
                OTATextContent.innerHTML = t('toast_download_failed_network')
                updateSoftwareInterval && updateSoftwareInterval()
                initUpdateSoftware()
            }
        }, 500)
    }

    //仅下载更新包到本地
    const handleDownloadSoftwareLink = async (fileLink) => {
        // fileLink 已经是完整的下载 URL（服务器域名 + 签名路径）
        const fullLink = fileLink
        
        createToast(t('toast_download_start'), 'green')
        const linkEl = document.createElement('a')
        linkEl.href = fullLink
        linkEl.target = '_blank'
        linkEl.style.display = 'none'
        document.body.appendChild(linkEl)
        setTimeout(() => {
            linkEl.click()
            setTimeout(() => {
                linkEl.remove()
            }, 100);
        }, 50);
    }

    //检测更新
    const checkUpdateAction = async (silent = false) => {
        const changelogTextContent = document.querySelector('#ChangelogTextContent')
        const OTATextContent = document.querySelector('#OTATextContent')
        OTATextContent.innerHTML = t('checking_update')
        !silent && (changelogTextContent.innerHTML = '')
        !silent && showModal('#updateSoftwareModal')

        try {
            const content = await queryUpdate()
            if (content) {
                const { app_ver, app_ver_code } = await (await fetch(`${KANO_baseURL}/version_info`, { headers: common_headers })).json();
                const { name, download_url, changelog, version, force_update } = content;

                // 捕获完整点分版本(含第4段及以上), 与后端 isNewerVersion/parseVersion 对齐。
                // 旧正则 /(\d+\.\d+\.\d+)/ 会把 "0.2.5.4" 截成 "0.2.5", 导致 4 段测试版永远显示"检测到更新"。
                const appVer = app_ver.match(/(\d+(?:\.\d+)+)/i)?.[1];
                let isLatest = false;

                if (version && appVer) {
                    // 语义化版本比较：按段比较数字
                    const parseVer = (v) => v.split('.').map(Number);
                    const vNew = parseVer(version.trim());
                    const vCur = parseVer(appVer.trim());
                    isLatest = true;
                    for (let i = 0; i < Math.max(vNew.length, vCur.length); i++) {
                        const a = vNew[i] || 0;
                        const b = vCur[i] || 0;
                        if (a > b) { isLatest = false; break; }
                        if (a < b) { isLatest = true; break; }
                    }
                }

                // 如果有强制更新标志
                if (force_update) {
                    isLatest = false;
                }

                if (!silent) {
                    const doUpdateEl = document.querySelector('#doUpdate')
                    const doDownloadAPKEl = document.querySelector('#downloadAPK')
                    if (doUpdateEl && doDownloadAPKEl) {
                        if (!isLatest) {
                            doUpdateEl.style.backgroundColor = 'var(--dark-btn-color)'
                            doDownloadAPKEl.style.backgroundColor = 'var(--dark-btn-color)'
                            doUpdateEl.onclick = () => handleUpdateSoftware(download_url)
                            doDownloadAPKEl.onclick = () => handleDownloadSoftwareLink(download_url)
                        } else {
                            doUpdateEl.onclick = null
                            doDownloadAPKEl.onclick = null
                            doUpdateEl.style.backgroundColor = 'var(--dark-btn-disabled-color)'
                            doDownloadAPKEl.style.backgroundColor = 'var(--dark-btn-disabled-color)'
                        }
                        //有强制更新字段，允许更新
                        if (window.UFI_FORCE_ENABLE_UPDATE) {
                            window.UFI_FORCE_ENABLE_UPDATE = false
                            doUpdateEl.style.backgroundColor = 'var(--dark-btn-color)'
                            doDownloadAPKEl.style.backgroundColor = 'var(--dark-btn-color)'
                            doUpdateEl.onclick = () => handleUpdateSoftware(download_url)
                            doDownloadAPKEl.onclick = () => handleDownloadSoftwareLink(download_url)
                        }
                    }
                    // 获取 changeLog: 渲染 HTML(用 parseDOM 去 <script>, 再去内联事件/javascript: 防 XSS),
                    // pre-wrap 保留纯文本换行; 支持 [data-kano-action] 按钮(update-all / reconcile)直接触发操作。
                    changelogTextContent.style.whiteSpace = 'pre-wrap'
                    changelogTextContent.innerHTML = parseDOM(String(changelog || '')).text
                    changelogTextContent.querySelectorAll('*').forEach(_el => {
                        for (const _a of Array.from(_el.attributes)) {
                            if (/^on/i.test(_a.name)) _el.removeAttribute(_a.name)
                            else if ((_a.name === 'href' || _a.name === 'src') && /^\s*javascript:/i.test(_a.value)) _el.removeAttribute(_a.name)
                        }
                    })
                    changelogTextContent.querySelectorAll('[data-kano-action]').forEach(_btn => {
                        _btn.style.cursor = 'pointer'
                        _btn.onclick = (_e) => {
                            _e.preventDefault()
                            const _act = _btn.getAttribute('data-kano-action')
                            if (_act === 'update-all') openUpdateAllModal()
                            else if (_act === 'reconcile') reconcileInstalledPlugins()
                        }
                    })
                    OTATextContent.innerHTML = `${isLatest ? `<div>${t('is_latest_version')}：V${app_ver} ${app_ver_code}</div>` : `<div>${t('found_update')}: V${version}<br/>${t('download_size')}：${formatBytes(content.size || 0)}</div>`}`

                }
                return !isLatest ? {
                    isForceUpdate: !!force_update,
                    text: version
                } : null

            } else {
                throw new Error(t('error'))
            }
        } catch (e) {
            !silent && (OTATextContent.innerHTML = `${t('connect_update_server_failed')}<br>${e.message ? e.message : ''}`)
            return null
        }
    }

    const initUpdateSoftware = async () => {
        const changelogTextContent = document.querySelector('#ChangelogTextContent')
        changelogTextContent.innerHTML = ''
        const btn = document.querySelector('#OTA')
        if (!btn) return
        const closeUpdateBtnEl = document.querySelector('#closeUpdateBtn')
        closeUpdateBtnEl && (closeUpdateBtnEl.onclick = () => closeModal('#updateSoftwareModal'))
        closeUpdateBtnEl && (closeUpdateBtnEl.style.backgroundColor = 'var(--dark-btn-color)')

        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        btn.style.backgroundColor = 'var(--dark-btn-color)'
        btn.onclick = async () => {
            const btn = document.querySelector('#OTA')
            if (!(await initRequestData())) {
                btn.onclick = () => createToast(t('toast_please_login'), 'red')
                btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
                return null
            }
            checkUpdateAction()
        }
    }
    initUpdateSoftware()


    //adb轮询
    // USB 调试开关: 所有固件版本统一走后端 /api/adb/status(读) 与 /api/adb/mode(写),
    // 后端直接读写 sysfs /sys/class/android_usb/android0/usb_op (0=关闭 1=开启),
    // 不再按版本分流, 也不经过 run_shell。
    const adbQuery = async () => {
        try {
            try {
                const st = await getADBStatus()
                // state 为 '' 表示读到其他数值或读取失败, 忽略不改变现有显示
                if (st && st.success && (st.state === '0' || st.state === '1') && window.UFI_DATA) {
                    window.UFI_DATA.usb_port_switch = st.state
                }
            } catch { }
            const version = window.UFI_DATA && window.UFI_DATA.cr_version ? window.UFI_DATA.cr_version : ''
            const adbSwitch = window.UFI_DATA && window.UFI_DATA.usb_port_switch == '1'
            const adbStatusEl = document.querySelectorAll('.adb_status')
            if (adbStatusEl && adbStatusEl.length > 0) {
                adbStatusEl.forEach((item) => {
                    try {
                        const adb_text = `${t('network_adb_status')}：${adbSwitch ? `🟢 ${t('adb_status_active')}` : `🟡 ${t('adb_status_waiting')}`}`
                        item.innerHTML = adb_text + `<br/>${t('usb_debugging_status')}：${adbSwitch ? `🟢 ${t('usb_debugging_active')}` : `🔴 ${t('usb_debugging_inactive')}`}` + `<br/>${t('firmware_version')}：${version}`
                    } catch { }
                })
            }
            const adbToggleBtn = document.getElementById('ADBToggle')
            if (adbToggleBtn) adbToggleBtn.classList.toggle('active', adbSwitch)
        } catch { }
    }

    const enableADB = async () => {
        try {
            const res = await setADBMode('debug')
            if (res && res.success) {
                if (window.UFI_DATA) window.UFI_DATA.usb_port_switch = '1'
                adbQuery()
                createToast(t('adb_debug_enabled'), 'green')
            } else {
                createToast('ADB ' + t('toast_oprate_failed'), 'red')
            }
        } catch {
            createToast('ADB ' + t('toast_oprate_failed'), 'red')
        }
    }

    const disableADB = async () => {
        try {
            const res = await setADBMode('user')
            if (res && res.success) {
                if (window.UFI_DATA) window.UFI_DATA.usb_port_switch = '0'
                adbQuery()
                createToast(t('adb_debug_disabled'), 'green')
            } else {
                createToast('ADB ' + t('toast_oprate_failed'), 'red')
            }
        } catch {
            createToast('ADB ' + t('toast_oprate_failed'), 'red')
        }
    }

    window.toggleADB = async () => {
        // B28+ 走 usb_op, 低版本走 ubus, 两条路径都可用, 不再因版本禁用。
        const isActive = window.UFI_DATA && window.UFI_DATA.usb_port_switch == '1'
        if (isActive) {
            await disableADB()
        } else {
            await enableADB()
        }
    }

    adbQuery()

    // ============== 系统时间校正 (NTP) ==============
    // 后端 /api/time/* 从 NTP 取真实 UTC、syscall 设置时钟并设时区, 前端只负责展示与触发。
    const timeFixSetChip = (bg, txt) => {
        const el = document.getElementById('TIMEFIX_CHIP')
        if (el) el.innerHTML = txt ? `<span style="display:inline-block;padding:1px 8px;border-radius:10px;background:${bg};color:#fff">${txt}</span>` : ''
    }
    window.refreshTimeStatus = async () => {
        const nowEl = document.getElementById('TIMEFIX_NOW')
        try {
            const r = await (await fetchWithTimeout(`${KANO_baseURL}/time/status`, { headers: { ...common_headers } }, 6000)).json()
            if (r && r.success) {
                if (nowEl) nowEl.innerHTML = `${t('timefix_beijing')}: ${r.beijing}<br>UTC : ${r.utc}`
                const srvEl = document.getElementById('TIMEFIX_SERVER')
                if (srvEl && !srvEl.value) srvEl.value = r.ntp_server || ''
                const bsEl = document.getElementById('TIMEFIX_BOOT_SYNC')
                if (bsEl && typeof r.boot_sync_enabled !== 'undefined') bsEl.checked = !!r.boot_sync_enabled
                const calEl = document.getElementById('TIMEFIX_CALIBRATION')
                if (calEl && typeof r.calibration_enabled !== 'undefined') {
                    calEl.checked = !!r.calibration_enabled
                    if (bsEl) bsEl.disabled = !r.calibration_enabled // 总开关关时, 开机校时子项灰掉
                }
            } else if (nowEl) {
                nowEl.textContent = (r && r.error) || t('timefix_read_fail')
            }
        } catch { if (nowEl) nowEl.textContent = t('timefix_read_fail') }
    }
    let timeFixBusy = false
    window.doTimeSync = async () => {
        if (timeFixBusy) return
        timeFixBusy = true
        const logEl = document.getElementById('TIMEFIX_LOG')
        const srvEl = document.getElementById('TIMEFIX_SERVER')
        const server = srvEl ? srvEl.value.trim() : ''
        timeFixSetChip('#7a5a1a', t('timefix_syncing'))
        if (logEl) logEl.textContent = t('timefix_syncing_log')
        try {
            const r = await (await fetchWithTimeout(`${KANO_baseURL}/time/sync`, {
                method: 'POST',
                headers: { ...common_headers },
                body: JSON.stringify({ server })
            }, 30000)).json()
            if (r && r.success) {
                const drift = Number(r.drift_sec) || 0
                let driftLine
                if (Math.abs(drift) <= 3) {
                    // 偏差只有数秒(主要是 NTP 网络往返), 视为已准确, 避免 "-1 秒/0h" 让人误以为没生效
                    driftLine = `${t('timefix_drift')}: ${t('timefix_already_accurate')}（${drift} ${t('timefix_seconds')}）`
                } else {
                    const h = Math.round((Math.abs(drift) / 3600) * 10) / 10
                    const dir = drift > 0 ? t('timefix_was_fast') : t('timefix_was_slow')
                    driftLine = `${t('timefix_drift')}: ${Math.abs(drift)} ${t('timefix_seconds')}（≈ ${h} h ${dir}）`
                }
                const lines = [
                    `${t('timefix_server_used')}: ${r.server}`,
                    `${t('timefix_after_beijing')}: ${r.after_beijing} CST`,
                    `${t('timefix_after_utc')}: ${r.after_utc} UTC`,
                    driftLine,
                    `${t('timefix_tz')}: ${r.tz}`,
                ]
                if (r.tz_warning) lines.push(`${t('timefix_tz_warn')}: ${r.tz_warning}`)
                if (logEl) logEl.textContent = lines.join('\n')
                timeFixSetChip('#1a7a3a', t('timefix_done'))
                createToast(t('timefix_done_toast'), 'green', 3000)
                refreshTimeStatus()
            } else {
                if (logEl) logEl.textContent = (r && r.error) || t('timefix_fail')
                timeFixSetChip('#7a1a1a', t('timefix_fail'))
                createToast(t('timefix_fail'), 'red', 4000)
            }
        } catch (e) {
            if (logEl) logEl.textContent = String((e && e.message) || e)
            timeFixSetChip('#7a1a1a', t('timefix_fail'))
            createToast(t('timefix_fail'), 'red', 4000)
        } finally { timeFixBusy = false }
    }
    window.setBootSyncEnabled = async () => {
        const bsEl = document.getElementById('TIMEFIX_BOOT_SYNC')
        if (!bsEl) return
        const enabled = bsEl.checked
        try {
            const r = await (await fetchWithTimeout(`${KANO_baseURL}/time/config`, {
                method: 'POST',
                headers: { ...common_headers },
                body: JSON.stringify({ boot_sync_enabled: enabled })
            }, 6000)).json()
            if (r && r.success) {
                createToast(t(enabled ? 'timefix_boot_sync_on' : 'timefix_boot_sync_off'), 'green', 2500)
            } else {
                bsEl.checked = !enabled // 失败回滚
                createToast((r && r.error) || t('toast_oprate_failed'), 'red')
            }
        } catch {
            bsEl.checked = !enabled
            createToast(t('toast_oprate_failed'), 'red')
        }
    }
    window.setCalibrationEnabled = async () => {
        const calEl = document.getElementById('TIMEFIX_CALIBRATION')
        if (!calEl) return
        const enabled = calEl.checked
        try {
            const r = await (await fetchWithTimeout(`${KANO_baseURL}/time/config`, {
                method: 'POST',
                headers: { ...common_headers },
                body: JSON.stringify({ calibration_enabled: enabled })
            }, 8000)).json()
            if (r && r.success) {
                createToast(t(enabled ? 'timefix_calibration_on' : 'timefix_calibration_off'), 'green', 3000)
                const bsEl = document.getElementById('TIMEFIX_BOOT_SYNC')
                if (bsEl) bsEl.disabled = !enabled // 总开关关时灰掉开机校时子项
                setTimeout(refreshTimeStatus, 1500) // 稍后刷新一下当前时间(后台已切换)
            } else {
                calEl.checked = !enabled // 失败回滚
                createToast((r && r.error) || t('toast_oprate_failed'), 'red')
            }
        } catch {
            calEl.checked = !enabled
            createToast(t('toast_oprate_failed'), 'red')
        }
    }
    window.openTimeFixModal = () => {
        showModal('#TimeFixModal')
        timeFixSetChip('', '')
        const logEl = document.getElementById('TIMEFIX_LOG')
        if (logEl) logEl.textContent = t('timefix_log_placeholder')
        refreshTimeStatus()
    }

    // ============== TTYD 终端 ==============
    // localStorage.ttyd_port 只保存下次启动时的偏好端口；卡片显示必须以后端
    // /ttyd/status 返回的真实运行状态和实际端口为准，避免刷新后探测错端口。
    let ttydInitRevision = 0
    let ttydRetryTimer = null
    let ttydPageActive = true
    let ttydPageSuspended = false

    const getTTYDElements = () => {
        const TTYD = document.querySelector('#TTYD')
        if (!TTYD) return {}
        const list = TTYD.querySelector('.deviceList')
        return { TTYD, list }
    }

    const releaseTTYDFrame = () => {
        const { list } = getTTYDElements()
        if (!list) return
        // 先导航到空白页再移除节点，尽快触发 iframe 内 ttyd WebSocket 的 close。
        list.querySelectorAll('iframe').forEach((frame) => {
            try { frame.src = 'about:blank' } catch { }
            frame.remove()
        })
        Array.from(list.children).forEach((item) => item.remove())
    }

    const isTTYDPanelOpen = () => {
        const collapse = document.querySelector('#collapse_ttyd')
        return collapse?.dataset.name === 'open'
    }

    const mountTTYDFrame = () => {
        const { list } = getTTYDElements()
        if (!list || !ttydPageActive || !isTTYDPanelOpen()) return
        const src = list.dataset.ttydSrc
        if (!src || list.querySelector('iframe')) return

        const item = document.createElement('li')
        item.style.padding = '10px'
        const frame = document.createElement('iframe')
        frame.src = src
        frame.title = 'TTYD'
        frame.loading = 'eager'
        frame.style.cssText = 'border:none;padding:0;margin:0;width:100%;height:400px;border-radius:10px;overflow:hidden;opacity:.85;'
        item.appendChild(frame)
        list.replaceChildren(item)
    }

    const invalidateTTYDInit = () => {
        ttydInitRevision++
        ttydRetryTimer && clearTimeout(ttydRetryTimer)
        ttydRetryTimer = null
    }

    const syncTTYDFrameLifecycle = (state = null) => {
        const { list } = getTTYDElements()
        const open = state ? state === 'open' : isTTYDPanelOpen()
        if (!open || !ttydPageActive) {
            invalidateTTYDInit()
            releaseTTYDFrame()
            return
        }
        if (state === 'open') {
            // 重新展开时重新确认后端状态，避免面板收起期间 ttyd 已被停掉却继续使用旧地址。
            releaseTTYDFrame()
            initTTYD()
            return
        }
        if (list?.dataset.ttydSrc) mountTTYDFrame()
        else initTTYD()
    }

    const hideTTYDCard = () => {
        invalidateTTYDInit()
        const { TTYD, list } = getTTYDElements()
        if (TTYD) TTYD.style.display = 'none'
        if (list) {
            releaseTTYDFrame()
            delete list.dataset.ttydSrc
        }
    }

    const requestTTYDStatus = async () => {
        const response = await fetch(`${KANO_baseURL}/ttyd/status`, {
            headers: common_headers
        })
        if (!response.ok) return null
        const res = await response.json()
        return res && res.result === 'success' ? res : null
    }

    const renderTTYDCard = (ip, revision) => {
        if (revision !== ttydInitRevision || !ip) return
        const { TTYD, list } = getTTYDElements()
        if (!TTYD || !list) return
        const src = `http://${ip}`
        const title = TTYD.querySelector('.title strong')
        if (title) title.textContent = 'TTYD'
        TTYD.style.display = ''
        if (list.dataset.ttydSrc !== src) releaseTTYDFrame()
        list.dataset.ttydSrc = src
        syncTTYDFrameLifecycle()
    }

    const initTTYD = async ({ statusSnapshot = null, attempt = 0 } = {}) => {
        const { TTYD, list } = getTTYDElements()
        if (!TTYD || !list) return null
        const revision = ++ttydInitRevision
        ttydRetryTimer && clearTimeout(ttydRetryTimer)
        ttydRetryTimer = null
        const preferredPort = localStorage.getItem('ttyd_port') || '1146'
        const TTYD_INPUT = document.querySelector('#TTYD_INPUT')
        if (TTYD_INPUT) TTYD_INPUT.value = preferredPort

        // /api/ttyd/* 受鉴权保护。刷新页面时必须先从 localStorage 恢复 Authorization，
        // 否则首次 401 会把正在运行的 TTYD 永久误判成关闭。
        if (!(await initRequestData())) {
            if (revision === ttydInitRevision) hideTTYDCard()
            return null
        }
        if (revision !== ttydInitRevision || !ttydPageActive) return null

        try {
            const statusRes = statusSnapshot || await requestTTYDStatus()
            if (revision !== ttydInitRevision) return statusRes
            if (statusRes && !statusRes.running) {
                hideTTYDCard()
                return statusRes
            }
            if (!statusRes || !statusRes.running) {
                throw new Error('ttyd status unavailable')
            }

            const actualPort = Number(statusRes.port) || Number(preferredPort) || 1146
            const probeResponse = await fetch(`${KANO_baseURL}/hasTTYD?port=${actualPort}`, {
                headers: common_headers
            })
            if (!probeResponse.ok) throw new Error(`ttyd probe HTTP ${probeResponse.status}`)
            const probe = await probeResponse.json()
            if (revision !== ttydInitRevision) return statusRes
            if (!probe || probe.code != '200') {
                throw new Error((probe && probe.error) || 'ttyd port is not ready')
            }

            renderTTYDCard(probe.ip, revision)
            return statusRes
        } catch {
            if (revision !== ttydInitRevision) return null
            // 页面刷新、后端刚启动或 ttyd 刚监听时允许短暂抖动；有限重试后才隐藏，
            // 避免一次瞬时失败把卡片保持在错误状态直到用户手动开关。
            if (attempt < 2) {
                ttydRetryTimer = setTimeout(() => {
                    initTTYD({ attempt: attempt + 1 })
                }, 400 * (attempt + 1))
            } else {
                hideTTYDCard()
            }
            return null
        }
    }
    window.syncTTYDFrameLifecycle = syncTTYDFrameLifecycle
    initTTYD()

    // 页面被销毁或进入 bfcache 时卸载 iframe，避免 ttyd 保留一个失去宿主的 WebSocket/PTY。
    window.addEventListener('pagehide', () => {
        ttydPageActive = false
        ttydPageSuspended = true
        invalidateTTYDInit()
        releaseTTYDFrame()
    }, { capture: true })
    window.addEventListener('pageshow', (event) => {
        const wasSuspended = ttydPageSuspended || event.persisted
        ttydPageActive = true
        ttydPageSuspended = false
        if (wasSuspended) initTTYD()
    }, { capture: true })

    // 拉一次 ttyd 状态填到模态框里; 失败也不报错 — 模态框里有提示文案兜底.
    const updateTTYDStatusText = async () => {
        const el = document.querySelector('#TTYD_STATUS_TEXT')
        const status = document.querySelector('#TTYD_STATUS')
        const toggle = document.querySelector('#TTYD_TOGGLE')
        if (!el) return
        if (status) status.dataset.state = 'loading'
        if (toggle) toggle.disabled = true
        try {
            if (!(await initRequestData())) {
                el.textContent = '—'
                if (status) status.dataset.state = 'unknown'
                return
            }
            const res = await requestTTYDStatus()
            if (!res) {
                el.textContent = '—'
                if (status) status.dataset.state = 'unknown'
                return
            }
            if (toggle) toggle.checked = !!res.running
            if (res.running) {
                el.textContent = `${t('ttyd_status_running') || '运行中'} · port ${res.port} · PID ${res.pid}`
                if (status) status.dataset.state = 'running'
                await initTTYD({ statusSnapshot: res })
            } else if (res.error) {
                // 端口冲突等失败原因, 让用户能看见
                el.textContent = `${t('ttyd_status_stopped') || '未运行'}: ${String(res.error)}`
                if (status) status.dataset.state = 'error'
                hideTTYDCard()
            } else {
                el.textContent = t('ttyd_status_stopped') || '未运行'
                if (status) status.dataset.state = 'stopped'
                hideTTYDCard()
            }
        } catch {
            el.textContent = '—'
            if (status) status.dataset.state = 'unknown'
        } finally {
            if (toggle) toggle.disabled = false
        }
    }

    // Debug Log 是持久化配置, 每次打开菜单都从后端读取实际值.
    const loadLogStatus = async () => {
        const toggle = document.querySelector('#LOG_TOGGLE')
        if (!toggle) return
        toggle.disabled = true
        try {
            const res = await (await fetch(`${KANO_baseURL}/get_log_status`, {
                headers: common_headers
            })).json()
            if (res && (String(res.result) === '0' || String(res.result) === '1')) {
                toggle.checked = String(res.result) === '1'
            }
        } catch { }
        finally {
            toggle.disabled = false
        }
    }

    const renderLoginTokenStatus = (enabled, state = null) => {
        const box = document.querySelector('#LOGIN_TOKEN_STATUS')
        const toggle = document.querySelector('#LOGIN_TOKEN_TOGGLE')
        const text = document.querySelector('#LOGIN_TOKEN_STATUS_TEXT')
        if (box) box.dataset.state = state || (enabled ? 'enabled' : 'disabled')
        if (toggle) toggle.checked = !!enabled
        if (text && !state) {
            text.textContent = t(enabled ? 'login_token_enabled' : 'login_token_disabled')
        }
    }

    const updateLoginTokenStatus = async () => {
        const toggle = document.querySelector('#LOGIN_TOKEN_TOGGLE')
        const box = document.querySelector('#LOGIN_TOKEN_STATUS')
        const text = document.querySelector('#LOGIN_TOKEN_STATUS_TEXT')
        if (toggle) toggle.disabled = true
        if (box) box.dataset.state = 'loading'
        if (text) text.textContent = t('login_token_loading')
        try {
            const response = await fetch(`${KANO_baseURL}/login_token/config`, { headers: common_headers })
            const res = await response.json()
            if (!response.ok || typeof res.enabled !== 'boolean') throw new Error(res.error || 'load failed')
            renderLoginTokenStatus(res.enabled)
            renderLoginTokenMode(res.enabled)
        } catch {
            if (box) box.dataset.state = 'error'
            if (text) text.textContent = t('login_token_load_failed')
        } finally {
            if (toggle) toggle.disabled = false
        }
    }

    const toggleLoginToken = async (enabled) => {
        const toggle = document.querySelector('#LOGIN_TOKEN_TOGGLE')
        const box = document.querySelector('#LOGIN_TOKEN_STATUS')
        const text = document.querySelector('#LOGIN_TOKEN_STATUS_TEXT')
        const previous = !enabled
        const confirmKey = enabled ? 'login_token_enable_confirm' : 'login_token_disable_confirm'
        if (!confirm(t(confirmKey))) {
            if (toggle) toggle.checked = previous
            return
        }

        if (toggle) toggle.disabled = true
        if (box) box.dataset.state = 'loading'
        if (text) text.textContent = t('login_token_saving')
        try {
            const response = await fetch(`${KANO_baseURL}/login_token/config`, {
                method: 'POST',
                headers: { ...common_headers, 'Content-Type': 'application/json' },
                body: JSON.stringify({ enabled: !!enabled })
            })
            const res = await response.json()
            if (!response.ok || res.result !== 'success') throw new Error(res.error || 'save failed')
            renderLoginTokenMode(enabled)
            renderLoginTokenStatus(enabled)
            if (text) text.textContent = t('login_token_reload')
            setTimeout(() => location.reload(), 900)
        } catch {
            if (toggle) {
                toggle.checked = previous
                toggle.disabled = false
            }
            if (box) box.dataset.state = 'error'
            if (text) text.textContent = t('login_token_save_failed')
        }
    }

    // 标题栏连点 4 次 -> 打开开发者菜单. 用户偶尔点 1 次不应该触发.
    let click_count_ttyd = 1
    let ttyd_timer = null
    const enableTTYD = () => {
        click_count_ttyd++
        if (click_count_ttyd >= 4) {
            showModal('#TTYDModal')
            updateTTYDStatusText()
            updateLoginTokenStatus()
            loadLogStatus()
            loadAutoUpdateConfig()
            loadDeviceUUID()
            refreshLogClear()
            ttyd_timer && clearTimeout(ttyd_timer)
            click_count_ttyd = 1
            return
        }
        ttyd_timer && clearTimeout(ttyd_timer)
        ttyd_timer = setTimeout(() => {
            click_count_ttyd = 1
        }, 800)
    }

    // 模态框里提交 ttyd_port: 保存到 localStorage, 不主动重启 ttyd —
    // 端口变更通常配合"启用/禁用"按钮一起做.
    const handleTTYDFormSubmit = (e) => {
        e.preventDefault()
        const form = e.target
        const formData = new FormData(form)
        const ttyd_port = formData.get('ttyd_port')
        if (!ttyd_port || String(ttyd_port).trim() === '') return createToast(t('toast_please_input_port') || 'port required', 'red')
        const n = Number(String(ttyd_port).trim())
        if (isNaN(n) || n <= 0 || n > 65535) return createToast(t('toast_please_input_port_correct') || 'invalid port', 'red')
        localStorage.setItem('ttyd_port', String(n))
        createToast(t('toast_save_success') || 'saved', 'green')
        initTTYD()
    }

    const resetTTYDPort = () => {
        localStorage.setItem('ttyd_port', '1146')
        const TTYD_INPUT = document.querySelector('#TTYD_INPUT')
        TTYD_INPUT && (TTYD_INPUT.value = '1146')
        createToast(t('toast_save_success') || 'reset', 'green')
        initTTYD()
    }

    // 启停 ttyd. 默认走 localStorage 的端口; 端口冲突时后端会直接报错, 这里展示原因.
    // 禁用成功时顺便隐藏 #TTYD 卡片, 避免用户看到一个连不上的 iframe.
    // 日志定时清除 (开发者菜单)
    window.refreshLogClear = async () => {
        try {
            const r = await (await fetch(`${KANO_baseURL}/log_clear`, { headers: common_headers })).json()
            const en = document.getElementById('LOG_CLEAR_ENABLED')
            const iv = document.getElementById('LOG_CLEAR_INTERVAL')
            if (en && typeof r.enabled !== 'undefined') en.checked = !!r.enabled
            if (iv && r.interval_hours) iv.value = r.interval_hours
        } catch { }
    }
    window.setLogClear = async () => {
        const en = document.getElementById('LOG_CLEAR_ENABLED')
        const iv = document.getElementById('LOG_CLEAR_INTERVAL')
        const enabled = en ? en.checked : false
        let interval_hours = parseInt(iv && iv.value, 10)
        if (!(interval_hours > 0)) interval_hours = 6
        try {
            const r = await (await fetch(`${KANO_baseURL}/log_clear`, {
                method: 'POST',
                headers: { ...common_headers, 'Content-Type': 'application/json' },
                body: JSON.stringify({ enabled, interval_hours })
            })).json()
            if (r && r.success) createToast(t('log_clear_saved'), 'green', 2000)
            else createToast((r && r.error) || t('toast_set_failed'), 'red')
        } catch { createToast(t('toast_request_failed'), 'red') }
    }
    window.clearLogNow = async () => {
        try {
            const r = await (await fetch(`${KANO_baseURL}/log_clear`, {
                method: 'POST',
                headers: { ...common_headers, 'Content-Type': 'application/json' },
                body: JSON.stringify({ clear_now: true })
            })).json()
            if (r && r.success) createToast(t('log_cleared_now'), 'green', 2000)
            else createToast((r && r.error) || t('toast_set_failed'), 'red')
        } catch { createToast(t('toast_request_failed'), 'red') }
    }

    window.clearQCIAMBRCache = async () => {
        const button = document.getElementById('QCI_AMBR_CLEAR_BUTTON')
        const status = document.getElementById('QCI_AMBR_CLEAR_STATUS')
        if (!button || button.disabled) return

        const setStatus = (state, text) => {
            if (!status) return
            status.dataset.state = state
            status.textContent = text
        }
        button.disabled = true
        button.textContent = t('qci_ambr_cache_clearing')
        setStatus('loading', t('qci_ambr_cache_clearing'))
        try {
            const response = await fetch(`${KANO_baseURL}/log_clear`, {
                method: 'POST',
                headers: { ...common_headers, 'Content-Type': 'application/json' },
                body: JSON.stringify({ clear_qci_ambr: true })
            })
            const r = await response.json()
            if (!response.ok || !r || !r.success) {
                throw new Error((r && r.error) || t('qci_ambr_cache_failed'))
            }
            const clearedBytes = Number(r.cleared_bytes || 0)
            const clearedFiles = Number(r.cleared_files || 0)
            if (clearedBytes > 0) {
                setStatus('success', `${t('qci_ambr_cache_cleared')} · ${clearedFiles} · ${formatBytes(clearedBytes)}`)
            } else {
                setStatus('success', t('qci_ambr_cache_empty'))
            }
        } catch (error) {
            setStatus('error', (error && error.message) || t('qci_ambr_cache_failed'))
        } finally {
            button.disabled = false
            button.textContent = t('qci_ambr_cache_clear')
        }
    }

    // 内置 Hosts 管理 (开发者菜单)
    // 起始行前缀, 兼容新旧两种写法(新 "...屏蔽 ---" 与旧 "...屏蔽 (按需删改) ---");
    // 检测/移除按此前缀匹配。必须与后端 handlers_hosts.go 的 zteMarkStartPrefix 一致。
    const HOSTS_ZTE_START_PREFIX = '# --- ZTE 系统更新 / 遥测 屏蔽'
    const HOSTS_ZTE_END = '# --- end ZTE block ---'
    let HOSTS_ZTE_PRESET = ''
    const hostsHasZte = (t2) => (t2 || '').includes(HOSTS_ZTE_START_PREFIX)
    const hostsStripZte = (t2) => {
        const out = []; let inb = false
        for (const ln of (t2 || '').split('\n')) {
            const s = ln.trim()
            if (!inb && s.startsWith(HOSTS_ZTE_START_PREFIX)) { inb = true; continue }
            if (inb) { if (s === HOSTS_ZTE_END) inb = false; continue }
            out.push(ln)
        }
        return out.join('\n').replace(/\n{3,}/g, '\n\n')
    }
    const hostsAppendZte = (t2) => {
        if (hostsHasZte(t2)) return t2 || ''
        const cur = t2 || ''
        return cur + (cur === '' || cur.endsWith('\n') ? '' : '\n') + '\n' + (HOSTS_ZTE_PRESET || '')
    }
    const loadHosts = async () => {
        const ta = document.getElementById('HOSTS_TEXT')
        const st = document.getElementById('HOSTS_STATUS')
        try {
            const r = await (await fetch(`${KANO_baseURL}/hosts`, { headers: common_headers })).json()
            if (r && r.success) {
                if (ta) ta.value = r.content || ''
                HOSTS_ZTE_PRESET = r.zte_preset || HOSTS_ZTE_PRESET
                if (st) st.innerHTML = `ZTE ${r.has_zte ? '✓' : '✗'} · ${t('hosts_backup')} ${r.has_backup ? '✓' : '—'} · dnsmasq ${r.dnsmasq ? '✓' : '—'}`
            } else if (st) { st.textContent = (r && r.error) || t('toast_request_failed') }
        } catch { if (st) st.textContent = t('toast_request_failed') }
    }
    window.openHostsModal = async () => { showModal('#HostsModal'); await loadHosts() }

    // 文件管理器按需加载: 首次点击时才注入 /script/filemanager.js(约 30KB), 之后直接打开。
    // 该脚本 IIFE 加载后会定义 window.openFileManager。
    let _fmLoading = false
    window.loadFileManager = async () => {
        if (window.openFileManager) { window.openFileManager(); return }
        if (_fmLoading) return
        _fmLoading = true
        const trigger = document.querySelector('button[onclick*="loadFileManager"]')
        const originalLabel = trigger ? trigger.innerHTML : ''
        let loadingAnimation = null
        if (trigger) {
            trigger.disabled = true
            trigger.setAttribute('aria-busy', 'true')
            trigger.textContent = t('loading') || '加载中...'
            if (typeof trigger.animate === 'function') {
                loadingAnimation = trigger.animate(
                    [{ opacity: .55 }, { opacity: 1 }, { opacity: .55 }],
                    { duration: 900, iterations: Infinity, easing: 'ease-in-out' }
                )
            }
        }
        const restoreTrigger = () => {
            if (loadingAnimation) loadingAnimation.cancel()
            if (!trigger) return
            trigger.disabled = false
            trigger.removeAttribute('aria-busy')
            trigger.innerHTML = originalLabel
        }
        try {
            await new Promise((resolve, reject) => {
                const s = document.createElement('script')
                s.src = '/script/filemanager.js?v=7'
                s.onload = resolve
                s.onerror = () => reject(new Error('load failed'))
                document.head.appendChild(s)
            })
            // IIFE 内可能 await 页面就绪, 轮询等待 openFileManager 定义(最多 ~5s)。
            for (let i = 0; i < 100 && !window.openFileManager; i++) await new Promise(r => setTimeout(r, 50))
        } catch (e) {
            _fmLoading = false
            if (loadingAnimation) loadingAnimation.cancel()
            if (trigger) {
                trigger.textContent = t('toast_request_failed') || '加载失败'
                trigger.removeAttribute('aria-busy')
                if (typeof trigger.animate === 'function') {
                    trigger.animate(
                        [{ transform: 'translateX(0)' }, { transform: 'translateX(-3px)' }, { transform: 'translateX(3px)' }, { transform: 'translateX(0)' }],
                        { duration: 260, iterations: 1 }
                    )
                }
                setTimeout(restoreTrigger, 1600)
            }
            window._filemanager_loaded = false
            return
        }
        _fmLoading = false
        if (window.openFileManager) {
            restoreTrigger()
            window.openFileManager()
        } else {
            window._filemanager_loaded = false
            if (trigger) {
                trigger.textContent = '初始化失败'
                setTimeout(restoreTrigger, 1600)
            }
        }
    }
    window.hostsAddZte = () => {
        const ta = document.getElementById('HOSTS_TEXT'); if (!ta || hostsHasZte(ta.value)) return
        ta.value = hostsAppendZte(ta.value)
        createToast(t('hosts_zte_changed'), 'pink', 2000)
    }
    window.hostsRemoveZte = () => {
        const ta = document.getElementById('HOSTS_TEXT'); if (!ta || !hostsHasZte(ta.value)) return
        ta.value = hostsStripZte(ta.value)
        createToast(t('hosts_zte_changed'), 'pink', 2000)
    }
    window.hostsSaveReload = async () => {
        const ta = document.getElementById('HOSTS_TEXT'); if (!ta) return
        try {
            const r = await (await fetch(`${KANO_baseURL}/hosts`, {
                method: 'POST',
                headers: { ...common_headers, 'Content-Type': 'application/json' },
                body: JSON.stringify({ content: ta.value, reload: true })
            })).json()
            if (r && r.success) { createToast(t('hosts_saved'), 'green', 2500); await loadHosts() }
            else createToast((r && r.error) || t('toast_set_failed'), 'red')
        } catch { createToast(t('toast_request_failed'), 'red') }
    }
    window.hostsRestore = async () => {
        if (!confirm(t('hosts_restore_confirm'))) return
        try {
            const r = await (await fetch(`${KANO_baseURL}/hosts_restore`, {
                method: 'POST', headers: { ...common_headers, 'Content-Type': 'application/json' }, body: '{}'
            })).json()
            if (r && r.success) { createToast(t('hosts_restored'), 'green', 2500); await loadHosts() }
            else createToast((r && r.error) || t('toast_set_failed'), 'red')
        } catch { createToast(t('toast_request_failed'), 'red') }
    }

    const toggleTTYD = async (flag) => {
        const toggle = document.querySelector('#TTYD_TOGGLE')
        const status = document.querySelector('#TTYD_STATUS')
        if (toggle) toggle.disabled = true
        if (status) status.dataset.state = 'loading'
        let ok = false
        try {
            const port = Number(localStorage.getItem('ttyd_port') || '1146')
            const path = flag ? '/ttyd/start' : '/ttyd/stop'
            const body = flag ? JSON.stringify({ port }) : null
            const res = await (await fetch(`${KANO_baseURL}${path}`, {
                method: 'POST',
                headers: { ...common_headers, 'Content-Type': 'application/json' },
                body
            })).json()
            if (res.result === 'success') {
                ok = true
                createToast(t('toast_oprate_success') || 'ok', 'green')
            } else {
                // 后端把端口占用/二进制缺失等原因放在 error 字段
                createToast((res.error || t('toast_oprate_failed') || 'failed').toString(), 'red', 5000)
            }
        } catch (e) {
            createToast(t('toast_oprate_failed') || 'failed', 'red')
        }

        if (!ok && toggle) toggle.checked = !flag

        if (!flag && ok) {
            // 禁用成功: 立刻隐藏 #TTYD 卡片并清空 iframe (避免请求一个已经关掉的端口)
            hideTTYDCard()
        }
        // 状态刷新会同时按后端真实 running/port 同步卡片显示，不再依赖开关前的旧 DOM 状态。
        setTimeout(async () => {
            await updateTTYDStatusText()
        }, 600)
    }

    // 日志开关 — 走 /api/set_log_status, 后端真正会切 slog 级别 (debug<->info).
    // 字段名 debug_log_enabled 与原 UFI-TOOLS Android 项目保持一致, 便于将来插件复用.
    const toggleLogCat = async (enabled) => {
        const toggle = document.querySelector('#LOG_TOGGLE')
        if (toggle) toggle.disabled = true
        let ok = false
        try {
            const res = await (await fetch(`${KANO_baseURL}/set_log_status`, {
                method: 'POST',
                headers: { ...common_headers, 'Content-Type': 'application/json' },
                body: JSON.stringify({ debug_log_enabled: !!enabled })
            })).json()
            if (res.result === 'success') {
                ok = true
                createToast(t('toast_oprate_success') || 'ok', 'green')
            } else {
                createToast(res.error || t('toast_oprate_failed') || 'failed', 'red')
            }
        } catch {
            createToast(t('toast_oprate_failed') || 'failed', 'red')
        }
        if (!ok && toggle) toggle.checked = !enabled
        await loadLogStatus()
    }

    // 后台自动静默升级 - 拉配置填到开发者菜单 UI.
    // 在打开 #TTYDModal 时调一次, 也在每次成功 saveAutoUpdateConfig 后调.
    const renderAutoUpdateState = (res) => {
        if (!res || res.result !== 'success') return
        const enabledEl = document.querySelector('#AUTO_UPDATE_ENABLED')
        const idleEl = document.querySelector('#AUTO_UPDATE_IDLE_MIN')
        const statusEl = document.querySelector('#AUTO_UPDATE_STATUS')
        if (enabledEl) enabledEl.checked = !!res.enabled
        if (idleEl) idleEl.value = String(res.idle_window_min || 15)
        if (statusEl) {
            const idleS = Number(res.idle_seconds || 0)
            const thrS = Number(res.idle_threshold_seconds || 0)
            const idleMin = Math.floor(idleS / 60)
            const lastAtt = res.last_attempted || '-'
            const lastInst = res.last_installed || '-'
            const idleLabel = t('auto_update_idle_now') || '当前空闲'
            const thrLabel = t('auto_update_idle_threshold') || '触发阈值'
            const lastAttLabel = t('auto_update_last_attempted') || '上次尝试版本'
            const lastInstLabel = t('auto_update_last_installed') || '上次装上版本'
            statusEl.innerHTML =
                `${idleLabel}: ${idleMin} min / ${thrLabel}: ${Math.floor(thrS / 60)} min<br/>` +
                `${lastAttLabel}: ${lastAtt}<br/>` +
                `${lastInstLabel}: ${lastInst}`
        }
    }
    const loadAutoUpdateConfig = async () => {
        try {
            const res = await getAutoUpdateConfig()
            renderAutoUpdateState(res)
        } catch { }
    }
    // 立即检查更新: 手动触发后台升级流程 + 诊断(看是否够到服务器、服务器给的最新版本是多少)。
    const checkUpdateNow = async () => {
        createToast(t('checking_update'), 'pink', 1500)
        try {
            const res = await (await fetchWithTimeout(`${KANO_baseURL}/auto_update/check_now`, {
                method: 'POST', headers: common_headers
            }, 20000)).json()
            if (!res || res.result !== 'success') {
                createToast(t('auto_update_check_fail'), 'red', 5000)
                return
            }
            if (res.server_reachable === false) {
                // 够不到中央服务器(网络/DNS) → 这就是"不检测"的原因
                createToast(`${t('auto_update_check_fail')}: ${res.error || ''}`, 'red', 6000)
                return
            }
            if (res.has_update) {
                createToast(`${t('found_update')}: V${res.latest_version}`, 'green', 6000)
            } else {
                // 服务器可达但没有更新版本(常见: 当前已是最新) → 这就是"不更新"的原因
                createToast(`${t('is_latest_version')}：V${res.current_version}`, 'pink', 4000)
            }
            loadAutoUpdateConfig()
        } catch (e) {
            createToast(t('auto_update_check_fail'), 'red', 5000)
        }
    }
    // 开发者菜单: 加载并显示设备 UUID(+ modem_msn / 注册状态诊断, 便于排查上报问题)
    const loadDeviceUUID = async () => {
        const el = document.querySelector('#DEVICE_UUID_TEXT')
        const hint = document.querySelector('#DEVICE_UUID_HINT')
        if (!el) return
        try {
            const res = await (await fetch(`${KANO_baseURL}/device_uuid`, { headers: common_headers })).json()
            if (!res || res.result !== 'success') return
            el.textContent = res.uuid || '—'
            if (hint) {
                hint.textContent = res.registered
                    ? '✓ ' + t('device_uuid_reported')
                    : '✗ ' + t('device_uuid_not_reported')
                hint.style.color = res.registered ? '' : 'var(--red-color, #e66)'
            }
        } catch { }
    }
    // 提交开发者菜单里的"自动更新"表单. 同时被 checkbox onchange 和"提交"按钮调.
    const saveAutoUpdateConfig = async () => {
        const enabledEl = document.querySelector('#AUTO_UPDATE_ENABLED')
        const idleEl = document.querySelector('#AUTO_UPDATE_IDLE_MIN')
        const patch = {}
        if (enabledEl) patch.enabled = !!enabledEl.checked
        if (idleEl) {
            const n = Number(idleEl.value)
            if (!isNaN(n) && n > 0) patch.idle_window_min = n
        }
        try {
            const res = await setAutoUpdateConfig(patch)
            if (res && res.result === 'success') {
                createToast(t('toast_save_success') || 'saved', 'green')
                renderAutoUpdateState(res)
            } else {
                createToast(res && res.error ? res.error : (t('toast_oprate_failed') || 'failed'), 'red')
            }
        } catch {
            createToast(t('toast_oprate_failed') || 'failed', 'red')
        }
    }

    //开屏后检测更新
    // 跟踪用户对哪个版本点过"取消": 仅本次浏览有效(内存态, 不落 localStorage),
    // 刷新网页后该标记清空, 同一条 OTA 提示会重新出现。
    // 规则: 用户主动点 closeBtn 才记 dismissed; 倒计时自动消失 / 点更新 都不记。
    // 强制更新 (isForceUpdate) 始终弹出,不看 dismissed。
    let otaDismissedVersion = ''
    const getDismissedOTA = () => otaDismissedVersion
    const setDismissedOTA = (ver) => { otaDismissedVersion = ver || '' }
    setTimeout(() => {
        checkUpdateAction(true).then((res) => {
            if (!res) return
            if (!res.isForceUpdate && getDismissedOTA() === String(res.text || '')) {
                // 用户上次已经主动 dismiss 过这个版本,本轮跳过
                return
            }
            const { el, close } = createFixedToast('kano_new_ota', `
            <div style="pointer-events:all;width:80vw;max-width:300px;">
            <div class="title" style="margin:0" data-i18n="system_notice">${t('system_notice')}</div>
            <div class="title" id="force_update_title" style="margin-top:10px;font-size:.6rem"><i data-i18n="force_update_desc">${t("force_update_desc")}</i></div>
            <p>${`${t('found')} ${res.isForceUpdate ? t('sticky_update') : t('new_update')}：${res.text}`}</p>
            <div style="display:flex;gap:10px">
                <button id="confirm_kano_new_ota_toast_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="btn_update">${t("btn_update")}</button>
                <button id="close_kano_new_ota_toast_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="cancel_btn">${t("cancel_btn")}(8)</button>
            </div>
            </div>
            `, 'red')
            const confirmBtn = el.querySelector("#confirm_kano_new_ota_toast_btn")
            const closeBtn = el.querySelector("#close_kano_new_ota_toast_btn")
            const forceUpdateTitle = el.querySelector("#force_update_title")

            if (forceUpdateTitle) {
                forceUpdateTitle.style.display = res.isForceUpdate ? "" : "none"
            }

            if (confirmBtn) {
                let debounceTimer = null
                confirmBtn.onclick = () => {
                    close()
                    clearTimeout(debounceTimer)
                    debounceTimer = setTimeout(() => {
                        checkUpdateAction()
                    }, 500);
                }
            }
            if (closeBtn) {
                let times = 7
                let interval = setInterval(() => {
                    closeBtn.textContent = `${t("cancel_btn")}(${times--})`
                    if (times < 0) {
                        clearInterval(interval)
                        // 倒计时到底自动关: 不算 dismiss, 不写 localStorage
                        close()
                    }
                }, 1000);
                closeBtn.onclick = () => {
                    // 用户主动点取消才算 dismiss; 强制更新不能 dismiss
                    if (!res.isForceUpdate) setDismissedOTA(String(res.text || ''))
                    clearInterval(interval)
                    close()
                }
            }
        })
    }, 100);


    //初始化短信转发表单
    const initSmsForward = async (needSwitch = true, method = undefined) => {
        //判断是SMTP还是CURL转发
        if (!method) {
            const { sms_forward_method } = await (await fetchWithTimeout(`${KANO_baseURL}/sms_forward_method`, {
                method: 'GET',
                headers: common_headers
            })).json()
            method = sms_forward_method
        }
        if (method.toLowerCase() == 'smtp') {
            //获取模态框数据
            const data = await (await fetch(`${KANO_baseURL}/sms_forward_mail`, {
                method: 'GET',
                headers: common_headers
            })).json()
            const { smtp_host, smtp_port, smtp_username, smtp_password, smtp_to, forward_dev_info } = data
            const smtpHostEl = document.querySelector('#smtp_host')
            const smtpPortEl = document.querySelector('#smtp_port')
            const smtpToEl = document.querySelector('#smtp_to')
            const smtpUsernameEl = document.querySelector('#smtp_username')
            const smtpPasswordEl = document.querySelector('#smtp_password')
            const forwardDevInfoEl = document.querySelector('#smsForwardForm input[name="forward_dev_info"]')
            forwardDevInfoEl.checked = forward_dev_info == "1"
            smtpHostEl.value = smtp_host || ''
            smtpPortEl.value = smtp_port || ''
            smtpUsernameEl.value = smtp_username || ''
            smtpPasswordEl.value = smtp_password || ''
            smtpToEl.value = smtp_to || ''
            needSwitch && switchSmsForwardMethodTab({ target: document.querySelector('#smtp_btn') })
        } else if (method.toLowerCase() == 'curl') {
            //获取模态框数据
            const data = await (await fetch(`${KANO_baseURL}/sms_forward_curl`, {
                method: 'GET',
                headers: common_headers
            })).json()
            const { curl_text } = data
            const curlTextEl = document.querySelector('#curl_text')
            curlTextEl.value = curl_text || ''
            needSwitch && switchSmsForwardMethodTab({ target: document.querySelector('#curl_btn') })
        } else if (method.toLowerCase() == 'dingtalk') {
            //获取模态框数据
            const data = await (await fetch(`${KANO_baseURL}/sms_forward_dingtalk`, {
                method: 'GET',
                headers: common_headers
            })).json()
            const { webhook_url, secret, forward_dev_info } = data
            const webhookEl = document.querySelector('#dingtalk_webhook')
            const secretEl = document.querySelector('#dingtalk_secret')
            const forwardDevInfoEl = document.querySelector('#smsForwardDingTalkForm input[name="forward_dev_info"]')
            forwardDevInfoEl.checked = forward_dev_info == "1"
            webhookEl.value = webhook_url || ''
            secretEl.value = secret || ''
            needSwitch && switchSmsForwardMethodTab({ target: document.querySelector('#dingtalk_btn') })
        } else if (method.toLowerCase() == 'sms') {
            //获取模态框数据
            const data = await (await fetch(`${KANO_baseURL}/sms_forward_sms`, {
                method: 'GET',
                headers: common_headers
            })).json()
            const { sms_to_phone, forward_dev_info } = data
            const phoneEl = document.querySelector('#sms_to_phone')
            const forwardDevInfoEl = document.querySelector('#smsForwardSmsForm input[name="forward_dev_info"]')
            if (phoneEl) phoneEl.value = sms_to_phone || ''
            if (forwardDevInfoEl) forwardDevInfoEl.checked = forward_dev_info == "1"
            needSwitch && switchSmsForwardMethodTab({ target: document.querySelector('#sms_btn') })
        } else {
            needSwitch && switchSmsForwardMethodTab({ target: document.querySelector('#smtp_btn') })
        }
    }

    //初始化短信转发开关
    const initSmsForwardSwitch = async () => {
        const { enabled } = await (await fetch(`${KANO_baseURL}/sms_forward_enabled`, {
            method: 'GET',
            headers: common_headers
        })).json()
        const collapse_smsforward = document.querySelector('#collapse_smsforward')
        if (!collapse_smsforward) {
            localStorage.setItem('collapse_smsforward', enabled == "1" ? 'open' : 'close')
            return
        }
        if (collapse_smsforward.dataset.name == 'open' && enabled != "1") {
            collapse_smsforward.dataset.name = 'close'
        } else if (collapse_smsforward.dataset.name == 'close' && enabled == "1") {
            collapse_smsforward.dataset.name = 'open'
        }
    }

    //切换短信转发方式
    const switchSmsForwardMethod = (method) => {
        const forms = {
            smtp: document.querySelector('#smsForwardForm'),
            curl: document.querySelector('#smsForwardCurlForm'),
            dingtalk: document.querySelector('#smsForwardDingTalkForm'),
            sms: document.querySelector('#smsForwardSmsForm'),
        }
        const m = method.toLowerCase()
        const show = forms[m] ? m : 'smtp'
        Object.keys(forms).forEach((k) => {
            if (forms[k]) forms[k].style.display = (k === show) ? 'block' : 'none'
        })
        initSmsForward(false, method)
        return m
    }

    // 短信转发-电源转发开关
    const collapse_smsforward_power_status_btn = document.querySelector('#collapse_smsforward_power_status_btn')
    const collapse_smsforward_power_status_btn_component = createSwitch({
        value: false,
        onChange: async (checked) => {
            if (checked != undefined) {
                try {
                    await (await fetch(`${KANO_baseURL}/power_status_forward_enabled?enable=${checked ? "1" : "0"}`, {
                        method: 'post',
                        headers: {
                            ...common_headers,
                            'Content-Type': 'application/json'
                        }
                    })).json()
                    createToast(`${t('power_status_forward')} ${checked ? t('enabled') : t('disabled')}`, 'green')
                } catch (e) {
                    createToast(t('toast_oprate_failed'), 'red')
                }
            }
        }
    })
    if (collapse_smsforward_power_status_btn && collapse_smsforward_power_status_btn_component) {
        collapse_smsforward_power_status_btn.appendChild(collapse_smsforward_power_status_btn_component)
    }

    //初始化短信转发模态框
    const initSmsForwardModal = async () => {
        const btn = document.querySelector('#smsForward')
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        btn.style.backgroundColor = 'var(--dark-btn-color)'
        btn.onclick = async () => {
            initSmsForward()
            initSmsForwardSwitch().then(async () => {
                showModal('#smsForwardModal')
                if (collapse_smsforward_power_status_btn_component) {
                    try {
                        const { enabled } = await (await fetch(`${KANO_baseURL}/power_status_forward_enabled`, {
                            method: 'GET',
                            headers: common_headers
                        })).json()
                        collapse_smsforward_power_status_btn_component.update(enabled == "1")
                    } catch (e) {
                        console.error("power_status_forward_enabled request failed", e)
                    }
                }
            })
        }
    }
    initSmsForwardModal()

    const handleSmsForwardForm = async (e) => {
        e.preventDefault()
        const form = e.target
        const formData = new FormData(form);
        const smtp_host = formData.get('smtp_host')
        const smtp_port = formData.get('smtp_port')
        const smtp_to = formData.get('smtp_to')
        const smtp_username = formData.get('smtp_username')
        const smtp_password = formData.get('smtp_password')
        const forward_dev_info = formData.get('forward_dev_info') != null


        if (!smtp_host || smtp_host.trim() == '') return createToast(t('toast_please_input_smtp_host'), 'red')
        if (!smtp_port || smtp_port.trim() == '') return createToast(t('toast_please_input_smtp_port'), 'red')
        if (!smtp_username || smtp_username.trim() == '') return createToast(t('toast_please_input_smtp_username'), 'red')
        if (!smtp_password || smtp_password.trim() == '') return createToast(t('toast_please_input_smtp_pwd'), 'red')
        if (!smtp_to || smtp_to.trim() == '') return createToast(t('toast_please_input_smtp_receive'), 'red')

        //请求
        try {
            const res = await (await fetch(`${KANO_baseURL}/sms_forward_mail`, {
                method: 'POST',
                headers: {
                    ...common_headers,
                    'Content-Type': 'application/json'
                },
                body: JSON.stringify({
                    smtp_host: smtp_host.trim(),
                    smtp_port: smtp_port.trim(),
                    smtp_username: smtp_username.trim(),
                    smtp_password: smtp_password.trim(),
                    smtp_to: smtp_to.trim(),
                    forward_dev_info: forward_dev_info ? "1" : "0"
                })
            })).json()
            if (res.result == 'success') {
                createToast(t('toast_smtp_test_mail'), 'green')
                // form.reset()
                // closeModal('#smsForwardModal')
            } else {
                if (res.error) {
                    createToast(res.error, 'red')
                } else {
                    createToast(t('toast_set_failed'), 'red')
                }
            }
        }
        catch (e) {
            createToast(t('toast_request_failed'), 'red')
            return
        }
    }

    const handleSmsForwardCurlForm = async (e) => {
        e.preventDefault()
        const form = e.target
        const formData = new FormData(form);
        const curl_text = formData.get('curl_text')

        if (!curl_text || curl_text.trim() == '') return createToast(t('toast_please_input_curl'), 'red')

        //请求
        try {
            const res = await (await fetch(`${KANO_baseURL}/sms_forward_curl`, {
                method: 'POST',
                headers: {
                    ...common_headers,
                    'Content-Type': 'application/json;charset=UTF-8'
                },
                body: JSON.stringify({
                    curl_text: curl_text.trim(),
                })
            })).json()
            if (res.result == 'success') {
                createToast(t('toast_curl_test_msg'), 'green')
                // form.reset()
                // closeModal('#smsForwardModal')
            } else {
                if (res.error) {
                    createToast(res.error, 'red')
                } else {
                    createToast(t('toast_set_failed'), 'red')
                }
            }
        }
        catch (e) {
            createToast(t('toast_request_failed'), 'red')
            return
        }
    }

    const handleSmsForwardDingTalkForm = async (e) => {
        console.log('钉钉表单提交事件触发')
        e.preventDefault()
        const form = e.target
        const formData = new FormData(form);
        const webhook_url = formData.get('dingtalk_webhook')
        const secret = formData.get('dingtalk_secret')
        const forward_dev_info = formData.get('forward_dev_info') != null


        console.log('钉钉表单数据:', { webhook_url, secret, forward_dev_info })

        if (!webhook_url || webhook_url.trim() == '') return createToast(t('no_dingtalk_url'), 'red')

        //请求
        try {
            const res = await (await fetch(`${KANO_baseURL}/sms_forward_dingtalk`, {
                method: 'POST',
                headers: {
                    ...common_headers,
                    'Content-Type': 'application/json;charset=UTF-8'
                },
                body: JSON.stringify({
                    webhook_url: webhook_url.trim(),
                    secret: secret.trim(),
                    forward_dev_info: forward_dev_info ? "1" : "0"
                })
            })).json()
            if (res.result == 'success') {
                // 后端已同步发出含「内容/来自/时间」的测试短信；若群里只有设备信息块，请检查是否开了「转发设备信息」计划任务或关键词过滤
                createToast(t('dingtalk_test_msg_success'), 'green', 4000)
            } else {
                if (res.error) {
                    createToast(res.error, 'red', 6000)
                } else {
                    createToast(t('toast_set_failed'), 'red')
                }
            }
        }
        catch (e) {
            createToast(t('toast_request_failed'), 'red')
            return
        }
    }

    //转发到手机号(短信)表单提交
    const handleSmsForwardSmsForm = async (e) => {
        e.preventDefault()
        const form = e.target
        const formData = new FormData(form)
        const sms_to_phone = (formData.get('sms_to_phone') || '').trim()
        const forward_dev_info = formData.get('forward_dev_info') != null
        if (!sms_to_phone) return createToast(t('no_sms_phone'), 'red')
        try {
            const res = await (await fetch(`${KANO_baseURL}/sms_forward_sms`, {
                method: 'POST',
                headers: {
                    ...common_headers,
                    'Content-Type': 'application/json;charset=UTF-8'
                },
                body: JSON.stringify({
                    sms_to_phone,
                    forward_dev_info: forward_dev_info ? "1" : "0"
                })
            })).json()
            if (res.result == 'success') {
                createToast(t('sms_forward_test_sent'), 'green')
            } else {
                createToast(res.error || t('toast_set_failed'), 'red')
            }
        } catch (e) {
            createToast(t('toast_request_failed'), 'red')
        }
    }

    //切换转发方式
    const switchSmsForwardMethodTab = (e) => {
        const target = e.target
        if (target.tagName != 'BUTTON') return
        const children = target.parentNode?.children
        if (!children) return
        Array.from(children).forEach((item) => {
            if (item != target) {
                item.classList.remove('active')
            }
        })
        target.classList.add('active')
        const method = target.dataset.method
        switchSmsForwardMethod(method)
    }

    // 配置观察器_短信转发开关
    collapseGen("#collapse_smsforward_btn", "#collapse_smsforward", "collapse_smsforward", async (status) => {
        let enabled = undefined
        status == 'open' ? enabled = '1' : enabled = '0'
        if (enabled != undefined) {
            try {
                //开启总开关
                await (await fetch(`${KANO_baseURL}/sms_forward_enabled?enable=${enabled}`, {
                    method: 'post',
                    headers: {
                        ...common_headers,
                        'Content-Type': 'application/json'
                    }
                })).json()
                createToast(`${t('sms_forward')} ${status == 'open' ? t('enabled') : t('disabled')}`, 'green')
            } catch (e) {
                createToast(t('toast_oprate_failed'), 'red')
            }
        }
    })

    //别名设置
    let click_count_nickname = 1
    let nickname_timer = null
    const nicknameSettingClick = () => {
        nickname_timer && clearTimeout(nickname_timer)
        nickname_timer = setTimeout(() => {
            click_count_nickname = 1
        }, 1999)
        click_count_nickname++
        if (click_count_nickname <= 2) {
            return
        }
        click_count_nickname = 1
        openNicknameSetting()
    }

    const openNicknameSetting = async () => {
        try {
            //获取数据
            const { nickname, model } = await (await fetch(`${KANO_baseURL}/version_info`, {
                method: 'GET',
                headers: common_headers
            })).json()


            const { el, close } = createFixedToast('kano_nickname_set_toast', `
            <div style="pointer-events:all;width:80vw;max-width:400px">
            <div class="title" style="margin:0" data-i18n="forward_nickname_setting_btn">${t('forward_nickname_setting_btn')}</div>
            <input maxlength="255" id="kano_nickname_set_phone_list" class="input" style="padding:6px;margin:10px 0 5px 0;width: 100%;box-sizing: border-box;" placeholder="${friendlyModelName(model)}">
            <div style="display:flex;gap:10px">
                <button id="confirm_nickname_set_setting_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="submit_btn">${t("submit_btn")}</button>
                <button id="close_nickname_set_setting_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="cancel_btn">${t("cancel_btn")}</button>
            </div>
            </div>
            `)
            const confirmBtn = el.querySelector("#confirm_nickname_set_setting_btn")
            const closeBtn = el.querySelector("#close_nickname_set_setting_btn")
            const nickNameEl = el.querySelector('#kano_nickname_set_phone_list')

            if (nickNameEl) {
                nickNameEl.value = nickname || ''
            }

            if (confirmBtn) {
                confirmBtn.onclick = async () => {
                    //提交
                    try {
                        const nickName = nickNameEl.value.trim()
                        const res = await (await fetch(`${KANO_baseURL}/set_nickname`, {
                            method: 'post',
                            body: JSON.stringify({
                                nickname: nickName
                            }),
                            headers: {
                                ...common_headers,
                                'Content-Type': 'application/json'
                            }
                        })).json()
                        if (!res.result && res.error) {
                            throw new Error(res.error)
                        }
                        if (res.result && res.result == 'success') {
                            createToast(t('toast_save_success'), 'pink')
                            loadTitle()
                        }
                    } catch (e) {
                        createToast(t('toast_save_failed'), 'red')
                    }
                    close()
                }
            }
            if (closeBtn) {
                closeBtn.onclick = () => {
                    close()
                }
            }
            showModal("#" + el.id)
        } catch (e) {
            createToast(t('client_mgmt_fetch_error'), 'red')
            console.error(e)
        }
    }
    const nicknameSettingBtn = document.querySelector('#forward_nickname_setting_btn')
    if (nicknameSettingBtn) {
        nicknameSettingBtn.onclick = openNicknameSetting
    }

    //短信转发规则设置
    const forwardMethodSettingBtn = document.querySelector('#forward_method_setting_btn')
    if (forwardMethodSettingBtn) {
        forwardMethodSettingBtn.onclick = async () => {
            try {
                //获取数据
                const { keywords, phone } = await (await fetch(`${KANO_baseURL}/sms_forward_blacklist`, {
                    method: 'GET',
                    headers: common_headers
                })).json()

                const { el, close } = createFixedToast('kano_sms_forward_rules_toast', `
            <div style="pointer-events:all;width:80vw;max-width:400px">
            <div class="title" style="margin:0" data-i18n="kano_sms_forward_rules_toast_title">${t('kano_sms_forward_rules_toast_title')}</div>
            <p class="title" style="margin-top:10px" data-i18n="phone_black_list">${t('phone_black_list')}</p>
            <textarea id="kano_sms_forward_rules_phone_list" style="width: 100%;box-sizing: border-box;min-height: 5em;" data-i18n-placeholder="phone_black_list_placeholder" placeholder="${t('phone_black_list_placeholder')}"></textarea>
            <p class="title" style="margin-top:10px" data-i18n="keyword_black_list">${t('keyword_black_list')}</p>
            <textarea id="kano_sms_forward_rules_keywords_list" style="width: 100%;box-sizing: border-box;min-height: 6em;" data-i18n-placeholder="keyword_black_list_placeholder" placeholder="${t('keyword_black_list_placeholder')}"></textarea>
            <div style="display:flex;gap:10px">
                <button id="confirm_forward_method_setting_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="submit_btn">${t("submit_btn")}</button>
                <button id="close_forward_method_setting_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="cancel_btn">${t("cancel_btn")}</button>
            </div>
            </div>
            `)
                const confirmBtn = el.querySelector("#confirm_forward_method_setting_btn")
                const closeBtn = el.querySelector("#close_forward_method_setting_btn")
                const phoneListEl = el.querySelector('#kano_sms_forward_rules_phone_list')
                const keywordsListEl = el.querySelector('#kano_sms_forward_rules_keywords_list')

                if (phoneListEl) {
                    phoneListEl.value = phone
                }

                if (keywordsListEl) {
                    keywordsListEl.value = keywords
                }

                if (confirmBtn) {
                    confirmBtn.onclick = async () => {
                        //提交
                        try {
                            if (!/^[0-9\n]*$/.test(phoneListEl.value.trim())) {
                                return createToast(t('phone_param_is_invalid'), 'pink');
                            }
                            const phoneList = phoneListEl.value.trim().split('\n')
                            const keywordsList = keywordsListEl.value.trim().split('\n')
                            const res = await (await fetch(`${KANO_baseURL}/sms_forward_blacklist`, {
                                method: 'post',
                                body: JSON.stringify({
                                    keywords: keywordsList.join('\n'),
                                    phone: phoneList.join('\n')
                                }),
                                headers: {
                                    ...common_headers,
                                    'Content-Type': 'application/json'
                                }
                            })).json()
                            if (!res.result && res.error) {
                                throw new Error(res.error)
                            }
                            if (res.result && res.result == 'success') {
                                createToast(t('toast_save_success'), 'pink')
                            }
                        } catch (e) {
                            createToast(t('toast_save_failed'), 'red')
                        }
                        close()
                    }
                }
                if (closeBtn) {
                    closeBtn.onclick = () => {
                        close()
                    }
                }
                showModal("#" + el.id)
            } catch (e) {
                createToast(t('client_mgmt_fetch_error'), 'red')
                console.error(e)
            }
        }
    }

    // OP
    const OP = (e) => {
        e.preventDefault()
        createToast(t('egg'), 'pink')
        closeModal('#TTYDModal')
        const TTYD = document.querySelector('#TTYD')
        if (!TTYD) return
        const title = TTYD.querySelector('.title strong')
        title && (title.innerHTML = "?")
        const list = TTYD.querySelector('.deviceList')
        list.innerHTML = `
        <li style = "padding:10px">
                    <iframe src="https://cg.163.com/#/mobile" style="border:none;padding:0;margin:0;width:100%;height:600px;border-radius: 10px;overflow: hidden;opacity: 1;"></iframe>
        </li > `
    }

    //内网设置
    const initLANSettings = async () => {
        const btn = document.querySelector('#LANManagement')
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        btn.style.backgroundColor = 'var(--dark-btn-color)'
        btn.onclick = async () => {
            //获取当前局域网设置
            try {
                const res = await getData(new URLSearchParams({
                    cmd: 'lan_ipaddr,lan_netmask,mac_address,dhcpEnabled,dhcpStart,dhcpEnd,dhcpLease_hour,mtu,tcp_mss'
                }))
                if (res) {
                    const { lan_ipaddr, lan_netmask, dhcpEnabled, dhcpStart, dhcpEnd, dhcpLease_hour } = res
                    const form = document.querySelector('#LANManagementForm')
                    form.querySelector('input[name="lanIp"]').value = lan_ipaddr || ''
                    form.querySelector('input[name="lanNetmask"]').value = lan_netmask || ''
                    form.querySelector('input[name="dhcpStart"]').value = dhcpStart || ''
                    form.querySelector('input[name="dhcpEnd"]').value = dhcpEnd || ''
                    form.querySelector('input[name="dhcpLease"]').value = (dhcpLease_hour || '').replace('h', '') || ''
                    form.querySelector('input[name="lanDhcpType"]').value = dhcpEnabled == '1' ? 'SERVER' : 'DISABLE'
                    // 设置开关状态
                    const collapse_dhcp = document.querySelector('#collapse_dhcp')
                    if (collapse_dhcp.dataset.name == 'open' && dhcpEnabled != '1') {
                        collapse_dhcp.dataset.name = 'close'
                    } else if (collapse_dhcp.dataset.name == 'close' && dhcpEnabled == '1') {
                        collapse_dhcp.dataset.name = 'open'
                    }

                } else {
                    createToast(t('toast_get_lan_setting_failed'), 'red')
                }
            } catch (e) {
                createToast(t('toast_get_lan_setting_failed'), 'red')
            }
            showModal('#LANManagementModal')
        }
    }
    initLANSettings()

    const onLANModalSubmit = async (e) => {
        e.preventDefault();
        try {
            const cookie = await login()
            if (!cookie) {
                createToast(t('toast_login_failed_check_network_and_pwd'), 'red')
                return null
            }

            const form = e.target; // 获取表单
            const formData = new FormData(form);

            let data = {
                lanIp: '192.168.0.1',
                lanNetmask: '255.255.255.0',
                lanDhcpType: 'DISABLE',
                dhcpStart: '',
                dhcpEnd: '',
                dhcpLease: '',
                dhcp_reboot_flag: '1',
                mac_ip_reset: '0',
            }

            // dhcp开关
            const lanDhcpType = formData.get('lanDhcpType') === 'SERVER';
            if (lanDhcpType) {
                data.lanDhcpType = 'SERVER';
                data.mac_ip_reset = '1';
            } else {
                data.lanDhcpType = 'DISABLE';
                data.mac_ip_reset = '0';
            }

            for (const [key, value] of formData.entries()) {
                const val = value.trim();
                switch (key) {
                    case 'lanIp':
                        if (!val || !isValidIP(val)) return createToast(t('toast_please_input_correct_lanIP'), 'red');
                        data[key] = val;
                        break;
                    case 'lanNetmask':
                        if (!val || !isValidSubnetMask(val)) return createToast(t('toast_please_input_correct_subnet_mask'), 'red');
                        data[key] = val;
                        break;
                    case 'dhcpStart': {
                        if (data.lanDhcpType == 'DISABLE') break
                        if (!val || !isValidIP(val)) return createToast(t('toast_please_input_correct_start_ip'), 'red');
                        const lanIp = formData.get('lanIp')?.trim();
                        const netmask = formData.get('lanNetmask')?.trim();
                        if (!isSameSubnet(val, lanIp, netmask)) {
                            return createToast('DHCP ' + t('toast_start_ip_not_include'), 'red');
                        }

                        if (ipToInt(val) <= ipToInt(lanIp)) {
                            return createToast('DHCP ' + t('toast_start_ip_should_bigger_than_lanIP'), 'red');
                        }
                        data[key] = val;
                        break;
                    }
                    case 'dhcpEnd': {
                        if (data.lanDhcpType == 'DISABLE') break
                        if (!val || !isValidIP(val)) return createToast(t('toast_invalid_end_ip'), 'red');
                        const start = formData.get('dhcpStart')?.trim();
                        const lanIp = formData.get('lanIp')?.trim();
                        const netmask = formData.get('lanNetmask')?.trim();

                        if (!isSameSubnet(val, lanIp, netmask)) {
                            return createToast('DHCP ' + t('toast_end_ip_not_in_subnet'), 'red');
                        }

                        if (start === val) return createToast(t('toast_start_equals_end_ip'), 'red');
                        if (ipToInt(start) > ipToInt(val)) return createToast(t('toast_start_greater_than_end_ip'), 'red');
                        data[key] = val;
                        break;
                    }
                    case 'dhcpLease':
                        if (data.lanDhcpType == 'DISABLE') break
                        if (Number(val) <= 0) return createToast(t('toast_invalid_lease_time'), 'red');
                        data[key] = val;
                        break;
                    default:
                        break;
                }
            }

            const lanIp = formData.get('lanIp')?.trim();
            const netmask = formData.get('lanNetmask')?.trim();
            if (isValidIP(lanIp) && isValidSubnetMask(netmask)) {
                const dhcpStart = formData.get('dhcpStart')?.trim();
                const dhcpEnd = formData.get('dhcpEnd')?.trim();
                const networkAddr = getNetworkAddress(lanIp, netmask);
                const broadcastAddr = getBroadcastAddress(lanIp, netmask);

                // 网关 IP 不能是网络地址或广播地址
                if (lanIp === networkAddr || lanIp === broadcastAddr) {
                    return createToast(t('toast_gateway_is_network_or_broadcast'), 'red');
                }

                // DHCP 起始或结束地址不能是网络地址或广播地址
                if (dhcpStart === networkAddr || dhcpStart === broadcastAddr) {
                    return createToast('DHCP ' + t('toast_start_ip_is_network_or_broadcast'), 'red');
                }

                if (dhcpEnd === networkAddr || dhcpEnd === broadcastAddr) {
                    return createToast('DHCP ' + t('toast_end_ip_is_network_or_broadcast'), 'red');
                }

                // 网关地址不能落在 DHCP 分配范围内
                const lanInt = ipToInt(lanIp);
                const startInt = ipToInt(dhcpStart);
                const endInt = ipToInt(dhcpEnd);
                if (lanInt >= startInt && lanInt <= endInt) {
                    return createToast(t('toast_gateway_in_dhcp_range'), 'red');
                }
            }

            const res = await (await postData(cookie, {
                goformId: 'DHCP_SETTING',
                ...data
            })).json()

            if (res.result == 'success') {
                createToast(t('toast_set_success_reboot'), 'green')
                closeModal('#LANManagementModal')
                setTimeout(() => {
                    //循环等待
                    let newURL = 'http://' + data.lanIp + ':2333'
                    window.location.href = newURL
                }, 30000);
            } else {
                throw t('toast_set_failed')
            }
        }
        catch (e) {
            console.error(e.message)
            // createToast(e.message)
        }
    }

    collapseGen("#collapse_dhcp_switch", "#collapse_dhcp", null, async (status) => {
        const enableDHCP = document.querySelector('#enableDHCP')
        if (!enableDHCP) return
        enableDHCP.value = status == 'open' ? "SERVER" : "DISABLE"
    })

    //设备监控
    collapseGen("#collapse_device_mon_btn", "#collapse_device_mon", 'collapse_device_mon', async (status) => {
    })

    //改变刷新频率
    const changeRefreshRate = (e) => {
        const value = e.target.value
        if (value) {
            stopRefresh()
            REFRESH_TIME = value
            startRefresh()
            createToast(t('toast_current_refresh_rate') + "：" + (value / 1000).toFixed(2) + "S")
            //保存
            localStorage.setItem("refreshRate", value)
        }
    }
    window.changeRefreshRate = changeRefreshRate

    //定时任务管理
    const clearAddTaskForm = () => {
        const form = document.querySelector('#AddTaskForm')
        form.id.value = '' // 清空ID
        form.id.disabled = false // 允许修改 ID
        form.date_time.value = '' // 清空时间
        form.repeatDaily.checked = false // 清空复选框
        form.action.value = '' // 清空动作参数
    }
    const setAddTaskForm = (task) => {
        const form = document.querySelector('#AddTaskForm')
        form.id.value = task.id
        form.id.disabled = true
        form.date_time.value = task.time
        form.repeatDaily.checked = task.repeatDaily
        form.action.value = JSON.stringify(task.actionMap || {}, null, 2)
    }

    const initScheduledTask = async () => {
        const btn = document.querySelector('#ScheduledTaskManagement')
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        btn.style.backgroundColor = 'var(--dark-btn-color)'
        btn.onclick = async () => {
            showModal('#ScheduledTasksModal')
            handleInitialScheduledTasks()
        }
    }
    initScheduledTask()

    function appendTaskToList(task) {
        const SCHEDULED_TASK_LIST = document.querySelector('#SCHEDULED_TASK_LIST')
        const li = document.createElement('li')
        li.style.marginBottom = '10px'
        li.style.padding = '0 10px'
        li.style.boxSizing = 'border-box'
        li.style.width = '100%'
        li.style.overflow = 'hidden'

        li.innerHTML = `
    <div style="background: none;display: flex;width: 100%;margin-top: 10px;overflow: auto;" class="card-item">
      <div style="flex:1;margin-right: 10px;">
        <p><span>${t('task_name_label')}</span><span>${task.id}</span></p>
        <p><span>${t('trigger_time_label')}</span><span>${task.time}</span></p>
        <p><span>${t('last_exe')}</span><span>${task.lastRunTimestamp ? (new Date(task.lastRunTimestamp).toLocaleString('zh-cn').replaceAll('/', '-')) : t('not_exec')}${task.hasTriggered ? `（${t('exec_ed')}）` : ""}</span></p>
        <p><span>${t('repeat_daily_label')}</span><span>${task.repeatDaily ? t('yes') : t('no')}</span></p>
        <p><span>${t('action_param')}:</span></p>
        <p class="text_Area"></p>
      </div>
    </div>
    <div style="padding-bottom:10px;text-align: right;">
      <button class="btn editBtn" style="margin: 2px;padding: 4px 6px;" onclick="editTask('${task.id}')">${t('edit')}</button>
      <button class="btn deleteBtn" style="margin: 2px;padding: 4px 6px;">${t('delete')}</button>
    </div>
  `

        const textarea = document.createElement('textarea')
        textarea.disabled = true
        textarea.style.width = '100%'
        textarea.style.fontSize = '12px'
        textarea.style.padding = '6px'
        textarea.rows = 6
        textarea.value = JSON.stringify(task.actionMap || {}, null, 2)
        li.querySelector('.text_Area').appendChild(textarea)

        let timer = null
        let counter = 0
        // 删除功能
        li.querySelector('.deleteBtn').onclick = async () => {
            timer && clearTimeout(timer)
            timer = setTimeout(() => {
                li.querySelector('.deleteBtn').innerHTML = t('delete')
                counter = 0
            }, 1000)
            li.querySelector('.deleteBtn').innerHTML = t('are_you_conform')
            counter += 1
            if (counter >= 2) {
                try {
                    const res = await fetchWithTimeout(`${KANO_baseURL}/remove_task`, {
                        method: 'POST',
                        headers: {
                            ...common_headers,
                            'Content-Type': 'application/json'
                        },
                        body: JSON.stringify({ id: task.id })
                    })
                    const json = await res.json()
                    if (json.result === 'removed') {
                        createToast(t('toast_delete_success'), 'green')
                        handleInitialScheduledTasks()
                    } else {
                        createToast(t('toast_delete_failed'), 'red')
                    }
                } catch (e) {
                    console.error(e)
                    createToast(t('toast_opration_failed_network'), 'red')
                }
            }
        }

        SCHEDULED_TASK_LIST.appendChild(li)
    }

    const handleInitialScheduledTasks = async () => {
        const SCHEDULED_TASK_LIST = document.querySelector('#SCHEDULED_TASK_LIST')
        SCHEDULED_TASK_LIST.innerHTML = `<li style="backdrop-filter: none;padding-top: 15px;background:transparent;">
            <strong class="green" style="background:transparent;margin: 10px auto;margin-top: 0; display: flex;flex-direction: column;padding: 40px;">
                <span style="font-size: 50px;" class="spin">🌀</span>
                <span style="font-size: 16px;padding-top: 10px;">loading...</span>
            </strong>
        </li>`
        try {
            const res = await (await fetchWithTimeout(`${KANO_baseURL}/list_tasks`, {
                method: 'GET',
                headers: common_headers
            })).json()
            if (res && res.tasks && res.tasks.length > 0) {
                SCHEDULED_TASK_LIST.innerHTML = ''
                //倒转
                res.tasks.reverse().forEach((task) => {
                    appendTaskToList(task)
                })
            } else {
                SCHEDULED_TASK_LIST.innerHTML = `<li style="padding:10px">${t('no_scheduled_tasks')}</li>`
            }
        }
        catch (e) {
            console.error(e)
            createToast(t('load_scheduled_task_failed_network'), 'red')
            SCHEDULED_TASK_LIST.innerHTML = ''
            return
        }
    }

    //添加定时任务
    const handleSubmitTask = async (e) => {
        e.preventDefault()
        const form = e.target
        const data = {
            id: form.id.value.trim(),
            time: form.date_time.value.trim(),
            repeatDaily: form.repeatDaily.checked,
            action: {}
        }

        try {
            data.action = form.action.value.trim()
                ? JSON.parse(form.action.value.trim())
                : {}
        } catch (e) {
            return createToast(t('toast_is_not_valid_json'), 'red')
        }

        try {
            const res = await fetchWithTimeout(`${KANO_baseURL}/add_task`, {
                method: 'POST',
                headers: {
                    ...common_headers,
                    'Content-Type': 'application/json'
                },
                body: JSON.stringify(data)
            })

            const json = await res.json()
            if (json.result === 'success') {
                createToast(t('toast_save_success'), 'green')
                closeModal('#AddTaskModal', 300, () => {
                    showModal("#ScheduledTasksModal")
                })
                handleInitialScheduledTasks()

                //清除字段
                form.id.value = ''
                form.date_time.value = ''
                form.repeatDaily.checked = false
                form.action.value = ''
            } else {
                createToast(t('toast_add_failed'), 'red')
            }
        } catch (e) {
            console.error(e)
            createToast(t('toast_network_error'), 'red')
        }
    }

    const addTask = () => {
        clearAddTaskForm()
        showModal('#AddTaskModal')
    }

    const refreshTask = () => {
        handleInitialScheduledTasks()
    }

    const editTask = (id) => {
        closeModal("#ScheduledTasksModal", 300, async () => {
            clearAddTaskForm()
            const form = document.querySelector('#AddTaskForm')
            form.id.value = id
            //拿取最新数据
            try {
                const res = await fetchWithTimeout(`${KANO_baseURL}/get_task?id=${id}`, {
                    headers: {
                        ...common_headers,
                        'Content-Type': 'application/json'
                    },
                })
                const json = await res.json()
                //预填充表单
                setAddTaskForm(json)
                form.id.disabled = true // 禁止修改 ID
                setTimeout(() => {
                    showModal('#AddTaskModal')
                }, 100);
            } catch (e) {
                console.error(e)
                createToast(t('toast_request_error'), 'red')
            }
        })
    }

    const closeAddTask = () => {
        closeModal('#AddTaskModal', 300, () => {
            showModal("#ScheduledTasksModal")
            clearAddTaskForm()
        })
    }

    const fillAction = async (e, actionName) => {
        e.preventDefault()
        //动作列表
        const actionList = {
            "转发设备信息": {
                "kano_do_sms_forward_action": "1"
            },
            "发送短信": {
                "goformId": "SEND_SMS",
                "Number": t("phone_number"),
                "MessageBody": `"${t("sms_content")}"`
            },
            "NFC": {
                goformId: 'WIFI_NFC_SET',
                web_wifi_nfc_switch: '1',
                web_wifi_nfc_flag: '2'
            },
            "网络漫游": {
                goformId: 'SET_CONNECTION_MODE',
                ConnectionMode: "auto_dial",
                roam_setting_option: `${t('on_or_off_prompt')}`,
                dial_roam_setting_option: `${t('on_or_off_prompt')}`
            },
            "USB调试": {
                goformId: 'USB_PORT_SETTING',
                usb_port_switch: '1'
            },
            "打开数据": {
                goformId: 'CONNECT_NETWORK',
            },
            "关闭数据": {
                goformId: 'DISCONNECT_NETWORK',
            },
            "关闭WIFI": {
                goformId: 'switchWiFiModule',
                SwitchOption: 0
            },
            "开启WIFI(5G)": {
                goformId: 'switchWiFiChip',
                ChipEnum: 'chip2',
                GuestEnable: 0
            },
            "开启WIFI(2.4G)": {
                goformId: 'switchWiFiChip',
                ChipEnum: 'chip1',
                GuestEnable: 0
            },
            "5G/4G/3G": {
                goformId: 'SET_BEARER_PREFERENCE',
                BearerPreference: 'WL_AND_5G'
            },
            "5G NSA": {
                goformId: 'SET_BEARER_PREFERENCE',
                BearerPreference: 'LTE_AND_5G'
            },
            "5G SA": {
                goformId: 'SET_BEARER_PREFERENCE',
                BearerPreference: 'Only_5G'
            },
            "仅4G": {
                goformId: 'SET_BEARER_PREFERENCE',
                BearerPreference: 'Only_LTE'
            },
            "关机": {
                goformId: 'SHUTDOWN_DEVICE'
            },
            "重启": {
                goformId: 'REBOOT_DEVICE'
            },
            "解锁基站": {
                goformId: 'UNLOCK_ALL_CELL'
            },
            "锁基站": {
                goformId: 'CELL_LOCK',
                pci: "912",
                earfcn: "504990",
                rat: `${t('cell_lock_prompt')}`
            },
            "切SIM卡1": {
                goformId: 'SET_SIM_SLOT',
                sim_slot: 0
            },
            "切SIM卡2": {
                goformId: 'SET_SIM_SLOT',
                sim_slot: 1
            }
        }
        const taskAction = document.querySelector('#taskAction')
        if (!taskAction) return
        const action = actionList[actionName]
        if (action) {
            if (actionName == "发送短信") {
                if (!action.MessageBody) return
                const { el, close } = createFixedToast('kano_sms_body', `
                <div style="pointer-events:all;width:80vw;max-width:300px;">
                <div class="title" style="margin:0" data-i18n="please_input_sms_body_and_phone">${t('please_input_sms_body_and_phone')}</div>
                <input type="text" id="KANO_SMS_PHONE_NUMBER_FORWARD" style="padding:6px;width:100%;margin:10px 0" data-i18n-placeholder="phone_number" placeholder="${t("phone_number")}" ></input>
                <textarea data-i18n-placeholder="sms_content" placeholder="${t("sms_content")}" id="KANO_SMS_TEXT_FORWARD" style="padding:4px;width:100%;box-sizing:border-box;min-height: 10em;"></textarea>
                <div style="display:flex;gap:10px">
                    <button id="close_sms_body_toast_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="confirm_btn">${t("confirm_btn")}</button>
                    <button id="close_sms_body_toast_btn1" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="cancel_btn">${t("cancel_btn")}</button>
                </div>
                </div>
                `, 'red')
                const btn = el.querySelector('#close_sms_body_toast_btn')
                const btn2 = el.querySelector('#close_sms_body_toast_btn1')
                const phone = el.querySelector("#KANO_SMS_PHONE_NUMBER_FORWARD")
                const text = el.querySelector("#KANO_SMS_TEXT_FORWARD")
                const taskAction = document.querySelector("#taskAction")

                if (!btn && !btn2 && !text && !phone) {
                    close()
                    return
                }
                btn2.onclick = () => {
                    close()
                }
                if (taskAction) {
                    try {
                        const data = JSON.parse(taskAction.value.trim())
                        phone.value = data.Number
                        text.value = gsmDecode(data.MessageBody.trim())
                    } catch (e) {
                        console.log("taskAction内容解析失败", e)
                    }
                }
                btn.onclick = () => {
                    const parsedVal = gsmEncode(text.value.trim())
                    const parsedPhone = phone.value.trim()
                    if (isNaN(parseInt(parsedPhone))) return createToast(t("please_input_correct_phone_number"), 'pink')
                    if (parsedVal == "" || !parsedVal) return createToast(t("sms_content_not_empty"), 'pink')
                    action.MessageBody = parsedVal
                    action.Number = parsedPhone
                    taskAction.value = JSON.stringify(action, null, 2)
                    createToast(t("toast_save_success", 'pink'))
                    close()
                }
            }
            if (actionName == "转发设备信息") {
                try {
                    const { enabled } = await (await fetch(`${KANO_baseURL}/sms_forward_enabled`, {
                        method: 'GET',
                        headers: common_headers
                    })).json()
                    if (enabled != "1") {
                        return createToast(t("action_forward_dev_info_notice") + "<br>" + t("action_forward_dev_info_notice_fail"), "pink", 5000)
                    }
                } catch (e) {
                    console.error("获取短信转发信息失败：", e)
                    return createToast(t('client_mgmt_fetch_error', 'pink'))
                }
            }
            if (actionName != "发送短信") {
                taskAction.value = JSON.stringify(action, null, 2)
            }
        }
    }

    //拖拽上传插件
    (() => {
        const dropZone = document.getElementById('pluginDropZone');

        dropZone.addEventListener('dragover', (e) => {
            e.preventDefault();
            dropZone.style.border = '2px dashed #007bff';
        });

        dropZone.addEventListener('dragleave', () => {
            dropZone.style.border = '2px solid transparent';
        });

        dropZone.addEventListener('drop', (e) => {
            e.preventDefault();
            dropZone.style.border = '2px solid transparent';
            const files = e.dataTransfer.files;

            if (files.length > 0) {
                const fakeEvent = {
                    target: {
                        files: files
                    }
                };
                handlePluginFileUpload(fakeEvent);
            }
        });

    })()


    //插件上传
    const handlePluginFileUpload = (event, opts = {}) => {
        return new Promise((resolve, reject) => {
            const file = event.target.files[0];

            if (!file) return;

            if (file.size > 1145 * 1024) {
                const msg = `${t('toast_file_size_not_over_than')}${1145}KB！`
                createToast(msg, 'red')
                reject({ msg, data: null })
                return
            }

            const reader = new FileReader();
            reader.readAsText(file);

            reader.onload = (e) => {
                const addedNames = [] // 本次新加入的插件块名, 供登记 v0.0.0
                const str = e.target.result;
                const custom_head = document.querySelector("#custom_head");
                if (!custom_head) return;

                const pluginRegex = /<!--\s*\[KANO_PLUGIN_START\]\s*(.*?)\s*-->([\s\S]*?)<!--\s*\[KANO_PLUGIN_END\]\s*\1\s*-->/g;

                let matched = false;
                let match;
                let msgs = ''
                while ((match = pluginRegex.exec(str)) !== null) {
                    console.log("匹配到一个插件集");

                    matched = true;

                    const pluginName =
                        (match[1].trim() || match[3].trim() || file.name).replace(/-->/g, "").trim();
                    const pluginContent = match[2].trim();

                    if (!plugins.some(el => el.name === pluginName)) {
                        // 新名: 追加
                        custom_head.value += `<!-- [KANO_PLUGIN_START] ${pluginName} -->\n${pluginContent}\n<!-- [KANO_PLUGIN_END] ${pluginName} -->\n\n`;
                        plugins.push({
                            name: pluginName,
                            content: pluginContent
                        });
                        addedNames.push(pluginName)
                    } else if (opts.fromStore) {
                        // 商店安装/更新: 同名必须先从 custom_head 去掉旧块再写新块。
                        // 旧实现只改 plugins[].content 却仍 custom_head.value +=，
                        // 再 parsePluginBlocks 会解析出「插件1 v1.0.0 + 插件1 v1.0.1」两个同名块。
                        custom_head.value = stripPluginBlocksByNames(custom_head.value, [pluginName])
                        plugins = plugins.filter(p => p.name !== pluginName)
                        custom_head.value += `<!-- [KANO_PLUGIN_START] ${pluginName} -->\n${pluginContent}\n<!-- [KANO_PLUGIN_END] ${pluginName} -->\n\n`;
                        plugins.push({
                            name: pluginName,
                            content: pluginContent
                        });
                        addedNames.push(pluginName)
                    } else {
                        msgs += `<p>${t('plugin')}:${pluginName} ${t('exists_skip')}</p>`
                    }
                }
                if (msgs) {
                    createToast(msgs, 'pink', 5000)
                }

                if (matched) {
                    createToast(t('toast_add_success_save_to_submit'), 'green');
                    resolve({ msg: 'added as plugin set' });
                } else {
                    // 不含插件头尾，手动包裹整个为一个插件
                    const pluginName = file.name;
                    if (!plugins.some(el => el.name === pluginName)) {
                        custom_head.value += `<!-- [KANO_PLUGIN_START] ${pluginName} -->\n${str}\n<!-- [KANO_PLUGIN_END] ${pluginName} -->\n\n\n\n`;
                        plugins.push({
                            name: pluginName,
                            content: str
                        });
                        addedNames.push(pluginName)
                        createToast(t('toast_add_success_save_to_submit'), 'pink');
                    } else if (opts.fromStore) {
                        custom_head.value = stripPluginBlocksByNames(custom_head.value, [pluginName])
                        plugins = plugins.filter(p => p.name !== pluginName)
                        custom_head.value += `<!-- [KANO_PLUGIN_START] ${pluginName} -->\n${str}\n<!-- [KANO_PLUGIN_END] ${pluginName} -->\n\n\n\n`;
                        plugins.push({ name: pluginName, content: str })
                        addedNames.push(pluginName)
                        createToast(t('toast_add_success_save_to_submit'), 'pink');
                    } else {
                        createToast(t('same_plugin'), 'pink')
                    }
                    resolve({ msg: 'added as single plugin' });
                }

                // 关键: 用统一解析重建 plugins[](把导入块里的 [KANO_META] 正确剥离进 meta), 再据此重建台账。
                // 让"一键导出插件文件 → 导入恢复"的插件重新绑定到商店(sid/no/pub/version), 恢复更新检测。
                // (原来只按块名登记 v0.0.0, 把导出文件里携带的商店绑定信息丢掉了 -> 商店认不出、检测不到更新。)
                // 同名多块时保留最后一次(更新后的版本), 防止历史脏数据再次写出双版本。
                plugins = dedupePluginBlocksLastWins(parsePluginBlocks(custom_head.value))
                syncLedgerWithBlocks(plugins)

                // 仍无版本(纯手动、无 META)的新块 -> 登记 v0.0.0(没版本当最旧, 与商店同名时会显示可更新)。
                // 商店安装走 installPluginFromStore 自己记真实版本, 用 opts.fromStore 跳过此处。
                // 已由上面 syncLedgerWithBlocks 按 sid 登记版本的(带 META 的导入块)会被 localBlockVersion 命中而跳过。
                if (!opts.fromStore) {
                    addedNames.forEach(nm => {
                        if (nm && !localBlockVersion(nm)) {
                            recordInstalledPlugin({ name: nm }, [nm], { version: '0.0.0' })
                        }
                    })
                }
                renderPluginList();
            }
        })
    }

    //插件导出
    const pluginExport = async () => {
        try {
            const { text } = await (await fetch(`${KANO_baseURL}/get_custom_head`, {
                headers: common_headers
            })).json()
            if (text) {
                const b = new Blob([text], { type: 'text/plain' })
                const date = (new Date()).toLocaleString("zh-cn").replaceAll(" ", "_").replaceAll("/", "_").replaceAll(":", "_")
                saveAs(b, `UFI-TOOLS_Plugins_${date}.txt`)
            }
        } catch (e) {
            console.error(e)
            createToast(t('toast_get_plugin_failed_check_network'), 'red')
        }
    }

    const onPluginBtn = () => {
        document.querySelector('#pluginFileInput')?.click()
    }

    //初始化插件功能
    let sortable_plugin = null
    let plugins = []

    // ── Plan B：把插件版本写进 custom_head，让服务端成为唯一真相 ────────────────────────
    // 每个插件块在 [KANO_PLUGIN_START] 之后紧跟一行 [KANO_META] 注释，携带：
    //   sid = 商店稳定标识(原始 name, 跨版本不变)  v = 版本  no = plugin_no  pub = public_name
    // 解析时把这行从 content 剥离；序列化时再写回。版本随插件本体存活，台账退化为可由 custom_head
    // 重建的缓存——清缓存/换浏览器/名字漂移都不再永久丢版本(根治"丢版本号无法恢复")。
    const META_LINE_RE = /<!--\s*\[KANO_META\]\s*([\s\S]*?)\s*-->\s*\n?/
    const parsePluginMeta = (s) => {
        const out = { sid: '', ver: '', no: 0, pub: '' }
        String(s || '').split(';').forEach(kv => {
            const i = kv.indexOf('=')
            if (i < 0) return
            const k = kv.slice(0, i).trim(), v = kv.slice(i + 1).trim()
            if (k === 'sid') out.sid = v
            else if (k === 'v') out.ver = v
            else if (k === 'no') out.no = parseInt(v, 10) || 0
            else if (k === 'pub') out.pub = v
        })
        return out
    }
    const hasPluginMeta = (meta) => !!(meta && (meta.sid || meta.ver || meta.no || meta.pub))
    const buildMetaLine = (meta) => {
        if (!hasPluginMeta(meta)) return ''
        const parts = []
        if (meta.sid) parts.push('sid=' + meta.sid)
        if (meta.ver) parts.push('v=' + meta.ver)
        if (meta.no) parts.push('no=' + meta.no)
        if (meta.pub) parts.push('pub=' + meta.pub)
        return `<!-- [KANO_META] ${parts.join(';')} -->\n`
    }
    // 统一解析: custom_head 文本 → [{name, content, disabed, meta}]。META 行从 content 剥离。
    const parsePluginBlocks = (text) => {
        const re = /<!--\s*\[KANO_PLUGIN_START\]\s*(.*?)\s*-->([\s\S]*?)<!--\s*\[KANO_PLUGIN_END\]\s*\1\s*-->/g
        const out = []
        let m
        while ((m = re.exec(String(text || ''))) !== null) {
            const name = m[1].trim()
            let inner = m[2]
            let meta = { sid: '', ver: '', no: 0, pub: '' }
            const mm = inner.match(META_LINE_RE)
            if (mm) { meta = parsePluginMeta(mm[1]); inner = inner.replace(mm[0], '') }
            const content = inner.trim()
            out.push({ name, content, disabed: content.includes('[kano_disabled]'), meta })
        }
        return out
    }
    // 从 custom_head 文本中删除指定块名的所有 KANO 插件块(同名多份一并删)。
    const stripPluginBlocksByNames = (text, names) => {
        const nameSet = new Set((names || []).map(n => String(n || '').trim()).filter(Boolean))
        if (!nameSet.size) return String(text || '')
        return String(text || '').replace(
            /<!--\s*\[KANO_PLUGIN_START\]\s*(.*?)\s*-->[\s\S]*?<!--\s*\[KANO_PLUGIN_END\]\s*\1\s*-->\s*/g,
            (full, name) => nameSet.has(String(name || '').trim()) ? '' : full
        )
    }
    // 同名块只保留最后一次出现(更新后的版本), 避免「插件1 v1.0.0 + 插件1 v1.0.1」并列表。
    const dedupePluginBlocksLastWins = (list) => {
        const map = new Map()
        ;(list || []).forEach(p => { if (p && p.name) map.set(p.name, p) })
        return [...map.values()]
    }
    // 统一序列化: plugins[] → custom_head 文本(含 META 行)。
    const serializePluginBlocks = (list) =>
        (Array.isArray(list) ? list : []).map(item =>
            `<!-- [KANO_PLUGIN_START] ${item.name} -->\n${buildMetaLine(item.meta)}${item.content}\n<!-- [KANO_PLUGIN_END] ${item.name} -->\n\n\n\n`
        ).join('')

    // 台账条目 → 块 META 字段。
    // pending(关联已装/孤儿重绑, 不知真实版本)只写 v=0.0.0 强制"可更新", 不写 no/pub,
    // 以免重建后因 no/pub 命中而被误判为已是最新(那样就再也提示不了更新)。
    const ledgerEntryToMeta = (key, rec) => (rec && rec.pending)
        ? { sid: (rec && rec.name) || key, ver: (rec && rec.version) || '0.0.0', no: 0, pub: '' }
        : { sid: (rec && rec.name) || key, ver: (rec && rec.version) || '', no: (rec && rec.plugin_no) || 0, pub: (rec && rec.public_name) || '' }

    // 用 custom_head 里的 META 同步 localStorage 台账(版本权威来源), 并把"有台账记录但块里还没
    // META"的老插件 meta 回填进 plugins[](下次保存即写入 custom_head, 完成一次性迁移)。
    // 只新增/覆盖 META 对应的条目, 不删除其它条目(卸载残留由 pruneLedgerAgainstLocal 处理)。
    const syncLedgerWithBlocks = (blocks) => {
        const ledger = getInstalledPluginLedger()
        const bySid = {}
        ;(blocks || []).forEach(b => {
            const m = b.meta
            if (!m || !m.sid) return
            const e = bySid[m.sid] || (bySid[m.sid] = { ver: m.ver, no: m.no, pub: m.pub, names: [] })
            e.names.push(b.name)
        })
        Object.keys(bySid).forEach(sid => {
            const e = bySid[sid], prev = ledger[sid] || {}
            ledger[sid] = {
                name: sid,
                public_name: e.pub || prev.public_name || '',
                plugin_no: e.no || 0,
                version: e.ver || '',
                display: prev.display || e.names[0] || sid,
                local_names: e.names,
            }
        })
        saveInstalledPluginLedger(ledger)
        // 迁移回填: 块没 META 但台账有记录 → 把 meta 写进 plugins[] item, 下次序列化进 custom_head。
        ;(blocks || []).forEach(b => {
            if (hasPluginMeta(b.meta)) return
            for (const k in ledger) {
                const rec = ledger[k]
                if (rec && Array.isArray(rec.local_names) && rec.local_names.includes(b.name)) {
                    b.meta = ledgerEntryToMeta(k, rec)
                    break
                }
            }
        })
    }

    // 一次性迁移: 把"有台账版本但 custom_head 块里还没 META"的插件, 就地在块内插入 [KANO_META] 行
    // (精确文本编辑, 保留其余内容与格式, 不像 serialize 那样会丢非插件内容)。返回 {text, changed}。
    // 用于把老插件的版本从本地台账落到服务端 custom_head, 换设备/清缓存也能读到, 不再从 0.0.0 起。
    const migrateHeadMeta = (text) => {
        const ledger = getInstalledPluginLedger()
        let changed = false
        const re = /(<!--\s*\[KANO_PLUGIN_START\]\s*(.*?)\s*-->)([\s\S]*?)(<!--\s*\[KANO_PLUGIN_END\]\s*\2\s*-->)/g
        const out = String(text || '').replace(re, (whole, start, name, inner, end) => {
            name = (name || '').trim()
            if (META_LINE_RE.test(inner)) return whole // 已有 META, 跳过
            let meta = null
            for (const k in ledger) {
                const rec = ledger[k]
                if (rec && Array.isArray(rec.local_names) && rec.local_names.includes(name)) { meta = ledgerEntryToMeta(k, rec); break }
            }
            if (!meta) return whole // 台账里没有该块的版本 -> 保持原样
            changed = true
            return start + '\n' + buildMetaLine(meta) + inner.replace(/^\n/, '') + end
        })
        return { text: out, changed }
    }

    // 由本地插件块名取已登记版本(台账按 local_names 关联)。
    // 直接读 localStorage、不依赖后面定义的常量/函数, 避免渲染早于其定义时的引用问题。
    const localBlockVersion = (blockName) => {
        let ledger = {}
        try { ledger = JSON.parse(localStorage.getItem('kano_installed_store_plugins') || '{}') || {} } catch { }
        for (const k in ledger) {
            const rec = ledger[k]
            if (rec && Array.isArray(rec.local_names) && rec.local_names.includes(blockName)) return rec.version || ''
        }
        return ''
    }
    // 删除本地插件块时, 从台账移除其版本记录(关联 local_names), 否则删了还一直提示可更新。
    const removeLedgerByLocalName = (blockName) => {
        if (!blockName) return
        let ledger = {}
        try { ledger = JSON.parse(localStorage.getItem('kano_installed_store_plugins') || '{}') || {} } catch { }
        let changed = false
        for (const k in ledger) {
            const rec = ledger[k]
            if (!rec) continue
            const names = Array.isArray(rec.local_names) ? rec.local_names : []
            if (names.includes(blockName)) {
                rec.local_names = names.filter(n => n !== blockName)
                if (!rec.local_names.length) delete ledger[k] // 该条没有关联块了 -> 整条删除
                changed = true
            } else if (!names.length && (k === blockName || rec.name === blockName || rec.display === blockName)) {
                // 兜底: local_names 已空但被删的块就是这条插件本身(键/原始名/展示名命中) -> 整条删除,
                // 否则商店会一直残留"已安装"(Bug 1)。
                delete ledger[k]
                changed = true
            }
        }
        if (changed) { try { localStorage.setItem('kano_installed_store_plugins', JSON.stringify(ledger)) } catch { } }
    }
    // 用"服务端实际仍存在的插件块名集合"清理台账: 去掉已不存在的块(已删除插件的残留版本记录)。
    // 自愈本次修复前就已经孤立的条目——那些插件已从列表消失、用户无法再手动删除。
    const pruneLedgerAgainstLocal = (existingNames) => {
        let ledger = {}
        try { ledger = JSON.parse(localStorage.getItem('kano_installed_store_plugins') || '{}') || {} } catch { }
        let changed = false
        for (const k in ledger) {
            const rec = ledger[k]
            if (!rec) continue
            const names = Array.isArray(rec.local_names) ? rec.local_names : []
            let matched = names.filter(n => existingNames.has(n))
            if (!matched.length) {
                // local_names 为空或已漂移: 用插件身份(原始名/展示名)兜底重新挂钩,
                // 避免把"仍装着、只是名字对不上"的插件误删, 导致版本号永久丢失、无法检测更新(Bug 2)。
                matched = Array.from(new Set([rec.name, rec.display].filter(Boolean))).filter(n => existingNames.has(n))
            }
            if (matched.length) {
                // 命中: 修复 local_names 为真实存在的块名, 保留版本/编号。
                const same = matched.length === names.length && matched.every(n => names.includes(n))
                if (!same) { rec.local_names = matched; changed = true }
            } else {
                // 任何候选块名都不在 custom_head 里 -> 该插件确已卸载 -> 清除残留(否则商店一直显示已安装)。
                delete ledger[k]
                changed = true
            }
        }
        if (changed) { try { localStorage.setItem('kano_installed_store_plugins', JSON.stringify(ledger)) } catch { } }
    }

    const renderPluginList = () => {
        const listEl = document.getElementById('sortable-list')
        const custom_head = document.querySelector('#custom_head')

        listEl.innerHTML = ''

        plugins.forEach((item, index) => {
            const el = document.createElement('li')
            el.dataset.index = index
            el.style.display = "flex"
            el.style.justifyContent = "space-between"
            el.style.alignItems = "center"
            el.style.width = "100%"
            el.style.gap = "10px"

            const deleteBtn = document.createElement('div')
            deleteBtn.style.height = '20px'
            deleteBtn.classList.add('drag-option', 'delete-btn')
            deleteBtn.innerHTML = `<svg fill="var(--dark-text-color)" stroke="currentColor"  width="20px" height="20px" viewBox="0 0 1024 1024" version="1.1" xmlns="http://www.w3.org/2000/svg"><path d="M736 352.032L736.096 800h-0.128L288 799.968 288.032 352 736 352.032zM384 224h256v64h-256V224z m448 64h-128V202.624C704 182.048 687.232 160 640.16 160h-256.32C336.768 160 320 182.048 320 202.624V288H192a32 32 0 1 0 0 64h32V799.968C224 835.296 252.704 864 288.032 864h447.936A64.064 64.064 0 0 0 800 799.968V352h32a32 32 0 1 0 0-64z"  /><path d="M608 690.56a32 32 0 0 0 32-32V448a32 32 0 1 0-64 0v210.56a32 32 0 0 0 32 32M416 690.56a32 32 0 0 0 32-32V448a32 32 0 1 0-64 0v210.56a32 32 0 0 0 32 32"  /></svg>`
            deleteBtn.onclick = () => {
                plugins.splice(index, 1)
                removeLedgerByLocalName(item.name) // 同步清掉版本台账, 否则删了还一直提示可更新
                createToast(`${t('deleted_plugin')}：${item.name}，${t('save_to_apply')}！`)
                renderPluginList() // 重新渲染
            }

            const sortBtn = document.createElement('div')
            sortBtn.classList.add('handle', 'drag-option')
            sortBtn.style.height = '20px'
            sortBtn.innerHTML = `<svg fill="var(--dark-text-color)" stroke="currentColor"  width="20px" height="20px" viewBox="0 0 1024 1024" version="1.1" xmlns="http://www.w3.org/2000/svg"><path d="M909.3 506.3L781.7 405.6c-4.7-3.7-11.7-0.4-11.7 5.7V476H548V254h64.8c6 0 9.4-7 5.7-11.7L517.7 114.7c-2.9-3.7-8.5-3.7-11.3 0L405.6 242.3c-3.7 4.7-0.4 11.7 5.7 11.7H476v222H254v-64.8c0-6-7-9.4-11.7-5.7L114.7 506.3c-3.7 2.9-3.7 8.5 0 11.3l127.5 100.8c4.7 3.7 11.7 0.4 11.7-5.7V548h222v222h-64.8c-6 0-9.4 7-5.7 11.7l100.8 127.5c2.9 3.7 8.5 3.7 11.3 0l100.8-127.5c3.7-4.7 0.4-11.7-5.7-11.7H548V548h222v64.8c0 6 7 9.4 11.7 5.7l127.5-100.8c3.7-2.9 3.7-8.5 0.1-11.4z" /></svg>`

            const text = document.createElement('span')
            const _ver = (item.meta && item.meta.ver) || localBlockVersion(item.name)
            const _verHtml = _ver ? ` <span style="font-size:.82em;opacity:.55">v${_ver}</span>` : ''
            text.innerHTML = (item.disabed ? `<del style="opacity:.6">${item.name}</del>` : item.name) + _verHtml
            text.style.padding = '2px 6px'

            text.onclick = () => {
                const editSinglePlugin = document.querySelector('#editSinglePlugin')
                if (editSinglePlugin) {
                    const currentItem = item
                    document.querySelector('#currentPluginName').textContent = currentItem.name
                    showModal('#editSinglePluginModal')
                    editSinglePlugin.value = currentItem.content
                    const submitEditSinglePlugin = document.querySelector('#submitEditSinglePlugin')
                    if (submitEditSinglePlugin) {
                        submitEditSinglePlugin.onclick = () => {
                            const index = plugins.findIndex(el => el.name == currentItem.name)
                            if (index != -1 && plugins[index]) {
                                plugins[index].content = editSinglePlugin.value
                                const arr = editSinglePlugin.value.split('\n')
                                if (arr[0].includes("[kano_disabled]") && arr[arr.length - 1].includes("[kano_disabled]")) {
                                    plugins[index].disabed = true
                                } else {
                                    plugins[index].disabed = false
                                }
                                renderPluginList()
                                closeModal('#editSinglePluginModal')
                                editSinglePlugin.value = ''
                                document.querySelector('#currentPluginName').textContent = ''
                                createToast(t('toast_add_success_save_to_submit'), 'pink')
                            }
                        }
                    }
                }
            }

            el.appendChild(sortBtn)
            el.appendChild(text)
            el.appendChild(deleteBtn)
            listEl.appendChild(el)
        })

        const enablePlugin = (flag = false) => {
            const editSinglePlugin = document.querySelector('#editSinglePlugin')
            if (editSinglePlugin) {
                const arr = editSinglePlugin.value.split('\n')
                if (arr[0].includes("[kano_disabled]")) {
                    arr.shift()
                }
                if (arr[arr.length - 1].includes("[kano_disabled]")) {
                    arr.pop()
                }
                editSinglePlugin.value = arr.join('\n')
                !flag && createToast(t('enabled') + "," + t('save_to_apply'))
            }
        }

        const disablePlugin = (flag = false) => {
            const editSinglePlugin = document.querySelector('#editSinglePlugin')
            if (editSinglePlugin) {
                enablePlugin(true)
                editSinglePlugin.value = "<!-- [kano_disabled]\n" + editSinglePlugin.value + "\n[kano_disabled] -->"
                !flag && createToast(t('disabled') + "," + t('save_to_apply'))
            }
        }

        //挂载
        window.disablePlugin = disablePlugin
        window.enablePlugin = enablePlugin

        // 初始化或重新绑定拖拽
        if (sortable_plugin && sortable_plugin.destroy) {
            sortable_plugin.destroy()
            sortable_plugin = null
        }

        sortable_plugin = new Sortable(listEl, {
            animation: 150,
            handle: '.handle',
            onEnd: (evt) => {
                const moved = plugins.splice(evt.oldIndex, 1)[0]
                plugins.splice(evt.newIndex, 0, moved)
                renderPluginList() // 拖动后重新渲染
            }
        })

        // 写出前再按块名去重(保留最后一次), 防止历史脏数据序列化出双版本
        plugins = dedupePluginBlocksLastWins(plugins)

        // 同步 textarea 内容(含 META 行)
        custom_head.value = serializePluginBlocks(plugins)

        // 同步插件数量
        const PLUGINS_NUM = document.querySelector('#PLUGINS_NUM')
        if (PLUGINS_NUM) PLUGINS_NUM.innerHTML = plugins.length
    }

    const initPluginSetting = async () => {
        const btn = document.querySelector('#PLUGIN_SETTING')
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
            return null
        }
        btn.style.backgroundColor = 'var(--dark-btn-color)'
        btn.onclick = async () => {
            showModal('#PluginModal')

            try {
                const { text } = await (await fetch(`${KANO_baseURL}/get_custom_head`, {
                    headers: common_headers
                })).json()
                const custom_head = document.querySelector('#custom_head')
                custom_head.value = text || ''

                // 提取插件(含 META), 并用 META 同步台账 + 迁移回填老插件 meta。
                // 同名多块 last-wins, 清理历史更新残留的双版本列表。
                plugins = dedupePluginBlocksLastWins(parsePluginBlocks(text))
                syncLedgerWithBlocks(plugins)

                renderPluginList() // 初始化渲染(会按含 META 的 plugins[] 重建 custom_head.value)
            } catch (e) {
                console.error(e)
                createToast(t('toast_get_plugin_failed'), 'red')
            }
        }
    }
    initPluginSetting()

    const clearPluginText = () => {
        const custom_head = document.querySelector('#custom_head')
        custom_head.value = ''
        createToast(t('toast_clear_success_save_to_submit'), 'green')
        plugins.length = 0
        renderPluginList()
    }

    const savePluginSetting = async (e) => {
        const custom_head = document.querySelector('#custom_head')
        if ((await initRequestData())) {
            setCustomHead(custom_head.value?.trim() || '').then(async ({ result, error }) => {
                if (result != "success") {
                    if (error)
                        createToast(error, 'red')
                    else
                        createToast(t('plugin_save_fail_network'), 'red')
                } else {
                    createToast(t('save_plugin_success_refresh'), 'green')
                    closeModal('#PluginModal')
                    setTimeout(() => {
                        location.reload()
                    }, 2000)
                }
            })
        } else {
            createToast(t("not_login_not_save_plugin"), 'yellow')
        }
    }

    let cellularSpeedFlag = false;
    let cellularSpeedController = null;
    let loopCellularTimer = null;
    let isCellularTestLooping = false;
    let totalBytes = 0;
    let isSingleTesting = false
    const getCellularStartBtn = () => document.querySelector('#CellularTestModal #startSpeedBtn')
    const singleTest = debounce((e) => {
        isSingleTesting = true
        if (cellularSpeedFlag) {
            isSingleTesting = false
        }
        startCellularTestRealtime(e, true)
    }, 500)

    function runSingleTest(e) {
        singleTest(e)
    }

    async function startCellularTestRealtime(e, flag = false) {
        if (isCellularTestLooping && e) {
            return
        }
        const isSingleRun = flag === true
        let runBytes = 0
        try {
            if (!cellularSpeedFlag) {
                flag && (totalBytes = 0)
            }
            const resultEl = document.getElementById('CellularTestResult');
            const url = document.getElementById('CellularTestUrl').value.trim();
            const rawThreadNum = Number(document.querySelector('#thread_num').textContent);

            if (!url) {
                createToast(t('cellular_pls_input_url'), 'red');
                return;
            }

            if (cellularSpeedFlag) {
                // 停止测速
                cellularSpeedController?.abort();
                createToast(t('speedtest_aborted'), 'orange');
                cellularSpeedFlag = false;
                e && (e.target.innerText = t('speedtest_start_btn'));
                return;
            }

            // 启动测速
            cellularSpeedFlag = true;
            cellularSpeedController = new AbortController();

            const maxThreadNum = 5;
            const batchSize = 8;
            const threadNum = Math.min(rawThreadNum, maxThreadNum);

            if (rawThreadNum > maxThreadNum) {
                createToast(`${t('thread_imit')} ${maxThreadNum},${t('avoid_overload')}`, 'orange');
            }

            e && (e.target.innerText = t('speedtest_stop_btn'));
            resultEl.innerHTML = `${t('speed_test_ing')} (${threadNum} ${t('thread')})...<br/><span>${t('preparing')}...</span>`;

            let startTime = performance.now();
            let lastUpdateTime = startTime;
            let lastBytes = 0;
            let firstResponseReceived = false;

            const readTasks = [];

            // 分批发起测速请求，并立即开始读取
            for (let i = 0; i < threadNum; i++) {
                const testUrl = `${KANO_baseURL}/proxy/--${url}?t=${Math.random()}`;

                const task = (async () => {
                    try {
                        const res = await fetch(testUrl, {
                            signal: cellularSpeedController.signal,
                            cache: 'no-store',
                            headers: common_headers,
                        });

                        const reader = res.body?.getReader();
                        if (!reader) return;

                        while (true) {
                            const { done, value } = await reader.read();
                            if (done) break;

                            totalBytes += value.length;
                            runBytes += value.length;

                            if (!firstResponseReceived && value.length > 0) {
                                firstResponseReceived = true;
                            }
                        }
                    } catch (_) {
                        // 忽略异常
                    }
                })();

                readTasks.push(task);

                // 批处理延迟，避免同时连接过多
                if ((i + 1) % batchSize === 0) {
                    await new Promise(res => setTimeout(res, 100));
                }
            }

            // 每 100ms 更新一次速度
            const interval = setInterval(() => {
                const now = performance.now();
                const deltaTime = (now - lastUpdateTime) / 1000;
                const deltaBytes = totalBytes - lastBytes;
                const speedMbps = (deltaBytes * 8 / 1024 / 1024) / deltaTime;

                resultEl.innerHTML = `
            ${t('cellular_speed_test_thread')}${rawThreadNum}<br/>
            ${t('speedtest_current_speed')}: ${speedMbps.toFixed(2)} Mbps<br/>
            ${t('speedtest_total_download')}: ${(totalBytes / 1024 / 1024).toFixed(2)} MB
        `;
                lastUpdateTime = now;
                lastBytes = totalBytes;
            }, 100);

            // 响应慢提示
            setTimeout(() => {
                if (!firstResponseReceived && cellularSpeedFlag) {
                    resultEl.innerHTML += `<br/><span>${t('cellular_speed_test_slow')}</span>`;
                }
            }, 2000);

            try {
                await Promise.all(readTasks);
            } catch (_) {
                // 忽略中断异常
            }

            clearInterval(interval);
            cellularSpeedFlag = false;
            e && (e.target.innerText = t('speedtest_start_btn'));

            const totalTime = (performance.now() - startTime) / 1000;
            const avgSpeed = ((runBytes * 8) / 1024 / 1024) / totalTime;

            if (runBytes === 0) {
                resultEl.innerHTML += `<br/><span style="color:red;">${t('cellular_speed_test_failed')}</span>`;
            } else {
                resultEl.innerHTML += `<br/>${t('speedtest_avg_speed')}: ${avgSpeed.toFixed(2)} Mbps`;
            }

            // 循环测速
            if (!isCellularTestLooping) return;
            loopCellularTimer = setTimeout(() => {
                if (isCellularTestLooping) startCellularTestRealtime(); // 不传 e
            }, 500);
        } finally {
            if (isSingleRun) {
                isSingleTesting = false
            }
        }
    }

    const loopTest = debounce((event) => {
        const btn = event.target;
        const startBtn = getCellularStartBtn()

        if (isSingleTesting) {
            return
        }

        isCellularTestLooping = !isCellularTestLooping;

        if (isCellularTestLooping) {
            btn.innerText = t('loop_mode_stop');
            totalBytes = 0
            startBtn && (startBtn.disabled = true)
            startCellularTestRealtime();
        } else {
            btn.innerText = t('loop_mode_start');
            clearTimeout(loopCellularTimer);
            cellularSpeedController?.abort();
            cellularSpeedFlag = false;
            startBtn && (startBtn.disabled = false)
        }
    }, 500)

    function handleCellularLoopMode(event) {
        loopTest(event)
    }

    function closeCellularTest(selector) {
        closeModal(selector);
        isCellularTestLooping = false;
        clearTimeout(loopCellularTimer);
        cellularSpeedController?.abort();
        cellularSpeedFlag = false;
        const startBtn = getCellularStartBtn()
        startBtn && (startBtn.disabled = false)
    }

    const onThreadNumChange = (event) => {
        document.querySelector('#thread_num').innerHTML = event.target.value;
    };

    const initCellularSpeedTestBtn = async () => {
        const btn = document.querySelector('#CellularSpeedTestBtn')
        const stor = localStorage.getItem("cellularTestUrl")
        if (stor) {
            const CellularTestUrl = document.querySelector('#CellularTestUrl')
            CellularTestUrl && (CellularTestUrl.value = stor)
        }
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            return null
        }
        btn.onclick = async () => {
            showModal('#CellularTestModal')
        }
    }
    initCellularSpeedTestBtn()

    const saveCellularTestUrl = (e) => {
        const target = e.target
        if (target?.value?.trim()) {
            localStorage.setItem("cellularTestUrl", target.value.trim())
        }
    }

    // 从插件文本解析出所有 KANO 块名(用于精确登记 local_names, 不依赖 plugins[] 前后差集——
    // 后者在"同名块已存在被跳过/覆盖"时会算成空, 导致版本丢失且无法恢复)。
    const parsePluginBlockNames = (text) => {
        const re = /<!--\s*\[KANO_PLUGIN_START\]\s*(.*?)\s*-->[\s\S]*?<!--\s*\[KANO_PLUGIN_END\]\s*\1\s*-->/g
        const out = []
        let m
        while ((m = re.exec(String(text || ''))) !== null) { const nm = (m[1] || '').trim(); if (nm) out.push(nm) }
        return out
    }

    //从插件商店下载插件并安装
    // 走设备端代理 /api/plugin/download?public_name=（对接《设备对接API文档》
    // GET /api/v1/plugins/{public_name}/download），避免浏览器直连远程商店的跨域问题。
    // opts.plugin            : 商店插件对象，安装/更新成功后写入本地更新台账
    // opts.replaceLocalNames : 更新场景下要先移除的旧插件块名（避免同名跳过或残留旧版本）
    const installPluginFromStore = async (publicName, name, opts = {}) => {
        if (!publicName) {
            createToast(t('download_failed'), 'red')
            return
        }
        const { close } = createFixedToast('download_ing', t('download_ing'))
        try {
            const res = await fetchWithTimeout(
                `${KANO_baseURL}/plugin/download?public_name=${encodeURIComponent(publicName)}`,
                { method: 'GET' },
                30000
            )
            if (!res.ok) {
                createToast(t('download_failed'), 'red')
                close()
                return
            }
            const text = await res.text()
            createToast(t('install_ing'), 'pink', 3000, () => {
                close() // 关闭下载中提示
            })

            // 更新/重装：必须同时清理 plugins[] 与 custom_head 文本中的旧块。
            // 旧逻辑只 filter plugins[]，handlePluginFileUpload 却向仍含旧块的 custom_head 追加，
            // 再 parse 就出现「同一插件两个版本」并存。
            // 另：商店 public_name 会随版本改扩展名(如 12.txt → 13.js)，无 KANO 标记时块名=文件名，
            // 仅按字符串全等删会漏掉旧 .txt 块。因此还要按「去扩展名基名」和 META.sid 匹配。
            const newBlockNames = parsePluginBlockNames(text)
            const replace = Array.isArray(opts.replaceLocalNames) ? opts.replaceLocalNames : []
            const stripExt = (s) => String(s || '').replace(/\.(js|txt|lua|css|html?|json|md)$/i, '')
            const idHints = [
                ...replace,
                ...newBlockNames,
                name,
                publicName,
                opts.plugin && opts.plugin.name,
                opts.plugin && opts.plugin.public_name,
                opts.plugin && opts.plugin.meta && opts.plugin.meta.name,
                opts.plugin && opts.plugin.meta && opts.plugin.meta.id,
                pluginStableKey(opts.plugin),
            ].filter(Boolean).map(s => String(s).trim())
            const baseHints = new Set(idHints.map(stripExt).filter(Boolean))
            const sidHints = new Set(idHints.filter(Boolean))
            // 精确名 + 与任一候选「同基名」的已装块 + META.sid 命中商店稳定键 的块
            const toRemove = new Set(idHints)
            ;(plugins || []).forEach(p => {
                if (!p || !p.name) return
                if (baseHints.has(stripExt(p.name))) toRemove.add(p.name)
                if (p.meta && p.meta.sid && sidHints.has(String(p.meta.sid).trim())) toRemove.add(p.name)
            })
            if (toRemove.size) {
                const removeArr = [...toRemove]
                plugins = plugins.filter(p => !removeArr.includes(p.name))
                const ch0 = document.querySelector('#custom_head')
                if (ch0) {
                    // 以过滤后的 plugins[] 为准重建 textarea，杜绝脏旧块残留
                    ch0.value = serializePluginBlocks(plugins)
                }
            }

            await handlePluginFileUpload({
                target: {
                    files: [new File([text], name || publicName, { type: 'text/plain' })]
                }
            }, { fromStore: true })

            // 记录本次写入的插件块名与版本，供后续更新检测与精确替换。
            // local_names 直接从下载内容解析块名得到(无 KANO 标记则回退展示名/公开名)，绝不写空数组——
            // 否则版本栏空白、prune 挂不上钩、重装也无法恢复。
            if (opts.plugin) {
                const parsedNames = parsePluginBlockNames(text)
                const localNames = parsedNames.length ? parsedNames : [name || publicName].filter(Boolean)
                recordInstalledPlugin(opts.plugin, localNames)
                // 安装/更新后立即刷新商店徽标（可更新→已安装），避免要翻页/搜索才更新。
                if (typeof rerenderStoreCurrentPage === 'function') rerenderStoreCurrentPage()
            }
        } catch {
            createToast(t('download_failed'), 'red')
        } finally {
            close()
        }
    }

    // 取插件展示名：优先 meta.name（中文名），回退原始文件名 / 公开名。
    const pluginDisplayName = (p) =>
        ((p && p.meta && p.meta.name) || '').trim() || (p && p.name) || (p && p.public_name) || t('plugin')

    // 拼接插件可搜索文本（展示名 + 描述 + 作者 + 分类 + 原始名），统一转小写。
    const pluginSearchText = (p) => {
        const meta = (p && p.meta) || {}
        return [pluginDisplayName(p), meta.description, meta.author, meta.category, p && p.name]
            .filter(Boolean)
            .join(' ')
            .toLowerCase()
    }

    // ── 插件更新检测（纯前端，不新增任何服务端接口）────────────────────────
    // 思路：在本地 localStorage 记录"从商店装过的插件版本"，下次用现有的
    // /api/plugin/list 拿到商店列表后，按稳定标识(原始文件名 name / meta.id)比对
    // meta.plugin_no（按文档：版本更新必然换新编号）即可判断有无更新。
    const INSTALLED_PLUGINS_KEY = 'kano_installed_store_plugins'

    const getInstalledPluginLedger = () => {
        try { return JSON.parse(localStorage.getItem(INSTALLED_PLUGINS_KEY) || '{}') || {} }
        catch { return {} }
    }
    const saveInstalledPluginLedger = (ledger) => {
        try { localStorage.setItem(INSTALLED_PLUGINS_KEY, JSON.stringify(ledger)) } catch { }
    }
    // 稳定标识：原始文件名跨版本不变（版本更新只换 public_name / plugin_no）。
    const pluginStableKey = (p) => (p && (p.name || (p.meta && p.meta.id))) || ''

    // 记录一次安装/更新后的版本信息；local_names 为本次写入 custom_head 的插件块名，
    // 供下次"更新"时精确移除旧版本，避免同名跳过或残留旧代码。
    // extra: 回填对账时可附带 { pending:true(强制显示可更新), edited:true(覆盖前需二次确认) }。
    // 正常安装/更新不传 extra，会把这些标记清掉，回到普通跟踪态。
    const recordInstalledPlugin = (plugin, localNames, extra) => {
        const key = pluginStableKey(plugin)
        if (!key) return
        const ledger = getInstalledPluginLedger()
        const entry = {
            name: plugin.name || '',
            public_name: plugin.public_name || '',
            plugin_no: (plugin.meta && plugin.meta.plugin_no) || 0,
            version: (plugin.meta && plugin.meta.version) || '',
            display: pluginDisplayName(plugin),
            local_names: Array.isArray(localNames) ? localNames : [],
            ...(extra && typeof extra === 'object' ? extra : {}),
        }
        ledger[key] = entry
        saveInstalledPluginLedger(ledger)

        // Plan B: 同步把版本写进 plugins[] 对应块的 meta, 并刷新 custom_head.value——
        // 这样保存到服务端的 custom_head 自带 [KANO_META], 版本随插件本体持久, 可由它重建台账。
        // 仅当 plugins[] 里确有该块时才重建 custom_head.value, 避免在 plugins[] 未加载
        // (如启动时 autoRebindOrphans / 关联已装) 时把文本框清空。
        const metaForBlock = ledgerEntryToMeta(key, entry)
        let stamped = false
        entry.local_names.forEach(nm => {
            const item = plugins.find(p => p.name === nm)
            if (item) { item.meta = { ...metaForBlock }; stamped = true }
        })
        if (stamped) {
            const ch = document.querySelector('#custom_head')
            if (ch) ch.value = serializePluginBlocks(plugins)
        }
    }

    // 已记录版本 rec 与商店当前版本 cur 是否存在更新。
    // pending 标记（回填里"名称同但内容不一致、用户确认跟踪"的项）强制视为可更新。
    // 否则 plugin_no 每次版本更新都会变，最可靠；缺失时回退 public_name，再回退 version。
    const pluginHasUpdate = (rec, cur) => {
        if (rec.pending) return true
        const curMeta = (cur && cur.meta) || {}
        const normVer = (v) => String(v == null ? '' : v).trim().replace(/^v/i, '')
        // 版本号可比且不同 -> 一定有更新。必须先判(修复: 商店升级了版本, 但 plugin_no/
        // public_name 未变时, 旧优先级链会在 plugin_no 处提前 return false -> 漏报, 显示"已安装")。
        if (rec.version && curMeta.version && normVer(rec.version) !== normVer(curMeta.version)) return true
        // 版本相同/不可比时, 再按 plugin_no -> public_name -> version 判内容是否变化。
        const curNo = curMeta.plugin_no || 0
        if (rec.plugin_no && curNo) return curNo !== rec.plugin_no
        if (rec.public_name && cur.public_name) return rec.public_name !== cur.public_name
        if (rec.version && curMeta.version) return normVer(rec.version) !== normVer(curMeta.version)
        return false
    }
    // 给定商店列表，算出"已安装且有更新"的项。
    const computePluginUpdates = (list) => {
        if (!Array.isArray(list)) return []
        const ledger = getInstalledPluginLedger()
        const out = []
        list.forEach(cur => {
            const rec = ledger[pluginStableKey(cur)]
            if (rec && pluginHasUpdate(rec, cur)) out.push({ rec, cur })
        })
        return out
    }

    // ── 关联已装插件（回填台账，给"本功能上线前就装了很多插件"的老用户）──────
    // 安全底线：只写 localStorage 台账，绝不改 custom_head / plugins[] / 服务端。
    // 名字命中且内容完全一致 -> 自动登记为"已安装"（按当前版本，不误报可更新）；
    // 名字命中但内容不同 -> 弹确认框，仅在用户勾选后登记，且标记需覆盖前二次确认。
    const RECONCILE_DONE_KEY = 'kano_reconcile_done_v1'

    // 归一化正文：去 BOM、统一换行(\r\n 及孤立 \r -> \n)、trim，两侧对称使用。
    const normalizePluginBody = (s) =>
        String(s == null ? '' : s).replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n').trim()

    // 去禁用包裹，逻辑照搬 enablePlugin（仅去掉含 [kano_disabled] 的首尾行），不自造正则。
    const stripDisabledWrapper = (s) => {
        const arr = String(s == null ? '' : s).split('\n')
        if (arr.length && arr[0].includes('[kano_disabled]')) arr.shift()
        if (arr.length && arr[arr.length - 1].includes('[kano_disabled]')) arr.pop()
        return arr.join('\n')
    }

    // 把下载到的商店文件按安装管线拆块：含 KANO 标记 -> 各块正文数组；否则整文件视作单块。
    // 只按"内容"比对，不依赖块名（规避标记名/显示名歧义与 --> 归一化差异）。
    const parseStorePluginBodies = (text) => {
        const re = /<!--\s*\[KANO_PLUGIN_START\]\s*(.*?)\s*-->([\s\S]*?)<!--\s*\[KANO_PLUGIN_END\]\s*\1\s*-->/g
        const bodies = []
        let m
        while ((m = re.exec(text)) !== null) bodies.push(normalizePluginBody(m[2]))
        return bodies.length ? { multi: bodies } : { single: normalizePluginBody(text) }
    }

    // 名字匹配候选：原始展示名(meta.name) 与 原始文件名(name)。
    // 不用 pluginDisplayName 的兜底 t('plugin')，否则会与本地名为"插件"的块误撞。
    const pluginNameCandidates = (cur) => {
        const out = []
        const dn = ((cur && cur.meta && cur.meta.name) || '').trim()
        if (dn) out.push(dn)
        if (cur && cur.name) out.push(String(cur.name).trim())
        return Array.from(new Set(out.filter(Boolean)))
    }

    // 受限并发执行（每项一个 Promise），失败项记 null，互不影响。
    const runWithConcurrency = async (items, limit, worker) => {
        const results = new Array(items.length).fill(null)
        let idx = 0
        const lanes = new Array(Math.min(limit, items.length || 1)).fill(0).map(async () => {
            while (idx < items.length) {
                const i = idx++
                try { results[i] = await worker(items[i], i) }
                catch (e) { console.error(e); results[i] = null }
            }
        })
        await Promise.all(lanes)
        return results
    }

    // 重渲染商店当前页（按页码取片，避免把用户当前页换成第 1 页）。
    const rerenderStoreCurrentPage = () => {
        if (!Array.isArray(pluginsResultRes) || !pluginsResultRes.length) return
        const pn = Math.max(0, (parseInt(document.querySelector('#plugin_store_cur_page')?.textContent, 10) || 1) - 1)
        renderPluginItems(pluginsResultRes.slice(pn * 10, pn * 10 + 10))
    }

    // 关联已装(改版): 静默把"名字命中商店"的所有本地插件登记为 0.0.0 + pending,
    // 从而全部显示"可更新", 让用户(或"一键更新全部")强制重新拉取最新覆盖本地。
    // 仅写 localStorage 台账, 不下载/不比对/不弹窗。
    const reconcileInstalledPlugins = async (auto = false) => {
        // 基于"服务端已持久化"的快照(而非内存里可能未保存的 plugins[])。
        // auto=true 为自动关联(开商店时一次性触发): 失败/无匹配的提示静默, 只在成功时给一条提示。
        let persistedText = ''
        try {
            const r = await (await fetch(`${KANO_baseURL}/get_custom_head`, { headers: common_headers })).json()
            persistedText = (r && r.text) || ''
        } catch {
            if (!auto) createToast(t('plugin_reconcile_no_local'), 'pink')
            return
        }

        // 解析持久化的本地插件块名。
        const localByName = new Set()
        const localRe = /<!--\s*\[KANO_PLUGIN_START\]\s*(.*?)\s*-->([\s\S]*?)<!--\s*\[KANO_PLUGIN_END\]\s*\1\s*-->/g
        let lm
        while ((lm = localRe.exec(persistedText)) !== null) {
            const nm = (lm[1] || '').trim()
            if (nm) localByName.add(nm)
        }
        if (!localByName.size) { if (!auto) createToast(t('plugin_reconcile_no_local'), 'pink'); return }

        // 商店列表：复用已拉取的 pluginsResultRes，没有再拉一次。
        let list = (Array.isArray(pluginsResultRes) && pluginsResultRes.length) ? pluginsResultRes.slice() : null
        if (!list) {
            try {
                const r = await (await fetchWithTimeout(`${KANO_baseURL}/plugin/list`)).json()
                list = (r && r.result === 'success' && Array.isArray(r.data)) ? r.data : []
            } catch { list = [] }
        }
        if (!list.length) { if (!auto) createToast(t('plugin_reconcile_no_match'), 'pink'); return }

        // 所有"名字命中本地块"的商店插件, 一律登记为 0.0.0 + pending -> 全部显示可更新。
        // nameHits 既是商店展示名/原始名, 又是真实存在的本地块名, 可安全用作 replaceLocalNames。
        let count = 0
        list.forEach(cur => {
            const nameHits = pluginNameCandidates(cur).filter(n => localByName.has(n))
            if (!nameHits.length) return
            recordInstalledPlugin(cur, nameHits, { pending: true, version: '0.0.0' })
            count++
        })
        if (!count) { if (!auto) createToast(t('plugin_reconcile_no_match'), 'pink'); return }

        try { localStorage.setItem(RECONCILE_DONE_KEY, '1') } catch { }
        rerenderStoreCurrentPage()
        createToast(`${t('plugin_reconcile_done')}（${count}）`, 'green', 4000)
    }

    // 商店列表(优先用已加载的 pluginsResultRes, 否则现拉一次)。
    const getStoreList = async () => {
        if (Array.isArray(pluginsResultRes) && pluginsResultRes.length) return pluginsResultRes.slice()
        try {
            const r = await (await fetchWithTimeout(`${KANO_baseURL}/plugin/list`)).json()
            return (r && r.result === 'success' && Array.isArray(r.data)) ? r.data : []
        } catch { return [] }
    }

    // 从服务端持久化的 custom_head 重新载入 plugins[](与 initPluginSetting 同款解析)。
    // 关键: 更新前必须确保内存 plugins[] 是"服务端全量", 否则 setCustomHead 会把没载入的插件漏写丢失。
    const ensurePluginsLoaded = async () => {
        const { text } = await (await fetch(`${KANO_baseURL}/get_custom_head`, { headers: common_headers })).json()
        const custom_head = document.querySelector('#custom_head')
        if (custom_head) custom_head.value = text || ''
        // 去重: 修过「更新残留双版本」前已写入服务端的脏数据, 打开/更新时收敛为每个块名一份
        plugins = dedupePluginBlocksLastWins(parsePluginBlocks(text))
        syncLedgerWithBlocks(plugins)
        renderPluginList()
    }

    // 执行"更新全部": 先载入服务端全量 plugins[], 逐个重装最新覆盖本地, 统一持久化并刷新。
    const runUpdateAll = async (updates) => {
        try { await ensurePluginsLoaded() } catch { }
        let ok = 0
        for (const u of updates) {
            try {
                await installPluginFromStore(u.cur.public_name, pluginDisplayName(u.cur), {
                    plugin: u.cur,
                    replaceLocalNames: (u.rec && u.rec.local_names) || [],
                })
                ok++
            } catch { }
        }
        const custom_head = document.querySelector('#custom_head')
        if (custom_head && (await initRequestData())) {
            try {
                const { result } = await setCustomHead(custom_head.value?.trim() || '')
                if (result === 'success') {
                    createToast(`${t('plugin_update_all_done')}（${ok}/${updates.length}）`, 'green', 3000)
                    setTimeout(() => location.reload(), 2000)
                    return
                }
            } catch { }
        }
        rerenderStoreCurrentPage()
        createToast(`${t('plugin_update_all_done')}（${ok}/${updates.length}）`, ok ? 'green' : 'red')
    }

    // "更新全部"模态框: 列出将更新的插件(名称 + 版本→最新), 确认后后台执行。
    // 可从商店按钮 / 更新提示弹窗的"查看" / changelog 内 data-kano-action 按钮唤起。
    const openUpdateAllModal = async () => {
        if (!(await initRequestData())) { createToast(t('toast_please_login'), 'red'); return }
        const list = await getStoreList()
        const updates = computePluginUpdates(list)
        if (!updates.length) { createToast(t('plugin_no_updates'), 'pink'); return }
        const rows = updates.map(u => {
            const name = (u.rec && u.rec.display) || pluginDisplayName(u.cur)
            const from = (u.rec && u.rec.version) || '?'
            const to = (u.cur.meta && u.cur.meta.version) || '?'
            return `<div style="display:flex;justify-content:space-between;gap:8px;margin:6px 0;font-size:.82rem">
                <span><b>${name}</b></span>
                <span style="opacity:.75;white-space:nowrap;color:#ffa200">v${from} → v${to}</span>
            </div>`
        }).join('')
        document.getElementById('kano_update_all_modal')?.remove()
        const md = createModal({
            name: 'kano_update_all_modal',
            isMask: true,
            title: t('plugin_update_all_btn'),
            maxWidth: '420px',
            content: `<div style="font-size:.78rem;opacity:.8;margin-bottom:8px">${t('plugin_update_all_tip')}（${updates.length}）</div>${rows}`,
            confirmBtnText: t('plugin_update_all_btn'),
            closeBtnText: t('close_btn'),
            onClose: () => true,
            // 不 await: 立即关弹窗, runUpdateAll 在后台带自己的进度提示执行。
            onConfirm: () => { runUpdateAll(updates); return true }
        })
        if (md && md.id) showModal(md.id)
    }

    // 渲染插件卡片。
    // 对接《设备对接API文档》GET /api/v1/plugins 返回字段：
    // public_name / size / modified / likes / dislikes / meta{name,description,version,author,icon,category,download_count}
    const renderPluginItems = (items) => {
        const items_el = document.querySelector('#plugin_store .plugin-items')
        items_el.innerHTML = '' //清空之前的内容
        if (!items || items.length === 0) {
            items_el.innerHTML = `<li style="padding:10px">${t('no_plugins_found')}</li>`
            return
        }
        const ledger = getInstalledPluginLedger()
        const frag = document.createDocumentFragment()
        items.forEach(plugin => {
            const meta = plugin.meta || {}
            const displayName = pluginDisplayName(plugin)
            const rec = ledger[pluginStableKey(plugin)]
            const updatable = !!(rec && pluginHasUpdate(rec, plugin))

            const li = document.createElement('li')
            li.className = 'plugin-item'

            // 名称(含版本徽标 + 安装状态徽标)
            const nameEl = document.createElement('div')
            nameEl.className = 'p-name plugin-title'
            nameEl.textContent = displayName
            if (meta.version) {
                const ver = document.createElement('span')
                ver.className = 'p-badge'
                ver.textContent = 'v' + meta.version
                nameEl.appendChild(ver)
            }
            if (updatable) {
                const b = document.createElement('span')
                b.className = 'p-badge p-badge-update'
                b.textContent = (rec.version && meta.version)
                    ? `${t('plugin_update_available')} ${rec.version}→${meta.version}`
                    : t('plugin_update_available')
                nameEl.appendChild(b)
            } else if (rec) {
                const b = document.createElement('span')
                b.className = 'p-badge p-badge-installed'
                b.textContent = t('plugin_installed')
                nameEl.appendChild(b)
            }
            li.appendChild(nameEl)

            // 作者 / 分类
            const metaParts = []
            if (meta.author) metaParts.push(`${t('plugin_author')}: ${meta.author}`)
            if (meta.category) metaParts.push(meta.category)
            if (metaParts.length) {
                const metaLine = document.createElement('div')
                metaLine.className = 'p-meta'
                metaLine.textContent = metaParts.join(' · ')
                li.appendChild(metaLine)
            }

            // 描述
            if (meta.description) {
                const desc = document.createElement('div')
                desc.className = 'p-desc'
                desc.textContent = meta.description
                li.appendChild(desc)
            }

            // 统计行：下载次数 / 更新时间
            const stats = document.createElement('div')
            stats.className = 'p-stats'
            const statParts = [`⬇ ${Number(meta.download_count || 0)}`]
            if (plugin.modified) {
                const d = new Date(plugin.modified)
                if (!isNaN(d.getTime())) statParts.push(d.toLocaleDateString('zh-cn'))
            }
            statParts.forEach(sp => {
                const s = document.createElement('span')
                s.textContent = sp
                stats.appendChild(s)
            })
            li.appendChild(stats)

            // 操作：一键安装 / 仅下载
            const actions = document.createElement('div')
            actions.className = 'actions'

            const installBtn = document.createElement('button')
            installBtn.textContent = updatable
                ? t('plugin_update_btn')
                : (rec ? t('plugin_reinstall_btn') : t('one_click_install'))
            if (updatable) installBtn.classList.add('p-update-btn')
            installBtn.onclick = () => {
                // 装/更新后: 载入服务端全量 plugins[] → 安装 → 持久化(含 [KANO_META])到服务端 custom_head。
                // 单纯写 localStorage 不够——换设备/清缓存就丢版本。ensurePluginsLoaded 保证不覆盖丢插件。
                const run = async () => {
                    try { await ensurePluginsLoaded() } catch { }
                    await installPluginFromStore(plugin.public_name, displayName, {
                        plugin,
                        replaceLocalNames: rec ? rec.local_names : [],
                    })
                    try {
                        const ch = document.querySelector('#custom_head')
                        const { result } = await setCustomHead(ch?.value?.trim() || '')
                        if (result === 'success') createToast(t('save_plugin_success_refresh') || '已保存到设备', 'green', 4000)
                        else createToast(t('plugin_save_fail_network') || '保存失败', 'red')
                    } catch { createToast(t('plugin_save_fail_network') || '保存失败', 'red') }
                }
                // 该项曾被识别为"名称相同但内容不一致"（可能用户改过），覆盖前二次确认。
                if (updatable && rec && rec.edited) {
                    if (window.confirm(t('plugin_update_overwrite_confirm'))) run()
                } else {
                    run()
                }
            }
            actions.appendChild(installBtn)

            if (plugin.download_url) {
                const dlBtn = document.createElement('button')
                dlBtn.textContent = t('only_download')
                dlBtn.onclick = () => downloadPluginFile(plugin.download_url)
                actions.appendChild(dlBtn)
            }
            li.appendChild(actions)

            frag.appendChild(li)
        })
        items_el.appendChild(frag)
    }

    // 下载插件文件
    const downloadPluginFile = (downloadUrl) => {
        const a = document.createElement('a')
        a.href = downloadUrl
        a.target = '_blank'
        a.style.display = 'none'
        document.body.appendChild(a)
        a.click()
        document.body.removeChild(a)
        createToast(t('download_ing'), 'pink')
    }

    const scrollToElementWithScrollContainerAndElement = ({ scrollContainer, el, highLightKeyWord }) => {
        // 计算 el 相对于 scrollContainer 的位置
        const topOffset = -15
        const elTop = el.getBoundingClientRect().top;
        const containerTop = scrollContainer.getBoundingClientRect().top;
        const relativeTop = elTop - containerTop + scrollContainer.scrollTop + topOffset;

        // 平滑滚动到该位置
        scrollContainer.scrollTo({
            top: relativeTop,
            behavior: 'smooth'
        });
        if (highLightKeyWord) {
            //高亮此插件
            let outerEl = el.parentElement
            outerEl.style.boxShadow = '0 0 4px 1px yellow'
            setTimeout(() => {
                outerEl.style.boxShadow = ''
            }, 5000);
        }
    }

    //搜索插件，滚动到合适位置
    const scrollToElement = (elementsName = '#plugin_store .plugin-title', keyword, highLightKeyWord = true) => {
        let found = false
        let foundList = []
        let scrollContainer = null
        document.querySelectorAll(elementsName).forEach(el => {
            const find = el.textContent?.toLowerCase()?.includes(keyword?.toLowerCase())
            if (find) {
                // 找到最近的可滚动容器
                scrollContainer = el.parentElement;
                while (scrollContainer && scrollContainer.scrollHeight <= scrollContainer.clientHeight) {
                    scrollContainer = scrollContainer.parentElement;
                }

                if (scrollContainer) {
                    scrollToElementWithScrollContainerAndElement({
                        scrollContainer, el, highLightKeyWord
                    })
                    foundList.push(el)
                    found = true
                } else {
                    found = false
                }
            }
        });

        console.log(foundList);

        if (scrollContainer) {
            if (foundList.length > 0) {
                scrollToElementWithScrollContainerAndElement({
                    scrollContainer,
                    el: foundList[0],
                    highLightKeyWord
                })
            }
        }

        return found
    }

    //插件市场
    const plugin_store_modal = document.querySelector('#plugin_store')
    plugin_store_modal.onclick = (e) => {
        e.stopPropagation()
        const pluginModal = document.querySelector('#PluginModal')
        const classList = Array.from(e?.target?.classList || [])
        const id = e.target.id
        if (classList && classList.includes('mask')) {
            if (id) {
                closeModal(`#${id}`);
                setTimeout(() => {
                    showModal('#PluginModal')
                }, 200);
            }
        }
    }

    const plugin_store = document.querySelector('#plugin_store_btn')
    const pluginsResultRes = []
    let timer_input = null

    // 插件商店免责声明门槛：首次进入需用户确认知晓风险后才放行(同意结果持久保存)。
    // 有用户因自身误操作导致问题,这里明确告知风险由用户自行承担。
    const PLUGIN_STORE_DISCLAIMER_KEY = 'kano_plugin_store_disclaimer_agreed'
    const hasAgreedPluginStoreDisclaimer = () => {
        try { return localStorage.getItem(PLUGIN_STORE_DISCLAIMER_KEY) === '1' } catch { return false }
    }
    // 仿照首次「用户协议」(initTerms)：必须手动输入确认短语证明确实读过,才能进入商店。
    const showPluginStoreDisclaimer = (onAgree) => {
        document.getElementById('kano_plugin_store_disclaimer')?.remove()
        const md = createModal({
            name: 'kano_plugin_store_disclaimer',
            isMask: true,
            noBlur: true, // 必须明确选择,点遮罩不算同意/不放行
            title: t('plugin_store_disclaimer_title'),
            contentStyle: 'font-size:12px',
            confirmBtnText: t('accept'),
            closeBtnText: t('decline'),
            onClose: () => true, // 不同意:仅关弹窗,不打开商店
            onConfirm: () => {
                const input = document.querySelector('#kano_plugin_store_confirm_text')
                // 没认真看就不放行：必须照抄确认短语
                if (!input || input.value.trim() != t('plugin_store_disclaimer_confirm_text')) {
                    createToast(t('plugin_store_disclaimer_unread'))
                    return false
                }
                try { localStorage.setItem(PLUGIN_STORE_DISCLAIMER_KEY, '1') } catch { }
                onAgree && onAgree()
                return true
            },
            content: `<div style="line-height:1.7;white-space:pre-wrap;max-height:50vh;overflow:auto">${t('plugin_store_disclaimer_body')}</div><div style="font-size:.9rem;margin-top:10px;"><span>${t('please_input')}:"${t('plugin_store_disclaimer_confirm_text')}"</span><input id="kano_plugin_store_confirm_text" type="text" style="width:100%;margin:6px 0;padding:6px;"></div>`
        })
        if (md && md.id) showModal(md.id)
    }

    plugin_store.onclick = (e) => {
        // 未同意免责声明前不打开商店;同意后回调里重新进入(此时标记已置位,直接放行)。
        if (!hasAgreedPluginStoreDisclaimer()) {
            showPluginStoreDisclaimer(() => plugin_store.onclick(e))
            return
        }
        //隐藏插件功能模态框
        const pluginModal = document.querySelector('#PluginModal')
        pluginModal.style.display = 'none'

        const plugin_store_close_btn = document.querySelector('#plugin_store_close_btn')
        plugin_store_close_btn.onclick = () => {
            closeModal('#plugin_store', 200, () => {
                showModal('#PluginModal')
            })
        }

        const pluginSearchInputEl = document.querySelector("#pluginSearchInput")
        if (pluginSearchInputEl) {
            const searchListEl = document.querySelector("#plugin_store .searchList")
            if (searchListEl) {
                pluginSearchInputEl.oninput = (e) => {
                    const keyword = e.target.value.trim()
                    const foundList = []
                    searchListEl.innerHTML = ''
                    if (pluginsResultRes.length > 0) {
                        const keyword_lower = keyword.toLowerCase()
                        pluginsResultRes.forEach(el => {
                            if (keyword_lower && pluginSearchText(el).includes(keyword_lower)) {
                                foundList.push(el)
                            }
                        })
                    }
                    if (foundList.length) {
                        searchListEl.style.display = 'block'
                        foundList.forEach(el => {
                            const itemEl = document.createElement("div")
                            itemEl.className = "searchListItem"
                            itemEl.textContent = pluginDisplayName(el)
                            itemEl.onclick = () => {
                                pluginSearchInputEl.value = pluginDisplayName(el)
                                document.querySelector("#pluginSearchBtn").click()
                            }
                            searchListEl.appendChild(itemEl)
                        })
                    } else {
                        searchListEl.style.display = 'none'
                    }
                }
                pluginSearchInputEl.onblur = () => {
                    timer_input && clearTimeout(timer_input)
                    timer_input = setTimeout(() => {
                        searchListEl.style.display = 'none'
                    }, 200);
                }
            }
        }
        showModal('#plugin_store')

        // 关联已装：把本功能上线前装的插件回填进更新台账（仅写本地，详见 reconcileInstalledPlugins）
        const reconcileBtn = document.querySelector('#plugin_reconcile_btn')
        if (reconcileBtn) reconcileBtn.onclick = () => reconcileInstalledPlugins()

        const updateAllBtn = document.querySelector('#plugin_update_all_btn')
        if (updateAllBtn) updateAllBtn.onclick = () => openUpdateAllModal()

        const items = document.querySelector('#plugin_store .plugin-items')
        //loading
        items.innerHTML = `
        <li style="padding-top: 15px;overflow:hidden">
            <strong class="green" style="text-align: center;margin: 10px auto;margin-top: 0; display: flex;flex-direction: column;padding: 40px;">
                <span style="font-size: 50px;" class="spin">🌀</span>
                <span style="font-size: 16px;padding-top: 10px;">loading...</span>
            </strong>
        </li>
        `
        const total = document.querySelector('#plugin_store .total')
        //加载插件（使用新的插件商店 API）
        pluginsResultRes.length = 0
        fetchWithTimeout(`${KANO_baseURL}/plugin/list`)
            .then(res => res.json())
            .then(({ result, data }) => {
                items.innerHTML = ''
                if (result === 'success' && data && data.length > 0) {
                    pluginsResultRes.push(...data)
                    total.innerHTML = `${t('plugin_modal_num')}: ${data.length}`
                    //分页
                    const pageSize = 10
                    const totalPages = Math.ceil(data.length / pageSize)
                    let pageNum = 0
                    const cur_page_el = document.querySelector('#plugin_store_cur_page')
                    const total_page_el = document.querySelector('#plugin_store_total_page')
                    cur_page_el.innerHTML = pageNum + 1
                    total_page_el.innerHTML = totalPages
                    renderPluginItems(data.slice(pageNum * pageSize, pageNum * pageSize + pageSize))

                    // 已安装插件的更新提示（卡片上也会标"可更新"徽标）
                    const storeUpdates = computePluginUpdates(data)
                    if (storeUpdates.length) {
                        createToast(`${t('plugin_updates_found')}（${storeUpdates.length}）`, 'pink', 5000)
                    }

                    // 自动关联（一次性）：检测到本地已装插件多于已跟踪项时，自动跑一次"关联已装"
                    // 启用更新检测，不再提示用户手动点。先置一次性标记，避免每次开商店重复尝试
                    // （成功时 reconcile 还会置 RECONCILE_DONE_KEY 双保险）。
                    try {
                        const ledgerCount = Object.keys(getInstalledPluginLedger()).length
                        if (Array.isArray(plugins) && plugins.length > ledgerCount &&
                            !localStorage.getItem(RECONCILE_DONE_KEY) &&
                            !localStorage.getItem('kano_reconcile_auto_done')) {
                            try { localStorage.setItem('kano_reconcile_auto_done', '1') } catch { }
                            reconcileInstalledPlugins(true)
                        }
                    } catch { }

                    //下一页
                    const nextPageBtn = document.querySelector('#plugin_store_next_page')
                    nextPageBtn.style.backgroundColor = totalPages <= 1 ? 'var(--dark-btn-disabled-color)' : ''
                    nextPageBtn.onclick = () => {
                        pageNum++
                        if (pageNum >= totalPages - 1) {
                            nextPageBtn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
                        } else {
                            nextPageBtn.style.backgroundColor = ''
                        }
                        if (pageNum >= totalPages) {
                            pageNum = totalPages - 1
                            return
                        }
                        prevageBtn.style.backgroundColor = ''
                        cur_page_el.innerHTML = pageNum + 1
                        total_page_el.innerHTML = totalPages
                        renderPluginItems(data.slice(pageNum * pageSize, pageNum * pageSize + pageSize))
                    }

                    //上一页
                    const prevageBtn = document.querySelector('#plugin_store_prev_page')
                    prevageBtn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
                    prevageBtn.onclick = () => {
                        pageNum--
                        if (pageNum <= 0) {
                            prevageBtn.style.backgroundColor = 'var(--dark-btn-disabled-color)'
                        } else {
                            prevageBtn.style.backgroundColor = ''
                        }
                        if (pageNum < 0) {
                            pageNum = 0
                            return
                        }
                        nextPageBtn.style.backgroundColor = ''
                        cur_page_el.innerHTML = pageNum + 1
                        total_page_el.innerHTML = totalPages
                        renderPluginItems(data.slice(pageNum * pageSize, pageNum * pageSize + pageSize))
                    }

                    //搜索插件
                    // data 是直接的插件数组 (来自 {result, data} 解构), 老代码错写成
                    // data.content.findIndex / data.content[0].name, 一点击就 TypeError
                    // 静默挂掉 —— 这里全部纠正成 data.* 直接访问。
                    const pluginSearchBtn = document.querySelector('#pluginSearchBtn')
                    pluginSearchBtn.onclick = () => {
                        const pluginSearchInput = document.querySelector('#pluginSearchInput')
                        const keyword = (pluginSearchInput.value || '').trim()

                        // 翻页按钮可用态 (复用,避免每个分支重复写)
                        const refreshPager = () => {
                            cur_page_el.innerHTML = pageNum + 1
                            total_page_el.innerHTML = totalPages
                            prevageBtn.style.backgroundColor = pageNum <= 0
                                ? 'var(--dark-btn-disabled-color)' : ''
                            nextPageBtn.style.backgroundColor = pageNum >= totalPages - 1
                                ? 'var(--dark-btn-disabled-color)' : ''
                        }

                        const scrollToFirstPage = () => {
                            pageNum = 0
                            renderPluginItems(data.slice(0, pageSize))
                            refreshPager()
                            // 渲染完先让浏览器排版一帧, 否则 querySelectorAll 命中不到新 DOM
                            if (data.length > 0) {
                                requestAnimationFrame(() => {
                                    scrollToElement('#plugin_store .plugin-title', pluginDisplayName(data[0]), false)
                                })
                            }
                        }

                        if (!keyword) {
                            return scrollToFirstPage()
                        }

                        const kwLower = keyword.toLowerCase()
                        const cur_index = data.findIndex(p =>
                            pluginSearchText(p).includes(kwLower)
                        )

                        if (cur_index === -1) {
                            createToast(`${t('no_plugins_found')}：${keyword}`, 'red')
                            // 找不到不要把用户拽回第 1 页,他自己看到的页签更连贯
                            return
                        }

                        pageNum = Math.floor(cur_index / pageSize)
                        renderPluginItems(data.slice(pageNum * pageSize, pageNum * pageSize + pageSize))
                        refreshPager()
                        requestAnimationFrame(() => {
                            scrollToElement('#plugin_store .plugin-title', keyword)
                        })
                    }

                    const plugin_search_reset_btn = document.querySelector('#pluginSearchResetBtn')
                    plugin_search_reset_btn.onclick = () => {
                        const pluginSearchInput = document.querySelector('#pluginSearchInput')
                        pluginSearchInput.value = '';
                        pluginSearchBtn.click() //触发搜索
                    }

                } else {
                    items.innerHTML = `<li style="padding:10px">${t('no_plugins_found')}</li>`
                }
            })
            .catch(err => {
                console.error(err)
                items.innerHTML = `<li style="padding:10px">${t('error_loading_plugins')}</li>`
            })

    }

    const handlePluginStoreSearchInput = (e) => {
        if (e.code.toLowerCase() == 'enter') {
            const pluginSearchBtn = document.querySelector('#pluginSearchBtn')
            if (pluginSearchBtn) {
                pluginSearchBtn.click()
            }
        }
    }

    const initTerms = async () => {
        if (!(await initRequestData())) {
            return null
        }
        // 用户协议
        const md = createModal({
            name: "kano_terms",
            noBlur: true,
            isMask: true,
            title: t('useTermsTitle'),
            contentStyle: "font-size:12px",
            confirmBtnText: t('accept'),
            closeBtnText: t('decline'),
            onClose: () => {
                createToast(t('please_accept_terms'))
                return false
            },
            onConfirm: () => {
                const text = document.querySelector("#kano_term_confirm_text")
                // 哎呀，你怎么又没认真看😯
                if (text.value.trim() != t("term_confirm_text")) {
                    createToast(t('please_read_terms'))
                    return false
                }
                fetchWithTimeout(`${KANO_baseURL}/accept_terms`, {
                    method: "post",
                    headers: common_headers,
                }).then(r => r.json()).then(res => {
                    if (res.result == "success") {
                        createToast(t('accept'))
                    }
                }).finally((res) => {
                    //同意后检查弱口令
                    initCheckWeakToken()
                })
                return true
            },
            content: `${t('useTerms')}<div style="font-size: .9rem;margin-top: 10px;"><span>${t('please_input')}:"${t('term_confirm_text')}"</span><input id="kano_term_confirm_text" type="text" style="width: 100%;margin: 6px 0;padding: 6px;"></div>`
        })
        const cache = localStorage.getItem('read_terms')
        try {
            if (await getTermsAcceptance()) {
                if (cache != "1") {
                    localStorage.setItem('read_terms', '1')
                }
                return
            }
            showModal(md.id)
        } catch {
            if (cache != "1" && cache != null && cache != undefined) {
                showModal(md.id)
            }
        }
    }
    initTerms()

    const initCheckWeakToken = async () => {
        if (!isNeedToken) {
            document.querySelector('#weak_token_toast')?.remove()
            return null
        }
        if (!(await initRequestData())) {
            return null
        }

        // 没同意用户许可就不要显示
        if (!(await getTermsAcceptance())) {
            return null
        }

        if (await checkWeakToken()) {
            const stor_name = 'weakTokenToastLater'
            const threeDaysMill = 259200000
            try {
                const now_exp = localStorage.getItem(stor_name)
                if (now_exp) {
                    if (now_exp - Date.now() > 0) {
                        const t = new Date(now_exp - Date.now())
                        console.log(`弱口令弹窗还剩：${t.getTime() / 1000 / 60 / 60 / 24} 天`);
                        //三天内不提示
                        return
                    }
                } else {
                    throw new Error("now_exp为空")
                }
            } catch {
                console.error("weakTokenToastLater格式不合法,即将删除此stor");
                localStorage.removeItem(stor_name)
            }
            const { el, close } = createFixedToast('weak_token_toast', `
                <div style="pointer-events:all;width:80vw;max-width:300px;">
                <div class="title" style="margin:0" data-i18n="system_notice">${t('system_notice')}</div>
                <p>${t("weak_token_detected")}</p>
                <div style="display:flex;gap:10px">
                    <button id="close_weak_token_toast_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="change_token_now">${t("change_token_now")}</button>
                    <button id="close_3_days_weak_token_toast_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="three_days_later">${t("three_days_later")}</button>
                </div>
                </div>
                `, 'red')
            const btn = el.querySelector('#close_weak_token_toast_btn')
            const btn3Days = el.querySelector('#close_3_days_weak_token_toast_btn')

            if (!btn) {
                close()
                return
            }
            btn.onclick = () => {
                close()
                showModal("#changeTokenModal")
            }

            if (!btn3Days) {
                close()
                return
            }
            btn3Days.onclick = () => {
                localStorage.setItem(stor_name, Date.now() + threeDaysMill)
                createToast(t('three_days_later_info'))
                close()
            }
        }
    }
    initCheckWeakToken()

    // 获取消息（使用插件商店通知 API）
    // 后端 /api/plugin/notifications 已改为"纯透传代理", 原样返回中央服务器结构:
    //   { message: {id,title,content,created_at}|null, has_read_message: bool }
    // 不再是旧的 { result:'success', data:[...] }。前端据此判断是否有未读。
    const initMessage = async () => {
        if (!(await initRequestData())) {
            return null
        }
        try {
            const notificationsResponse = await (await fetch(`${KANO_baseURL}/plugin/notifications`, {
                headers: common_headers
            })).json()

            // has_read_message=true 表示本设备已读过 -> 视为无未读; message 为空也无未读
            if (!notificationsResponse || notificationsResponse.has_read_message) {
                return
            }

            const notification = notificationsResponse.message
            if (!notification || !notification.content) return

            // 过滤掉远程任何的 script 脚本，防止远程任意代码自动执行
            const { text } = parseDOM(notification.content)
            // 远端通知自带标题时优先显示, 没有就回退到本地 system_notice 翻译;
            // 远端标题是运行时下发的纯文本, 不挂 data-i18n 避免语言切换被覆盖。
            const hasRemoteTitle = !!(notification.title && String(notification.title).trim())
            const titleHTML = hasRemoteTitle
                ? `<div class="title" style="margin:0">${parseDOM(notification.title).text}</div>`
                : `<div class="title" style="margin:0" data-i18n="system_notice">${t('system_notice')}</div>`
            const { el, close } = createFixedToast('kano_message', `
                <div style="pointer-events:all;width:80vw;max-width:300px">
                    ${titleHTML}
                    <div style="margin:10px 0" id="kano_message_inner">${text}</div>
                    <div style="text-align:right">
                        <button style="font-size:.64rem" id="close_message_btn" data-i18n="pay_btn_dismiss">${t('pay_btn_dismiss')}</button>
                    </div>
                </div>
                `)
            const btn = el.querySelector('#close_message_btn')
            if (!btn) {
                close()
                return
            }
            btn.onclick = async () => {
                try {
                    await fetch(`${KANO_baseURL}/plugin/notification/read`, {
                        method: 'POST',
                        headers: {
                            ...common_headers,
                            'Content-Type': 'application/json'
                        },
                        body: JSON.stringify({ id: notification.id })
                    })
                } catch { }
                close()
            }
        } catch { }
    }
    initMessage()

    // 启动时检测已安装的商店插件是否有更新（仅当本地装过商店插件才发起请求，
    // 复用现有 /api/plugin/list，不新增服务端接口）。
    // 自动重绑"装着但完全没有版本号数据"的孤儿插件块: 在 custom_head 里存在、但没有被任何台账
    // 条目以 local_names 跟踪的本地块, 按名字命中商店后登记为可更新(pending+0.0.0+edited)。
    // 只新建条目、绝不覆盖已有条目(已有的交给 prune/正常检测); 绑过即被跟踪, 每次启动跑都安全。
    // edited:true 让用户点更新前二次确认"会用商店版本覆盖本地内容", 防止同名自写插件被误覆盖。
    const autoRebindOrphans = (localNamesSet, storeList) => {
        if (!localNamesSet || !localNamesSet.size || !Array.isArray(storeList) || !storeList.length) return
        const ledger = getInstalledPluginLedger()
        const tracked = new Set()
        for (const k in ledger) {
            const rec = ledger[k]
            if (rec && Array.isArray(rec.local_names)) rec.local_names.forEach(n => tracked.add(n))
        }
        let count = 0
        storeList.forEach(cur => {
            if (ledger[pluginStableKey(cur)]) return // 已有台账条目 -> 不覆盖
            const hits = pluginNameCandidates(cur).filter(n => localNamesSet.has(n) && !tracked.has(n))
            if (!hits.length) return
            recordInstalledPlugin(cur, hits, { pending: true, version: '0.0.0', edited: true })
            hits.forEach(n => tracked.add(n))
            count++
        })
        if (count) console.log(`[plugin] 自动重绑无版本数据的插件: ${count}`)
    }

    // 启动时静默修复「同一插件名多版本并存」(更新残留 / txt→js 漏删等)。
    // 无需用户打开「插件功能」再点保存；检测到同名多块后 last-wins 去重并写回服务端。
    // 返回 { text, blocks, healed }。
    const healDuplicatePluginBlocks = async (rawText) => {
        const raw = String(rawText || '')
        const parsed = parsePluginBlocks(raw)
        if (parsed.length < 2) {
            return { text: raw, blocks: parsed, healed: false }
        }
        const nameCount = {}
        parsed.forEach(b => {
            if (!b || !b.name) return
            nameCount[b.name] = (nameCount[b.name] || 0) + 1
        })
        const hasDup = Object.keys(nameCount).some(k => nameCount[k] > 1)
        if (!hasDup) {
            return { text: raw, blocks: parsed, healed: false }
        }
        const blocks = dedupePluginBlocksLastWins(parsed)
        const cleaned = serializePluginBlocks(blocks)
        try {
            const { result } = await setCustomHead(cleaned.trim())
            if (result === 'success') {
                console.log('[plugin] 已自动合并同名多版本插件块:', Object.keys(nameCount).filter(k => nameCount[k] > 1).join(', '))
                try {
                    createToast(t('plugin_dup_healed') || '已自动清理重复插件版本', 'green', 4000)
                } catch { }
                return { text: cleaned, blocks, healed: true }
            }
        } catch (e) {
            console.warn('[plugin] 自动去重写回失败', e)
        }
        // 写回失败时内存仍用去重结果, 至少本会话列表正确
        return { text: cleaned, blocks, healed: false }
    }

    const initPluginUpdateCheck = async () => {
        if (!(await initRequestData())) return null
        // 解析服务端 custom_head 的插件块(含 META)。
        const localNames = new Set()
        let headBlocks = []
        try {
            const { text } = await (await fetch(`${KANO_baseURL}/get_custom_head`, { headers: common_headers })).json()
            // Plan B 一次性迁移: 把老插件的版本(本地台账)就地写进 custom_head 的 META, 并持久化到服务端。
            // 之后换设备/清缓存都能从 custom_head 读到版本, 不再从 0.0.0 起。仅在本机有台账版本时才会改写。
            let headText = text || ''
            try {
                const mig = migrateHeadMeta(headText)
                if (mig.changed) {
                    const { result } = await setCustomHead(mig.text.trim())
                    if (result === 'success') { headText = mig.text; console.log('[plugin] 已迁移版本到 custom_head META') }
                }
            } catch { }
            // 自动去重双版本(无需用户手动打开插件功能再保存)
            try {
                const healed = await healDuplicatePluginBlocks(headText)
                headText = healed.text
                headBlocks = healed.blocks
            } catch {
                headBlocks = parsePluginBlocks(headText)
            }
            headBlocks.forEach(b => { if (b.name) localNames.add(b.name) })
        } catch { }
        // 既没有本地插件块、也没有任何台账 -> 无事可做(避免无谓请求商店)。
        if (!localNames.size && !Object.keys(getInstalledPluginLedger()).length) return null
        // Plan B: 先用 custom_head 里的 META 同步台账(版本权威来源, 自愈被清空/漂移的台账),
        // 再按"服务端实际已装"清掉已删插件残留。
        syncLedgerWithBlocks(headBlocks)
        pruneLedgerAgainstLocal(localNames)
        try {
            const { result, data } = await (await fetchWithTimeout(`${KANO_baseURL}/plugin/list`)).json()
            if (result !== 'success' || !Array.isArray(data)) return
            // 自动重绑"完全没有版本号数据"的孤儿块(按名字命中商店, 登记为可更新, 一更新即复原)。
            autoRebindOrphans(localNames, data)
            const updates = computePluginUpdates(data)
            if (!updates.length) return

            const names = updates.map(u => u.rec.display || u.cur && pluginDisplayName(u.cur)).filter(Boolean).join('、')
            const { el, close } = createFixedToast('plugin_update_notice', `
                <div style="pointer-events:all;width:80vw;max-width:300px">
                    <div class="title" style="margin:0">${t('plugin_store')}</div>
                    <p style="margin:10px 0">${t('plugin_updates_found')}（${updates.length}）<br><span style="opacity:.75;font-size:.9em">${names}</span></p>
                    <div style="display:flex;gap:10px">
                        <button id="open_plugin_store_btn" style="width:100%;font-size:.64rem;margin-top:5px">${t('plugin_view_updates')}</button>
                        <button id="dismiss_plugin_update_btn" style="width:100%;font-size:.64rem;margin-top:5px">${t('pay_btn_dismiss')}</button>
                    </div>
                </div>
                `)
            // "查看"直接唤起"更新全部"模态框(内部 runUpdateAll 会先 ensurePluginsLoaded
            // 载入服务端全量 plugins[], 再安全替换旧版本, 不会误删其它插件)。
            el.querySelector('#open_plugin_store_btn')?.addEventListener('click', () => {
                close()
                openUpdateAllModal()
            })
            el.querySelector('#dismiss_plugin_update_btn')?.addEventListener('click', () => close())
        } catch (e) {
            console.error(e)
        }
    }
    initPluginUpdateCheck()

    let clearUppBtnCounter = 0
    let clearUppBtnTimer = null
    const clearAPPUploadData = async () => {
        clearUppBtnCounter++
        if (clearUppBtnCounter <= 3) {
            clearUppBtnTimer && clearTimeout(clearUppBtnTimer)
            clearUppBtnTimer = setTimeout(() => {
                clearUppBtnCounter = 0
            }, 5000);
            return createToast(
                t('clear_uploads_confirm_times', '还需点击 {num} 次确认')
                    .replace('{num}', String(4 - clearUppBtnCounter)),
                'pink',
                3000
            )
        }
        clearUppBtnCounter = 0

        try {
            const res = await fetchWithTimeout(`${KANO_baseURL}/delete_all_uploads_data`, {
                method: 'post',
                headers: common_headers
            })
            if (!res || !res.ok) throw new Error(`HTTP ${res ? res.status : '0'}`)
            const { result, deleted_list } = await res.json()
            if (result != "success") {
                createToast(t("toast_oprate_failed"), "red")
                return
            }
            if (deleted_list) {
                let listString = ''
                for (let key in deleted_list) {
                    listString += `${key}: <b>${deleted_list[key] ? 'OK' : "FAILED"}</b><br>`
                }
                if (listString.trim() == '') {
                    createToast(t('toast_oprate_success'), '')
                    return
                }
                const { el, close } = createFixedToast('kano_del_appdata_success', `
                    <div style="pointer-events:all;width:80vw;max-width:400px;">
                    <div class="title" style="margin:0" data-i18n="system_notice">${t('system_notice')}</div>
                    <p>${listString}</p>
                    <div style="display:flex;gap:10px">
                        <button id="confirm_kano_del_appdata_toast_btn" style="width:100%;font-size:.64rem;margin-top:5px" data-i18n="close_btn">${t("close_btn")}</button>
                    </div>
                    </div>
                    `, 'red')
                const close_btn = el.querySelector("#confirm_kano_del_appdata_toast_btn")

                if (close_btn) {
                    close_btn.onclick = () => {
                        close()
                    }
                }
            } else {
                createToast(t('toast_oprate_success'), '')
            }
        } catch (error) {
            console.error('clear uploaded files failed', error)
            createToast(t('toast_opration_failed_network'), 'red')
        }
    }

    //初始化休眠选项卡     
    const initSleepTime = async () => {
        const target = document.querySelector("#SLEEP_TIME")
        if (!target) return
        if (!(await initRequestData())) {
            target.disabed = true
            target.style.background = "var(--dark-btn-disabled-color)"
            return null
        }
        target.disabed = false
        target.style.background = ""
        // 从设备获取数据
        const { sleep_sysIdleTimeToSleep } = await getData(new URLSearchParams({
            cmd: "sleep_sysIdleTimeToSleep"
        }))
        if (sleep_sysIdleTimeToSleep == "") {
            target.style.display = 'none'
        } else {
            target.style.display = ''
        }
        target.value = sleep_sysIdleTimeToSleep

    }
    initSleepTime()

    const changeSleepTime = async (e) => {
        if (!(await initRequestData())) {
            createToast(t("toast_need_login"), 'red');
            e.preventDefault()
            return false;
        }
        const target = e.target
        if (!target) return

        try {

            const res = await postData(await login(), {
                goformId: "SET_WIFI_SLEEP_INFO",
                sleep_sysIdleTimeToSleep: target.value
            })

            const { result } = await res.json()

            if (result != "success") {
                throw new Error("fail!")
            }

            createToast(t('toast_oprate_success'), 'green')
            initSleepTime()
        } catch {
            createToast(t('toast_oprate_failed'), 'red')
        }
    }

    const pdpTypeMap = { 1: 'IP', 2: 'IPv6', 3: 'IPv4v6' }
    const pdpTypeReverseMap = { 'IP': 1, 'IPv6': 2, 'IPv4v6': 3 }
    const authModeMap = { 0: 'none', 1: 'PAP', 2: 'CHAP', 3: 'PAP/CHAP' }
    const authModeReverseMap = { 'none': 0, 'PAP': 1, 'CHAP': 2, 'PAP/CHAP': 3 }

    const findActiveApn = (data) => {
        if (!data) return null
        const isAuto = data.apn_mode?.apn_mode === 0
        const list = isAuto
            ? (data.auto_apn_list?.apnListArray || [])
            : (data.manu_apn_list?.apnListArray || [])
        const enabledId = data.enabled_id?.profileId
        return list.find(item => item.profileId === enabledId) || list[0] || null
    }

    const renderAPNViewModalContet = (item) => {
        const APNViewModal = document.querySelector('#APNViewModal')
        if (!APNViewModal || !item) return
        const profileNameEl = APNViewModal.querySelector('input[name="profile_name"]')
        const apnEl = APNViewModal.querySelector('input[name="apn"]')
        const unameEl = APNViewModal.querySelector('input[name="username"]')
        const pwdEl = APNViewModal.querySelector('input[name="password"]')
        const authMethodEl = APNViewModal.querySelector('input[name="auth_method"]')
        const pdpMethodEl = APNViewModal.querySelector('input[name="pdp_method"]')

        if (profileNameEl) profileNameEl.value = item.profilename || ""
        if (apnEl) apnEl.value = item.wanapn || ""
        if (unameEl) unameEl.value = item.username || ""
        if (pwdEl) pwdEl.value = ""
        if (authMethodEl) authMethodEl.value = (authModeMap[item.pppAuthMode] || 'none').toLowerCase()
        if (pdpMethodEl) pdpMethodEl.value = pdpTypeMap[item.pdpType] || 'IPv4v6'
    }

    const renderAPNEditModalContet = (item = {}) => {
        const APNEditModal = document.querySelector('#APNEditModal')
        if (!APNEditModal) return
        const profileNameEl = APNEditModal.querySelector('input[name="profile_name"]')
        const apnEl = APNEditModal.querySelector('input[name="apn"]')
        const unameEl = APNEditModal.querySelector('input[name="username"]')
        const pwdEl = APNEditModal.querySelector('input[name="password"]')
        const authMethodEl = APNEditModal.querySelector('select[name="auth_method"]')
        const pdpMethodEl = APNEditModal.querySelector('select[name="pdp_method"]')

        if (profileNameEl) profileNameEl.value = item.profilename || ""
        if (apnEl) apnEl.value = item.wanapn || ""
        if (unameEl) unameEl.value = item.username || ""
        if (pwdEl) pwdEl.value = ""
        if (authMethodEl) authMethodEl.value = authModeMap[item.pppAuthMode] || 'none'
        if (pdpMethodEl) pdpMethodEl.value = pdpTypeMap[item.pdpType] || 'IP'
    }

    //APN手动与自动切换的点击事件
    const onChangeIsAutoFrofile = async (flag) => {
        const autoProfileEl = document.querySelector('#APNManagementForm #autoProfileEl')
        const profileEl = document.querySelector('#APNManagementForm #profileEl')
        if (autoProfileEl && profileEl) {
            if (flag) {
                autoProfileEl.style.display = ""
                profileEl.style.display = "none"
            } else {
                autoProfileEl.style.display = "none"
                profileEl.style.display = ""
            }
        }
    }

    const getAPNEditFormData = ({ method = "add", profileId = "" } = {}) => {
        const APNEditModal = document.querySelector('#APNEditModal')
        if (!APNEditModal) return null

        const profileNameEl = APNEditModal.querySelector('input[name="profile_name"]') || {}
        const apnEl = APNEditModal.querySelector('input[name="apn"]') || {}
        const unameEl = APNEditModal.querySelector('input[name="username"]') || {}
        const pwdEl = APNEditModal.querySelector('input[name="password"]') || {}
        const authMethodEl = APNEditModal.querySelector('select[name="auth_method"]') || {}
        const pdpMethodEl = APNEditModal.querySelector('select[name="pdp_method"]') || {}

        if (!profileNameEl.value?.trim() || !apnEl.value?.trim()) return null

        const data = {
            profilename: profileNameEl.value.trim(),
            wanapn: apnEl.value.trim(),
            username: unameEl.value?.trim() || "",
            password: pwdEl.value?.trim() || "",
            pdpType: pdpTypeReverseMap[pdpMethodEl.value] || 3,
            pppAuthMode: authModeReverseMap[authMethodEl.value] || 0,
        }

        if (method === "mod" && profileId) {
            data.profileId = profileId
        }

        return data
    }

    const initAPNManagement = async () => {
        const btn = document.querySelector('#APNManagement')
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            btn.style.background = "var(--dark-btn-disabled-color)"
            return null
        }
        btn.style.background = ""
        const renderData = async () => {
            showModal('#APNManagementModal')
            const res = await getAPNData()
            if (!res) {
                createToast(t('toast_oprate_failed'), 'red')
                return
            }

            const APNManagementFormEl = document.querySelector('#APNManagementForm')
            const APNManagementForm = document.querySelector('#APNManagementForm .content')
            if (!APNManagementForm) return

            const isAuto = res.apn_mode?.apn_mode === 0
            const manuList = res.manu_apn_list?.apnListArray || []
            const enabledId = res.enabled_id?.profileId || ""
            const activeItem = findActiveApn(res)

            const autoProfileEl = APNManagementForm.querySelector('#autoProfileEl')
            const profileEl = APNManagementForm.querySelector('#profileEl')
            if (autoProfileEl && profileEl) {
                if (isAuto) {
                    autoProfileEl.style.display = ""
                    profileEl.style.display = "none"
                } else {
                    autoProfileEl.style.display = "none"
                    profileEl.style.display = ""
                }
            }

            const currentAPNEl = APNManagementForm.querySelector('span[name="apn_wan_apn"]')
            if (currentAPNEl && activeItem) {
                currentAPNEl.textContent = activeItem.wanapn + ` (${activeItem.profilename})`
            }

            const autoApnModeEl = APNManagementForm.querySelector('#autoAPNMode')
            const apnModeEl = APNManagementForm.querySelector('#apnMode')
            if (apnModeEl) {
                autoApnModeEl.checked = isAuto
                apnModeEl.checked = !isAuto
            }

            const autoProfile = APNManagementForm.querySelector('#autoProfile')
            if (autoProfile && activeItem) {
                autoProfile.innerHTML = activeItem.profilename
                const option = document.createElement('option')
                option.value = activeItem.profileId
                option.textContent = activeItem.profilename
                autoProfile.appendChild(option)
            }

            const profile = APNManagementForm.querySelector('select[name="profile"]')
            if (profile) {
                profile.innerHTML = ''
                let selectedIndex = -1
                manuList.forEach((item, i) => {
                    const option = document.createElement('option')
                    option.value = item.profileId
                    option.textContent = item.profilename
                    profile.appendChild(option)
                    if (item.profileId === enabledId) {
                        selectedIndex = i
                    }
                })
                if (selectedIndex === -1 && manuList.length > 0) {
                    selectedIndex = 0
                }
                profile.selectedIndex = selectedIndex
            }

            renderAPNViewModalContet(activeItem)

            const onSaveProfile = (method = "add", profileId = "") => {
                return async (e) => {
                    e.preventDefault()
                    if (!(await initRequestData())) {
                        createToast(t("toast_need_login"), 'red')
                        return false
                    }

                    const formData = getAPNEditFormData({ method, profileId })
                    if (!formData) {
                        createToast(t("please_input_full_profile"), 'red')
                        return
                    }

                    try {
                        let saveRes
                        if (method === "add") {
                            saveRes = await addManuApn(formData)
                        } else {
                            saveRes = await modifyManuApn(formData)
                        }
                        if (saveRes && saveRes.success) {
                            createToast(t('toast_save_success'), 'green')
                            closeModal('#APNEditModal', 300, () => {
                                showModal('#APNManagementModal')
                                renderData()
                            })
                        } else {
                            createToast(t('toast_save_failed'), 'red')
                        }
                    } catch (e) {
                        createToast(t('toast_save_failed'), 'red')
                    }
                }
            }

            const addAPNBtn = APNManagementForm.querySelector('#addAPNProfile')
            if (addAPNBtn) addAPNBtn.onclick = async (e) => {
                e.preventDefault()
                const title = document.querySelector('#APNEditModal #APN_MOD_TITLE')
                if (title) title.textContent = t("add_apn")
                if (!(await initRequestData())) {
                    createToast(t("toast_need_login"), 'red')
                    return false
                }
                closeModal('#APNManagementModal', 300, () => {
                    showModal('#APNEditModal')
                    renderAPNEditModalContet({
                        profilename: "",
                        wanapn: "",
                        username: "",
                        password: "",
                        pppAuthMode: 0,
                        pdpType: 1,
                    })
                    const submitBtn = document.querySelector('#APNEditModal button[name="submit"]')
                    if (submitBtn && APNManagementFormEl) {
                        submitBtn.onclick = onSaveProfile("add")
                    }
                })
            }

            const editAPNBtn = APNManagementForm.querySelector('#editAPNProfile')
            if (editAPNBtn) editAPNBtn.onclick = async (e) => {
                e.preventDefault()
                const title = document.querySelector('#APNEditModal #APN_MOD_TITLE')
                if (title) title.textContent = t("edit_apn")
                if (!(await initRequestData())) {
                    createToast(t("toast_need_login"), 'red')
                    return false
                }
                const profileSelect = APNManagementForm.querySelector('#profileEl select[name="profile"]')
                if (!profileSelect) return
                const selectedProfileId = profileSelect.value
                const selectedItem = manuList.find(item => item.profileId === selectedProfileId)
                if (!selectedItem) {
                    createToast(t('toast_oprate_failed'), 'red')
                    return
                }
                closeModal('#APNManagementModal', 300, () => {
                    showModal('#APNEditModal')
                    renderAPNEditModalContet(selectedItem)
                    const submitBtn = document.querySelector('#APNEditModal button[name="submit"]')
                    if (submitBtn && APNManagementFormEl) {
                        submitBtn.onclick = onSaveProfile("mod", selectedProfileId)
                    }
                })
            }

            const delAPNBtn = APNManagementForm.querySelector('#delAPNProfile')
            if (delAPNBtn) delAPNBtn.onclick = async (e) => {
                e.preventDefault()
                if (!(await initRequestData())) {
                    createToast(t("toast_need_login"), 'red')
                    return false
                }
                const profileSelect = APNManagementForm.querySelector('#profileEl select[name="profile"]')
                if (!profileSelect) return
                const selectedProfileId = profileSelect.value
                if (!selectedProfileId) {
                    createToast(t('please_select_apn_profile'), 'red')
                    return
                }
                try {
                    const delRes = await deleteManuApn(selectedProfileId)
                    if (delRes && delRes.success) {
                        createToast(t('toast_delete_success'), 'green')
                        renderData()
                    } else {
                        createToast(t('toast_delete_failed'), 'red')
                    }
                } catch (e) {
                    createToast(t('toast_delete_failed'), 'red')
                }
            }

            const submitBtn = APNManagementFormEl.querySelector('button[name="submit"]')
            if (submitBtn && APNManagementFormEl) {
                submitBtn.onclick = async (e) => {
                    e.preventDefault()
                    if (!(await initRequestData())) {
                        createToast(t("toast_need_login"), 'red')
                        return false
                    }
                    const autoAPNModeEl = APNManagementForm.querySelector('#autoAPNMode')
                    let isAutoMode = autoAPNModeEl.checked
                    let profileId = ""

                    if (!isAutoMode) {
                        const manualProfile = APNManagementForm.querySelector('#manualProfile')
                        if (manualProfile) {
                            profileId = manualProfile.value
                        }
                    }

                    if (!isAutoMode && !profileId) {
                        return createToast(t('please_select_apn_profile'), 'red')
                    }

                    try {
                        const switchRes = await switchAPNAuto({ isAuto: isAutoMode, profileId })
                        if (switchRes && switchRes.success) {
                            createToast(t('toast_oprate_success'), 'green')
                            renderData()
                        } else {
                            createToast(t('toast_oprate_failed'), 'red')
                        }
                    } catch (e) {
                        createToast(t('toast_oprate_failed'), 'red')
                    }
                }
            }
        }
        btn.onclick = renderData
    }
    initAPNManagement()

    //查看APN
    const onViewAPNProfile = async (e) => {
        e.preventDefault()
        if (!(await initRequestData())) {
            createToast(t("toast_need_login"), 'red');
            return false;
        }
        closeModal('#APNManagementModal', 300, () => {
            showModal('#APNViewModal')
            //异步加载数据

        })
    }

    const fetchUSBStatusList = async (el) => {
        try {
            const res = await (await fetchWithTimeout(`${KANO_baseURL}/usb_status`, {
                method: "GET",
                headers: common_headers
            })).json()
            if (!res) { throw new Error('No data') }
            const d = res.details || {}
            const devices = d.devices || []
            const mode = d.typec_mode || ''
            const isGadgetMode = mode === 'gadget'
            const isHostMode = mode === 'host'
            // USB 状态按"实际连接"读取, 不只看 Type-C 角色:
            //   - gadget: data_role=device 充电时也成立, 必须 connect=1 才算真的连了电脑;
            //   - host:   要真的扫到外接设备才算接了外设;
            //   - 否则(含 typec 读取失败)显示未连接/未知, 不再无脑写"连接电脑/接外设"。
            const connected = isGadgetMode ? (d.connected == 1) : (devices.length > 0)
            let modeExp
            if (isGadgetMode) modeExp = connected ? t('device_usb_exp') : t('usb_gadget_idle')
            else if (isHostMode) modeExp = connected ? t('host_usb_exp') : t('usb_host_idle')
            else modeExp = t('usb_status_unknown')
            let infoHtml = `<div style="display:flex;margin-bottom:10px;flex-direction:column;gap:4px;">`
            infoHtml += `<div>${t('usb_status')}：${modeExp}</div>`
            if (d.usb2rj45) infoHtml += `<div>USB→RJ45：${d.usb2rj45 == 1 ? '✅' : '❌'}</div>`
            infoHtml += `</div>`

            if (devices.length > 0) {
                infoHtml += `<ul class="deviceList" style="display:flex;flex-direction:column;gap:10px;">`
                devices.forEach(device => {
                    infoHtml += `<li style="padding:10px;">`
                    infoHtml += `<div>${t('path')}：${device.path || '-'}</div>`
                    if (device.product) infoHtml += `<div>${t('device_name')}：${device.product}</div>`
                    if (device.manufacturer) infoHtml += `<div>${t('manufacturer') || '厂商'}：${device.manufacturer}</div>`
                    if (device.vid) infoHtml += `<div>VID：${device.vid} / PID：${device.pid || '-'}</div>`
                    if (device.speed) infoHtml += `<div>${t('speed')}：${formatSpeed(device.speed)}</div>`
                    infoHtml += `</li>`
                })
                infoHtml += `</ul>`
            } else {
                infoHtml += `<div style="text-align:center;padding:20px 0">${t('no_usb_list')}</div>`
            }
            el.innerHTML = infoHtml
        } catch {
            el.innerHTML = `<div style="text-align:center;padding:20px 0">${t('no_usb_list')}</div>`
        }
    }

    //usb管理
    let stopRefreshUSBStatusInterval = null
    const initUSBStatusManagementBtn = async () => {
        const btn = document.querySelector('#USBStatusManagement')
        if (!(await initRequestData())) {
            btn.onclick = () => createToast(t('toast_please_login'), 'red')
            return null
        }
        btn.onclick = async () => {
            showModal('#USBStatusModal')
            //加载数据
            const el = document.querySelector('#USBStatusModal .content')
            if (!el) return
            el.innerHTML = `<div style="text-align:center;padding:20px 0">Loading...</div>`
            stopRefreshUSBStatusInterval && stopRefreshUSBStatusInterval()
            fetchUSBStatusList(el)
            stopRefreshUSBStatusInterval = requestInterval(() => fetchUSBStatusList(el), REFRESH_TIME + 1000)
        }
    }
    initUSBStatusManagementBtn()

    const closeUSBStatusModal = () => {
        closeModal('#USBStatusModal', 300, () => {
            stopRefreshUSBStatusInterval && stopRefreshUSBStatusInterval()
        })
    }

    const handleOpenUploadFilesList = async () => {
        if (!(await initRequestData())) {
            createToast(t('toast_please_login'), 'red')
            return null
        }
        const listEl = document.querySelector('#UPLOAD_FILES_LIST')
        const countEl = document.querySelector('#UPLOAD_FILES_COUNT')
        if (!listEl) return
        listEl.innerHTML = `<div style="text-align:center;padding:20px;color:#888;">${t('loading') || '加载中...'}</div>`
        showModal('#UploadFilesModal')
        try {
            const res = await (await fetchWithTimeout(`${KANO_baseURL}/list_uploads`, { headers: common_headers })).json()
            const files = Array.isArray(res?.files) ? res.files : []
            countEl && (countEl.innerHTML = ` (${files.length})`)
            if (files.length == 0) {
                listEl.innerHTML = `<div style="text-align:center;padding:20px;color:#888;">${t('upload_no_files') || '暂无文件'}</div>`
                return
            }
            // 每行: 缩略图 + 文件名/大小 + "选用为背景" + "删除"
            listEl.innerHTML = files.map(f => {
                const fullUrl = `${KANO_baseURL}${f.url}`
                const sizeStr = formatBytes(f.size || 0)
                const dateStr = f.mtime ? new Date(f.mtime * 1000).toLocaleString() : ''
                return `<div class="dash-border-round" style="display:flex;align-items:center;gap:10px;padding:8px;">
                    <img src="${fullUrl}" style="width:48px;height:48px;object-fit:cover;border-radius:6px;background:#222;" loading="lazy">
                    <div style="flex:1;min-width:0;overflow:hidden;">
                        <div style="font-size:.85rem;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;" title="${f.name}">${f.name}</div>
                        <div style="font-size:.75rem;color:#888;">${sizeStr} · ${dateStr}</div>
                    </div>
                    <button class="btn" style="font-size:.75rem;padding:4px 8px;" data-act="use" data-url="${fullUrl}">${t('upload_use_bg') || '设为背景'}</button>
                    <button class="btn" style="font-size:.75rem;padding:4px 8px;background:#a33;" data-act="del" data-name="${f.name}">${t('del')}</button>
                </div>`
            }).join('')
            listEl.querySelectorAll('button[data-act="use"]').forEach(btn => {
                btn.onclick = () => {
                    const url = btn.getAttribute('data-url')
                    const BG_INPUT = document.querySelector('#BG_INPUT')
                    if (BG_INPUT) {
                        BG_INPUT.value = url
                        localStorage.setItem('backgroundUrl', url)
                        const BG = document.querySelector('#BG')
                        BG && (BG.style.backgroundImage = `url(${url})`)
                        createToast(t('toast_oprate_success') || '操作成功', 'green')
                        closeModal('#UploadFilesModal')
                    }
                }
            })
            listEl.querySelectorAll('button[data-act="del"]').forEach(btn => {
                btn.onclick = async () => {
                    const name = btn.getAttribute('data-name')
                    try {
                        const dr = await (await fetchWithTimeout(`${KANO_baseURL}/delete_img`, {
                            method: 'POST',
                            headers: { ...common_headers, 'Content-Type': 'application/json' },
                            body: JSON.stringify({ file_name: name })
                        })).json()
                        if (dr.result == 'success') {
                            createToast(t('toast_oprate_success') || '操作成功', 'green')
                            await handleOpenUploadFilesList()
                        } else {
                            createToast(dr.error || (t('toast_oprate_failed') || '操作失败'), 'red')
                        }
                    } catch (e) {
                        createToast(t('read_file_fail') || '文件读取失败', 'red')
                    }
                }
            })
        } catch (e) {
            listEl.innerHTML = `<div style="text-align:center;padding:20px;color:#a33;">${t('read_file_fail') || '文件读取失败'}</div>`
        }
    }

    const showNetConnInfoModal = async () => {
        if (!(await initRequestData())) {
            createToast(t('toast_please_login'), 'red')
            return null
        }
        const id = "#kano_net_info_modal"
        const res = await getNetConnInfo()
        let intervalFn = requestInterval(() => {
            getNetConnInfo().then(res => {
                const contentEl = document.querySelector('#kano_net_info_modal .content')
                if (contentEl) {
                    contentEl.innerHTML = renderConnectStatusContent(res)
                }
            })
        }, REFRESH_TIME + 114, id)
        const md = createModal({
            showConfirm: false,
            name: id.replace('#', ''),
            isMask: false,
            titleI18nKey: 'network_conn_info',
            title: t('network_conn_info'),
            maxWidth: "400px",
            contentStyle: "font-size:.7rem;line-height:1.5",
            onClose: () => {
                intervalFn && intervalFn()
                return true
            },
            content: renderConnectStatusContent(res)
        })
        md.id && showModal(md.id)
    }

    //免密码登录
    //切换密码显示
    const switchPassInputShow = (e, id) => {
        e.preventDefault()
        const target = e.currentTarget
        if (target != e.target) return
        if (!id) return
        const pwdEl = document.querySelector(id)
        if (!pwdEl) return
        if (pwdEl.type == "password") {
            pwdEl.type = "text"
            target.innerHTML = `<svg style="pointer-events: none;" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M17.94 17.94A10.94 10.94 0 0 1 12 19c-7 0-11-7-11-7a21.77 21.77 0 0 1 5.06-5.94"/><path d="M9.9 4.24A10.94 10.94 0 0 1 12 4c7 0 11 7 11 7a21.77 21.77 0 0 1-4.35 5.35"/><path d="M10.58 10.58A2 2 0 0 0 12 14a2 2 0 0 0 1.42-.58"/><path d="M1 1l22 22"/></svg>`
        } else {
            pwdEl.type = "password"
            target.innerHTML = `<svg style="pointer-events: none;" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M1 12s4-7 11-7 11 7 11 7-4 7-11 7S1 12 1 12z" /><circle cx="12" cy="12" r="3" /></svg>`
        }
    }

    const resetUsageModalData = () => {
        const tbody = document.querySelector('#DataUsageHistoryBody')
        if (!tbody) return
        const sumEl = document.querySelector("#data_usage_history_sum")
        const avgEl = document.querySelector("#data_usage_history_avg")
        if (!sumEl) return
        if (!avgEl) return
        sumEl.textContent = "N/A"
        avgEl.textContent = "N/A"
        tbody.innerHTML = '<tr style="cursor: pointer;"><td colspan="2" data-i18n="no_data">' + t('no_data') + '</td></tr>'
        //默认日期间隔10天
        const startTimeEl = document.querySelector('#start_time_data_usage_history')
        const endTimeEl = document.querySelector('#end_time_data_usage_history')
        const today = new Date()
        const start = new Date(today);
        start.setDate(start.getDate() - 10);
        if (startTimeEl) {
            startTimeEl.value = formatLocalDate(start)
        }
        if (endTimeEl) {
            endTimeEl.value = formatLocalDate(today)
        }
        updateDataHistoryChart({
            items: []
        })
    }
    const openDataUsageHistory = async () => {
        if (!(await initRequestData())) {
            createToast(t('toast_please_login'), 'red')
            return null
        }
        resetUsageModalData()
        doDataUsageHistorySearch()
        showModal('#DataUsageHistoryModal')
    }

    const doDataUsageHistorySearch = async () => {
        const startTimeEl = document.querySelector('#start_time_data_usage_history')
        const endTimeEl = document.querySelector('#end_time_data_usage_history')
        if (!startTimeEl || !endTimeEl) return
        const startTime = startTimeEl.value
        const endTime = endTimeEl.value

        const tbody = document.querySelector('#DataUsageHistoryBody')
        if (!tbody) return
        const sumEl = document.querySelector("#data_usage_history_sum")
        const avgEl = document.querySelector("#data_usage_history_avg")
        if (!sumEl) return
        if (!avgEl) return
        sumEl.textContent = "N/A"
        avgEl.textContent = "N/A"
        tbody.innerHTML = '<tr style="cursor: pointer;"><td colspan="2" data-i18n="no_data">' + t('no_data') + '</td></tr>'

        if (!startTime || !endTime) {
            if (!startTime) createToast(t('please_input_start_date'), 'pink')
            if (!endTime) createToast(t('please_input_end_date'), 'pink')
            return
        }

        const end = new Date(endTime);
        const start = new Date(startTime);
        const today = new Date();

        end.setHours(0, 0, 0, 0);
        start.setHours(0, 0, 0, 0);
        today.setHours(0, 0, 0, 0);
        if (end > today) {
            return createToast(t('please_input_correct_date'), 'pink')
        }
        if (start > end) {
            return createToast(t('start_date_not_bigger_than_end_date'), 'pink')
        }
        const diffDays = Math.floor((end - start) / (24 * 60 * 60 * 1000));
        if (diffDays > 400) {
            return createToast(t('date_range_over_400'), 'pink');
        }
        tbody.innerHTML = '<tr style="cursor: pointer;"><td colspan="2"><strong class="green" style="display: flex;flex-direction: column;"><span style="font-size: 2rem;" class="spin">🌀</span><span style="font-size: .8rem;padding-top: 10px;">loading...</span></strong></td></tr>'
        const res = await getDailyUsageRange(new Date(startTime), new Date(endTime))
        tbody.innerHTML = ''
        if (res.length == 0) {
            tbody.innerHTML = '<tr style="cursor: pointer;"><td colspan="2" data-i18n="no_data">' + t('no_data') + '</td></tr>'
            return
        }
        let sumBytes = 0
        res.forEach(item => {
            let tr = document.createElement('tr')
            let dateTd = document.createElement('td')
            let timeTd = document.createElement('td')
            dateTd.textContent = item.date
            timeTd.textContent = item.bytes == 0 ? "0 B" : formatBytes(item.bytes)
            tr.appendChild(dateTd)
            tr.appendChild(timeTd)
            tbody.appendChild(tr)
            sumBytes += parseInt(item.bytes)
        })

        let avgBytes = sumBytes / res.length

        sumEl.textContent = sumBytes == 0 ? '0 B' : formatBytes(sumBytes)
        avgEl.textContent = avgBytes == 0 ? '0 B' : formatBytes(avgBytes)

        //更新图表
        updateDataHistoryChart({
            items: res, sum: sumBytes, avg: avgBytes
        })
    }

    //官方后台貌似对PIN超出次数的判定有问题，PIN次数用完后提示输入PUK，此时换卡也不会变更状态，用户只能恢复出厂设置，所以此功能不会继续实现
    // let simCardPinDisabled = false
    // const initSimCardPin = async () => {
    //     if (!initRequestData()) {
    //         return null
    //     }
    //     //检测是否有SIM卡锁定
    //     const res = await getSimPinStatus()

    //     if (res.pinnumber <= 0 || res.modem_main_state == "modem_waitpuk") {
    //         createToast("您的PIN次数已用尽，请前往官方后台输入PUK码解锁", 'red', 10000)
    //         return null
    //     }

    //     if (!(res.modem_main_state == "modem_waitpin")) {
    //         return null
    //     }

    //     //暂停数据刷新
    //     stopRefresh()

    //     const md = createModal({
    //         name: "kano_pin_modal",
    //         isMask: true,
    //         title: "请输入SIM卡PIN码",
    //         maxWidth: "400px",
    //         contentStyle: "font-size:12px",
    //         onClose: () => {
    //             return true
    //         },
    //         onConfirm: async () => {
    //             //再次获取数据
    //             const res1 = await getSimPinStatus()
    //             if (res1.pinnumber <= 0) {
    //                 createToast("您的PIN次数已用尽，请前往官方后台输入PUK码解锁", 'red')
    //                 return false
    //             }
    //             const el = document.querySelector('#simPinInput')
    //             if (!el) {
    //                 console.error("没有找到#simPinInput元素")
    //                 return false
    //             }
    //             const pinNumber = el.value.trim()
    //             if (pinNumber.length < 4) {
    //                 createToast("PIN不得小于4位数", 'pink')
    //                 return false
    //             }
    //             //解锁
    //             if (simCardPinDisabled) {
    //                 createToast("正在解锁中，请勿重复点击", 'pink')
    //                 return false
    //             }

    //             simCardPinDisabled = true

    //             const { close: closeLoadingEl } = createFixedToast("unlocking_toast", '解锁中...')
    //             try {
    //                 if (!(await initRequestData())) {
    //                     return false
    //                 }
    //                 const cookie = await login()
    //                 if (!cookie) {
    //                     createToast(t('toast_request_error'), 'red')
    //                     return false
    //                 }
    //                 let res1 = await (await postData(cookie, {
    //                     goformId: 'ENTER_PIN',
    //                     PinNumber: pinNumber,
    //                 })).json()

    //                 if (res1.result == 'success') {
    //                     createToast("PIN解锁成功", 'green')
    //                     startRefresh()
    //                     return true
    //                 } else {
    //                     createToast("PIN解锁失败，请重试", 'red')
    //                 }
    //                 //更新Pin次数
    //                 const pinNumEl = document.querySelector('#pinNumber')
    //                 const res_refresh = await getSimPinStatus()
    //                 if (pinNumEl) {
    //                     pinNumEl.textContent = res_refresh.pinnumber
    //                 }
    //                 return false
    //             } catch (e) {
    //                 console.error(e.message)
    //                 return false
    //             } finally {
    //                 simCardPinDisabled = false
    //                 closeLoadingEl()
    //             }
    //         },
    //         content: `<div class="content" style="font-size:12px;margin:10px 0;padding:0 4px;">
    //    <p style="color:red;margin-top:0" >PIN 剩余次数：<strong id="pinNumber">${res.pinnumber}</strong></p>
    //    <input type="password" id="simPinInput" placeholder="SIM卡PIN码" style="width:100%;padding:8px">
    // </div>`
    //     })
    //     showModal(md.id)
    // }
    // initSimCardPin()
    //挂载方法到window
    const methods = {
        resetUsageModalData,
        openDataUsageHistory,
        doDataUsageHistorySearch,
        editHostName,
        switchPassInputShow,
        showNetConnInfoModal,
        handleOpenUploadFilesList,
        clearAPPUploadData,
        closeUSBStatusModal,
        onCloseChangeTokenForm,
        handleChangeToken,
        changeResServer,
        changeUSBNetwork,
        onChangeIsAutoFrofile,
        onViewAPNProfile,
        changeSleepTime,
        openNicknameSetting,
        nicknameSettingClick,
        saveLteBands,
        saveNrSaBands,
        saveNrNsaBands,
        switchBandTab,
        applyActiveBandPlan,
        selectAllActiveBands,
        invertActiveBands,
        clearActiveBands,
        undoActiveBandSelection,
        saveActiveBandConfig,
        handlePluginStoreSearchInput,
        installPluginFromStore,
        downloadPluginFile,
        saveCellularTestUrl,
        onThreadNumChange,
        closeCellularTest,
        handleCellularLoopMode,
        startCellularTestRealtime,
        runSingleTest,
        refreshTask,
        savePluginSetting,
        fillAction,
        closeAddTask,
        addTask,
        editTask,
        handleSubmitTask,
        clearPluginText,
        pluginExport,
        syncTheme,
        changeRefreshRate,
        onPluginBtn,
        handlePluginFileUpload,
        OP,
        onLANModalSubmit,
        switchSmsForwardMethodTab,
        handleSmsForwardCurlForm,
        handleSmsForwardForm,
        handleSmsForwardDingTalkForm,
        handleSmsForwardSmsForm,
        handleDownloadSoftwareLink,
        handleUpdateSoftware,
        changeNetwork,
        changeSimCard,
        changeWIFISwitch,
        unlockAllCell,
        restoreDefaultBands,
        selectAllSupportedBands,
        clearBandSelection,
        applyBandQuickAction,
        applyBandPlan,
        toggleBandRow,
        onBandSelectionChange,
        undoBandSelection,
        saveLteBands,
        saveNrSaBands,
        saveNrNsaBands,
        submitCellForm,
        onSelectCellRow,
        toggleCellInfoRefresh,
        toggleCellBandField,
        resetInput,
        onTokenConfirm,
        sendSMS,
        deleteSMS,
        deleteAndReSendSms,
        resetShowList,
        handleDataManagementFormSubmit,
        handleWIFIManagementFormSubmit,
        handleScheduleRebootFormSubmit,
        handleWifiEncodeChange,
        handleFileUpload,
        handleChangePassword,
        handleShowPassword,
        initClientManagementModal,
        closeClientManager,
        resetTheme,
        handleSubmitBg,
        disableButtonWhenExecuteFunc,
        onCloseChangePassForm,
        startTest,
        handleLoopMode,
        onClosePayModal,
        setOrRemoveDeviceFromBlackList,
        handleClosePayModal,
        // ttyd / 开发者菜单
        enableTTYD,
        initTTYD,
        handleTTYDFormSubmit,
        resetTTYDPort,
        toggleTTYD,
        toggleLoginToken,
        toggleLogCat,
        // 后台自动静默升级 (开发者菜单)
        loadAutoUpdateConfig,
        saveAutoUpdateConfig,
        checkUpdateNow,
    }

    try {
        Object.keys(methods).forEach((method) => {
            window[method] = methods[method]
        })
        Object.keys(methods).forEach((method) => {
            globalThis[method] = methods[method]
        })
    }
    catch { }

    // 初始化语言包
    (() => {
        const savedLang = localStorage.getItem(LANG_STORAGE_KEY);
        const langToLoad = savedLang || detectBrowserLang();
        loadLanguage(langToLoad);
    })()
}
