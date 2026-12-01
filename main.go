package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"PromAI/pkg/alerting/aggnotify"
	"PromAI/pkg/config"
	"PromAI/pkg/database"
	"PromAI/pkg/metrics"
	"PromAI/pkg/notify"
	piagent "PromAI/pkg/pi-agent"
	"PromAI/pkg/prometheus"
	"PromAI/pkg/report"
	"PromAI/pkg/status"
	"PromAI/pkg/taskmanager"
	"PromAI/pkg/utils"

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v2"
)

// loadConfig 加载配置文件
func loadConfig(path string) (*config.Config, error) {
	data, err := os.ReadFile(path) // 读取配置文件
	if err != nil {
		return nil, fmt.Errorf("reading config file: %w", err)
	}

	var config config.Config // 定义配置结构体
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("parsing config file: %w", err)
	} // 解析配置文件
	// 从环境变量中获取 PrometheusURL
	if envPrometheusURL := os.Getenv("PROMETHEUS_URL"); envPrometheusURL != "" {
		log.Printf("使用环境变量中的 Prometheus URL: %s", envPrometheusURL)
		config.PrometheusURL = envPrometheusURL
		config.PrometheusUsername = os.Getenv("PROMETHEUS_USERNAME")
		config.PrometheusPassword = os.Getenv("PROMETHEUS_PASSWORD")
	} else {
		log.Printf("使用配置文件中的 Prometheus URL: %s", config.PrometheusURL)
	}
	// Prometheus 凭据允许独立于 URL 通过环境变量覆盖（避免明文写入配置文件）
	if envPromUser := os.Getenv("PROMETHEUS_USERNAME"); envPromUser != "" {
		config.PrometheusUsername = envPromUser
	}
	if envPromPass := os.Getenv("PROMETHEUS_PASSWORD"); envPromPass != "" {
		config.PrometheusPassword = envPromPass
	}
	// 管理后台凭据环境变量覆盖（优先于配置文件）
	if envAdminUser := os.Getenv("PROMAI_AUTH_USERNAME"); envAdminUser != "" {
		config.Auth.Username = envAdminUser
	}
	if envAdminPass := os.Getenv("PROMAI_AUTH_PASSWORD"); envAdminPass != "" {
		config.Auth.Password = envAdminPass
	}
	if envJWT := os.Getenv("PROMAI_JWT_SECRET"); envJWT != "" {
		config.Auth.JWTSecret = envJWT
	}
	return &config, nil // 返回配置结构体
}

// setup 初始化应用程序
func setup(configPath string) (*prometheus.Client, *config.Config, error) {
	config, err := loadConfig(configPath)
	if err != nil {
		return nil, nil, fmt.Errorf("loading config: %w", err)
	}

	client, err := prometheus.NewClient(config.PrometheusURL, config.PrometheusUsername, config.PrometheusPassword)
	if err != nil {
		return nil, nil, fmt.Errorf("initializing Prometheus client: %w", err)
	}
	return client, config, nil
}

func main() {
	// 设置命令行参数
	configPath := flag.String("config", "config/config.yaml", "配置文件路径")
	port := flag.String("port", ":8091", "服务端口")
	flag.Parse()

	// 初始化应用程序
	client, config, err := setup(*configPath)
	if err != nil {
		log.Fatalf("Failed to setup application: %v", err)
	}

	// 创建指标收集器
	collector := metrics.NewCollector(client.API, config)

	// 设置全局端口
	utils.SetGlobalPort(strings.TrimPrefix(*port, ":"))

	// 初始化 SQLite 数据库
	dbPath := "promai.db"
	if envDB := os.Getenv("PROMAI_DB_PATH"); envDB != "" {
		dbPath = envDB
	}
	// 先注入数据加密密钥（数据源密码/AI Key 等加解密与鉴权密钥体系一致），
	// 必须在任何 DB 读写（含 SeedFromConfig）之前，避免使用错误密钥加密。
	database.SetStoreKey(config.Auth.JWTSecret)
	if err := database.InitDB(dbPath); err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}
	// 迁移存量明文凭据为加密存储（幂等，仅处理一次）
	if err := database.MigrateSecrets(); err != nil {
		log.Printf("Warning: 存量凭据加密迁移失败: %v", err)
	}
	if err := database.ImportSQLFileIfNeeded(config); err != nil {
		log.Fatalf("Failed to import bootstrap SQL: %v", err)
	}
	// 从配置文件导入初始数据到数据库
	if err := database.SeedFromConfig(config); err != nil {
		log.Printf("Warning: failed to seed database: %v", err)
	}

	// 从数据库加载历史巡检快照到内存
	loadLatestReports()

	// 创建全局定时调度器
	globalScheduler = cron.New(cron.WithParser(cron.NewParser(cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)))

	// 设置 HTTP 路由
	setupRoutes(collector, config)

	// 系统设置页保存的定时巡检表达式优先于 config.yaml（DB 持久化）
	if v := database.GetAppSetting("cron_schedule"); v != "" && v != config.CronSchedule {
		log.Printf("[Config] 使用系统设置中的定时巡检表达式: %s（覆盖 config.yaml）", v)
		config.CronSchedule = v
	}

	// 启动全局定时调度器（从配置文件和数据库加载定时任务，含数据源同步任务）
	startGlobalScheduler(config, collector)

	// 启动外部告警源（n9e/华为云）规则周期同步
	startExternalSyncScheduler()

	// 启动业务 API 主动拨测引擎（定时探测并按监听器写回结果）
	startProbeEngine()

	// 启动告警聚合适配器引擎（窗口收集 → 合并卡片 → 可插拔渠道适配器）
	aggnotify.DefaultEngine.Start()

	// 启动告警子系统（evaluator + dispatcher + notifier）
	if a, err := startAlerting(); err != nil {
		log.Printf("[Alerting] 启动失败: %v", err)
	} else {
		adminAlerting = a
		log.Printf("[Alerting] 子系统启动成功")
	}

	// 配置报告清理
	if config.ReportCleanup.Enabled {
		cleanupSchedule := config.ReportCleanup.CronSchedule
		if cleanupSchedule == "" {
			cleanupSchedule = "0 2 * * *"
		}
		if cleanupSchedule != "" {
			c := cron.New()
			_, err := c.AddFunc(cleanupSchedule, func() {
				if err := report.CleanupReports(config.ReportCleanup.MaxAge); err != nil {
					log.Printf("报告清理失败: %v", err)
					return
				}
				log.Printf("报告清理成功")
			})
			if err != nil {
				log.Printf("设置清理定时任务失败: %v", err)
			} else {
				c.Start()
				log.Printf("报告清理定时任务已启动，执行周期: %s", cleanupSchedule)
			}
		}
	}

	// 配置告警历史清理（按保留天数删除历史告警，防止表无限增长）
	startAlertHistoryCleanup(config)

	// 启动 HTTP 服务器
	log.Printf("==========================================")
	log.Printf("PromAI 系统监控平台启动成功！")
	log.Printf("==========================================")
	log.Printf("服务端口: %s", *port)
	log.Printf("")
	log.Printf("访问地址:")
	log.Printf("  首页: http://localhost%s/api/promai", *port)
	log.Printf("  管理后台: http://localhost%s/api/promai/admin", *port)
	log.Printf("  巡检进度: http://localhost%s/api/promai/progress", *port)
	log.Printf("  历史报告: http://localhost%s/api/promai/reports/history", *port)
	log.Printf("")
	log.Printf("API接口:")
	log.Printf("  生成报告: GET http://localhost%s/api/promai/getreport", *port)
	log.Printf("  报告列表: GET http://localhost%s/api/promai/reports/list", *port)
	log.Printf("  状态页面: GET http://localhost%s/api/promai/status", *port)
	log.Printf("  静态文件: http://localhost%s/api/promai/reports/", *port)
	log.Printf("")
	log.Printf("数据源配置:")
	log.Printf("  默认数据源: %s", config.PrometheusURL)
	if len(config.DataSources) > 0 {
		log.Printf("  额外数据源:")
		for _, ds := range config.DataSources {
			log.Printf("    - %s: %s", ds.Name, ds.URL)
		}
	}
	log.Printf("")
	log.Printf("定时任务:")
	if config.CronSchedule != "" {
		log.Printf("  巡检任务: %s", config.CronSchedule)
	} else {
		log.Printf("  巡检任务: 未配置")
	}
	if config.ReportCleanup.Enabled {
		log.Printf("  报告清理: %s", config.ReportCleanup.CronSchedule)
	} else {
		log.Printf("  报告清理: 未启用")
	}
	log.Printf("")
	log.Printf("通知配置:")
	if config.Notifications.Dingtalk.Enabled {
		log.Printf("  钉钉通知: 已启用")
	}
	if config.Notifications.Email.Enabled {
		log.Printf("  邮件通知: 已启用")
	}
	if config.Notifications.WeChatWork.Enabled {
		log.Printf("  企业微信: 已启用")
	}
	if config.Notifications.Feishu.Enabled {
		log.Printf("  飞书通知: 已启用")
	}
	if config.Notifications.WeChatApp.Enabled {
		log.Printf("  企业微信应用: 已启用")
	}
	log.Printf("==========================================")
	log.Printf("服务器正在运行...")

	if err := http.ListenAndServe(*port, securityMiddleware(gzipMiddleware(http.DefaultServeMux))); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}

