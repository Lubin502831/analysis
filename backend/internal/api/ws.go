package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// TaskEvent 解析任务进度事件(WS 推送)
type TaskEvent struct {
	Stage    string `json:"stage"`    // upload/rule/ai/file_done/done/error
	Filename string `json:"filename"` // 当前处理的文件
	Done     int    `json:"done"`     // AI 批次已完成
	Total    int    `json:"total"`    // AI 批次总数
	Percent  int    `json:"percent"`  // 总进度 0~100
	Message  string `json:"message"`
}

// Task 一个上传解析任务:事件留痕,WS 断线重连可回放
type Task struct {
	ID         string
	Events     []TaskEvent
	Done       bool
	Failed     bool
	finishedAt time.Time
	mu         sync.Mutex
	listeners  map[chan TaskEvent]struct{}
}

// TaskManager 管理解析任务
type TaskManager struct {
	mu    sync.RWMutex
	tasks map[string]*Task
}

func newTaskManager() *TaskManager {
	tm := &TaskManager{tasks: map[string]*Task{}}
	go func() { // 清理完成超过 10 分钟的任务
		for range time.Tick(time.Minute) {
			tm.mu.Lock()
			for id, t := range tm.tasks {
				if t.Done && time.Since(t.finishedAt) > 10*time.Minute {
					delete(tm.tasks, id)
				}
			}
			tm.mu.Unlock()
		}
	}()
	return tm
}

func (tm *TaskManager) newTask(id string) *Task {
	t := &Task{ID: id, listeners: map[chan TaskEvent]struct{}{}}
	tm.mu.Lock()
	tm.tasks[id] = t
	tm.mu.Unlock()
	return t
}

func (tm *TaskManager) get(id string) *Task {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return tm.tasks[id]
}

// Emit 追加事件并广播给订阅者
func (t *Task) Emit(ev TaskEvent) {
	t.mu.Lock()
	t.Events = append(t.Events, ev)
	subs := make([]chan TaskEvent, 0, len(t.listeners))
	for ch := range t.listeners {
		subs = append(subs, ch)
	}
	t.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- ev:
		default: // 订阅者阻塞则丢弃,重连后从历史回放
		}
	}
}

// Finish 标记任务结束
func (t *Task) Finish(failed bool) {
	t.mu.Lock()
	t.Done, t.Failed = true, failed
	t.finishedAt = time.Now()
	t.mu.Unlock()
}

var wsUpgrader = websocket.Upgrader{
	CheckOrigin: func(*http.Request) bool { return true },
	ReadBufferSize: 4096, WriteBufferSize: 4096,
}

// wsProgress GET /api/ws/progress/:taskId —— 推送解析进度
func (s *Server) wsProgress(c *gin.Context) {
	task := s.Tasks.get(c.Param("taskId"))
	if task == nil {
		fail(c, http.StatusNotFound, "任务不存在或已过期")
		return
	}
	ws, err := wsUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer ws.Close()

	// 订阅实时事件
	ch := make(chan TaskEvent, 64)
	task.mu.Lock()
	history := append([]TaskEvent{}, task.Events...)
	if !task.Done {
		task.listeners[ch] = struct{}{}
	}
	task.mu.Unlock()
	defer func() {
		task.mu.Lock()
		delete(task.listeners, ch)
		task.mu.Unlock()
	}()

	// 先回放历史(断线重连不丢进度)
	for _, ev := range history {
		if err := ws.WriteJSON(ev); err != nil {
			return
		}
	}
	if task.Done {
		_ = ws.WriteJSON(TaskEvent{Stage: "closed", Message: "任务已结束"})
		return
	}

	// 实时推送;客户端关闭则退出
	go func() {
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				close(ch)
				return
			}
		}
	}()
	for ev := range ch {
		if err := ws.WriteJSON(ev); err != nil {
			return
		}
		if ev.Stage == "done" || ev.Stage == "error" {
			_ = ws.WriteJSON(TaskEvent{Stage: "closed", Message: "任务已结束"})
			return
		}
	}
}
