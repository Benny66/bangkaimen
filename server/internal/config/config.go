// Package config 读取并校验帮开门服务端的环境变量配置。
//
// 配置只从环境变量读取（部署时由 systemd EnvironmentFile 提供），不写回磁盘、
// 不在日志中输出口令。取值范围与默认值均由本包集中定义。
package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"bangkaimeng/pkg/protocol"
)

// 环境变量名（部署文档与测试共用）。
const (
	EnvAddr           = "BANG_ADDR"
	EnvDB             = "BANG_DB"
	EnvSharedPassword = "BANG_SHARED_PASSWORD"
	EnvSessionTTL     = "BANG_SESSION_TTL"
	EnvRequestTTL     = "BANG_REQUEST_TTL"
	EnvAvatarBaseURL  = "BANG_AVATAR_BASE_URL"
	EnvAvatarDir      = "BANG_AVATAR_DIR"
	EnvAvatarExt      = "BANG_AVATAR_EXT"
)

// 默认值与合法范围。
const (
	DefaultAddr       = ":8080"
	DefaultDBPath     = "./data/bang.db"
	DefaultAvatarDir  = "./avatars"
	MinSessionTTL     = time.Hour
	MaxSessionTTL     = 365 * 24 * time.Hour
	minRequestTTLText = "BANG_REQUEST_TTL 必须在 30s 到 600s 之间"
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

// Load 从进程环境变量加载配置。
func Load() (Config, error) {
	return LoadFrom(os.Getenv)
}

// LoadFrom 从自定义查找函数加载配置（便于测试注入）。
func LoadFrom(getenv func(string) string) (Config, error) {
	cfg := Config{
		Addr:          valueOr(getenv(EnvAddr), DefaultAddr),
		DBPath:        valueOr(getenv(EnvDB), DefaultDBPath),
		AvatarDir:     valueOr(getenv(EnvAvatarDir), DefaultAvatarDir),
		SessionTTL:    protocol.DefaultSessionTTL,
		RequestTTL:    protocol.DefaultRequestTTL,
		AvatarBaseURL: protocol.DefaultAvatarBase,
		AvatarExt:     protocol.DefaultAvatarExt,
	}

	password := strings.TrimSpace(getenv(EnvSharedPassword))
	if password == "" {
		return Config{}, fmt.Errorf("必须设置 %s（共用口令不能为空）", EnvSharedPassword)
	}
	cfg.SharedPassword = password

	ttlRaw := strings.TrimSpace(getenv(EnvSessionTTL))
	if ttlRaw != "" {
		d, err := time.ParseDuration(ttlRaw)
		if err != nil {
			return Config{}, fmt.Errorf("%s 不是合法的时长（如 720h）: %w", EnvSessionTTL, err)
		}
		if d < MinSessionTTL || d > MaxSessionTTL {
			return Config{}, fmt.Errorf("%s 必须在 1h 到 8760h 之间", EnvSessionTTL)
		}
		cfg.SessionTTL = d
	}

	requestTTLRaw := strings.TrimSpace(getenv(EnvRequestTTL))
	if requestTTLRaw != "" {
		d, err := time.ParseDuration(requestTTLRaw)
		if err != nil {
			return Config{}, fmt.Errorf("%s 不是合法的时长（如 120s）: %w", EnvRequestTTL, err)
		}
		if d < protocol.MinRequestTTL || d > protocol.MaxRequestTTL {
			return Config{}, errors.New(minRequestTTLText)
		}
		cfg.RequestTTL = d
	}

	if raw := strings.TrimSpace(getenv(EnvAvatarBaseURL)); raw != "" {
		base, err := protocol.NormalizeAvatarBase(raw)
		if err != nil {
			return Config{}, fmt.Errorf("%s 不合法: %w", EnvAvatarBaseURL, err)
		}
		cfg.AvatarBaseURL = base
	}

	if raw := strings.TrimSpace(getenv(EnvAvatarExt)); raw != "" {
		ext, err := protocol.NormalizeAvatarExt(raw)
		if err != nil {
			return Config{}, fmt.Errorf("%s 不合法: %w", EnvAvatarExt, err)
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