// securityMiddleware 全局安全加固：安全响应头 + POST 请求体大小限制。
func securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 安全响应头（无论是否压缩都设置）
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		// 限制请求体大小，防止超大 body 耗尽内存（webhook 内部另有 4MB 上限）
		if r.Method == "POST" || r.Method == "PUT" || r.Method == "PATCH" {
			r.Body = http.MaxBytesReader(w, r.Body, 32<<20) // 32MB
		}
		next.ServeHTTP(w, r)
	})
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		// 跳过流式接口 (AI Chat SSE)
		if strings.HasPrefix(r.URL.Path, "/api/promai/ai/chat") {
			next.ServeHTTP(w, r)
			return
		}
		gw := gzip.NewWriter(w)
		defer gw.Close()
		w.Header().Set("Content-Encoding", "gzip")
		next.ServeHTTP(&gzipResponseWriter{ResponseWriter: w, gw: gw}, r)
	})
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gw *gzip.Writer
}

func (grw *gzipResponseWriter) Write(b []byte) (int, error) {
	return grw.gw.Write(b)
}

func (grw *gzipResponseWriter) Flush() {
	if f, ok := grw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// 全局定时调度器，由 admin API 动态管理
var globalScheduler *cron.Cron
var cronTaskCounter int64
var adminAPI *AdminAPI

// jwtSecretGlobal 全局 JWT 签名密钥，由 setupRoutes 从配置注入，
// 供历史遗留路由（报告静态文件等）与 AdminAPI 之外的接口鉴权使用。
var jwtSecretGlobal string

// requireAuth 独立的 JWT 鉴权中间件（与 AdminAPI.authMiddleware 逻辑一致），
// 用于保护 setupRoutes 中注册的历史接口。
func requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			writeError(w, 401, "未登录")
			return
		}
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || parts[0] != "Bearer" {
			writeError(w, 401, "无效的认证令牌")
			return
		}
		if _, err := validateToken(parts[1], jwtSecretGlobal); err != nil {
			log.Printf("[Auth] Token 校验失败: %v", err)
			writeError(w, 401, "认证令牌无效或已过期")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// setupRoutes 设置 HTTP 路由
func setupRoutes(collector *metrics.Collector, config *config.Config) *AdminAPI {
	// 注入全局 JWT 密钥（loadConfig 已做环境变量覆盖）
	jwtSecretGlobal = config.Auth.JWTSecret
	// 注入数据加密密钥（数据源密码/AI Key 等加解密与鉴权密钥体系一致）
	database.SetStoreKey(jwtSecretGlobal)

	// 设置首页路由（公开：重定向到前端 SPA）
	http.HandleFunc("/api/promai/", indexHandler)
	http.HandleFunc("/api/promai/index", indexHandler)

	// 以下历史接口/静态文件均需 JWT 鉴权，防止未授权访问报告与监控数据
	http.Handle("/api/promai/reports/", requireAuth(http.StripPrefix("/api/promai/reports/", http.FileServer(http.Dir("reports")))))
	http.Handle("/api/promai/getreport", requireAuth(http.HandlerFunc(makeReportHandler(collector, config))))
	http.Handle("/api/promai/reports/list", requireAuth(http.HandlerFunc(reportsListHandler)))
	http.Handle("/api/promai/activities", requireAuth(http.HandlerFunc(recentActivitiesHandler)))
	http.Handle("/api/promai/progress", requireAuth(http.HandlerFunc(progressHandler)))
	http.Handle("/api/promai/reports/history", requireAuth(http.HandlerFunc(reportsHandler)))
	http.Handle("/api/promai/status", requireAuth(http.HandlerFunc(makeStatusHandler(collector.Client, config))))
	http.Handle("/api/promai/tasks", requireAuth(http.HandlerFunc(tasksHandler)))
	http.Handle("/api/promai/tasks/", requireAuth(http.HandlerFunc(taskDetailHandler)))

	// 将首页替换为后台登录页面（前端 SPA）
	if _, err := os.Stat("frontend/dist"); err == nil {
		distDir := "frontend/dist"
		http.Handle("/promai/assets/", http.StripPrefix("/promai/", http.FileServer(http.Dir(distDir))))
		http.Handle("/promai/favicon.svg", http.StripPrefix("/promai/", http.FileServer(http.Dir(distDir))))
		http.HandleFunc("/promai", func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, distDir+"/index.html")
		})
		http.HandleFunc("/promai/", func(w http.ResponseWriter, r *http.Request) {
			path := distDir + r.URL.Path[len("/promai/"):]
			if _, err := os.Stat(path); err == nil {
				http.ServeFile(w, r, path)
			} else {
				http.ServeFile(w, r, distDir+"/index.html")
			}
		})
		log.Printf("  前端构建产物已加载 (frontend/dist)")
	}

	// 注册管理 API 路由
	adminAPI = NewAdminAPI(collector, config, database.DB)
	adminAPI.RegisterHandlers(http.DefaultServeMux)

	// 注册 AI Agent 路由
	aiAgent := piagent.NewAgentHandler(config, collector, database.DB, config.Auth.JWTSecret)
	aiAgent.RegisterRoutes(http.DefaultServeMux, adminAPI.authMiddleware)
	// 设置全局句柄，供告警通知器、定时巡检等后台任务调用无头 AI 分析
	piagent.DefaultAgentHandler = aiAgent

	return adminAPI

}

// startGlobalScheduler 启动全局定时调度器
func startGlobalScheduler(config *config.Config, collector *metrics.Collector) {
	// 清除旧任务，防止泄漏
	globalScheduler.Stop()
	globalScheduler = cron.New(cron.WithParser(cron.NewParser(cron.SecondOptional | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)))

	// 从数据库加载定时任务
	var dbJobs []database.CronJob
	database.DB.Where("enabled = ?", true).Find(&dbJobs)
	for _, job := range dbJobs {
		j := job
		_, err := globalScheduler.AddFunc(j.Schedule, func() {
			log.Printf("[Cron] 执行定时任务: %s", j.Name)
			doInspection(config, collector, j)
		})
		if err != nil {
			log.Printf("[Cron] 调度任务 %s 失败 (%s): %v", j.Name, j.Schedule, err)
		} else {
			log.Printf("[Cron] 已调度任务: %s (%s)", j.Name, j.Schedule)
		}
	}

	// 保留原有配置文件的定时任务（兼容）
	if config.CronSchedule != "" {
		_, err := globalScheduler.AddFunc(config.CronSchedule, func() {
			log.Printf("[Cron] 执行定时巡检任务(配置文件)...")
			var dsIDPtr *uint
			if preferred := resolveConfigScheduleDatasourceID(); preferred != nil {
				dsID := *preferred
				dsIDPtr = &dsID
				log.Printf("[Cron] 配置文件定时巡检将使用数据源 ID=%d", dsID)
			} else {
				log.Printf("[Cron] 未找到默认数据源，回退为全局配置巡检")
			}
			doSingleInspection(config, collector, database.CronJob{Name: "配置文件定时巡检"}, dsIDPtr, "cron")
		})
		if err != nil {
			log.Printf("[Cron] 调度配置文件任务失败: %v", err)
		} else {
			log.Printf("[Cron] 已调度配置文件任务: %s", config.CronSchedule)
		}
	}

	// 重新加载数据源同步定时任务（调度器重建后原任务已丢失）
	if adminAPI != nil {
		adminAPI.reloadSyncCron()
	}

	globalScheduler.Start()
	log.Printf("[Cron] 定时调度器已启动（时区: %s，cron 表达式按该时区触发）", time.Now().Location().String())
}

// startAlertHistoryCleanup 启动告警历史自动清理：每天凌晨 3 点删除超过保留天数的历史记录。
// 保留天数读取系统设置 alert_history_retention_days（默认 30），可在系统设置中修改。
func startAlertHistoryCleanup(config *config.Config) {
	retentionDays := 30
	if v := database.GetAppSettingDefault("alert_history_retention_days", "30"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			retentionDays = n
		}
	}
	ah := cron.New()
	if _, err := ah.AddFunc("0 3 * * *", func() {
		cutoff := time.Now().AddDate(0, 0, -retentionDays)
		res := database.DB.Where("created_at < ?", cutoff).Delete(&database.AlertHistory{})
		if res.Error != nil {
			log.Printf("告警历史清理失败: %v", res.Error)
			return
		}
		log.Printf("告警历史清理完成: 删除 %d 条超过 %d 天的记录", res.RowsAffected, retentionDays)
	}); err != nil {
		log.Printf("设置告警历史清理任务失败: %v", err)
	} else {
		ah.Start()
		log.Printf("告警历史清理任务已启动，保留天数: %d，执行周期: 每日 03:00", retentionDays)
	}
}

