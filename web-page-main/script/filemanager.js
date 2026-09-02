//<script>
// 内置"上传文件管理"(文件管理器)。由文件管理器插件 v7.5 改造:
//   - 入口内嵌开发者菜单(window.openFileManager), 按需懒加载;
//   - 上传走 /api/upload_file(multipart), 取代 base64 分块 shell;
//   - UI 全面对齐主程序设计系统(--dark-* 变量 / .mask/.modal/.title/.btn), 去掉插件自带的花色内联样式。
// 浏览/编辑/权限/压缩解压等仍走 /api/run_shell。
(async () => {
    const PLUGIN_NAME = 'FileManager'
    const LOG = (...a) => console.log(`[${PLUGIN_NAME}]`, ...a)

    // ==================== 0. 防重复加载 ====================
    if (window._filemanager_loaded) { LOG('already loaded'); return }
    window._filemanager_loaded = true

    // ==================== 1. runShellWithRoot shim ====================
    if (typeof window.runShellWithRoot !== 'function') {
        window.runShellWithRoot = async (cmd, timeoutMs = 30000) => {
            try {
                const base = (typeof KANO_baseURL !== 'undefined' && KANO_baseURL) ? KANO_baseURL : '/api'
                const headers = { 'Content-Type': 'application/json' }
                if (typeof common_headers !== 'undefined' && common_headers) {
                    Object.assign(headers, common_headers)
                    headers['Content-Type'] = 'application/json'
                }
                const res = await fetch(`${base}/run_shell`, {
                    method: 'POST', headers,
                    body: JSON.stringify({ cmd: String(cmd), timeout: Number(timeoutMs) || 30000 })
                })
                if (!res.ok) return { success: false, content: `HTTP ${res.status}` }
                const d = await res.json()
                return { success: !!d.success, content: d.content || '' }
            } catch (e) { return { success: false, content: String(e && e.message || e) } }
        }
    }

    // ==================== 2. 工具函数 ====================
    const wait = (ms = 100) => new Promise(r => setTimeout(r, ms))
    const shq = s => String(s).replace(/'/g, "'\''")
    const escHtml = s => String(s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]))
    const toB64 = s => btoa(new TextEncoder().encode(s).reduce((a, b) => a + String.fromCharCode(b), ''))
    const fromB64 = s => { try { const b = atob(s), u = new Uint8Array(b.length); for (let i = 0; i < b.length; i++) u[i] = b.charCodeAt(i); return new TextDecoder().decode(u) } catch (e) { return '' } }
    const fmtSize = b => b < 1024 ? b + ' B' : b < 1048576 ? (b / 1024).toFixed(1) + ' KB' : b < 1073741824 ? (b / 1048576).toFixed(1) + ' MB' : (b / 1073741824).toFixed(2) + ' GB'
    const isMobile = () => window.innerWidth < 768
    const tr = (key, fallback) => {
        try {
            const value = typeof t === 'function' ? t(key) : ''
            return value && value !== key ? value : fallback
        } catch (_) { return fallback }
    }

    // ==================== 3. 路径映射 ====================
    const PROC_ROOT = '/proc/1/root'
    const toRealPath = p => {
        if (!p || p === '/') return '/'
        const clean = p.replace(/\/$/, '')
        if (clean === PROC_ROOT) return '/'
        if (clean.startsWith(PROC_ROOT + '/')) return clean
        return PROC_ROOT + clean
    }
    const toDisplayPath = p => {
        if (!p || p === '/') return '/'
        const clean = p.replace(/\/$/, '')
        if (clean === PROC_ROOT) return '/'
        if (clean.startsWith(PROC_ROOT + '/')) return clean.slice(PROC_ROOT.length)
        return clean
    }
    const normalizePath = p => {
        const clean = toDisplayPath(String(p || '').trim()).replace(/\/{2,}/g, '/')
        return clean.length > 1 ? clean.replace(/\/$/, '') : clean
    }
    const QUICK_PATHS = [
        { id: 'plugins', label: '插件目录', path: '/data/plugins' },
        { id: 'app', label: '工具目录', path: '/data/ufi-tools' }
    ]

    // ==================== 4. 等待面板就绪 ====================
    while (typeof UFI_DATA === 'undefined' || !UFI_DATA.lan_ipaddr) await wait()

    // ==================== 5. 状态 ====================
    let currentPath = localStorage.getItem('fm_path') || '/data/plugins'
    let fileList = []
    let sortKey = localStorage.getItem('fm_sort') || 'name'
    let sortDesc = localStorage.getItem('fm_sortDesc') === '1'
    let editorTargetPath = null
    let chmodTargetPath = null
    let inputCallback = null
    let expandedRow = null
    let loadSequence = 0
    const statusTimers = new Map()

    // ==================== 6. 核心 API ====================
    const FM = {
        async list(dir) {
            const realDir = toRealPath(dir)
            const r = await runShellWithRoot(`ls -la '${shq(realDir)}' 2>/dev/null || echo 'FM_ERROR'`, 10000)
            if (!r.success || r.content.includes('FM_ERROR')) return { success: false, error: r.content }
            const rp = await runShellWithRoot(`readlink -f '${shq(realDir)}' 2>/dev/null || echo '${shq(realDir)}'`, 3000)
            const realPath = (rp.success && rp.content.trim()) ? rp.content.trim() : realDir
            return { success: true, data: this.parseLs(r.content, toDisplayPath(realPath), realPath) }
        },

        parseLs(output, baseDir, realPath) {
            const files = []
            const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
            for (const line of output.trim().split(/\r?\n/)) {
                const t = line.trimEnd()
                if (!t.trim() || t.trim().startsWith('total') || t.length < 50) continue
                const mode = t.substring(0, 10)
                if (!/^[\-dlcbsp][rwxsStT\-]{9}$/.test(mode)) continue

                let parsed = null
                for (let i = 40; i < Math.min(t.length - 1, 65); i++) {
                    if (!months.includes(t.substring(i, i + 3))) continue
                    for (const dateLen of [13, 12, 11]) {
                        if (i + dateLen > t.length) continue
                        const datePart = t.substring(i, i + dateLen).trim()
                        if (!/^[A-Z][a-z]{2}\s+\d{1,2}\s+(\d{4}|\d{2}:\d{2})$/.test(datePart)) continue
                        const nameStart = i + dateLen + (t.substring(i + dateLen).match(/^(\s*)/)?.[0].length || 0)
                        if (nameStart >= t.length) continue
                        const name = t.substring(nameStart).trim()
                        if (!name || name === '.' || name === '..') { parsed = 'skip'; break }
                        const before = t.substring(10, i).trim().split(/\s+/)
                        let size = 0
                        for (let j = before.length - 1; j >= 0; j--) { if (/^\d+$/.test(before[j])) { size = parseInt(before[j]); break } }
                        parsed = { name, mode, size, mtime: datePart, nlink: before[0] || '', owner: before[1] || '', group: before[2] || '' }
                        break
                    }
                    if (parsed) break
                }
                if (!parsed) {
                    const m = t.match(/^([\-dlcbsp][rwxsStT\-]{9})\s+(\d+)\s+(\S+)\s+(\S+)\s+(\d+)\s+([A-Z][a-z]{2})\s+(\d{1,2})\s+(\d{4}|\d{2}:\d{2})\s+(.+)$/)
                    if (m) {
                        const name = m[9]
                        if (name === '.' || name === '..') continue
                        parsed = { name, mode: m[1], size: parseInt(m[5]) || 0, mtime: `${m[6]} ${m[7]} ${m[8]}`, nlink: m[2], owner: m[3], group: m[4] }
                    }
                }
                if (!parsed || parsed === 'skip') continue
                const isDir = parsed.mode[0] === 'd'
                files.push({
                    name: parsed.name,
                    path: (baseDir === '/' ? '' : baseDir) + '/' + parsed.name,
                    realPath: (realPath === '/' ? '' : realPath) + '/' + parsed.name,
                    mode: parsed.mode, perm: parsed.mode.slice(1),
                    nlink: parsed.nlink, owner: parsed.owner, group: parsed.group,
                    size: parsed.size, sizeStr: fmtSize(parsed.size), mtime: parsed.mtime,
                    isDir, isLink: parsed.mode[0] === 'l', type: isDir ? 'd' : 'f'
                })
            }
            return { files, current_dir: baseDir, real_path: realPath }
        },

        async mkdir(p) { const r = await runShellWithRoot(`mkdir -p '${shq(toRealPath(p))}' && echo ok`, 5000); return { success: r.success && r.content.includes('ok'), error: r.content } },
        async touch(p) { const r = await runShellWithRoot(`touch '${shq(toRealPath(p))}' && echo ok`, 5000); return { success: r.success && r.content.includes('ok'), error: r.content } },
        async rm(paths) { const list = Array.isArray(paths) ? paths : [paths]; const cmd = list.map(p => `rm -rf '${shq(toRealPath(p))}'`).join(' && ') + ' && echo ok'; const r = await runShellWithRoot(cmd, 15000); return { success: r.success && r.content.includes('ok'), error: r.content } },
        async mv(oldP, newP) { const r = await runShellWithRoot(`mv '${shq(toRealPath(oldP))}' '${shq(toRealPath(newP))}' && echo ok`, 5000); return { success: r.success && r.content.includes('ok'), error: r.content } },
        async chmod(p, mode) { const r = await runShellWithRoot(`chmod ${shq(mode)} '${shq(toRealPath(p))}' && echo ok`, 5000); return { success: r.success && r.content.includes('ok'), error: r.content } },
        async readFile(p) { const r = await runShellWithRoot(`base64 '${shq(toRealPath(p))}' 2>/dev/null || echo 'ERROR_READ'`, 10000); if (!r.success || r.content.includes('ERROR_READ')) return { success: false, error: r.content }; return { success: true, content: fromB64(r.content.trim()) } },
        async writeFile(p, content) { const b64 = toB64(content); const r = await runShellWithRoot(`echo '${b64}' | base64 -d > '${shq(toRealPath(p))}' && echo ok`, 10000); return { success: r.success && r.content.includes('ok'), error: r.content } },
        async compress(p) {
            const realP = toRealPath(p), clean = realP.replace(/\/$/, ''), parent = clean.substring(0, clean.lastIndexOf('/')) || '/', base = clean.substring(clean.lastIndexOf('/') + 1)
            if (base === '.' || base === '/' || base === '') return { success: false, error: '路径不合法' }
            const cmd = `cd '${shq(parent)}' && tar -czf '${base}.tar.gz' '${base}' && echo ok`
            const r = await runShellWithRoot(cmd, 30000)
            return { success: r.success && r.content.includes('ok'), path: toDisplayPath(clean + '.tar.gz'), error: r.content }
        },
        async extract(archiveP, dstP) {
            const lower = archiveP.toLowerCase(), realArc = toRealPath(archiveP), realDst = toRealPath(dstP)
            let cmd
            if (lower.endsWith('.tar.gz') || lower.endsWith('.tgz')) cmd = `mkdir -p '${shq(realDst)}' && tar -xzf '${shq(realArc)}' -C '${shq(realDst)}' && echo ok`
            else if (lower.endsWith('.tar.bz2') || lower.endsWith('.tbz2')) cmd = `mkdir -p '${shq(realDst)}' && tar -xjf '${shq(realArc)}' -C '${shq(realDst)}' && echo ok`
            else if (lower.endsWith('.tar.xz') || lower.endsWith('.txz')) cmd = `mkdir -p '${shq(realDst)}' && tar -xJf '${shq(realArc)}' -C '${shq(realDst)}' && echo ok`
            else if (lower.endsWith('.tar')) cmd = `mkdir -p '${shq(realDst)}' && tar -xf '${shq(realArc)}' -C '${shq(realDst)}' && echo ok`
            else if (lower.endsWith('.zip')) cmd = `mkdir -p '${shq(realDst)}' && unzip -o '${shq(realArc)}' -d '${shq(realDst)}' && echo ok`
            else return { success: false, error: '不支持的压缩格式' }
            const r = await runShellWithRoot(cmd, 30000)
            return { success: r.success && r.content.includes('ok'), error: r.content }
        },
        async df() { const r = await runShellWithRoot(`df -h / 2>/dev/null | tail -1`, 3000); if (!r.success) return null; const parts = r.content.trim().split(/\s+/); return parts.length >= 6 ? { total: parts[1], used: parts[2], avail: parts[3], usePercent: parts[4] } : null }
    }

    // ==================== 7. 入口 ====================
    // 内置版: 入口挂在开发者菜单按钮(onclick="loadFileManager()" → openFileManager), 不再自挂插件菜单。
    window.openFileManager = () => { showModal('#fm_main_modal'); window.fmRefresh() }

    // ==================== 8. 注入样式(对齐主程序设计系统) ====================
    const styleId = 'fm_style'
    if (!document.getElementById(styleId)) {
        const style = document.createElement('style')
        style.id = styleId
        style.textContent = `
            @keyframes fm-spin { to { transform:rotate(360deg); } }
            @keyframes fm-status-in { from { opacity:0; transform:translateY(-5px); } to { opacity:1; transform:translateY(0); } }
            @keyframes fm-status-pop { 0% { transform:scale(.7); } 65% { transform:scale(1.12); } 100% { transform:scale(1); } }
            @keyframes fm-load-line { 0%,100% { transform:scaleX(.15); opacity:.4; } 50% { transform:scaleX(1); opacity:1; } }
            #fm_main_modal .modal { width:92%; max-width:780px; max-height:86vh; display:flex; flex-direction:column; overflow:hidden; }
            #fm_editor_modal .modal, #fm_upload_modal .modal, #fm_input_modal .modal, #fm_chmod_modal .modal { display:flex; flex-direction:column; }
            .fm-bar { padding:0 0 10px; border-bottom:1px solid var(--dark-tag-color); display:flex; justify-content:space-between; align-items:center; gap:8px; flex-shrink:0; }
            .fm-bar .title { margin:0; display:flex; align-items:center; gap:7px; min-width:0; font-size:.86rem; }
            .fm-title-icon { font-size:1rem; line-height:1; }
            .fm-icon-btn { width:30px; height:30px; min-width:30px; padding:0; display:inline-grid; place-items:center; font-size:.82rem; }
            .fm-tools { padding:10px 0 8px; border-bottom:1px solid var(--dark-tag-color); flex-shrink:0; }
            .fm-location-switch { display:flex; gap:6px; flex-wrap:wrap; margin-bottom:8px; }
            .fm-location { flex:1 1 210px; min-width:0; min-height:38px; border:1px solid transparent; border-radius:6px; padding:5px 9px; display:flex; align-items:center; justify-content:space-between; gap:8px; background:var(--dark-tag-color); color:var(--dark-text-color); text-align:left; }
            .fm-location:hover { box-shadow:0 0 8px 0 var(--dark-btn-color); }
            .fm-location.is-active { background:var(--dark-btn-color-active); border-color:var(--dark-title-color); box-shadow:0 0 6px 0 var(--dark-title-color); color:#fff; }
            .fm-location-label { font-size:.68rem; font-weight:bold; white-space:nowrap; }
            .fm-location code { min-width:0; overflow:hidden; text-overflow:ellipsis; color:inherit; opacity:.76; font-size:.57rem; }
            .fm-pathbar { display:flex; gap:6px; align-items:center; margin-bottom:6px; }
            .fm-path-control { position:relative; flex:1; min-width:0; min-height:34px; display:flex; align-items:center; overflow:hidden; border:1px solid var(--dark-tag-color); border-radius:6px; background:var(--dark-card-bg); cursor:text; }
            .fm-path-control:focus-within { border-color:var(--dark-title-color); box-shadow:0 0 0 2px color-mix(in srgb,var(--dark-title-color) 20%,transparent); }
            .fm-path-control .fm-crumb { flex:1; min-width:0; margin:0; padding:3px 7px; }
            .fm-path-control .fm-input { display:none; flex:1; min-width:0; min-height:32px; padding:7px 9px; border:0; border-radius:0; background:transparent; box-shadow:none; }
            .fm-path-control .fm-input:focus { border:0; box-shadow:none; }
            .fm-path-control.is-editing .fm-crumb { display:none; }
            .fm-path-control.is-editing .fm-input { display:block; }
            .fm-input { width:100%; box-sizing:border-box; min-height:34px; padding:7px 10px; border-radius:6px; background:var(--dark-card-bg); color:var(--dark-text-color); border:1px solid var(--dark-tag-color); font-size:.74rem; outline:none; }
            .fm-input:focus { border-color:var(--dark-title-color); box-shadow:0 0 0 2px color-mix(in srgb,var(--dark-title-color) 20%,transparent); }
            .fm-input:disabled, .fm-bar button:disabled, .fm-foot-btns button:disabled, .fm-tools button:disabled { opacity:.55; cursor:not-allowed; }
            .fm-crumb { min-height:28px; margin-bottom:6px; padding:2px 0; display:flex; align-items:center; flex-wrap:nowrap; overflow-x:auto; scrollbar-width:none; overscroll-behavior-x:contain; }
            .fm-crumb::-webkit-scrollbar { display:none; }
            .fm-crumb-item { flex:0 0 auto; min-width:0; min-height:24px; padding:2px 6px; border:1px solid transparent; border-radius:4px; background:transparent; color:var(--dark-title-color); box-shadow:none; font-size:.66rem; white-space:nowrap; }
            .fm-crumb-item:hover { background:var(--dark-tag-color); box-shadow:none; }
            .fm-crumb-item:active { border-color:transparent; }
            .fm-crumb-item:not(.fm-crumb-root) { max-width:min(36vw,220px); overflow:hidden; text-overflow:ellipsis; }
            .fm-crumb-item.is-current { max-width:min(44vw,280px); background:var(--dark-tag-color); color:var(--dark-text-color); font-weight:bold; cursor:text; }
            .fm-crumb-root { width:20px; padding:2px 0; display:inline-grid; place-items:center; font-family:ui-monospace,Menlo,Consolas,monospace; }
            .fm-crumb-sep { flex:0 0 auto; padding:0 3px; color:#9aa; opacity:.72; font-family:ui-monospace,Menlo,Consolas,monospace; font-size:.68rem; user-select:none; }
            .fm-quick { display:flex; gap:6px; flex-wrap:wrap; }
            .fm-quick .btn { font-size:.66rem; padding:4px 10px; }
            .fm-status { min-height:26px; padding:5px 0; display:flex; align-items:center; gap:8px; color:#9aa; font-size:.64rem; animation:fm-status-in .2s ease both; }
            .fm-status[hidden] { display:none; }
            .fm-status-icon { display:inline-grid; place-items:center; flex:0 0 auto; }
            .fm-status[data-state="loading"] .fm-status-icon { width:13px; height:13px; border:2px solid var(--dark-tag-color); border-top-color:var(--dark-title-color); border-radius:50%; animation:fm-spin .7s linear infinite; }
            .fm-status[data-state="success"] { color:#3fb950; }
            .fm-status[data-state="error"] { color:#f85149; }
            .fm-status[data-state="warning"] { color:#d29922; }
            .fm-status[data-state="success"] .fm-status-icon, .fm-status[data-state="error"] .fm-status-icon, .fm-status[data-state="warning"] .fm-status-icon { animation:fm-status-pop .28s ease both; }
            .fm-status-text { min-width:0; flex:1; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
            .fm-list { position:relative; flex:1; min-height:180px; max-height:min(52vh,430px); overflow:auto; padding:0; -webkit-overflow-scrolling:touch; }
            .fm-list.is-loading { overflow:hidden; }
            .fm-list.is-loading .fm-table, .fm-list.is-loading .fm-empty { opacity:.22; pointer-events:none; }
            .fm-list.is-loading:before { content:""; position:absolute; z-index:3; left:0; right:0; top:0; height:2px; background:var(--dark-title-color); transform-origin:left; animation:fm-load-line 1s ease-in-out infinite; }
            .fm-list-state { position:absolute; z-index:4; inset:2px 0 0; display:flex; flex-direction:column; align-items:center; justify-content:center; gap:8px; padding:18px; background:var(--dark-bgi-color); color:var(--dark-text-color); font-size:.67rem; text-align:center; }
            .fm-list-state[hidden] { display:none; }
            .fm-list-spinner { width:20px; height:20px; border:2px solid var(--dark-tag-color); border-top-color:var(--dark-title-color); border-radius:50%; animation:fm-spin .7s linear infinite; }
            .fm-list-state-path { max-width:100%; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; color:var(--dark-title-color); font-family:ui-monospace,Menlo,Consolas,monospace; font-size:.61rem; }
            .fm-table { width:100%; border-collapse:collapse; font-size:.7rem; table-layout:fixed; }
            .fm-table thead th { position:sticky; top:0; z-index:2; background:var(--dark-bg-color); color:var(--dark-title-color); text-align:left; padding:8px 6px; border-bottom:1px solid var(--dark-tag-color); cursor:pointer; white-space:nowrap; }
            .fm-table td { padding:7px 6px; border-bottom:1px solid var(--dark-card-bg); white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
            .fm-row { cursor:pointer; }
            .fm-row:hover { background:var(--dark-card-bg); }
            .fm-dir { color:var(--dark-title-color); }
            .fm-mono { font-family:ui-monospace,Menlo,Consolas,monospace; color:#aab; }
            .fm-dim { color:#9aa; opacity:.85; }
            .fm-dots { color:var(--dark-btn-color-active); font-size:1rem; }
            .fm-detail { border-left:2px solid var(--dark-title-color); padding:9px 10px; }
            .fm-detail-head { display:flex; align-items:center; gap:8px; margin-bottom:10px; font-weight:bold; }
            .fm-detail-grid { display:grid; grid-template-columns:repeat(2,1fr); gap:6px 14px; font-size:.66rem; margin-bottom:12px; }
            .fm-detail-grid b { color:#9aa; font-weight:normal; margin-right:4px; }
            .fm-actions { display:flex; flex-wrap:wrap; gap:6px; padding-top:10px; border-top:1px solid var(--dark-tag-color); }
            .fm-actions .btn { font-size:.64rem; padding:5px 10px; }
            .btn.fm-primary { background:var(--dark-btn-color-active); border-color:var(--dark-title-color); }
            .fm-foot { padding:7px 0 0; border-top:1px solid var(--dark-tag-color); font-size:.62rem; color:#9aa; display:flex; justify-content:space-between; gap:8px; flex-shrink:0; }
            .fm-body { padding:10px 0; }
            .fm-foot-btns { padding:10px 0 0; display:flex; gap:8px; justify-content:flex-end; border-top:1px solid var(--dark-tag-color); }
            .fm-empty { padding:30px; text-align:center; color:#889; font-size:.75rem; }
            #fm_editor_area { flex:1; min-height:260px; box-sizing:border-box; background:transparent; color:var(--dark-text-color); border:1px solid var(--dark-tag-color); border-radius:6px; padding:10px; margin-top:10px; font-family:ui-monospace,Menlo,Consolas,monospace; font-size:.72rem; resize:vertical; outline:none; }
            #fm_editor_area:focus { border-color:var(--dark-title-color); box-shadow:0 0 0 2px var(--dark-btn-color); }
            .fm-chmod { width:100%; border-collapse:collapse; font-size:.72rem; text-align:center; }
            .fm-chmod th, .fm-chmod td { padding:8px; border-bottom:1px solid var(--dark-card-bg); }
            .fm-chmod th:first-child, .fm-chmod td:first-child { text-align:left; }
            .fm-chmod input { width:18px; height:18px; accent-color:var(--dark-btn-color-active); }
            .fm-progress { margin-top:12px; }
            .fm-progress-track { background:var(--dark-card-bg); border-radius:4px; height:6px; overflow:hidden; }
            .fm-progress-bar { width:0; height:100%; background:var(--dark-btn-color-active); transition:width .3s; }
            .fm-target { padding:5px 0; margin-bottom:10px; border-bottom:1px solid var(--dark-tag-color); font-size:.64rem; }
            .fm-target code { display:block; margin-top:3px; color:var(--dark-title-color); word-break:break-all; }
            .fm-confirm-body { line-height:1.7; font-size:.7rem; word-break:break-all; }
            @media (max-width:767px) {
                #fm_main_modal .modal { width:calc(100% - 20px); max-width:none; max-height:calc(100vh - 20px); }
                .fm-location-switch { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); }
                .fm-location { min-height:44px; flex-direction:column; align-items:flex-start; justify-content:center; gap:2px; }
                .fm-location code { width:100%; }
                .fm-list { max-height:48vh; }
                .fm-location code { width:100%; }
                .fm-table thead { display:none; }
                .fm-table, .fm-table tbody, .fm-table tr, .fm-table td { display:block; width:100%; }
                .fm-table td { border:none; }
                .fm-info-row { display:flex !important; justify-content:space-between; font-size:.62rem; color:#9aa; padding:0 6px 6px !important; }
                .fm-quick, .fm-actions { display:grid; grid-template-columns:repeat(3,1fr); }
                .fm-pathbar { display:grid; grid-template-columns:minmax(0,1fr) 34px 34px; }
                .fm-detail-grid { grid-template-columns:1fr 1fr; }
            }
        `
        document.head.appendChild(style)
    }

    // ==================== 9. 主模态框 ====================
    document.body.insertAdjacentHTML('beforeend', `
<div class="mask" id="fm_main_modal" style="display:none;top:0;left:0;right:0;bottom:0;z-index:9998;overflow:auto;">
    <div class="modal">
        <div class="fm-bar">
            <div class="title"><span class="fm-title-icon">📁</span><b>${escHtml(tr('file_manager', '上传文件管理'))}</b></div>
            <button class="btn fm-icon-btn" title="关闭" aria-label="关闭" onclick="closeModal('#fm_main_modal')">✕</button>
        </div>
        <div class="fm-tools">
            <div class="fm-location-switch" role="tablist" aria-label="常用路径">
                ${QUICK_PATHS.map(item => `<button class="fm-location" type="button" role="tab" data-path="${item.path}" onclick="window.fmGoLocation('${item.path}')"><span class="fm-location-label">${item.label}</span><code>${item.path}</code></button>`).join('')}
            </div>
            <div class="fm-pathbar">
                <div id="fm_path_control" class="fm-path-control" title="点击输入路径">
                    <div id="fm_breadcrumb" class="fm-crumb" role="navigation" aria-label="当前路径"></div>
                    <input type="text" id="fm_path_input" class="fm-input" spellcheck="false" autocomplete="off" aria-label="手动输入路径" placeholder="输入绝对路径">
                </div>
                <button class="btn fm-icon-btn" title="上级目录" aria-label="上级目录" onclick="window.fmGoUp()">↑</button>
                <button class="btn fm-icon-btn" title="刷新" aria-label="刷新" onclick="window.fmRefresh()">↻</button>
            </div>
            <div class="fm-quick">
                <button class="btn" onclick="window.fmShowNewDir()">📂 新建文件夹</button>
                <button class="btn" onclick="window.fmShowNewFile()">📄 新建文件</button>
                <button class="btn fm-primary" onclick="window.fmShowUpload()">⬆ 上传</button>
            </div>
        </div>
        <div id="fm_main_status" class="fm-status" role="status" aria-live="polite" hidden><span class="fm-status-icon" aria-hidden="true"></span><span class="fm-status-text"></span></div>
        <div class="fm-list">
            <div id="fm_list_state" class="fm-list-state" role="status" aria-live="polite" hidden>
                <span class="fm-list-spinner" aria-hidden="true"></span>
                <span>正在读取目录</span>
                <span id="fm_list_state_path" class="fm-list-state-path"></span>
            </div>
            <table class="fm-table" id="fm_table">
                <thead>
                    <tr>
                        <th style="width:44%;" onclick="window.fmSort('name')">文件名 <span id="fm_sort_name"></span></th>
                        <th style="width:16%;text-align:right;" onclick="window.fmSort('size')">大小 <span id="fm_sort_size"></span></th>
                        <th style="width:16%;" onclick="window.fmSort('mode')">权限 <span id="fm_sort_mode"></span></th>
                        <th style="width:20%;" onclick="window.fmSort('mtime')">修改 <span id="fm_sort_mtime"></span></th>
                        <th style="width:4%;"></th>
                    </tr>
                </thead>
                <tbody id="fm_tbody"></tbody>
            </table>
            <div id="fm_empty" class="fm-empty" style="display:none;">空目录</div>
        </div>
        <div class="fm-foot">
            <span id="fm_info">就绪</span>
            <span id="fm_disk"></span>
        </div>
    </div>
</div>`)

    // ==================== 10. 编辑器模态框 ====================
    document.body.insertAdjacentHTML('beforeend', `
<div class="mask" id="fm_editor_modal" style="display:none;top:0;left:0;right:0;bottom:0;z-index:9999;overflow:auto;">
    <div class="modal" style="width:92%;max-width:700px;max-height:85vh;">
        <div class="fm-bar">
            <div class="title"><b id="fm_editor_title">编辑文件</b></div>
            <button class="btn fm-icon-btn" title="关闭" aria-label="关闭" onclick="closeModal('#fm_editor_modal')">✕</button>
        </div>
        <div id="fm_editor_status" class="fm-status" role="status" aria-live="polite" hidden><span class="fm-status-icon" aria-hidden="true"></span><span class="fm-status-text"></span></div>
        <textarea id="fm_editor_area"></textarea>
        <div class="fm-foot-btns">
            <button class="btn fm-primary" id="fm_editor_save" onclick="window.fmSaveFile()">💾 保存</button>
        </div>
    </div>
</div>`)

    // ==================== 11. 上传模态框 ====================
    document.body.insertAdjacentHTML('beforeend', `
<div class="mask" id="fm_upload_modal" style="display:none;top:0;left:0;right:0;bottom:0;z-index:9999;overflow:auto;">
    <div class="modal" style="width:90%;max-width:420px;">
        <div class="fm-bar"><div class="title"><b>上传文件</b></div>
            <button class="btn fm-icon-btn" title="关闭" aria-label="关闭" onclick="closeModal('#fm_upload_modal')">✕</button></div>
        <div class="fm-body">
            <div class="fm-target"><span>上传到</span><code id="fm_upload_dir"></code></div>
            <input type="file" id="fm_upload_input" multiple class="fm-input" style="padding:6px;">
            <div id="fm_upload_progress" class="fm-progress" style="display:none;">
                <div class="fm-progress-track"><div id="fm_upload_bar" class="fm-progress-bar"></div></div>
                <div id="fm_upload_text" style="font-size:.64rem;color:#9aa;margin-top:4px;text-align:center;">0%</div>
            </div>
        </div>
        <div id="fm_upload_status" class="fm-status" role="status" aria-live="polite" hidden><span class="fm-status-icon" aria-hidden="true"></span><span class="fm-status-text"></span></div>
        <div class="fm-foot-btns">
            <button class="btn" id="fm_upload_cancel" onclick="closeModal('#fm_upload_modal')">取消</button>
            <button class="btn fm-primary" id="fm_upload_start" onclick="window.fmDoUpload()">开始上传</button>
        </div>
    </div>
</div>`)

    // ==================== 12. 输入模态框 ====================
    document.body.insertAdjacentHTML('beforeend', `
<div class="mask" id="fm_input_modal" style="display:none;top:0;left:0;right:0;bottom:0;z-index:9999;overflow:auto;">
    <div class="modal" style="width:88%;max-width:360px;">
        <div class="fm-bar"><div class="title"><b id="fm_input_title">输入</b></div>
            <button class="btn fm-icon-btn" title="关闭" aria-label="关闭" onclick="closeModal('#fm_input_modal')">✕</button></div>
        <div class="fm-body"><input type="text" id="fm_input_val" class="fm-input"></div>
        <div id="fm_input_status" class="fm-status" role="status" aria-live="polite" hidden><span class="fm-status-icon" aria-hidden="true"></span><span class="fm-status-text"></span></div>
        <div class="fm-foot-btns">
            <button class="btn" id="fm_input_cancel" onclick="closeModal('#fm_input_modal')">取消</button>
            <button class="btn fm-primary" id="fm_input_ok">确定</button>
        </div>
    </div>
</div>`)

    // ==================== 13. 权限设置模态框 ====================
    document.body.insertAdjacentHTML('beforeend', `
<div class="mask" id="fm_chmod_modal" style="display:none;top:0;left:0;right:0;bottom:0;z-index:9999;overflow:auto;">
    <div class="modal" style="width:90%;max-width:380px;">
        <div class="fm-bar"><div class="title"><b>设置权限</b></div>
            <button class="btn fm-icon-btn" title="关闭" aria-label="关闭" onclick="closeModal('#fm_chmod_modal')">✕</button></div>
        <div class="fm-body">
            <div class="fm-dim" style="font-size:.66rem;margin-bottom:8px;word-break:break-all;"><span id="fm_chmod_path" style="color:var(--dark-title-color);"></span></div>
            <table class="fm-chmod">
                <thead><tr><th></th><th>读取</th><th>写入</th><th>执行</th></tr></thead>
                <tbody>
                    <tr><td>所有者</td>
                        <td><input type="checkbox" id="fm_chmod_ur"></td>
                        <td><input type="checkbox" id="fm_chmod_uw"></td>
                        <td><input type="checkbox" id="fm_chmod_ux"></td></tr>
                    <tr><td>用户组</td>
                        <td><input type="checkbox" id="fm_chmod_gr"></td>
                        <td><input type="checkbox" id="fm_chmod_gw"></td>
                        <td><input type="checkbox" id="fm_chmod_gx"></td></tr>
                    <tr><td>所有人</td>
                        <td><input type="checkbox" id="fm_chmod_or"></td>
                        <td><input type="checkbox" id="fm_chmod_ow"></td>
                        <td><input type="checkbox" id="fm_chmod_ox"></td></tr>
                </tbody>
            </table>
            <div style="margin-top:10px;font-size:.7rem;color:#9aa;text-align:center;">当前权限: <span id="fm_chmod_preview" class="fm-mono" style="color:var(--dark-title-color);">644</span></div>
        </div>
        <div id="fm_chmod_status" class="fm-status" role="status" aria-live="polite" hidden><span class="fm-status-icon" aria-hidden="true"></span><span class="fm-status-text"></span></div>
        <div class="fm-foot-btns">
            <button class="btn" id="fm_chmod_cancel" onclick="closeModal('#fm_chmod_modal')">取消</button>
            <button class="btn fm-primary" id="fm_chmod_save" onclick="window.fmDoChmod()">保存</button>
        </div>
    </div>
</div>`)

    // ==================== 14. 确认模态框 ====================
    document.body.insertAdjacentHTML('beforeend', `
<div class="mask" id="fm_confirm_modal" style="display:none;top:0;left:0;right:0;bottom:0;z-index:10000;overflow:auto;">
    <div class="modal" style="width:88%;max-width:390px;padding:0;display:flex;flex-direction:column;">
        <div class="fm-bar"><div class="title"><b id="fm_confirm_title">确认操作</b></div>
            <button class="btn fm-icon-btn" title="关闭" aria-label="关闭" onclick="window.fmResolveConfirm(false)">✕</button></div>
        <div class="fm-body fm-confirm-body" id="fm_confirm_body"></div>
        <div class="fm-foot-btns">
            <button class="btn" onclick="window.fmResolveConfirm(false)">取消</button>
            <button class="btn fm-primary" onclick="window.fmResolveConfirm(true)">确认</button>
        </div>
    </div>
</div>`)

    // ==================== 15. 状态与渲染 ====================
    const $tbody = document.getElementById('fm_tbody')
    const $breadcrumb = document.getElementById('fm_breadcrumb')
    const $info = document.getElementById('fm_info')
    const $disk = document.getElementById('fm_disk')
    const $empty = document.getElementById('fm_empty')
    const monMap = { Jan: '01', Feb: '02', Mar: '03', Apr: '04', May: '05', Jun: '06', Jul: '07', Aug: '08', Sep: '09', Oct: '10', Nov: '11', Dec: '12' }

    function setStatus(scope, state, message, autoHide = 0) {
        const el = document.getElementById(`fm_${scope}_status`)
        if (!el) return
        const previousTimer = statusTimers.get(scope)
        if (previousTimer) clearTimeout(previousTimer)
        statusTimers.delete(scope)
        if (!message) {
            el.hidden = true
            el.removeAttribute('data-state')
            return
        }
        el.dataset.state = state || 'info'
        el.hidden = false
        const icon = el.querySelector('.fm-status-icon')
        const text = el.querySelector('.fm-status-text')
        if (icon) icon.textContent = state === 'success' ? '✓' : state === 'error' ? '!' : state === 'warning' ? '!' : ''
        if (text) text.textContent = message
        if (autoHide > 0) {
            statusTimers.set(scope, setTimeout(() => setStatus(scope, '', ''), autoHide))
        }
    }

    function setButtonBusy(button, busy, busyText) {
        if (!button) return
        if (busy) {
            if (!button.dataset.fmLabel) button.dataset.fmLabel = button.innerHTML
            button.disabled = true
            if (busyText) button.textContent = busyText
        } else {
            button.disabled = false
            if (button.dataset.fmLabel) {
                button.innerHTML = button.dataset.fmLabel
                delete button.dataset.fmLabel
            }
        }
    }

    function setListLoading(loading, path = '') {
        const list = document.querySelector('#fm_main_modal .fm-list')
        const state = document.getElementById('fm_list_state')
        const statePath = document.getElementById('fm_list_state_path')
        if (list) {
            list.classList.toggle('is-loading', loading)
            list.setAttribute('aria-busy', loading ? 'true' : 'false')
        }
        if (state) state.hidden = !loading
        if (statePath) statePath.textContent = loading ? path : ''
    }

    function pathIsEditing() {
        return document.getElementById('fm_path_control')?.classList.contains('is-editing') || false
    }

    function setPathEditing(editing, focus = true) {
        const control = document.getElementById('fm_path_control')
        const input = document.getElementById('fm_path_input')
        if (!control || !input) return
        control.classList.toggle('is-editing', editing)
        if (!editing) {
            input.value = currentPath
            return
        }
        input.value = input.value || currentPath
        if (focus) requestAnimationFrame(() => { input.focus(); input.select() })
    }

    function renderQuickPaths(activePath = currentPath) {
        document.querySelectorAll('.fm-location').forEach(button => {
            const path = button.dataset.path || ''
            const active = activePath === path || activePath.startsWith(path + '/')
            button.classList.toggle('is-active', active)
            button.setAttribute('aria-selected', active ? 'true' : 'false')
        })
    }

    function renderBreadcrumb(path = currentPath) {
        const dp = toDisplayPath(path)
        const parts = dp.split('/').filter(Boolean)
        const entries = [{ label: '/', path: '/' }]
        let build = ''
        for (const part of parts) {
            build += '/' + part
            entries.push({ label: part, path: build })
        }
        const fragment = document.createDocumentFragment()
        entries.forEach((entry, index) => {
            if (index > 1) {
                const separator = document.createElement('span')
                separator.className = 'fm-crumb-sep'
                separator.setAttribute('aria-hidden', 'true')
                separator.textContent = '/'
                fragment.appendChild(separator)
            }
            const current = index === entries.length - 1
            const button = document.createElement('button')
            button.type = 'button'
            button.className = `fm-crumb-item${index === 0 ? ' fm-crumb-root' : ''}${current ? ' is-current' : ''}`
            button.textContent = entry.label
            button.title = entry.path
            if (current) button.setAttribute('aria-current', 'page')
            else button.onclick = () => loadDir(entry.path)
            fragment.appendChild(button)
        })
        $breadcrumb.replaceChildren(fragment)
        requestAnimationFrame(() => { $breadcrumb.scrollLeft = $breadcrumb.scrollWidth })
    }

    function renderSortIndicators() {
        const arrow = sortDesc ? '▼' : '▲'
        document.getElementById('fm_sort_name').textContent = sortKey === 'name' ? arrow : ''
        document.getElementById('fm_sort_mode').textContent = sortKey === 'mode' ? arrow : ''
        document.getElementById('fm_sort_size').textContent = sortKey === 'size' ? arrow : ''
        document.getElementById('fm_sort_mtime').textContent = sortKey === 'mtime' ? arrow : ''
    }

    function fmtMtime(mtime) {
        const parts = mtime.split(/\s+/)
        if (parts.length >= 3) {
            const mon = monMap[parts[0]] || parts[0]
            const day = parts[1].padStart(2, '0')
            const ty = parts[2]
            return ty.includes(':') ? `${mon}-${day} ${ty}` : `${ty}-${mon}-${day}`
        }
        return mtime
    }

    function fileIcon(f) {
        return f.isDir ? '📁' : (f.name.endsWith('.tar.gz') || f.name.endsWith('.zip') || f.name.endsWith('.tgz') || f.name.endsWith('.tar') ? '🗜' : '📄')
    }

    function buildDetailPanel(f) {
        const icon = fileIcon(f)
        const isLink = f.isLink ? ' <span class="fm-dim">→</span>' : ''
        const act = (label, action) => `<button class="btn" onclick="event.stopPropagation();window.fmAction('${escHtml(f.path)}','${action}')">${label}</button>`
        let actionBtns = ''
        if (f.isDir) {
            actionBtns =
                `<button class="btn fm-primary" onclick="event.stopPropagation();window.fmOpen('${escHtml(f.path)}',true)">📂 进入</button>` +
                act('📤 上传', 'upload') + act('🗜 压缩', 'compress') + act('🔐 权限', 'chmod') +
                act('✏️ 重命名', 'rename') + act('🗑️ 删除', 'delete')
        } else {
            const extract = (f.name.endsWith('.tar.gz') || f.name.endsWith('.tgz') || f.name.endsWith('.zip') || f.name.endsWith('.tar')) ? act('📦 解压', 'extract') : ''
            actionBtns = act('⬇️ 下载', 'download') + act('📝 编辑', 'edit') + act('🔐 权限', 'chmod') +
                act('✏️ 重命名', 'rename') + act('🗑️ 删除', 'delete') + extract
        }
        return `
            <td colspan="5" style="padding:0;border:none;">
                <div class="fm-detail">
                    <div class="fm-detail-head"><span style="font-size:1.2rem;">${icon}</span><span>${escHtml(f.name)}${isLink}</span></div>
                    <div class="fm-detail-grid">
                        <div><b>路径:</b><span style="color:var(--dark-title-color);word-break:break-all;">${escHtml(f.path)}</span></div>
                        <div><b>大小:</b>${f.isDir ? '-' : escHtml(f.sizeStr)}</div>
                        <div><b>权限:</b><span class="fm-mono">${escHtml(f.mode)}</span></div>
                        <div><b>所有者:</b>${escHtml(f.owner)}:${escHtml(f.group)}</div>
                        <div><b>修改:</b>${escHtml(fmtMtime(f.mtime))}</div>
                        <div><b>链接数:</b>${escHtml(f.nlink)}</div>
                    </div>
                    <div class="fm-actions">${actionBtns}</div>
                </div>
            </td>`
    }

    function render() {
        fileList.sort((a, b) => {
            if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
            let av = a[sortKey], bv = b[sortKey]
            if (sortKey === 'size') { av = a.size; bv = b.size }
            if (typeof av === 'string') av = av.toLowerCase(), bv = bv.toLowerCase()
            if (av < bv) return sortDesc ? 1 : -1
            if (av > bv) return sortDesc ? -1 : 1
            return 0
        })

        renderBreadcrumb()
        renderQuickPaths()
        renderSortIndicators()

        const frag = document.createDocumentFragment()
        const mobile = isMobile()

        if (currentPath !== '/') {
            const tr = document.createElement('tr')
            tr.className = 'fm-row'
            tr.innerHTML = `<td class="fm-dir" colspan="5">📁 ..</td>`
            tr.onclick = () => window.fmGoUp()
            tr.ondblclick = () => window.fmGoUp()
            frag.appendChild(tr)
        }

        for (let i = 0; i < fileList.length; i++) {
            const f = fileList[i]
            const icon = fileIcon(f)
            const isLink = f.isLink ? ' <span class="fm-dim">→</span>' : ''

            const tr = document.createElement('tr')
            tr.className = 'fm-row'
            tr.dataset.idx = i

            if (mobile) {
                tr.innerHTML =
                    `<td><span style="margin-right:4px;">${icon}</span><span style="font-weight:bold;">${escHtml(f.name)}${isLink}</span></td>
                     <td class="fm-info-row"><span>${escHtml(fmtMtime(f.mtime))}</span><span class="fm-mono">${escHtml(f.mode)}</span><span>${f.isDir ? '-' : escHtml(f.sizeStr)}</span></td>`
                tr.onclick = () => window.fmToggleDetail(i)
            } else {
                tr.innerHTML =
                    `<td${f.isDir ? ' class="fm-dir"' : ''}><span style="margin-right:4px;">${icon}</span>${escHtml(f.name)}${isLink}</td>
                     <td class="fm-dim" style="text-align:right;">${f.isDir ? '-' : escHtml(f.sizeStr)}</td>
                     <td class="fm-mono">${escHtml(f.mode)}</td>
                     <td class="fm-dim">${escHtml(fmtMtime(f.mtime))}</td>
                     <td style="text-align:center;"><span class="fm-dots">⋮</span></td>`
                tr.onclick = (e) => {
                    const rect = tr.getBoundingClientRect()
                    if (e.clientX - rect.left > rect.width - 60) window.fmToggleDetail(i)
                    else if (f.isDir) window.fmOpen(f.path, true)
                    else window.fmToggleDetail(i)
                }
            }
            tr.ondblclick = () => window.fmOpen(f.path, f.isDir)
            frag.appendChild(tr)

            const detailTr = document.createElement('tr')
            detailTr.id = `fm_detail_${i}`
            detailTr.style.display = 'none'
            detailTr.innerHTML = buildDetailPanel(f)
            frag.appendChild(detailTr)
        }

        $tbody.innerHTML = ''
        $tbody.appendChild(frag)
        $empty.style.display = fileList.length === 0 ? 'block' : 'none'
        $info.textContent = `${fileList.length} 项 (${fileList.filter(x => x.isDir).length} 目录, ${fileList.filter(x => !x.isDir).length} 文件)`
    }

    window.fmToggleDetail = (idx) => {
        const detailEl = document.getElementById(`fm_detail_${idx}`)
        if (!detailEl) return
        if (expandedRow !== null && expandedRow !== idx) {
            const prev = document.getElementById(`fm_detail_${expandedRow}`)
            if (prev) prev.style.display = 'none'
        }
        if (detailEl.style.display === 'none') { detailEl.style.display = 'table-row'; expandedRow = idx }
        else { detailEl.style.display = 'none'; expandedRow = null }
    }

    // ==================== 16. 交互逻辑 ====================
    async function loadDir(dir, options = {}) {
        const requestedPath = normalizePath(dir)
        if (!requestedPath || !requestedPath.startsWith('/')) {
            setStatus('main', 'error', '请输入以 / 开头的绝对路径')
            return false
        }

        const sequence = ++loadSequence
        expandedRow = null
        renderQuickPaths(requestedPath)
        renderBreadcrumb(requestedPath)
        setListLoading(true, requestedPath)
        setStatus('main', '', '')
        let result
        let disk
        try {
            ;[result, disk] = await Promise.all([FM.list(requestedPath), FM.df()])
        } catch (error) {
            result = { success: false, error: error && error.message ? error.message : String(error) }
        }
        if (sequence !== loadSequence) return false
        setListLoading(false)

        if (!result || !result.success) {
            renderBreadcrumb(currentPath)
            setStatus('main', 'error', '读取失败: ' + ((result && result.error) || '未知错误'))
            return false
        }

        currentPath = normalizePath(result.data.current_dir) || '/'
        localStorage.setItem('fm_path', currentPath)
        fileList = result.data.files
        document.getElementById('fm_path_input').value = currentPath
        setPathEditing(false)

        render()
        if (disk) $disk.textContent = `磁盘 ${disk.used}/${disk.total} (${disk.usePercent})`
        if (options.successMessage) setStatus('main', 'success', options.successMessage, options.keepStatus ? 0 : 1800)
        else setStatus('main', '', '')
        return true
    }

    window.fmRefresh = () => loadDir(currentPath)
    window.fmGoLocation = path => loadDir(path)
    window.fmGoUp = () => {
        if (currentPath === '/') return
        const clean = currentPath.replace(/\/$/, '')
        loadDir(clean.substring(0, clean.lastIndexOf('/')) || '/')
    }
    window.fmGoInputPath = async () => {
        const path = normalizePath(document.getElementById('fm_path_input').value)
        if (!path || !path.startsWith('/')) {
            setStatus('main', 'error', '请输入以 / 开头的绝对路径')
            setPathEditing(true, false)
            return false
        }
        return loadDir(path)
    }
    window.fmGoPath = p => loadDir(p)
    window.fmOpen = (path, isDir) => { if (isDir) loadDir(path); else window.fmEdit(path) }
    window.fmSort = k => {
        if (sortKey === k) sortDesc = !sortDesc
        else { sortKey = k; sortDesc = false }
        localStorage.setItem('fm_sort', sortKey)
        localStorage.setItem('fm_sortDesc', sortDesc ? '1' : '0')
        render()
    }
    document.getElementById('fm_path_input').addEventListener('keydown', event => {
        if (event.key === 'Enter') {
            event.preventDefault()
            window.fmGoInputPath()
        } else if (event.key === 'Escape') {
            event.preventDefault()
            setPathEditing(false)
            setStatus('main', '', '')
        }
    })
    document.getElementById('fm_path_input').addEventListener('blur', () => {
        requestAnimationFrame(() => {
            const control = document.getElementById('fm_path_control')
            if (control && !control.contains(document.activeElement)) {
                setPathEditing(false)
                setStatus('main', '', '')
            }
        })
    })
    document.getElementById('fm_path_control').addEventListener('click', event => {
        if (pathIsEditing()) return
        const crumb = event.target.closest('.fm-crumb-item')
        if (crumb && !crumb.classList.contains('is-current')) return
        setPathEditing(true)
    })

    window.fmAction = (path, act) => {
        if (act === 'edit') window.fmEdit(path)
        else if (act === 'download') window.fmDownload(path)
        else if (act === 'rename') window.fmShowRename(path)
        else if (act === 'chmod') window.fmShowChmod(path)
        else if (act === 'delete') window.fmDelete(path)
        else if (act === 'compress') window.fmCompress(path)
        else if (act === 'extract') window.fmExtract(path)
        else if (act === 'upload') { currentPath = path; window.fmShowUpload() }
    }

    window.fmEdit = async path => {
        const area = document.getElementById('fm_editor_area')
        editorTargetPath = path
        document.getElementById('fm_editor_title').textContent = '编辑: ' + path.substring(path.lastIndexOf('/') + 1)
        area.value = ''
        area.disabled = true
        setStatus('editor', 'loading', '正在读取文件')
        showModal('#fm_editor_modal')
        const result = await FM.readFile(path)
        if (!result.success) {
            setStatus('editor', 'error', '读取失败: ' + (result.error || '未知错误'))
            return
        }
        area.value = result.content
        area.disabled = false
        setStatus('editor', 'success', '文件已载入', 1200)
        setTimeout(() => area.focus(), 80)
    }
    window.fmSaveFile = async () => {
        const area = document.getElementById('fm_editor_area')
        const button = document.getElementById('fm_editor_save')
        setButtonBusy(button, true, '保存中…')
        area.disabled = true
        setStatus('editor', 'loading', '正在保存文件')
        const result = await FM.writeFile(editorTargetPath, area.value)
        if (!result.success) {
            area.disabled = false
            setButtonBusy(button, false)
            setStatus('editor', 'error', '保存失败: ' + (result.error || '未知错误'))
            return
        }
        setStatus('editor', 'success', '保存成功')
        await wait(450)
        closeModal('#fm_editor_modal')
        area.disabled = false
        setButtonBusy(button, false)
        await loadDir(currentPath, { successMessage: '文件已保存' })
    }

    window.fmDownload = async path => {
        const fname = path.substring(path.lastIndexOf('/') + 1)
        const dstDir = '/data/ufi-tools/uploads'
        const dst = `${dstDir}/${fname}`
        setStatus('main', 'loading', `正在准备下载 ${fname}`)
        const result = await runShellWithRoot(`mkdir -p '${shq(dstDir)}' && cp '${shq(toRealPath(path))}' '${shq(dst)}' && chmod 644 '${shq(dst)}' && echo ok`, 10000)
        if (!result.success || !result.content.includes('ok')) {
            setStatus('main', 'error', '下载准备失败: ' + (result.content || '未知错误'))
            return
        }
        const anchor = document.createElement('a')
        anchor.href = `/api/uploads/${encodeURIComponent(fname)}?t=${Date.now()}`
        anchor.download = fname
        anchor.style.display = 'none'
        document.body.appendChild(anchor)
        anchor.click()
        setTimeout(() => anchor.remove(), 1000)
        setStatus('main', 'success', `已开始下载 ${fname}`, 1800)
    }

    window.fmDelete = async path => {
        if (!await promptConfirm('确认删除', `将删除 <code>${escHtml(path)}</code>`)) return
        setStatus('main', 'loading', `正在删除 ${path.substring(path.lastIndexOf('/') + 1)}`)
        const result = await FM.rm(path)
        if (result.success) await loadDir(currentPath, { successMessage: '删除成功' })
        else setStatus('main', 'error', '删除失败: ' + (result.error || '未知错误'))
    }

    function openInputDialog(title, initialValue, callback) {
        const input = document.getElementById('fm_input_val')
        const okButton = document.getElementById('fm_input_ok')
        const cancelButton = document.getElementById('fm_input_cancel')
        document.getElementById('fm_input_title').textContent = title
        input.value = initialValue || ''
        input.disabled = false
        cancelButton.disabled = false
        setButtonBusy(okButton, false)
        setStatus('input', '', '')
        inputCallback = callback
        okButton.onclick = async () => {
            const value = input.value.trim()
            if (!value) { setStatus('input', 'warning', '名称不能为空'); return }
            if (value.includes('/') || value.includes('\\')) { setStatus('input', 'warning', '名称不能包含路径分隔符'); return }
            input.disabled = true
            cancelButton.disabled = true
            setButtonBusy(okButton, true, '处理中…')
            setStatus('input', 'loading', `${title}处理中`)
            let result
            try { result = await inputCallback(value) }
            catch (error) { result = { success: false, error: error && error.message ? error.message : String(error) } }
            if (!result || !result.success) {
                input.disabled = false
                cancelButton.disabled = false
                setButtonBusy(okButton, false)
                setStatus('input', 'error', (result && result.error) || `${title}失败`)
                return
            }
            setStatus('input', 'success', result.message || `${title}成功`)
            await wait(400)
            closeModal('#fm_input_modal')
            input.disabled = false
            cancelButton.disabled = false
            setButtonBusy(okButton, false)
            await loadDir(currentPath, { successMessage: result.message || `${title}成功` })
        }
        showModal('#fm_input_modal')
        setTimeout(() => { input.focus(); input.select() }, 100)
    }

    window.fmShowRename = path => {
        const oldName = path.substring(path.lastIndexOf('/') + 1)
        const parent = path.substring(0, path.lastIndexOf('/')) || '/'
        openInputDialog('重命名', oldName, async value => {
            if (value === oldName) return { success: true, message: '名称未改变' }
            const newPath = (parent === '/' ? '' : parent) + '/' + value
            const result = await FM.mv(path, newPath)
            return { success: result.success, error: '重命名失败: ' + (result.error || '未知错误'), message: '重命名成功' }
        })
    }

    window.fmShowNewDir = () => openInputDialog('新建文件夹', '', async value => {
        const path = (currentPath === '/' ? '' : currentPath) + '/' + value
        const result = await FM.mkdir(path)
        return { success: result.success, error: '创建失败: ' + (result.error || '未知错误'), message: '文件夹已创建' }
    })
    window.fmShowNewFile = () => openInputDialog('新建文件', '', async value => {
        const path = (currentPath === '/' ? '' : currentPath) + '/' + value
        const result = await FM.touch(path)
        return { success: result.success, error: '创建失败: ' + (result.error || '未知错误'), message: '文件已创建' }
    })

    window.fmShowChmod = (path) => {
        chmodTargetPath = path
        setStatus('chmod', '', '')
        setButtonBusy(document.getElementById('fm_chmod_save'), false)
        document.getElementById('fm_chmod_cancel').disabled = false
        document.getElementById('fm_chmod_path').textContent = path
        const f = fileList.find(x => x.path === path)
        const modeStr = f ? f.mode : 'drwxr-xr-x'
        const perm = modeStr.slice(1)
        const parseTriplet = (s) => ({ r: s[0] === 'r', w: s[1] === 'w', x: s[2] === 'x' || s[2] === 's' || s[2] === 't' })
        const u = parseTriplet(perm.slice(0, 3)), g = parseTriplet(perm.slice(3, 6)), o = parseTriplet(perm.slice(6, 9))
        document.getElementById('fm_chmod_ur').checked = u.r
        document.getElementById('fm_chmod_uw').checked = u.w
        document.getElementById('fm_chmod_ux').checked = u.x
        document.getElementById('fm_chmod_gr').checked = g.r
        document.getElementById('fm_chmod_gw').checked = g.w
        document.getElementById('fm_chmod_gx').checked = g.x
        document.getElementById('fm_chmod_or').checked = o.r
        document.getElementById('fm_chmod_ow').checked = o.w
        document.getElementById('fm_chmod_ox').checked = o.x
        window.fmUpdateChmodPreview()
        showModal('#fm_chmod_modal')
    }
    window.fmUpdateChmodPreview = () => {
        const triplet = (r, w, x) => (r ? 4 : 0) + (w ? 2 : 0) + (x ? 1 : 0)
        const u = triplet(document.getElementById('fm_chmod_ur').checked, document.getElementById('fm_chmod_uw').checked, document.getElementById('fm_chmod_ux').checked)
        const g = triplet(document.getElementById('fm_chmod_gr').checked, document.getElementById('fm_chmod_gw').checked, document.getElementById('fm_chmod_gx').checked)
        const o = triplet(document.getElementById('fm_chmod_or').checked, document.getElementById('fm_chmod_ow').checked, document.getElementById('fm_chmod_ox').checked)
        document.getElementById('fm_chmod_preview').textContent = `${u}${g}${o}`
    }
    ;['ur', 'uw', 'ux', 'gr', 'gw', 'gx', 'or', 'ow', 'ox'].forEach(id => {
        const el = document.getElementById('fm_chmod_' + id)
        if (el) el.onchange = window.fmUpdateChmodPreview
    })
    window.fmDoChmod = async () => {
        const mode = document.getElementById('fm_chmod_preview').textContent
        const saveButton = document.getElementById('fm_chmod_save')
        const cancelButton = document.getElementById('fm_chmod_cancel')
        setButtonBusy(saveButton, true, '保存中…')
        cancelButton.disabled = true
        setStatus('chmod', 'loading', `正在应用权限 ${mode}`)
        const result = await FM.chmod(chmodTargetPath, mode)
        if (!result.success) {
            setButtonBusy(saveButton, false)
            cancelButton.disabled = false
            setStatus('chmod', 'error', '修改失败: ' + (result.error || '未知错误'))
            return
        }
        setStatus('chmod', 'success', '权限修改成功')
        await wait(400)
        closeModal('#fm_chmod_modal')
        setButtonBusy(saveButton, false)
        cancelButton.disabled = false
        await loadDir(currentPath, { successMessage: '权限已更新' })
    }

    window.fmCompress = async (path) => {
        const name = path.substring(path.lastIndexOf('/') + 1)
        setStatus('main', 'loading', `正在压缩 ${name}`)
        const result = await FM.compress(path)
        if (result.success) await loadDir(currentPath, { successMessage: `${name} 压缩完成` })
        else setStatus('main', 'error', '压缩失败: ' + (result.error || '未知错误'))
    }

    window.fmExtract = async (path) => {
        const name = path.substring(path.lastIndexOf('/') + 1)
        setStatus('main', 'loading', `正在解压 ${name}`)
        const result = await FM.extract(path, currentPath)
        if (result.success) await loadDir(currentPath, { successMessage: `${name} 解压完成` })
        else setStatus('main', 'error', '解压失败: ' + (result.error || '未知错误'))
    }

    window.fmShowUpload = () => {
        document.getElementById('fm_upload_dir').textContent = currentPath
        const input = document.getElementById('fm_upload_input')
        input.value = ''
        input.disabled = false
        document.getElementById('fm_upload_progress').style.display = 'none'
        document.getElementById('fm_upload_bar').style.width = '0%'
        document.getElementById('fm_upload_cancel').disabled = false
        setButtonBusy(document.getElementById('fm_upload_start'), false)
        setStatus('upload', '', '')
        showModal('#fm_upload_modal')
    }
    window.fmDoUpload = async () => {
        const input = document.getElementById('fm_upload_input')
        const files = Array.from(input.files || [])
        if (!files.length) { setStatus('upload', 'warning', '请先选择文件'); return }
        const $prog = document.getElementById('fm_upload_progress')
        const $bar = document.getElementById('fm_upload_bar')
        const $text = document.getElementById('fm_upload_text')
        const startButton = document.getElementById('fm_upload_start')
        const cancelButton = document.getElementById('fm_upload_cancel')
        $prog.style.display = 'block'
        input.disabled = true
        cancelButton.disabled = true
        setButtonBusy(startButton, true, '上传中…')
        let done = 0
        let uploadedBytes = 0
        const totalBytes = files.reduce((sum, file) => sum + file.size, 0) || files.length
        // multipart 上传接口 /api/upload_file(path=当前真实目录), 取代慢且易失败的 base64 分块 shell。
        // 后端按设备绝对路径落盘, 不传 daemon 内部的 /proc/1/root 映射路径。
        const targetDir = currentPath || '/'
        const base = (typeof KANO_baseURL !== 'undefined' && KANO_baseURL) ? KANO_baseURL : '/api'
        for (let index = 0; index < files.length; index++) {
            const file = files[index]
            const beforePercent = Math.round((uploadedBytes / totalBytes) * 100)
            $text.textContent = `${index + 1}/${files.length} · ${file.name} · ${fmtSize(file.size)}`
            $bar.style.width = `${beforePercent}%`
            setStatus('upload', 'loading', `正在上传 ${file.name}`)
            try {
                const fd = new FormData()
                fd.append('file', file)
                fd.append('path', targetDir)
                const headers = {}
                if (typeof common_headers !== 'undefined' && common_headers) Object.assign(headers, common_headers)
                // 不要设 Content-Type: 让浏览器自带 multipart boundary(与主程序图片上传一致)。
                const resp = await fetch(`${base}/upload_file`, { method: 'POST', headers, body: fd })
                const d = await resp.json().catch(() => ({}))
                if (!resp.ok || d.result !== 'success') {
                    setStatus('upload', 'error', `上传 ${file.name} 失败: ${d.error || ('HTTP ' + resp.status)}`)
                    input.disabled = false
                    cancelButton.disabled = false
                    setButtonBusy(startButton, false)
                    return
                }
                done++
                uploadedBytes += file.size || 1
                $bar.style.width = `${Math.round((uploadedBytes / totalBytes) * 100)}%`
            } catch (e) {
                setStatus('upload', 'error', `上传 ${file.name} 失败: ${e.message || e}`)
                input.disabled = false
                cancelButton.disabled = false
                setButtonBusy(startButton, false)
                return
            }
        }
        $bar.style.width = '100%'
        $text.textContent = `${done}/${files.length} · 100%`
        setStatus('upload', 'success', `上传完成，共 ${done} 个文件`)
        await wait(650)
        closeModal('#fm_upload_modal')
        input.disabled = false
        cancelButton.disabled = false
        setButtonBusy(startButton, false)
        await loadDir(currentPath, { successMessage: `已上传 ${done} 个文件` })
    }

    let confirmResolver = null
    const promptConfirm = (title, body) => new Promise((resolve) => {
        if (confirmResolver) confirmResolver(false)
        confirmResolver = resolve
        document.getElementById('fm_confirm_title').textContent = title
        document.getElementById('fm_confirm_body').innerHTML = body
        showModal('#fm_confirm_modal')
    })
    window.fmResolveConfirm = value => {
        closeModal('#fm_confirm_modal')
        const resolve = confirmResolver
        confirmResolver = null
        if (resolve) resolve(!!value)
    }

    // ==================== 17. 窗口大小变化时重新渲染 ====================
    let lastWidth = window.innerWidth
    window.addEventListener('resize', () => {
        const w = window.innerWidth
        if ((lastWidth < 768) !== (w < 768) && fileList.length) render()
        lastWidth = w
    })

    LOG('loaded')
})()
//</script >
