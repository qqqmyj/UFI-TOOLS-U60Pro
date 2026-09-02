package device

import (
	"fmt"
	"math/big"

	"github.com/local/ufi-tools-u60pro/internal/ubus"
)

// SetLTEBandLock 通过 ubus nwinfo_set_lte_ext_band 锁定 4G 频段。
// bands 为逗号分隔的频段号，如 "1,3,7"；空字符串表示自动（解锁全部）。
func (c *Collector) SetLTEBandLock(bands string) error {
	res := c.ubus.Call("zte_nwinfo_api", "nwinfo_set_lte_ext_band", map[string]any{
		"lte_band": bands,
	})
	if ubus.HasError(res) {
		return fmt.Errorf("nwinfo_set_lte_ext_band: %v", res["error"])
	}
	return nil
}

// SetNRBandLock 通过官方 WebUI 使用的 nwinfo_set_nrbandlock 锁定 5G SA 频段。
// bands 为逗号分隔的频段号，如 "41,78"；空字符串表示自动（解锁全部）。
func (c *Collector) SetNRBandLock(bands string) error {
	res := c.ubus.Call("zte_nwinfo_api", "nwinfo_set_nrbandlock", map[string]any{
		"nr5g_type": "0",
		"nr5g_band": bands,
	})
	if ubus.HasError(res) {
		return fmt.Errorf("nwinfo_set_nrbandlock SA: %v", res["error"])
	}
	return nil
}

// SetNRNSABandLock 通过 ubus nwinfo_set_nrbandlock 锁定 5G NSA 频段。
// bands 为逗号分隔的频段号，如 "41,78"；空字符串表示自动（解锁全部）。
func (c *Collector) SetNRNSABandLock(bands string) error {
	res := c.ubus.Call("zte_nwinfo_api", "nwinfo_set_nrbandlock", map[string]any{
		"nr5g_type": "1",
		"nr5g_band": bands,
	})
	if ubus.HasError(res) {
		return fmt.Errorf("nwinfo_set_nrbandlock NSA: %v", res["error"])
	}
	return nil
}

// LockLTECell 通过 ubus nwinfo_lock_lte_cell 锁定 4G 小区。
func (c *Collector) LockLTECell(pci, earfcn string) error {
	res := c.ubus.Call("zte_nwinfo_api", "nwinfo_lock_lte_cell", map[string]any{
		"lock_lte_pci":    pci,
		"lock_lte_earfcn": earfcn,
	})
	if ubus.HasError(res) {
		return fmt.Errorf("nwinfo_lock_lte_cell: %v", res["error"])
	}
	return nil
}

// UnlockLTECell 解锁 4G 小区（pci/earfcn 全传 0）。
func (c *Collector) UnlockLTECell() error {
	return c.LockLTECell("0", "0")
}

// LockNRCell 通过 ubus nwinfo_lock_nr_cell 锁定 5G 小区。
func (c *Collector) LockNRCell(pci, arfcn, band string) error {
	res := c.ubus.Call("zte_nwinfo_api", "nwinfo_lock_nr_cell", map[string]any{
		"lock_nr_pci":       pci,
		"lock_nr_earfcn":    arfcn,
		"lock_nr_cell_band": band,
	})
	if ubus.HasError(res) {
		return fmt.Errorf("nwinfo_lock_nr_cell: %v", res["error"])
	}
	return nil
}

// UnlockNRCell 解锁 5G 小区（pci/arfcn/band 全传 0）。
func (c *Collector) UnlockNRCell() error {
	return c.LockNRCell("0", "0", "0")
}

// GetBandLockInfo 从 nwinfo_get_netinfo 读取当前频段锁定状态。
// 返回 lte_band, lte_band_lock, nr5g_sa_band_lock, nr5g_nsa_band_lock 等字段。
func (c *Collector) GetBandLockInfo() map[string]any {
	res := c.ubus.Call("zte_nwinfo_api", "nwinfo_get_netinfo", nil)
	if ubus.HasError(res) {
		return nil
	}
	out := make(map[string]any)
	for _, k := range []string{
		"lte_band", "lte_band_lock", "gw_band_lock",
		"nr5g_sa_band_lock", "nr5g_nsa_band_lock", "nr5g_nrdc_band_lock",
		"lock_nr_cell", "lock_lte_cell",
		"lte_pci", "lte_action_channel",
		"nr5g_pci", "nr5g_action_channel", "nr5g_action_band",
	} {
		if v, ok := res[k]; ok {
			out[k] = v
		}
	}
	return out
}

// lteBandsToMask 将频段输入转换为位掩码字符串。
// 支持两种格式：
//   - 逗号分隔的频段号: "1,3,7" -> 计算掩码
//   - 单个数字(已是掩码): "65" -> 直接返回
//
// 使用 math/big.Int 支持 B66/B71 等超过 64 位的频段。
func lteBandsToMask(bands string) string {
	if bands == "" {
		return "0"
	}
	hasComma := false
	for i := 0; i < len(bands); i++ {
		if bands[i] == ',' {
			hasComma = true
			break
		}
	}
	if !hasComma {
		n, ok := new(big.Int).SetString(bands, 10)
		if !ok {
			return "0"
		}
		return n.String()
	}
	mask := new(big.Int)
	one := new(big.Int).SetInt64(1)
	for _, b := range splitComma(bands) {
		n := 0
		for _, c := range b {
			if c >= '0' && c <= '9' {
				n = n*10 + int(c-'0')
			}
		}
		if n > 0 {
			mask.Or(mask, new(big.Int).Lsh(one, uint(n-1)))
		}
	}
	return mask.String()
}

func splitComma(s string) []string {
	var parts []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ',' {
			if i > start {
				parts = append(parts, s[start:i])
			}
			start = i + 1
		}
	}
	if start < len(s) {
		parts = append(parts, s[start:])
	}
	return parts
}