func resolveConfigScheduleDatasourceID() *uint {
	var defaultDS database.DataSource
	if err := database.DB.Where("enabled = ? AND is_default = ?", true, true).
		Order("id asc").
		First(&defaultDS).Error; err == nil {
		return &defaultDS.ID
	}

	var enabledSources []database.DataSource
	database.DB.Where("enabled = ?", true).Order("id asc").Find(&enabledSources)
	if len(enabledSources) == 1 {
		return &enabledSources[0].ID
	}
	return nil
}

// executeInspectionWithProgress 带进度更新的巡检执行
func executeInspectionWithProgress(collector *metrics.Collector, config *config.Config, prometheusURL string, taskID string) (*report.ReportData, error) {
	// 开始执行巡检
	taskmanager.GlobalTaskManager.UpdateTaskProgress(taskID, 25, "收集系统资源数据")

	// 收集指标数据
	data, err := collector.CollectMetrics()
	if err != nil {
		taskmanager.GlobalTaskManager.FailStep(taskID, "收集系统资源数据", err.Error())
		return nil, fmt.Errorf("collecting metrics: %w", err)
	}
	taskmanager.GlobalTaskManager.CompleteStep(taskID, "收集系统资源数据")
	taskmanager.GlobalTaskManager.UpdateTaskProgress(taskID, 50, "收集服务状态")

	// 设置数据源信息
	data.Datasource = prometheusURL

	taskmanager.GlobalTaskManager.CompleteStep(taskID, "收集服务状态")
	taskmanager.GlobalTaskManager.UpdateTaskProgress(taskID, 75, "分析告警信息")

	// 分析告警信息
	taskmanager.GlobalTaskManager.CompleteStep(taskID, "分析告警信息")
	taskmanager.GlobalTaskManager.UpdateTaskProgress(taskID, 90, "生成巡检报告")

	// 生成报告
	reportFilePath, err := report.GenerateReport(*data)
	if err != nil {
		taskmanager.GlobalTaskManager.FailStep(taskID, "生成巡检报告", err.Error())
		return nil, fmt.Errorf("generating report: %w", err)
	}
	data.ReportUrl = reportFilePath

	// 完成任务
	taskmanager.GlobalTaskManager.CompleteTask(taskID, reportFilePath)

	return data, nil
}

// makeReportHandler 创建报告处理器
func makeReportHandler(collector *metrics.Collector, config *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 记录访问日志
		log.Printf("[API] %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)
		log.Printf("[DEBUG] 完整URL: %s", r.URL.String())
		log.Printf("[DEBUG] 完整Query: %s", r.URL.Query())
		// 获取并记录机器人key参数
		wechatBotKey := r.URL.Query().Get("wechat_bot_key")
		if wechatBotKey != "" {
			log.Printf("[DEBUG] 获取到企业微信机器人key: %s", wechatBotKey)
		} else {
			log.Printf("[DEBUG] 未传入企业微信机器人key参数,使用默认值")
		}

		// 获取datasource参数 - 使用多种方法确保获取到正确的值
		datasource := r.URL.Query().Get("datasource")
		prometheusURL := ""
		prometheusUsername := ""
		prometheusPassword := ""

		// 额外的调试信息
		log.Printf("[DEBUG] 收到的完整查询参数RawQuery: %s", r.URL.RawQuery)
		log.Printf("[DEBUG] 收到的URL.Query()结果: %v", r.URL.Query())
		log.Printf("[DEBUG] 收到的datasource参数: '%s'", datasource)
		log.Printf("[DEBUG] 收到的wechat_bot_key参数: '%s'", r.URL.Query().Get("wechat_bot_key"))

		// 确保datasource在任何位置都能被识别
		if datasource == "" && r.URL.RawQuery != "" {
			// 手动解析查询字符串，防止URL.Query()出现问题
			queryParams := strings.Split(r.URL.RawQuery, "&")
			log.Printf("[DEBUG] 手动解析的查询参数:")
			for _, param := range queryParams {
				log.Printf("[DEBUG]   %s", param)
				if strings.HasPrefix(param, "datasource=") {
					// 提取datasource值
					if parts := strings.SplitN(param, "=", 2); len(parts) == 2 {
						datasource = parts[1]
						log.Printf("[DEBUG] 手动解析找到datasource: '%s'", datasource)
						break
					}
				}
			}
		}

		if datasource != "" {
			log.Printf("[DEBUG] datasource参数不为空，开始处理...")
			// 检查是否是URL格式（包含http://或https://）
			if strings.HasPrefix(datasource, "http://") || strings.HasPrefix(datasource, "https://") {
				prometheusURL = datasource
				log.Printf("[DEBUG] 检测到URL格式，使用自定义PrometheusURL: %s", prometheusURL)
			} else {
				log.Printf("[DEBUG] 检测到名称格式，查找配置的数据源...")
				// 查找配置的数据源
				for _, ds := range config.DataSources {
					log.Printf("[DEBUG] 检查数据源: %s -> %s", ds.Name, ds.URL)
					if ds.Name == datasource {
						prometheusURL = ds.URL
						prometheusUsername = ds.UserName
						prometheusPassword = ds.Password
						log.Printf("[DEBUG] 找到匹配的数据源: %s -> %s", ds.Name, ds.URL)
						break
					}
				}
				if prometheusURL == "" {
					log.Printf("[DEBUG] 未找到配置的数据源: %s", datasource)
					http.Error(w, fmt.Sprintf("Datasource '%s' not found", datasource), http.StatusBadRequest)
					return
				}
			}
		} else {
			// 使用默认的Prometheus URL
			prometheusURL = config.PrometheusURL
			log.Printf("[DEBUG] datasource参数为空，使用默认Prometheus URL: %s", prometheusURL)
		}
		log.Printf("[DEBUG] 最终使用的Prometheus URL: %s", prometheusURL)

		// 获取taskID参数（可选）
		taskID := r.URL.Query().Get("taskid")

		// 如果没有提供taskID，自动生成一个（确保所有逻辑都使用带进度更新的执行方式）
		if taskID == "" {
			log.Printf("[DEBUG] 未传入taskid，自动生成taskid")
			// 使用任务管理器创建任务来生成唯一的taskid
			defaultTask := taskmanager.GlobalTaskManager.CreateTask("手动巡检", prometheusURL)
			taskID = defaultTask.ID
			log.Printf("[DEBUG] 自动生成的taskid: %s", taskID)
		}

		// 如果指定了datasource参数，创建新的collector
		var dataCollector *metrics.Collector
		if datasource != "" {
			// 创建新的Prometheus客户端
			log.Printf("[DEBUG] 创建自定义Prometheus客户端，URL: %s", prometheusURL)
			client, err := prometheus.NewClient(prometheusURL, prometheusUsername, prometheusPassword)
			if err != nil {
				http.Error(w, fmt.Sprintf("Failed to create Prometheus client for datasource '%s': %v", datasource, err), http.StatusInternalServerError)
				return
			}
			dataCollector = metrics.NewCollectorWithURL(client.API, config, prometheusURL)
			log.Printf("[DEBUG] 自定义collector创建完成，数据源: %s", prometheusURL)
		} else {
			dataCollector = collector
			log.Printf("[DEBUG] 使用全局collector")
		}

		var data *report.ReportData
		var err error

		// 现在总是使用带进度更新的执行方式（自动生成的taskid或传入的taskid）
		log.Printf("[DEBUG] 开始执行巡检，taskid: %s, datasource: %s", taskID, prometheusURL)
		data, err = executeInspectionWithProgress(dataCollector, config, prometheusURL, taskID)
		if err != nil {
			http.Error(w, "Failed to collect metrics", http.StatusInternalServerError)
			log.Printf("Error collecting metrics: %v", err)
			return
		}

		reportFilePath := data.ReportUrl

		// 创建包含HTTP请求和报告数据的context，用于动态URL生成和分类汇总
		ctx := context.WithValue(r.Context(), "http_request", r)
		ctx = context.WithValue(ctx, "report_data", *data)

		// 手动触发时也发送通知
		sendNotificationsWithContext(ctx, config, reportFilePath, data)

		// 如果是自动生成的taskid，可以可选地清理任务记录（可选）
		if strings.HasPrefix(taskID, "manual_") {
			log.Printf("[DEBUG] 清理自动生成的任务记录: %s", taskID)
			// taskmanager.GlobalTaskManager.RemoveTask(taskID) // 可选：移除任务记录
		}

		// 去掉 reports/ 前缀，因为静态文件服务已经映射到 reports 目录
		reportFileName := strings.TrimPrefix(reportFilePath, "reports/")
		http.Redirect(w, r, "/api/promai/reports/"+reportFileName, http.StatusSeeOther)
	}
}

// sendNotifications 发送所有通知（兼容版本）
func sendNotifications(config *config.Config, reportFilePath string, reportData *report.ReportData) {
	// 创建包含报告数据的上下文
	ctx := context.WithValue(context.Background(), "report_data", *reportData)
	sendNotificationsWithContext(ctx, config, reportFilePath, reportData)
}

