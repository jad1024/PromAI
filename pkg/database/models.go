package database

import (
	"encoding/json"
	"time"

	"PromAI/pkg/crypto"

	"gorm.io/gorm"
)

type DataSource struct {
	ID                  uint       `gorm:"primaryKey" json:"id"`
	Name                string     `gorm:"uniqueIndex;size:100;not null" json:"name"`
	URL                 string     `gorm:"size:500;not null" json:"url"`
	Username            string     `gorm:"size:100" json:"username"`
	Password            string     `gorm:"size:300" json:"password"`
	IsDefault           bool       `gorm:"default:false" json:"is_default"`
	Enabled             bool       `gorm:"default:true" json:"enabled"`
	TemplateID          *uint      `json:"template_id"`
	TemplateIDsRaw      string     `gorm:"column:template_ids;type:text" json:"-"`
	TemplateIDs         []uint     `gorm:"-" json:"template_ids,omitempty"`
	ProjectName         string     `gorm:"size:200" json:"project_name"`
	ConnectionStatus    string     `gorm:"size:50" json:"connection_status"`
	ConnectionCheckedAt *time.Time `json:"connection_checked_at,omitempty"`
	NotifyChannels      string     `gorm:"type:text" json:"notify_channels"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	HealthStatus        string     `gorm:"-" json:"health_status"`
	ReportStatus        string     `gorm:"-" json:"report_status,omitempty"`
	LastReportAt        *time.Time `gorm:"-" json:"last_report_at,omitempty"`
}

// BeforeSave 保存前加密密码（gorm 自动调用；注意 Updates(map) 不触发 hook，需在调用处手动加密）
func (d *DataSource) BeforeSave(*gorm.DB) error {
	d.Password = encryptField(d.Password)
	return nil
}

// AfterFind 读出后解密密码，保证业务代码拿到的始终是明文
func (d *DataSource) AfterFind(*gorm.DB) error {
	d.Password = decryptField(d.Password)
	return nil
}

type MetricType struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	TypeName    string         `gorm:"uniqueIndex;size:200;not null" json:"type_name"`
	SortOrder   int            `gorm:"default:0" json:"sort_order"`
	Description string         `gorm:"size:500" json:"description"` // 类型说明（鼠标悬停）
	Color       string         `gorm:"size:20" json:"color"`        // 标识色，如 #818cf8（用于类型标签/导航）
	Configs     []MetricConfig `gorm:"foreignKey:MetricTypeID" json:"configs"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

type MetricConfig struct {
	ID              uint      `gorm:"primaryKey" json:"id"`
	MetricTypeID    uint      `gorm:"not null;index" json:"metric_type_id"`
	DatasourceID    *uint     `gorm:"index" json:"datasource_id"`
	Name            string    `gorm:"size:200;not null" json:"name"`
	Description     string    `gorm:"size:500" json:"description"`
	Query           string    `gorm:"type:text;not null" json:"query"`
	Threshold       float64   `json:"threshold"`
	ThresholdType   string    `gorm:"size:50;default:greater" json:"threshold_type"`
	ThresholdStatus string    `gorm:"size:50;default:critical" json:"threshold_status"`
	Unit            string    `gorm:"size:50" json:"unit"`
	LabelsJSON      string    `gorm:"type:text" json:"labels_json"`
	SortOrder       int       `gorm:"default:0" json:"sort_order"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`

	// 动态基线异常检测
	BaselineEnabled    bool    `gorm:"default:false" json:"baseline_enabled"`
	BaselineWindow     string  `gorm:"size:20" json:"baseline_window"`         // 历史窗口，如 7d
	BaselineZScore     float64 `gorm:"default:3" json:"baseline_zscore"`       // z-score 阈值
	BaselineMinSamples int     `gorm:"default:10" json:"baseline_min_samples"` // 最少样本数

	// 接近阈值预警告（可选，默认关闭）
	WarningEnabled bool    `gorm:"default:false" json:"warning_enabled"` // 是否开启接近阈值预警（阈值未触发但逼近时标为警告）
	WarningMargin  float64 `gorm:"default:5" json:"warning_margin"`      // 预警带宽度：占阈值的百分比，如 5 = 5%
}

type NotificationChannel struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	ChannelType string    `gorm:"size:50;not null;index" json:"channel_type"`
	Name        string    `gorm:"size:200;not null" json:"name"`
	Enabled     bool      `gorm:"default:false" json:"enabled"`
	ConfigJSON  string    `gorm:"type:text" json:"config_json"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// BeforeSave 保存前加密 ConfigJSON 中的敏感字段（secret/password 等）。
// 注意：Updates(map) 不触发 hook，需要在调用处手动调用 EncryptNotifyConfigJSON。
func (n *NotificationChannel) BeforeSave(*gorm.DB) error {
	n.ConfigJSON = EncryptNotifyConfigJSON(n.ChannelType, n.ConfigJSON)
	return nil
}

// AfterFind 读出后解密 ConfigJSON 敏感字段，业务代码直接使用明文。
func (n *NotificationChannel) AfterFind(*gorm.DB) error {
	n.ConfigJSON = DecryptNotifyConfigJSON(n.ChannelType, n.ConfigJSON)
	return nil
}

// EncryptNotifyConfigJSON 对通知渠道 JSON 配置中的敏感字段值加密（幂等：已是 enc: 前缀跳过）。
func EncryptNotifyConfigJSON(channelType, rawJSON string) string {
	return transformNotifyConfigJSON(channelType, rawJSON, true)
}

// DecryptNotifyConfigJSON 解密通知渠道 JSON 配置中的敏感字段（幂等：无 enc: 前缀的明文跳过）。
func DecryptNotifyConfigJSON(channelType, rawJSON string) string {
	return transformNotifyConfigJSON(channelType, rawJSON, false)
}

// notifySensitiveFields 各渠道在 ConfigJSON 中的敏感字段名
var notifySensitiveFields = map[string][]string{
	"dingtalk":   {"secret"},
	"feishu":     {"secret"},
	"wechat_app": {"secret"},
	"email":      {"password"},
}

func transformNotifyConfigJSON(channelType, rawJSON string, encrypt bool) string {
	if rawJSON == "" {
		return rawJSON
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(rawJSON), &m); err != nil || m == nil {
		return rawJSON
	}
	for _, field := range notifySensitiveFields[channelType] {
		if v, ok := m[field].(string); ok && v != "" {
			if encrypt {
				if !crypto.IsEncrypted(v) {
					if enc, err := crypto.EncryptSecret(v, getStoreKey()); err == nil {
						m[field] = enc
					}
				}
			} else {
				if crypto.IsEncrypted(v) {
					if dec, err := crypto.DecryptSecret(v, getStoreKey()); err == nil {
						m[field] = dec
					}
				}
			}
		}
	}
	if b, err := json.Marshal(m); err == nil {
		return string(b)
	}
	return rawJSON
}

type CronJob struct {
	ID             uint   `gorm:"primaryKey" json:"id"`
	Name           string `gorm:"size:200;not null" json:"name"`
	Schedule       string `gorm:"size:100;not null" json:"schedule"`
	DatasourceID   *uint  `json:"datasource_id"`                   // 旧版单数据源（向后兼容）
	DatasourceIDs  string `gorm:"type:text" json:"datasource_ids"` // 多数据源 JSON 数组
	AllDatasources bool   `json:"all_datasources"`                 // 全部数据源
	Enabled        bool   `gorm:"default:true" json:"enabled"`
	NotifyChannels string `gorm:"type:text" json:"notify_channels"`
	// 巡检指标范围：按巡检模版(Template)/指标分组(MetricType)/具体指标(MetricConfig)指定；均为空表示巡检该数据源的全部有效指标
	TemplateIDs     string `gorm:"type:text" json:"template_ids"`      // 巡检模版 ID JSON 数组，如 [1,2]（优先级最高）
	MetricTypeIDs   string `gorm:"type:text" json:"metric_type_ids"`   // 指标分组 ID JSON 数组，如 [1,2]
	MetricConfigIDs string `gorm:"type:text" json:"metric_config_ids"` // 具体指标 ID JSON 数组，如 [3,4]
	// 大集群分批巡检：每批并发巡检的数据源数量，0 表示不限（一次全量并发）
	BatchSize int `json:"batch_size"`
	// AI 巡检分析：巡检完成后调用 AI 对结果做健康分析，并推送到飞书通道
	AiAnalysisEnabled bool   `json:"ai_analysis_enabled"`                 // 是否启用 AI 巡检分析
	AiAnalysisPrompt  string `gorm:"type:text" json:"ai_analysis_prompt"` // 自定义 AI 分析提示词（可选，空则使用内置模板）
	AiOnlyAbnormal    bool   `json:"ai_only_abnormal"`                    // 仅当巡检存在异常（critical/warning）时才调用 AI 分析，正常时跳过以节省 token
	// 关联的外部告警源 ID（JSON 数组）：AI 巡检分析时按告警源隔离上下文。
	// 例如「华为云巡检」任务关联 SMN 告警源，「期货巡检」任务关联 n9e 告警源，
	// 巡检华为云时 AI 分析不会把期货(n9e)告警纳入分析。为空表示不过滤（沿用全部告警）。
	AlertSourceIDs string     `gorm:"type:text" json:"alert_source_ids"`
	LastRunAt      *time.Time `json:"last_run_at"`
	LastStatus     string     `gorm:"size:50" json:"last_status"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type ReportRecord struct {
	ID             uint   `gorm:"primaryKey" json:"id"`
	Title          string `gorm:"size:200" json:"title"`
	DatasourceID   *uint  `json:"datasource_id"`
	DatasourceName string `gorm:"size:200;index:idx_report_ds_created_at,priority:1" json:"datasource_name"`
	FilePath       string `gorm:"size:500" json:"file_path"`
	FileSize       int64  `json:"file_size"`
	TotalMetrics   int    `json:"total_metrics"`
	AlertCount     int    `json:"alert_count"`
	CriticalCount  int    `json:"critical_count"`
	WarningCount   int    `json:"warning_count"`
	Status         string `gorm:"size:50" json:"status"`
	Duration       string `gorm:"size:50" json:"duration"`
	MetricsJSON    string `gorm:"type:text" json:"metrics_json"`
	// 关联溯源（Commit1）
	TriggerType   string    `gorm:"size:32;index" json:"trigger_type"` // manual / cron / manual_ai / cron_ai
	CronJobID     *uint     `gorm:"index" json:"cron_job_id,omitempty"`
	InspectTaskID string    `gorm:"size:100;index" json:"inspect_task_id"` // 关联 InspectRecord.TaskID
	TemplateNames string    `gorm:"size:500" json:"template_names"`        // 冗余存名称，方便列表直接展示，如 "[华为云基础][Redis集群]"
	TemplateIDs   string    `gorm:"type:text" json:"template_ids"`         // 原始 ID JSON
	CreatedAt     time.Time `gorm:"index:idx_report_created_at,sort:desc;index:idx_report_ds_created_at,priority:2" json:"created_at"`
}

type AppSetting struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Key       string    `gorm:"uniqueIndex;size:100;not null" json:"key"`
	Value     string    `gorm:"type:text" json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

type InspectionTemplate struct {
	ID          uint   `gorm:"primaryKey" json:"id"`
	Name        string `gorm:"size:200;not null" json:"name"`
	Description string `gorm:"size:500" json:"description"`
	Category    string `gorm:"size:100;index" json:"category"` // 模板族分类，如 基础设施 / 数据库 / 中间件 / 自定义
	// 关联的外部告警源 ID（JSON 数组）：用于 AI 巡检分析时按告警源隔离上下文。
	// 例如「华为云巡检」模版关联 SMN 告警源，「期货平台巡检」模版关联 n9e 告警源，
	// 巡检华为云时 AI 分析就不会把期货(n9e)的告警也纳入分析。为空表示不过滤（沿用全部告警）。
	AlertSourceIDs string    `gorm:"type:text" json:"alert_source_ids"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type InspectionTemplateMetric struct {
	TemplateID     uint `gorm:"primaryKey;autoIncrement:false" json:"template_id"`
	MetricConfigID uint `gorm:"primaryKey;autoIncrement:false" json:"metric_config_id"`
}

type TemplateMetricOverride struct {
	ID              uint    `gorm:"primaryKey" json:"id"`
	TemplateID      uint    `gorm:"not null;index;uniqueIndex:idx_tmpl_override" json:"template_id"`
	MetricConfigID  uint    `gorm:"not null;index;uniqueIndex:idx_tmpl_override" json:"metric_config_id"`
	Query           string  `gorm:"type:text" json:"query"`
	Threshold       float64 `json:"threshold"`
	ThresholdType   string  `gorm:"size:50;default:greater" json:"threshold_type"`
	ThresholdStatus string  `gorm:"size:50;default:critical" json:"threshold_status"`
	Unit            string  `gorm:"size:50" json:"unit"`
	LabelsJSON      string  `gorm:"type:text" json:"labels_json"`
}

// InspectRecord 巡检任务记录（持久化）
type InspectRecord struct {
	ID             uint       `gorm:"primaryKey" json:"id"`
	TaskID         string     `gorm:"size:100;index" json:"task_id"`
	Status         string     `gorm:"size:50;default:running" json:"status"`
	DatasourceID   *uint      `json:"datasource_id"`
	DatasourceName string     `gorm:"size:200" json:"datasource_name"`
	Message        string     `gorm:"size:500" json:"message"`
	Error          string     `gorm:"size:500" json:"error"`
	ReportURL      string     `gorm:"size:500" json:"report_url"`
	StartedAt      time.Time  `json:"started_at"`
	CompletedAt    *time.Time `json:"completed_at"`
	// 关联溯源（Commit1）
	TriggerType    string    `gorm:"size:32;index" json:"trigger_type"` // manual / cron / manual_ai / cron_ai
	CronJobID      *uint     `gorm:"index" json:"cron_job_id,omitempty"`
	TemplateIDs    string    `gorm:"type:text" json:"template_ids"`     // JSON 数组，如 [1,2]
	TemplateNames  string    `gorm:"size:500" json:"template_names"`    // 冗余存名称，如 "[华为云基础][Redis集群]"
	AlertSourceIDs string    `gorm:"type:text" json:"alert_source_ids"` // JSON 数组（冗余存，最终 alertSourceIDs 解析优先级仍按 CronJob→Template→nil）
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Apply applies a template-level override onto a MetricConfig
func (o *TemplateMetricOverride) Apply(cfg *MetricConfig) {
	if o.ID == 0 {
		return
	}
	cfg.Query = o.Query
	cfg.Threshold = o.Threshold
	cfg.ThresholdType = o.ThresholdType
	cfg.ThresholdStatus = o.ThresholdStatus
	cfg.Unit = o.Unit
	cfg.LabelsJSON = o.LabelsJSON
}

type SyncSource struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	Name          string    `gorm:"size:200;not null" json:"name"`
	URL           string    `gorm:"size:500;not null" json:"url"`
	Method        string    `gorm:"size:10;default:GET" json:"method"`
	Headers       string    `gorm:"type:text" json:"headers"`              // JSON object
	Body          string    `gorm:"type:text" json:"body"`                 // request body template
	AuthType      string    `gorm:"size:20;default:none" json:"auth_type"` // none, basic, bearer
	AuthUsername  string    `gorm:"size:100" json:"auth_username"`
	AuthPassword  string    `gorm:"size:100" json:"auth_password"`
	AuthToken     string    `gorm:"size:500" json:"auth_token"`
	DataPath      string    `gorm:"size:200" json:"data_path"` // JSON path to data array (e.g. "data.items")
	NameField     string    `gorm:"size:100;not null" json:"name_field"`
	URLField      string    `gorm:"size:100" json:"url_field"`
	URLTemplate   string    `gorm:"size:500" json:"url_template"` // e.g. http://{host}:{port}
	UsernameField string    `gorm:"size:100" json:"username_field"`
	PasswordField string    `gorm:"size:100" json:"password_field"`
	CronExpr      string    `gorm:"size:50" json:"cron_expr"`
	Enabled       bool      `gorm:"default:true" json:"enabled"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type SyncLog struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	SyncSourceID uint      `json:"sync_source_id"`
	Status       string    `gorm:"size:20" json:"status"` // success, partial, failed
	Message      string    `gorm:"type:text" json:"message"`
	TotalItems   int       `json:"total_items"`
	CreatedItems int       `json:"created_items"`
	UpdatedItems int       `json:"updated_items"`
	ErrorItems   int       `json:"error_items"`
	CreatedAt    time.Time `json:"created_at"`
}

type AiSession struct {
	ID        string      `gorm:"primaryKey;size:100" json:"id"`
	ModelName string      `gorm:"size:100" json:"model_name"`
	CreatedAt time.Time   `json:"created_at"`
	UpdatedAt time.Time   `json:"updated_at"`
	Messages  []AiMessage `gorm:"foreignKey:SessionID;constraint:OnDelete:CASCADE" json:"messages,omitempty"`
}

type AiMessage struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	SessionID string    `gorm:"index;size:100;not null" json:"session_id"`
	Role      string    `gorm:"size:20;not null" json:"role"`
	Content   string    `gorm:"type:text" json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

// SkillUsage 记录每次 AI 会话中 Skill 的曝光（被注入系统提示词）
// 用于统计 Skill 使用趋势
type SkillUsage struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	SkillName string    `gorm:"index:idx_skill_usage_name_day;size:100;not null" json:"skill_name"`
	SessionID string    `gorm:"index;size:100;not null" json:"session_id"`
	Day       string    `gorm:"index:idx_skill_usage_name_day;size:10;not null" json:"day"` // YYYY-MM-DD
	CreatedAt time.Time `json:"created_at"`
}

func (SkillUsage) TableName() string { return "skill_usage" }

// ===== Alerting 子系统模型 =====================================================
//
// AlertRule       告警规则定义（可复用 MetricConfig，也可自定义 PromQL）
// AlertInstance   实时告警实例（按 fingerprint 去重）
// AlertHistory    告警历史归档（状态变迁追加，便于回溯/统计）
// AlertSilence    静默规则（按 label matcher 静默匹配的活跃告警）
// AlertInhibit    抑制规则（高优先级告警抑制低优先级告警）
// AlertRoute      通知路由树（扁平表，parent_id 0 表示根）
// AlertGroup      运行时分组聚合状态（dispatcher 调度通知的最小单位）
// AlertNotifyLog  通知发送日志（成功/失败/降级）
// AlertMatcher    通用 matcher（=, !=, =~, !~）以 JSON 嵌入到字符串字段
//
// 字段约定：所有 JSON 字段统一存为 string（type:text），由上层 Marshal/Unmarshal。
// =================================================================================

// AlertRule 告警规则
//   - SourceType=metric  时使用 MetricConfigID 引用现有指标，无需重复维护 PromQL
//   - SourceType=custom  时使用 Expr/Threshold/ThresholdType 字段，自定义 PromQL
//   - 数据源选择：DatasourceIDs（显式列表）和 DatasourceSelector（按 tag/project 批量）二选一
type AlertRule struct {
	ID          uint   `gorm:"primaryKey" json:"id"`
	Name        string `gorm:"size:200;not null;index" json:"name"`
	Description string `gorm:"size:500" json:"description"`

	// 规则来源
	SourceType     string `gorm:"size:20;default:metric;index" json:"source_type"` // metric / custom / external
	MetricConfigID *uint  `gorm:"index" json:"metric_config_id,omitempty"`

	// 规则创建渠道（区分来源）：manual=手动创建 / template=模板生成 / sync=外部平台同步
	Origin           string `gorm:"size:20;default:manual;index" json:"origin"`
	OriginSourceID   uint   `gorm:"index" json:"origin_source_id,omitempty"`            // 来源外部告警源 ID（origin=sync 时）
	OriginExternalID string `gorm:"size:200;index" json:"origin_external_id,omitempty"` // 外部平台规则 ID（origin=sync 时）

	// 关联巡检模版（可选）
	TemplateID *uint `gorm:"index" json:"template_id,omitempty"`

	// 自定义 PromQL（SourceType=custom 时使用，metric 时可作为覆盖）
	Expr          string  `gorm:"type:text" json:"expr"`
	Threshold     float64 `json:"threshold"`
	ThresholdType string  `gorm:"size:20;default:greater" json:"threshold_type"` // gt/ge/lt/le/eq/ne (复用 MetricConfig 的语义)
	HasThreshold  bool    `json:"has_threshold"`                                 // 是否覆盖指标自带阈值

	// 数据源选择
	DatasourceIDsRaw       string `gorm:"column:datasource_ids;type:text" json:"-"`
	DatasourceIDs          []uint `gorm:"-" json:"datasource_ids,omitempty"`
	DatasourceSelectorJSON string `gorm:"column:datasource_selector;type:text" json:"datasource_selector,omitempty"` // {"tag":"prod","project":"core","all":false}

	// 触发判定
	Severity        string `gorm:"size:20;default:warning;index" json:"severity"` // critical / warning / info
	ForDuration     string `gorm:"size:20" json:"for_duration"`                   // e.g. 5m
	KeepFiringFor   string `gorm:"size:20" json:"keep_firing_for"`                // e.g. 5m
	EvalIntervalSec int    `gorm:"default:0" json:"eval_interval_sec"`            // 0=使用全局间隔

	// 通知频率（优先级高于路由配置）
	RepeatInterval string `gorm:"size:20" json:"repeat_interval"`  // 重复通知间隔, e.g. 4h；空=继承路由
	MaxSendCount   int    `gorm:"default:0" json:"max_send_count"` // 最大发送次数；0=继承路由

	// 元数据
	LabelsJSON      string `gorm:"type:text" json:"labels_json"`      // {"team":"infra"}
	AnnotationsJSON string `gorm:"type:text" json:"annotations_json"` // {"summary":"...","description":"...","runbook_url":"..."}

	// 告警原因 & 影响范围（用户在创建规则时填写，发通知时附上）
	Cause  string `gorm:"type:text" json:"cause"`
	Impact string `gorm:"type:text" json:"impact"`

	// AI 根因分析（规则级开关，默认开启；受全局 app_settings.ai_alert_analysis_enabled 约束）
	AiAnalysisEnabled bool `gorm:"default:true" json:"ai_analysis_enabled"`

	// 通知路径（二选一；route_id 优先）
	RouteID             *uint  `gorm:"index" json:"route_id,omitempty"`
	NotifyChannelIDsRaw string `gorm:"column:notify_channel_ids;type:text" json:"-"`
	NotifyChannelIDs    []uint `gorm:"-" json:"notify_channel_ids,omitempty"`

	Enabled   bool      `gorm:"default:true;index" json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AlertInstance 当前活跃 / 待恢复的告警实例（热表）
type AlertInstance struct {
	ID          uint   `gorm:"primaryKey" json:"id"`
	Fingerprint string `gorm:"uniqueIndex;size:64;not null" json:"fingerprint"`

	RuleID       uint `gorm:"index;index:idx_ai_rule_state,priority:1" json:"rule_id"`
	DatasourceID uint `gorm:"index;index:idx_ai_ds_state,priority:1" json:"datasource_id"`

	// 外部告警源关联（外部平台告警时填充，用于展示 n9e/华为云 源名）
	ExternalSourceID uint `gorm:"index" json:"external_source_id,omitempty"`

	// 未读标记：收到新告警 +1，用户查看详情后清零（前端红点）
	UnreadCount int `gorm:"default:0" json:"unread_count"`
	// 累计触发次数（每次收到 firing 事件 +1，用于外部告警展示"触发次数"）
	FiringCount int `gorm:"default:0" json:"firing_count"`

	LabelsJSON      string `gorm:"type:text" json:"labels_json"`
	AnnotationsJSON string `gorm:"type:text" json:"annotations_json"`

	State    string `gorm:"size:20;index:idx_ai_rule_state,priority:2;index:idx_ai_ds_state,priority:2;index" json:"state"` // pending / firing / resolved
	Severity string `gorm:"size:20;index" json:"severity"`

	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`

	ActiveAt   time.Time  `json:"active_at"`
	FiredAt    *time.Time `json:"fired_at,omitempty"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	LastEvalAt time.Time  `gorm:"index" json:"last_eval_at"`

	GroupKey        string `gorm:"size:64;index" json:"group_key"`
	SilencedByJSON  string `gorm:"type:text" json:"silenced_by_json"`
	InhibitedByJSON string `gorm:"type:text" json:"inhibited_by_json"`

	NotifiedCount  int        `json:"notified_count"`
	LastNotifiedAt *time.Time `json:"last_notified_at,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AlertHistory 告警状态变迁追加表，单条事件不可变
type AlertHistory struct {
	ID              uint      `gorm:"primaryKey" json:"id"`
	Fingerprint     string    `gorm:"index;size:64" json:"fingerprint"`
	RuleID          uint      `gorm:"index" json:"rule_id"`
	RuleName        string    `gorm:"size:200" json:"rule_name"`
	DatasourceID    uint      `gorm:"index" json:"datasource_id"`
	DatasourceName  string    `gorm:"size:200" json:"datasource_name"`
	State           string    `gorm:"size:20;index" json:"state"`
	Severity        string    `gorm:"size:20;index" json:"severity"`
	Value           float64   `json:"value"`
	Threshold       float64   `json:"threshold"`
	LabelsJSON      string    `gorm:"type:text" json:"labels_json"`
	AnnotationsJSON string    `gorm:"type:text" json:"annotations_json"`
	EventType       string    `gorm:"size:20;index" json:"event_type"`  // pending/firing/resolved/silenced/inhibited/notified
	NotifyChannels  string    `gorm:"type:text" json:"notify_channels"` // 通知渠道 JSON: [{"id":1,"type":"wechat_work","name":"企业微信"}]
	NotifyResult    string    `gorm:"size:20" json:"notify_result"`     // 通知结果: success/failed/throttled
	OccurredAt      time.Time `gorm:"index" json:"occurred_at"`
	CreatedAt       time.Time `json:"created_at"`
	// RemovedAt 手动硬删标记：用户手动删除实时告警时置位（软删），所有读取侧
	// 统一过滤 removed_at IS NULL。刻意不用 gorm.DeletedAt，保持 handleAlertHistory
	// 的 DELETE 仍为物理删除。
	RemovedAt *time.Time `gorm:"index" json:"removed_at,omitempty"`
	// DismissedAt 聚合层临时隐藏标记：用户手动删除事件聚合故障时置位（仅聚合页过滤）。
	// 与 RemovedAt 的区别：新告警事件到来时 AlertHistory 总是新增一行（无 dismissed_at），
	// 聚合查询按 fingerprint 取最新一行的状态，旧 dismissed 行不再参与决策。
	// 因此未恢复告警的故障被聚合页删除后，再次告警会自动重新出现；而已恢复的告警
	// 因为不会有新行，旧 dismissed 行始终被过滤，达成「彻底隐藏」的效果。
	DismissedAt *time.Time `gorm:"index" json:"dismissed_at,omitempty"`
}

// AlertSilence 静默规则
type AlertSilence struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Comment      string    `gorm:"size:500;not null" json:"comment"`
	CreatedBy    string    `gorm:"size:100" json:"created_by"`
	MatchersJSON string    `gorm:"type:text;not null" json:"matchers_json"`
	StartsAt     time.Time `gorm:"index" json:"starts_at"`
	EndsAt       time.Time `gorm:"index" json:"ends_at"`
	Enabled      bool      `gorm:"default:true;index" json:"enabled"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// AlertInhibit 抑制规则
type AlertInhibit struct {
	ID                 uint      `gorm:"primaryKey" json:"id"`
	Name               string    `gorm:"size:200;not null" json:"name"`
	SourceMatchersJSON string    `gorm:"type:text;not null" json:"source_matchers_json"`
	TargetMatchersJSON string    `gorm:"type:text;not null" json:"target_matchers_json"`
	EqualLabelsJSON    string    `gorm:"type:text" json:"equal_labels_json"` // ["cluster","instance"]
	Enabled            bool      `gorm:"default:true;index" json:"enabled"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// InspectionExpectation 巡检预期行为规则。
// 按 label matcher 匹配活跃告警实例；匹配到的告警在 AI 巡检分析时标注为「预期行为」，
// 让 AI 知道这是正常情况、不算异常（如实时流 Redis 命中率低是预期）。
// 与 AlertSilence 的区别：① 无时效（永久，直到手动删除/禁用）；② 只影响 AI 巡检分析的
// 上下文标注，不影响告警触发 / 通知 / 静默。标注但不排除，AI 仍能看到完整告警清单。
type InspectionExpectation struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Name         string    `gorm:"size:200;not null" json:"name"`           // 规则名，如「实时流 Redis 命中率低」
	Comment      string    `gorm:"size:500" json:"comment"`                 // 说明，如「实时流数据为预期行为，命中率低属正常」
	MatchersJSON string    `gorm:"type:text;not null" json:"matchers_json"` // label matcher JSON（AND 关系）
	CreatedBy    string    `gorm:"size:100" json:"created_by"`
	Enabled      bool      `gorm:"default:true;index" json:"enabled"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// AlertRoute 通知路由（扁平表模拟树）
type AlertRoute struct {
	ID                  uint      `gorm:"primaryKey" json:"id"`
	ParentID            *uint     `gorm:"index" json:"parent_id,omitempty"`
	Name                string    `gorm:"size:200;not null" json:"name"`
	MatchersJSON        string    `gorm:"type:text" json:"matchers_json"`
	Continue            bool      `gorm:"column:cont" json:"continue"`
	GroupByJSON         string    `gorm:"type:text" json:"group_by_json"`
	GroupWait           string    `gorm:"size:20;default:30s" json:"group_wait"`
	GroupInterval       string    `gorm:"size:20;default:5m" json:"group_interval"`
	RepeatInterval      string    `gorm:"size:20;default:4h" json:"repeat_interval"`
	ThrottleWindow      string    `gorm:"size:20;default:''" json:"throttle_window"`
	NotifyChannelIDsRaw string    `gorm:"column:notify_channel_ids;type:text" json:"-"`
	NotifyChannelIDs    []uint    `gorm:"-" json:"notify_channel_ids,omitempty"`
	Priority            int       `gorm:"default:0;index" json:"priority"`
	SendResolved        bool      `gorm:"default:false" json:"send_resolved"`
	MaxSendCount        int       `gorm:"default:0" json:"max_send_count"`
	Enabled             bool      `gorm:"default:true" json:"enabled"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// AlertGroup 运行时分组聚合状态
type AlertGroup struct {
	ID                   uint       `gorm:"primaryKey" json:"id"`
	GroupKey             string     `gorm:"uniqueIndex;size:64;not null" json:"group_key"`
	RuleID               uint       `gorm:"index" json:"rule_id"`
	DatasourceID         uint       `gorm:"index" json:"datasource_id"`
	RouteID              uint       `gorm:"index" json:"route_id"`
	LabelsJSON           string     `gorm:"type:text" json:"labels_json"`
	AlertCount           int        `json:"alert_count"`
	FirstSeenAt          time.Time  `json:"first_seen_at"`
	LastNotifiedAt       *time.Time `json:"last_notified_at,omitempty"`
	NextNotifyAt         *time.Time `gorm:"index" json:"next_notify_at,omitempty"`
	ResolvedNextNotifyAt *time.Time `json:"resolved_next_notify_at,omitempty"` // 恢复通知批次调度
	SendCount            int        `gorm:"default:0" json:"send_count"`
	State                string     `gorm:"size:20;index" json:"state"` // idle/pending/notified
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// AlertNotifyLog 通知发送日志
type AlertNotifyLog struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	GroupKey    string    `gorm:"size:64;index" json:"group_key"`
	RuleID      uint      `gorm:"index" json:"rule_id"`
	ChannelID   uint      `gorm:"index" json:"channel_id"`
	ChannelType string    `gorm:"size:50" json:"channel_type"`
	Status      string    `gorm:"size:20;index" json:"status"` // success / failed / throttled
	Error       string    `gorm:"size:500" json:"error"`
	PayloadHash string    `gorm:"size:64;index" json:"payload_hash"`
	AlertCount  int       `json:"alert_count"`
	Content     string    `gorm:"type:text" json:"content"` // 实际发送的内容（markdown）
	SentAt      time.Time `gorm:"index" json:"sent_at"`
	CreatedAt   time.Time `json:"created_at"`
}

// AiAnalysisRecord AI 分析记录（巡检健康分析 / 告警根因分析）
type AiAnalysisRecord struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	Type       string    `gorm:"size:20;index" json:"type"`    // inspection / alert / alert_external
	RefID      string    `gorm:"size:100;index" json:"ref_id"` // 巡检 task_id 或告警 group_key
	RuleID     uint      `gorm:"index" json:"rule_id"`
	ModelName  string    `gorm:"size:100" json:"model_name"`
	Prompt     string    `gorm:"type:text" json:"prompt"`
	Result     string    `gorm:"type:text" json:"result"`
	Status     string    `gorm:"size:20" json:"status"` // success / failed
	Error      string    `gorm:"size:500" json:"error"`
	DurationMs int64     `json:"duration_ms"`
	// token 用量统计：由 SDK 的 usage 汇总写入，若模型不返回 usage 则基于字符数估算。
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CostEst          float64 `json:"cost_est"`                        // 估算成本（USD）
	TokensEstimated  bool    `json:"tokens_estimated"`               // true 表示 token 为字符数估算值
	LogsJSON         string  `gorm:"type:text" json:"logs_json"`     // 原始日志/上下文留档
	CreatedAt        time.Time `json:"created_at"`
}

// FlashAICheckConfig FlashAI 检查项配置：一条 = 一个可执行的定向诊断动作。
// CheckType 决定取证方式：promql(实时查数据源) / alert(firing 告警) /
// snapshot(巡检快照异常指标) / slo(北极星错误预算) / ai(交给 FlashAI 定向诊断) / log(日志检索)。
// 旧版只控制"检查哪些"，结果由本地伪规则推导；现改为每条检查项都带真实取证动作。
type FlashAICheckConfig struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Key       string    `gorm:"size:50;not null;uniqueIndex" json:"key"`
	Name      string    `gorm:"size:100;not null" json:"name"`
	Enabled   bool      `gorm:"default:true" json:"enabled"`
	SortOrder int       `gorm:"default:0" json:"sort_order"`
	CheckType string    `gorm:"size:20;default:'snapshot'" json:"check_type"`
	PromQL    string    `gorm:"type:text" json:"promql"`
	Threshold float64   `json:"threshold"`
	CompareOp string    `gorm:"size:10;default:'gt'" json:"compare_op"` // gt / lt / eq / ne
	Unit      string    `gorm:"size:30" json:"unit"`
	Remark    string    `gorm:"size:500" json:"remark"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// FiremapNode 透视服务树节点：业务 → 服务 → 实例，持久化且可编辑。
// 与旧实现的关键区别：观测对象不再由巡检快照按 instance label 临时推导，
// 而是落库成一棵可维护、可重命名、可调整层级的服务树。
type FiremapNode struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	ParentID     uint      `gorm:"index;default:0" json:"parent_id"`
	Name         string    `gorm:"size:120;not null" json:"name"`
	Level        string    `gorm:"size:20;index" json:"level"` // business / service / instance
	DatasourceID uint      `gorm:"index" json:"datasource_id"`
	Instance     string    `gorm:"size:200" json:"instance"` // 叶子节点关联的 Prometheus instance 值
	SortOrder    int       `gorm:"default:0" json:"sort_order"`
	Remark       string    `gorm:"size:500" json:"remark"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// FiremapCheckResult 定向检查结果留档（每次执行检查项都会落库，供健康分与事件墙回溯）。
type FiremapCheckResult struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	NodeID    uint      `gorm:"index;not null" json:"node_id"`
	CheckKey  string    `gorm:"size:50;index" json:"check_key"`
	Status    string    `gorm:"size:20" json:"status"` // ok / warn / err / na
	Result    string    `gorm:"size:500" json:"result"`
	Detail    string    `gorm:"type:text" json:"detail"`
	CostMs    int64     `json:"cost_ms"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

// FiremapSLO 北极星 SLO 定义（Target 为可用性目标百分比，如 99.9）。
type FiremapSLO struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	NodeID      uint      `gorm:"index" json:"node_id"`
	Name        string    `gorm:"size:120;not null" json:"name"`
	Description string    `gorm:"size:500" json:"description"`
	Target      float64   `json:"target"`
	WindowDays  int       `gorm:"default:30" json:"window_days"`
	PromQL      string    `gorm:"type:text" json:"promql"`
	Enabled     bool      `gorm:"default:true" json:"enabled"`
	SortOrder   int       `gorm:"default:0" json:"sort_order"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// PolarisBusiness 北极星业务线（首页卡片）：图表 / 检测 / 告警 / SLO / 大屏的容器。
// Flashcat 北极星定位=业务核心指标的故障发现入口，业务线对齐业务组织或核心系统（电商/交易/行情）。
type PolarisBusiness struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Name         string    `gorm:"size:120;not null;uniqueIndex" json:"name"`
	Description  string    `gorm:"size:500" json:"description"`
	Owner        string    `gorm:"size:120" json:"owner"`      // 业务负责人 / GM
	Team         string    `gorm:"size:120" json:"team"`       // 对口研发/SRE 团队
	Icon         string    `gorm:"size:20" json:"icon"`        // 卡片图标字符
	Color        string    `gorm:"size:20" json:"color"`       // 主题色
	DatasourceID uint      `gorm:"index" json:"datasource_id"` // 默认数据源
	Enabled      bool      `gorm:"default:true" json:"enabled"`
	SortOrder    int       `gorm:"default:0" json:"sort_order"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// PolarisChart 业务线下的图表：绑定指标池（复用 MetricConfig.Query 的 PromQL）。
// 展示形态 chart_type: line / bar / gauge / number / heatmap。
type PolarisChart struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	BusinessID   uint      `gorm:"index;not null" json:"business_id"`
	Name         string    `gorm:"size:120;not null" json:"name"`
	ChartType    string    `gorm:"size:20;default:'line'" json:"chart_type"`
	MetricIDs    string    `gorm:"type:text" json:"metric_ids"`    // MetricConfig ID 列表，JSON 数组
	CustomPromQL string    `gorm:"type:text" json:"custom_promql"` // 无指标池时可直接写 PromQL
	Unit         string    `gorm:"size:30" json:"unit"`
	Enabled      bool      `gorm:"default:true" json:"enabled"`
	SortOrder    int       `gorm:"default:0" json:"sort_order"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// PolarisDetection 北极星智能检测配置：挂在一个图表/指标上，产出异常事件。
// detect_type: predict(智能预测) / mom(同环比) / threshold(阈值) / nodata(数据中断)。
type PolarisDetection struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	BusinessID  uint      `gorm:"index;not null" json:"business_id"`
	ChartID     uint      `gorm:"index" json:"chart_id"`
	MetricID    uint      `gorm:"index" json:"metric_id"`
	DetectType  string    `gorm:"size:20;not null" json:"detect_type"`
	Threshold   float64   `json:"threshold"`                              // threshold 检测的上/下界
	CompareOp   string    `gorm:"size:10;default:'lt'" json:"compare_op"` // gt / lt
	DurationMin int       `gorm:"default:3" json:"duration_min"`          // 连续触发分钟数（去抖）
	Sensitivity float64   `gorm:"default:3" json:"sensitivity"`           // 预测/同环比的敏感度（如 z-score）
	Enabled     bool      `gorm:"default:true" json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// PolarisAlertPolicy 北极星告警策略：把检测事件按等级/时段/接收组通知出去。
type PolarisAlertPolicy struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	BusinessID    uint      `gorm:"index;not null" json:"business_id"`
	Name          string    `gorm:"size:120;not null" json:"name"`
	Severity      string    `gorm:"size:20;default:'warning'" json:"severity"` // critical / warning
	Enabled       bool      `gorm:"default:true" json:"enabled"`
	ActiveFrom    string    `gorm:"size:10" json:"active_from"` // 生效时段 HH:MM，空=全天
	ActiveTo      string    `gorm:"size:10" json:"active_to"`
	NotifyTarget  string    `gorm:"size:300" json:"notify_target"` // 接收组/渠道，逗号分隔
	FiremapNodeID uint      `gorm:"index" json:"firemap_node_id"`  // 下钻目标灭火图节点
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// FiremapHealthSnapshot 灭火图健康分历史快照：每分钟落一次，支撑时间轴回放。
type FiremapHealthSnapshot struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	NodeID      uint      `gorm:"index;not null" json:"node_id"`
	HealthScore float64   `json:"health_score"`
	Status      string    `gorm:"size:20" json:"status"`
	Critical    int       `json:"critical"`
	Warning     int       `json:"warning"`
	Normal      int       `json:"normal"`
	Alerts      int       `json:"alerts"`
	CreatedAt   time.Time `gorm:"index" json:"created_at"`
}

// FiremapDrillRule 灭火图下钻规则：把指标/日志/链路/大盘/事件挂到观测对象上。
// target_type: metric / log / trace / dashboard / event / external。
type FiremapDrillRule struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	NodeID     uint      `gorm:"index;not null" json:"node_id"`
	Name       string    `gorm:"size:120;not null" json:"name"`
	TargetType string    `gorm:"size:20;not null" json:"target_type"`
	TargetURL  string    `gorm:"size:500" json:"target_url"` // 外部/大盘跳转地址
	Query      string    `gorm:"type:text" json:"query"`     // PromQL / 日志检索式 / traceId
	Enabled    bool      `gorm:"default:true" json:"enabled"`
	SortOrder  int       `gorm:"default:0" json:"sort_order"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// FiremapAlertRule 灭火图告警规则：观测对象飘红时按条件触发告警通知。
type FiremapAlertRule struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	NodeID       uint       `gorm:"index;not null" json:"node_id"`
	Name         string     `gorm:"size:120;not null" json:"name"`
	Condition    string     `gorm:"size:30;default:'critical'" json:"condition"` // critical / any_abnormal / score_below
	ScoreBelow   float64    `json:"score_below"`
	Enabled      bool       `gorm:"default:true" json:"enabled"`
	NotifyTarget string     `gorm:"size:300" json:"notify_target"`
	LastFiredAt  *time.Time `json:"last_fired_at"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// FiremapTemplate 灭火图观测规则模板：按数据源类型一键生成卡片/层级/检查项。
// match_keywords 用于和数据源名称做匹配度评估。
type FiremapTemplate struct {
	ID              uint      `gorm:"primaryKey" json:"id"`
	Name            string    `gorm:"size:120;not null;uniqueIndex" json:"name"`
	Category        string    `gorm:"size:60" json:"category"`            // mysql / redis / k8s / apm / host
	MatchKeywords   string    `gorm:"size:300" json:"match_keywords"`     // 逗号分隔，匹配数据源名称
	MetricPrefixes  string    `gorm:"type:text" json:"metric_prefixes"`   // 逗号分隔的指标前缀
	CheckConfigJSON string    `gorm:"type:text" json:"check_config_json"` // 生成的检查项 JSON
	Builtin         bool      `gorm:"default:false" json:"builtin"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// FiremapEvent 事件墙事件（聚合告警 / 检查异常 / AI 诊断 / 外部告警）。
type FiremapEvent struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	NodeID    uint      `gorm:"index" json:"node_id"`
	Source    string    `gorm:"size:30;index" json:"source"`   // alert / check / ai / inspection / external
	Severity  string    `gorm:"size:20;index" json:"severity"` // critical / warning / info
	Title     string    `gorm:"size:300" json:"title"`
	Detail    string    `gorm:"type:text" json:"detail"`
	Status    string    `gorm:"size:20;default:'open'" json:"status"`
	RefID     string    `gorm:"size:100" json:"ref_id"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

// ExternalAlertSource 外部告警源（n9e / 华为云 CES / 阿里云 CloudMonitor / 通用 webhook）
// 用于将外部平台维护的告警汇聚进 PromAI：规则只读同步 + webhook 事件接收
type ExternalAlertSource struct {
	ID      uint   `gorm:"primaryKey" json:"id"`
	Name    string `gorm:"size:100;not null" json:"name"`
	Type    string `gorm:"size:20;not null;index" json:"type"` // n9e / huaweicloud / aliyun / generic
	Enabled bool   `gorm:"default:true" json:"enabled"`
	URL     string `gorm:"size:500" json:"url"` // n9e 服务地址 / 华为云 endpoint（可留空用默认）

	// 华为云 CES 凭据（列表接口返回时脱敏）
	Region    string `gorm:"size:50" json:"region"`      // 如 cn-north-4
	ProjectID string `gorm:"size:100" json:"project_id"` // 华为云项目 ID
	AccessKey string `gorm:"size:200" json:"access_key"` // 华为云 AK
	SecretKey string `gorm:"size:200" json:"secret_key"` // 华为云 SK

	// n9e 登录凭据（列表接口返回时脱敏）
	Username string `gorm:"size:100" json:"username"`
	Password string `gorm:"size:200" json:"password"`
	// n9e v8.0.0-beta.5+ 官方推荐的 X-User-Token（个人中心创建），优先于账号密码登录
	N9eToken string `gorm:"size:300" json:"n9e_token"`

	// webhook 接收鉴权 token：外部平台推送时须带 Authorization: Bearer <token>
	Token string `gorm:"size:200" json:"token"`

	SyncInterval string     `gorm:"size:20;default:'1h'" json:"sync_interval"` // 规则同步周期，如 30m / 1h / 1d
	LastSyncAt   *time.Time `json:"last_sync_at,omitempty"`
	SyncStatus   string     `gorm:"size:20" json:"sync_status"` // success / failed / pending
	SyncError    string     `gorm:"size:500" json:"sync_error"`

	// 外部告警处理开关
	NotifyEnabled     bool `gorm:"default:false" json:"notify_enabled"`      // 外部告警是否按路由转发通知
	AIAnalysisEnabled bool `gorm:"default:false" json:"ai_analysis_enabled"` // 外部告警是否做 AI 根因分析

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// BeforeSave 保存前加密敏感凭据（SecretKey/Password/N9eToken/Token）
func (e *ExternalAlertSource) BeforeSave(*gorm.DB) error {
	e.SecretKey = encryptField(e.SecretKey)
	e.Password = encryptField(e.Password)
	e.N9eToken = encryptField(e.N9eToken)
	e.Token = encryptField(e.Token)
	return nil
}

// AfterFind 读出后解密敏感凭据，业务代码直接使用明文
func (e *ExternalAlertSource) AfterFind(*gorm.DB) error {
	e.SecretKey = decryptField(e.SecretKey)
	e.Password = decryptField(e.Password)
	e.N9eToken = decryptField(e.N9eToken)
	e.Token = decryptField(e.Token)
	return nil
}

// AggregationNotifyRule 聚合通知规则：告警按规则收集到时间窗口，窗口到期后
// 合并成一张卡片推送，替代逐条刷屏。AI 分析按规则独立开关：
// 开启时 flush 前对整批告警做一次根因分析并附在卡片中，关闭则纯聚合。
// SourceIDs/ChannelIDs 为 CSV（空=全部）；GroupBy 支持 alertname/severity/instance/source 组合。
type AggregationNotifyRule struct {
	ID                uint      `gorm:"primaryKey" json:"id"`
	Name              string    `gorm:"size:100;not null" json:"name"`
	Enabled           bool      `gorm:"default:true" json:"enabled"`
	SourceIDs         string    `gorm:"size:500" json:"source_ids"`                          // CSV，空=全部告警源
	ChannelIDs        string    `gorm:"size:500" json:"channel_ids"`                         // CSV，空=全部启用渠道
	WindowSeconds     int       `gorm:"default:120" json:"window_seconds"`                   // 聚合窗口（秒）
	GroupBy           string    `gorm:"size:200;default:'alertname'" json:"group_by"`        // 聚合维度 CSV
	SeverityFilter    string    `gorm:"size:100" json:"severity_filter"`                     // CSV，空=全部
	RuleNamePattern   string    `gorm:"size:300" json:"rule_name_pattern"`                   // 规则名子串匹配，空=全部
	AIAnalysisEnabled bool      `gorm:"default:false" json:"ai_analysis_enabled"`            // 按规则开关 AI 根因分析
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// ExternalRule 从外部平台同步的告警规则（只读展示，不参与本地评估）
type ExternalRule struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	SourceID   uint      `gorm:"index;not null;uniqueIndex:idx_ext_rule_source,priority:1" json:"source_id"`
	SourceType string    `gorm:"size:20;index" json:"source_type"`                                       // n9e / huaweicloud
	ExternalID string    `gorm:"size:200;uniqueIndex:idx_ext_rule_source,priority:2" json:"external_id"` // 平台规则 ID
	RuleName   string    `gorm:"size:300" json:"rule_name"`
	Severity   string    `gorm:"size:20" json:"severity"`
	Status     string    `gorm:"size:20" json:"status"`      // enabled / disabled
	Condition  string    `gorm:"type:text" json:"condition"` // 条件/表达式摘要
	RawJSON    string    `gorm:"type:text" json:"raw_json"`
	LastSeenAt time.Time `json:"last_seen_at"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// PortScanTask 敏感端口扫描任务（手动触发，不接通知链路，独立报告）。
type PortScanTask struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	TaskID       string     `gorm:"size:100;index" json:"task_id"`
	TargetsJSON  string     `gorm:"type:text" json:"-"`                    // 目标 IP 列表 JSON 数组
	PortsJSON    string     `gorm:"type:text" json:"-"`                    // 端口列表 JSON 数组
	Status       string     `gorm:"size:50;default:running" json:"status"` // running / completed / failed
	TotalTargets int        `json:"total_targets"`
	TotalPorts   int        `json:"total_ports"`
	OpenPorts    int        `json:"open_ports"` // 探测到的开放敏感端口数
	Message      string     `gorm:"size:500" json:"message"`
	Error        string     `gorm:"size:500" json:"error"`
	StartedAt    time.Time  `json:"started_at"`
	CompletedAt  *time.Time `json:"completed_at"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// PortScanResult 单条端口探测结果（IP + 端口 -> 开放状态/风险）。
type PortScanResult struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	TaskID    string    `gorm:"size:100;index" json:"task_id"`
	IP        string    `gorm:"size:64;index" json:"ip"`
	Port      int       `gorm:"index" json:"port"`
	PortName  string    `gorm:"size:100" json:"port_name"` // 端口服务名，如 ssh / mysql
	State     string    `gorm:"size:20" json:"state"`      // open / closed / timeout / refused
	Risk      string    `gorm:"size:20" json:"risk"`       // high / medium / low
	LatencyMs int64     `json:"latency_ms"`
	CreatedAt time.Time `json:"created_at"`
}

// HuaweiCloudConfig 华为云 API 独立配置（业务透视页专用）。
// 与外部告警源解耦：外部告警源是 webhook/规则同步，本配置用于查 CES/ELB/ECS 资源树。
// AK/SK 保存时加密，读出时解密，列表 API 另外做脱敏。
type HuaweiCloudConfig struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	Name         string     `gorm:"size:100;not null" json:"name"`
	Region       string     `gorm:"size:50" json:"region"`           // 如 cn-north-4
	ProjectID    string     `gorm:"size:100" json:"project_id"`      // 华为云项目 ID
	AccessKey    string     `gorm:"size:300" json:"access_key"`      // AK，加密存储
	SecretKey    string     `gorm:"size:300" json:"secret_key"`      // SK，加密存储
	BuTagKey     string     `gorm:"size:100" json:"bu_tag_key"`      // BU 层取自哪个资源标签，默认 所属1
	EpNameTagKey string     `gorm:"size:100" json:"ep_name_tag_key"` // 项目名标签，默认 Project
	Enabled      bool       `gorm:"default:true" json:"enabled"`
	LastTestAt   *time.Time `json:"last_test_at,omitempty"`
	LastTestOK   bool       `json:"last_test_ok"`
	LastTestMsg  string     `gorm:"size:300" json:"last_test_msg"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func (c *HuaweiCloudConfig) BeforeSave(*gorm.DB) error {
	// AK 与 SK 都加密落库；encryptField 对已加密值幂等，重复保存不会二次加密。
	c.AccessKey = encryptField(c.AccessKey)
	c.SecretKey = encryptField(c.SecretKey)
	return nil
}

func (c *HuaweiCloudConfig) AfterFind(*gorm.DB) error {
	// decryptField 对无 enc: 前缀的历史明文原样返回，存量数据平滑兼容。
	c.AccessKey = decryptField(c.AccessKey)
	c.SecretKey = decryptField(c.SecretKey)
	return nil
}

// AIFeedback AI 结论效果反馈：一条 = 用户对一次 AI 诊断/巡检结论的确认与效果评价。
// 用于形成"AI 结论 → 人工确认 → 告警下降"的数据飞轮。
type AIFeedback struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	AnalysisID   uint      `gorm:"index" json:"analysis_id"`     // 关联 AiAnalysisRecord.ID，0 表示外部/巡检记录
	RefID        string    `gorm:"size:100;index" json:"ref_id"` // 巡检 task_id 或告警 group_key
	Verdict      string    `gorm:"size:20;index" json:"verdict"` // confirmed(有效) / invalid(无效) / pending
	Note         string    `gorm:"size:500" json:"note"`
	AlertsBefore int       `json:"alerts_before"` // 结论时的活跃告警数
	AlertsAfter  int       `json:"alerts_after"`  // 反馈时（如 30 分钟后）的活跃告警数
	Operator     string    `gorm:"size:50" json:"operator"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ApiProbeConfig 业务 API 拨测配置：一条 = 某个后端服务器组下的一个探测项。
// 同一后端服务器组共享 target + uriPrefix，API 只填相对路径；按 pool_key 分组 CRUD。
// 注意：target 由管理员配置，属于可信输入；所有接口需 JWT 鉴权，且请求会做 scheme 校验与超时限制。
type ApiProbeConfig struct {
	ID       uint   `gorm:"primaryKey" json:"id"`
	PoolKey  string `gorm:"size:200;index:idx_probe_pool" json:"pool_key"`
	PoolName string `gorm:"size:200" json:"pool_name"`
	// ListenerKey/ListenerName 仅作存量兼容别名：写入时同步写入 pool 值，前端不再使用监听器维度。
	ListenerKey  string `gorm:"size:200;index:idx_probe_listener" json:"listener_key"`
	ListenerName string `gorm:"size:200" json:"listener_name"`
	Project      string `gorm:"size:200" json:"project"`
	ELB          string `gorm:"size:200" json:"elb"`
	TargetType   string `gorm:"size:20;default:'domain'" json:"target_type"` // domain=公网域名 / internal=内网单机 / ecs_tag=ECS标签动态发现 / as_group=AS伸缩组动态发现
	Target       string `gorm:"size:400" json:"target"`                      // 静态目标基础 URL；动态类型可留空
	UriPrefix    string `gorm:"size:300" json:"uri_prefix"`                  // 共享 URI 前缀，如 /quote/v1
	// 动态目标规则：ecs_tag 按 ECS 标签实时匹配全部主机；as_group 按伸缩组实时查当前实例。
	// 两者都在每轮探测前重新解析，扩缩容自动生效，无需重配。
	TagKey        string    `gorm:"size:100" json:"tag_key"`
	TagValue      string    `gorm:"size:200" json:"tag_value"`
	ASGroupID     string    `gorm:"size:100" json:"as_group_id"`
	ASGroupName   string    `gorm:"size:200" json:"as_group_name"`
	TargetPort    int       `json:"target_port"`                                      // 动态目标探测端口，<=0 时按 80
	CloudConfigID uint      `gorm:"index:idx_probe_cloud_cfg" json:"cloud_config_id"` // 解析 AS/ECS 用的华为云配置 ID
	Name          string    `gorm:"size:120" json:"name"`
	Method        string    `gorm:"size:10" json:"method"`
	RelPath       string    `gorm:"size:300" json:"rel_path"`
	ExpectCode    int       `json:"expect_code"`
	TimeoutMs     int       `json:"timeout_ms"`
	Enabled       bool      `gorm:"default:true" json:"enabled"`
	Sort          int       `json:"sort"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// ApiProbeResult 业务 API 拨测结果：每次探测追加一条，查询时按 config_id 取最新 + 近 20 次成功率。
// 保留策略：同一 config 只留最近 20 条，避免 SQLite 无限增长。
type ApiProbeResult struct {
	ID          uint   `gorm:"primaryKey" json:"id"`
	ConfigID    uint   `gorm:"index:idx_probe_result_cfg" json:"config_id"`
	PoolKey     string `gorm:"size:200;index:idx_probe_result_pool" json:"pool_key"`
	ListenerKey string `gorm:"size:200;index:idx_probe_result_listener" json:"listener_key"` // 存量兼容别名
	TargetType  string `gorm:"size:20" json:"target_type"`
	Name        string `gorm:"size:120" json:"name"`
	Method      string `gorm:"size:10" json:"method"`
	Path        string `gorm:"size:400" json:"path"`
	Status      string `gorm:"size:10" json:"status"` // ok / fail / timeout
	Code        int    `json:"code"`
	LatencyMs   int64  `json:"latency_ms"`
	ErrorMsg    string `gorm:"size:300" json:"error_msg"`
	// TargetHost 是动态目标本轮实际探测到的机器（IP:端口 或主机名），静态目标留空。
	TargetHost string    `gorm:"size:300;index:idx_probe_result_host" json:"target_host"`
	CheckedAt  time.Time `json:"checked_at"`
}

func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&DataSource{},
		&MetricType{},
		&MetricConfig{},
		&NotificationChannel{},
		&CronJob{},
		&ReportRecord{},
		&AppSetting{},
		&InspectionTemplate{},
		&InspectionTemplateMetric{},
		&TemplateMetricOverride{},
		&InspectRecord{},
		&SyncSource{},
		&SyncLog{},
		&AiSession{},
		&AiMessage{},
		&SkillUsage{},
		// alerting
		&AlertRule{},
		&AlertInstance{},
		&AlertHistory{},
		&AlertSilence{},
		&AlertInhibit{},
		&AlertRoute{},
		&AlertGroup{},
		&AlertNotifyLog{},
		&AiAnalysisRecord{},
		&AIFeedback{},
		&FlashAICheckConfig{},
		// Flashcat 场景层：透视服务树 / 定向检查 / 北极星 / 事件墙
		&FiremapNode{},
		&FiremapCheckResult{},
		&FiremapSLO{},
		&FiremapEvent{},
		&PolarisBusiness{},
		&PolarisChart{},
		&PolarisDetection{},
		&PolarisAlertPolicy{},
		&FiremapHealthSnapshot{},
		&FiremapDrillRule{},
		&FiremapAlertRule{},
		&FiremapTemplate{},
		&ExternalAlertSource{},
		&ExternalRule{},
		&AggregationNotifyRule{},
		&HuaweiCloudConfig{},
		&ApiProbeConfig{},
		&ApiProbeResult{},
		&InspectionExpectation{},
		// 敏感端口扫描
		&PortScanTask{},
		&PortScanResult{},
	)
}
