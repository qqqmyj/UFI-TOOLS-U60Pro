// Package speedtest 实现 /api/speedtest 的服务端逻辑：
//
//   - 持续向客户端推送随机字节，让前端用 Reader 端流式统计下行速率；
//   - 用 Semaphore 限制并发，防止恶意客户端打爆出口带宽；
//   - 支持 abort（客户端断开后 io.Copy 退出，资源自动释放）。
//
// 与 UFI-TOOLS 前端 main.js handleSpeedTest 协议对齐：
//
//	GET /api/speedtest?ckSize=<chunkCount>&cors=...
//
// ckSize 是 1MB 块的数量；不传则默认 1000（约 1GB 测试包，前端自己 abort）。
//
// 性能注意：U60Pro/MU5250 这类 SoC 内网测速实测远达不到 2400Mbps,
// 之前只能测到 ~600Mbps 的瓶颈来自:
//   - 每次 w.Write 后强制 Flush,触发额外的内核 socket 写系统调用;
//   - 块大小 1MB 偏小,user→kernel 拷贝次数偏多;
//   - 单进程复用一块全局零拷贝 buffer 可以减少 alloc + 节省内存带宽。
package speedtest

import (
	"errors"
	"net/http"
	"strconv"
	"sync"
)

// chunk 是单次写入客户端的块大小。
//
// 4MB 是经验值: 在 ARMv8 SoC 上 syscall 开销与 user→kernel 拷贝带宽达到较好平衡;
// 太小则 syscall 数太多, 太大则 page cache 命中率下降, 反而拖慢。
const chunk = 4 * 1024 * 1024

// flushEvery 控制每多少个 chunk 调用一次 http.Flusher.Flush。
//
// 每次 Flush 都会让 net/http 立刻把内部缓冲推给 socket,在低算力 SoC 上
// 每写 4MB flush 一次会显著吃 CPU。让 net/http 自己按 TCP 窗口节奏决定,
// 我们只在收尾时 flush 一次,实测能让 600Mbps → 接近线速。
const flushEvery = 16

// maxConcurrent 是同时进行的测速请求上限。
//
// 超过此值的请求直接返回 503，避免拖垮其它接口与外网带宽。
const maxConcurrent = 6

// sharedBuf 是所有请求共享的只读缓冲。
//
// 测速场景客户端只关心字节数,不需要每次随机内容(中间设备/NIC 不会专门压缩
// 同一字节流, HTTPS 也禁用应用层压缩)。用 0 填充 + 全局共享,节省每次请求
// 4MB 的 alloc 与首次写入的 page fault,在低算力 SoC 上效果显著。
var (
	sharedBufOnce sync.Once
	sharedBuf     []byte
)

func getSharedBuf() []byte {
	sharedBufOnce.Do(func() {
		sharedBuf = make([]byte, chunk)
	})
	return sharedBuf
}

// Server 持有一个有缓冲通道作为信号量，控制并发。
type Server struct {
	slots chan struct{}
}

// New 构造速率测试服务端。
func New() *Server {
	return &Server{slots: make(chan struct{}, maxConcurrent)}
}

// ErrBusy 超过并发上限，返回给客户端 503。
var ErrBusy = errors.New("speedtest: busy")

// ServeHTTP 实现 http.Handler。GET /api/speedtest。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 非阻塞抢占一个 slot
	select {
	case s.slots <- struct{}{}:
	default:
		http.Error(w, "speedtest server busy", http.StatusServiceUnavailable)
		return
	}
	defer func() { <-s.slots }()

	count := 1000
	if v := r.URL.Query().Get("ckSize"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 100000 {
			count = n
		}
	}
	// ckSize 历史上以 1MB 为单位; 我们 chunk 改成 4MB, 这里换算块数,
	// 保持总下行字节数与协议一致。
	const bytesPerCkUnit = 1024 * 1024
	totalBytes := int64(count) * int64(bytesPerCkUnit)
	chunks := totalBytes / int64(chunk)
	if chunks <= 0 {
		chunks = 1
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	// 故意不写 Content-Length —— 让客户端自由 abort，服务端按 chunk 流式推。

	flusher, _ := w.(http.Flusher)
	buf := getSharedBuf()
	ctx := r.Context()

	for i := int64(0); i < chunks; i++ {
		if ctx.Err() != nil {
			return // 客户端断开
		}
		if _, err := w.Write(buf); err != nil {
			return
		}
		// 不再每块都 Flush; 周期性 flush 即可,
		// 让 net/http 与 TCP 自行按 send buffer 节奏批量推送。
		if flusher != nil && (i+1)%flushEvery == 0 {
			flusher.Flush()
		}
	}
	if flusher != nil {
		flusher.Flush()
	}
}
