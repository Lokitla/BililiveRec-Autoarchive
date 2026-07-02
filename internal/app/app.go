// Package app 提供 HTTP REST API 处理器
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"time"

	"github.com/user/bililive-recorder-autoarchive/internal/config"
	"github.com/user/bililive-recorder-autoarchive/internal/processor"
	"github.com/user/bililive-recorder-autoarchive/internal/storage"
	"github.com/user/bililive-recorder-autoarchive/internal/transcoder"
)

// App 应用程序结构体
type App struct {
	ctx        context.Context
	config     *config.Config
	processor  *processor.DefaultProcessor
	storage    storage.Storage
	transcoder *transcoder.Transcoder

	version   string
	buildTime string
}

// NewApp 创建新的应用实例
func NewApp() *App {
	return &App{}
}

// SetConfig 设置配置
func (a *App) SetConfig(cfg *config.Config) {
	a.config = cfg
}

// SetProcessor 设置处理器
func (a *App) SetProcessor(p *processor.DefaultProcessor) {
	a.processor = p
}

// SetStorage 设置存储
func (a *App) SetStorage(s storage.Storage) {
	a.storage = s
}

// SetTranscoder 设置转码器
func (a *App) SetTranscoder(t *transcoder.Transcoder) {
	a.transcoder = t
}

// GetTranscoder 获取转码器实例
func (a *App) GetTranscoder() *transcoder.Transcoder {
	return a.transcoder
}

// SetVersion 设置版本信息
func (a *App) SetVersion(version, buildTime string) {
	a.version = version
	a.buildTime = buildTime
}

// RegisterRoutes 注册 HTTP 路由
func (a *App) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/config", a.handleGetConfig)
	mux.HandleFunc("POST /api/config", a.handleSaveConfig)
	mux.HandleFunc("GET /api/tasks", a.handleGetTasks)
	mux.HandleFunc("POST /api/scan", a.handleScanNow)
	mux.HandleFunc("GET /api/stats", a.handleGetStats)
	mux.HandleFunc("GET /api/logs", a.handleGetErrorLogs)
	mux.HandleFunc("GET /api/system", a.handleGetSystemInfo)
	mux.HandleFunc("POST /api/shutdown", a.handleShutdown)
	mux.HandleFunc("POST /api/shutdown/now", a.handleShutdownNow)
	mux.HandleFunc("GET /api/health", a.handleHealth)
}

// ================== 数据结构 ==================

// ConfigData 配置数据传输对象
type ConfigData struct {
	InputDir           string   `json:"inputDir"`
	OutputRoot         string   `json:"outputRoot"`
	DiscardDir         string   `json:"discardDir"`
	MaxConcurrent      int      `json:"maxConcurrent"`
	MinFileSizeKB      int64    `json:"minFileSizeKB"`
	CheckVideoStream   bool     `json:"checkVideoStream"`
	DiscardFailedFiles bool     `json:"discardFailedFiles"`
	DeleteOriginal     bool     `json:"deleteOriginal"`
	ConflictMode       string   `json:"conflictMode"`
	ScanIntervalMin    int      `json:"scanIntervalMin"`
	ServerPort         int      `json:"serverPort"`
	WebhookPath        string   `json:"webhookPath"`
	FFmpegPath         string   `json:"ffmpegPath"`
	FFprobePath        string   `json:"ffprobePath"`
	CustomArgs         []string `json:"customArgs"`
	DefaultCover       string   `json:"defaultCover"`
	SaveHistory        bool     `json:"saveHistory"`
	PathTemplate       string   `json:"pathTemplate"`
	StreamerNameRegex  string   `json:"streamerNameRegex"`
}

// TaskInfo 任务信息传输对象
type TaskInfo struct {
	ID           string  `json:"id"`
	InputPath    string  `json:"inputPath"`
	OutputPath   string  `json:"outputPath"`
	StreamerName string  `json:"streamerName"`
	Status       string  `json:"status"`
	Progress     float64 `json:"progress"`
	Error        string  `json:"error"`
	CreatedAt    string  `json:"createdAt"`
	UpdatedAt    string  `json:"updatedAt"`
}

