package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/local/ufi-tools-u60pro/internal/ubus"
)

// ApnHandler 是 APN 管理的 handler。
type ApnHandler struct {
	Ubus *ubus.Client
}

// handleGetApnMode 获取 APN 模式（auto/manual）。
func (h *ApnHandler) handleGetApnMode(w http.ResponseWriter, r *http.Request) {
	result := h.Ubus.Call("zwrt_apn_object", "get_apn_mode", nil)
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data":    result,
	})
}

// handleSetApnMode 设置 APN 模式。
func (h *ApnHandler) handleSetApnMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ApnMode int `json:"apn_mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"error":   "invalid request body",
		})
		return
	}

	result := h.Ubus.Call("zwrt_apn_object", "set_apn_mode", map[string]any{
		"apn_mode": req.ApnMode,
	})
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
	})
}

// handleGetAutoApnList 获取自动 APN 列表。
func (h *ApnHandler) handleGetAutoApnList(w http.ResponseWriter, r *http.Request) {
	result := h.Ubus.Call("zwrt_apn_object", "getAutoApnList", nil)
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data":    result,
	})
}

// handleGetManuApnList 获取手动 APN 列表。
func (h *ApnHandler) handleGetManuApnList(w http.ResponseWriter, r *http.Request) {
	result := h.Ubus.Call("zwrt_apn_object", "getManuApnList", nil)
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data":    result,
	})
}

// handleAddManuApn 添加手动 APN。
func (h *ApnHandler) handleAddManuApn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Profilename    string `json:"profilename"`
		Wanapn         string `json:"wanapn"`
		Username       string `json:"username"`
		Password       string `json:"password"`
		PdpType        int    `json:"pdpType"`
		PppAuthMode    int    `json:"pppAuthMode"`
		ProfileId      string `json:"profileId"`
		RoamingPdpType int    `json:"roamingPdpType"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"error":   "invalid request body",
		})
		return
	}

	result := h.Ubus.Call("zwrt_apn_object", "addManuApn", map[string]any{
		"profilename":    req.Profilename,
		"wanapn":         req.Wanapn,
		"username":       req.Username,
		"password":       req.Password,
		"pdpType":        req.PdpType,
		"pppAuthMode":    req.PppAuthMode,
		"profileId":      req.ProfileId,
		"roamingPdpType": req.RoamingPdpType,
	})
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
	})
}

// handleModifyManuApn 修改手动 APN。
func (h *ApnHandler) handleModifyManuApn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Profilename    string `json:"profilename"`
		Wanapn         string `json:"wanapn"`
		Username       string `json:"username"`
		Password       string `json:"password"`
		PdpType        int    `json:"pdpType"`
		PppAuthMode    int    `json:"pppAuthMode"`
		ProfileId      string `json:"profileId"`
		IsEnable       bool   `json:"isEnable"`
		Cid            int    `json:"cid"`
		IsValid        int    `json:"isValid"`
		ExtraInt1      int    `json:"extraInt1"`
		RoamingPdpType int    `json:"roamingPdpType"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"error":   "invalid request body",
		})
		return
	}

	result := h.Ubus.Call("zwrt_apn_object", "modifyManuApn", map[string]any{
		"profilename":    req.Profilename,
		"wanapn":         req.Wanapn,
		"username":       req.Username,
		"password":       req.Password,
		"pdpType":        req.PdpType,
		"pppAuthMode":    req.PppAuthMode,
		"profileId":      req.ProfileId,
		"isEnable":       req.IsEnable,
		"cid":            req.Cid,
		"isValid":        req.IsValid,
		"extraInt1":      req.ExtraInt1,
		"roamingPdpType": req.RoamingPdpType,
	})
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
	})
}

// handleDeleteManuApn 删除手动 APN。
func (h *ApnHandler) handleDeleteManuApn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProfileId string `json:"profileId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"error":   "invalid request body",
		})
		return
	}

	result := h.Ubus.Call("zwrt_apn_object", "delete_manu_apn", map[string]any{
		"profileId": req.ProfileId,
	})
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
	})
}

// handleEnableManuApn 启用手动 APN。
func (h *ApnHandler) handleEnableManuApn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProfileId string `json:"profileId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"error":   "invalid request body",
		})
		return
	}

	result := h.Ubus.Call("zwrt_apn_object", "enable_manu_apn_id", map[string]any{
		"profileId": req.ProfileId,
	})
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
	})
}

// handleGetEnabledManuApnId 获取已启用的手动 APN ID。
func (h *ApnHandler) handleGetEnabledManuApnId(w http.ResponseWriter, r *http.Request) {
	result := h.Ubus.Call("zwrt_apn_object", "get_enabled_manu_apn_id", nil)
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data":    result,
	})
}

// handleGetAllApnData 获取所有 APN 数据（组合多个 ubus 调用）。
func (h *ApnHandler) handleGetAllApnData(w http.ResponseWriter, r *http.Request) {
	// 并发获取所有数据
	modeCh := make(chan map[string]any, 1)
	autoCh := make(chan map[string]any, 1)
	manuCh := make(chan map[string]any, 1)
	enabledCh := make(chan map[string]any, 1)

	go func() { modeCh <- h.Ubus.Call("zwrt_apn_object", "get_apn_mode", nil) }()
	go func() { autoCh <- h.Ubus.Call("zwrt_apn_object", "getAutoApnList", nil) }()
	go func() { manuCh <- h.Ubus.Call("zwrt_apn_object", "getManuApnList", nil) }()
	go func() { enabledCh <- h.Ubus.Call("zwrt_apn_object", "get_enabled_manu_apn_id", nil) }()

	mode := <-modeCh
	autoList := <-autoCh
	manuList := <-manuCh
	enabledId := <-enabledCh

	// 检查是否有错误
	if ubus.HasError(mode) || ubus.HasError(autoList) || ubus.HasError(manuList) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   "failed to get APN data",
		})
		return
	}

	// 组合数据，兼容旧格式
	result := map[string]any{
		"success": true,
		"data": map[string]any{
			"apn_mode":     mode,
			"auto_apn_list": autoList,
			"manu_apn_list": manuList,
			"enabled_id":    enabledId,
		},
	}

	writeJSON(w, http.StatusOK, result)
}

// handleGetApnAtCid 获取指定 CID 的 APN。
func (h *ApnHandler) handleGetApnAtCid(w http.ResponseWriter, r *http.Request) {
	cidStr := r.URL.Query().Get("cid")
	cid, err := strconv.Atoi(cidStr)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"error":   "invalid cid parameter",
		})
		return
	}

	result := h.Ubus.Call("zwrt_apn_object", "get_apn_at_cid", map[string]any{
		"cid": cid,
	})
	if ubus.HasError(result) {
		writeJSON(w, http.StatusOK, map[string]any{
			"success": false,
			"error":   result["error"],
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"data":    result,
	})
}
