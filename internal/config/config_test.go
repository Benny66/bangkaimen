package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bangkaimeng/internal/appdir"
	"bangkaimeng/internal/appinfo"
)

// isolateHome 把数据目录重定向到测试临时目录，避免污染真实配置目录。
// HOME 与 XDG_CONFIG_HOME 都设：os.UserConfigDir() 在 darwin 读 HOME，linux 优先读后者。
func isolateHome(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp)
	return tmp
}

// TestWindowSizeClamps 非法窗口尺寸 MUST 回退默认值。
// 配置是用户可写文件，手改坏了不能把窗口弄成不可用。
func TestWindowSizeClamps(t *testing.T) {
	cases := []struct {
		name          string
		width, height int
		wantW, wantH  int
	}{
		{"未记录（零值）回退默认", 0, 0, DefaultWindowWidth, DefaultWindowHeight},
		{"负数回退默认", -100, -100, DefaultWindowWidth, DefaultWindowHeight},
		{"过小回退默认", MinWindowWidth - 1, MinWindowHeight - 1, DefaultWindowWidth, DefaultWindowHeight},
		{"恰好等于下界可用", MinWindowWidth, MinWindowHeight, MinWindowWidth, MinWindowHeight},
		{"合法值原样保留", 1440, 900, 1440, 900},
		{"超宽屏不夹取上限", 3840, 2160, 3840, 2160},
		{"仅宽非法则仅宽回退", 100, 900, DefaultWindowWidth, 900},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := &Config{WindowWidth: c.width, WindowHeight: c.height}
			gotW, gotH := cfg.WindowSize()
			if gotW != c.wantW || gotH != c.wantH {
				t.Errorf("WindowSize() = (%d,%d)，期望 (%d,%d)", gotW, gotH, c.wantW, c.wantH)
			}
		})
	}
}

// TestLoadOldConfigWithoutWindowFields 旧版 config.json（无窗口字段）MUST 能正常加载，
// 缺字段即零值 → WindowSize 回退默认。保证升级用户不需要手工改配置。
func TestLoadOldConfigWithoutWindowFields(t *testing.T) {
	isolateHome(t)

	path, err := appdir.File("cfgtest", "config.json")
	if err != nil {
		t.Fatalf("appdir.File 失败: %v", err)
	}
	// 模拟旧版：只有 theme
	if err := os.WriteFile(path, []byte(`{"theme":"light"}`), 0o644); err != nil {
		t.Fatalf("写入旧配置失败: %v", err)
	}

	cfg, err := Load("cfgtest")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if cfg.Theme != "light" {
		t.Errorf("theme = %q，期望 light（旧字段必须保留）", cfg.Theme)
	}
	if w, h := cfg.WindowSize(); w != DefaultWindowWidth || h != DefaultWindowHeight {
		t.Errorf("WindowSize() = (%d,%d)，期望默认值", w, h)
	}
}

// TestSavePersistsWindowGeometry 窗口几何 MUST 落盘并可读回。
func TestSavePersistsWindowGeometry(t *testing.T) {
	isolateHome(t)

	cfg, err := Load("geomtest")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	cfg.WindowWidth, cfg.WindowHeight, cfg.WindowMaximised = 1280, 800, true
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	reloaded, err := Load("geomtest")
	if err != nil {
		t.Fatalf("重新 Load 失败: %v", err)
	}
	if w, h := reloaded.WindowSize(); w != 1280 || h != 800 {
		t.Errorf("尺寸 = (%d,%d)，期望 (1280,800)", w, h)
	}
	if !reloaded.WindowMaximised {
		t.Error("最大化状态未持久化")
	}
}

// TestSaveUsesSnakeCaseTags 落盘 JSON MUST 用 snake_case 字段名（与 CLAUDE.md 的 JSON tag 规范一致）。
func TestSaveUsesSnakeCaseTags(t *testing.T) {
	isolateHome(t)

	cfg, err := Load("tagtest")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	cfg.WindowWidth, cfg.WindowHeight = 1280, 800
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	path, err := appdir.File("tagtest", "config.json")
	if err != nil {
		t.Fatalf("appdir.File 失败: %v", err)
	}
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("解析配置失败: %v", err)
	}
	for _, key := range []string{"window_width", "window_height", "window_maximised"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("落盘 JSON 缺少字段 %q（应为 snake_case，实际键: %v）", key, raw)
		}
	}
}