// sendJobNotifications sends notifications to the channels configured in a cron job
func sendJobNotifications(job database.CronJob, reportFilePath string, reportData *report.ReportData) {
	if job.NotifyChannels == "" {
		return
	}
	var channelIDs []uint
	if err := json.Unmarshal([]byte(job.NotifyChannels), &channelIDs); err != nil || len(channelIDs) == 0 {
		return
	}
	var channels []database.NotificationChannel
	database.DB.Where("id IN ? AND enabled = ?", channelIDs, true).Find(&channels)
	if len(channels) == 0 {
		return
	}
	alertSummary := notify.CalculateAlertSummary(*reportData)
	for _, ch := range channels {
		sendSingleNotification(ch, reportFilePath, reportData.Datasource, alertSummary, reportData)
	}
}

// sendInspectionNotifications 统一处理巡检完成后的通知：
//   - 若任务开启 AI 分析，只推送 AI 分析卡片，不再发送普通巡检报告；
//   - 若任务开启"仅异常时 AI 分析"且本次巡检无异常（无 critical/warning），跳过 AI 分析并回退为普通报告通知；
//   - 否则只发送普通巡检报告，且优先使用 job 级通道，避免与全局配置重复推送。
func sendInspectionNotifications(config *config.Config, job database.CronJob, reportFilePath string, reportData *report.ReportData) {
	if job.AiAnalysisEnabled {
		if job.AiOnlyAbnormal {
			summary := notify.CalculateAlertSummary(*reportData)
			if summary.TotalAlerts == 0 {
				log.Printf("[PiAgent] 任务 %d 开启了仅异常时 AI 分析，本次巡检无异常，跳过 AI 分析", job.ID)
				if job.NotifyChannels != "" {
					sendJobNotifications(job, reportFilePath, reportData)
				} else {
					sendNotifications(config, reportFilePath, reportData)
				}
				return
			}
		}
		runInspectionAIAnalysis(job, reportData, reportFilePath)
		return
	}
	// 普通巡检：任务配置了通道就只用任务通道，否则回退到全局配置
	if job.NotifyChannels != "" {
		sendJobNotifications(job, reportFilePath, reportData)
	} else {
		sendNotifications(config, reportFilePath, reportData)
	}
}

// buildInspectionReportURL 生成巡检报告的完整可访问 URL（含协议 + host）。
// 优先级：PROMAI_PUBLIC_URL 环境变量 > REPORT_URL 环境变量 > localhost:port 兜底。
// 用于 AI 巡检分析、飞书卡片等异步场景（这些场景拿不到 http.Request，不能靠 GetReportURL 动态取 host），
// 避免生成形如 http:///api/promai/reports/... 的残缺链接。
func buildInspectionReportURL(reportFilePath string) string {
	reportFileName := filepath.Base(reportFilePath)
	// 1) 显式公网地址（最优先，适用于反向代理/域名访问）
	if base := utils.GetGlobalPublicURL(); base != "" {
		return strings.TrimRight(base, "/") + "/api/promai/reports/" + url.PathEscape(reportFileName)
	}
	// 2) 兜底：REPORT_URL 环境变量 → localhost:port
	return utils.BuildReportURL("", reportFileName)
}