// Stats 统计信息
type Stats struct {
	TotalProcessed  int     `json:"totalProcessed"`
	TotalFailed     int     `json:"totalFailed"`
	TotalDiscarded  int     `json:"totalDiscarded"`
	PendingTasks    int     `json:"pendingTasks"`
	ProcessingTasks int     `json:"processingTasks"`
	TotalSizeGB     float64 `json:"totalSizeGB"`
}

// ErrorLogEntry 错误日志条目
type ErrorLogEntry struct {
	ID        int64  `json:"id"`
	Timestamp string `json:"timestamp"`
	FilePath  string `json:"filePath"`
	Error     string `json:"error"`
	Status    string `json:"status"`
}

// SystemInfo 系统信息
type SystemInfo struct {
	Version      string `json:"version"`
	BuildTime    string `json:"buildTime"`
	GoVersion    string `json:"goVersion"`
	ConfigPath   string `json:"configPath"`
	DatabasePath string `json:"databasePath"`
}

// ================== HTTP Handlers ==================

func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"status": "ok"})
}

func (a *App) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	if a.config == nil {
		writeJSON(w, ConfigData{})
		return
	}

	writeJSON(w, ConfigData{
		InputDir:           a.config.Processing.InputDir,
		OutputRoot:         a.config.Processing.OutputRoot,
		DiscardDir:         a.config.Processing.DiscardDir,
		MaxConcurrent:      a.config.Processing.MaxConcurrent,
		MinFileSizeKB:      a.config.Processing.MinFileSizeKB,
		CheckVideoStream:   a.config.Processing.CheckVideoStream,
		DiscardFailedFiles: a.config.Processing.DiscardFailedFiles,
		DeleteOriginal:     a.config.Processing.DeleteOriginal,
		ConflictMode:       a.config.Processing.ConflictMode,
		ScanIntervalMin:    a.config.Processing.ScanIntervalMin,
		ServerPort:         a.config.Server.Port,
		WebhookPath:        a.config.Server.WebhookPath,
		FFmpegPath:         a.config.FFmpeg.Path,
		FFprobePath:        a.config.FFmpeg.FFprobePath,
		CustomArgs:         a.config.FFmpeg.CustomArgs,
		DefaultCover:       a.config.Covers.DefaultCover,
		SaveHistory:        a.config.Covers.SaveHistory,
		PathTemplate:       a.config.Rules.PathTemplate,
		StreamerNameRegex:  a.config.Rules.StreamerNameRegex,
	})
}

func (a *App) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	var data ConfigData
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求数据")
		return
	}

	if a.config == nil {
		writeError(w, http.StatusInternalServerError, "配置未初始化")
		return
	}

	// 更新配置
	a.config.Processing.InputDir = data.InputDir
	a.config.Processing.OutputRoot = data.OutputRoot
	a.config.Processing.DiscardDir = data.DiscardDir
	a.config.Processing.MaxConcurrent = data.MaxConcurrent
	a.config.Processing.MinFileSizeKB = data.MinFileSizeKB
	a.config.Processing.CheckVideoStream = data.CheckVideoStream
	a.config.Processing.DiscardFailedFiles = data.DiscardFailedFiles
	a.config.Processing.DeleteOriginal = data.DeleteOriginal
	a.config.Processing.ConflictMode = data.ConflictMode
	a.config.Processing.ScanIntervalMin = data.ScanIntervalMin
	a.config.Server.Port = data.ServerPort
	a.config.Server.WebhookPath = data.WebhookPath
	a.config.FFmpeg.Path = data.FFmpegPath
	a.config.FFmpeg.FFprobePath = data.FFprobePath
	a.config.FFmpeg.CustomArgs = data.CustomArgs
	a.config.Covers.DefaultCover = data.DefaultCover
	a.config.Covers.SaveHistory = data.SaveHistory
	a.config.Rules.PathTemplate = data.PathTemplate
	a.config.Rules.StreamerNameRegex = data.StreamerNameRegex

	// 保存到配置文件
	configPath := filepath.Join(".", "config.yaml")
	if err := a.config.Save(configPath); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("保存配置失败: %v", err))
		return
	}

	// 热更新处理器配置
	if a.processor != nil {
		processorConfig := processor.Config{
			MaxConcurrent:      data.MaxConcurrent,
			InputDir:           data.InputDir,
			OutputRoot:         data.OutputRoot,
			DiscardDir:         data.DiscardDir,
			PathTemplate:       data.PathTemplate,
			CheckVideoStream:   data.CheckVideoStream,
			MinFileSizeKB:      data.MinFileSizeKB,
			DiscardFailedFiles: data.DiscardFailedFiles,
			ConflictMode:       processor.ConflictMode(data.ConflictMode),
			DefaultCoverPath:   data.DefaultCover,
			DeleteOriginal:     data.DeleteOriginal,
			ScanInterval:       time.Duration(data.ScanIntervalMin) * time.Minute,
		}
		a.processor.UpdateConfig(processorConfig)
		log.Println("处理器配置已热更新")
	}

	writeJSON(w, map[string]string{"status": "ok"})
}

