package config

import (
	"os"
	"sync"

	"gopkg.in/yaml.v3"
)

// Config 全局配置,config.yaml 加载,环境变量 FUND_* 可覆盖
type Config struct {
	Listen    string `yaml:"listen"`
	DBPath    string `yaml:"db_path"`
	UploadDir string `yaml:"upload_dir"`
	OllamaURL string `yaml:"ollama_url"`
	Model     string `yaml:"model"`
	// 云端 API:provider=ollama|openai|anthropic(openai=OpenAI 兼容接口,anthropic=Anthropic 兼容接口)
	Provider string `yaml:"provider"`
	APIBase  string `yaml:"api_base"` // 云端接口地址,没有内置默认值,在页面"模型设置"里填写
	APIKey   string `yaml:"api_key"`
	// 实战分析参数(可在页面"模型设置"中修改)
	FastFlowMinutes   int  `yaml:"fast_flow_minutes"`    // 快进快出配对时间窗(分钟),0=默认60
	DirectQueryMode   bool `yaml:"direct_query_mode"`    // 直接查询模式:明确查询流水数据时全量输出,不省略、不加建议
	GroupFilesByOwner bool `yaml:"group_files_by_owner"` // 流水文件按账户主体(户主)分组显示
	// 数据清洗开关(影响统计口径,全部默认关闭)
	DedupeByRef    bool `yaml:"dedupe_by_ref"`    // 换卡重复:按交易流水号去重
	MergeInternal  bool `yaml:"merge_internal"`   // 内部互转:A卡→B卡 只计一次
	ExcludeHedge   bool `yaml:"exclude_hedge"`    // 对冲:同金额同对手一进一出不纳入统计
	ExcludeDaily   bool `yaml:"exclude_daily"`    // 生活消费:小额日常消费不纳入统计
}

// Patch 设置更新补丁(nil 表示不改)
type Patch struct {
	OllamaURL       string
	Model           string
	Provider        string
	APIBase         string
	APIKey          string
	FastFlowMinutes int
	DirectQuery     *bool
	GroupByOwner    *bool
	DedupeRef       *bool
	MergeIn         *bool
	ExcludeHedge    *bool
	ExcludeDaily    *bool
}

var (
	once   sync.Once
	loaded *Config
	// listenInFile 配置文件中的监听地址。被 FUND_LISTEN 临时覆盖时(如桌面插件分配随机端口),
	// 保存设置仍写回原值,避免临时端口落到 config.yaml 影响独立运行。
	listenInFile string
)

// Load 加载配置(单例)。找不到配置文件时使用内置默认值。
func Load() *Config {
	once.Do(func() {
		loaded = &Config{
			Listen:          ":18080",
			DBPath:          "data/fund.db",
			UploadDir:       "data/uploads",
			OllamaURL:       "http://localhost:11434",
			Model:           "qwen3:8b",
			Provider:        "ollama",
			FastFlowMinutes: 60,
			DirectQueryMode: true,
		}
		if b, err := os.ReadFile("config.yaml"); err == nil {
			_ = yaml.Unmarshal(b, loaded)
		}
		if loaded.FastFlowMinutes <= 0 {
			loaded.FastFlowMinutes = 60
		}
		// 环境变量覆盖,便于不改文件切换环境
		if v := os.Getenv("FUND_LISTEN"); v != "" {
			listenInFile = loaded.Listen
			loaded.Listen = v
		}
		if v := os.Getenv("FUND_OLLAMA_URL"); v != "" {
			loaded.OllamaURL = v
		}
		if v := os.Getenv("FUND_MODEL"); v != "" {
			loaded.Model = v
		}
	})
	return loaded
}

// Update 运行时更新(设置页修改后持久化到 config.yaml)
func (c *Config) Update(p Patch) {
	if p.OllamaURL != "" {
		c.OllamaURL = p.OllamaURL
	}
	if p.Model != "" {
		c.Model = p.Model
	}
	if ValidProvider(p.Provider) {
		c.Provider = p.Provider
	}
	if p.APIBase != "" {
		c.APIBase = p.APIBase
	}
	if p.APIKey != "" {
		c.APIKey = p.APIKey
	}
	if p.FastFlowMinutes > 0 {
		c.FastFlowMinutes = p.FastFlowMinutes
	}
	if p.DirectQuery != nil {
		c.DirectQueryMode = *p.DirectQuery
	}
	if p.GroupByOwner != nil {
		c.GroupFilesByOwner = *p.GroupByOwner
	}
	if p.DedupeRef != nil {
		c.DedupeByRef = *p.DedupeRef
	}
	if p.MergeIn != nil {
		c.MergeInternal = *p.MergeIn
	}
	if p.ExcludeHedge != nil {
		c.ExcludeHedge = *p.ExcludeHedge
	}
	if p.ExcludeDaily != nil {
		c.ExcludeDaily = *p.ExcludeDaily
	}
	saved := *c
	if listenInFile != "" {
		saved.Listen = listenInFile // 环境变量给的临时监听地址不落盘
	}
	b, _ := yaml.Marshal(&saved)
	_ = os.WriteFile("config.yaml", b, 0o644)
}

// ValidProvider 服务商取值:ollama | openai | anthropic
func ValidProvider(p string) bool {
	return p == "ollama" || p == "openai" || p == "anthropic"
}

// CleanConfig 供分析层使用的清洗开关快照
func (c *Config) CleanConfig() (b1, b2, b3, b4 bool) {
	return c.DedupeByRef, c.MergeInternal, c.ExcludeHedge, c.ExcludeDaily
}

// OllamaURLIfOllama provider=ollama 时返回 Ollama 地址,否则返回 APIBase(云端 API 通道)
func (c *Config) OllamaURLIfOllama() string {
	if c.Provider == "ollama" {
		return c.OllamaURL
	}
	return c.APIBase
}