// runInspectionAIAnalysis 巡检完成后执行 AI 健康分析，并将分析结果推送到任务配置的飞书通道。
// 仅当 job.AiAnalysisEnabled 为 true 时执行；分析结果同时持久化到 AiAnalysisRecord。
func runInspectionAIAnalysis(job database.CronJob, reportData *report.ReportData, reportFilePath string) {
	if !job.AiAnalysisEnabled {
		return
	}
	if piagent.DefaultAgentHandler == nil || !piagent.DefaultAgentHandler.AIEnabled() {
		log.Printf("[PiAgent] AI 未启用或未配置模型，跳过巡检 AI 分析（job=%d）", job.ID)
		return
	}
	if reportData == nil {
		log.Printf("[PiAgent] 巡检数据为空，跳过 AI 分析（job=%d）", job.ID)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	reportURL := buildInspectionReportURL(reportFilePath)
	refID := fmt.Sprintf("inspect_%d_%d", job.ID, time.Now().Unix())
	alertSourceIDs := resolveJobAlertSourceIDs(job)
	res, err := piagent.DefaultAgentHandler.AnalyzeInspectionWithPrompt(ctx, reportData, reportURL, job.AiAnalysisPrompt, refID, alertSourceIDs)
	if err != nil {
		log.Printf("[PiAgent] 巡检 AI 分析失败: %v", err)
		return
	}

	// 推送分析结果到任务配置的飞书通道
	pushed := 0
	if job.NotifyChannels != "" {
		var channelIDs []uint
		if json.Unmarshal([]byte(job.NotifyChannels), &channelIDs) == nil && len(channelIDs) > 0 {
			var channels []database.NotificationChannel
			database.DB.Where("id IN ? AND enabled = ?", channelIDs, true).Find(&channels)
			for _, ch := range channels {
				if ch.ChannelType != "feishu" {
					continue
				}
				var fcfg notify.FeishuConfig
				if json.Unmarshal([]byte(ch.ConfigJSON), &fcfg) != nil || !fcfg.Enabled {
					continue
				}
				dsName := ""
				if reportData != nil {
					dsName = reportData.Datasource
				}
				if err := notify.SendFeishuInspectionAnalysisCard(ctx, fcfg, job.Name, dsName, reportURL, res.Text,
					database.GetAppSettingDefault("report_signature", "由 PromAI AI 巡检自动生成")); err != nil {
					log.Printf("[PiAgent] 推送 AI 巡检分析到飞书失败 (channel=%d): %v", ch.ID, err)
				} else {
					pushed++
					log.Printf("[PiAgent] 已推送 AI 巡检分析到飞书 (job=%d channel=%d)", job.ID, ch.ID)
				}
			}
		}
	}
	if pushed == 0 {
		log.Printf("[PiAgent] 巡检 AI 分析完成（job=%d），未推送到飞书（可能未配置飞书通道或推送失败），结果已落库 ref=%s", job.ID, refID)
	}
}

func sendSingleNotification(ch database.NotificationChannel, reportFilePath, datasource string, summary notify.AlertSummary, reportData *report.ReportData) {
	ctx := context.Background()
	if reportData != nil {
		ctx = context.WithValue(ctx, "report_data", *reportData)
	}
	switch ch.ChannelType {
	case "dingtalk":
		var cfg notify.DingtalkConfig
		if json.Unmarshal([]byte(ch.ConfigJSON), &cfg) == nil {
			notify.SendDingtalkWithContext(ctx, cfg, reportFilePath, "PromAI", datasource, summary)
		}
	case "email":
		var cfg notify.EmailConfig
		if json.Unmarshal([]byte(ch.ConfigJSON), &cfg) == nil {
			notify.SendEmailWithContext(ctx, cfg, reportFilePath, "PromAI", datasource, summary)
		}
	case "wechat_work":
		var cfg notify.WeChatWorkConfig
		if json.Unmarshal([]byte(ch.ConfigJSON), &cfg) == nil {
			notify.SendWeChatWorkWithContext(ctx, cfg, reportFilePath, "PromAI", datasource, summary)
		}
	case "wechat_app":
		var cfg notify.WeChatAppConfig
		if json.Unmarshal([]byte(ch.ConfigJSON), &cfg) == nil {
			notify.SendWeChatAppWithContext(ctx, cfg, reportFilePath, "PromAI", datasource, summary)
		}
	case "feishu":
		var cfg notify.FeishuConfig
		if json.Unmarshal([]byte(ch.ConfigJSON), &cfg) == nil {
			notify.SendFeishuWithContext(ctx, cfg, reportFilePath, "PromAI", datasource, summary)
		}
	}
}

// sendNotificationsWithContext 发送所有通知（支持动态URL）
func sendNotificationsWithContext(ctx context.Context, config *config.Config, reportFilePath string, reportData *report.ReportData) {
	// 计算告警汇总
	alertSummary := notify.CalculateAlertSummary(*reportData)
	projectName := config.ProjectName
	if reportData != nil && strings.TrimSpace(reportData.Project) != "" {
		projectName = strings.TrimSpace(reportData.Project)
	}

	log.Printf("告警汇总: 总指标=%d, 异常=%d, 严重=%d, 警告=%d, 正常=%d",
		alertSummary.TotalMetrics, alertSummary.TotalAlerts, alertSummary.CriticalAlerts,
		alertSummary.WarningAlerts, alertSummary.NormalMetrics)

	if config.Notifications.Dingtalk.Enabled {
		log.Printf("发送钉钉消息")
		if err := notify.SendDingtalkWithContext(ctx, config.Notifications.Dingtalk, reportFilePath, projectName, reportData.Datasource, alertSummary); err != nil {
			log.Printf("发送钉钉消息失败: %v", err)
		}
	}

	if config.Notifications.Email.Enabled {
		log.Printf("发送邮件")
		if err := notify.SendEmailWithContext(ctx, config.Notifications.Email, reportFilePath, projectName, reportData.Datasource, alertSummary); err != nil {
			log.Printf("发送邮件失败: %v", err)
		}
	}

	if config.Notifications.WeChatWork.Enabled {
		log.Printf("发送企业微信消息")
		if err := notify.SendWeChatWorkWithContext(ctx, config.Notifications.WeChatWork, reportFilePath, projectName, reportData.Datasource, alertSummary); err != nil {
			log.Printf("发送企业微信消息失败: %v", err)
		}
	}

	if config.Notifications.Feishu.Enabled {
		log.Printf("发送飞书消息")
		if err := notify.SendFeishuWithContext(ctx, config.Notifications.Feishu, reportFilePath, projectName, reportData.Datasource, alertSummary); err != nil {
			log.Printf("发送飞书消息失败: %v", err)
		}
	}

	// 企业微信应用通知 - 支持动态touser参数
	if config.Notifications.WeChatApp.Enabled {
		log.Printf("发送企业微信应用消息")

		// 创建配置副本，以便动态修改touser
		appConfig := config.Notifications.WeChatApp

		// 检查是否有动态传入的touser参数
		if r, ok := ctx.Value("http_request").(*http.Request); ok {
			dynamicToUser := r.URL.Query().Get("touser")
			if dynamicToUser != "" {
				log.Printf("[NOTIFICATION] 检测到动态touser参数: %s，将覆盖配置文件设置", dynamicToUser)
				appConfig.ToUser = dynamicToUser
			}
		}

		if err := notify.SendWeChatAppWithContext(ctx, appConfig, reportFilePath, projectName, reportData.Datasource, alertSummary); err != nil {
			log.Printf("发送企业微信应用消息失败: %v", err)
		}
	}

	// 检查是否有动态传入的企业微信机器人key
	if r, ok := ctx.Value("http_request").(*http.Request); ok {
		wechatBotKey := r.URL.Query().Get("wechat_bot_key")
		if wechatBotKey != "" {
			log.Printf("[NOTIFICATION] 检测到动态企业微信机器人key: %s", wechatBotKey)
			log.Printf("[NOTIFICATION] 开始发送企业微信通知...")

			// 从配置文件获取代理地址
			proxyURL := ""
			if config.Notifications.WeChatWork.ProxyURL != "" {
				proxyURL = config.Notifications.WeChatWork.ProxyURL
			}
			log.Printf("[NOTIFICATION] 使用代理地址: %s", proxyURL)

			if err := notify.SendWeChatWorkWithWebhook(ctx, wechatBotKey, proxyURL, reportFilePath, projectName, reportData.Datasource, alertSummary); err != nil {
				log.Printf("[NOTIFICATION] 发送企业微信消息失败: %v", err)
			} else {
				log.Printf("[NOTIFICATION] 企业微信通知发送成功")
			}
		} else {
			log.Printf("[NOTIFICATION] 未传入企业微信机器人key，跳过企业微信通知")
		}
	}
}

// makeStatusHandler 创建状态页面处理器
func makeStatusHandler(client metrics.PrometheusAPI, config *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 记录访问日志
		log.Printf("[API] %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)

		// 获取datasource参数
		datasource := r.URL.Query().Get("datasource")
		prometheusURL := ""
		prometheusUsername := ""
		prometheusPassword := ""
		var prometheusClient metrics.PrometheusAPI

		if datasource != "" {
			// 检查是否是URL格式（包含http://或https://）
			if strings.HasPrefix(datasource, "http://") || strings.HasPrefix(datasource, "https://") {
				prometheusURL = datasource
			} else {
				// 查找配置的数据源
				for _, ds := range config.DataSources {
					if ds.Name == datasource {
						prometheusURL = ds.URL
						prometheusUsername = ds.UserName
						prometheusPassword = ds.Password
						break
					}
				}
				if prometheusURL == "" {
					http.Error(w, fmt.Sprintf("Datasource '%s' not found", datasource), http.StatusBadRequest)
					return
				}
			}

			// 创建新的Prometheus客户端
			newClient, err := prometheus.NewClient(prometheusURL, prometheusUsername, prometheusPassword)
			if err != nil {
				http.Error(w, fmt.Sprintf("Failed to create Prometheus client for datasource '%s': %v", datasource, err), http.StatusInternalServerError)
				return
			}
			prometheusClient = newClient.API
		} else {
			prometheusClient = client
			prometheusURL = config.PrometheusURL
		}

		log.Printf("状态接口使用Prometheus URL: %s", prometheusURL)
		data, err := status.CollectMetricStatus(prometheusClient, config, prometheusURL)
		if err != nil {
			http.Error(w, "Failed to collect status data", http.StatusInternalServerError)
			log.Printf("Error collecting status data: %v", err)
			return
		}

		// 创建模板函数映射
		funcMap := template.FuncMap{
			"now": time.Now,
			"date": func(format string, t time.Time) string {
				return t.Format(format)
			},
		}

		tmpl := template.New("status.html").Funcs(funcMap)
		tmpl, err = tmpl.ParseFiles("templates/status.html")
		if err != nil {
			http.Error(w, "Failed to parse template", http.StatusInternalServerError)
			log.Printf("Error parsing template: %v", err)
			return
		}

		if err := tmpl.Execute(w, data); err != nil {
			http.Error(w, "Failed to render template", http.StatusInternalServerError)
			log.Printf("Error rendering template: %v", err)
			return
		}
	}
}

// indexHandler 首页处理器
func indexHandler(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/promai/", http.StatusFound)
}

// progressHandler 进度页面处理器
func progressHandler(w http.ResponseWriter, r *http.Request) {
	tmpl, err := template.ParseFiles("templates/progress.html")
	if err != nil {
		http.Error(w, "Failed to parse template", http.StatusInternalServerError)
		log.Printf("Error parsing progress template: %v", err)
		return
	}

	if err := tmpl.Execute(w, nil); err != nil {
		http.Error(w, "Failed to render template", http.StatusInternalServerError)
		log.Printf("Error rendering progress template: %v", err)
		return
	}
}

// reportsHandler 历史报告页面处理器
func reportsHandler(w http.ResponseWriter, r *http.Request) {
	tmpl, err := template.ParseFiles("templates/reports.html")
	if err != nil {
		http.Error(w, "Failed to parse template", http.StatusInternalServerError)
		log.Printf("Error parsing reports template: %v", err)
		return
	}

	if err := tmpl.Execute(w, nil); err != nil {
		http.Error(w, "Failed to render template", http.StatusInternalServerError)
		log.Printf("Error rendering reports template: %v", err)
		return
	}
}

// reportsListHandler 报告列表API处理器
func reportsListHandler(w http.ResponseWriter, r *http.Request) {
	// 记录访问日志
	log.Printf("[API] %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)

	// 读取reports目录下的所有HTML文件
	files, err := os.ReadDir("reports")
	if err != nil {
		log.Printf("Error reading reports directory: %v", err)
		http.Error(w, "Failed to read reports directory", http.StatusInternalServerError)
		return
	}

	log.Printf("Found %d files in reports directory", len(files))

	type ReportInfo struct {
		ID         string `json:"id"`
		Title      string `json:"title"`
		Time       string `json:"time"`
		Size       string `json:"size"`
		Duration   string `json:"duration"`
		Datasource string `json:"datasource"`
		Stats      struct {
			Total    int `json:"total"`
			Alerts   int `json:"alerts"`
			Critical int `json:"critical"`
			Warning  int `json:"warning"`
		} `json:"stats"`
		Status string `json:"status"`
		URL    string `json:"url"`
	}

	var reports []ReportInfo
	htmlFileCount := 0

	for _, file := range files {
		if !file.IsDir() && strings.HasSuffix(file.Name(), ".html") {
			htmlFileCount++
			info, err := file.Info()
			if err != nil {
				continue
			}

			// 解析文件名获取时间信息
			// 例如: inspection_report_20250926_103846.html
			name := file.Name()
			id := strings.TrimSuffix(name, ".html")

			// 从文件名中提取时间
			parts := strings.Split(name, "_")
			if len(parts) >= 4 {
				dateStr := parts[2]
				timeStr := strings.TrimSuffix(parts[3], ".html")
				if len(dateStr) == 8 && len(timeStr) == 6 {
					formattedTime := fmt.Sprintf("%s-%s-%s %s:%s:%s",
						dateStr[:4], dateStr[4:6], dateStr[6:8],
						timeStr[:2], timeStr[2:4], timeStr[4:6])

					// 尝试从报告文件中提取数据源信息
					datasource := "默认数据源"

					// 读取报告文件的前几行来查找数据源信息
					if content, err := os.ReadFile("reports/" + name); err == nil {
						// 在HTML内容中搜索数据源信息 - 查找URL格式
						contentStr := string(content)

						// 方法1: 使用正则表达式提取数据源
						re := regexp.MustCompile(`<strong>数据源:</strong>\s*(https?://[^\s<]+)`)
						if matches := re.FindStringSubmatch(contentStr); len(matches) > 1 {
							urlStr := matches[1]
							// 从URL中提取有意义的名称
							if strings.Contains(urlStr, "prometheus") && strings.HasPrefix(urlStr, "http") {
								// 解析URL
								if u, err := url.Parse(urlStr); err == nil {
									// 提取主机名（不带端口）
									host := u.Hostname()
									// 对于prometheus URL，提取prometheus后面的完整域名
									if strings.Contains(host, "prometheus.") {
										parts := strings.Split(host, "prometheus.")
										if len(parts) > 1 {
											datasource = parts[1]
										}
									} else {
										// 对于非prometheus URL，使用完整域名
										datasource = host
									}
								} else {
									// 如果解析失败，回退到使用完整URL
									datasource = urlStr
								}
							} else {
								// 从URL中提取主机名
								if u, err := url.Parse(urlStr); err == nil {
									hostParts := strings.Split(u.Hostname(), ".")
									if len(hostParts) > 0 {
										datasource = hostParts[0]
									}
								}
							}
						}
					}

					// 从任务管理器获取任务信息以计算耗时
					task, exists := taskmanager.GlobalTaskManager.GetTask(id)
					var startTime, endTime time.Time

					if exists && task != nil {
						startTime = task.StartTime
						endTime = task.EndTime
					} else {
						// 如果任务不存在，使用文件修改时间作为结束时间
						endTime = info.ModTime()
						// 尝试从文件名中提取开始时间（如果文件名包含时间戳）
						if fileTime, err := time.Parse("20060102_150405", strings.Split(name, "_")[0]); err == nil {
							startTime = fileTime
						}
					}

					report := ReportInfo{
						ID:    id,
						Title: fmt.Sprintf("系统巡检报告 - %s", datasource),
						Time:  formattedTime,
						Size:  formatFileSize(info.Size()),
						URL:   "/api/promai/reports/" + name,
					}

					// 计算实际耗时
					if !startTime.IsZero() && !endTime.IsZero() {
						duration := endTime.Sub(startTime)
						if duration < time.Minute {
							report.Duration = fmt.Sprintf("%d秒", int(duration.Seconds()))
						} else if duration < time.Hour {
							report.Duration = fmt.Sprintf("%.1f分钟", duration.Minutes())
						} else {
							report.Duration = fmt.Sprintf("%.1f小时", duration.Hours())
						}
					} else {
						report.Duration = "2分钟"
					}
					report.Stats.Total = 150
					report.Stats.Alerts = 0
					report.Stats.Critical = 0
					report.Stats.Warning = 0
					report.Status = "success"
					report.Datasource = datasource
					reports = append(reports, report)
				}
			}
		}
	}

	log.Printf("Processed %d HTML files, created %d report entries", htmlFileCount, len(reports))

	// 按时间倒序排序
	sort.Slice(reports, func(i, j int) bool {
		return reports[i].Time > reports[j].Time
	})

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(reports); err != nil {
		log.Printf("Error encoding reports: %v", err)
	}
}

// formatFileSize 格式化文件大小
func formatFileSize(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

// ActivityItem 表示一个活动项
type ActivityItem struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"` // success, warning, error, info
	Title      string    `json:"title"`
	Message    string    `json:"message"`
	Time       time.Time `json:"time"`
	Icon       string    `json:"icon"`
	Source     string    `json:"source"` // task, report, alert
	Datasource string    `json:"datasource"`
}

// recentActivitiesHandler 处理最近活动API
func recentActivitiesHandler(w http.ResponseWriter, r *http.Request) {
	log.Printf("[API] %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)

	w.Header().Set("Content-Type", "application/json")

	var activities []ActivityItem

	// 获取最近的报告
	if files, err := os.ReadDir("reports"); err == nil {
		for _, file := range files {
			if !file.IsDir() && strings.HasSuffix(file.Name(), ".html") {

				// 只取最近5个报告
				if len(activities) >= 5 {
					break
				}

				// 解析文件名获取时间
				name := file.Name()
				if strings.HasPrefix(name, "inspection_report_") {
					parts := strings.Split(name, "_")
					if len(parts) >= 4 {
						timeStr := strings.TrimSuffix(parts[3], ".html")
						if reportTime, err := time.Parse("20060102_150405", timeStr); err == nil {
							// 提取数据源
							datasource := "未知"
							if content, err := os.ReadFile("reports/" + name); err == nil {
								re := regexp.MustCompile(`<strong>数据源:</strong>\s*(https?://[^\s<]+)`)
								if matches := re.FindStringSubmatch(string(content)); len(matches) > 1 {
									urlStr := matches[1]
									if strings.Contains(urlStr, "prometheus") && strings.HasPrefix(urlStr, "http") {
										if u, err := url.Parse(urlStr); err == nil {
											host := u.Hostname()
											if strings.Contains(host, "prometheus.") {
												parts := strings.Split(host, "prometheus.")
												if len(parts) > 1 {
													datasource = parts[1]
												}
											} else {
												datasource = host
											}
										}
									}
								}
							}

							activities = append(activities, ActivityItem{
								ID:         "report_" + reportTime.Format("20060102_150405"),
								Type:       "success",
								Title:      "巡检报告生成",
								Message:    fmt.Sprintf("成功生成 %s 的巡检报告", datasource),
								Time:       reportTime,
								Icon:       "✓",
								Source:     "report",
								Datasource: datasource,
							})
						}
					}
				}
			}
		}
	}

	// 获取最近的任务
	tasks := taskmanager.GlobalTaskManager.GetAllTasks()
	for _, task := range tasks {
		// 只取最近的任务
		if len(activities) >= 10 {
			break
		}

		// 根据任务状态生成活动
		switch task.Status {
		case taskmanager.StatusCompleted:
			activities = append(activities, ActivityItem{
				ID:         "task_" + task.ID,
				Type:       "success",
				Title:      "巡检任务完成",
				Message:    fmt.Sprintf("%s 巡检任务已完成", task.Datasource),
				Time:       task.EndTime,
				Icon:       "✓",
				Source:     "task",
				Datasource: task.Datasource,
			})
		case taskmanager.StatusFailed:
			activities = append(activities, ActivityItem{
				ID:         "task_" + task.ID,
				Type:       "error",
				Title:      "巡检任务失败",
				Message:    fmt.Sprintf("%s 巡检任务执行失败", task.Datasource),
				Time:       task.EndTime,
				Icon:       "✗",
				Source:     "task",
				Datasource: task.Datasource,
			})
		case taskmanager.StatusRunning:
			activities = append(activities, ActivityItem{
				ID:         "task_" + task.ID,
				Type:       "info",
				Title:      "巡检任务执行中",
				Message:    fmt.Sprintf("%s 正在执行巡检", task.Datasource),
				Time:       task.StartTime,
				Icon:       "⏳",
				Source:     "task",
				Datasource: task.Datasource,
			})
		}
	}

	// 按时间倒序排序
	sort.Slice(activities, func(i, j int) bool {
		return activities[i].Time.After(activities[j].Time)
	})

	// 只返回最近10条
	if len(activities) > 10 {
		activities = activities[:10]
	}

	if err := json.NewEncoder(w).Encode(activities); err != nil {
		log.Printf("Error encoding activities: %v", err)
	}
}

// adminHandler 管理后台页面处理器
func adminHandler(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "templates/admin.html")
}

// doInspection 执行巡检并保存报告记录（并发执行所有数据源）
func doInspection(cfg *config.Config, collector *metrics.Collector, job database.CronJob) {
	dsIDs := resolveJobDatasourceIDs(job)
	if len(dsIDs) == 0 {
		doSingleInspection(cfg, collector, job, nil, "cron")
		return
	}

	var mu sync.Mutex
	var anySuccess bool
	var wg sync.WaitGroup

	// 大集群分批巡检：BatchSize>0 时按批并发，避免一次性全量并发打爆数据源/Prometheus
	batchSize := job.BatchSize
	if batchSize <= 0 {
		batchSize = len(dsIDs)
	}
	for start := 0; start < len(dsIDs); start += batchSize {
		end := start + batchSize
		if end > len(dsIDs) {
			end = len(dsIDs)
		}
		batch := dsIDs[start:end]
		log.Printf("[Cron] 任务 %s 巡检批次 %d/%d（%d 个数据源）", job.Name, start/batchSize+1, (len(dsIDs)+batchSize-1)/batchSize, len(batch))
		for _, dsID := range batch {
			wg.Add(1)
			id := dsID
			go func() {
				defer wg.Done()
				if doSingleInspection(cfg, collector, job, &id, "cron") {
					mu.Lock()
					anySuccess = true
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	status := "success"
	if !anySuccess {
		status = "failed"
	}
	database.DB.Model(&job).Updates(map[string]interface{}{"last_run_at": time.Now(), "last_status": status})
}

// doSingleInspection 对单个数据源执行巡检，创建 InspectRecord 并保存报告
// triggerType: "cron"（定时任务自动）/ "manual_ai"（手动点 cron 任务的 AI 分析按钮）
func doSingleInspection(cfg *config.Config, collector *metrics.Collector, job database.CronJob, dsIDPtr *uint, triggerType string) bool {
	taskID := fmt.Sprintf("cron_%d_%d_%d", job.ID, time.Now().Unix(), atomic.AddInt64(&cronTaskCounter, 1))

	// 解析当前任务关联的模版名（用于记录展示）
	var tmplIDs []uint
	if job.TemplateIDs != "" {
		_ = json.Unmarshal([]byte(job.TemplateIDs), &tmplIDs)
	}
	tmplIDsJSON := job.TemplateIDs
	tmplNames := database.ResolveTemplateNames(database.DB, tmplIDs)
	jobIDCopy := job.ID // for closure on the safe value

	if dsIDPtr != nil {
		dsID := *dsIDPtr
		var ds database.DataSource
		if database.DB.First(&ds, dsID).Error != nil {
			log.Printf("[Cron] 数据源 %d 不存在", dsID)
			database.DB.Create(&database.InspectRecord{
				TaskID: taskID, Status: "failed",
				DatasourceID: &dsID, DatasourceName: fmt.Sprintf("数据源 %d", dsID),
				Message: "数据源不存在", Error: "数据源不存在",
				StartedAt: time.Now(), CompletedAt: &[]time.Time{time.Now()}[0],
				TriggerType: triggerType,
				CronJobID:   &jobIDCopy,
				TemplateIDs: tmplIDsJSON, TemplateNames: tmplNames,
			})
			return false
		}

		client, err := prometheus.NewClient(ds.URL, ds.Username, ds.Password)
		if err != nil {
			log.Printf("[Cron] 创建数据源 %s 客户端失败: %v", ds.Name, err)
			database.DB.Create(&database.InspectRecord{
				TaskID: taskID, Status: "failed", DatasourceID: &dsID,
				DatasourceName: ds.Name, Message: "创建客户端失败", Error: err.Error(),
				StartedAt: time.Now(), CompletedAt: &[]time.Time{time.Now()}[0],
				TriggerType: triggerType, CronJobID: &jobIDCopy,
				TemplateIDs: tmplIDsJSON, TemplateNames: tmplNames,
			})
			return false
		}

		// 先检查连通性，不可用则立即终止
		checkTime := time.Now()
		hcCtx, hcCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := client.HealthCheck(hcCtx); err != nil {
			hcCancel()
			database.DB.Model(&database.DataSource{}).Where("id = ?", ds.ID).Updates(map[string]interface{}{
				"connection_status":     "unknown",
				"connection_checked_at": &checkTime,
			})
			invalidateDSCache()
			log.Printf("[Cron] 数据源 %s 不可用: %v，跳过巡检", ds.Name, err)
			database.DB.Create(&database.InspectRecord{
				TaskID: taskID, Status: "failed", DatasourceID: &dsID,
				DatasourceName: ds.Name, Message: "数据源不可用", Error: err.Error(),
				StartedAt: time.Now(), CompletedAt: &[]time.Time{time.Now()}[0],
				TriggerType: triggerType, CronJobID: &jobIDCopy,
				TemplateIDs: tmplIDsJSON, TemplateNames: tmplNames,
			})
			return false
		}
		hcCancel()
		database.DB.Model(&database.DataSource{}).Where("id = ?", ds.ID).Updates(map[string]interface{}{
			"connection_status":     "online",
			"connection_checked_at": &checkTime,
		})
		invalidateDSCache()

		database.NormalizeDataSourceTemplateFields(&ds)
		activeCfg := buildRuntimeMetricConfig(cfg, &ds, loadJobMetricConfigs(job))

		database.DB.Create(&database.InspectRecord{
			TaskID: taskID, Status: "running", DatasourceID: &dsID,
			DatasourceName: ds.Name, Message: "正在执行巡检...",
			StartedAt: time.Now(),
			TriggerType: triggerType, CronJobID: &jobIDCopy,
			TemplateIDs: tmplIDsJSON, TemplateNames: tmplNames,
		})

		dsCollector := metrics.NewCollectorWithURL(client.API, activeCfg, ds.URL)
		data, err := dsCollector.CollectMetrics()
		if err != nil {
			log.Printf("[Cron] 数据源 %s 收集指标失败: %v", ds.Name, err)
			database.DB.Model(&database.InspectRecord{}).Where("task_id = ?", taskID).Updates(map[string]interface{}{
				"status": "failed", "error": err.Error(), "completed_at": time.Now(),
			})
			return false
		}
		data.Datasource = ds.URL
		setLatestReport(data.Datasource, reportDataToHealth(data))
		populateReportAlertSummary(data, resolveJobAlertSourceIDs(job))

		reportFilePath, err := report.GenerateReport(*data)
		if err != nil {
			log.Printf("[Cron] 数据源 %s 生成报告失败: %v", ds.Name, err)
			database.DB.Model(&database.InspectRecord{}).Where("task_id = ?", taskID).Updates(map[string]interface{}{
				"status": "failed", "error": err.Error(), "completed_at": time.Now(),
			})
			return false
		}
		saveReportRecord(data, reportFilePath, &ReportRecordContext{
			TriggerType:   triggerType,
			CronJobID:     &jobIDCopy,
			InspectTaskID: taskID,
			TemplateIDs:   tmplIDsJSON,
			TemplateNames: tmplNames,
		})
		sendInspectionNotifications(cfg, job, reportFilePath, data)
		reportURL := "/api/promai/reports/" + filepath.Base(reportFilePath)
		database.DB.Model(&database.InspectRecord{}).Where("task_id = ?", taskID).Updates(map[string]interface{}{
			"status": "completed", "message": "巡检完成", "report_url": reportURL, "completed_at": time.Now(),
		})
		log.Printf("[Cron] 数据源 %s 巡检完成: %s", ds.Name, reportFilePath)
		return true
	}

	// No datasource specified — use default collector
	// 先检查默认数据源连通性
	hcCtx, hcCancel := context.WithTimeout(context.Background(), 10*time.Second)
	client, err := prometheus.NewClient(cfg.PrometheusURL, cfg.PrometheusUsername, cfg.PrometheusPassword)
	if err != nil {
		hcCancel()
		log.Printf("[Cron] 创建默认数据源客户端失败: %v", err)
		database.DB.Create(&database.InspectRecord{
			TaskID: taskID, Status: "failed",
			DatasourceName: cfg.PrometheusURL, Message: "创建客户端失败", Error: err.Error(),
			StartedAt: time.Now(), CompletedAt: &[]time.Time{time.Now()}[0],
			TriggerType: triggerType, CronJobID: &jobIDCopy,
			TemplateIDs: tmplIDsJSON, TemplateNames: tmplNames,
		})
		return false
	}
	if err := client.HealthCheck(hcCtx); err != nil {
		hcCancel()
		log.Printf("[Cron] 默认数据源 %s 不可用: %v，跳过巡检", cfg.PrometheusURL, err)
		database.DB.Create(&database.InspectRecord{
			TaskID: taskID, Status: "failed",
			DatasourceName: cfg.PrometheusURL, Message: "数据源不可用", Error: err.Error(),
			StartedAt: time.Now(), CompletedAt: &[]time.Time{time.Now()}[0],
			TriggerType: triggerType, CronJobID: &jobIDCopy,
			TemplateIDs: tmplIDsJSON, TemplateNames: tmplNames,
		})
		return false
	}
	hcCancel()

	database.DB.Create(&database.InspectRecord{
		TaskID: taskID, Status: "running",
		DatasourceName: cfg.PrometheusURL, Message: "正在执行巡检...",
		StartedAt: time.Now(),
		TriggerType: triggerType, CronJobID: &jobIDCopy,
		TemplateIDs: tmplIDsJSON, TemplateNames: tmplNames,
	})
	// 应用定时任务指定的指标范围（未指定则为全部）
	var data *report.ReportData
	if scoped := loadJobMetricConfigs(job); scoped != nil {
		scopedCfg := buildRuntimeMetricConfig(cfg, nil, scoped)
		scopedCollector := metrics.NewCollectorWithURL(client.API, scopedCfg, cfg.PrometheusURL)
		data, err = scopedCollector.CollectMetrics()
	} else {
		data, err = collector.CollectMetrics()
	}
	if err != nil {
		log.Printf("[Cron] 收集指标失败: %v", err)
		database.DB.Model(&database.InspectRecord{}).Where("task_id = ?", taskID).Updates(map[string]interface{}{
			"status": "failed", "error": err.Error(), "completed_at": time.Now(),
		})
		database.DB.Model(&job).Updates(map[string]interface{}{"last_run_at": time.Now(), "last_status": "failed"})
		return false
	}
	data.Datasource = cfg.PrometheusURL
	setLatestReport(data.Datasource, reportDataToHealth(data))
	populateReportAlertSummary(data, resolveJobAlertSourceIDs(job))
	reportFilePath, err := report.GenerateReport(*data)
	if err != nil {
		log.Printf("[Cron] 生成报告失败: %v", err)
		database.DB.Model(&database.InspectRecord{}).Where("task_id = ?", taskID).Updates(map[string]interface{}{
			"status": "failed", "error": err.Error(), "completed_at": time.Now(),
		})
		return false
	}
	saveReportRecord(data, reportFilePath, &ReportRecordContext{
		TriggerType:   triggerType,
		CronJobID:     &jobIDCopy,
		InspectTaskID: taskID,
		TemplateIDs:   tmplIDsJSON,
		TemplateNames: tmplNames,
	})
	sendInspectionNotifications(cfg, job, reportFilePath, data)
	reportURL := "/api/promai/reports/" + filepath.Base(reportFilePath)
	database.DB.Model(&database.InspectRecord{}).Where("task_id = ?", taskID).Updates(map[string]interface{}{
		"status": "completed", "message": "巡检完成", "report_url": reportURL, "completed_at": time.Now(),
	})
	database.DB.Model(&job).Updates(map[string]interface{}{"last_run_at": time.Now(), "last_status": "success"})
	log.Printf("[Cron] 定时任务 %s 完成: %s", job.Name, reportFilePath)
	return true
}

func resolveJobDatasourceIDs(job database.CronJob) []uint {
	if job.AllDatasources {
		var dsList []database.DataSource
		database.DB.Where("enabled = ?", true).Find(&dsList)
		ids := make([]uint, len(dsList))
		for i, ds := range dsList {
			ids[i] = ds.ID
		}
		return ids
	}
	if job.DatasourceIDs != "" {
		var ids []uint
		if err := json.Unmarshal([]byte(job.DatasourceIDs), &ids); err == nil && len(ids) > 0 {
			return ids
		}
	}
	if job.DatasourceID != nil {
		return []uint{*job.DatasourceID}
	}
	return nil
}

// resolveJobAlertSourceIDs 解析 AI 巡检分析时要按告警源隔离的外部告警源 ID 集合（去重）。
// 优先级：任务自身 alert_source_ids > 任务绑定的巡检模版 alert_source_ids 合并 > 全部。
// 返回 nil 表示任务及模版都未配置告警源过滤（沿用全部告警）。
func resolveJobAlertSourceIDs(job database.CronJob) []uint {
	// 1) 任务级覆盖：job.AlertSourceIDs 非空直接生效
	if strings.TrimSpace(job.AlertSourceIDs) != "" {
		var ids []uint
		if json.Unmarshal([]byte(job.AlertSourceIDs), &ids) == nil && len(ids) > 0 {
			return dedupeUints(ids)
		}
	}
	// 2) 模版级兜底：合并任务绑定模版的告警源
	if job.TemplateIDs == "" {
		return nil
	}
	var templateIDs []uint
	if err := json.Unmarshal([]byte(job.TemplateIDs), &templateIDs); err != nil || len(templateIDs) == 0 {
		return nil
	}
	return resolveTemplateAlertSourceIDs(templateIDs)
}

// resolveTemplateAlertSourceIDs 给定一组模版 ID，返回它们 AlertSourceIDs 的合并去重。
// 返回 nil 表示没有任何模版配置了告警源（沿用全部告警）。
// 用于手动巡检路径下，从用户选择的模版反查告警源隔离。
func resolveTemplateAlertSourceIDs(templateIDs []uint) []uint {
	if len(templateIDs) == 0 {
		return nil
	}
	var templates []database.InspectionTemplate
	if err := database.DB.Select("id, alert_source_ids").Where("id IN ?", templateIDs).Find(&templates).Error; err != nil {
		return nil
	}
	seen := map[uint]struct{}{}
	var out []uint
	for _, t := range templates {
		if strings.TrimSpace(t.AlertSourceIDs) == "" {
			continue
		}
		var ids []uint
		if json.Unmarshal([]byte(t.AlertSourceIDs), &ids) != nil {
			continue
		}
		for _, id := range ids {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				out = append(out, id)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// populateReportAlertSummary 调用 piagent.CollectInspectionAlertData，把结果放到 ReportData.AlertSummary。
// 报告生成时（report.GenerateReport）会把它序列化为 ChartData["alertData"]，由前端 HTML 渲染。
// alertSourceIDs 为空表示不过滤告警。
func populateReportAlertSummary(data *report.ReportData, alertSourceIDs []uint) {
	if data == nil {
		return
	}
	summary := piagent.CollectInspectionAlertData(15, alertSourceIDs)
	data.AlertSummary = summary.ToMap()
}

// dedupeUints 去重并保持顺序。
func dedupeUints(ids []uint) []uint {
	seen := map[uint]struct{}{}
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

// loadJobMetricConfigs 解析定时任务指定的巡检指标范围，返回 nil 表示巡检全部有效指标。
// 优先级：MetricConfigIDs（具体指标）> MetricTypeIDs（指标分组）> 全部。
func loadJobMetricConfigs(job database.CronJob) []database.MetricConfig {
	// 解析巡检范围：模版(TemplateIDs) > 具体指标(MetricConfigIDs) > 指标分组(MetricTypeIDs)
	var templateIDs, metricConfigIDs, metricTypeIDs []uint
	if job.TemplateIDs != "" {
		_ = json.Unmarshal([]byte(job.TemplateIDs), &templateIDs)
	}
	if job.MetricConfigIDs != "" {
		_ = json.Unmarshal([]byte(job.MetricConfigIDs), &metricConfigIDs)
	}
	if job.MetricTypeIDs != "" {
		_ = json.Unmarshal([]byte(job.MetricTypeIDs), &metricTypeIDs)
	}
	// 统一走 resolveScopedMetricConfigs（与手动巡检、AI 对话语义对齐）；返回 nil 表示巡检全部有效指标
	return resolveScopedMetricConfigs(templateIDs, metricConfigIDs, metricTypeIDs)
}

// saveReportRecord 保存报告记录到数据库
func saveReportRecord(data *report.ReportData, reportPath string, ctx ...*ReportRecordContext) {
	alertCount := 0
	criticalCount := 0
	warningCount := 0
	totalMetrics := 0
	hasCritical := false
	hasWarning := false

	for _, group := range data.MetricGroups {
		for _, metrics := range group.MetricsByName {
			for _, m := range metrics {
				totalMetrics++
				switch m.Status {
				case "critical":
					criticalCount++
					alertCount++
					hasCritical = true
				case "warning":
					warningCount++
					alertCount++
					hasWarning = true
				}
			}
		}
	}

	status := "success"
	if hasCritical {
		status = "danger"
	} else if hasWarning {
		status = "warning"
	}

	info, _ := os.Stat(reportPath)
	var dsID *uint
	var dsRecord database.DataSource
	if database.DB.Where("url = ?", data.Datasource).First(&dsRecord).Error == nil {
		dsID = &dsRecord.ID
	}

	rec := &database.ReportRecord{
		Title: func() string {
			title := strings.TrimSpace(data.Project)
			if title == "" {
				title = "巡检报告"
			}
			return fmt.Sprintf("%s - %s", title, time.Now().Format("2006-01-02 15:04"))
		}(),
		DatasourceID:   dsID,
		DatasourceName: data.Datasource,
		FilePath:       reportPath,
		FileSize: func() int64 {
		if info != nil {
			return info.Size()
		}
		return 0
	}(),
		TotalMetrics:  totalMetrics,
		AlertCount:    alertCount,
		CriticalCount: criticalCount,
		WarningCount:  warningCount,
		Status:        status,
		MetricsJSON:   buildHealthSnapshot(data),
	}
	// 应用溯源上下文（如有）
	if len(ctx) > 0 && ctx[0] != nil {
		c := ctx[0]
		rec.TriggerType = c.TriggerType
		rec.CronJobID = c.CronJobID
		rec.InspectTaskID = c.InspectTaskID
		rec.TemplateIDs = c.TemplateIDs
		rec.TemplateNames = c.TemplateNames
	}
	database.DB.Create(rec)
}

// ReportRecordContext 保存 ReportRecord 时附带的溯源信息（手动/定时触发、关联任务、模版等）。
// 调用方可选传入；为 nil 时只写基础字段（保持向后兼容）。
type ReportRecordContext struct {
	TriggerType   string
	CronJobID     *uint
	InspectTaskID string
	TemplateIDs   string // JSON 数组
	TemplateNames string // 冗余展示串，如 "[华为云基础][Redis集群]"
}

// tasksHandler 处理任务列表API
func tasksHandler(w http.ResponseWriter, r *http.Request) {
	log.Printf("[API] %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)

	w.Header().Set("Content-Type", "application/json")

	switch r.Method {
	case "GET":
		// 获取所有任务
		tasks := taskmanager.GlobalTaskManager.GetAllTasks()
		json.NewEncoder(w).Encode(tasks)

	case "POST":
		// 创建新任务
		var req struct {
			Name       string `json:"name"`
			Datasource string `json:"datasource"`
		}

		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		if req.Name == "" {
			req.Name = "系统巡检任务"
		}

		task := taskmanager.GlobalTaskManager.CreateTask(req.Name, req.Datasource)
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(task)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// taskDetailHandler 处理单个任务详情API
func taskDetailHandler(w http.ResponseWriter, r *http.Request) {
	log.Printf("[API] %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)

	// 从路径中提取任务ID
	path := strings.TrimPrefix(r.URL.Path, "/api/promai/tasks/")
	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] == "" {
		http.Error(w, "Task ID required", http.StatusBadRequest)
		return
	}
	taskID := parts[0]

	w.Header().Set("Content-Type", "application/json")

	switch r.Method {
	case "GET":
		// 获取任务详情
		if task, exists := taskmanager.GlobalTaskManager.GetTask(taskID); exists {
			json.NewEncoder(w).Encode(task)
		} else {
			http.Error(w, "Task not found", http.StatusNotFound)
		}

	case "DELETE":
		// 取消任务
		taskmanager.GlobalTaskManager.CancelTask(taskID)
		w.WriteHeader(http.StatusOK)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
