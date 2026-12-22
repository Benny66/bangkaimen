package config

import (
	"strings"
	"testing"
	"time"

	"bangkaimeng/pkg/protocol"
)

func envFrom(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadRequiresSharedPassword(t *testing.T) {
	if _, err := LoadFrom(envFrom(map[string]string{})); err == nil {
		t.Fatal("缺少共用口令时应失败")
	} else if !strings.Contains(err.Error(), "BANG_SHARED_PASSWORD") {
		t.Fatalf("错误信息应点名 BANG_SHARED_PASSWORD: %v", err)
	}
	if _, err := LoadFrom(envFrom(map[string]string{EnvSharedPassword: "   "})); err == nil {
		t.Fatal("空白共用口令应失败")
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := LoadFrom(envFrom(map[string]string{EnvSharedPassword: " s3cret "}))
	if err != nil {
		t.Fatalf("默认配置加载失败: %v", err)
	}
	if cfg.SharedPassword != "s3cret" {
		t.Errorf("共用口令应去首尾空白，得到 %q", cfg.SharedPassword)
	}
	if cfg.Addr != ":8080" || cfg.DBPath != "./data/bang.db" || cfg.AvatarDir != "./avatars" {
		t.Errorf("默认路径不符: %+v", cfg)
	}
	if cfg.SessionTTL != protocol.DefaultSessionTTL || cfg.RequestTTL != protocol.DefaultRequestTTL {
		t.Errorf("默认 TTL 不符: %+v", cfg)
	}
	if cfg.AvatarBaseURL != "/avatars/" || cfg.AvatarExt != "png" {
		t.Errorf("默认头像配置不符: %+v", cfg)
	}
	if !cfg.AvatarBaseIsLocal() {
		t.Error("默认头像应由本地目录提供")
	}
	if got := cfg.AvatarURL("Benny"); got != "/avatars/benny.png" {
		t.Errorf("头像 URL = %q", got)
	}
	if cfg.RequestTTLSeconds() != 120 || cfg.SessionTTLSeconds() != int64(720*3600) {
		t.Errorf("TTL 秒数换算不符: %d / %d", cfg.RequestTTLSeconds(), cfg.SessionTTLSeconds())
	}
}

func TestLoadRequestTTLBounds(t *testing.T) {
	cases := []string{"10s", "601s", "abc", "-1s"}
	for _, raw := range cases {
		if _, err := LoadFrom(envFrom(map[string]string{
			EnvSharedPassword: "pw",
			EnvRequestTTL:     raw,
		})); err == nil {
			t.Errorf("BANG_REQUEST_TTL=%q 应失败", raw)
		}
	}

	cfg, err := LoadFrom(envFrom(map[string]string{
		EnvSharedPassword: "pw",
		EnvRequestTTL:     "30s",
	}))
	if err != nil || cfg.RequestTTL != 30*time.Second {
		t.Fatalf("下界 30s 应允许: %+v, err=%v", cfg, err)
	}
	cfg, err = LoadFrom(envFrom(map[string]string{
		EnvSharedPassword: "pw",
		EnvRequestTTL:     "600s",
	}))
	if err != nil || cfg.RequestTTL != 600*time.Second {
		t.Fatalf("上界 600s 应允许: %+v, err=%v", cfg, err)
	}
}

func TestLoadAvatarConfig(t *testing.T) {
	cfg, err := LoadFrom(envFrom(map[string]string{
		EnvSharedPassword: "pw",
		EnvAvatarBaseURL:  "https://cdn.example.com/avatars",
		EnvAvatarExt:      ".JPG",
	}))
	if err != nil {
		t.Fatalf("合法头像配置失败: %v", err)
	}
	if cfg.AvatarBaseIsLocal() {
		t.Error("绝对地址不应标记为本地目录")
	}
	if got := cfg.AvatarURL("kevin"); got != "https://cdn.example.com/avatars/kevin.jpg" {
		t.Errorf("绝对头像 URL = %q", got)
	}

	companyCfg, err := LoadFrom(envFrom(map[string]string{
		EnvSharedPassword: "pw",
		EnvAvatarBaseURL:  "https://avatars.example.com/photo/48/",
		EnvAvatarExt:      "png",
	}))
	if err != nil {
		t.Fatalf("公司头像地址配置失败: %v", err)
	}
	if companyCfg.AvatarBaseIsLocal() {
		t.Error("公司头像地址不应被当作本地目录")
	}
	if got := companyCfg.AvatarURL("bennywen"); got != "https://avatars.example.com/photo/48/bennywen.png" {
		t.Errorf("bennywen 头像 URL = %q，期望 https://avatars.example.com/photo/48/bennywen.png", got)
	}

	if _, err := LoadFrom(envFrom(map[string]string{
		EnvSharedPassword: "pw",
		EnvAvatarBaseURL:  "/avatars/../x/",
	})); err == nil {
		t.Error("带 .. 的头像路径应失败")
	}
	if _, err := LoadFrom(envFrom(map[string]string{
		EnvSharedPassword: "pw",
		EnvAvatarExt:      "p/ng",
	})); err == nil {
		t.Error("非法头像扩展名应失败")
	}
	if _, err := LoadFrom(envFrom(map[string]string{
		EnvSharedPassword: "pw",
		EnvSessionTTL:     "10m",
	})); err == nil {
		t.Error("过短的会话有效期应失败")
	}
}
