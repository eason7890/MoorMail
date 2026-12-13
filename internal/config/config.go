package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
)

// Config 保存服务运行所需的全部配置，全部来自环境变量，方便容器化。
type Config struct {
	DataDir           string // 数据目录（SQLite、附件、密钥）
	Addr              string // HTTP 监听地址，如 :8080
	AdminUser         string // 首个管理员用户名
	AdminPassword     string // 首个管理员密码（仅首次初始化使用）
	Secret            string // 用于加密账号密码的主密钥
	MSClientID        string // 微软 OAuth2 应用（租户）Client ID
	Proxy             string // 全局出站代理，如 socks5://127.0.0.1:1080 或 http://127.0.0.1:7890
	MSTenant          string // 微软租户，默认 common
	SyncInterval      int    // 后台同步间隔（秒）
	FetchLimit        int    // 每个文件夹首次同步抓取的邮件数
	PageSize          int    // 列表分页大小
	BasePath          string // 反代子路径，如 /mail（可空）
	GOGC              int    // GC 百分比
	MemLimitMB        int    // 软内存上限（MB，0 表示不设）
	BackupKeep        int    // 自动备份保留份数
	TranslateProvider string // 翻译服务: google|libre|deepl|mymemory|空=禁用
	TranslateURL      string // LibreTranslate 地址
	TranslateKey      string // DeepL/Libre API Key
	TranslateProxy    string // 翻译专用出站代理，如 http://127.0.0.1:7890
	TrustProxy        bool   // 是否信任反向代理的 X-Forwarded-* 头
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envBool(k string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(k)))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func getenvInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// Load 读取配置。主密钥缺失时会在数据目录生成一份持久化密钥文件。
func Load() *Config {
	dataDir := getenv("MOORMAIL_DATA", "./data")
	_ = os.MkdirAll(dataDir, 0o755)

	secret := os.Getenv("MOORMAIL_SECRET")
	if secret == "" {
		secret = loadOrCreateSecret(dataDir)
	}

	translateProvider := "google"
	if v, ok := os.LookupEnv("TRANSLATE_PROVIDER"); ok {
		translateProvider = strings.TrimSpace(v)
	}

	return &Config{
		DataDir:           dataDir,
		Addr:              getenv("MOORMAIL_ADDR", ":8080"),
		AdminUser:         getenv("ADMIN_USER", "admin"),
		AdminPassword:     getenv("ADMIN_PASSWORD", "admin"),
		Secret:            secret,
		MSClientID:        os.Getenv("MS_CLIENT_ID"),
		Proxy:             strings.TrimSpace(os.Getenv("OUTBOUND_PROXY")),
		MSTenant:          getenv("MS_TENANT", "common"),
		SyncInterval:      getenvInt("SYNC_INTERVAL", 300),
		FetchLimit:        getenvInt("FETCH_LIMIT", 0),
		PageSize:          getenvInt("PAGE_SIZE", 50),
		BasePath:          normalizeBase(os.Getenv("BASE_PATH")),
		GOGC:              getenvInt("GOGC", 50),
		MemLimitMB:        getenvInt("MEM_LIMIT_MB", 0),
		BackupKeep:        getenvInt("BACKUP_KEEP", 7),
		TranslateProvider: translateProvider,
		TranslateURL:      os.Getenv("TRANSLATE_URL"),
		TranslateKey:      os.Getenv("TRANSLATE_KEY"),
		TranslateProxy:    os.Getenv("TRANSLATE_PROXY"),
		TrustProxy:        envBool("TRUST_PROXY"),
	}
}

func loadOrCreateSecret(dir string) string {
	path := dir + "/.secret"
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return string(b)
	}
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	s := hex.EncodeToString(buf)
	_ = os.WriteFile(path, []byte(s), 0o600)
	return s
}

func normalizeBase(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "/" {
		return ""
	}
	if !strings.HasPrefix(v, "/") {
		v = "/" + v
	}
	return strings.TrimRight(v, "/")
}
