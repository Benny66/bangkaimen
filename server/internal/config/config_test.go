package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"bangkaimeng/pkg/protocol"
)

func parseYAML(t *testing.T, content string) (Config, error) {
	t.Helper()
	return Parse([]byte(content))
}

func TestParseRequiresSharedPassword(t *testing.T) {
	if _, err := parseYAML(t, ""); err == nil {
		t.Fatal("缺少共用口令时应失败")
	} else if !strings.Contains(err.Error(), FieldSharedPassword) {
		t.Fatalf("错误信息应点名 %s: %v", FieldSharedPassword, err)
	}
	if _, err := parseYAML(t, "auth:\n  shared_password: \"   \"\n"); err == nil {
		t.Fatal("空白共用口令应失败")
	}
}

func TestParseDefaults(t *testing.T) {
	cfg, err := parseYAML(t, "auth:\n  shared_password: \" s3cret \"\n")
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

func TestParseRequestTTLBounds(t *testing.T) {
	cases := []string{"10s", "601s", "abc", "-1s"}
	for _, raw := range cases {
		if _, err := parseYAML(t, "auth:\n  shared_password: pw\ndoor:\n  request_ttl: \""+raw+"\"\n"); err == nil {
			t.Errorf("door.request_ttl=%q 应失败", raw)
		}
	}

	cfg, err := parseYAML(t, "auth:\n  shared_password: pw\ndoor:\n  request_ttl: 30s\n")
	if err != nil || cfg.RequestTTL != 30*time.Second {
		t.Fatalf("下界 30s 应允许: %+v, err=%v", cfg, err)
	}
	cfg, err = parseYAML(t, "auth:\n  shared_password: pw\ndoor:\n  request_ttl: 600s\n")
	if err != nil || cfg.RequestTTL != 600*time.Second {
		t.Fatalf("上界 600s 应允许: %+v, err=%v", cfg, err)
	}
}

func TestParseAvatarConfig(t *testing.T) {
	cfg, err := parseYAML(t, `
auth:
  shared_password: pw
avatar:
  base_url: https://cdn.example.com/avatars
  ext: .JPG
`)
	if err != nil {
		t.Fatalf("合法头像配置失败: %v", err)
	}
	if cfg.AvatarBaseIsLocal() {
		t.Error("绝对地址不应标记为本地目录")
	}
	if got := cfg.AvatarURL("kevin"); got != "https://cdn.example.com/avatars/kevin.jpg" {
		t.Errorf("绝对头像 URL = %q", got)
	}

	companyCfg, err := parseYAML(t, `
auth:
  shared_password: pw
avatar:
  base_url: https://avatars.example.com/photo/48/
  ext: png
`)
	if err != nil {
		t.Fatalf("公司头像地址配置失败: %v", err)
	}
	if companyCfg.AvatarBaseIsLocal() {
		t.Error("公司头像地址不应被当作本地目录")
	}
	if got := companyCfg.AvatarURL("bennywen"); got != "https://avatars.example.com/photo/48/bennywen.png" {
		t.Errorf("bennywen 头像 URL = %q，期望 https://avatars.example.com/photo/48/bennywen.png", got)
	}

	if _, err := parseYAML(t, "auth:\n  shared_password: pw\navatar:\n  base_url: /avatars/../x/\n"); err == nil {
		t.Error("带 .. 的头像路径应失败")
	}
	if _, err := parseYAML(t, "auth:\n  shared_password: pw\navatar:\n  ext: p/ng\n"); err == nil {
		t.Error("非法头像扩展名应失败")
	}
	if _, err := parseYAML(t, "auth:\n  shared_password: pw\n  session_ttl: 10m\n"); err == nil {
		t.Error("过短的会话有效期应失败")
	}
}

func TestParseCustomPathsAndRejectUnknownFields(t *testing.T) {
	cfg, err := parseYAML(t, `
server:
  host: "127.0.0.1"
  port: 9090
  db_path: "/var/lib/bangkaimen/data/bang.db"
auth:
  shared_password: "pw"
  session_ttl: "24h"
door:
  request_ttl: "45s"
avatar:
  base_url: "/custom-avatars/"
  dir: "/var/lib/bangkaimen/avatars"
  ext: "jpg"
`)
	if err != nil {
		t.Fatalf("自定义配置失败: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9090" || cfg.DBPath != "/var/lib/bangkaimen/data/bang.db" || cfg.AvatarDir != "/var/lib/bangkaimen/avatars" {
		t.Errorf("自定义路径不符: %+v", cfg)
	}
	if cfg.SessionTTL != 24*time.Hour || cfg.RequestTTL != 45*time.Second {
		t.Errorf("自定义 TTL 不符: %+v", cfg)
	}
	if cfg.AvatarBaseURL != "/custom-avatars/" || cfg.AvatarExt != "jpg" {
		t.Errorf("自定义头像配置不符: %+v", cfg)
	}

	if _, err := parseYAML(t, "auth:\n  shared_password: pw\nunknown_key: 1\n"); err == nil {
		t.Error("未知顶层字段应被拒绝")
	}
	if _, err := parseYAML(t, "auth:\n  shared_password: pw\n  unknown_key: 1\n"); err == nil {
		t.Error("未知嵌套字段应被拒绝")
	}
}

func TestLoadFromFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("auth:\n  shared_password: file-pw\navatar:\n  base_url: https://avatars.example.com/photo/48/\n"), 0o600); err != nil {
		t.Fatalf("写测试配置失败: %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("读取配置文件失败: %v", err)
	}
	if cfg.SharedPassword != "file-pw" {
		t.Errorf("共用口令 = %q", cfg.SharedPassword)
	}
	if got := cfg.AvatarURL("bennywen"); got != "https://avatars.example.com/photo/48/bennywen.png" {
		t.Errorf("头像 URL = %q", got)
	}

	if _, err := Load(filepath.Join(dir, "missing.yaml")); err == nil || !strings.Contains(err.Error(), "读取配置文件") {
		t.Errorf("缺失配置文件应返回可读错误，得到 %v", err)
	}
}

func TestParsePortAndHost(t *testing.T) {
	cfg, err := parseYAML(t, "sync_placeholder: 1\n")
	if err == nil || cfg.Addr != "" {
		t.Fatal("未知字段应被拒绝")
	}
	cfg, err = parseYAML(t, "auth:\n  shared_password: pw\nserver:\n  port: 18080\n")
	if err != nil || cfg.Addr != ":18080" {
		t.Fatalf("省略 host 时应监听所有网卡的指定端口: addr=%q err=%v", cfg.Addr, err)
	}
	cfg, err = parseYAML(t, "auth:\n  shared_password: pw\nserver:\n  host: ::1\n  port: 18081\n")
	if err != nil || cfg.Addr != "[::1]:18081" {
		t.Fatalf("IPv6 host 应正确拼接: addr=%q err=%v", cfg.Addr, err)
	}
	for _, port := range []int{-1, 65536} {
		if _, err := parseYAML(t, "auth:\n  shared_password: pw\nserver:\n  port: "+strconv.Itoa(port)+"\n"); err == nil {
			t.Errorf("非法端口 %d 应失败", port)
		}
	}
}
