// Package main 是程序入口点
// BililiveRecorder 自动整理工具 - Linux 服务器版
package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"gopkg.in/natefinch/lumberjack.v2"

	"github.com/user/bililive-recorder-autoarchive/internal/app"
	"github.com/user/bililive-recorder-autoarchive/internal/config"
	"github.com/user/bililive-recorder-autoarchive/internal/ffmpeg"
	"github.com/user/bililive-recorder-autoarchive/internal/processor"
	"github.com/user/bililive-recorder-autoarchive/internal/scanner"
	"github.com/user/bililive-recorder-autoarchive/internal/storage"
	"github.com/user/bililive-recorder-autoarchive/internal/transcoder"
	"github.com/user/bililive-recorder-autoarchive/internal/webhook"
)

//go:embed all:frontend
var assets embed.FS

// 版本信息，通过编译时 ldflags 注入
var (
	Version   = "dev"
	BuildTime = "unknown"
)

func main() {
	// 命令行参数
	configPath := flag.String("config", "config.yaml", "配置文件路径")
	flag.Parse()

	// 设置日志
	setupFileLogging()

	log.Printf("BililiveRecorder 自动整理工具 %s (构建时间: %s) [Linux]", Version, BuildTime)

	// 加载配置
	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}

	// 初始化存储
	store, err := storage.New(storage.Config{DBPath: "data.db"})
	if err != nil {
		log.Fatalf("初始化存储失败: %v", err)
	}
	defer store.Close()

	// 初始化 FFmpeg
	ffmpegInstance := ffmpeg.New(ffmpeg.Config{
		FFmpegPath:  cfg.FFmpeg.Path,
		FFprobePath: cfg.FFmpeg.FFprobePath,
		CustomArgs:  cfg.FFmpeg.CustomArgs,
	})

	// 检查 FFmpeg 是否可用
	ctx := context.Background()
	if err := ffmpegInstance.CheckAvailable(ctx); err != nil {
		log.Printf("警告: FFmpeg 不可用: %v", err)
	}

	// 初始化扫描器
	scannerInstance := scanner.New(scanner.Config{
		InputDir:     cfg.Processing.InputDir,
		Extensions:   []string{".flv"},
		ScanInterval: time.Duration(cfg.Processing.ScanIntervalMin) * time.Minute,
		MinFileSize:  cfg.Processing.MinFileSizeKB * 1024,
	})

	// 初始化处理器
	processorInstance, err := processor.New(processor.Config{
		MaxConcurrent:      cfg.Processing.MaxConcurrent,
		InputDir:           cfg.Processing.InputDir,
		OutputRoot:         cfg.Processing.OutputRoot,
		DiscardDir:         cfg.Processing.DiscardDir,
		PathTemplate:       cfg.Rules.PathTemplate,
		CheckVideoStream:   cfg.Processing.CheckVideoStream,
		MinFileSizeKB:      cfg.Processing.MinFileSizeKB,
		DiscardFailedFiles: cfg.Processing.DiscardFailedFiles,
		ConflictMode:       processor.ConflictMode(cfg.Processing.ConflictMode),
		DefaultCoverPath:   cfg.Covers.DefaultCover,
		DeleteOriginal:     cfg.Processing.DeleteOriginal,
		ScanInterval:       time.Duration(cfg.Processing.ScanIntervalMin) * time.Minute,
		FFmpeg:             ffmpegInstance,
		Storage:            store,
		Scanner:            scannerInstance,
	})
	if err != nil {
		log.Fatalf("初始化处理器失败: %v", err)
	}

	// 初始化转码器
	transcoderInstance := transcoder.New(transcoder.Config{
		FFmpegPath:  cfg.FFmpeg.Path,
		FFprobePath: cfg.FFmpeg.FFprobePath,
		MaxWorkers:  cfg.Transcode.MaxConcurrent,
	})

	// 初始化 Webhook 服务器
	webhookInstance := webhook.New(webhook.Config{
		Port:        cfg.Server.Port,
		WebhookPath: cfg.Server.WebhookPath,
		InputDir:    cfg.Processing.InputDir,
		MaxFPS:      cfg.Transcode.MaxFPS,
	})

	// 注册文件关闭事件 -> 加入处理队列
	webhookInstance.On(webhook.EventFileClosed, func(event *webhook.Event) error {
		fullPath := webhookInstance.GetFullPath(event.EventData.RelativePath)
		return processorInstance.AddTask(fullPath)
	})

	// 设置转码器提供者（Webhook 需要通过 App 获取转码器）
	webhookInstance.SetApp(&transcoderProvider{tc: transcoderInstance})

	// 初始化应用
	webApp := app.NewApp()
	webApp.SetConfig(cfg)
	webApp.SetProcessor(processorInstance)
	webApp.SetStorage(store)
	webApp.SetTranscoder(transcoderInstance)
	webApp.SetVersion(Version, BuildTime)

	// 启动后台服务
	go func() {
		if err := webhookInstance.Start(); err != nil {
			log.Printf("Webhook 服务器错误: %v", err)
		}
	}()

	go func() {
		if err := processorInstance.Start(ctx); err != nil {
			log.Printf("处理器错误: %v", err)
		}
	}()

	// 启动定时扫描
	go func() {
		ticker := time.NewTicker(time.Duration(cfg.Processing.ScanIntervalMin) * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				groups, err := scannerInstance.Scan()
				if err != nil {
					log.Printf("扫描失败: %v", err)
					continue
				}
				for _, group := range groups {
					if err := processorInstance.ProcessGroup(group); err != nil {
						log.Printf("处理文件组失败: %v", err)
					}
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	// 设置 HTTP 路由
	mux := http.NewServeMux()
	webApp.RegisterRoutes(mux)

	// 前端静态文件
	fs := http.FileServer(http.FS(assets))
	mux.Handle("/", fs)

	// 启动 HTTP 服务器
	addr := fmt.Sprintf(":%d", cfg.Server.Port+1) // Web UI 端口 = webhook端口+1
	server := &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	go func() {
		log.Printf("Web 管理界面启动在 http://0.0.0.0%s", addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP 服务器错误: %v", err)
		}
	}()

	// 优雅关闭
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("正在关闭...")

	// 设置关闭超时
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP 服务器关闭错误: %v", err)
	}

	if err := webhookInstance.Stop(shutdownCtx); err != nil {
		log.Printf("Webhook 服务器关闭错误: %v", err)
	}

	log.Println("程序已退出")
}

// loadConfig 加载配置文件
func loadConfig(path string) (*config.Config, error) {
	// 如果配置文件不存在，创建默认配置
	if _, err := os.Stat(path); os.IsNotExist(err) {
		log.Printf("配置文件不存在，创建默认配置: %s", path)
		cfg := config.Default()
		if err := cfg.Save(path); err != nil {
			return nil, fmt.Errorf("保存默认配置失败: %w", err)
		}
		return cfg, nil
	}

	cfg, err := config.Load(path)
	if err != nil {
		return nil, fmt.Errorf("加载配置文件失败: %w", err)
	}

	// 补全缺失的配置字段
	cfg.FillDefaults()

	return cfg, nil
}

// setupFileLogging 设置文件日志记录
func setupFileLogging() {
	exePath, err := os.Executable()
	if err != nil {
		log.Printf("警告: 无法获取可执行文件路径: %v", err)
		return
	}
	exeDir := filepath.Dir(exePath)
	logPath := filepath.Join(exeDir, "app.log")

	logger := &lumberjack.Logger{
		Filename:   logPath,
		MaxSize:    10,
		MaxBackups: 5,
		MaxAge:     30,
		Compress:   true,
	}

	multiWriter := io.MultiWriter(os.Stdout, logger)
	log.SetOutput(multiWriter)
}

// transcoderProvider 实现 webhook.TranscoderProvider 接口
type transcoderProvider struct {
	tc *transcoder.Transcoder
}

func (tp *transcoderProvider) GetTranscoder() *transcoder.Transcoder {
	return tp.tc
}
