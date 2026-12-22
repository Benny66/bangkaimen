// Package config 从 config.yaml 读取并校验帮开门服务端配置。
//
// 配置只从 YAML 文件读取（默认 ./config.yaml，可用 -config 指定路径），
// 不读取环境变量、不写回磁盘、不在日志中输出口令。取值范围与默认值均由本包集中定义。
package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"bangkaimeng/pkg/protocol"
)

// 默认配置值与字段路径（测试、文档与错误信息共用）。
const (
	DefaultPath       = "config.yaml"
	DefaultHost       = ""
	DefaultPort       = 8080
	DefaultDBPath     = "./data/bang.db"
	DefaultAvatarDir  = "./avatars"
	DefaultAvatarBase = protocol.DefaultAvatarBase
	DefaultAvatarExt  = protocol.DefaultAvatarExt

	FieldHost           = "server.host"
	FieldPort           = "server.port"
	FieldSharedPassword = "auth.shared_password"
	FieldSessionTTL     = "auth.session_ttl"
	FieldRequestTTL     = "door.request_ttl"
	FieldAvatarBaseURL  = "avatar.base_url"
	FieldAvatarExt      = "avatar.ext"
)

// 默认值与合法范围。
const (
	MinSessionTTL     = time.Hour
	MaxSessionTTL     = 365 * 24 * time.Hour
	minRequestTTLText = "door.request_ttl 必须在 30s 到 600s 之间"
)

// Config 是服务端运行配置。
type Config struct {
	Addr           string
	DBPath         string
	SharedPassword string
	SessionTTL     time.Duration
	RequestTTL     time.Duration
	AvatarBaseURL  string
	AvatarDir      string
	AvatarExt      string
}

// fileConfig 是 config.yaml 的文件结构；字段名即对外配置契约。
type fileConfig struct {
	Server struct {
		Host   string `yaml:"host"`
		Port   *int   `yaml:"port"`
		DBPath string `yaml:"db_path"`
	} `yaml:"server"`
	Auth struct {
		SharedPassword string `yaml:"shared_password"`
		SessionTTL     string `yaml:"session_ttl"`
	} `yaml:"auth"`
	Door struct {
		RequestTTL string `yaml:"request_ttl"`
	} `yaml:"door"`
	Avatar struct {
		BaseURL string `yaml:"base_url"`
		Dir     string `yaml:"dir"`
		Ext     string `yaml:"ext"`
	} `yaml:"avatar"`
}

// Load 从指定路径的 YAML 配置文件加载配置。
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("配置文件 %s: %w", path, err)
	}
	return cfg, nil
}

// Parse 解析并校验 YAML 配置内容。
func Parse(data []byte) (Config, error) {
	var raw fileConfig
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("解析 YAML 失败（请检查字段名与缩进）: %w", err)
	}

	host := strings.TrimSpace(raw.Server.Host)
	port := DefaultPort
	if raw.Server.Port != nil {
		port = *raw.Server.Port
	}
	if port < 1 || port > 65535 {
		return Config{}, fmt.Errorf("%s 必须在 1 到 65535 之间", FieldPort)
	}

	cfg := Config{
		Addr:          net.JoinHostPort(host, strconv.Itoa(port)),
		DBPath:        valueOr(raw.Server.DBPath, DefaultDBPath),
		AvatarDir:     valueOr(raw.Avatar.Dir, DefaultAvatarDir),
		SessionTTL:    protocol.DefaultSessionTTL,
		RequestTTL:    protocol.DefaultRequestTTL,
		AvatarBaseURL: DefaultAvatarBase,
		AvatarExt:     DefaultAvatarExt,
	}

	password := strings.TrimSpace(raw.Auth.SharedPassword)
	if password == "" {
		return Config{}, fmt.Errorf("必须设置 %s（共用口令不能为空）", FieldSharedPassword)
	}
	cfg.SharedPassword = password

	if ttlRaw := strings.TrimSpace(raw.Auth.SessionTTL); ttlRaw != "" {
		d, err := time.ParseDuration(ttlRaw)
		if err != nil {
			return Config{}, fmt.Errorf("%s 不是合法的时长（如 720h）: %w", FieldSessionTTL, err)
		}
		if d < MinSessionTTL || d > MaxSessionTTL {
			return Config{}, fmt.Errorf("%s 必须在 1h 到 8760h 之间", FieldSessionTTL)
		}
		cfg.SessionTTL = d
	}

	if ttlRaw := strings.TrimSpace(raw.Door.RequestTTL); ttlRaw != "" {
		d, err := time.ParseDuration(ttlRaw)
		if err != nil {
			return Config{}, fmt.Errorf("%s 不是合法的时长（如 120s）: %w", FieldRequestTTL, err)
		}
		if d < protocol.MinRequestTTL || d > protocol.MaxRequestTTL {
			return Config{}, errors.New(minRequestTTLText)
		}
		cfg.RequestTTL = d
	}

	if baseRaw := strings.TrimSpace(raw.Avatar.BaseURL); baseRaw != "" {
		base, err := protocol.NormalizeAvatarBase(baseRaw)
		if err != nil {
			return Config{}, fmt.Errorf("%s 不合法: %w", FieldAvatarBaseURL, err)
		}
		cfg.AvatarBaseURL = base
	}

	if extRaw := strings.TrimSpace(raw.Avatar.Ext); extRaw != "" {
		ext, err := protocol.NormalizeAvatarExt(extRaw)
		if err != nil {
			return Config{}, fmt.Errorf("%s 不合法: %w", FieldAvatarExt, err)
		}
		cfg.AvatarExt = ext
	}

	return cfg, nil
}

// AvatarURL 返回指定英文名对应的头像地址。
func (c Config) AvatarURL(englishName string) string {
	return protocol.AvatarURL(c.AvatarBaseURL, englishName, c.AvatarExt)
}

// AvatarBaseIsLocal 报告头像是否由本服务静态目录提供（相对路径）。
func (c Config) AvatarBaseIsLocal() bool {
	return strings.HasPrefix(c.AvatarBaseURL, "/")
}

// SessionTTLSeconds 返回会话有效期的秒数，供需要整型秒的接口使用。
func (c Config) SessionTTLSeconds() int64 {
	return int64(c.SessionTTL / time.Second)
}

// RequestTTLSeconds 返回求助有效期的秒数。
func (c Config) RequestTTLSeconds() int {
	return int(c.RequestTTL / time.Second)
}

func valueOr(raw, fallback string) string {
	if v := strings.TrimSpace(raw); v != "" {
		return v
	}
	return fallback
}
