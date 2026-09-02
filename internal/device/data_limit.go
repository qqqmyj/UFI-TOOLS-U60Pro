package device

import (
	"errors"
	"fmt"

	"github.com/local/ufi-tools-u60pro/internal/ubus"
)

type MonthlyLimit struct {
	Enable int    `json:"enable"`
	Type   int    `json:"type"`
	Value  string `json:"value"`
	Ratio  int    `json:"ratio"`
	Raw    map[string]any `json:"-"`
}

func (c *Collector) MonthlyLimitGet() (MonthlyLimit, bool) {
	res := c.ubus.Call("zwrt_data", "get_wwandst_monthlimit", map[string]any{
		"source_module": "web",
		"cid":           1,
	})
	if ubus.HasError(res) {
		return MonthlyLimit{}, false
	}
	out := MonthlyLimit{Raw: res}
	if v, ok := res["enable"].(float64); ok {
		out.Enable = int(v)
	}
	if v, ok := res["type"].(float64); ok {
		out.Type = int(v)
	}
	if v, ok := res["value"].(string); ok {
		out.Value = v
	}
	if v, ok := res["ratio"].(float64); ok {
		out.Ratio = int(v)
	}
	return out, true
}

func (c *Collector) MonthlyLimitDisable() error {
	res := c.ubus.Call("zwrt_data", "set_wwandst_monthlimit", map[string]any{
		"source_module": "web",
		"cid":           1,
		"enable":        0,
	})
	if ubus.HasError(res) {
		return errors.New("set_wwandst_monthlimit disable failed")
	}
	return nil
}

func (c *Collector) MonthlyLimitSet(limit, unit string, extra map[string]any) error {
	payload := map[string]any{
		"source_module": "web",
		"cid":           1,
		"enable":        1,
	}
	if limit != "" {
		payload["value"] = limit
	}
	if unit != "" {
		var t int
		fmt.Sscanf(unit, "%d", &t)
		payload["type"] = t
	}
	if v, ok := extra["ratio"]; ok {
		payload["ratio"] = v
	} else {
		payload["ratio"] = 90
	}
	res := c.ubus.Call("zwrt_data", "set_wwandst_monthlimit", payload)
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return errors.New(errStr)
		}
		return errors.New("set_wwandst_monthlimit failed")
	}
	return nil
}

func (c *Collector) ClearDayGet() (string, bool) {
	res := c.ubus.Call("zwrt_data", "get_wwandst_clearday", map[string]any{
		"source_module": "web",
		"cid":           1,
	})
	if ubus.HasError(res) {
		return "", false
	}
	if v, ok := res["clearday"].(float64); ok {
		return fmt.Sprintf("%d", int(v)), true
	}
	return "", true
}

func (c *Collector) ClearDaySet(day string) error {
	if day == "" {
		return errors.New("clearday required")
	}
	var d int
	fmt.Sscanf(day, "%d", &d)
	res := c.ubus.Call("zwrt_data", "set_wwandst_clearday", map[string]any{
		"source_module": "web",
		"cid":           1,
		"enable":        1,
		"clearday":      d,
	})
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return errors.New(errStr)
		}
		return errors.New("set_wwandst_clearday failed")
	}
	return nil
}

func (c *Collector) CalibMonthSet(value string) error {
	if value == "" {
		return errors.New("calib value required")
	}
	res := c.ubus.Call("zwrt_data", "set_wwandst_calibmonth", map[string]any{
		"source_module": "web",
		"cid":           1,
		"type":          2,
		"value":         value,
	})
	if ubus.HasError(res) {
		if errStr, ok := res["error"].(string); ok {
			return errors.New(errStr)
		}
		return errors.New("set_wwandst_calibmonth failed")
	}
	return nil
}
