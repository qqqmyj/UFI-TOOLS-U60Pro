package api

import (
	"net/http"
	"strings"

	"github.com/local/ufi-tools-u60pro/internal/scheduler"
)

// 定时任务 5 条接口，字段与 UFI-TOOLS 前端 [scheduledTaskModule.kt] 对齐。
//
// [scheduledTaskModule.kt]: ../../UFI-TOOLS-http-server-version/app/src/main/java/com/minikano/f50_sms/modules/scheduledTask/scheduledTaskModule.kt

// taskJSON 是 add_task / get_task / list_tasks 用的请求/响应结构。
type taskJSON struct {
	ID               string            `json:"id"`
	Time             string            `json:"time"`
	RepeatDaily      bool              `json:"repeatDaily"`
	Action           map[string]string `json:"action,omitempty"`
	ActionMap        map[string]string `json:"actionMap,omitempty"`
	Key              int64             `json:"key,omitempty"`
	LastRunTimestamp *int64            `json:"lastRunTimestamp,omitempty"`
	HasTriggered     bool              `json:"hasTriggered,omitempty"`
}

// handleAddTask: POST /api/add_task (需鉴权)
//
// 请求体：{id,time,repeatDaily,action:{...}}（与前端 [main.js#handleSubmitTask] 一致）。
// 不存在则新建，存在则覆盖（与原 Kotlin 行为一致）。
//
// [main.js#handleSubmitTask]: ../../UFI-TOOLS-http-server-version/app/frontEnd/public/script/main.js
func (h *Deps) handleAddTask(w http.ResponseWriter, r *http.Request) {
	var body taskJSON
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	id := strings.TrimSpace(body.ID)
	timeStr := strings.TrimSpace(body.Time)
	if id == "" || timeStr == "" {
		writeError(w, "参数不完整")
		return
	}
	if body.Action == nil {
		writeError(w, "请传入action")
		return
	}
	if err := h.Scheduler.AddTask(id, timeStr, body.RepeatDaily, body.Action); err != nil {
		writeError(w, "添加任务失败: "+err.Error())
		return
	}
	writeOK(w)
}

// handleRemoveTask: POST /api/remove_task (需鉴权)
//
// 请求体：{"id":"<task-id>"}
// 成功响应：{"result":"removed"}（与前端 [main.js#deleteBtn] 期望一致）。
func (h *Deps) handleRemoveTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeError(w, "参数id不能为空")
		return
	}
	if err := h.Scheduler.RemoveTask(id); err != nil {
		writeError(w, "删除任务失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": "removed"})
}

// handleClearTask: POST /api/clear_task (需鉴权)
func (h *Deps) handleClearTask(w http.ResponseWriter, r *http.Request) {
	if err := h.Scheduler.ClearAll(); err != nil {
		writeError(w, "清空定时任务出错: "+err.Error())
		return
	}
	writeOK(w)
}

// handleListTasks: GET /api/list_tasks (需鉴权)
//
// 响应：{"tasks":[{...}, {...}]}
func (h *Deps) handleListTasks(w http.ResponseWriter, r *http.Request) {
	tasks := h.Scheduler.ListTasks()
	out := make([]taskJSON, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, taskToJSON(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": out})
}

// handleGetTask: GET /api/get_task?id=<id> (需鉴权)
func (h *Deps) handleGetTask(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeError(w, "缺少任务ID")
		return
	}
	t, ok := h.Scheduler.GetTask(id)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	writeJSON(w, http.StatusOK, taskToJSON(t))
}

func taskToJSON(t scheduler.Task) taskJSON {
	return taskJSON{
		ID:               t.ID,
		Time:             t.Time,
		RepeatDaily:      t.RepeatDaily,
		ActionMap:        t.ActionMap,
		Key:              t.Key,
		LastRunTimestamp: t.LastRunTimestamp,
		HasTriggered:     t.HasTriggered,
	}
}