func (a *App) handleGetTasks(w http.ResponseWriter, r *http.Request) {
	if a.processor == nil {
		writeJSON(w, []TaskInfo{})
		return
	}

	tasks := a.processor.Tasks()
	result := make([]TaskInfo, 0, len(tasks))

	for _, task := range tasks {
		errMsg := ""
		if task.Error != nil {
			errMsg = task.Error.Error()
		}

		result = append(result, TaskInfo{
			ID:           task.ID,
			InputPath:    task.InputPath,
			OutputPath:   task.OutputPath,
			StreamerName: task.StreamerName,
			Status:       string(task.Status),
			Progress:     task.Progress,
			Error:        errMsg,
			CreatedAt:    task.CreatedAt.Format(time.RFC3339),
			UpdatedAt:    task.UpdatedAt.Format(time.RFC3339),
		})
	}

	writeJSON(w, result)
}

func (a *App) handleScanNow(w http.ResponseWriter, r *http.Request) {
	log.Println("API 请求立即扫描")
	writeJSON(w, map[string]string{"status": "ok"})
}

func (a *App) handleGetStats(w http.ResponseWriter, r *http.Request) {
	stats := Stats{}

	if a.processor != nil {
		tasks := a.processor.Tasks()
		for _, task := range tasks {
			switch task.Status {
			case processor.StatusSuccess:
				stats.TotalProcessed++
			case processor.StatusFailed:
				stats.TotalFailed++
			case processor.StatusDiscarded:
				stats.TotalDiscarded++
			case processor.StatusPending:
				stats.PendingTasks++
			case processor.StatusProcessing:
				stats.ProcessingTasks++
			}
		}
	}

	writeJSON(w, stats)
}

func (a *App) handleGetErrorLogs(w http.ResponseWriter, r *http.Request) {
	if a.storage == nil {
		writeJSON(w, []ErrorLogEntry{})
		return
	}

	logs, err := a.storage.ListFailedLogs(context.Background(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "获取日志失败")
		return
	}

	result := make([]ErrorLogEntry, 0, len(logs))
	for _, entry := range logs {
		result = append(result, ErrorLogEntry{
			ID:        entry.ID,
			Timestamp: entry.CreatedAt.Format(time.RFC3339),
			FilePath:  entry.InputPath,
			Error:     entry.Error,
			Status:    entry.Status,
		})
	}

	writeJSON(w, result)
}

func (a *App) handleGetSystemInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, SystemInfo{
		Version:      a.version,
		BuildTime:    a.buildTime,
		GoVersion:    "go1.24",
		ConfigPath:   "config.yaml",
		DatabasePath: "data.db",
	})
}

func (a *App) handleShutdown(w http.ResponseWriter, r *http.Request) {
	log.Println("API 请求等待任务完成后关闭")
	// TODO: 实现等待任务完成后关闭
	writeJSON(w, map[string]string{"status": "shutting_down"})
}

func (a *App) handleShutdownNow(w http.ResponseWriter, r *http.Request) {
	log.Println("API 请求立即关闭")
	if a.processor != nil {
		a.processor.StopNow()
	}
	writeJSON(w, map[string]string{"status": "shutdown"})
	// 延迟退出，让响应发送完成
	go func() {
		time.Sleep(500 * time.Millisecond)
		log.Fatal("用户请求立即关闭")
	}()
}

// ================== 辅助函数 ==================

func writeJSON(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}