// TestDoorConfigDefaults 帮开门默认配置：未注入构建地址时服务端地址留空（不内置具体域名）、手动状态 auto、通知开关默认开启。
func TestDoorConfigDefaults(t *testing.T) {
	cfg := Default()
	if cfg.DoorServerURL != "" {
		t.Errorf("DoorServerURL = %q，期望未注入时默认留空", cfg.DoorServerURL)
	}
	if cfg.DoorManualStatus != "auto" {
		t.Errorf("DoorManualStatus = %q，期望 auto", cfg.DoorManualStatus)
	}
	if !cfg.DoorNotifySound || !cfg.DoorNotifySystem {
		t.Errorf("通知开关默认应为 true，实际 sound=%v system=%v", cfg.DoorNotifySound, cfg.DoorNotifySystem)
	}
}

// 构建期注入默认服务器地址后，首次启动的配置应自动带上该地址（用户无需手填）。
func TestDoorConfigUsesInjectedServerURL(t *testing.T) {
	old := appinfo.InjectedDoorServerURL
	appinfo.InjectedDoorServerURL = "https://door.example.com/"
	t.Cleanup(func() { appinfo.InjectedDoorServerURL = old })
	if got := Default().DoorServerURL; got != "https://door.example.com" {
		t.Fatalf("DoorServerURL = %q，期望构建注入值（去掉末尾斜杠）", got)
	}
}

// TestDoorConfigOldFileKeepsDefaults 旧配置（无 door_* 字段）加载后仍拿到默认值，
// 尤其是 bool 默认开启不能被零值 false 覆盖。
func TestDoorConfigOldFileKeepsDefaults(t *testing.T) {
	isolateHome(t)
	path, err := appdir.File("doorold", "config.json")
	if err != nil {
		t.Fatalf("appdir.File 失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"theme":"dark"}`), 0o644); err != nil {
		t.Fatalf("写入旧配置失败: %v", err)
	}
	cfg, err := Load("doorold")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if cfg.Theme != "dark" {
		t.Errorf("theme = %q，期望 dark", cfg.Theme)
	}
	if cfg.DoorServerURL != "" || cfg.DoorManualStatus != "auto" {
		t.Errorf("door 默认值丢失: url=%q manual=%q", cfg.DoorServerURL, cfg.DoorManualStatus)
	}
	if !cfg.DoorNotifySound || !cfg.DoorNotifySystem {
		t.Error("旧配置加载后通知开关应保持默认 true")
	}
}

// TestDoorConfigSaveSnakeCaseAndNoPassword 帮开门字段落盘为 snake_case，且不含口令字段。
func TestDoorConfigSaveSnakeCaseAndNoPassword(t *testing.T) {
	isolateHome(t)
	cfg, err := Load("doorsave")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	cfg.DoorServerURL = "http://127.0.0.1:8080/"
	cfg.DoorToken = "test-token"
	cfg.DoorEnglishName = "benny"
	cfg.DoorManualStatus = "dnd"
	cfg.DoorNotifySound = false
	cfg.DoorNotifySystem = false
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}
	path, _ := appdir.File("doorsave", "config.json")
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("解析配置失败: %v", err)
	}
	for _, key := range []string{
		"door_server_url", "door_token", "door_english_name",
		"door_manual_status", "door_notify_sound", "door_notify_system",
	} {
		if _, ok := raw[key]; !ok {
			t.Errorf("落盘 JSON 缺少字段 %q", key)
		}
	}
	for key := range raw {
		if strings.Contains(strings.ToLower(key), "password") || key == "door_shared_password" {
			t.Errorf("配置 JSON 不应包含口令字段: %q", key)
		}
	}
	reloaded, err := Load("doorsave")
	if err != nil {
		t.Fatalf("重新 Load 失败: %v", err)
	}
	if reloaded.DoorToken != "test-token" || reloaded.DoorEnglishName != "benny" ||
		reloaded.DoorManualStatus != "dnd" || reloaded.DoorNotifySound || reloaded.DoorNotifySystem {
		t.Errorf("door 配置回读不一致: %+v", reloaded)
	}
}
